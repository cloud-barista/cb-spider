// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by devunet@mz.co.kr

package resources

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/ec2"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AwsVPCHandler struct {
	Region     idrv.RegionInfo
	Client     *ec2.EC2
	TagHandler *AwsTagHandler
}

func (VPCHandler *AwsVPCHandler) CreateVPC(vpcReqInfo irs.VPCReqInfo) (irs.VPCInfo, error) {
	cblogger.Info(vpcReqInfo)

	zoneId := VPCHandler.Region.Zone
	cblogger.Infof("Zone : %s", zoneId)
	if zoneId == "" {
		cblogger.Error("Connection information does not contain Zone information.")
		return irs.VPCInfo{}, errors.New("Connection information does not contain Zone information.")
	}

	// Convert TagList to TagSpecifications
	tagSpecifications, err := ConvertTagListToTagSpecifications("vpc", vpcReqInfo.TagList, vpcReqInfo.IId.NameId)
	if err != nil {
		return irs.VPCInfo{}, fmt.Errorf("failed to convert tag list: %w", err)
	}

	// Create VPC input with tag specifications
	input := &ec2.CreateVpcInput{
		CidrBlock:         aws.String(vpcReqInfo.IPv4_CIDR),
		TagSpecifications: tagSpecifications,
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcReqInfo.IId.NameId,
		CloudOSAPI:   "CreateVpc()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := VPCHandler.Client.CreateVpc(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
				callLogInfo.ErrorMSG = aerr.Error()
			}
		} else {
			cblogger.Error(err.Error())
			callLogInfo.ErrorMSG = err.Error()
		}
		callogger.Info(call.String(callLogInfo))
		return irs.VPCInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info(result)
	retVpcInfo := ExtractVpcDescribeInfo(result.Vpc)
	retVpcInfo.IId.NameId = vpcReqInfo.IId.NameId // return the requested NameId

	// create and attach an IGW so that public IPs can be assigned
	resultIGW, errIGW := VPCHandler.Client.CreateInternetGateway(&ec2.CreateInternetGatewayInput{})
	if errIGW != nil {
		if aerr, ok := errIGW.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(errIGW.Error())
		}
		VPCHandler.rollbackCreateVPC(retVpcInfo.IId.SystemId, "", false, nil)
		return irs.VPCInfo{}, errIGW
	}

	igwId := *resultIGW.InternetGateway.InternetGatewayId
	cblogger.Info(resultIGW)

	// set the Name tag of the IGW
	if SetNameTag(VPCHandler.Client, igwId, vpcReqInfo.IId.NameId) {
		cblogger.Infof("set Name %s to IGW", vpcReqInfo.IId.NameId)
	} else {
		cblogger.Errorf("set Name %s to IGW failed", vpcReqInfo.IId.NameId)
	}

	// attach the IGW to the VPC
	inputIGW := &ec2.AttachInternetGatewayInput{
		InternetGatewayId: aws.String(igwId),
		VpcId:             aws.String(retVpcInfo.IId.SystemId),
	}

	resultIGWAttach, errIGWAttach := VPCHandler.Client.AttachInternetGateway(inputIGW)
	if errIGWAttach != nil {
		if aerr, ok := errIGWAttach.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(errIGWAttach.Error())
		}
		VPCHandler.rollbackCreateVPC(retVpcInfo.IId.SystemId, igwId, false, nil)
		return irs.VPCInfo{}, errIGWAttach
	}

	cblogger.Info(resultIGWAttach)

	// add the IGW route to the default route table of the new VPC
	errRoute := VPCHandler.CreateRouteIGW(retVpcInfo.IId.SystemId, igwId)
	if errRoute != nil {
		VPCHandler.rollbackCreateVPC(retVpcInfo.IId.SystemId, igwId, true, nil)
		return irs.VPCInfo{}, errRoute
	}

	// create the subnets
	var resSubnetList []irs.SubnetInfo
	for _, curSubnet := range vpcReqInfo.SubnetInfoList {
		cblogger.Infof("[%s] Subnet Create", curSubnet.IId.NameId)
		cblogger.Infof("Req Subnet Info [%v]", curSubnet)
		resSubnet, errSubnet := VPCHandler.CreateSubnet(retVpcInfo.IId.SystemId, curSubnet)

		if errSubnet != nil {
			VPCHandler.rollbackCreateVPC(retVpcInfo.IId.SystemId, igwId, true, resSubnetList)
			return irs.VPCInfo{}, errSubnet
		}
		resSubnetList = append(resSubnetList, resSubnet)
	}
	retVpcInfo.SubnetInfoList = resSubnetList

	retVpcInfo.TagList, _ = VPCHandler.TagHandler.ListTag(irs.VPC, retVpcInfo.IId)
	return retVpcInfo, nil
}

// rollbackCreateVPC cleans up partially created AWS VPC resources after CreateVPC fails.
func (VPCHandler *AwsVPCHandler) rollbackCreateVPC(vpcId, igwId string, igwAttached bool, subnets []irs.SubnetInfo) {
	for _, s := range subnets {
		if _, err := VPCHandler.DeleteSubnet(s.IId); err != nil {
			cblogger.Warnf("rollback CreateVPC: failed to delete subnet %s: %v", s.IId.SystemId, err)
		}
	}
	if igwAttached {
		if err := VPCHandler.DeleteRouteIGW(vpcId); err != nil {
			cblogger.Warnf("rollback CreateVPC: failed to delete IGW route for %s: %v", vpcId, err)
		}
		if err := VPCHandler.DetachInternetGateway(vpcId, igwId); err != nil {
			cblogger.Warnf("rollback CreateVPC: failed to detach IGW %s from %s: %v", igwId, vpcId, err)
		}
	}
	if igwId != "" {
		if err := VPCHandler.DeleteIGW(igwId); err != nil {
			cblogger.Warnf("rollback CreateVPC: failed to delete IGW %s: %v", igwId, err)
		}
	}
	if _, err := VPCHandler.Client.DeleteVpc(&ec2.DeleteVpcInput{VpcId: aws.String(vpcId)}); err != nil {
		cblogger.Warnf("rollback CreateVPC: failed to delete VPC %s: %v", vpcId, err)
	}
}

// CreateRouteIGW adds a 0.0.0.0/0 route to the IGW in the VPC route table (the [Routes] tab of the AWS console).
func (VPCHandler *AwsVPCHandler) CreateRouteIGW(vpcId string, igwId string) error {
	cblogger.Infof("VPC ID : [%s] / IGW ID : [%s]", vpcId, igwId)
	routeTableId, errRoute := VPCHandler.GetDefaultRouteTable(vpcId)
	if errRoute != nil {
		return errRoute
	}

	cblogger.Infof("Adding routing information for IGW [%s] to RouteTable [%s] for destination (0.0.0.0/0).", routeTableId, igwId)
	input := &ec2.CreateRouteInput{
		DestinationCidrBlock: aws.String("0.0.0.0/0"),
		GatewayId:            aws.String(igwId),
		RouteTableId:         aws.String(routeTableId),
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")

	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: igwId,
		CloudOSAPI:   "CreateRoute()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := VPCHandler.Client.CreateRoute(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		cblogger.Errorf("Failed to add routing information for IGW [%s] to RouteTable [%s] for destination (0.0.0.0/0).", routeTableId, igwId)
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
				callLogInfo.ErrorMSG = aerr.Error()
			}
		} else {
			cblogger.Error(err.Error())
			callLogInfo.ErrorMSG = err.Error()
		}
		callogger.Info(call.String(callLogInfo))
		return err
	}
	cblogger.Infof("Added routing information for IGW [%s] to RouteTable [%s] for destination (0.0.0.0/0) successfully.", routeTableId, igwId)
	callogger.Info(call.String(callLogInfo))

	cblogger.Info(result)
	cblogger.Debug(result)
	return nil
}

// https://docs.aws.amazon.com/vpc/latest/userguide/VPC_Route_Tables.html
// https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DescribeRouteTables.html
// GetDefaultRouteTable finds the default route table of the VPC.
func (VPCHandler *AwsVPCHandler) GetDefaultRouteTable(vpcId string) (string, error) {
	input := &ec2.DescribeRouteTablesInput{
		Filters: []*ec2.Filter{
			{
				Name: aws.String("vpc-id"),
				Values: []*string{
					aws.String(vpcId),
				},
			},
		},
	}

	result, err := VPCHandler.Client.DescribeRouteTables(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return "", err
	}

	cblogger.Info(result)

	if len(result.RouteTables) > 0 {
		routeTableId := *result.RouteTables[0].RouteTableId
		cblogger.Infof("Found routing table ID: [%s]", routeTableId)
		return routeTableId, nil
	} else {
		return "", errors.New("The routing table ID assigned to the VPC could not be found.")
	}
}

func (VPCHandler *AwsVPCHandler) CreateSubnet(vpcId string, reqSubnetInfo irs.SubnetInfo) (irs.SubnetInfo, error) {
	cblogger.Info(reqSubnetInfo)

	zoneId := VPCHandler.Region.Zone

	// use the subnet zone if set, otherwise the connection zone
	if reqSubnetInfo.Zone != "" {
		zoneId = reqSubnetInfo.Zone
	}
	cblogger.Infof("Zone : %s", zoneId)
	if zoneId == "" {
		cblogger.Error("Connection information does not contain Zone information.")
		return irs.SubnetInfo{}, errors.New("Connection information does not contain Zone information.")
	}

	if reqSubnetInfo.IId.SystemId != "" {
		vpcInfo, errVpcInfo := VPCHandler.GetSubnet(reqSubnetInfo.IId.SystemId)
		if errVpcInfo == nil {
			cblogger.Errorf("[%s] subnet already exists. returns an error without creating it", reqSubnetInfo.IId.SystemId)
			cblogger.Info(vpcInfo)
			return vpcInfo, errors.New("InvalidVNetwork.Duplicate: The Subnet '" + reqSubnetInfo.IId.SystemId + "' already exists.")
		}
	}

	// Convert TagList to TagSpecifications
	tagSpecifications, err := ConvertTagListToTagSpecifications("subnet", reqSubnetInfo.TagList, reqSubnetInfo.IId.NameId)
	if err != nil {
		return irs.SubnetInfo{}, fmt.Errorf("failed to convert tag list: %w", err)
	}

	// Create subnet input with tag specifications
	input := &ec2.CreateSubnetInput{
		CidrBlock:         aws.String(reqSubnetInfo.IPv4_CIDR),
		VpcId:             aws.String(vpcId),
		AvailabilityZone:  aws.String(zoneId),
		TagSpecifications: tagSpecifications,
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")

	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   zoneId,
		ResourceType: call.VPCSUBNET,
		ResourceName: reqSubnetInfo.IId.NameId,
		CloudOSAPI:   "CreateSubnet()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	start := call.Start()

	cblogger.Info(input)
	result, err := VPCHandler.Client.CreateSubnet(input)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
				callLogInfo.ErrorMSG = aerr.Error()
			}
		} else {
			cblogger.Error(err.Error())
			callLogInfo.ErrorMSG = err.Error()
		}
		callogger.Info(call.String(callLogInfo))
		return irs.SubnetInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Info(result)

	vNetworkInfo := ExtractSubnetDescribeInfo(result.Subnet)
	vNetworkInfo.TagList, _ = VPCHandler.TagHandler.ListTag(irs.SUBNET, vNetworkInfo.IId)

	vNetworkInfo.IId.NameId = reqSubnetInfo.IId.NameId

	// associate the new subnet with the VPC route table
	errSubnetRoute := VPCHandler.AssociateRouteTable(vpcId, vNetworkInfo.IId.SystemId)
	if errSubnetRoute != nil {
	} else {
		return vNetworkInfo, errSubnetRoute
	}

	return vNetworkInfo, nil
}

// AssociateRouteTable associates the subnet with the default route table of the VPC.
func (VPCHandler *AwsVPCHandler) AssociateRouteTable(vpcId string, subnetId string) error {
	routeTableId, errRoute := VPCHandler.GetDefaultRouteTable(vpcId)
	if errRoute != nil {
		return errRoute
	}

	input := &ec2.AssociateRouteTableInput{
		RouteTableId: aws.String(routeTableId),
		SubnetId:     aws.String(subnetId),
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")

	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: subnetId,
		CloudOSAPI:   "AssociateRouteTable()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := VPCHandler.Client.AssociateRouteTable(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
				callLogInfo.ErrorMSG = aerr.Error()
			}
		} else {
			cblogger.Error(err.Error())
			callLogInfo.ErrorMSG = err.Error()
		}
		callogger.Info(call.String(callLogInfo))
		return err
	}

	callogger.Info(call.String(callLogInfo))
	cblogger.Info(result)
	return nil
}

func (VPCHandler *AwsVPCHandler) ListVPC() ([]*irs.VPCInfo, error) {
	cblogger.Debug("Start")
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: "ListVPC",
		CloudOSAPI:   "DescribeVpcs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := VPCHandler.Client.DescribeVpcs(&ec2.DescribeVpcsInput{})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return nil, err
	}
	callogger.Info(call.String(callLogInfo))

	// Build each item from the DescribeVpcs result instead of a GetVPC call per VPC: a VPC
	// deleted after the list call failed the whole list with InvalidVpcID.NotFound (#2027).
	// A failed subnet lookup keeps the VPC and is reported in its KeyValueList.
	vNetworkInfoList := []*irs.VPCInfo{}
	for _, curVpc := range result.Vpcs {
		if curVpc == nil || curVpc.VpcId == nil {
			continue
		}
		vNetworkInfo := ExtractVpcDescribeInfo(curVpc)
		subnetInfoList, errSubnet := VPCHandler.ListSubnet(vNetworkInfo.IId.SystemId)
		if errSubnet != nil {
			vNetworkInfo.KeyValueList = append(vNetworkInfo.KeyValueList,
				irs.KeyValue{Key: vpcLookupErrorKey, Value: fmt.Sprintf("failed to list the subnets: %v", errSubnet)})
		} else {
			vNetworkInfo.SubnetInfoList = subnetInfoList
		}
		vNetworkInfo.TagList, _ = VPCHandler.TagHandler.ListTag(irs.VPC, vNetworkInfo.IId)
		vNetworkInfoList = append(vNetworkInfoList, &vNetworkInfo)
	}

	cblogger.Debug(vNetworkInfoList)
	return vNetworkInfoList, nil
}

func (VPCHandler *AwsVPCHandler) GetVPC(vpcIID irs.IID) (irs.VPCInfo, error) {
	cblogger.Info("VPC IID : ", vpcIID.SystemId)

	input := &ec2.DescribeVpcsInput{
		VpcIds: []*string{
			aws.String(vpcIID.SystemId),
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcIID.SystemId,
		CloudOSAPI:   "DescribeVpcs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := VPCHandler.Client.DescribeVpcs(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
				callLogInfo.ErrorMSG = aerr.Error()
			}
		} else {
			cblogger.Error(err.Error())
			callLogInfo.ErrorMSG = err.Error()
		}
		callogger.Info(call.String(callLogInfo))
		return irs.VPCInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug(result)

	if len(result.Vpcs) == 0 {
		return irs.VPCInfo{}, fmt.Errorf("VPC %s not found", vpcIID.SystemId)
	}

	var errSubnet error
	awsVpcInfo := ExtractVpcDescribeInfo(result.Vpcs[0])
	awsVpcInfo.SubnetInfoList, errSubnet = VPCHandler.ListSubnet(vpcIID.SystemId)
	if errSubnet != nil {
		return awsVpcInfo, errSubnet
	}

	awsVpcInfo.TagList, _ = VPCHandler.TagHandler.ListTag(irs.VPC, awsVpcInfo.IId)
	return awsVpcInfo, nil
}

// vpcLookupErrorKey is the KeyValueList key that ListVPC sets on a VPC whose subnet lookup failed.
const vpcLookupErrorKey = "LookupError"

// ExtractVpcDescribeInfo converts an EC2 VPC into a VPCInfo.
func ExtractVpcDescribeInfo(vpcInfo *ec2.Vpc) irs.VPCInfo {
	awsVpcInfo := irs.VPCInfo{
		IId:       irs.IID{SystemId: aws.StringValue(vpcInfo.VpcId)},
		IPv4_CIDR: aws.StringValue(vpcInfo.CidrBlock),
	}

	// Name is stored only in the "Name" tag; NameId is not set here

	cblogger.Debug("retrieve Name Tag")
	for _, t := range vpcInfo.Tags {
		if t != nil && aws.StringValue(t.Key) == "Name" {
			awsVpcInfo.IId.NameId = aws.StringValue(t.Value)
			cblogger.Debug("VPC Name : ", awsVpcInfo.IId.NameId)
			break
		}
	}

	awsVpcInfo.KeyValueList = irs.StructToKeyValueList(vpcInfo)

	return awsVpcInfo
}

func (VPCHandler *AwsVPCHandler) DeleteSubnet(subnetIID irs.IID) (bool, error) {
	input := &ec2.DeleteSubnetInput{
		SubnetId: aws.String(subnetIID.SystemId),
	}
	cblogger.Info(input)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")

	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: subnetIID.SystemId,
		CloudOSAPI:   "DeleteSubnet()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	start := call.Start()

	_, err := VPCHandler.Client.DeleteSubnet(input)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err) //#577
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
				callLogInfo.ErrorMSG = aerr.Error()
			}
		} else {
			cblogger.Error(err.Error())
			callLogInfo.ErrorMSG = err.Error()
		}
		callogger.Info(call.String(callLogInfo))
		return false, err
	}

	callogger.Info(call.String(callLogInfo))
	return true, nil
}

func (VPCHandler *AwsVPCHandler) DeleteVPC(vpcIID irs.IID) (bool, error) {
	cblogger.Infof("Delete VPC : [%s]", vpcIID.SystemId)

	vpcInfo, errVpcInfo := VPCHandler.GetVPC(vpcIID)
	if errVpcInfo != nil {
		return false, errVpcInfo
	}

	// delete the subnets
	for _, curSubnet := range vpcInfo.SubnetInfoList {
		cblogger.Infof("delete [%s] Subnet", curSubnet.IId.SystemId)
		delSubnet, errSubnet := VPCHandler.DeleteSubnet(curSubnet.IId)
		if errSubnet != nil {
			return false, errSubnet
		}

		if delSubnet {
			cblogger.Infof("  ==> [%s] Subnet deleted", curSubnet.IId.SystemId)
		} else {
			cblogger.Errorf("  ==> failed to delete [%s] Subnet", curSubnet.IId.SystemId)
			return false, errors.New("Failed to delete VPC due to Subnet deletion failure.") // unknown failure reason
		}
	}

	cblogger.Infof("[%s] VPC deleted.", vpcInfo.IId.SystemId)
	cblogger.Info("Starting the removal of IGWs / Routes created for VPC deletion")

	// delete the IGW route added to the route table first
	errRoute := VPCHandler.DeleteRouteIGW(vpcInfo.IId.SystemId)
	if errRoute != nil {
		cblogger.Error("Failed to delete the 0.0.0.0/0 IGW router added to the routing table")
		cblogger.Error(errRoute)
		if "InvalidRoute.NotFound" == errRoute.Error() {
			cblogger.Infof("[%s] is considered normal due to Exception #255 and proceeds to the next step.", errRoute)
		} else {
			return false, errRoute
		}
	}

	// delete all IGWs attached to the VPC
	errIgw := VPCHandler.DeleteAllIGW(vpcInfo.IId.SystemId)
	if errIgw != nil {
		cblogger.Error("Failed to delete all IGWs : ", errIgw)
		return false, fmt.Errorf("failed to delete the IGWs of VPC %s: %w", vpcInfo.IId.SystemId, errIgw)
	}
	cblogger.Info("All IGWs deleted")

	input := &ec2.DeleteVpcInput{
		VpcId: aws.String(vpcInfo.IId.SystemId),
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcInfo.IId.SystemId,
		CloudOSAPI:   "DeleteVpc()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := VPCHandler.Client.DeleteVpc(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
				callLogInfo.ErrorMSG = aerr.Error()
			}
		} else {
			cblogger.Error(err.Error())
			callLogInfo.ErrorMSG = err.Error()
		}
		callogger.Info(call.String(callLogInfo))
		return false, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info(result)
	return true, nil
}

// DeleteRouteIGW removes the 0.0.0.0/0 route of the VPC route table.
// It looks the route up before deleting it (exception #255).
func (VPCHandler *AwsVPCHandler) DeleteRouteIGW(vpcId string) error {
	cblogger.Infof("VPC ID : [%s]", vpcId)
	routeTableId := ""

	input := &ec2.DescribeRouteTablesInput{
		Filters: []*ec2.Filter{
			{
				Name: aws.String("vpc-id"),
				Values: []*string{
					aws.String(vpcId),
				},
			},
		},
	}

	result, err := VPCHandler.Client.DescribeRouteTables(input)
	if err != nil {
		return err
	}

	cblogger.Info(result)

	if len(result.RouteTables) < 1 {
		return errors.New("The routing table information assigned to the VPC could not be found.")
	}

	routeTableId = *result.RouteTables[0].RouteTableId
	cblogger.Infof("Found the routing table ID : [%s]", routeTableId)

	cblogger.Infof("Querying routing information (0.0.0.0/0) assigned to RouteTable[%s", routeTableId)

	findIgw := false
	for _, curRoute := range result.RouteTables[0].Routes {
		cblogger.Infof("DestinationCidrBlock[%s] Check", *curRoute.DestinationCidrBlock)

		if "0.0.0.0/0" == *curRoute.DestinationCidrBlock {
			cblogger.Infof("===>Found the routing information (0.0.0.0/0) assigned to RouteTable[%s", routeTableId)
			findIgw = true
			break
		}
	}

	if !findIgw {
		cblogger.Infof("there is no routing information (0.0.0.0/0) for the IGW assigned to RouteTable[%s], the route deletion process is stopped", routeTableId)
		return nil
	}

	cblogger.Infof("Deleting the routing information (0.0.0.0/0) assigned to RouteTable[%s]", routeTableId)
	inputDel := &ec2.DeleteRouteInput{
		DestinationCidrBlock: aws.String("0.0.0.0/0"),
		RouteTableId:         aws.String(routeTableId),
	}
	cblogger.Info(inputDel)

	//https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_DeleteRoute.html
	resultDel, err := VPCHandler.Client.DeleteRoute(inputDel)
	if err != nil {
		cblogger.Errorf("Failed to delete routing information (0.0.0.0/0) for RouteTable[%s", routeTableId)
		if aerr, ok := err.(awserr.Error); ok {
			cblogger.Errorf("Error Code : [%s] - Error:[%s] - Message:[%s]", aerr.Code(), aerr.Error(), aerr.Message())
			switch aerr.Code() {
			case "InvalidRoute.NotFound": // NotFound is ignored by the caller (exception #255)
				return errors.New(aerr.Code())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return err
	}
	cblogger.Infof("Completed deleting routing information (0.0.0.0/0) for RouteTable[%s]", routeTableId)

	cblogger.Info(resultDel)
	cblogger.Info("Completed deleting the 0.0.0.0/0 IGW router added to the routing table")
	return nil
}

// DeleteAllIGW detaches and deletes all IGWs attached to the VPC.
func (VPCHandler *AwsVPCHandler) DeleteAllIGW(vpcId string) error {
	input := &ec2.DescribeInternetGatewaysInput{
		Filters: []*ec2.Filter{
			{
				Name: aws.String("attachment.vpc-id"),
				Values: []*string{
					aws.String(vpcId),
				},
			},
		},
	}

	result, err := VPCHandler.Client.DescribeInternetGateways(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return err
	}

	cblogger.Info(result)
	cblogger.Debug(result)

	// remove all attached IGWs so that the VPC can be deleted. An IGW that is already
	// detached or gone is fine; any other error is returned so that the IGW is not left behind.
	var errs []error
	for _, curIgw := range result.InternetGateways {
		igwId := aws.StringValue(curIgw.InternetGatewayId)
		// detach the IGW before deleting it
		if err := ignoreIGWGoneError(VPCHandler.DetachInternetGateway(vpcId, igwId)); err != nil {
			errs = append(errs, fmt.Errorf("failed to detach IGW %s from VPC %s: %w", igwId, vpcId, err))
			continue
		}
		// delete the IGW
		if err := ignoreIGWGoneError(VPCHandler.DeleteIGW(igwId)); err != nil {
			errs = append(errs, fmt.Errorf("failed to delete IGW %s: %w", igwId, err))
		}
	}

	return errors.Join(errs...)
}

// ignoreIGWGoneError returns nil for an IGW detach/delete error meaning the IGW is already
// detached or gone, and err otherwise.
func ignoreIGWGoneError(err error) error {
	switch awsErrCode(err) {
	case "Gateway.NotAttached", "InvalidInternetGatewayID.NotFound":
		return nil
	}
	return err
}

// DetachInternetGateway detaches the IGW from the VPC.
func (VPCHandler *AwsVPCHandler) DetachInternetGateway(vpcId string, igwId string) error {
	cblogger.Infof("Disconnected the IGW[%s] connected to VPC[%s]", vpcId, igwId)

	input := &ec2.DetachInternetGatewayInput{
		InternetGatewayId: aws.String(igwId),
		VpcId:             aws.String(vpcId),
	}

	result, err := VPCHandler.Client.DetachInternetGateway(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return err
	}

	cblogger.Info(result)
	return nil
}

// DeleteIGW deletes the IGW.
func (VPCHandler *AwsVPCHandler) DeleteIGW(igwId string) error {
	input := &ec2.DeleteInternetGatewayInput{
		InternetGatewayId: aws.String(igwId),
	}

	result, err := VPCHandler.Client.DeleteInternetGateway(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return err
	}

	cblogger.Info(result)
	return nil
}

// ListSubnet lists the subnets of the VPC.
func (VPCHandler *AwsVPCHandler) ListSubnet(vpcId string) ([]irs.SubnetInfo, error) {
	cblogger.Debug("Start")
	var arrSubnetInfoList []irs.SubnetInfo

	input := &ec2.DescribeSubnetsInput{
		Filters: []*ec2.Filter{
			{
				Name: aws.String("vpc-id"),
				Values: []*string{
					aws.String(vpcId),
				},
			},
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")

	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: "ListSubnet",
		CloudOSAPI:   "DescribeSubnets()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := VPCHandler.Client.DescribeSubnets(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
				callLogInfo.ErrorMSG = aerr.Error()
			}
		} else {
			cblogger.Error(err.Error())
			callLogInfo.ErrorMSG = err.Error()
		}
		callogger.Info(call.String(callLogInfo))
		return nil, err
	}
	callogger.Info(call.String(callLogInfo))

	for _, curSubnet := range result.Subnets {
		cblogger.Infof("Retrieve [%s] Subnet info", *curSubnet.SubnetId)
		arrSubnetInfo := ExtractSubnetDescribeInfo(curSubnet)
		arrSubnetInfo.TagList, _ = VPCHandler.TagHandler.ListTag(irs.SUBNET, arrSubnetInfo.IId)

		arrSubnetInfoList = append(arrSubnetInfoList, arrSubnetInfo)
	}

	return arrSubnetInfoList, nil
}

func (VPCHandler *AwsVPCHandler) GetSubnet(reqSubnetId string) (irs.SubnetInfo, error) {
	cblogger.Infof("SubnetId : [%s]", reqSubnetId)

	input := &ec2.DescribeSubnetsInput{
		SubnetIds: []*string{
			aws.String(reqSubnetId),
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")

	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: reqSubnetId,
		CloudOSAPI:   "DescribeSubnets()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	result, err := VPCHandler.Client.DescribeSubnets(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Info(result)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
				callLogInfo.ErrorMSG = aerr.Error()
			}
		} else {
			cblogger.Error(err.Error())
			callLogInfo.ErrorMSG = err.Error()
		}
		callogger.Info(call.String(callLogInfo))
		return irs.SubnetInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	if !reflect.ValueOf(result.Subnets).IsNil() {
		retSubnetInfo := ExtractSubnetDescribeInfo(result.Subnets[0])
		retSubnetInfo.TagList, _ = VPCHandler.TagHandler.ListTag(irs.SUBNET, retSubnetInfo.IId)

		return retSubnetInfo, nil
	} else {
		return irs.SubnetInfo{}, errors.New("InvalidSubnet.NotFound: The CBVnetwork '" + reqSubnetId + "' does not exist")
	}
}

// ExtractSubnetDescribeInfo converts an EC2 subnet into a SubnetInfo.
func ExtractSubnetDescribeInfo(subnetInfo *ec2.Subnet) irs.SubnetInfo {
	vNetworkInfo := irs.SubnetInfo{
		IId:       irs.IID{SystemId: *subnetInfo.SubnetId},
		IPv4_CIDR: *subnetInfo.CidrBlock,
		Zone:      *subnetInfo.AvailabilityZone,
	}

	vNetworkInfo.KeyValueList = irs.StructToKeyValueList(subnetInfo)

	return vNetworkInfo
}

func (VPCHandler *AwsVPCHandler) AddSubnet(vpcIID irs.IID, subnetInfo irs.SubnetInfo) (irs.VPCInfo, error) {
	cblogger.Infof("add [%s] Subnet - CIDR : %s", subnetInfo.IId.NameId, subnetInfo.IPv4_CIDR)
	resSubnet, errSubnet := VPCHandler.CreateSubnet(vpcIID.SystemId, subnetInfo)
	if errSubnet != nil {
		cblogger.Error(errSubnet)
		return irs.VPCInfo{}, errSubnet
	}
	cblogger.Info(resSubnet)

	vpcInfo, errVpcInfo := VPCHandler.GetVPC(vpcIID)
	if errVpcInfo != nil {
		cblogger.Error(errVpcInfo)
		return irs.VPCInfo{}, errVpcInfo
	}

	findSubnet := false
	cblogger.Debug("============== check values =========")
	for posSubnet, curSubnetInfo := range vpcInfo.SubnetInfoList {
		cblogger.Debugf("%d - [%s] Subnet", posSubnet, curSubnetInfo.IId.SystemId)
		if resSubnet.IId.SystemId == curSubnetInfo.IId.SystemId {
			cblogger.Infof("found the requested [%s] Subnet. - SystemID:[%s]", subnetInfo.IId.NameId, curSubnetInfo.IId.SystemId)
			// range yields a copy, so set the NameId through the slice index
			cblogger.Infof("index : %d", posSubnet)
			vpcInfo.SubnetInfoList[posSubnet].IId.NameId = subnetInfo.IId.NameId
			findSubnet = true
			break
		}
	}

	if !findSubnet {
		cblogger.Errorf("The subnet creation was successful, but the information [%s] for the requested [%s] subnet was not found in the VPC's subnet list.", subnetInfo.IId.NameId, resSubnet.IId.SystemId)
		return irs.VPCInfo{}, errors.New("MismatchSubnet.NotFound: No SysmteId[" + resSubnet.IId.SystemId + "] found for newly created Subnet[" + subnetInfo.IId.NameId + "].")
	}

	return vpcInfo, nil
}

func (VPCHandler *AwsVPCHandler) RemoveSubnet(vpcIID irs.IID, subnetIID irs.IID) (bool, error) {
	cblogger.Infof("remove [%s] Subnet from [%s] VPC", vpcIID.SystemId, subnetIID.SystemId)

	return VPCHandler.DeleteSubnet(subnetIID)
}

func (vpcHandler *AwsVPCHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID
	callLogInfo := GetCallLogScheme(vpcHandler.Region, call.VPCSUBNET, "ListIID", "DescribeVpcs()")
	start := call.Start()

	result, err := vpcHandler.Client.DescribeVpcs(&ec2.DescribeVpcsInput{})
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return nil, err
	}
	calllogger.Info(call.String(callLogInfo))

	for _, curVpc := range result.Vpcs {
		cblogger.Debugf("Retrieve VPC Info [%s] ", *curVpc.VpcId)
		iid := irs.IID{SystemId: *curVpc.VpcId}
		iidList = append(iidList, &iid)
	}

	return iidList, nil
}

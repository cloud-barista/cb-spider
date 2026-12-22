// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by CB-Spider Team, 2019.06.

package resources

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/ec2"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	"strings"
	"time"
)

type AwsSecurityHandler struct {
	Region     idrv.RegionInfo
	Client     *ec2.EC2
	TagHandler *AwsTagHandler
}

// CreateSecurity creates a security group and adds its rules.
// If the VPC is omitted, the default VPC of the session is used.
func (securityHandler *AwsSecurityHandler) CreateSecurity(securityReqInfo irs.SecurityReqInfo) (irs.SecurityInfo, error) {
	cblogger.Debugf("securityReqInfo : ", securityReqInfo)

	vpcId := securityReqInfo.VpcIID.SystemId

	// Convert TagList to TagSpecifications
	tagSpecifications, err := ConvertTagListToTagSpecifications("security-group", securityReqInfo.TagList, securityReqInfo.IId.NameId)
	if err != nil {
		return irs.SecurityInfo{}, fmt.Errorf("failed to convert tag list: %w", err)
	}

	// Create the security group with the VPC, name and description.
	input := ec2.CreateSecurityGroupInput{
		GroupName:         aws.String(securityReqInfo.IId.NameId),
		Description:       aws.String(securityReqInfo.IId.NameId),
		VpcId:             aws.String(vpcId),
		TagSpecifications: tagSpecifications,
	}
	cblogger.Debugf("Security group creation request information", input)
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: securityReqInfo.IId.NameId,
		CloudOSAPI:   "CreateSecurityGroup()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	createRes, err := securityHandler.Client.CreateSecurityGroup(&input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case "InvalidVpcID.NotFound":
				cblogger.Errorf("Unable to find VPC with ID %q.", vpcId)
				return irs.SecurityInfo{}, err
			case "InvalidGroup.Duplicate":
				cblogger.Errorf("Security group %q already exists.", securityReqInfo.IId.NameId)
				return irs.SecurityInfo{}, err
			}
		}
		cblogger.Errorf("Unable to create security group %q, %v", securityReqInfo.IId.NameId, err)
		return irs.SecurityInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Infof("[%s] Security group creation completed", aws.StringValue(createRes.GroupId))
	cblogger.Debug(createRes)

	// add the rules to the security group
	_, err = securityHandler.ProcessAddRules(createRes.GroupId, securityReqInfo.SecurityRules)
	if err != nil {
		cblogger.Error(err)
		if _, delErr := securityHandler.DeleteSecurity(irs.IID{SystemId: *createRes.GroupId}); delErr != nil {
			cblogger.Warnf("rollback CreateSecurity: failed to delete SG %s: %v", *createRes.GroupId, delErr)
		}
		return irs.SecurityInfo{}, err
	}

	cblogger.Debug("Name Tag processing")
	tagInput := &ec2.CreateTagsInput{
		Resources: []*string{
			aws.String(*createRes.GroupId),
		},
		Tags: []*ec2.Tag{
			{
				Key:   aws.String("Name"),
				Value: aws.String(securityReqInfo.IId.NameId),
			},
		},
	}

	_, errTag := securityHandler.Client.CreateTags(tagInput)
	// a tagging failure only logs the error
	if errTag != nil {
		cblogger.Error(errTag)
	}

	securityInfo, _ := securityHandler.GetSecurity(irs.IID{SystemId: *createRes.GroupId})
	securityInfo.IId.NameId = securityReqInfo.IId.NameId       // reset to the requested NameId (Name is optional)
	securityInfo.VpcIID.NameId = securityReqInfo.VpcIID.NameId // return the requested NameId as is (Name is optional, so it is not stored in the object)
	return securityInfo, nil
}

func (securityHandler *AwsSecurityHandler) ListSecurity() ([]*irs.SecurityInfo, error) {
	input := &ec2.DescribeSecurityGroupsInput{
		GroupIds: []*string{
			nil,
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: "List()",
		CloudOSAPI:   "DescribeSecurityGroups()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := securityHandler.Client.DescribeSecurityGroups(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Info("result : ", result)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		cblogger.Info("err : ", err)
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}
	callogger.Info(call.String(callLogInfo))

	var results []*irs.SecurityInfo
	for _, securityGroup := range result.SecurityGroups {
		securityInfo := ExtractSecurityInfo(securityGroup)
		results = append(results, &securityInfo)
	}

	return results, nil
}

func (securityHandler *AwsSecurityHandler) GetSecurity(securityIID irs.IID) (irs.SecurityInfo, error) {
	cblogger.Infof("securityNameId : [%s]", securityIID.SystemId)

	input := &ec2.DescribeSecurityGroupsInput{
		GroupIds: []*string{
			aws.String(securityIID.SystemId),
		},
	}
	cblogger.Debug(input)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: securityIID.SystemId,
		CloudOSAPI:   "DescribeSecurityGroups()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := securityHandler.Client.DescribeSecurityGroups(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug("result : ", result)
	cblogger.Debug("err : ", err)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return irs.SecurityInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	if len(result.SecurityGroups) > 0 {
		securityInfo := ExtractSecurityInfo(result.SecurityGroups[0])
		securityInfo.TagList, _ = securityHandler.TagHandler.ListTag(irs.SG, securityInfo.IId)

		return securityInfo, nil
	} else {
		return irs.SecurityInfo{}, errors.New("InvalidSecurityGroup.NotFound: The security group '" + securityIID.SystemId + "' does not exist")
	}
}

func ExtractSecurityInfo(securityGroupResult *ec2.SecurityGroup) irs.SecurityInfo {
	var ipPermissions []irs.SecurityRuleInfo
	var ipPermissionsEgress []irs.SecurityRuleInfo
	var securityRules []irs.SecurityRuleInfo

	cblogger.Debugf("===[SecurityGroup ID:%s]===", *securityGroupResult.GroupId)
	ipPermissions = ExtractIpPermissions(securityGroupResult.IpPermissions, "inbound")
	cblogger.Debug("InBouds : ", ipPermissions)
	ipPermissionsEgress = ExtractIpPermissions(securityGroupResult.IpPermissionsEgress, "outbound")
	cblogger.Debug("OutBounds : ", ipPermissionsEgress)
	securityRules = append(ipPermissions, ipPermissionsEgress...)

	securityInfo := irs.SecurityInfo{
		IId:           irs.IID{"", *securityGroupResult.GroupId},
		SecurityRules: &securityRules,
		VpcIID:        irs.IID{"", *securityGroupResult.VpcId},

		KeyValueList: []irs.KeyValue{
			{Key: "GroupName", Value: *securityGroupResult.GroupName},
			{Key: "VpcID", Value: *securityGroupResult.VpcId},
			{Key: "OwnerID", Value: *securityGroupResult.OwnerId},
			{Key: "Description", Value: *securityGroupResult.Description},
		},
	}

	// Name is stored only in the "Name" tag
	cblogger.Debug("find Name Tag")
	for _, t := range securityGroupResult.Tags {
		if *t.Key == "Name" {
			securityInfo.IId.NameId = *t.Value
			cblogger.Debug("Name : ", securityInfo.IId.NameId)
			break
		}
	}

	return securityInfo
}

// ExtractIpPermissionCommon extracts the protocol and port range of an IpPermission into the rule.
func ExtractIpPermissionCommon(ip *ec2.IpPermission, securityRuleInfo *irs.SecurityRuleInfo) {
	if !reflect.ValueOf(ip.FromPort).IsNil() {
		securityRuleInfo.FromPort = strconv.FormatInt(*ip.FromPort, 10)
	}

	if !reflect.ValueOf(ip.ToPort).IsNil() {
		securityRuleInfo.ToPort = strconv.FormatInt(*ip.ToPort, 10)
	}

	// Rule output follows the CB security group rules (issue #642)
	//https://github.com/cloud-barista/cb-spider/wiki/Security-Group-Rules-and-Driver-API
	securityRuleInfo.IPProtocol = *ip.IpProtocol
	if securityRuleInfo.IPProtocol == "-1" {
		securityRuleInfo.IPProtocol = "ALL"
		securityRuleInfo.FromPort = "-1"
		securityRuleInfo.ToPort = "-1"
	}
}

func ExtractIpPermissions(ipPermissions []*ec2.IpPermission, direction string) []irs.SecurityRuleInfo {
	var results []irs.SecurityRuleInfo

	for _, ip := range ipPermissions {

		// IPv4
		for _, ipv4 := range ip.IpRanges {
			cblogger.Debug("Inbound/Outbound information retrieval: ", *ip.IpProtocol)
			securityRuleInfo := irs.SecurityRuleInfo{
				Direction: direction, // "inbound | outbound"
				CIDR:      *ipv4.CidrIp,
			}
			cblogger.Debug(*ipv4.CidrIp)

			ExtractIpPermissionCommon(ip, &securityRuleInfo) // extract IP, port and protocol
			results = append(results, securityRuleInfo)
		}

		// IPv6
		for _, ipv6 := range ip.Ipv6Ranges {
			securityRuleInfo := irs.SecurityRuleInfo{
				Direction: direction, // "inbound | outbound"
				CIDR:      *ipv6.CidrIpv6,
			}
			cblogger.Debug(*ipv6.CidrIpv6)

			ExtractIpPermissionCommon(ip, &securityRuleInfo) // extract IP, port and protocol
			results = append(results, securityRuleInfo)
		}

		// references to an ELB or another security group
		for _, userIdGroup := range ip.UserIdGroupPairs {
			securityRuleInfo := irs.SecurityRuleInfo{
				Direction: direction, // "inbound | outbound"
				CIDR:      *userIdGroup.GroupId,
			}
			cblogger.Debug(*userIdGroup.UserId)

			ExtractIpPermissionCommon(ip, &securityRuleInfo) // extract IP, port and protocol
			results = append(results, securityRuleInfo)
		}

		// TODO: log rules that have neither IpRanges nor UserIdGroupPairs (unsupported forms)
	}

	return results
}

func (securityHandler *AwsSecurityHandler) DeleteSecurity(securityIID irs.IID) (bool, error) {
	cblogger.Infof("securityNameId : [%s]", securityIID.SystemId)

	securityID := securityIID.SystemId

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: securityIID.SystemId,
		CloudOSAPI:   "DeleteSecurityGroup()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	// Delete the security group.
	err := loopDeleteSecurityGroup(securityHandler.Client, &ec2.DeleteSecurityGroupInput{
		GroupId: aws.String(securityID),
	})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case "InvalidGroupId.Malformed":
				fallthrough
			case "InvalidGroup.NotFound":
				cblogger.Errorf("%s.", aerr.Message())
				return false, err
			}
		}
		cblogger.Errorf("Unable to get descriptions for security groups, %v.", err)
		return false, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("Successfully delete security group %q.", securityID)

	return true, nil
}

// loopDeleteSecurityGroup retries until the 'DependencyViolation' error is resolved.
func loopDeleteSecurityGroup(client *ec2.EC2, input *ec2.DeleteSecurityGroupInput) error {

	var err error

	maxRetryCnt := 40 // retry until 120s
	for i := 0; i < maxRetryCnt; i++ {
		_, err = client.DeleteSecurityGroup(input)
		if err == nil {
			return nil
		}
		if strings.Contains(err.Error(), "DependencyViolation") {
			time.Sleep(time.Second * 3)
		} else {
			return err
		}
	}
	return err
}

func (securityHandler *AwsSecurityHandler) AddRules(sgIID irs.IID, securityRules *[]irs.SecurityRuleInfo) (irs.SecurityInfo, error) {
	cblogger.Debugf("AddRules : SecurityNameId : [%s]", sgIID.SystemId)
	// check that the security group exists
	ruleInfo, err := securityHandler.GetSecurity(sgIID)
	if err != nil {
		cblogger.Error(err)
		return irs.SecurityInfo{}, err
	}
	cblogger.Debug("GetSecurity Result : ", ruleInfo)

	// add the rules
	securityInfo, err := securityHandler.ProcessAddRules(&sgIID.SystemId, securityRules)
	if err != nil {
		cblogger.Error(err)
		return irs.SecurityInfo{}, err
	}

	// return the final info
	return securityInfo, nil

}

func (securityHandler *AwsSecurityHandler) ProcessAddRules(newGroupId *string, securityRules *[]irs.SecurityRuleInfo) (irs.SecurityInfo, error) {
	var err error

	cblogger.Debug("Inbound security policy processing")
	// inbound rules
	var ipPermissions []*ec2.IpPermission
	for _, ip := range *securityRules {
		if ip.Direction != "inbound" {
			cblogger.Debug("==> Skipping security group that is not inbound: ", ip.Direction)
			continue
		}

		ipPermission := new(ec2.IpPermission)
		ipPermission.SetIpProtocol(ip.IPProtocol)

		if ip.FromPort != "" {
			if n, err := strconv.ParseInt(ip.FromPort, 10, 64); err == nil {
				ipPermission.SetFromPort(n)
			} else {
				cblogger.Error(ip.FromPort, "is not number!!")
				return irs.SecurityInfo{}, err
			}
		} else {
			// leave FromPort unset
		}

		if ip.ToPort != "" {
			if n, err := strconv.ParseInt(ip.ToPort, 10, 64); err == nil {
				ipPermission.SetToPort(n)
			} else {
				cblogger.Error(ip.ToPort, "is not number!!")
				return irs.SecurityInfo{}, err
			}
		} else {
			// leave ToPort unset
		}

		ipPermission.SetIpRanges([]*ec2.IpRange{
			(&ec2.IpRange{}).
				SetCidrIp(ip.CIDR),
		})

		ipPermissions = append(ipPermissions, ipPermission)
	}

	// only when there are inbound rules
	if len(ipPermissions) > 0 {
		cblogger.Debug("===> Final inbound policy to apply")
		cblogger.Debug(ipPermissions)

		// Add permissions to the security group
		_, err = securityHandler.Client.AuthorizeSecurityGroupIngress(&ec2.AuthorizeSecurityGroupIngressInput{
			GroupId:       newGroupId,
			IpPermissions: ipPermissions,
		})
		if err != nil {
			cblogger.Errorf("Unable to set security group %q ingress, %v", *newGroupId, err)
			return irs.SecurityInfo{}, err
		}

		cblogger.Info("Successfully set security group ingress")
	}

	cblogger.Debug("Outbound security policy processing")
	// outbound rules
	var ipPermissionsEgress []*ec2.IpPermission
	for _, ip := range *securityRules {
		if ip.Direction != "outbound" {
			cblogger.Debug("==> Skipping security group that is not outbound: ", ip.Direction)
			continue
		}

		ipPermission := new(ec2.IpPermission)
		ipPermission.SetIpProtocol(ip.IPProtocol)
		if ip.FromPort != "" {
			if n, err := strconv.ParseInt(ip.FromPort, 10, 64); err == nil {
				ipPermission.SetFromPort(n)
			} else {
				cblogger.Error(ip.FromPort, "is not number!!")
				return irs.SecurityInfo{}, err
			}
		} else {
			// leave FromPort unset
		}

		if ip.ToPort != "" {
			if n, err := strconv.ParseInt(ip.ToPort, 10, 64); err == nil {
				ipPermission.SetToPort(n)
			} else {
				cblogger.Error(ip.ToPort, "is not number!!")
				return irs.SecurityInfo{}, err
			}
		} else {
			// leave ToPort unset
		}

		ipPermission.SetIpRanges([]*ec2.IpRange{
			(&ec2.IpRange{}).
				SetCidrIp(ip.CIDR),
		})
		ipPermissionsEgress = append(ipPermissionsEgress, ipPermission)
	}

	// only when there are outbound rules
	if len(ipPermissionsEgress) > 0 {
		cblogger.Debug("===> Final outbound policy to apply")
		cblogger.Debug(ipPermissionsEgress)

		// Add permissions to the security group
		_, err = securityHandler.Client.AuthorizeSecurityGroupEgress(&ec2.AuthorizeSecurityGroupEgressInput{
			GroupId:       newGroupId,
			IpPermissions: ipPermissionsEgress,
		})
		if err != nil {
			cblogger.Errorf("Unable to set security group %q egress, %v", *newGroupId, err)
			return irs.SecurityInfo{}, err
		}

		cblogger.Info("Successfully set security group egress")
	}

	return securityHandler.GetSecurity(irs.IID{SystemId: *newGroupId})
}

func (securityHandler *AwsSecurityHandler) RemoveRules(sgIID irs.IID, securityRules *[]irs.SecurityRuleInfo) (bool, error) {
	cblogger.Debugf("RemoveRules : SecurityNameId : [%s]", sgIID.SystemId)

	// check that the security group exists
	ruleInfo, err := securityHandler.GetSecurity(sgIID)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}
	cblogger.Debug("GetSecurity Result : ", ruleInfo)

	// remove the rules
	_, err = securityHandler.ProcessRemoveRules(&sgIID.SystemId, securityRules)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	// return the final info
	return true, nil
}

func (securityHandler *AwsSecurityHandler) ProcessRemoveRules(newGroupId *string, securityRules *[]irs.SecurityRuleInfo) (irs.SecurityInfo, error) {
	var err error

	cblogger.Debug("Inbound security policy processing")
	// inbound rules
	var ipPermissions []*ec2.IpPermission
	for _, ip := range *securityRules {
		if ip.Direction != "inbound" {
			cblogger.Debug("==> Skipping security group that is not inbound: ", ip.Direction)
			continue
		}

		ipPermission := new(ec2.IpPermission)
		ipPermission.SetIpProtocol(ip.IPProtocol)

		if ip.FromPort != "" {
			if n, err := strconv.ParseInt(ip.FromPort, 10, 64); err == nil {
				ipPermission.SetFromPort(n)
			} else {
				cblogger.Error(ip.FromPort, "is not number!!")
				return irs.SecurityInfo{}, err
			}
		} else {
			// leave FromPort unset
		}

		if ip.ToPort != "" {
			if n, err := strconv.ParseInt(ip.ToPort, 10, 64); err == nil {
				ipPermission.SetToPort(n)
			} else {
				cblogger.Error(ip.ToPort, "is not number!!")
				return irs.SecurityInfo{}, err
			}
		} else {
			// leave ToPort unset
		}

		ipPermission.SetIpRanges([]*ec2.IpRange{
			(&ec2.IpRange{}).
				SetCidrIp(ip.CIDR),
		})

		ipPermissions = append(ipPermissions, ipPermission)
	}

	// only when there are inbound rules
	if len(ipPermissions) > 0 {
		cblogger.Debug("===> Final inbound policy to apply")
		cblogger.Debug(ipPermissions)

		// Add permissions to the security group
		_, err = securityHandler.Client.RevokeSecurityGroupIngress(&ec2.RevokeSecurityGroupIngressInput{
			GroupId:       newGroupId,
			IpPermissions: ipPermissions,
		})
		if err != nil {
			cblogger.Errorf("Unable to set security group %q ingress, %v", *newGroupId, err)
			return irs.SecurityInfo{}, err
		}

		cblogger.Info("Successfully set security group ingress")
	}

	cblogger.Debug("Outbound security policy processing")
	// outbound rules
	var ipPermissionsEgress []*ec2.IpPermission
	for _, ip := range *securityRules {
		if ip.Direction != "outbound" {
			cblogger.Debug("==> Skipping security group that is not outbound: ", ip.Direction)
			continue
		}

		ipPermission := new(ec2.IpPermission)
		ipPermission.SetIpProtocol(ip.IPProtocol)
		if ip.FromPort != "" {
			if n, err := strconv.ParseInt(ip.FromPort, 10, 64); err == nil {
				ipPermission.SetFromPort(n)
			} else {
				cblogger.Error(ip.FromPort, "is not number!!")
				return irs.SecurityInfo{}, err
			}
		} else {
			// leave FromPort unset
		}

		if ip.ToPort != "" {
			if n, err := strconv.ParseInt(ip.ToPort, 10, 64); err == nil {
				ipPermission.SetToPort(n)
			} else {
				cblogger.Error(ip.ToPort, "is not number!!")
				return irs.SecurityInfo{}, err
			}
		} else {
			// leave ToPort unset
		}

		ipPermission.SetIpRanges([]*ec2.IpRange{
			(&ec2.IpRange{}).
				SetCidrIp(ip.CIDR),
		})
		ipPermissionsEgress = append(ipPermissionsEgress, ipPermission)
	}

	// only when there are outbound rules
	if len(ipPermissionsEgress) > 0 {
		cblogger.Debug("===> Final outbound policy to apply")
		cblogger.Debug(ipPermissionsEgress)

		// Add permissions to the security group
		_, err = securityHandler.Client.RevokeSecurityGroupEgress(&ec2.RevokeSecurityGroupEgressInput{
			GroupId:       newGroupId,
			IpPermissions: ipPermissionsEgress,
		})
		if err != nil {
			cblogger.Errorf("Unable to set security group %q egress, %v", *newGroupId, err)
			return irs.SecurityInfo{}, err
		}

		cblogger.Info("Successfully set security group egress")
	}

	return securityHandler.GetSecurity(irs.IID{SystemId: *newGroupId})
}

func (securityHandler *AwsSecurityHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID
	input := &ec2.DescribeSecurityGroupsInput{
		GroupIds: []*string{
			nil,
		},
	}
	callLogInfo := GetCallLogScheme(securityHandler.Region, call.SECURITYGROUP, "ListIID", "DescribeSecurityGroups()")
	start := call.Start()

	result, err := securityHandler.Client.DescribeSecurityGroups(input)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return nil, err
	}
	calllogger.Info(call.String(callLogInfo))

	for _, securityGroup := range result.SecurityGroups {
		iid := irs.IID{SystemId: *securityGroup.GroupId}
		iidList = append(iidList, &iid)
	}

	return iidList, nil
}

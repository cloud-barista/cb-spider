// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by ETRI, 2022.10.
// Updated by ETRI, 2025.11.

package resources

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	// "github.com/davecgh/go-spew/spew"

	ncloud "github.com/NaverCloudPlatform/ncloud-sdk-go-v2/ncloud"
	vlb "github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vloadbalancer"
	vpc "github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vpc"
	vserver "github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vserver"

	// cidr "github.com/apparentlymart/go-cidr/cidr"

	cblog "github.com/cloud-barista/cb-log"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type NcpVpcNLBHandler struct {
	CredentialInfo idrv.CredentialInfo
	RegionInfo     idrv.RegionInfo
	VMClient       *vserver.APIClient
	VPCClient      *vpc.APIClient
	VLBClient      *vlb.APIClient
}

const (
	// NCP VPC Cloud LB type code : 'APPLICATION' | 'NETWORK' | 'NETWORK_PROXY'
	NcpNetworkLbType string = "NETWORK"

	// NCP VPC Cloud NLB network type code : 'PUBLIC' | 'PRIVATE' (Default: 'PUBLIC')
	NcpPublicLbType   string = "PUBLIC"
	NcpInternalLbType string = "PRIVATE"

	// NCP LB performance(throughput) type code : 'SMALL' | 'MEDIUM' | 'LARGE' (Default: 'SMALL')
	// You can only select 'SMALL' if the LB type is 'NETWORK' and the LB network type is 'PRIVATE'.
	DefaultThroughputType string = "SMALL"

	// NCP VPC Cloud default value for Listener and Health Monitor
	DefaultConnectionLimit        int32 = 60 // Min : 1, Max : 3600 sec(Dedicated LB : 1 ~ 480000). Default : 60 sec
	DefaultHealthCheckerInterval  int32 = 30 // Min: 5, Max: 300 (seconds). Default: 30 seconds
	DefaultHealthCheckerThreshold int32 = 2  // Min: 2, Max: 10. Default: 2

	LbTypeSubnetDefaultName string = "ncp-subnet-for-nlb"
)

const (
	nlbDeleteTimeout          = 25 * time.Minute
	nlbDeleteInterval         = 5 * time.Second
	nlbDeleteMaxErrors        = 3
	targetGroupDeleteTimeout  = 3 * time.Minute
	targetGroupDeleteInterval = 10 * time.Second
)

// errNcpNlbNotExist is returned when NCP has no NLB with the given number.
// The text keeps "not exist" so that Spider treats it as a not-found error.
var errNcpNlbNotExist = errors.New("the NLB does not exist on NCP VPC")

func init() {
	// cblog is a global variable.
	cblogger = cblog.GetLogger("NCP VPC NLBHandler")
}

// Note) Cloud-Barista supports only this case => [ LB : Listener : VMGroup : Health Checker = 1 : 1 : 1 : 1 ]
func (nlbHandler *NcpVpcNLBHandler) CreateNLB(nlbReqInfo irs.NLBInfo) (createNLB irs.NLBInfo, newErr error) {
	cblogger.Info("NPC VPC Cloud Driver: called CreateNLB()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", nlbReqInfo.IId.NameId, "CreateNLB()")

	if strings.EqualFold(nlbReqInfo.IId.NameId, "") {
		newErr := fmt.Errorf("Invalid NLB NameId!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}

	// Note) NCP VPC LB type code : 'APPLICATION' | 'NETWORK' | 'NETWORK_PROXY'
	networkTypeLb := NcpNetworkLbType

	// Note) Only valid if LB Type is Not a 'NETWORK' type.
	// Min : 1, Max : 3600 sec(Dedicated LB : 1 ~ 480000). Default : 60 sec
	timeOut := int32(nlbReqInfo.HealthChecker.Timeout)
	if timeOut == -1 {
		timeOut = DefaultConnectionLimit
	}
	if timeOut < 1 || timeOut > 3600 {
		return irs.NLBInfo{}, fmt.Errorf("Invalid Timeout value. Must be a number between 1 and 3600.") // According to the NCP VPC API document.
	}

	// Note) NCP VPC LB network type code : 'PUBLIC' | 'PRIVATE' (Default: 'PUBLIC')
	var lbNetType string
	if strings.EqualFold(nlbReqInfo.Type, "PUBLIC") || strings.EqualFold(nlbReqInfo.Type, "default") || strings.EqualFold(nlbReqInfo.Type, "") {
		lbNetType = NcpPublicLbType
	} else if strings.EqualFold(nlbReqInfo.Type, "INTERNAL") {
		lbNetType = NcpInternalLbType
	}

	ncpVPCInfo, err := nlbHandler.getNcpVpcInfo(nlbReqInfo.VpcIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the NPC VPC Info : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}

	// Caution!! : ### Need a Subnet for 'LB Only'('LB Type' Subnet) to create a LB
	lbTypeSubnetId, err := nlbHandler.getSubnetIdForNlbOnly(*ncpVPCInfo.VpcNo, lbNetType, false)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the SubnetId of LB Type subnet : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}

	cblogger.Infof("### ncpVPCInfo.Ipv4CidrBlock : [%s]", *ncpVPCInfo.Ipv4CidrBlock)
	// Note) VPC IP address ranges : /16~/28 in private IP range (10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16)

	// If LB Type subnet doesn't exist, create it
	if strings.EqualFold(lbTypeSubnetId, "") {
		cblogger.Info("LB Type subnet does not exist. Creating new subnet with conflict-free CIDR...")

		// Find available CIDR for NLB subnet
		availableCIDR, err := nlbHandler.findAvailableCIDRForNLBSubnet(*ncpVPCInfo.VpcNo, *ncpVPCInfo.Ipv4CidrBlock)
		if err != nil {
			newErr := fmt.Errorf("Failed to find available CIDR for NLB subnet: [%v]", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.NLBInfo{}, newErr
		}

		// Note) NCP VPC Subnet Name Max length : 30
		// LbTypeSubnetDefaultName : "ncp-subnet-for-nlb" => length : 21
		lbTypeSubnetName := LbTypeSubnetDefaultName + "-" + randSeq(8)
		cblogger.Infof("### Creating LB Type subnet [%s] with CIDR: %s", lbTypeSubnetName, availableCIDR)

		subnetReqInfo := irs.SubnetInfo{
			IId: irs.IID{
				NameId: lbTypeSubnetName,
			},
			IPv4_CIDR: availableCIDR,
		}

		// Create a 'LOADB' type of subnet ('LB Type' subnet for LB Only)
		ncpNlbSubnetInfo, err := nlbHandler.creatNcpSubnetForNlbOnly(irs.IID{SystemId: *ncpVPCInfo.VpcNo}, subnetReqInfo) // Waitting time Included
		if err != nil {
			newErr := fmt.Errorf("Failed to Create the 'LB Type' Subnet : [%v]", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.NLBInfo{}, newErr
		}
		cblogger.Infof("Successfully created LB Type subnet ID: [%s]", *ncpNlbSubnetInfo.SubnetNo)
		lbTypeSubnetId = *ncpNlbSubnetInfo.SubnetNo
	}

	// To Get Subnet No list
	subnetNoList := []*string{ncloud.String(lbTypeSubnetId)}

	// Note) SubnetNoList[] : Range constraints: Minimum range of 1. Maximum range of 2.
	if len(subnetNoList) < 1 || len(subnetNoList) > 2 {
		newErr := fmt.Errorf("SubnetNoList range constraints : Min. range of 1. Max. range of 2.")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}

	// Note) LB performance(throughput) type code : 'SMALL' | 'MEDIUM' | 'LARGE' (Default: 'SMALL')
	// You can only select 'SMALL' if the LB type is 'NETWORK' and the LB network type is 'PRIVATE'.
	throughputType := DefaultThroughputType
	lbReq := vlb.CreateLoadBalancerInstanceRequest{
		RegionCode:                  &nlbHandler.RegionInfo.Region,
		IdleTimeout:                 &timeOut,
		LoadBalancerNetworkTypeCode: &lbNetType,
		LoadBalancerTypeCode:        &networkTypeLb, // *** Required (Not Optional)
		LoadBalancerName:            &nlbReqInfo.IId.NameId,
		ThroughputTypeCode:          &throughputType,
		VpcNo:                       ncpVPCInfo.VpcNo, // *** Required (Not Optional)
		SubnetNoList:                subnetNoList,     // *** Required (Not Optional)
	}

	// ### LoadBalancerSubnetList > PublicIpInstanceNo
	// Caution!! : About Public IP instance number
	// It's only valid when loadBalancerNetworkTypeCode is 'PUBLIC'.
	// It can only be used in the 'SGN'(Singapore) and 'JPN'(Japan)region.
	// Default: A new public IP is created and assigned.

	// vserver.~
	// createPublicIpInstance()
	// disassociatePublicIpFromServerInstance()

	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.CreateLoadBalancerInstance(&lbReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Create New NLB : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if len(result.LoadBalancerInstanceList) < 1 {
		newErr := fmt.Errorf("Failed to Create New NLB. NLB does Not Exist!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	} else {
		cblogger.Info("Succeeded in Creating New NLB.")
	}

	newNlbIID := irs.IID{SystemId: *result.LoadBalancerInstanceList[0].LoadBalancerInstanceNo}
	_, err = nlbHandler.waitToGetNlbInfo(newNlbIID) // Wait until 'provisioningStatus' is "Running"
	if err != nil {
		newErr := fmt.Errorf("Failed to Wait For Creating the NLB. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}

	ncpVMGroupInfo, err := nlbHandler.CreateVMGroup(*ncpVPCInfo.VpcNo, nlbReqInfo)
	if err != nil {
		newErr := fmt.Errorf("Failed to Create the VMGroup. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}
	cblogger.Infof("# VMGroupNo : [%s]", *ncpVMGroupInfo.TargetGroupNo)

	cblogger.Info("#### Waiting for Provisioning the New VMGroup!!")
	time.Sleep(20 * time.Second)

	ncpListenerInfo, err := nlbHandler.CreateListener(newNlbIID.SystemId, nlbReqInfo, *ncpVMGroupInfo.TargetGroupNo)
	if err != nil {
		newErr := fmt.Errorf("Failed to Create the Listener. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}
	cblogger.Infof("# LoadBalancerListenerNo : [%s]", *ncpListenerInfo.LoadBalancerListenerNo)

	cblogger.Info("#### Waiting for Changing the NLB Settings!!")
	_, err = nlbHandler.waitToGetNlbInfo(newNlbIID) // Wait until 'provisioningStatus' is "Changing" -> "Running"
	if err != nil {
		newErr := fmt.Errorf("Failed to Wait For Changing the NLB. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}

	nlbInfo, err := nlbHandler.GetNLB(newNlbIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Created NLB Info. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}
	return nlbInfo, nil
}

func (nlbHandler *NcpVpcNLBHandler) ListNLB() ([]*irs.NLBInfo, error) {
	cblogger.Info("NPC VPC Cloud Driver: called ListNLB()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", "ListNLB()", "ListNLB()")

	lbReq := vlb.GetLoadBalancerInstanceListRequest{
		RegionCode: &nlbHandler.RegionInfo.Region, // CAUTION!! : Searching NLB Info by RegionCode (Not RegionNo)
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.GetLoadBalancerInstanceList(&lbReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Find NLB list from NCP VPC : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	var nlbInfoList []*irs.NLBInfo
	if len(result.LoadBalancerInstanceList) < 1 {
		cblogger.Info("# NLB does Not Exist!!")
	} else {
		for _, nlb := range result.LoadBalancerInstanceList {
			if nlb == nil {
				continue
			}
			nlbInfo, err := nlbHandler.mappingNlbInfo(*nlb)
			if err != nil {
				nlbID := ncloud.StringValue(nlb.LoadBalancerInstanceNo)
				if nlbHandler.isNLBGone(nlbID) {
					cblogger.Infof("The NLB [%s] is gone, so it is left out of the list", nlbID)
					continue
				}
				cblogger.Errorf("Failed to get the details of the NLB [%s] : [%v]", nlbID, err)
				nlbInfo = irs.NLBInfo{
					IId:          irs.IID{NameId: ncloud.StringValue(nlb.LoadBalancerName), SystemId: nlbID},
					VpcIID:       irs.IID{SystemId: ncloud.StringValue(nlb.VpcNo)},
					Type:         ncpNlbType(nlb),
					Scope:        "REGION",
					KeyValueList: []irs.KeyValue{{Key: nlbLookupErrorKey, Value: "failed to get the NLB details: " + err.Error()}},
				}
			}
			nlbInfoList = append(nlbInfoList, &nlbInfo)
		}
	}
	return nlbInfoList, nil
}

// nlbLookupErrorKey is the KeyValueList key that ListNLB sets on an NLB whose details could not be read.
const nlbLookupErrorKey = "LookupError"

// isNLBGone reports whether NCP no longer returns the NLB. Lookup errors are not treated as gone.
func (nlbHandler *NcpVpcNLBHandler) isNLBGone(nlbID string) bool {
	if nlbID == "" {
		return false
	}
	_, err := nlbHandler.getNcpNlbInfo(irs.IID{SystemId: nlbID})
	return errors.Is(err, errNcpNlbNotExist)
}

// ncpNlbType maps the NCP network type of an NLB to the Spider NLB type.
func ncpNlbType(nlb *vlb.LoadBalancerInstance) string {
	if nlb == nil || nlb.LoadBalancerNetworkType == nil {
		return ""
	}
	switch strings.ToUpper(ncloud.StringValue(nlb.LoadBalancerNetworkType.CodeName)) {
	case "PUBLIC":
		return "PUBLIC"
	case "PRIVATE":
		return "INTERNAL"
	}
	return ""
}

func (nlbHandler *NcpVpcNLBHandler) GetNLB(nlbIID irs.IID) (irs.NLBInfo, error) {
	cblogger.Info("NCP VPC Cloud Driver: called GetNLB()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", nlbIID.SystemId, "GetNLB()")

	if strings.EqualFold(nlbIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid NLB ID!!")
		cblogger.Error(newErr.Error())
		return irs.NLBInfo{}, newErr
	}

	ncpNlbInfo, err := nlbHandler.getNcpNlbInfo(nlbIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the NLB info from NCP VPC : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}

	nlbInfo, err := nlbHandler.mappingNlbInfo(*ncpNlbInfo)
	if err != nil {
		newErr := fmt.Errorf("Failed to Map the NLB Info : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.NLBInfo{}, newErr
	}

	return nlbInfo, nil
}

func (nlbHandler *NcpVpcNLBHandler) DeleteNLB(nlbIID irs.IID) (bool, error) {
	cblogger.Info("NCP VPC Cloud Driver: called DeleteNLB()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", nlbIID.SystemId, "DeleteNLB()")

	if strings.EqualFold(nlbIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid NLB ID!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	// Get the NLB first: its VPC and its own target groups are needed after the NLB is gone.
	ncpNlbInfo, err := nlbHandler.getNcpNlbInfo(nlbIID)
	if err != nil {
		LoggingError(callLogInfo, err)
		return false, err
	}
	vpcNo := ncloud.StringValue(ncpNlbInfo.VpcNo)
	tgList, err := nlbHandler.getNcpTargetGroupListWithVpcId(vpcNo)
	if err != nil {
		newErr := fmt.Errorf("failed to get the target groups of the NLB: %w", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	targetGroupNos := targetGroupNosOfNlb(tgList, nlbIID.SystemId)
	cblogger.Infof("# Target groups of the NLB [%s] : %v", nlbIID.SystemId, targetGroupNos)

	lbReq := vlb.DeleteLoadBalancerInstancesRequest{
		RegionCode:                 &nlbHandler.RegionInfo.Region,
		LoadBalancerInstanceNoList: []*string{ncloud.String(nlbIID.SystemId)},
		// ReturnPublicIpTogether: // It can only be used in the SGN(Singapore) and JPN(Japan) region. Default: 'true'
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.DeleteLoadBalancerInstances(&lbReq)
	if err != nil {
		newErr := fmt.Errorf("failed to delete the NLB: %w", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if !strings.EqualFold(ncloud.StringValue(result.ReturnMessage), "success") {
		newErr := fmt.Errorf("failed to delete the NLB: %s", ncloud.StringValue(result.ReturnMessage))
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	cblogger.Info("The NLB is being deleted.")

	// The target groups and the LB Type subnet cannot be deleted while the NLB still exists.
	if err := nlbHandler.waitForDelNlb(nlbIID); err != nil {
		newErr := fmt.Errorf("failed to wait for the NLB deletion: %w", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	// Cleanup the rest resources(VMGroup, LB Type subnet) of the NLB
	_, cleanErr := nlbHandler.CleanUpNLB(vpcNo, targetGroupNos)
	if cleanErr != nil {
		newErr := fmt.Errorf("failed to clean up the rest resources of the NLB: %w", cleanErr)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	return true, nil
}

func (nlbHandler *NcpVpcNLBHandler) AddVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (irs.VMGroupInfo, error) {
	cblogger.Info("NCP VPC Cloud Driver: called AddVMs()")

	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", nlbIID.SystemId, "AddVMs()")

	if strings.EqualFold(nlbIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid NLB ID!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMGroupInfo{}, newErr
	}

	nlbInfo, err := nlbHandler.GetNLB(nlbIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get NLB info!! [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMGroupInfo{}, newErr
	}

	vmHandler := NcpVpcVMHandler{
		RegionInfo: nlbHandler.RegionInfo,
		VMClient:   nlbHandler.VMClient,
	}

	var newVmIdList []*string
	if len(*vmIIDs) > 0 {
		for _, vmIID := range *vmIIDs {
			vmId, err := vmHandler.getVmIdByName(vmIID.NameId)
			if err != nil {
				newErr := fmt.Errorf("Failed to Get the VM ID with the VM Name : [%v]", err)
				cblogger.Error(newErr.Error())
				return irs.VMGroupInfo{}, newErr
			}
			newVmIdList = append(newVmIdList, ncloud.String(vmId)) // ncloud.String func(v string) *string
		}
	} else {
		newErr := fmt.Errorf("Failded to Find any VM NameId to Add to the VMGroup!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMGroupInfo{}, newErr
	}

	addReq := vlb.AddTargetRequest{
		RegionCode:    &nlbHandler.RegionInfo.Region,
		TargetGroupNo: &nlbInfo.VMGroup.CspID,
		TargetNoList:  newVmIdList,
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.AddTarget(&addReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Add the VM to the Target Group : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMGroupInfo{}, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if *result.TotalRows < 1 {
		newErr := fmt.Errorf("Failed to Add Any VM to the Target Group!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMGroupInfo{}, newErr
	} else {
		cblogger.Info("Succeeded in Adding New VM to the Target Group.")
	}

	cblogger.Info("#### Waiting for Changing the NLB Settings!!")
	_, err = nlbHandler.waitToGetNlbInfo(nlbIID) // Wait until 'provisioningStatus' is "Changing" -> "Running"
	if err != nil {
		newErr := fmt.Errorf("Failed to Wait For Changing the NLB. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMGroupInfo{}, newErr
	}

	newVMGroupNlbInfo, err := nlbHandler.GetNLB(nlbIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get NLB info!! [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMGroupInfo{}, newErr
	}

	return newVMGroupNlbInfo.VMGroup, nil
}

func (nlbHandler *NcpVpcNLBHandler) RemoveVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (bool, error) {
	cblogger.Info("NCP VPC Cloud Driver: called RemoveVMs()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", nlbIID.SystemId, "RemoveVMs()")

	if strings.EqualFold(nlbIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid NLB ID!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	nlbInfo, err := nlbHandler.GetNLB(nlbIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get NLB info!! [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	vmHandler := NcpVpcVMHandler{
		RegionInfo: nlbHandler.RegionInfo,
		VMClient:   nlbHandler.VMClient,
	}

	var vmIdList []*string
	if len(*vmIIDs) > 0 {
		for _, vmIID := range *vmIIDs {
			vmId, err := vmHandler.getVmIdByName(vmIID.NameId)
			if err != nil {
				newErr := fmt.Errorf("Failed to Get the VM ID with the VM Name : [%v]", err)
				cblogger.Error(newErr.Error())
				return false, newErr
			}
			vmIdList = append(vmIdList, ncloud.String(vmId)) // ncloud.String func(v string) *string
		}
	} else {
		newErr := fmt.Errorf("Failed to Find any VM NameId to Remove from the VMGroup!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	removeReq := vlb.RemoveTargetRequest{
		RegionCode:    &nlbHandler.RegionInfo.Region,
		TargetGroupNo: &nlbInfo.VMGroup.CspID,
		TargetNoList:  vmIdList,
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.RemoveTarget(&removeReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Remove the VM frome the VMGroup : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if !strings.EqualFold(*result.ReturnMessage, "success") {
		newErr := fmt.Errorf("Failed to Remove the VM from the VMGroup!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	} else {
		cblogger.Info("Succeeded in Removing the VM from the VMGroup!!")
	}

	cblogger.Info("#### Waiting for Changing the NLB Settings!!")
	_, err = nlbHandler.waitToGetNlbInfo(nlbIID) // Wait until 'provisioningStatus' is "Changing" -> "Running"
	if err != nil {
		newErr := fmt.Errorf("Failed to Wait For Changing the NLB. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	return true, nil

}

func (nlbHandler *NcpVpcNLBHandler) GetVMGroupHealthInfo(nlbIID irs.IID) (irs.HealthInfo, error) {
	cblogger.Info("NCP VPC Cloud Driver: called GetVMGroupHealthInfo()")
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", nlbIID.SystemId, "GetVMGroupHealthInfo()")

	if strings.EqualFold(nlbIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid NLB ID!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.HealthInfo{}, newErr
	}

	nlbInfo, err := nlbHandler.GetNLB(nlbIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get NLB info!! [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.HealthInfo{}, newErr
	}

	vmMemberList, err := nlbHandler.getNcpTargetVMList(nlbInfo.VMGroup.CspID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get VM Member list. [%v]", err)
		cblogger.Error(newErr.Error())
		return irs.HealthInfo{}, newErr
	}

	var vmGroupHealthInfo irs.HealthInfo
	if len(vmMemberList) > 0 {
		var allVMs []irs.IID
		var healthVMs []irs.IID
		var unHealthVMs []irs.IID

		vmHandler := NcpVpcVMHandler{
			RegionInfo: nlbHandler.RegionInfo,
			VMClient:   nlbHandler.VMClient,
		}

		for _, member := range vmMemberList {
			vm, err := vmHandler.getNcpVMInfo(*member.TargetNo)
			if err != nil {
				newErr := fmt.Errorf("Failed to Get the NCP VM Info with Target No. [%v]", err)
				cblogger.Error(newErr.Error())
				LoggingError(callLogInfo, newErr)
				return irs.HealthInfo{}, newErr
			}

			allVMs = append(allVMs, irs.IID{NameId: *vm.ServerName, SystemId: *vm.ServerInstanceNo}) // Caution : Not 'VM Member ID' but 'VM System ID'

			// HealthCheckStatus : UP(Health UP), DOWN(Health DOWN), UNUSED(Health UNUSED)
			if strings.EqualFold(*member.HealthCheckStatus.Code, "UP") {
				cblogger.Infof("### [%s] is Healthy VM.", *vm.ServerInstanceNo)
				healthVMs = append(healthVMs, irs.IID{NameId: *vm.ServerName, SystemId: *vm.ServerInstanceNo})
			} else {
				cblogger.Infof("### [%s] is Unhealthy VM.", *vm.ServerInstanceNo)
				unHealthVMs = append(unHealthVMs, irs.IID{NameId: *vm.ServerName, SystemId: *vm.ServerInstanceNo}) // In case of "INACTIVE", ...
			}
		}

		vmGroupHealthInfo = irs.HealthInfo{
			AllVMs:       &allVMs,
			HealthyVMs:   &healthVMs,
			UnHealthyVMs: &unHealthVMs,
		}
		return vmGroupHealthInfo, nil
	} else {
		return irs.HealthInfo{}, nil
	}
}

func (nlbHandler *NcpVpcNLBHandler) CreateVMGroup(vpcId string, nlbReqInfo irs.NLBInfo) (*vlb.TargetGroup, error) {
	cblogger.Info("NCP VPC Cloud Driver: called CreateVMGroup()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", "CreateVMGroup()", "CreateVMGroup()")

	// REST API and Resource Constraints Ref :
	// https://api.ncloud-docs.com/docs/en/networking-vloadbalancer-targetgroup-createtargetgroup

	if strings.EqualFold(vpcId, "") {
		newErr := fmt.Errorf("Invalid VPC ID!!")
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	vmGroupPort, err := strconv.Atoi(nlbReqInfo.VMGroup.Port)
	if err != nil {
		newErr := fmt.Errorf("Invalid VMGroup Port. : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	if vmGroupPort < 1 || vmGroupPort > 65535 {
		newErr := fmt.Errorf("Invalid VMGroup Port.(Must be between 1 and 65535)")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	int32vmGroupPort := int32(vmGroupPort)

	// # The available protocol types for VM Group of NCP LB
	// Network Load Balancer : TCP / UDP
	// Network Proxy Load Balancer : PROXY_TCP
	// Application Load Balancer : HTTP / HTTPS
	// # Caution!! : The UDP protocol can only be used in the SGN(Singapore) and JPN(Japan) region.
	vmGroupProtocol := strings.ToUpper(nlbReqInfo.VMGroup.Protocol)
	switch vmGroupProtocol {
	case "TCP", "UDP":
		cblogger.Infof("# VMGroup Protocol : [%s]", vmGroupProtocol)
	default:
		newErr := fmt.Errorf("Invalid VMGroup Protocol Type. NCP VPC 'Network' Type LB VMGroup supports only TCP or UDP protocol!!") // According to the NCP VPC API document
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	healthCheckPort, err := strconv.Atoi(nlbReqInfo.HealthChecker.Port)
	if err != nil {
		newErr := fmt.Errorf("Invalid HealthChecker Port. : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	if healthCheckPort < 1 || healthCheckPort > 65535 {
		newErr := fmt.Errorf("Invalid HealthChecker Port.(Must be between 1 and 65535)")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	int32healthCheckPort := int32(healthCheckPort)

	// # The selectable health check protocol type is limited, depending on the VM Group protocol type.
	// TCP / PROXY_TCP : TCP
	// HTTP / HTTPS : HTTP / HTTPS
	healthCheckProtocol := strings.ToUpper(nlbReqInfo.HealthChecker.Protocol)
	if strings.EqualFold(vmGroupProtocol, "TCP") || strings.EqualFold(vmGroupProtocol, "PROXY_TCP") {
		if strings.EqualFold(healthCheckProtocol, "TCP") {
			cblogger.Infof("# HealthChecker Protocol : [%s]", healthCheckProtocol)
		} else {
			newErr := fmt.Errorf("Invalid HealthChecker Protocol Type!! (Must be 'TCP', when VMGroup Protocol is 'TCP' or 'PROXY_TCP' for NCP VPC Cloud.)")
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return nil, newErr
		}
	}
	if strings.EqualFold(vmGroupProtocol, "HTTP") || strings.EqualFold(vmGroupProtocol, "HTTPS") {
		if strings.EqualFold(healthCheckProtocol, "HTTP") || strings.EqualFold(healthCheckProtocol, "HTTPS") {
			cblogger.Infof("# HealthChecker Protocol : [%s]", healthCheckProtocol)
		} else {
			newErr := fmt.Errorf("Invalid HealthChecker Protocol Type!! (Must be 'HTTP' or 'HTTPS', when VMGroup Protocol is 'HTTP' or 'HTTPS' for NCP VPC Cloud.)")
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return nil, newErr
		}
	}

	// Note!! : Range constraints: Min: 5, Max: 300 (seconds), Default: 30 seconds
	healthCheckCycle := int32(nlbReqInfo.HealthChecker.Interval)
	if healthCheckCycle == -1 {
		healthCheckCycle = DefaultHealthCheckerInterval
	}
	if healthCheckCycle < 5 || healthCheckCycle > 300 {
		return nil, fmt.Errorf("Invalid HealthChecker Interval value. Must be a number between 5 and 300 seconds.") // According to the NCP VPC API document.
	}

	// Note!! : Range constraints: Min: 2, Max: 10, Default: 2
	healthCheckThreshold := int32(nlbReqInfo.HealthChecker.Threshold)
	if healthCheckThreshold == -1 {
		healthCheckThreshold = DefaultHealthCheckerThreshold
	}
	if healthCheckThreshold < 2 || healthCheckThreshold > 10 {
		return nil, fmt.Errorf("Invalid HealthChecker Threshold value. Must be a number between 2 and 10.") // According to the NCP VPC API document.
	}

	// To get TargetNoList
	vmHandler := NcpVpcVMHandler{
		RegionInfo: nlbHandler.RegionInfo,
		VMClient:   nlbHandler.VMClient,
	}

	var targetNoList []*string
	if len(*nlbReqInfo.VMGroup.VMs) > 0 {
		for _, vmIID := range *nlbReqInfo.VMGroup.VMs {
			vmId, err := vmHandler.getVmIdByName(vmIID.NameId)
			if err != nil {
				newErr := fmt.Errorf("Failed to Get the VM ID with the VM Name : [%v]", err)
				cblogger.Error(newErr.Error())
				return nil, newErr
			}
			targetNoList = append(targetNoList, ncloud.String(vmId)) // ncloud.String func(v string) *string
		}
	}

	// Note : TargetGroupProtocolTypeCode
	// Network Load Balancer : 'TCP' / 'UDP'
	// Network Proxy Load Balancer : 'PROXY_TCP'
	// Application Load Balancer : 'HTTP' / 'HTTPS'
	// ### The 'UDP' protocol can only be used in the SGN(Singapore) and JPN(Japan) region.
	targetGroupReq := vlb.CreateTargetGroupRequest{
		RegionCode:                  &nlbHandler.RegionInfo.Region,
		TargetGroupPort:             &int32vmGroupPort, // Caution!! : Range constraints: Min: 1, Max: 65534
		TargetGroupProtocolTypeCode: &vmGroupProtocol,  // *** Required (Not Optional)
		HealthCheckCycle:            &healthCheckCycle, // Caution!! : Range constraints: Min: 5, Max: 300 (seconds), Default: 30 seconds
		HealthCheckPort:             &int32healthCheckPort,
		HealthCheckProtocolTypeCode: &healthCheckProtocol,  // *** Required (Not Optional)
		HealthCheckUpThreshold:      &healthCheckThreshold, // Caution!! : Range constraints: Min: 2, Max: 10, Default: 2
		TargetNoList:                targetNoList,
		VpcNo:                       &vpcId, // *** Required (Not Optional)
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.CreateTargetGroup(&targetGroupReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Create New TargetGroup : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if len(result.TargetGroupList) < 1 {
		newErr := fmt.Errorf("Failed to Create New TargetGroup. TargetGroup does Not Exist!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	} else {
		cblogger.Info("Succeeded in Creating New TargetGroup.")
	}

	return result.TargetGroupList[0], nil
}

func (nlbHandler *NcpVpcNLBHandler) DeleteVMGroup(vmGroupId string) (bool, error) {
	cblogger.Info("NCP VPC Cloud Driver: called DeleteNLB()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", vmGroupId, "DeleteNcpVMGroup()")

	if strings.EqualFold(vmGroupId, "") {
		newErr := fmt.Errorf("Invalid VMGroup ID!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	vmGroupNoList := []*string{ncloud.String(vmGroupId)}
	vmGroupReq := vlb.DeleteTargetGroupsRequest{
		RegionCode:        &nlbHandler.RegionInfo.Region,
		TargetGroupNoList: vmGroupNoList,
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.DeleteTargetGroups(&vmGroupReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Delete the VMGroup : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if !strings.EqualFold(*result.ReturnMessage, "success") {
		newErr := fmt.Errorf("Failed to Delete the VMGroup!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	} else {
		cblogger.Info("Succeeded in Deleting the VMGroup.")
	}

	return true, nil
}

func (nlbHandler *NcpVpcNLBHandler) CreateListener(nlbId string, nlbReqInfo irs.NLBInfo, vmGroupNo string) (*vlb.LoadBalancerListener, error) {
	cblogger.Info("NHN Cloud Driver: called CreateListener()")
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", nlbReqInfo.IId.NameId, "CreateListener()")

	if strings.EqualFold(nlbId, "") {
		newErr := fmt.Errorf("Invalid NLB ID!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	portNum, err := strconv.Atoi(nlbReqInfo.Listener.Port)
	if err != nil {
		newErr := fmt.Errorf("Invalid Listener Port. : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	if portNum < 1 || portNum > 65535 {
		newErr := fmt.Errorf("Invalid Listener Port.(Must be between 1 and 65535)")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	listenerProtocol := strings.ToUpper(nlbReqInfo.Listener.Protocol)
	switch listenerProtocol {
	case "TCP", "UDP":
		cblogger.Infof("# Listener Protocol : [%s]", listenerProtocol)
	default:
		newErr := fmt.Errorf("Invalid Listener Protocol Type. NCP VPC 'Network' Type LB Listener supports only TCP or UDP protocol!!") // According to the NCP VPC API document
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	int32PortNum := int32(portNum)
	listenerReq := vlb.CreateLoadBalancerListenerRequest{
		RegionCode:             &nlbHandler.RegionInfo.Region,
		LoadBalancerInstanceNo: &nlbId,            // *** Required (Not Optional)
		Port:                   &int32PortNum,     // *** Required (Not Optional)
		ProtocolTypeCode:       &listenerProtocol, // *** Required (Not Optional)
		TargetGroupNo:          &vmGroupNo,        // *** Required (Not Optional)
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.CreateLoadBalancerListener(&listenerReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Create New Listener : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if len(result.LoadBalancerListenerList) < 1 {
		newErr := fmt.Errorf("Failed to Create New Listener. Listener does Not Exist!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	} else {
		cblogger.Info("Succeeded in Creating New Listener.")
	}

	return result.LoadBalancerListenerList[0], nil
}

func (nlbHandler *NcpVpcNLBHandler) GetListenerInfo(listenerId string, loadBalancerId string) (*irs.ListenerInfo, error) {
	cblogger.Info("NCP VPC Cloud Driver: called GetListenerInfo()")

	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", listenerId, "GetListenerInfo()")

	if strings.EqualFold(listenerId, "") {
		newErr := fmt.Errorf("Invalid Listener ID!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	listenerReq := vlb.GetLoadBalancerListenerListRequest{
		RegionCode:             &nlbHandler.RegionInfo.Region, // *** Required (Not Optional)
		LoadBalancerInstanceNo: &loadBalancerId,               // *** Required (Not Optional)
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.GetLoadBalancerListenerList(&listenerReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Find Listener list from NCP VPC : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	var listenerInfo *irs.ListenerInfo
	if len(result.LoadBalancerListenerList) < 1 {
		cblogger.Info("### Listener does Not Exist!!")
	} else {
		for _, listener := range result.LoadBalancerListenerList {
			if strings.EqualFold(*listener.LoadBalancerListenerNo, listenerId) {
				ncpListenerInfo, err := nlbHandler.mappingListenerInfo(*listener)
				if err != nil {
					newErr := fmt.Errorf("Failed to Map NLB Listener lnfo. : [%v]", err)
					cblogger.Error(newErr.Error())
					LoggingError(callLogInfo, newErr)
					return nil, newErr
				}
				listenerInfo = &ncpListenerInfo
				break
			}
		}
	}
	return listenerInfo, nil
}

func (nlbHandler *NcpVpcNLBHandler) GetVMGroupInfo(nlb vlb.LoadBalancerInstance) (irs.VMGroupInfo, error) {
	cblogger.Info("NCP VPC Cloud Driver: called GetVMGroupInfo()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", *nlb.LoadBalancerInstanceNo, "GetVMGroupInfo()")

	if strings.EqualFold(*nlb.VpcNo, "") {
		newErr := fmt.Errorf("Invalid LoadBalancer VPC No.!!")
		cblogger.Error(newErr.Error())
		return irs.VMGroupInfo{}, newErr
	}

	// Note : Cloud-Barista supports only this case => [ LB : Listener : VM Group : Health Checker = 1 : 1 : 1 : 1 ]
	ncpTargetGroupList, err := nlbHandler.getNcpTargetGroupListWithVpcId(*nlb.VpcNo)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get NCP TargetGroup List with the VPC ID. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMGroupInfo{}, newErr
	}
	ncpTargetGroup := targetGroupOfNlb(ncpTargetGroupList, ncloud.StringValue(nlb.LoadBalancerInstanceNo))
	if ncpTargetGroup == nil {
		newErr := fmt.Errorf("no target group is applied to the NLB %s", ncloud.StringValue(nlb.LoadBalancerInstanceNo))
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMGroupInfo{}, newErr
	}

	// Initialize empty VM list
	emptyVMs := []irs.IID{}
	vmGroupInfo := irs.VMGroupInfo{
		Protocol: *ncpTargetGroup.TargetGroupProtocolType.Code,
		Port:     strconv.FormatInt(int64(*ncpTargetGroup.TargetGroupPort), 10),
		CspID:    *ncpTargetGroup.TargetGroupNo,
		VMs:      &emptyVMs,
	}

	targetVmList, err := nlbHandler.getNcpTargetVMList(*ncpTargetGroup.TargetGroupNo)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get NCP VPC Target Members. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMGroupInfo{}, newErr
	}

	if len(targetVmList) > 0 {
		vmHandler := NcpVpcVMHandler{
			RegionInfo: nlbHandler.RegionInfo,
			VMClient:   nlbHandler.VMClient,
		}

		var vmIIds []irs.IID
		for _, member := range targetVmList {
			vm, err := vmHandler.getNcpVMInfo(*member.TargetNo)
			if err != nil {
				newErr := fmt.Errorf("Failed to Get the NCP VM Info with Target No. [%v]", err)
				cblogger.Error(newErr.Error())
				LoggingError(callLogInfo, newErr)
				return irs.VMGroupInfo{}, newErr
			}

			vmIIds = append(vmIIds, irs.IID{
				NameId:   *vm.ServerName,
				SystemId: *vm.ServerInstanceNo,
			})
		}
		vmGroupInfo.VMs = &vmIIds
	} else {
		cblogger.Info("The VMGroup does Not have any VM Member!!")
	}

	keyValueList := []irs.KeyValue{
		{Key: "AlgorithmType", Value: *ncpTargetGroup.AlgorithmType.CodeName},
		{Key: "TargetType", Value: *ncpTargetGroup.TargetType.CodeName},
	}
	vmGroupInfo.KeyValueList = keyValueList

	return vmGroupInfo, nil
}

func (nlbHandler *NcpVpcNLBHandler) GetHealthCheckerInfo(nlb vlb.LoadBalancerInstance) (irs.HealthCheckerInfo, error) {
	cblogger.Info("NCP VPC Cloud Driver: called GetHealthCheckerInfo()")

	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", *nlb.LoadBalancerInstanceNo, "GetHealthCheckerInfo()")

	if strings.EqualFold(*nlb.VpcNo, "") {
		newErr := fmt.Errorf("Invalid LoadBalancer VPC No.!!")
		cblogger.Error(newErr.Error())
		return irs.HealthCheckerInfo{}, newErr
	}

	// Note : Cloud-Barista supports only this case => [ LB : Listener : VM Group : Health Checker = 1 : 1 : 1 : 1 ]
	ncpTargetGroupList, err := nlbHandler.getNcpTargetGroupListWithVpcId(*nlb.VpcNo)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get NCP TargetGroup List with the VPC ID. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.HealthCheckerInfo{}, newErr
	}
	ncpTargetGroup := targetGroupOfNlb(ncpTargetGroupList, ncloud.StringValue(nlb.LoadBalancerInstanceNo))
	if ncpTargetGroup == nil {
		newErr := fmt.Errorf("no target group is applied to the NLB %s", ncloud.StringValue(nlb.LoadBalancerInstanceNo))
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.HealthCheckerInfo{}, newErr
	}

	healthCheckerInfo := irs.HealthCheckerInfo{
		Protocol: *ncpTargetGroup.HealthCheckProtocolType.Code,
		Port:     strconv.FormatInt(int64(*ncpTargetGroup.HealthCheckPort), 10),
		Interval: int(*ncpTargetGroup.HealthCheckCycle),
		// Timeout: int,
		Threshold: int(*ncpTargetGroup.HealthCheckUpThreshold),
		CspID:     *ncpTargetGroup.TargetGroupNo,
	}
	return healthCheckerInfo, nil
}

func (nlbHandler *NcpVpcNLBHandler) getNcpTargetGroupListWithVpcId(vpcId string) ([]*vlb.TargetGroup, error) {
	cblogger.Info("NCP VPC Cloud Driver: called getNcpTargetGroupListWithVpcId()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", vpcId, "getNcpTargetGroupListWithVpcId()")

	if strings.EqualFold(vpcId, "") {
		newErr := fmt.Errorf("Invalid VPC ID!!")
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	targetGroupReq := vlb.GetTargetGroupListRequest{
		RegionCode: &nlbHandler.RegionInfo.Region,
		VpcNo:      &vpcId,
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.GetTargetGroupList(&targetGroupReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Find TargetGroup List from NCP VPC : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if *result.TotalRows < 1 {
		cblogger.Info("### TargetGroup does Not Exist!!")
	}

	return result.TargetGroupList, nil
}

// Get VM Members of the NLB with the targetGroupId
func (nlbHandler *NcpVpcNLBHandler) getNcpTargetVMList(targetGroupId string) ([]*vlb.Target, error) {
	cblogger.Info("NCP VPC Cloud Driver: called getNcpTargetVMList()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", targetGroupId, "getNcpTargetVMList()")

	if strings.EqualFold(targetGroupId, "") {
		newErr := fmt.Errorf("Invalid TargetGroup ID!!")
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	targetReq := vlb.GetTargetListRequest{
		RegionCode:    &nlbHandler.RegionInfo.Region,
		TargetGroupNo: &targetGroupId,
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.GetTargetList(&targetReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Find Target List from NCP VPC : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if len(result.TargetList) < 1 {
		cblogger.Info("### The VMGroup does Not have any VM Member!!")
		return nil, nil // Caution!!
	}

	return result.TargetList, nil
}

// getNcpVpcInfo finds the VPC by its CSP ID (vpcNo) in vpcIID.SystemId, which holds the CSP ID for
// both VPCs created by Spider and VPCs registered from the CSP. For a registered VPC, NameId also
// holds the CSP ID, not the CSP name, so a lookup by name fails there. The name is used only when
// no SystemId is given.
func (nlbHandler *NcpVpcNLBHandler) getNcpVpcInfo(vpcIID irs.IID) (*vpc.Vpc, error) {
	if vpcIID.SystemId == "" {
		return nlbHandler.getNcpVpcInfoWithName(vpcIID.NameId)
	}
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", vpcIID.SystemId, "GetVpcDetail()")
	vpcInfoReq := vpc.GetVpcDetailRequest{
		RegionCode: &nlbHandler.RegionInfo.Region,
		VpcNo:      &vpcIID.SystemId,
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VPCClient.V2Api.GetVpcDetail(&vpcInfoReq)
	if err != nil {
		newErr := fmt.Errorf("failed to get the VPC %s from NCP: %w", vpcIID.SystemId, err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)
	if len(result.VpcList) < 1 {
		return nil, fmt.Errorf("VPC %s not found", vpcIID.SystemId)
	}
	return result.VpcList[0], nil
}

func (nlbHandler *NcpVpcNLBHandler) getNcpVpcInfoWithName(vpcName string) (*vpc.Vpc, error) {
	cblogger.Info("NCP VPC Cloud Driver: called getNcpVpcInfoWithName()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", vpcName, "getNcpVpcInfoWithName()")

	if strings.EqualFold(vpcName, "") {
		newErr := fmt.Errorf("Invalid VPC Name!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	vpcListReq := vpc.GetVpcListRequest{
		RegionCode: &nlbHandler.RegionInfo.Region,
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VPCClient.V2Api.GetVpcList(&vpcListReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get VPC List from NCP VPC : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if len(result.VpcList) < 1 {
		cblogger.Info("### VPC does Not Exist!!")
	} else {
		for _, vpc := range result.VpcList {
			if strings.EqualFold(*vpc.VpcName, vpcName) {
				return vpc, nil
			}
		}
	}

	return nil, fmt.Errorf("Failed to Find VPC Info with the name.")
}

// Get SubnetId for 'LB Only' subnet('LB Type' subnet)
//   - lbNetType: 'PUBLIC' | 'PRIVATE' => only an LB Type subnet of the same subnet type is selected.
//     (A VPC may also have LB Type subnets created by other services, ex) NKS Cluster creates
//     both PRIVATE and PUBLIC LB Type subnets. Using a PRIVATE LB subnet for a PUBLIC LB fails with
//     '1200044: The subnet type is invalid.')
//     For 'PRIVATE', any LB Type subnet is used as a fallback (subnets created by this driver are 'PUBLIC').
//     "" => any subnet type.
//   - nlbOwnedOnly: true => only the subnet created by this NLB driver (name prefix: LbTypeSubnetDefaultName),
//     ex) when deleting the LB Type subnet, so that LB subnets of other services are not deleted.
func (nlbHandler *NcpVpcNLBHandler) getSubnetIdForNlbOnly(vpcId string, lbNetType string, nlbOwnedOnly bool) (string, error) {
	cblogger.Info("NCP VPC Cloud Driver: called getSubnetIdForNlbOnly()")

	vpcHandler := NcpVpcVPCHandler{
		RegionInfo: nlbHandler.RegionInfo,
		VPCClient:  nlbHandler.VPCClient,
	}

	subnetInfoList, err := vpcHandler.ListSubnet(&vpcId)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get SubnetList with the VPC No. : [%v]", err)
		cblogger.Error(newErr.Error())
		return "", newErr
	}

	if len(subnetInfoList) < 1 {
		newErr := fmt.Errorf("### The VPC has No Subnet!!")
		cblogger.Error(newErr.Error())
		return "", newErr
	}

	subnetId := selectLbTypeSubnetId(subnetInfoList, lbNetType, nlbOwnedOnly)
	cblogger.Infof("### LB Type subnet for LB network type [%s] (NLB owned only: %v) : [%s]", lbNetType, nlbOwnedOnly, subnetId)
	return subnetId, nil
}

// selectLbTypeSubnetId selects an LB Type subnet from the subnet list (cf. getSubnetIdForNlbOnly).
func selectLbTypeSubnetId(subnetInfoList []*irs.SubnetInfo, lbNetType string, nlbOwnedOnly bool) string {
	// Ex) KeyValue : "UsageType" => "{code:GEN,codeName:General}" or "{code:LOADB,codeName:LoadBalancer Only}"
	//                "SubnetType" => "{code:PUBLIC,codeName:Public}" or "{code:PRIVATE,codeName:Private}"
	//     due to irs.StructToKeyValueList(subnet)
	kvValue := func(subnetInfo *irs.SubnetInfo, key string) string {
		for _, keyInfo := range subnetInfo.KeyValueList {
			if strings.EqualFold(keyInfo.Key, key) {
				return keyInfo.Value
			}
		}
		return ""
	}

	var matchedId, fallbackId string
	for _, subnetInfo := range subnetInfoList {
		if subnetInfo == nil || !strings.Contains(kvValue(subnetInfo, "UsageType"), "LOADB") {
			continue
		}
		if nlbOwnedOnly && !strings.HasPrefix(subnetInfo.IId.NameId, LbTypeSubnetDefaultName) {
			continue
		}
		if lbNetType == "" || strings.Contains(kvValue(subnetInfo, "SubnetType"), "code:"+lbNetType) {
			if matchedId == "" {
				matchedId = subnetInfo.IId.SystemId
			}
		} else if fallbackId == "" {
			fallbackId = subnetInfo.IId.SystemId
		}
	}

	if matchedId == "" && strings.EqualFold(lbNetType, NcpInternalLbType) {
		matchedId = fallbackId
	}
	return matchedId
}

func (nlbHandler *NcpVpcNLBHandler) waitToGetNlbInfo(nlbIID irs.IID) (bool, error) {
	cblogger.Info("NCP VPC Cloud Driver: called waitToGetNlbInfo()")

	if strings.EqualFold(nlbIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid NLB ID!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	curRetryCnt := 0
	maxRetryCnt := 1000
	for {
		curRetryCnt++
		nlbStatus, err := nlbHandler.getNcpNlbStatus(nlbIID)
		if err != nil {
			newErr := fmt.Errorf("Failed to Get the NLB Provisioning Status : [%v]", err)
			cblogger.Error(newErr.Error())
			return false, newErr
		} else if strings.EqualFold(nlbStatus, "Running") {
			return true, nil
		}
		time.Sleep(5 * time.Second)
		if curRetryCnt > maxRetryCnt {
			return false, fmt.Errorf("Failed to Create the NLB. Exceeded maximum retry count %d", maxRetryCnt)
		}
	}
}

// waitForDelNlb waits until the NLB is gone or 'Terminated'.
// A few transient API errors in a row are tolerated.
func (nlbHandler *NcpVpcNLBHandler) waitForDelNlb(nlbIID irs.IID) error {
	cblogger.Info("NCP VPC Cloud Driver: called waitForDelNlb()")

	deadline := time.Now().Add(nlbDeleteTimeout)
	errCount := 0
	for {
		ncpNlbInfo, err := nlbHandler.getNcpNlbInfo(nlbIID)
		if err != nil {
			if errors.Is(err, errNcpNlbNotExist) {
				return nil
			}
			errCount++
			if errCount >= nlbDeleteMaxErrors {
				return err
			}
		} else {
			errCount = 0
			status := ncloud.StringValue(ncpNlbInfo.LoadBalancerInstanceStatusName)
			cblogger.Infof("### NLB Status : [%s]", status)
			if strings.EqualFold(status, "Terminated") {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the NLB %s is not deleted after %v", nlbIID.SystemId, nlbDeleteTimeout)
		}
		time.Sleep(nlbDeleteInterval)
	}
}

// NCP VPC 'LoadBalancerInstanceStatusName' : Creating, Running, Changing, Terminating, Terminated, Repairing
func (nlbHandler *NcpVpcNLBHandler) getNcpNlbStatus(nlbIID irs.IID) (string, error) {
	cblogger.Info("NCP VPC Cloud Driver: called getNcpNlbStatus()")
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", nlbIID.SystemId, "getNcpNlbStatus()")

	if strings.EqualFold(nlbIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid NLB ID!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}

	ncpNlbInfo, err := nlbHandler.getNcpNlbInfo(nlbIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the NCP VPC NLB info!! [%v]", err)
		cblogger.Debug(newErr.Error())
		return "", newErr
	}

	cblogger.Infof("### NLB Status : [%s]", *ncpNlbInfo.LoadBalancerInstanceStatusName)
	return *ncpNlbInfo.LoadBalancerInstanceStatusName, nil
}

func (nlbHandler *NcpVpcNLBHandler) getNcpNlbInfo(nlbIID irs.IID) (*vlb.LoadBalancerInstance, error) {
	cblogger.Info("NCP VPC Cloud Driver: called getNcpNlbInfo()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", nlbIID.SystemId, "getNcpNlbInfo()")

	if strings.EqualFold(nlbIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid NLB ID!!")
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	lbReq := vlb.GetLoadBalancerInstanceDetailRequest{
		RegionCode:             &nlbHandler.RegionInfo.Region, // CAUTION!! : Searching NLB Info by RegionCode (Not RegionNo)
		LoadBalancerInstanceNo: &nlbIID.SystemId,
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.GetLoadBalancerInstanceDetail(&lbReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the NLB Info from NCP VPC : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if len(result.LoadBalancerInstanceList) < 1 {
		cblogger.Debug(errNcpNlbNotExist.Error())
		return nil, errNcpNlbNotExist
	}

	return result.LoadBalancerInstanceList[0], nil
}

func (nlbHandler *NcpVpcNLBHandler) getNcpNlbListWithVpcId(vpcId *string) ([]*vlb.LoadBalancerInstance, error) {
	cblogger.Info("NPC VPC Cloud Driver: called getNcpNlbListWithVpcId()")

	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", "getNcpNlbListWithVpcId()", "getNcpNlbListWithVpcId()")

	if strings.EqualFold(*vpcId, "") {
		newErr := fmt.Errorf("Invalid VPC ID!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	lbReq := vlb.GetLoadBalancerInstanceListRequest{
		RegionCode: &nlbHandler.RegionInfo.Region,
		VpcNo:      vpcId,
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.GetLoadBalancerInstanceList(&lbReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Find NLB list from NCP VPC : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	return result.LoadBalancerInstanceList, nil
}

// Only When any Subnet exists already(because of NetworkACLNo)
// Creat a Subnet for 'LB Only'('LB Type' Subnet)
func (nlbHandler *NcpVpcNLBHandler) creatNcpSubnetForNlbOnly(vpcIID irs.IID, subnetReqInfo irs.SubnetInfo) (*vpc.Subnet, error) {
	cblogger.Info("NCP VPC Cloud Driver: called creatNcpSubnetForNlbOnly()!")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Zone, call.VPCSUBNET, subnetReqInfo.IId.NameId, "creatNcpSubnetForNlbOnly()")

	if strings.EqualFold(vpcIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid VPC SystemId!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	vpcHandler := NcpVpcVPCHandler{
		RegionInfo: nlbHandler.RegionInfo,
		VPCClient:  nlbHandler.VPCClient,
	}
	// Check if the SubnetName Exists
	subnetInfoList, err := vpcHandler.ListSubnet(&vpcIID.SystemId)
	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(callLogInfo, err)
		// return irs.VPCInfo{}, err    // Caution!!
	}

	for _, subnet := range subnetInfoList {
		if strings.EqualFold(subnet.IId.NameId, subnetReqInfo.IId.NameId) {
			newErr := fmt.Errorf("Subnet with the name [%s] exists already!!", subnetReqInfo.IId.NameId)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return nil, newErr
		}
	}

	// Get the Default NetworkACL No. of the VPC
	netAclNo, getNoErr := vpcHandler.getDefaultNetworkAclNo(vpcIID)
	if getNoErr != nil {
		newErr := fmt.Errorf("Failed to Get Network ACL No of the VPC : [%v]", getNoErr)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	// Note : subnetUsageType : 'GEN' (general) | 'LOADB' (Load balancer only) | 'BM' (Bare metal only)
	subnetUsageType := "LOADB"
	ncpSubnetInfo, err := vpcHandler.CreateSubnet(vpcIID, netAclNo, &subnetUsageType, subnetReqInfo)
	if err != nil {
		newErr := fmt.Errorf("Failed to Create the Subnet for NLB Only : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	cblogger.Infof("New Subnet Name : [%s]", *ncpSubnetInfo.SubnetName)

	subnetStatus, err := vpcHandler.waitForCreateSubnet(ncpSubnetInfo.SubnetNo)
	if err != nil {
		newErr := fmt.Errorf("Failed to Wait for Creating the subnet : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	cblogger.Infof("### Subnet Status : [%s]", subnetStatus)

	return ncpSubnetInfo, nil
}

// Clean up the VMGroup and LB Type subnet
// CleanUpNLB deletes the target groups of a deleted NLB and, if no NLB is left in the VPC,
// the LB Type subnet created by this driver.
// Only the given target groups are deleted: other NLBs in the VPC have their own.
func (nlbHandler *NcpVpcNLBHandler) CleanUpNLB(vpcId string, targetGroupNos []string) (bool, error) {
	cblogger.Info("NCP VPC Cloud Driver: called CleanUpNLB()")
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", vpcId, "CleanUpNLB()")

	if strings.EqualFold(vpcId, "") {
		newErr := fmt.Errorf("invalid VPC ID")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	if err := nlbHandler.deleteTargetGroups(vpcId, targetGroupNos); err != nil {
		LoggingError(callLogInfo, err)
		return false, err
	}

	ncpNlbList, err := nlbHandler.getNcpNlbListWithVpcId(&vpcId)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get NCP NLB List with the VPC ID. [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	nlbCount := len(ncpNlbList)
	cblogger.Infof("# NLB Count : [%d]", nlbCount)

	// #### Note!!
	// If the deleted LB was the last one to delete, Need to delete the 'LB Type' Subnet.
	if nlbCount == 0 {
		lbTypeSubnetId, err := nlbHandler.getSubnetIdForNlbOnly(vpcId, "", true) // only the subnet created by this NLB driver
		if err != nil {
			newErr := fmt.Errorf("Failed to Get the SubnetId of LB Type subnet : [%v]", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return false, newErr
		}
		if lbTypeSubnetId == "" {
			// ex) the NLB used an LB Type subnet of another service (NKS Cluster): do not delete it
			cblogger.Info("# No LB Type subnet created by the NLB driver. Skip deleting the LB Type subnet.")
			return true, nil
		}

		cblogger.Info("# Start to Delete the LB Type Subnet!!")
		vpcHandler := NcpVpcVPCHandler{
			RegionInfo: nlbHandler.RegionInfo,
			VPCClient:  nlbHandler.VPCClient,
		}
		result, removeErr := vpcHandler.RemoveSubnet(irs.IID{SystemId: vpcId}, irs.IID{SystemId: lbTypeSubnetId})
		if removeErr != nil {
			newErr := fmt.Errorf("Failed to Delete the LB Type Subnet : [%v]", removeErr)
			cblogger.Error(newErr.Error())
			return false, newErr
		}
		if result {
			cblogger.Info("Succeeded in Deleting the LB Type subnet.")
			return true, nil
		}
	}

	return true, nil
}

// deleteTargetGroups deletes the given target groups of the VPC.
// Right after an NLB is gone, NCP may still refuse to delete its target group for a while,
// so it retries until targetGroupDeleteTimeout. A target group that is already gone is skipped.
func (nlbHandler *NcpVpcNLBHandler) deleteTargetGroups(vpcId string, targetGroupNos []string) error {
	if len(targetGroupNos) == 0 {
		cblogger.Info("# No target group to delete.")
		return nil
	}
	deadline := time.Now().Add(targetGroupDeleteTimeout)
	for {
		tgList, err := nlbHandler.getNcpTargetGroupListWithVpcId(vpcId)
		if err == nil {
			remaining := remainingTargetGroupNos(tgList, targetGroupNos)
			if len(remaining) == 0 {
				return nil
			}
			req := vlb.DeleteTargetGroupsRequest{
				RegionCode:        &nlbHandler.RegionInfo.Region,
				TargetGroupNoList: ncloud.StringList(remaining),
			}
			var result *vlb.DeleteTargetGroupsResponse
			result, err = nlbHandler.VLBClient.V2Api.DeleteTargetGroups(&req)
			if err == nil && strings.EqualFold(ncloud.StringValue(result.ReturnMessage), "success") {
				cblogger.Infof("Succeeded in deleting the target groups %v.", remaining)
				return nil
			}
			if err == nil {
				err = fmt.Errorf("unexpected return message: %s", ncloud.StringValue(result.ReturnMessage))
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("failed to delete the target groups %v: %w", targetGroupNos, err)
		}
		cblogger.Infof("The target groups %v are not deleted yet, retrying: %v", targetGroupNos, err)
		time.Sleep(targetGroupDeleteInterval)
	}
}

// targetGroupNosOfNlb returns the numbers of the target groups applied to the NLB.
func targetGroupNosOfNlb(tgList []*vlb.TargetGroup, nlbNo string) []string {
	var nos []string
	for _, tg := range tgList {
		if tg != nil && nlbNo != "" && ncloud.StringValue(tg.LoadBalancerInstanceNo) == nlbNo {
			nos = append(nos, ncloud.StringValue(tg.TargetGroupNo))
		}
	}
	return nos
}

// remainingTargetGroupNos returns the given target group numbers that are still in the list.
func remainingTargetGroupNos(tgList []*vlb.TargetGroup, targetGroupNos []string) []string {
	var remaining []string
	for _, no := range targetGroupNos {
		for _, tg := range tgList {
			if tg != nil && ncloud.StringValue(tg.TargetGroupNo) == no {
				remaining = append(remaining, no)
				break
			}
		}
	}
	return remaining
}

// targetGroupOfNlb returns the target group applied to the NLB, or nil.
// Cloud-Barista supports only this case => [ LB : Listener : VM Group : Health Checker = 1 : 1 : 1 : 1 ]
func targetGroupOfNlb(tgList []*vlb.TargetGroup, nlbNo string) *vlb.TargetGroup {
	for _, tg := range tgList {
		if tg != nil && nlbNo != "" && ncloud.StringValue(tg.LoadBalancerInstanceNo) == nlbNo {
			return tg
		}
	}
	return nil
}

// NCP LB resource Def. : https://api.ncloud-docs.com/docs/en/common-vapidatatype-loadbalancerinstance
func (nlbHandler *NcpVpcNLBHandler) mappingNlbInfo(nlb vlb.LoadBalancerInstance) (irs.NLBInfo, error) {
	cblogger.Info("NCP VPC Cloud Driver: called mappingNlbInfo()")

	if strings.EqualFold(ncloud.StringValue(nlb.LoadBalancerInstanceNo), "") {
		newErr := fmt.Errorf("Invalid LoadBalancer Instance Info!!")
		cblogger.Error(newErr.Error())
		return irs.NLBInfo{}, newErr
	}

	nlbType := ncpNlbType(&nlb)

	convertedTime, err := convertTimeFormat(ncloud.StringValue(nlb.CreateDate))
	if err != nil {
		newErr := fmt.Errorf("Failed to Convert the Time Format!!")
		cblogger.Error(newErr.Error())
		return irs.NLBInfo{}, newErr
	}

	nlbInfo := irs.NLBInfo{
		IId: irs.IID{
			NameId:   ncloud.StringValue(nlb.LoadBalancerName),
			SystemId: ncloud.StringValue(nlb.LoadBalancerInstanceNo),
		},
		VpcIID: irs.IID{
			SystemId: ncloud.StringValue(nlb.VpcNo),
		},
		Type:         nlbType,
		Scope:        "REGION",
		CreatedTime:  convertedTime,
		KeyValueList: irs.StructToKeyValueList(nlb),
	}

	if len(nlb.LoadBalancerListenerNoList) > 0 {
		// Caution : If Get Listener info during Changing settings of a NLB., makes an Error.
		if strings.EqualFold(ncloud.StringValue(nlb.LoadBalancerInstanceStatusName), "Changing") {
			cblogger.Info("### The NLB is being Changed Settings Now. Try again after finishing the changing processes.")
		} else {
			// Note : It is assumed that there is only one listener in the LB.
			listenerInfo, err := nlbHandler.GetListenerInfo(ncloud.StringValue(nlb.LoadBalancerListenerNoList[0]), ncloud.StringValue(nlb.LoadBalancerInstanceNo))
			if err != nil {
				newErr := fmt.Errorf("Failed to Get the Listener Info : [%v]", err)
				cblogger.Error(newErr.Error())
				return irs.NLBInfo{}, newErr
			}
			// GetListenerInfo returns nil when the listener is not listed (e.g. while the NLB is created or deleted).
			if listenerInfo == nil {
				listenerInfo = &irs.ListenerInfo{}
			}
			if len(nlb.LoadBalancerIpList) > 0 { // the IP is created with the LB, but may be absent while the LB is created or deleted
				listenerInfo.IP = ncloud.StringValue(nlb.LoadBalancerIpList[0])
			}
			nlbInfo.Listener = *listenerInfo

			listenerKeyValue := irs.KeyValue{Key: "ListenerId", Value: ncloud.StringValue(nlb.LoadBalancerListenerNoList[0])}
			nlbInfo.KeyValueList = append(nlbInfo.KeyValueList, listenerKeyValue)

			vmGroupInfo, err := nlbHandler.GetVMGroupInfo(nlb)
			if err != nil {
				newErr := fmt.Errorf("Failed to Get VMGroup Info from the NLB. [%v]", err)
				cblogger.Error(newErr.Error())
				// return irs.NLBInfo{}, newErr
			}
			nlbInfo.VMGroup = vmGroupInfo

			healthCheckerInfo, err := nlbHandler.GetHealthCheckerInfo(nlb)
			if err != nil {
				newErr := fmt.Errorf("Failed to Get HealthChecker Info. from the NLB. [%v]", err)
				cblogger.Error(newErr.Error())
				return irs.NLBInfo{}, newErr
			}
			nlbInfo.HealthChecker = healthCheckerInfo

			monitorKeyValue := irs.KeyValue{Key: "HealthCheckerId", Value: nlbInfo.HealthChecker.CspID}
			nlbInfo.KeyValueList = append(nlbInfo.KeyValueList, monitorKeyValue)
		}
	}

	// nlbInfo.KeyValueList = keyValueList
	return nlbInfo, nil
}

func (nlbHandler *NcpVpcNLBHandler) mappingListenerInfo(listener vlb.LoadBalancerListener) (irs.ListenerInfo, error) {
	cblogger.Info("NCP VPC Cloud Driver: called mappingListenerInfo()")

	if strings.EqualFold(*listener.LoadBalancerListenerNo, "") {
		newErr := fmt.Errorf("Invalid LoadBalancer Listener Info!!")
		cblogger.Error(newErr.Error())
		return irs.ListenerInfo{}, newErr
	}

	if *listener.Port < 1 || *listener.Port > 65535 {
		newErr := fmt.Errorf("Invalid Listener Port.(Must be between 1 and 65535)")
		cblogger.Error(newErr.Error())
		return irs.ListenerInfo{}, newErr
	}

	listenerInfo := irs.ListenerInfo{
		Protocol:     *listener.ProtocolType.Code,
		Port:         strconv.FormatInt(int64(*listener.Port), 10),
		CspID:        *listener.LoadBalancerListenerNo,
		KeyValueList: irs.StructToKeyValueList(listener),
	}

	return listenerInfo, nil
}

// Note!! : Will be decided later if we would support bellow methoeds or not.
// ------ Frontend Control
func (nlbHandler *NcpVpcNLBHandler) ChangeListener(nlbIID irs.IID, listener irs.ListenerInfo) (irs.ListenerInfo, error) {

	return irs.ListenerInfo{}, fmt.Errorf("Does not support yet!!")
}

// ------ Backend Control
func (nlbHandler *NcpVpcNLBHandler) ChangeVMGroupInfo(nlbIID irs.IID, vmGroup irs.VMGroupInfo) (irs.VMGroupInfo, error) {

	return irs.VMGroupInfo{}, fmt.Errorf("Does not support yet!!")
}

func (nlbHandler *NcpVpcNLBHandler) ChangeHealthCheckerInfo(nlbIID irs.IID, healthChecker irs.HealthCheckerInfo) (irs.HealthCheckerInfo, error) {

	return irs.HealthCheckerInfo{}, fmt.Errorf("Does not support yet!!")
}

func (nlbHandler *NcpVpcNLBHandler) ListIID() ([]*irs.IID, error) {
	cblogger.Info("NPC VPC Cloud Driver: called nlbHandler ListIID()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", "ListIID()", "ListIID()")

	lbReq := vlb.GetLoadBalancerInstanceListRequest{
		RegionCode: &nlbHandler.RegionInfo.Region, // CAUTION!! : Searching NLB Info by RegionCode (Not RegionNo)
	}
	callLogStart := call.Start()
	result, err := nlbHandler.VLBClient.V2Api.GetLoadBalancerInstanceList(&lbReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Find NLB list from NCP VPC : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	var iidList []*irs.IID
	if len(result.LoadBalancerInstanceList) < 1 {
		cblogger.Debug("### NLB does Not Exist!!")
		return nil, nil
	} else {
		for _, nlb := range result.LoadBalancerInstanceList {
			var iid irs.IID
			iid.NameId = *nlb.LoadBalancerName
			iid.SystemId = *nlb.LoadBalancerInstanceNo

			iidList = append(iidList, &iid)
		}
	}
	return iidList, nil
}

// Finds an available CIDR block for NLB subnet within the given VPC CIDR
// that doesn't conflict with existing subnets
func (nlbHandler *NcpVpcNLBHandler) findAvailableCIDRForNLBSubnet(vpcId string, vpcCIDR string) (string, error) {
	cblogger.Info("NCP VPC Cloud Driver: called findAvailableCIDRForNLBSubnet()")
	InitLog()
	callLogInfo := GetCallLogScheme(nlbHandler.RegionInfo.Region, "NETWORKLOADBALANCE", vpcId, "findAvailableCIDRForNLBSubnet()")

	if strings.EqualFold(vpcId, "") {
		newErr := fmt.Errorf("Invalid VPC ID")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}

	// Get existing subnet list
	vpcHandler := NcpVpcVPCHandler{
		RegionInfo: nlbHandler.RegionInfo,
		VPCClient:  nlbHandler.VPCClient,
	}
	subnetInfoList, err := vpcHandler.ListSubnet(&vpcId)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Subnet List: %v", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}

	// Collect existing subnet CIDRs
	existingCIDRs := make([]string, 0)
	for _, subnet := range subnetInfoList {
		existingCIDRs = append(existingCIDRs, subnet.IPv4_CIDR)
	}

	// Parse VPC CIDR
	_, vpcNet, err := net.ParseCIDR(vpcCIDR)
	if err != nil {
		newErr := fmt.Errorf("Failed to Parse VPC CIDR [%s]: %v", vpcCIDR, err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}

	// NLB subnet requires /28 (16 IP addresses)
	nlbSubnetMask := 28

	// Generate candidate CIDR blocks within the VPC range
	candidateCIDRs, err := nlbHandler.generateCandidateCIDRs(vpcNet, nlbSubnetMask)
	if err != nil {
		newErr := fmt.Errorf("Failed to Generate Candidate CIDRs: %v", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}

	// Find first available CIDR that doesn't conflict with existing subnets
	for _, candidateCIDR := range candidateCIDRs {
		if !nlbHandler.isCIDRConflict(candidateCIDR, existingCIDRs) {
			cblogger.Infof("Found available CIDR for NLB subnet: %s", candidateCIDR)
			return candidateCIDR, nil
		}
	}

	newErr := fmt.Errorf("No available CIDR block found for NLB subnet in VPC %s", vpcCIDR)
	cblogger.Error(newErr.Error())
	LoggingError(callLogInfo, newErr)
	return "", newErr
}

// Generates candidate CIDR blocks within the VPC network
func (nlbHandler *NcpVpcNLBHandler) generateCandidateCIDRs(vpcNet *net.IPNet, subnetMask int) ([]string, error) {
	cblogger.Info("NCP VPC Cloud Driver: called generateCandidateCIDRs()")

	candidates := make([]string, 0)

	// Get VPC network size
	vpcOnes, vpcBits := vpcNet.Mask.Size()
	if vpcOnes > subnetMask {
		return nil, fmt.Errorf("VPC mask /%d is larger than required subnet mask /%d", vpcOnes, subnetMask)
	}

	// Calculate number of possible subnets
	subnetCount := 1 << uint(subnetMask-vpcOnes)

	// Calculate subnet size
	subnetSize := 1 << uint(vpcBits-subnetMask)

	// Generate candidate CIDRs
	baseIP := vpcNet.IP
	for i := 0; i < subnetCount; i++ {
		// Calculate subnet IP
		subnetIP := make(net.IP, len(baseIP))
		copy(subnetIP, baseIP)

		// Add offset
		offset := i * subnetSize
		addOffset(subnetIP, offset)

		// Check if subnet IP is within VPC range
		if vpcNet.Contains(subnetIP) {
			candidateCIDR := fmt.Sprintf("%s/%d", subnetIP.String(), subnetMask)
			candidates = append(candidates, candidateCIDR)
		}
	}

	cblogger.Infof("Generated %d candidate CIDRs", len(candidates))
	return candidates, nil
}

// Adds offset to IP address
func addOffset(ip net.IP, offset int) {
	for i := len(ip) - 1; i >= 0 && offset > 0; i-- {
		current := int(ip[i]) + offset
		ip[i] = byte(current & 0xFF)
		offset = current >> 8
	}
}

// Checks if candidate CIDR conflicts with any existing CIDRs
func (nlbHandler *NcpVpcNLBHandler) isCIDRConflict(candidateCIDR string, existingCIDRs []string) bool {
	cblogger.Debug("Checking CIDR conflict for:", candidateCIDR)

	_, candidateNet, err := net.ParseCIDR(candidateCIDR)
	if err != nil {
		cblogger.Error("Failed to parse candidate CIDR:", err)
		return true
	}

	for _, existingCIDR := range existingCIDRs {
		_, existingNet, err := net.ParseCIDR(existingCIDR)
		if err != nil {
			cblogger.Warn("Failed to parse existing CIDR:", existingCIDR, err)
			continue
		}

		// Check if networks overlap
		if nlbHandler.networksOverlap(candidateNet, existingNet) {
			cblogger.Debugf("CIDR conflict detected: %s overlaps with %s", candidateCIDR, existingCIDR)
			return true
		}
	}

	return false
}

// Checks if two networks overlap
func (nlbHandler *NcpVpcNLBHandler) networksOverlap(net1, net2 *net.IPNet) bool {
	// Check if net1 contains net2's network address or vice versa
	return net1.Contains(net2.IP) || net2.Contains(net1.IP)
}

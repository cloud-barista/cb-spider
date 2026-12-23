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
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	taglib "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/tag/v20180813"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"

	tencentError "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
)

type TencentSecurityHandler struct {
	Region    idrv.RegionInfo
	Client    *vpc.Client
	TagClient *taglib.Client
}

type RuleAction string

const (
	Add    RuleAction = "Add"
	Remove RuleAction = "Remove"
)

//https://intl.cloud.tencent.com/document/product/213/34272
//https://intl.cloud.tencent.com/ko/document/api/215/36083
/*
TODO: support more port forms; currently a comma is an error.
    Port rules: comma (,) / dash (-) / ALL
Port: A single port number, or a port range in the format of “8000-8010”. The Port field is accepted only if the value of the Protocol field is TCP or UDP. Otherwise Protocol and Port are mutually exclusive.
Action : ACCEPT or DROP
*/
// On Tencent, all traffic is rejected by default if no rules are set
// CB Spider's default outbound is all open, so open all egress by default: CreateSecurityGroupWithPolicies
// then apply the user's policies: CreateSecurityGroupPolicies
// Only one direction (Ingress or Egress) is allowed per API request in Tencent Cloud
func (securityHandler *TencentSecurityHandler) CreateSecurity(securityReqInfo irs.SecurityReqInfo) (irs.SecurityInfo, error) {
	cblogger.Infof("securityReqInfo : ", securityReqInfo)
	//=================================================
	// Prevent duplicate names (required by cb-spider)
	//=================================================
	isExist, errExist := securityHandler.isExist(securityReqInfo.IId.NameId)
	if errExist != nil {
		cblogger.Error(errExist)
		return irs.SecurityInfo{}, errExist
	}
	if isExist {
		return irs.SecurityInfo{}, errors.New("A SecurityGroup with the name " + securityReqInfo.IId.NameId + " already exists.")
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: securityReqInfo.IId.NameId,
		CloudOSAPI:   "CreateSecurityGroupWithPolicies()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	defaultEgressRequest := vpc.NewCreateSecurityGroupWithPoliciesRequest()
	defaultEgressRequest.GroupName = common.StringPtr(securityReqInfo.IId.NameId)
	defaultEgressRequest.GroupDescription = common.StringPtr(securityReqInfo.IId.NameId) // error if empty

	// The default outbound is all open but Tencent blocks all, so open the ports.
	egressSecurityGroupPolicySet := &vpc.SecurityGroupPolicySet{}
	egressSecurityGroupPolicy := new(vpc.SecurityGroupPolicy)
	egressSecurityGroupPolicy.Protocol = common.StringPtr("ALL")
	egressSecurityGroupPolicy.CidrBlock = common.StringPtr("0.0.0.0/0") // TODO: confirm whether this is needed
	egressSecurityGroupPolicy.Action = common.StringPtr("accept")
	egressSecurityGroupPolicy.Port = common.StringPtr("ALL")
	egressSecurityGroupPolicySet.Egress = append(egressSecurityGroupPolicySet.Egress, egressSecurityGroupPolicy)

	defaultEgressRequest.SecurityGroupPolicySet = egressSecurityGroupPolicySet

	callLogStart := call.Start()
	defaultEgressResponse, err := securityHandler.Client.CreateSecurityGroupWithPolicies(defaultEgressRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		cblogger.Debug(defaultEgressRequest)
		return irs.SecurityInfo{}, err
	}

	cblogger.Debug(defaultEgressResponse.ToJsonString())
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug("Security Policy Processing")
	securityGroupPolicyIngressSet := &vpc.SecurityGroupPolicySet{}
	securityGroupPolicyEgressSet := &vpc.SecurityGroupPolicySet{}

	// Separate Ingress and Egress requests because Tencent Cloud rejects simultaneous creation
	if securityReqInfo.SecurityRules != nil {
		for _, curPolicy := range *securityReqInfo.SecurityRules {
			securityGroupPolicy := new(vpc.SecurityGroupPolicy)
			securityGroupPolicy.Protocol = common.StringPtr(curPolicy.IPProtocol)
			//securityGroupPolicy.CidrBlock = common.StringPtr("0.0.0.0/0")
			securityGroupPolicy.CidrBlock = common.StringPtr(curPolicy.CIDR)
			securityGroupPolicy.Action = common.StringPtr("accept")

			// Set "ALL" if port range contains "-"
			if curPolicy.FromPort == "-1" || curPolicy.ToPort == "-1" {
				securityGroupPolicy.Port = common.StringPtr("ALL")
			} else if curPolicy.ToPort != "" && curPolicy.ToPort != curPolicy.FromPort {
				securityGroupPolicy.Port = common.StringPtr(curPolicy.FromPort + "-" + curPolicy.ToPort)
			} else {
				securityGroupPolicy.Port = common.StringPtr(curPolicy.FromPort)
			}

			if strings.EqualFold(curPolicy.Direction, "inbound") {
				securityGroupPolicyIngressSet.Ingress = append(securityGroupPolicyIngressSet.Ingress, securityGroupPolicy)
			} else {
				securityGroupPolicyEgressSet.Egress = append(securityGroupPolicyEgressSet.Egress, securityGroupPolicy)
			}
		}
	}

	callLogInfo.CloudOSAPI = "CreateSecurityGroupPolicies()"

	// Ingress request
	if len(securityGroupPolicyIngressSet.Ingress) > 0 {
		ingressRequest := vpc.NewCreateSecurityGroupPoliciesRequest()
		ingressRequest.SecurityGroupId = common.StringPtr(*defaultEgressResponse.Response.SecurityGroup.SecurityGroupId)
		ingressRequest.SecurityGroupPolicySet = securityGroupPolicyIngressSet

		callLogStart = call.Start()
		ingressResponse, err := securityHandler.Client.CreateSecurityGroupPolicies(ingressRequest)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Error(err)
			cblogger.Debug(ingressRequest)
			return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(*defaultEgressResponse.Response.SecurityGroup.SecurityGroupId, err)
		}
		cblogger.Debug(ingressResponse.ToJsonString())
		callogger.Info(call.String(callLogInfo))
	}

	// Egress request
	if len(securityGroupPolicyEgressSet.Egress) > 0 {
		egressRequest := vpc.NewCreateSecurityGroupPoliciesRequest()
		egressRequest.SecurityGroupId = common.StringPtr(*defaultEgressResponse.Response.SecurityGroup.SecurityGroupId)
		egressRequest.SecurityGroupPolicySet = securityGroupPolicyEgressSet

		callLogStart = call.Start()
		egressResponse, err := securityHandler.Client.CreateSecurityGroupPolicies(egressRequest)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Error(err)
			cblogger.Debug(egressRequest)
			return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(*defaultEgressResponse.Response.SecurityGroup.SecurityGroupId, err)
		}
		cblogger.Debug(egressResponse.ToJsonString())
		callogger.Info(call.String(callLogInfo))
	}

	securityInfo, errSecurity := securityHandler.GetSecurity(irs.IID{SystemId: *defaultEgressResponse.Response.SecurityGroup.SecurityGroupId})
	if errSecurity != nil {
		cblogger.Error(errSecurity)
		return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(*defaultEgressResponse.Response.SecurityGroup.SecurityGroupId, errSecurity)
	}

	securityInfo.IId.NameId = securityReqInfo.IId.NameId

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	for _, tag := range securityReqInfo.TagList {
		createTagReq := taglib.NewCreateTagRequest()
		createTagReq.TagKey = common.StringPtr(tag.Key)
		createTagReq.TagValue = common.StringPtr(tag.Value)
		_, err := securityHandler.TagClient.CreateTag(createTagReq)
		if err != nil && !isTencentTagDuplicate(err) {
			cblogger.Errorf("createTag failed: %v", err)
			// Rollback: Delete created SecurityGroup
			_, delErr := securityHandler.DeleteSecurity(irs.IID{
				SystemId: *defaultEgressResponse.Response.SecurityGroup.SecurityGroupId,
			})
			if delErr != nil {
				cblogger.Errorf("rollback failed (DeleteSecurity): %v", delErr)
				return irs.SecurityInfo{}, fmt.Errorf("createTag error: %w (rollback also failed: %v)", err, delErr)
			}
			cblogger.Info("SecurityGroup rolled back successfully due to createTag failure")
			return irs.SecurityInfo{}, fmt.Errorf("createTag error: %w (SecurityGroup rolled back)", err)
		}

		attachTagReq := taglib.NewAttachResourcesTagRequest()
		attachTagReq.ServiceType = common.StringPtr("cvm")
		attachTagReq.ResourcePrefix = common.StringPtr("sg")
		attachTagReq.ResourceRegion = common.StringPtr(securityHandler.Region.Region)
		attachTagReq.ResourceIds = common.StringPtrs([]string{*defaultEgressResponse.Response.SecurityGroup.SecurityGroupId})
		attachTagReq.TagKey = common.StringPtr(tag.Key)
		attachTagReq.TagValue = common.StringPtr(tag.Value)
		_, err = securityHandler.TagClient.AttachResourcesTag(attachTagReq)
		if err != nil {
			cblogger.Errorf("attachTag failed: %v", err)
			// Rollback: Delete created SecurityGroup
			_, delErr := securityHandler.DeleteSecurity(irs.IID{
				SystemId: *defaultEgressResponse.Response.SecurityGroup.SecurityGroupId,
			})
			if delErr != nil {
				cblogger.Errorf("rollback failed (DeleteSecurity): %v", delErr)
				return irs.SecurityInfo{}, fmt.Errorf("attachTag error: %w (rollback also failed: %v)", err, delErr)
			}
			cblogger.Info("SecurityGroup rolled back successfully due to attachTag failure")
			return irs.SecurityInfo{}, fmt.Errorf("attachTag error: %w (SecurityGroup rolled back)", err)
		}
	}

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	return securityInfo, nil
}

func (securityHandler *TencentSecurityHandler) ListSecurity() ([]*irs.SecurityInfo, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: "ListSecurity()",
		CloudOSAPI:   "DescribeSecurityGroups()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	var securityGroupSet []*vpc.SecurityGroup
	var offset uint64 = 0
	limit := uint64(100) //default : 20 / max : 100

	callLogStart := call.Start()
	for {
		request := vpc.NewDescribeSecurityGroupsRequest()
		request.Offset = common.StringPtr(strconv.FormatUint(offset, 10))
		request.Limit = common.StringPtr(strconv.FormatUint(limit, 10))

		response, err := securityHandler.Client.DescribeSecurityGroups(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Error(err)
			return nil, err
		}
		cblogger.Debug(response.ToJsonString())

		securityGroupSet = append(securityGroupSet, response.Response.SecurityGroupSet...)
		if len(response.Response.SecurityGroupSet) == 0 || response.Response.TotalCount == nil || uint64(len(securityGroupSet)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	// Build each item from the DescribeSecurityGroups result instead of a GetSecurity call per
	// group: a group deleted after the list call failed the whole list. A group whose rules
	// could not be read is kept, without rules, with the error in its KeyValueList.
	results := []*irs.SecurityInfo{}
	for _, securityGroup := range securityGroupSet {
		if securityGroup == nil || securityGroup.SecurityGroupId == nil {
			continue
		}
		securityInfo := tencentSecurityBaseInfo(securityGroup)
		rules, errRules := securityHandler.GetSecurityRuleInfo(securityInfo.IId)
		if errRules != nil {
			cblogger.Error(errRules)
			if isTencentNotFoundError(errRules) {
				continue
			}
			securityInfo.KeyValueList = append(securityInfo.KeyValueList, irs.KeyValue{Key: "LookupError",
				Value: fmt.Sprintf("failed to get the rules: %v", errRules)})
		} else {
			securityInfo.SecurityRules = rules
		}
		results = append(results, &securityInfo)
	}

	return results, nil
}

// tencentSecurityBaseInfo returns the fields that a DescribeSecurityGroups item holds, without rules.
func tencentSecurityBaseInfo(securityGroup *vpc.SecurityGroup) irs.SecurityInfo {
	securityInfo := irs.SecurityInfo{
		IId: irs.IID{NameId: derefString(securityGroup.SecurityGroupName), SystemId: derefString(securityGroup.SecurityGroupId)},
	}
	if securityGroup.TagSet != nil {
		var tagList []irs.KeyValue
		for _, tag := range securityGroup.TagSet {
			if tag == nil {
				continue
			}
			tagList = append(tagList, irs.KeyValue{Key: derefString(tag.Key), Value: derefString(tag.Value)})
		}
		securityInfo.TagList = tagList
	}
	securityInfo.KeyValueList = irs.StructToKeyValueList([]*vpc.SecurityGroup{securityGroup})
	return securityInfo
}

// cb-spider policy: block duplicate creation by name
func (securityHandler *TencentSecurityHandler) isExist(chkName string) (bool, error) {
	cblogger.Debugf("chkName : %s", chkName)

	request := vpc.NewDescribeSecurityGroupsRequest()
	request.Filters = []*vpc.Filter{
		&vpc.Filter{
			Name:   common.StringPtr("security-group-name"),
			Values: common.StringPtrs([]string{chkName}),
		},
	}

	response, err := securityHandler.Client.DescribeSecurityGroups(request)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	if *response.Response.TotalCount < 1 {
		return false, nil
	}

	cblogger.Infof("Security group information found - VpcId:[%s] / VpcName:[%s]", *response.Response.SecurityGroupSet[0].SecurityGroupId, *response.Response.SecurityGroupSet[0].SecurityGroupName)
	return true, nil
}

func (securityHandler *TencentSecurityHandler) GetSecurity(securityIID irs.IID) (irs.SecurityInfo, error) {
	cblogger.Infof("securitySystemId : [%s]", securityIID.SystemId)
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: securityIID.SystemId,
		CloudOSAPI:   "DescribeSecurityGroupPolicies()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := vpc.NewDescribeSecurityGroupsRequest()
	request.SecurityGroupIds = common.StringPtrs([]string{securityIID.SystemId})

	callLogStart := call.Start()
	response, err := securityHandler.Client.DescribeSecurityGroups(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		return irs.SecurityInfo{}, err
	}
	cblogger.Debug(response.ToJsonString())
	callogger.Info(call.String(callLogInfo))

	if len(response.Response.SecurityGroupSet) > 0 && response.Response.SecurityGroupSet[0] != nil {
		securityInfo := tencentSecurityBaseInfo(response.Response.SecurityGroupSet[0])
		securityInfo.SecurityRules, err = securityHandler.GetSecurityRuleInfo(securityIID)
		if err != nil {
			cblogger.Error(err)
			return irs.SecurityInfo{}, err
		}
		return securityInfo, nil
	} else {
		return irs.SecurityInfo{}, errors.New("InvalidSecurityGroupId.NotFound: The SecurityGroup " + securityIID.SystemId + " does not exist")
	}
}

func (securityHandler *TencentSecurityHandler) GetSecurityRuleInfo(securityIID irs.IID) (*[]irs.SecurityRuleInfo, error) {
	cblogger.Infof("securitySystemId : [%s]", securityIID.SystemId)

	request := vpc.NewDescribeSecurityGroupPoliciesRequest()
	request.SecurityGroupId = common.StringPtr(securityIID.SystemId)

	response, err := securityHandler.Client.DescribeSecurityGroupPolicies(request)

	if err != nil {
		cblogger.Error(err)
		return nil, err
	}
	cblogger.Debug(response.ToJsonString())

	var securityRuleInfos []irs.SecurityRuleInfo
	var ingress []irs.SecurityRuleInfo
	var egress []irs.SecurityRuleInfo
	if response.Response.SecurityGroupPolicySet == nil {
		return &securityRuleInfos, nil
	}
	ingress, err = securityHandler.ExtractPolicyGroups(response.Response.SecurityGroupPolicySet.Ingress, "inbound")
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}

	egress, err = securityHandler.ExtractPolicyGroups(response.Response.SecurityGroupPolicySet.Egress, "outbound")
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}

	securityRuleInfos = append(ingress, egress...)

	return &securityRuleInfos, nil
}

// TODO: handle policies whose port contains a comma
// direction : inbound / outbound
func (securityHandler *TencentSecurityHandler) ExtractPolicyGroups(policyGroups []*vpc.SecurityGroupPolicy, direction string) ([]irs.SecurityRuleInfo, error) {
	var results []irs.SecurityRuleInfo

	var fromPort string
	var toPort string

	for _, curPolicy := range policyGroups {
		// A rule that uses a service or address template has no Port, CidrBlock or Protocol.
		if curPolicy == nil || curPolicy.Port == nil {
			continue
		}
		if len(*curPolicy.Port) > 0 {

			// The web UI probably cannot enter this, but parse by comma first and then handle the dash (-) just in case.
			portArr := strings.Split(*curPolicy.Port, ",")
			for _, curPort := range portArr {
				portRange := strings.Split(curPort, "-")
				fromPort = portRange[0]
				if len(portRange) > 1 {
					toPort = portRange[len(portRange)-1]
				} else {
					toPort = fromPort
				}

				if strings.EqualFold(fromPort, "ALL") {
					fromPort = "-1"
					toPort = "-1"
				}

				securityRuleInfo := irs.SecurityRuleInfo{
					Direction:  direction, // "inbound | outbound"
					CIDR:       derefString(curPolicy.CidrBlock),
					IPProtocol: derefString(curPolicy.Protocol),
					FromPort:   fromPort,
					ToPort:     toPort,
				}
				results = append(results, securityRuleInfo)
			}
		}
	}

	return results, nil
}

// rollbackCreatedSecurity deletes the security group that CreateSecurity made before failing.
// It returns the original error, with the rollback failure added when the delete fails too.
func (securityHandler *TencentSecurityHandler) rollbackCreatedSecurity(securityGroupID string, cause error) error {
	if _, delErr := securityHandler.DeleteSecurity(irs.IID{SystemId: securityGroupID}); delErr != nil {
		cblogger.Errorf("rollback CreateSecurity: failed to delete the security group %s: %v", securityGroupID, delErr)
		return fmt.Errorf("%w (rollback failed: could not delete the security group %s: %v)", cause, securityGroupID, delErr)
	}
	return cause
}

// isTencentTagDuplicate reports whether CreateTag failed only because the tag already exists.
func isTencentTagDuplicate(err error) bool {
	var sdkErr *tencentError.TencentCloudSDKError
	return errors.As(err, &sdkErr) && sdkErr.GetCode() == taglib.RESOURCEINUSE_TAGDUPLICATE
}

func (securityHandler *TencentSecurityHandler) DeleteSecurity(securityIID irs.IID) (bool, error) {
	cblogger.Infof("securityNameId : [%s]", securityIID.SystemId)

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: securityIID.SystemId,
		CloudOSAPI:   "DeleteSecurityGroup()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := vpc.NewDeleteSecurityGroupRequest()
	request.SecurityGroupId = common.StringPtr(securityIID.SystemId)

	callLogStart := call.Start()
	response, err := securityHandler.Client.DeleteSecurityGroup(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		return false, err
	}
	cblogger.Debug(response.ToJsonString())
	callogger.Info(call.String(callLogInfo))

	return true, nil
}

// AddRules adds security group rules and returns the SecurityGroup
// CreateSecurityGroupPolicies cannot take inbound and outbound together; call it once for each
// ModifySecurityGroupPolicies: Version 0 resets all rules; if unset, it deletes all and inserts only the given rules
func (securityHandler *TencentSecurityHandler) AddRules(securityIID irs.IID, reqSecurityRules *[]irs.SecurityRuleInfo) (irs.SecurityInfo, error) {
	////////
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: "AddRules()",
		CloudOSAPI:   "CreateSecurityGroupPolicies()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	if len(*reqSecurityRules) < 1 {
		return irs.SecurityInfo{}, errors.New("invalid value - The SecurityRules to add is empty")
	}

	presentRules, presentRulesErr := securityHandler.GetSecurityRuleInfo(securityIID)
	if presentRulesErr != nil {
		cblogger.Error(presentRulesErr)
		return irs.SecurityInfo{}, presentRulesErr
	}

	checkResult := sameRulesCheck(presentRules, reqSecurityRules, Add)
	if checkResult != nil {
		errorMsg := ""
		for _, rule := range *checkResult {
			jsonRule, err := json.Marshal(rule)
			if err != nil {
				cblogger.Error(err)
			}
			errorMsg += string(jsonRule)
		}
		return irs.SecurityInfo{}, errors.New("invalid value - " + errorMsg + " already exists!")
	}

	securityGroupPolicyIngressSet := &vpc.SecurityGroupPolicySet{}
	securityGroupPolicyEgressSet := &vpc.SecurityGroupPolicySet{}

	// ingress and egress rules cannot be created together, so call them separately
	for _, curPolicy := range *reqSecurityRules {

		securityGroupPolicy := new(vpc.SecurityGroupPolicy)
		securityGroupPolicy.Protocol = common.StringPtr(curPolicy.IPProtocol)
		//securityGroupPolicy.CidrBlock = common.StringPtr("0.0.0.0/0")
		securityGroupPolicy.CidrBlock = common.StringPtr(curPolicy.CIDR)
		securityGroupPolicy.Action = common.StringPtr("accept") // hard-coded

		// a port of "-" means all ports
		if curPolicy.FromPort == "-1" || curPolicy.ToPort == "-1" {
			securityGroupPolicy.Port = common.StringPtr("ALL")
		} else if curPolicy.ToPort != "" && curPolicy.ToPort != curPolicy.FromPort {
			securityGroupPolicy.Port = common.StringPtr(curPolicy.FromPort + "-" + curPolicy.ToPort)
		} else {
			securityGroupPolicy.Port = common.StringPtr(curPolicy.FromPort)
		}

		if strings.EqualFold(curPolicy.Direction, "inbound") {
			securityGroupPolicyIngressSet.Ingress = append(securityGroupPolicyIngressSet.Ingress, securityGroupPolicy)
		} else {
			securityGroupPolicyEgressSet.Egress = append(securityGroupPolicyEgressSet.Egress, securityGroupPolicy)
		}
	}

	// Ingress request
	if len(securityGroupPolicyIngressSet.Ingress) > 0 {
		ingressRequest := vpc.NewCreateSecurityGroupPoliciesRequest()
		ingressRequest.SecurityGroupId = common.StringPtr(securityIID.SystemId)
		ingressRequest.SecurityGroupPolicySet = securityGroupPolicyIngressSet

		callLogStart := call.Start()
		ingressResponse, err := securityHandler.Client.CreateSecurityGroupPolicies(ingressRequest)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Error(err)
			return irs.SecurityInfo{}, err
		}
		cblogger.Debug(ingressResponse.ToJsonString())
		callogger.Info(call.String(callLogInfo))
	}

	// Egress request
	if len(securityGroupPolicyEgressSet.Egress) > 0 {
		egressRequest := vpc.NewCreateSecurityGroupPoliciesRequest()
		egressRequest.SecurityGroupId = common.StringPtr(securityIID.SystemId)
		egressRequest.SecurityGroupPolicySet = securityGroupPolicyEgressSet

		callLogStart := call.Start()
		egressResponse, err := securityHandler.Client.CreateSecurityGroupPolicies(egressRequest)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Error(err)
			return irs.SecurityInfo{}, err
		}
		cblogger.Debug(egressResponse.ToJsonString())
		callogger.Info(call.String(callLogInfo))
	}

	securityInfo, errSecurity := securityHandler.GetSecurity(securityIID)
	if errSecurity != nil {
		cblogger.Error(errSecurity)
		return irs.SecurityInfo{}, errSecurity
	}
	return securityInfo, errSecurity
}

// DeleteSecurityGroupPolicies cannot take inbound and outbound together; call it once for each
func (securityHandler *TencentSecurityHandler) RemoveRules(securityIID irs.IID, reqSecurityRules *[]irs.SecurityRuleInfo) (bool, error) {
	////////
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: "RemoveRules()",
		CloudOSAPI:   "DeleteSecurityGroupPolicies()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	presentRules, presentRulesErr := securityHandler.GetSecurityRuleInfo(securityIID)
	if presentRulesErr != nil {
		cblogger.Error(presentRulesErr)
		return false, presentRulesErr
	}

	checkResult := sameRulesCheck(presentRules, reqSecurityRules, Remove)
	if checkResult != nil {
		errorMsg := ""
		for _, rule := range *checkResult {
			jsonRule, err := json.Marshal(rule)
			if err != nil {
				cblogger.Error(err)
			}
			errorMsg += string(jsonRule)
		}
		return false, errors.New("invalid value - " + errorMsg + " does not exist!")
	}

	securityGroupPolicyIngressSet := &vpc.SecurityGroupPolicySet{}
	securityGroupPolicyEgressSet := &vpc.SecurityGroupPolicySet{}

	for _, curPolicy := range *reqSecurityRules {
		securityGroupPolicy := new(vpc.SecurityGroupPolicy)
		securityGroupPolicy.Protocol = common.StringPtr(curPolicy.IPProtocol)
		//securityGroupPolicy.CidrBlock = common.StringPtr("0.0.0.0/0")
		securityGroupPolicy.CidrBlock = common.StringPtr(curPolicy.CIDR)
		securityGroupPolicy.Action = common.StringPtr("accept") // hard-coded

		// a port of "-" means all ports
		if curPolicy.FromPort == "-1" || curPolicy.ToPort == "-1" {
			securityGroupPolicy.Port = common.StringPtr("ALL")
		} else if curPolicy.ToPort != "" && curPolicy.ToPort != curPolicy.FromPort {
			securityGroupPolicy.Port = common.StringPtr(curPolicy.FromPort + "-" + curPolicy.ToPort)
		} else {
			securityGroupPolicy.Port = common.StringPtr(curPolicy.FromPort)
		}

		if strings.EqualFold(curPolicy.Direction, "inbound") {
			securityGroupPolicyIngressSet.Ingress = append(securityGroupPolicyIngressSet.Ingress, securityGroupPolicy)
		} else {
			securityGroupPolicyEgressSet.Egress = append(securityGroupPolicyEgressSet.Egress, securityGroupPolicy)
		}
	}

	if len(securityGroupPolicyIngressSet.Ingress) > 0 {
		ingressRequest := vpc.NewDeleteSecurityGroupPoliciesRequest()
		ingressRequest.SecurityGroupId = common.StringPtr(securityIID.SystemId)
		ingressRequest.SecurityGroupPolicySet = securityGroupPolicyIngressSet

		callLogStart := call.Start()
		ingressResponse, err := securityHandler.Client.DeleteSecurityGroupPolicies(ingressRequest)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Error(err)
			return false, err
		}
		cblogger.Debug(ingressResponse.ToJsonString())
		callogger.Info(call.String(callLogInfo))
	}

	if len(securityGroupPolicyEgressSet.Egress) > 0 {
		egressRequest := vpc.NewDeleteSecurityGroupPoliciesRequest()
		egressRequest.SecurityGroupId = common.StringPtr(securityIID.SystemId)
		egressRequest.SecurityGroupPolicySet = securityGroupPolicyEgressSet

		callLogStart := call.Start()
		egressResponse, err := securityHandler.Client.DeleteSecurityGroupPolicies(egressRequest)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Error(err)
			return false, err
		}
		cblogger.Debug(egressResponse.ToJsonString())
		callogger.Info(call.String(callLogInfo))
	}

	securityInfo, errSecurity := securityHandler.GetSecurity(securityIID)
	cblogger.Debug(securityInfo)
	if errSecurity != nil {
		cblogger.Error(errSecurity)
		return false, errSecurity
	}
	return true, nil
}

// Check for an identical rule
// For Add, return the duplicate rules; for Remove, return the missing rules
func sameRulesCheck(presentSecurityRules *[]irs.SecurityRuleInfo, reqSecurityRules *[]irs.SecurityRuleInfo, action RuleAction) *[]irs.SecurityRuleInfo {
	var checkResult []irs.SecurityRuleInfo
	for _, reqRule := range *reqSecurityRules {
		hasFound := false
		reqRulePort := ""
		if reqRule.FromPort == "" {
			reqRulePort = reqRule.ToPort
		} else if reqRule.ToPort == "" {
			reqRulePort = reqRule.FromPort
		} else if reqRule.FromPort == reqRule.ToPort {
			reqRulePort = reqRule.FromPort
		} else {
			reqRulePort = reqRule.FromPort + "-" + reqRule.ToPort
		}

		for _, present := range *presentSecurityRules {
			presentPort := ""
			if present.FromPort == "" {
				presentPort = present.ToPort
			} else if present.ToPort == "" {
				presentPort = present.FromPort
			} else if present.FromPort == present.ToPort {
				presentPort = present.FromPort
			} else {
				presentPort = present.FromPort + "-" + present.ToPort
			}

			if !strings.EqualFold(reqRule.Direction, present.Direction) {
				continue
			}
			if !strings.EqualFold(reqRule.IPProtocol, present.IPProtocol) {
				continue
			}
			if !strings.EqualFold(reqRulePort, presentPort) {
				continue
			}
			if !strings.EqualFold(reqRule.CIDR, present.CIDR) {
				continue
			}

			if action == Add {
				cblogger.Debug("add")
				checkResult = append(checkResult, reqRule)
			}
			hasFound = true
			break
		}

		// for Remove, append only when not found
		if action == Remove && !hasFound {
			checkResult = append(checkResult, reqRule)
		}
	}

	if len(checkResult) > 0 {
		return &checkResult
	}

	return nil
}

func (securityHandler *TencentSecurityHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID

	callLogInfo := GetCallLogScheme(securityHandler.Region, call.VPCSUBNET, "ListIID", "DescribeSecurityGroups()")

	var offset uint64 = 0
	limit := uint64(100) //default : 20 / max : 100

	start := call.Start()
	for {
		request := vpc.NewDescribeSecurityGroupsRequest()
		request.Offset = common.StringPtr(strconv.FormatUint(offset, 10))
		request.Limit = common.StringPtr(strconv.FormatUint(limit, 10))

		response, err := securityHandler.Client.DescribeSecurityGroups(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(start)
			callLogInfo.ErrorMSG = err.Error()
			calllogger.Error(call.String(callLogInfo))
			cblogger.Error(err)
			return nil, err
		}
		cblogger.Debug("SecurityGroup Count : ", *response.Response.TotalCount)

		for _, securityGroup := range response.Response.SecurityGroupSet {
			iid := irs.IID{SystemId: *securityGroup.SecurityGroupId}
			iidList = append(iidList, &iid)
		}

		if response.Response.TotalCount == nil || uint64(len(iidList)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}
	callLogInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Debug(call.String(callLogInfo))

	return iidList, nil
}

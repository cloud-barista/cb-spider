// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by zephy@mz.co.kr, 2019.09.

package resources

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/alibabacloud-go/tea/tea"
	sdkerrors "github.com/aliyun/alibaba-cloud-sdk-go/sdk/errors"
	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AlibabaSecurityHandler struct {
	Region idrv.RegionInfo
	Client *ecs.Client
}

type RuleAction string

const (
	Add    RuleAction = "Add"
	Remove RuleAction = "Remove"
)

func (securityHandler *AlibabaSecurityHandler) CreateSecurity(securityReqInfo irs.SecurityReqInfo) (irs.SecurityInfo, error) {
	cblogger.Infof("securityReqInfo : ", securityReqInfo)

	//=======================================
	// Create the security group
	//=======================================
	request := ecs.CreateCreateSecurityGroupRequest()
	request.Scheme = "https"

	request.Description = securityReqInfo.IId.NameId
	request.SecurityGroupName = securityReqInfo.IId.NameId
	request.VpcId = securityReqInfo.VpcIID.SystemId
	request.SecurityGroupType = "enterprise"

	/// 0717 ///

	if securityReqInfo.TagList != nil && len(securityReqInfo.TagList) > 0 {

		sgTags := []ecs.CreateSecurityGroupTag{}
		for _, sgTag := range securityReqInfo.TagList {
			tag0 := ecs.CreateSecurityGroupTag{
				Key:   sgTag.Key,
				Value: sgTag.Value,
			}
			sgTags = append(sgTags, tag0)

		}
		request.Tag = &sgTags
	}

	/// 0717 ///

	cblogger.Debugf("Security group creation request information", request)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: securityReqInfo.IId.NameId,
		CloudOSAPI:   "CreateSecurityGroup()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	// Create the security group with the VPC, name and description.
	createRes, err := securityHandler.Client.CreateSecurityGroup(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Errorf("Unable to create security group %q, %v", securityReqInfo.IId.NameId, err)
		return irs.SecurityInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Infof("[%s] Security group creation complete: SecurityGroupId:[%s]", securityReqInfo.IId.NameId, createRes.SecurityGroupId)

	//=======================================
	// Add the security rules
	//=======================================
	defaultRuleRequest := ecs.CreateAuthorizeSecurityGroupEgressRequest()
	defaultRuleRequest.Scheme = "https"
	defaultRuleRequest.IpProtocol = "all"
	defaultRuleRequest.PortRange = "-1/-1"
	defaultRuleRequest.SecurityGroupId = createRes.SecurityGroupId
	defaultRuleRequest.DestCidrIp = "0.0.0.0/0"
	defaultRuleRequest.Priority = "100"

	cblogger.Infof("[%s] [%s] outbound rule Request", defaultRuleRequest.IpProtocol, defaultRuleRequest.PortRange)
	cblogger.Debug(request)
	response, err := securityHandler.Client.AuthorizeSecurityGroupEgress(defaultRuleRequest)
	if err != nil {
		cblogger.Errorf("Unable to create security group[%s] outbound rule - [%s] [%s] AuthorizeSecurityGroup Request", defaultRuleRequest.SecurityGroupId, defaultRuleRequest.IpProtocol, defaultRuleRequest.PortRange)
		cblogger.Error(err)
		return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(createRes.SecurityGroupId, err)
	}
	cblogger.Infof("[%s] [%s] AuthorizeSecurityGroup Request success - RequestId:[%s]", defaultRuleRequest.IpProtocol, defaultRuleRequest.PortRange, response)

	cblogger.Infof("Processing inbound/outbound security policies for security group [%s]", defaultRuleRequest.SecurityGroupId)
	// The outbound all-open rule was added above, so drop it from the request:
	// AddRules rejects a rule that already exists.
	var reqRules []irs.SecurityRuleInfo
	if securityReqInfo.SecurityRules != nil {
		for _, rule := range *securityReqInfo.SecurityRules {
			if isOutboundAllOpenRule(rule) {
				cblogger.Info("outbound all-open rule is created by default. skip it")
				continue
			}
			reqRules = append(reqRules, rule)
		}
	}
	var securityInfo irs.SecurityInfo
	if len(reqRules) == 0 {
		securityInfo, err = securityHandler.GetSecurity(irs.IID{SystemId: createRes.SecurityGroupId})
	} else {
		securityInfo, err = securityHandler.AddRules(irs.IID{SystemId: createRes.SecurityGroupId}, &reqRules)
	}
	if err != nil {
		return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(createRes.SecurityGroupId, err)
	}
	return securityInfo, nil

}

// isOutboundAllOpenRule reports whether the rule is the outbound all-open rule that CreateSecurity adds by default.
func isOutboundAllOpenRule(rule irs.SecurityRuleInfo) bool {
	return strings.EqualFold(rule.Direction, "outbound") && strings.EqualFold(rule.IPProtocol, "all") &&
		rule.FromPort == "-1" && rule.ToPort == "-1" && rule.CIDR == "0.0.0.0/0"
}

// rollbackCreatedSecurity deletes the security group that CreateSecurity made before failing.
// It returns the original error, with the rollback failure added when the delete fails too.
func (securityHandler *AlibabaSecurityHandler) rollbackCreatedSecurity(securityGroupID string, cause error) error {
	if _, delErr := securityHandler.DeleteSecurity(irs.IID{SystemId: securityGroupID}); delErr != nil {
		cblogger.Errorf("rollback CreateSecurity: failed to delete the security group %s: %v", securityGroupID, delErr)
		return fmt.Errorf("%w (rollback failed: could not delete the security group %s: %v)", cause, securityGroupID, delErr)
	}
	return cause
}

// AddRules adds rules to the SecurityGroup
// The common name is AddRules; Alibaba actually calls AuthorizeSecurityRules
// Also called when creating a SecurityGroup
// Returns the rule list queried after saving
// func (securityHandler *AlibabaSecurityHandler) AuthorizeSecurityRules(securityGroupId string, securityRuleInfos *[]irs.SecurityRuleInfo) (*[]irs.SecurityRuleInfo, error) {
func (securityHandler *AlibabaSecurityHandler) AddRules(securityIID irs.IID, reqSecurityRules *[]irs.SecurityRuleInfo) (irs.SecurityInfo, error) {
	securityGroupId := securityIID.SystemId
	cblogger.Infof("securityGroupId : [%s]  / securityRuleInfos : [%v]", securityGroupId, reqSecurityRules)
	cblogger.Debug(reqSecurityRules)

	if len(*reqSecurityRules) < 1 {
		return irs.SecurityInfo{}, errors.New("invalid value - The SecurityRules to add is empty")
	}

	presentRules, presentRulesErr := securityHandler.ExtractSecurityRuleInfo(securityGroupId)
	if presentRulesErr != nil {
		cblogger.Error(presentRulesErr)
		return irs.SecurityInfo{}, presentRulesErr
	}

	checkResult := sameRulesCheck(&presentRules, reqSecurityRules, Add)
	cblogger.Infof("checkResult: [%v]", checkResult)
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

	for _, curRule := range *reqSecurityRules {
		if strings.EqualFold(curRule.Direction, "inbound") {
			request := ecs.CreateAuthorizeSecurityGroupRequest()
			request.Scheme = "https"
			request.IpProtocol = curRule.IPProtocol
			request.PortRange = curRule.FromPort + "/" + curRule.ToPort
			request.SecurityGroupId = securityGroupId
			request.SourceCidrIp = curRule.CIDR

			cblogger.Infof("[%s] [%s] inbound rule Request", request.IpProtocol, request.PortRange)
			cblogger.Debug(request)
			response, err := securityHandler.Client.AuthorizeSecurityGroup(request)
			if err != nil {
				cblogger.Errorf("Unable to create security group[%s] inbound rule - [%s] [%s] AuthorizeSecurityGroup Request", securityGroupId, request.IpProtocol, request.PortRange)
				cblogger.Error(err)
				return irs.SecurityInfo{}, err
			}
			cblogger.Infof("[%s] [%s] AuthorizeSecurityGroup Request success - RequestId:[%s]", request.IpProtocol, request.PortRange, response)
		} else if strings.EqualFold(curRule.Direction, "outbound") {
			request := ecs.CreateAuthorizeSecurityGroupEgressRequest()
			request.Scheme = "https"
			request.IpProtocol = curRule.IPProtocol
			request.PortRange = curRule.FromPort + "/" + curRule.ToPort
			request.SecurityGroupId = securityGroupId
			request.DestCidrIp = curRule.CIDR

			cblogger.Infof("[%s] [%s] outbound rule Request", request.IpProtocol, request.PortRange)
			cblogger.Debug(request)

			response, err := securityHandler.Client.AuthorizeSecurityGroupEgress(request)
			if err != nil {
				cblogger.Errorf("Unable to create security group[%s] outbound rule - [%s] [%s] AuthorizeSecurityGroup Request", securityGroupId, request.IpProtocol, request.PortRange)
				cblogger.Error(err)
				return irs.SecurityInfo{}, err
			}
			cblogger.Infof("[%s] [%s] AuthorizeSecurityGroup Request success - RequestId:[%s]", request.IpProtocol, request.PortRange, response)
		}
	}

	securityInfo, _ := securityHandler.GetSecurity(irs.IID{SystemId: securityGroupId})
	//securityInfo.IId.NameId = securityReqInfo.IId.NameId
	return securityInfo, nil
}

// RemoveRules removes rules from the SecurityGroup
// The common name is RemoveRules; Alibaba actually calls RevokeSecurityRules

// If the security group rule to be deleted does not exist, the RevokeSecurityGroup operation succeeds but no rule is deleted.
// func (securityHandler *AlibabaSecurityHandler) RevokeSecurityRules(securityGroupId string, securityRuleInfos *[]irs.SecurityRuleInfo) (*[]irs.SecurityRuleInfo, error) {
func (securityHandler *AlibabaSecurityHandler) RemoveRules(securityIID irs.IID, reqSecurityRules *[]irs.SecurityRuleInfo) (bool, error) {
	securityGroupId := securityIID.SystemId
	cblogger.Infof("securityGroupId : [%s]  / securityRuleInfos : [%v]", securityGroupId, reqSecurityRules)
	cblogger.Debug(reqSecurityRules)

	presentRules, presentRulesErr := securityHandler.ExtractSecurityRuleInfo(securityGroupId)
	if presentRulesErr != nil {
		cblogger.Error(presentRulesErr)
		return false, presentRulesErr
	}

	checkResult := sameRulesCheck(&presentRules, reqSecurityRules, Remove)
	cblogger.Infof("checkResult: [%v]", checkResult)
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

	// "cidr": "string",
	// "fromPort": "string",
	// "ipprotocol": "string",
	// "toPort": "string"
	for _, curRule := range *reqSecurityRules {
		if strings.EqualFold(curRule.Direction, "inbound") {
			// Use case 1 of the 3 cases.
			// SourceGroupId : The ID of the source security group
			// - At least one of SourceGroupId and SourceCidrIp must be specified.
			//   .If SourceGroupId is specified but SourceCidrIp is not, the NicType parameter can be set only to intranet.
			//     -> securityRuleInfo has no nicType or policy
			//   .If both SourceGroupId and SourceCidrIp are specified, SourceCidrIp takes precedence.
			//nicType := "intranet"

			request := ecs.CreateRevokeSecurityGroupRequest()
			// case 1. Delete the inbound Rule of a CIDR block: IpProtocol, PortRange, SourcePortRange (optional), NicType, Policy, DestCidrIp (optional), and SourceCidrIp
			request.IpProtocol = curRule.IPProtocol
			request.PortRange = curRule.FromPort + "/" + curRule.ToPort
			request.SecurityGroupId = securityGroupId
			request.SourceCidrIp = curRule.CIDR

			cblogger.Infof("[%s] [%s] inbound rule Request", request.IpProtocol, request.PortRange)
			cblogger.Debug(request)
			response, err := securityHandler.Client.RevokeSecurityGroup(request)
			if err != nil {
				cblogger.Errorf("Unable to revoke security group[%s] inbound rule - [%s] [%s] RevokeSecurityGroup Request", securityGroupId, request.IpProtocol, request.PortRange)
				cblogger.Error(err)
				return false, err
			}
			cblogger.Infof("[%s] [%s] RevokeSecurityGroup Request success - RequestId:[%s]", request.IpProtocol, request.PortRange, response)
		} else if strings.EqualFold(curRule.Direction, "outbound") {
			request := ecs.CreateRevokeSecurityGroupEgressRequest()
			request.Scheme = "https"
			request.IpProtocol = curRule.IPProtocol
			request.PortRange = curRule.FromPort + "/" + curRule.ToPort
			request.SecurityGroupId = securityGroupId
			request.DestCidrIp = curRule.CIDR

			cblogger.Infof("[%s] [%s] outbound rule Request", request.IpProtocol, request.PortRange)
			cblogger.Debug(request)
			response, err := securityHandler.Client.RevokeSecurityGroupEgress(request)
			if err != nil {
				cblogger.Errorf("Unable to revoke security group[%s] outbound rule - [%s] [%s] RevokeSecurityGroupEgress Request", securityGroupId, request.IpProtocol, request.PortRange)
				cblogger.Error(err)
				return false, err
			}
			cblogger.Infof("[%s] [%s] RevokeSecurityGroupEgress Request success - RequestId:[%s]", request.IpProtocol, request.PortRange, response)
		}
	}

	return true, nil
}

func (securityHandler *AlibabaSecurityHandler) ListSecurity() ([]*irs.SecurityInfo, error) {
	//	return nil, nil

	// get SecurityGroup & SecurityGroupAttribute for Alibaba
	request := ecs.CreateDescribeSecurityGroupsRequest()
	request.Scheme = "https"
	request.PageNumber = requests.NewInteger(1)
	request.PageSize = requests.NewInteger(50)
	cblogger.Debug(request)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: "ListSecurity()",
		CloudOSAPI:   "DescribeSecurityGroups()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	var securityGroups []ecs.SecurityGroup
	curPage := 1
	callLogStart := call.Start()
	for {
		result, err := securityHandler.Client.DescribeSecurityGroups(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))
			cblogger.Error(err)
			return nil, err
		}

		securityGroups = append(securityGroups, result.SecurityGroups.SecurityGroup...)
		if len(result.SecurityGroups.SecurityGroup) == 0 || len(securityGroups) >= result.TotalCount {
			break
		}
		curPage++
		request.PageNumber = requests.NewInteger(curPage)
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Debug(call.String(callLogInfo))

	securityInfoList := []*irs.SecurityInfo{}
	for i := range securityGroups {
		curSecurityGroup := &securityGroups[i]
		curSecurityInfo, errSecurityInfo := securityHandler.ExtractSecurityInfo(curSecurityGroup)
		if errSecurityInfo != nil {
			cblogger.Error(errSecurityInfo)
			// A security group deleted after the list call is left out. Any other rule lookup
			// failure keeps the group, without rules, and reports the error.
			if isAlibabaNotFoundError(errSecurityInfo) {
				continue
			}
			curSecurityInfo = irs.SecurityInfo{
				IId:    irs.IID{NameId: curSecurityGroup.SecurityGroupName, SystemId: curSecurityGroup.SecurityGroupId},
				VpcIID: irs.IID{SystemId: curSecurityGroup.VpcId},
			}
			curSecurityInfo.KeyValueList = append(irs.StructToKeyValueList(curSecurityGroup), irs.KeyValue{Key: securityLookupErrorKey,
				Value: fmt.Sprintf("failed to get the rules: %v", errSecurityInfo)})
		}

		securityInfoList = append(securityInfoList, &curSecurityInfo)
	}

	return securityInfoList, nil
}

// securityLookupErrorKey is the KeyValueList key that ListSecurity sets on a group whose rules could not be read.
const securityLookupErrorKey = "LookupError"

// isAlibabaNotFoundError reports whether an Alibaba API error says the resource does not exist:
// error codes such as InvalidSecurityGroupId.NotFound or ErrorClusterNotFound, or HTTP 404.
// It covers both the classic SDK (ServerError) and the tea-based SDK (SDKError).
func isAlibabaNotFoundError(err error) bool {
	if err == nil {
		return false
	}
	var serverErr *sdkerrors.ServerError
	if errors.As(err, &serverErr) {
		return strings.Contains(serverErr.ErrorCode(), "NotFound") || serverErr.HttpStatus() == 404
	}
	var teaErr *tea.SDKError
	if errors.As(err, &teaErr) {
		return strings.Contains(tea.StringValue(teaErr.Code), "NotFound") || tea.IntValue(teaErr.StatusCode) == 404
	}
	return strings.Contains(err.Error(), ".NotFound")
}

func (securityHandler *AlibabaSecurityHandler) GetSecurity(securityIID irs.IID) (irs.SecurityInfo, error) {
	cblogger.Infof("SecurityGroupId : [%s]", securityIID.SystemId)

	request := ecs.CreateDescribeSecurityGroupsRequest()
	request.Scheme = "https"
	request.SecurityGroupId = securityIID.SystemId

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: securityIID.SystemId,
		CloudOSAPI:   "DescribeSecurityGroups()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	result, err := securityHandler.Client.DescribeSecurityGroups(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		return irs.SecurityInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug(result)
	//cblogger.Debug(result)
	//ecs.DescribeSecurityGroupsResponse

	//ecs.DescribeSecurityGroupsResponse.SecurityGroups
	//ecs.SecurityGroups
	//cblogger.Debug(result)

	//ecs.DescribeSecurityGroupsResponse
	if result.TotalCount < 1 {
		return irs.SecurityInfo{}, errors.New("Notfound: '" + securityIID.SystemId + "' SecurityGroup Not found")
	}

	securityInfo, errSecurityInfo := securityHandler.ExtractSecurityInfo(&result.SecurityGroups.SecurityGroup[0])
	if errSecurityInfo != nil {
		cblogger.Error(errSecurityInfo)
		return irs.SecurityInfo{}, errSecurityInfo
	}

	return securityInfo, nil
}

func (securityHandler *AlibabaSecurityHandler) ExtractSecurityInfo(securityGroupResult *ecs.SecurityGroup) (irs.SecurityInfo, error) {
	var securityRuleInfos []irs.SecurityRuleInfo

	securityRuleInfos, errRuleInfos := securityHandler.ExtractSecurityRuleInfo(securityGroupResult.SecurityGroupId)
	if errRuleInfos != nil {
		cblogger.Error(errRuleInfos)
		return irs.SecurityInfo{}, errRuleInfos
	}

	securityInfo := irs.SecurityInfo{
		IId: irs.IID{NameId: securityGroupResult.SecurityGroupName, SystemId: securityGroupResult.SecurityGroupId},
		//SecurityRules: &[]irs.SecurityRuleInfo{},
		//SecurityRules: &securityRules,
		VpcIID:        irs.IID{SystemId: securityGroupResult.VpcId},
		SecurityRules: &securityRuleInfos,
	}
	if securityGroupResult.Tags.Tag != nil {
		var tagList []irs.KeyValue
		for _, tag := range securityGroupResult.Tags.Tag {
			tagList = append(tagList, irs.KeyValue{
				Key:   tag.TagKey,
				Value: tag.TagValue,
			})
		}
		securityInfo.TagList = tagList
	}
	securityInfo.KeyValueList = irs.StructToKeyValueList(securityGroupResult)
	return securityInfo, nil
}

// Get the InBound / OutBound info of the security group
func (securityHandler *AlibabaSecurityHandler) ExtractSecurityRuleInfo(securityGroupId string) ([]irs.SecurityRuleInfo, error) {
	var securityRuleInfos []irs.SecurityRuleInfo

	request := ecs.CreateDescribeSecurityGroupAttributeRequest()
	request.Scheme = "https"
	request.SecurityGroupId = securityGroupId

	response, err := securityHandler.Client.DescribeSecurityGroupAttribute(request)
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}
	cblogger.Debug(response)

	/*
	   FromPort    string
	   ToPort        string
	*/
	var curSecurityRuleInfo irs.SecurityRuleInfo
	for _, curPermission := range response.Permissions.Permission {
		// curSecurityRuleInfo.Direction = curPermission.Direction

		if strings.EqualFold(curPermission.Direction, "ingress") {
			curSecurityRuleInfo.Direction = "inbound"
			curSecurityRuleInfo.CIDR = curPermission.SourceCidrIp
		} else if strings.EqualFold(curPermission.Direction, "egress") {
			curSecurityRuleInfo.Direction = "outbound"
			curSecurityRuleInfo.CIDR = curPermission.DestCidrIp
		}

		curSecurityRuleInfo.IPProtocol = curPermission.IpProtocol

		portRange := strings.Split(curPermission.PortRange, "/")

		curSecurityRuleInfo.FromPort = portRange[0]
		if len(portRange) > 1 {
			curSecurityRuleInfo.ToPort = portRange[1]
		}
		securityRuleInfos = append(securityRuleInfos, curSecurityRuleInfo)
	}

	return securityRuleInfos, nil
}

func (securityHandler *AlibabaSecurityHandler) DeleteSecurity(securityIID irs.IID) (bool, error) {
	cblogger.Infof("securityID : [%s]", securityIID.SystemId)

	request := ecs.CreateDeleteSecurityGroupRequest()
	request.Scheme = "https"
	request.SecurityGroupId = securityIID.SystemId

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: securityIID.SystemId,
		CloudOSAPI:   "DeleteSecurityGroup()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	response, err := securityHandler.Client.DeleteSecurityGroup(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Errorf("Unable to get descriptions for security groups, %v.", err)
		return false, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug(response)
	cblogger.Infof("Successfully delete security group %q.", securityIID.SystemId)
	return true, nil
}

// Check whether the same rule exists
// With RuleAction Add, returns the duplicate rule; with Remove, returns the missing rule
func sameRulesCheck(presentSecurityRules *[]irs.SecurityRuleInfo, reqSecurityRules *[]irs.SecurityRuleInfo, action RuleAction) *[]irs.SecurityRuleInfo {
	var checkResult []irs.SecurityRuleInfo
	cblogger.Infof("presentSecurityRules: [%v] / reqSecurityRules: [%v]", presentSecurityRules, reqSecurityRules)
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
				checkResult = append(checkResult, reqRule)
			}
			hasFound = true
			break
		}

		// On Remove, append only when the rule is not found
		if action == Remove && !hasFound {
			checkResult = append(checkResult, reqRule)
		}
	}

	if len(checkResult) > 0 {
		return &checkResult
	}

	return nil
}

func (securityHandler *AlibabaSecurityHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID

	request := ecs.CreateDescribeSecurityGroupsRequest()
	request.Scheme = "https"
	request.PageNumber = requests.NewInteger(1)
	request.PageSize = requests.NewInteger(50)
	cblogger.Debug(request)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: "ListIID()",
		CloudOSAPI:   "DescribeSecurityGroups()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	var totalCount = 0
	curPage := 1
	for {

		result, err := securityHandler.Client.DescribeSecurityGroups(request)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Error(err)
			return iidList, err
		}
		callogger.Debug(call.String(callLogInfo))
		cblogger.Debug(result)

		for _, curSecurityGroup := range result.SecurityGroups.SecurityGroup {
			iid := irs.IID{SystemId: curSecurityGroup.SecurityGroupId}
			iidList = append(iidList, &iid)
		}

		totalCount = len(iidList)
		cblogger.Infof("Total number of security groups across CSP: [%d] - Current page: [%d] - Accumulated result count: [%d]", result.TotalCount, curPage, totalCount)
		if totalCount >= result.TotalCount {
			break
		}
		curPage++
		request.PageNumber = requests.NewInteger(curPage)
	}

	return iidList, nil
}

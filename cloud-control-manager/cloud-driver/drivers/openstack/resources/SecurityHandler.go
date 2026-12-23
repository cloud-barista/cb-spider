package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	networkTags "github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/attributestags"
	"net"
	"strconv"
	"strings"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/secgroups"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/security/rules"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const (
	Inbound       = "inbound"
	Outbound      = "outbound"
	ICMP          = "icmp"
	SecurityGroup = "SECURITYGROUP"
)

type OpenStackSecurityHandler struct {
	CredentialInfo idrv.CredentialInfo
	IdentityClient *gophercloud.ServiceClient
	ComputeClient  *gophercloud.ServiceClient
	NetworkClient  *gophercloud.ServiceClient
	NLBClient      *gophercloud.ServiceClient
}

const sgLookupErrorKey = "LookupError"

// setterSeg always returns the security group info. When its rules cannot be read,
// it returns the info without rules and the error.
func (securityHandler *OpenStackSecurityHandler) setterSeg(secGroup secgroups.SecurityGroup) (*irs.SecurityInfo, error) {
	var tags []irs.KeyValue

	tagStrings, err := networkTags.List(context.TODO(), securityHandler.NetworkClient, "security-groups", secGroup.ID).Extract()
	if err != nil {
		cblogger.Error(err)
	}

	for _, tag := range tagStrings {
		tags = append(tags, tagsToKeyValue(tag))
	}

	secInfo := &irs.SecurityInfo{
		IId: irs.IID{
			NameId:   secGroup.Name,
			SystemId: secGroup.ID,
		},
		TagList: tags,
	}

	listOpts := rules.ListOpts{
		SecGroupID: secGroup.ID,
	}
	pager, err := rules.List(securityHandler.NetworkClient, listOpts).AllPages(context.TODO())
	if err != nil {
		return secInfo, fmt.Errorf("failed to list the rules of security group %s: %w", secGroup.ID, err)
	}
	secList, err := rules.ExtractRules(pager)
	if err != nil {
		return secInfo, fmt.Errorf("failed to list the rules of security group %s: %w", secGroup.ID, err)
	}

	// register security group rules
	var secRuleList []irs.SecurityRuleInfo
	for _, rule := range secList {
		ruleInfo := convertOpenStackRuleToCBRuleInfo(&rule)
		secRuleList = append(secRuleList, ruleInfo)
	}

	secInfo.SecurityRules = &secRuleList

	return secInfo, nil
}

func (securityHandler *OpenStackSecurityHandler) CreateSecurity(securityReqInfo irs.SecurityReqInfo) (createdSG irs.SecurityInfo, creteErr error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(securityHandler.ComputeClient.IdentityEndpoint, call.SECURITYGROUP, securityReqInfo.IId.NameId, "CreateSecurity()")

	// Check SecurityGroup Exists
	secGroupList, err := securityHandler.ListSecurity()
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create Security. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.SecurityInfo{}, createErr
	}
	for _, sg := range secGroupList {
		if sg.IId.NameId == securityReqInfo.IId.NameId {
			createErr := errors.New(fmt.Sprintf("Failed to Create Security. err = %s already exist", securityReqInfo.IId.NameId))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.SecurityInfo{}, createErr
		}
	}

	// Create SecurityGroup
	createOpts := secgroups.CreateOpts{
		Name:        securityReqInfo.IId.NameId,
		Description: securityReqInfo.IId.NameId,
	}

	start := call.Start()
	group, err := secgroups.Create(context.TODO(), securityHandler.ComputeClient, createOpts).Extract()
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create Security. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.SecurityInfo{}, createErr
	}

	// From here on the new group exists: delete it when any later step fails.
	// (A return statement sets the named result creteErr before this deferred call runs.)
	defer func() {
		if creteErr == nil {
			return
		}
		if delErr := secgroups.Delete(context.TODO(), securityHandler.ComputeClient, group.ID).ExtractErr(); delErr != nil {
			cblogger.Errorf("rollback CreateSecurity: failed to delete the security group %s: %v", group.ID, delErr)
			creteErr = fmt.Errorf("%w (rollback failed: could not delete the security group %s: %v)", creteErr, group.ID, delErr)
		}
	}()

	securityDefaultInfo, err := securityHandler.setterSeg(*group)
	if err != nil {
		createErr := fmt.Errorf("failed to Create Security. err = %s", err.Error())
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.SecurityInfo{}, createErr
	}

	var updateRules []irs.SecurityRuleInfo

	for _, newRule := range *securityReqInfo.SecurityRules {
		chk := true
		for _, baseRule := range *securityDefaultInfo.SecurityRules {
			if equalsRule(newRule, baseRule) {
				chk = false
				break
			}
		}
		if chk {
			updateRules = append(updateRules, newRule)
		}
	}

	createRuleOpts, err := convertCBRuleInfosToOpenStackRules(group.ID, &updateRules)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create Security. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.SecurityInfo{}, createErr
	}
	// Create SecurityGroup Rules
	for _, createRuleOpt := range *createRuleOpts {
		_, err := rules.Create(context.TODO(), securityHandler.NetworkClient, createRuleOpt).Extract()
		if err != nil {
			createErr := errors.New(fmt.Sprintf("Failed to Create Security. err = %s", err.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.SecurityInfo{}, createErr
		}
	}

	// Tagging
	tagHandler := OpenStackTagHandler{
		CredentialInfo: securityHandler.CredentialInfo,
		IdentityClient: securityHandler.IdentityClient,
		ComputeClient:  securityHandler.ComputeClient,
		NetworkClient:  securityHandler.NetworkClient,
		NLBClient:      securityHandler.NLBClient,
	}

	var errTags []irs.KeyValue
	var errMsg string
	for _, tag := range securityReqInfo.TagList {
		_, err = tagHandler.AddTag(irs.SG, irs.IID{SystemId: group.ID}, tag)
		if err != nil {
			cblogger.Error(err)
			errTags = append(errTags, tag)
			errMsg += err.Error() + ", "
		}
	}
	if len(errTags) > 0 {
		return irs.SecurityInfo{}, returnTaggingError(errTags, errMsg[:len(errMsg)-2])
	}

	securityInfo, err := securityHandler.GetSecurity(irs.IID{SystemId: group.ID})
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create Security. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.SecurityInfo{}, createErr
	}
	LoggingInfo(hiscallInfo, start)
	return securityInfo, creteErr
}

func (securityHandler *OpenStackSecurityHandler) ListSecurity() ([]*irs.SecurityInfo, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(securityHandler.ComputeClient.IdentityEndpoint, call.SECURITYGROUP, SecurityGroup, "ListSecurity()")

	start := call.Start()
	pager, err := secgroups.List(securityHandler.ComputeClient).AllPages(context.TODO())
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List Security. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}
	LoggingInfo(hiscallInfo, start)

	security, err := secgroups.ExtractSecurityGroups(pager)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List Security. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}

	var securityList []*irs.SecurityInfo
	securityList = make([]*irs.SecurityInfo, len(security))
	for i, v := range security {
		secInfo, err := securityHandler.setterSeg(v)
		if err != nil {
			cblogger.Error(err)
			secInfo.KeyValueList = append(secInfo.KeyValueList, irs.KeyValue{Key: sgLookupErrorKey, Value: err.Error()})
		}
		securityList[i] = secInfo
	}
	return securityList, nil
}

func (securityHandler *OpenStackSecurityHandler) GetSecurity(securityIID irs.IID) (irs.SecurityInfo, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(securityHandler.ComputeClient.IdentityEndpoint, call.SECURITYGROUP, securityIID.NameId, "GetSecurity()")

	start := call.Start()
	securityGroup, err := securityHandler.getRawSecurity(securityIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get Security. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.SecurityInfo{}, getErr
	}
	LoggingInfo(hiscallInfo, start)

	securityInfo, err := securityHandler.setterSeg(*securityGroup)
	if err != nil {
		getErr := fmt.Errorf("failed to Get Security. err = %s", err.Error())
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.SecurityInfo{}, getErr
	}
	securityInfo.KeyValueList = irs.StructToKeyValueList(securityInfo)
	return *securityInfo, nil
}

func (securityHandler *OpenStackSecurityHandler) DeleteSecurity(securityIID irs.IID) (bool, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(securityHandler.ComputeClient.IdentityEndpoint, call.SECURITYGROUP, securityIID.NameId, "DeleteSecurity()")

	start := call.Start()
	securityGroup, err := securityHandler.getRawSecurity(securityIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Delete Security. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return false, getErr
	}

	result := secgroups.Delete(context.TODO(), securityHandler.ComputeClient, securityGroup.ID)
	if result.Err != nil {
		delErr := errors.New(fmt.Sprintf("Failed to Delete Security. err = %s", result.Err.Error()))
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}
	LoggingInfo(hiscallInfo, start)
	return true, nil
}

func (securityHandler *OpenStackSecurityHandler) AddRules(sgIID irs.IID, securityRules *[]irs.SecurityRuleInfo) (irs.SecurityInfo, error) {
	hiscallInfo := GetCallLogScheme(securityHandler.ComputeClient.IdentityEndpoint, call.SECURITYGROUP, sgIID.NameId, "AddRules()")

	start := call.Start()
	securityGroup, err := securityHandler.getRawSecurity(sgIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Add SecurityGroup Rules. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.SecurityInfo{}, getErr
	}

	securityInfo, err := securityHandler.setterSeg(*securityGroup)
	if err != nil {
		getErr := fmt.Errorf("failed to Add SecurityGroup Rules. err = %s", err.Error())
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.SecurityInfo{}, getErr
	}

	var updateRules []irs.SecurityRuleInfo
	for _, newRule := range *securityRules {
		existCheck := false
		for _, baseRule := range *securityInfo.SecurityRules {
			if equalsRule(newRule, baseRule) {
				existCheck = true
				break
			}
		}
		if existCheck {
			b, err := json.Marshal(newRule)
			err = errors.New(fmt.Sprintf("already Exist Rule : %s", string(b)))
			getErr := errors.New(fmt.Sprintf("Failed to Add SecurityGroup Rules. err = %s", err.Error()))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return irs.SecurityInfo{}, getErr
		}
		updateRules = append(updateRules, newRule)
	}
	createRuleOpts, err := convertCBRuleInfosToOpenStackRules(securityGroup.ID, &updateRules)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Add SecurityGroup Rules. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.SecurityInfo{}, getErr
	}
	for _, createRuleOpt := range *createRuleOpts {
		_, err := rules.Create(context.TODO(), securityHandler.NetworkClient, createRuleOpt).Extract()
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to Add SecurityGroup Rules. err = %s", err.Error()))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return irs.SecurityInfo{}, getErr
		}
	}

	updatedSecurity, err := securityHandler.getRawSecurity(sgIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Add SecurityGroup Rules. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.SecurityInfo{}, getErr
	}
	LoggingInfo(hiscallInfo, start)

	updatedSecurityInfo, err := securityHandler.setterSeg(*updatedSecurity)
	if err != nil {
		getErr := fmt.Errorf("failed to Add SecurityGroup Rules. err = %s", err.Error())
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.SecurityInfo{}, getErr
	}

	return *updatedSecurityInfo, nil
}

func (securityHandler *OpenStackSecurityHandler) RemoveRules(sgIID irs.IID, securityRules *[]irs.SecurityRuleInfo) (bool, error) {
	hiscallInfo := GetCallLogScheme(securityHandler.ComputeClient.IdentityEndpoint, call.SECURITYGROUP, sgIID.NameId, "AddRules()")

	start := call.Start()
	rawseg, err := securityHandler.getRawSecurity(sgIID)
	if err != nil {
		return false, err
	}
	listOpts := rules.ListOpts{
		SecGroupID: rawseg.ID,
	}

	pager, err := rules.List(securityHandler.NetworkClient, listOpts).AllPages(context.TODO())
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Remove SecurityGroup Rules. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return false, getErr
	}
	secList, err := rules.ExtractRules(pager)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Remove SecurityGroup Rules. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return false, getErr
	}
	var deleteRuleIds []string
	ruleWithIds, err := getRuleInfoWithIds(&secList)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Remove SecurityGroup Rules. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return false, getErr
	}

	for _, delRule := range *securityRules {
		existCheck := false
		for _, baseRuleWithId := range *ruleWithIds {
			if equalsRule(delRule, baseRuleWithId.RuleInfo) {
				existCheck = true
				deleteRuleIds = append(deleteRuleIds, baseRuleWithId.Id)
				break
			}
		}
		if !existCheck {
			b, err := json.Marshal(delRule)
			err = errors.New(fmt.Sprintf("not Exist Rule : %s", string(b)))
			getErr := errors.New(fmt.Sprintf("Failed to Remove SecurityGroup Rules. err = %s", err.Error()))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return false, getErr
		}
	}
	for _, deleteRuleId := range deleteRuleIds {
		err := rules.Delete(context.TODO(), securityHandler.NetworkClient, deleteRuleId).ExtractErr()
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to Remove SecurityGroup Rules. err = %s", err.Error()))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return false, getErr
		}
	}
	LoggingInfo(hiscallInfo, start)
	return true, nil
}
func convertRuleProtocolOPToCB(protocol string) string {
	switch strings.ToUpper(protocol) {
	case "":
		return "all"
	default:
		return strings.ToLower(protocol)
	}
}

func convertRuleProtocolCBToOP(protocol string) (rules.RuleProtocol, error) {
	switch strings.ToUpper(protocol) {
	case "ALL":
		return "", nil
	case "ICMP", "TCP", "UDP":
		return rules.RuleProtocol(strings.ToLower(protocol)), nil
	}
	return "", errors.New("invalid Rule Protocol. The rule protocol of OpenStack must be specified accurately tcp, udp, icmp")
}

func convertRuleDirectionCBToOP(direction string) (rules.RuleDirection, error) {
	if strings.EqualFold(strings.ToLower(direction), Inbound) {
		return rules.DirIngress, nil
	}
	if strings.EqualFold(strings.ToLower(direction), Outbound) {
		return rules.DirEgress, nil
	}
	return "", errors.New("invalid Rule Direction. The rule Direction of OpenStack must be specified accurately inbound, outbound")
}

func convertRulePortRangeOPToCB(min int, max int, protocol string) (from string, to string) {
	if strings.ToLower(protocol) == ICMP || strings.ToLower(protocol) == "" {
		return "-1", "-1"
	} else {
		if min == 0 && max == 0 {
			return "1", "65535"
		}
		return strconv.Itoa(min), strconv.Itoa(max)
	}
}

func convertRulePortRangeCBToOP(from string, to string) (min int, max int, err error) {
	if from == "" || to == "" {
		return 0, 0, errors.New("invalid Rule PortRange")
	}
	fromInt, err := strconv.Atoi(from)
	if err != nil {
		return 0, 0, errors.New("invalid Rule PortRange")
	}
	toInt, err := strconv.Atoi(to)
	if err != nil {
		return 0, 0, errors.New("invalid Rule PortRange")
	}
	if fromInt == -1 || toInt == -1 {
		return 1, 65535, nil
	}
	if fromInt > 65535 || fromInt < -1 || toInt > 65535 || toInt < -1 {
		return 0, 0, errors.New("invalid Rule PortRange")
	}
	if fromInt == toInt {
		return fromInt, fromInt, nil
	} else {
		return fromInt, toInt, nil
	}
}

func equalsRule(pre irs.SecurityRuleInfo, post irs.SecurityRuleInfo) bool {
	if pre.ToPort == "-1" || pre.FromPort == "-1" {
		pre.FromPort = "1"
		pre.ToPort = "65535"
	}
	if post.ToPort == "-1" || post.FromPort == "-1" {
		post.FromPort = "1"
		post.ToPort = "65535"
	}
	return strings.ToLower(fmt.Sprintf("%#v", pre)) == strings.ToLower(fmt.Sprintf("%#v", post))
}

func convertCBRuleInfosToOpenStackRules(sgId string, sgRules *[]irs.SecurityRuleInfo) (*[]rules.CreateOpts, error) {
	openStackRuleCreateOpts := make([]rules.CreateOpts, len(*sgRules))
	for i, rule := range *sgRules {
		direction, err := convertRuleDirectionCBToOP(rule.Direction)
		if err != nil {
			return nil, err
		}
		var createRuleOpts rules.CreateOpts
		protocol, err := convertRuleProtocolCBToOP(rule.IPProtocol)
		if err != nil {
			return nil, err
		}
		etherType, err := checkIPAddressType(rule.CIDR)
		if err != nil {
			return nil, err
		}
		if strings.ToLower(rule.IPProtocol) == ICMP {
			createRuleOpts = rules.CreateOpts{
				Direction:      direction,
				EtherType:      etherType,
				SecGroupID:     sgId,
				Protocol:       protocol,
				RemoteIPPrefix: rule.CIDR,
			}
		} else {
			min, max, err := convertRulePortRangeCBToOP(rule.FromPort, rule.ToPort)
			if err != nil {
				return nil, err
			}
			createRuleOpts = rules.CreateOpts{
				Direction:      direction,
				EtherType:      etherType,
				SecGroupID:     sgId,
				PortRangeMin:   min,
				PortRangeMax:   max,
				Protocol:       protocol,
				RemoteIPPrefix: rule.CIDR,
			}
		}
		openStackRuleCreateOpts[i] = createRuleOpts
	}
	return &openStackRuleCreateOpts, nil
}

type securityRuleInfoWithId struct {
	Id       string
	RuleInfo irs.SecurityRuleInfo
}

func convertOpenStackRuleToCBRuleInfo(rawRules *rules.SecGroupRule) irs.SecurityRuleInfo {
	var direction string
	if strings.EqualFold(rawRules.Direction, string(rules.DirIngress)) {
		direction = Inbound
	} else {
		direction = Outbound
	}
	// EtherType 6=> ::/0 4=> 0.0.0.0/0
	cidr := rawRules.RemoteIPPrefix
	if cidr == "" {
		cidr = "0.0.0.0/0"
		if rules.RuleEtherType(rawRules.EtherType) == rules.EtherType6 {
			cidr = "::/0"
		}
	}
	ruleInfo := irs.SecurityRuleInfo{
		Direction:  direction,
		IPProtocol: convertRuleProtocolOPToCB(rawRules.Protocol),
		CIDR:       cidr,
	}

	if strings.ToLower(rawRules.Protocol) == ICMP {
		ruleInfo.FromPort = "-1"
		ruleInfo.ToPort = "-1"
	} else {
		min, max := convertRulePortRangeOPToCB(rawRules.PortRangeMin, rawRules.PortRangeMax, rawRules.Protocol)
		ruleInfo.FromPort = min
		ruleInfo.ToPort = max
	}

	return ruleInfo
}

func getRuleInfoWithIds(rawRules *[]rules.SecGroupRule) (*[]securityRuleInfoWithId, error) {
	var secRuleArrIds []securityRuleInfoWithId
	for _, rawRule := range *rawRules {
		ruleInfo := convertOpenStackRuleToCBRuleInfo(&rawRule)
		secRuleArrIds = append(secRuleArrIds, securityRuleInfoWithId{
			Id:       rawRule.ID,
			RuleInfo: ruleInfo,
		})
	}
	return &secRuleArrIds, nil
}

func (securityHandler *OpenStackSecurityHandler) getRawSecurity(securityIID irs.IID) (*secgroups.SecurityGroup, error) {
	if securityIID.SystemId == "" && securityIID.NameId == "" {
		return nil, errors.New("invalid IID")
	}
	if securityIID.SystemId != "" {
		return secgroups.Get(context.TODO(), securityHandler.ComputeClient, securityIID.SystemId).Extract()
	} else {
		pager, err := secgroups.List(securityHandler.ComputeClient).AllPages(context.TODO())
		if err != nil {
			return nil, err
		}
		rawSecurityGroups, err := secgroups.ExtractSecurityGroups(pager)
		for _, rawSeg := range rawSecurityGroups {
			if securityIID.NameId == rawSeg.Name {
				return &rawSeg, nil
			}
		}
		return nil, errors.New("not found SecurityGroup")
	}
}

func checkIPAddressType(cidr string) (rules.RuleEtherType, error) {
	cidrSplits := strings.Split(cidr, "/")

	if len(cidrSplits) != 2 {
		return "", errors.New(fmt.Sprintf("Invalid CIDR Address: %s\n", cidr))
	}
	ip := cidrSplits[0]
	if net.ParseIP(ip) == nil {
		return "", errors.New(fmt.Sprintf("Invalid CIDR Address: %s\n", cidr))
	}
	for i := 0; i < len(ip); i++ {
		switch ip[i] {
		case '.':
			return rules.EtherType4, nil
		case ':':
			return rules.EtherType6, nil
		}
	}
	return "", errors.New(fmt.Sprintf("Invalid CIDR Address: %s\n", cidr))
}

func (securityHandler *OpenStackSecurityHandler) ListIID() ([]*irs.IID, error) {
	cblogger.Info("Cloud driver: called ListIID()!!")
	hiscallInfo := GetCallLogScheme(securityHandler.ComputeClient.IdentityEndpoint, call.SECURITYGROUP, SecurityGroup, "ListIID()")

	start := call.Start()

	var iidList []*irs.IID

	allPages, err := secgroups.List(securityHandler.ComputeClient).AllPages(context.TODO())
	if err != nil {
		newErr := fmt.Errorf("Failed to Get secgroup information from Openstack!! : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(hiscallInfo, newErr)
		return make([]*irs.IID, 0), newErr

	}

	allSecugroups, err := secgroups.ExtractSecurityGroups(allPages)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get secgroups List from Openstack!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		LoggingError(hiscallInfo, newErr)
		return make([]*irs.IID, 0), newErr
	}

	for _, secgroups := range allSecugroups {
		var iid irs.IID
		iid.SystemId = secgroups.ID
		iid.NameId = secgroups.Name

		iidList = append(iidList, &iid)
	}

	LoggingInfo(hiscallInfo, start)
	return iidList, nil
}

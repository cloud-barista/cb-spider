// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// program by ysjeon@mz.co.kr, 2019.07.
// modify by devunet@mz.co.kr, 2019.11.

package resources

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	compute "google.golang.org/api/compute/v1"
)

type GCPSecurityHandler struct {
	Region     idrv.RegionInfo
	Ctx        context.Context
	Client     *compute.Service
	Credential idrv.CredentialInfo
}

const (
	Const_SecurityRule_Add    = "add"
	Const_SecurityRule_Remove = "remove"

	Const_Firewall_Allow = true
	Const_Firewall_Deny  = false

	Const_GCP_Direction_INGRESS = "INGRESS"
	Const_GCP_Direction_EGRESS  = "EGRESS"

	Const_Spider_Direction_INBOUND  = "inbound"
	Const_Spider_Direction_OUTBOUND = "outbound"

	Const_IPPROTOCOL_ALL  = "ALL"
	Const_IPPROTOCOL_TCP  = "TCP"
	Const_IPPROTOCOL_UDP  = "UDP"
	Const_IPPROTOCOL_ICMP = "ICMP"
	Const_IPPROTOCOL_ETC  = "ETC"
)

// Common rules for security groups:
// - Spider does not provide priority between rules
// - The same rule cannot be defined twice
// - Adding an identical rule is an error
// - Removing a rule that does not exist is an error
// - Rules are identical when direction, ipprotocol, from port, to port and cidr are the same
// - If an add request contains one or more rules that already exist, an error is returned
//   together with all the existing rules
// - AddRules/RemoveRules check every rule for existence

// GCP notes:
// - GCP has no Security Group (SG).
// - GCP defines individual firewalls and applies several of them to a VM.
// - An SG is provided by treating a tag as the SG and adding each rule as a firewall.
//   - An SG without rules keeps a firewall with the unused port 0, since GCP does not allow an empty firewall ruleset.
//   - A firewall has a single direction and cidr, so rules with different direction or cidr become separate firewalls.
//   - A valid SG name is at most 57 characters (63 minus 6 for '-basic', '-i-xxx', '-o-xxx').
// E.g. for the SG name sg-test the firewall name is composed and the SG is grouped by tag:
//   inbound TCP/22/22/0.0.0.0/0 => firewall name=sg-test-basic, tag=sg-test (port 0 is always added)
//   inbound TCP/80/80/0.0.0.0/0 => firewall name=sg-test-i-001, tag=sg-test (first inbound rule)
//   outbound UDP/1000/1000/1.2.3.4/32 => firewall name=sg-test-o-001, tag=sg-test (first outbound rule)

// CreateSecurity creates a security group. In GCP a security group is a tag: each firewall gets tag = securityGroupName.
// GCP's default egress policy is allow all, so two default outbound rules are added:
// an all-deny rule with the lowest priority (65535) and an all-allow rule (priority 1000).
// An outbound all-open rule in the user request is skipped, as it is created by default.
func (securityHandler *GCPSecurityHandler) CreateSecurity(securityReqInfo irs.SecurityReqInfo) (irs.SecurityInfo, error) {
	cblogger.Debug(securityReqInfo)

	var addFilewallList []compute.Firewall // List of firewalls to add
	var errorFirewallList []string         // List of errors

	vNetworkHandler := GCPVPCHandler{
		Client:     securityHandler.Client,
		Region:     securityHandler.Region,
		Ctx:        securityHandler.Ctx,
		Credential: securityHandler.Credential,
	}

	vNetInfo, errVnet := vNetworkHandler.GetVPC(securityReqInfo.VpcIID)
	cblogger.Debug(vNetInfo)

	if errVnet != nil {
		cblogger.Error(errVnet)
		return irs.SecurityInfo{}, errVnet
	}

	if len(*securityReqInfo.SecurityRules) < 1 {
		return irs.SecurityInfo{}, errors.New("invalid value - The SecurityRules policy to add is empty")
	}

	projectID := securityHandler.Credential.ProjectID

	// Add the default firewalls: one inbound (-basic) and one outbound (-o-001)
	reqEgressCount := 1
	reqIngressCount := 1

	cblogger.Debug("Add default outbound deny.")
	// GCP allows all egress by default (implied rule), so the all-deny rule is required for the Spider
	// rule semantics: a failure to add it fails the create.
	_, err := securityHandler.insertDefaultOutboundPolicy(projectID, securityReqInfo.VpcIID.SystemId, securityReqInfo.IId.NameId, reqEgressCount)
	if err != nil {
		err = fmt.Errorf("failed to add the default outbound deny rule: %w", err)
		cblogger.Error(err)
		return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(securityReqInfo.IId.NameId, err)
	}

	cblogger.Debug("Add default outbound allow.")
	reqEgressCount++ // Increment the count

	defaultOutboundAllowSecurityRuleInfo := irs.SecurityRuleInfo{
		FromPort:   "", // All when not specified
		IPProtocol: Const_IPPROTOCOL_ALL,
		Direction:  Const_GCP_Direction_EGRESS,
		CIDR:       "0.0.0.0/0",
	}
	defaultOutboundAllowFireWall, err := setNewFirewall(defaultOutboundAllowSecurityRuleInfo, projectID, securityReqInfo.VpcIID.SystemId, securityReqInfo.IId.NameId, reqEgressCount, Const_Firewall_Allow)
	if err != nil {
		return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(securityReqInfo.IId.NameId, err)
	}
	defaultOutboundAllowFireWall.Priority = 1000 // Priority of the default allow rule
	_, err = securityHandler.firewallInsert(defaultOutboundAllowFireWall)
	if err != nil {
		cblogger.Debug(err)
		return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(securityReqInfo.IId.NameId, err)
	}
	cblogger.Debug(defaultOutboundAllowFireWall)
	reqEgressCount++ // Increment the count

	reqSecurityRules := *securityReqInfo.SecurityRules

	for itemIndex, item := range reqSecurityRules {
		firewallFromPort := item.FromPort
		firewallToPort := item.ToPort
		firewallIPProtocol := item.IPProtocol
		firewallCIDR := item.CIDR

		firewallDirection := switchDirectionSpiderAndGCP(item.Direction, "GCP") // "GCP" when sending to GCP, "SPIDER" when used by Spider

		// An outbound all-allow/deny rule is defined when the SecurityGroup is created, so a duplicate request is skipped
		// An outbound all-open rule is added automatically on creation, so skip it if the user requests it
		if strings.EqualFold(firewallFromPort, "-1") && strings.EqualFold(firewallToPort, "-1") && strings.EqualFold(firewallIPProtocol, "all") && strings.EqualFold(firewallDirection, Const_GCP_Direction_EGRESS) && strings.EqualFold(firewallCIDR, "0.0.0.0/0") {
			cblogger.Info("outbound all opened rule already exists. continue")
			continue
		}

		var fireWall compute.Firewall
		if strings.EqualFold(firewallDirection, Const_GCP_Direction_INGRESS) {
			fireWall, err = setNewFirewall(item, projectID, securityReqInfo.VpcIID.SystemId, securityReqInfo.IId.NameId, reqIngressCount, Const_Firewall_Allow)
			if err != nil {
				errorFirewallList = append(errorFirewallList, err.Error())
			}
			reqIngressCount++
		} else if strings.EqualFold(firewallDirection, Const_GCP_Direction_EGRESS) {
			fireWall, err = setNewFirewall(item, projectID, securityReqInfo.VpcIID.SystemId, securityReqInfo.IId.NameId, reqEgressCount, Const_Firewall_Allow)
			if err != nil {
				errorFirewallList = append(errorFirewallList, err.Error())
			}
			reqEgressCount++
		} else {
			// No direction: skip
			errorFirewallList = append(errorFirewallList, "there no direction")
			continue
		}

		cblogger.Info("Firewall policy to be created.", itemIndex, firewallDirection, reqEgressCount, reqIngressCount)
		cblogger.Debug(fireWall)

		addFilewallList = append(addFilewallList, fireWall)

	}

	if len(errorFirewallList) > 0 {
		return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(securityReqInfo.IId.NameId, errors.New(strings.Join(errorFirewallList, ",")))
	}

	for _, addFirewall := range addFilewallList {
		_, err := securityHandler.firewallInsert(addFirewall)
		if err != nil {
			errorFirewallList = append(errorFirewallList, err.Error())
			return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(securityReqInfo.IId.NameId, errors.New(strings.Join(errorFirewallList, ",")))
		}
	}

	securityInfo, err := securityHandler.GetSecurity(irs.IID{SystemId: securityReqInfo.IId.NameId})
	//securityInfo, _ := securityHandler.GetSecurityByTag(irs.IID{SystemId: securityReqInfo.IId.NameId})
	if err != nil {
		return irs.SecurityInfo{}, securityHandler.rollbackCreatedSecurity(securityReqInfo.IId.NameId, err)
	}

	// Rules are fetched grouped by tag
	return securityInfo, nil
}

func (securityHandler GCPSecurityHandler) getOperationsStatus(ch chan string, projectID string, operationName string, operationType string) {
	// global : firewall
	// region : vpc

	errWait := securityHandler.WaitUntilComplete(operationName)
	if errWait != nil {
		cblogger.Errorf("Waiting for SecurityGroup creation completion failed.")
		cblogger.Error(errWait)
	}

	cblogger.Info("getOperationsStatus ", operationName)
	ch <- operationName
}

// setNewFirewall builds a firewall rule: one firewall per direction and port.
func setNewFirewall(ruleInfo irs.SecurityRuleInfo, projectID string, vpcSystemId string, securityGroupName string, sequence int, isAllow bool) (compute.Firewall, error) {

	port, err := setFromPortToPort(ruleInfo.IPProtocol, ruleInfo.FromPort, ruleInfo.ToPort)
	if err != nil {
		return compute.Firewall{}, err
	}

	var firewallAllowed []*compute.FirewallAllowed
	var firewallDenied []*compute.FirewallDenied

	if isAllow {
		if port == "" {
			firewallAllowed = append(firewallAllowed, &compute.FirewallAllowed{
				IPProtocol: ruleInfo.IPProtocol,
			})
		} else {
			firewallAllowed = append(firewallAllowed, &compute.FirewallAllowed{
				IPProtocol: ruleInfo.IPProtocol,
				Ports: []string{
					port,
				},
			})
		}
	} else {
		if port == "" {
			firewallDenied = append(firewallDenied, &compute.FirewallDenied{
				IPProtocol: ruleInfo.IPProtocol,
			})
		} else {
			firewallDenied = append(firewallDenied, &compute.FirewallDenied{
				IPProtocol: ruleInfo.IPProtocol,
				Ports: []string{
					port,
				},
			})
		}
	}

	cidr := ruleInfo.CIDR
	firewallDirection := switchDirectionSpiderAndGCP(ruleInfo.Direction, "GCP") // "GCP" when sending to GCP, "SPIDER" when used by Spider

	prefix := "https://www.googleapis.com/compute/v1/projects/" + projectID
	networkURL := prefix + "/global/networks/" + vpcSystemId

	// default = -basic, inbound = -i-xxx, outbount = -o-xxx
	firewallName := ""
	if strings.EqualFold(firewallDirection, Const_GCP_Direction_INGRESS) {
		sequenceStr := lpad(strconv.Itoa(sequence), "0", 3)
		firewallName = securityGroupName + "-i-" + sequenceStr
	} else if strings.EqualFold(firewallDirection, Const_GCP_Direction_EGRESS) {
		sequenceStr := lpad(strconv.Itoa(sequence), "0", 3)
		firewallName = securityGroupName + "-o-" + sequenceStr
	}

	fireWall := compute.Firewall{
		Name:      firewallName,
		Allowed:   firewallAllowed,
		Denied:    firewallDenied,
		Direction: firewallDirection,
		Network:   networkURL,
		TargetTags: []string{
			securityGroupName,
		},
	}

	// CIDR: ingress uses sourceRanges and egress uses destinationRanges (only one of them can be set)
	if strings.EqualFold(firewallDirection, Const_GCP_Direction_INGRESS) {
		fireWall.SourceRanges = []string{cidr}
	} else if strings.EqualFold(firewallDirection, Const_GCP_Direction_EGRESS) {
		fireWall.DestinationRanges = []string{cidr}
	}

	cblogger.Info("firewallset : ", fireWall)
	return fireWall, nil
}

// setFromPortToPort returns the port value for the ipProtocol:
// all : from=-1, to=-1
// tcp : from= 1~65535, to=1~65535
// udp : from= 1~65535, to=1~65535 (GCP allows an unspecified port for all, but Spider uses 1~65535)
// icmp : from=-1, to=-1

func setFromPortToPort(ipProtocol string, fromPort string, toPort string) (string, error) {
	returnPort := ""
	if strings.EqualFold(ipProtocol, "all") || strings.EqualFold(ipProtocol, "icmp") {
		returnPort = ""
	} else if strings.EqualFold(ipProtocol, "tcp") || strings.EqualFold(ipProtocol, "udp") {
		// fromPort and toPort must be within 1~65535
		fp, err := strconv.ParseInt(fromPort, 0, 64)
		if err != nil {
			return "", err
		}
		if fp < 1 || fp > 65535 {
			return "", errors.New("invalid value - port range : 1~65535 but fromPort is " + fromPort + ". ")
		}

		tp, err := strconv.ParseInt(toPort, 0, 64)
		if err != nil {
			return "", err
		}
		if tp < 1 || tp > 65535 {
			return "", errors.New("invalid value - port range : 1~65535 but toPort is " + toPort + ". ")
		}

		if fromPort == "-1" || toPort == "-1" {
			if (fromPort == "-1" && toPort == "-1") || (fromPort == "-1" && toPort == "") || (fromPort == "" && toPort == "-1") {
				returnPort = ""
			} else if fromPort == "-1" {
				returnPort = toPort
			} else {
				returnPort = fromPort
			}
		} else {
			// Both given
			if toPort != "" && fromPort != "" {
				returnPort = fromPort + "-" + toPort
				// No From Port
			} else if toPort != "" && fromPort == "" {
				returnPort = toPort
				// No To Port
			} else if toPort == "" && fromPort != "" {
				returnPort = fromPort
			} else {
				returnPort = ""
			}
		}
	}
	return returnPort, nil
}

// lpad left-pads the string: source, pad value, total length
func lpad(sequence string, pad string, plength int) string {
	for i := len(sequence); i < plength; i++ {
		sequence = pad + sequence
	}
	return sequence
}

func (securityHandler *GCPSecurityHandler) ListSecurity() ([]*irs.SecurityInfo, error) {

	firewallList, err := securityHandler.firewallList("")
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}
	var securityInfoList []*irs.SecurityInfo
	for _, firewallInfo := range firewallList {
		securityInfo, err := convertFromFirewallToSecurityInfo(firewallInfo)
		if err != nil {
			//500  convert Error
			return nil, err
		}
		securityInfoList = append(securityInfoList, &securityInfo)
	}
	cblogger.Info("securityInfoList = ", securityInfoList)

	return securityInfoList, nil
}

// GetSecurity gets all firewalls of the security group by TAG,
// so it extracts the matching TAG from the project's whole list.
func (securityHandler *GCPSecurityHandler) GetSecurity(securityIID irs.IID) (irs.SecurityInfo, error) {

	securityGroupTag := securityIID.SystemId

	firewallList, err := securityHandler.firewallList(securityGroupTag)
	if err != nil {
		cblogger.Error(err)
		return irs.SecurityInfo{}, err
	}
	var securityInfo irs.SecurityInfo
	for _, firewallInfo := range firewallList {
		itemName := ""
		// Extract the name to compare from itemName: the tag if present, otherwise item.Name
		for _, item := range firewallInfo.Items {
			// Look up by tag if present
			sourceTag := getTagFromTags(item.Name, item.SourceTags)
			if sourceTag != "" {
				itemName = sourceTag
				break
			}
			targetTag := getTagFromTags(item.Name, item.TargetTags)
			if targetTag != "" {
				itemName = targetTag
				break
			}
			itemName = item.Name
		}

		if strings.EqualFold(itemName, securityGroupTag) {
			tempSecurityInfo, err := convertFromFirewallToSecurityInfo(firewallInfo) // Convert to securityInfo; it carries the name, so that name is used
			if err != nil {
				//500  convert Error
				return irs.SecurityInfo{}, err
			}
			securityInfo = tempSecurityInfo
			break
		}
	}

	cblogger.Debug("securityInfo : ", securityInfo)
	if securityInfo.IId.SystemId == "" {
		return irs.SecurityInfo{}, fmt.Errorf("The SecurityGroup [%s] not found", securityGroupTag)
	}
	return securityInfo, nil
}

// DeleteSecurity deletes the security group (the firewalls with the tag)
// rollbackCreatedSecurity deletes the firewalls that CreateSecurity made for the security group
// (tag securityGroupTag) before failing. It returns the original error, with the rollback failure
// added when the delete fails too.
func (securityHandler *GCPSecurityHandler) rollbackCreatedSecurity(securityGroupTag string, cause error) error {
	if _, delErr := securityHandler.DeleteSecurity(irs.IID{SystemId: securityGroupTag}); delErr != nil {
		cblogger.Errorf("rollback CreateSecurity: failed to delete the firewalls of the security group %s: %v", securityGroupTag, delErr)
		return fmt.Errorf("%w (rollback failed: could not delete the firewalls of the security group %s: %v)", cause, securityGroupTag, delErr)
	}
	return cause
}

func (securityHandler *GCPSecurityHandler) DeleteSecurity(securityIID irs.IID) (bool, error) {
	securityGroupTag := securityIID.SystemId

	cblogger.Info("Delete Security ", securityGroupTag)
	// List the firewalls with the tag
	firewallList, err := securityHandler.firewallList(securityGroupTag)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	cblogger.Info("Deleting target SecurityGroup.", len(firewallList))
	for index, firewallInfo := range firewallList {
		cblogger.Info("Deleting target SecurityGroup item.", len(firewallInfo.Items), " index = ", index)
		// Return the error: a firewall that cannot be deleted must not be reported as success
		if _, err := securityHandler.firewallDelete(securityGroupTag, "", firewallInfo); err != nil {
			//500  convert Error
			return false, err
		}
	}
	return true, nil
}

// insertDefaultOutboundPolicy adds an all-deny outbound rule with the lowest priority (65535), since GCP outbound is all-allow by default.
func (securityHandler *GCPSecurityHandler) insertDefaultOutboundPolicy(projectID string, vpcID string, securityID string, egressCount int) (bool, error) {

	cblogger.Info("Default outbound ")
	defaultOutboundDenySecurityRuleInfo := irs.SecurityRuleInfo{
		FromPort:   "", // All when not specified
		IPProtocol: "ALL",
		Direction:  "EGRESS",
		CIDR:       "0.0.0.0/0",
	}
	defaultOutboundDenyFireWall, err := setNewFirewall(defaultOutboundDenySecurityRuleInfo, projectID, vpcID, securityID, egressCount, Const_Firewall_Deny)
	if err != nil {
		return false, err
	}
	defaultOutboundDenyFireWall.Priority = 65535 // The default firewall has the lowest priority: all deny
	_, err = securityHandler.firewallInsert(defaultOutboundDenyFireWall)
	if err != nil {
		cblogger.Debug(err)
		return false, err
	}
	cblogger.Debug(defaultOutboundDenyFireWall)
	return true, nil
}

func (securityHandler *GCPSecurityHandler) AddRules(sgIID irs.IID, securityRules *[]irs.SecurityRuleInfo) (irs.SecurityInfo, error) {
	cblogger.Debug(*securityRules)

	projectID := securityHandler.Credential.ProjectID
	securityGroupTag := sgIID.SystemId
	vpcId := ""
	existsAllDenyOutbound := false

	var addFilewallList []compute.Firewall // List of firewalls to add
	var errorFirewallList []string         // List of errors

	// Check whether it already exists
	firewallList, err := securityHandler.firewallList(securityGroupTag)
	if err != nil {
		cblogger.Error(err)
		return irs.SecurityInfo{}, err
	}

	// Extract the securityInfo
	var searchSecurityInfo irs.SecurityInfo
	var tempSecurityRules []irs.SecurityRuleInfo

	for _, firewallInfo := range firewallList {
		tempSecurityInfo, err := convertFromFirewallToSecurityInfo(firewallInfo) // Convert to securityInfo; it carries the name, so that name is used
		if err != nil {
			//500  convert Error
			return irs.SecurityInfo{}, err
		}
		for _, ruleInfo := range *tempSecurityInfo.SecurityRules {
			tempSecurityRules = append(tempSecurityRules, ruleInfo)
		}

		// Check whether the default deny-all rule exists; add it if not
		if !existsAllDenyOutbound { // No need to search again once found
			for _, firewallItem := range firewallInfo.Items {
				cidr := strings.Join(firewallItem.DestinationRanges, ", ")
				if strings.Index(cidr, "0.0.0.0/0") == -1 {
					continue
				}
				if strings.EqualFold(firewallItem.Direction, Const_GCP_Direction_INGRESS) { // Check egress only
					continue
				}

				for _, firewallDeny := range firewallItem.Denied {
					if strings.EqualFold(firewallDeny.IPProtocol, "all") && len(firewallDeny.Ports) == 0 {
						existsAllDenyOutbound = true
						break
					}
				}
			}
		}
		searchSecurityInfo.VpcIID = tempSecurityInfo.VpcIID
		vpcId = tempSecurityInfo.VpcIID.SystemId
	}
	searchSecurityInfo.SecurityRules = &tempSecurityRules

	// Return the existing rules if an identical rule exists
	sameRuleList := sameRuleCheck(searchSecurityInfo.SecurityRules, securityRules, Const_SecurityRule_Add)
	if len(*sameRuleList) > 0 {
		return irs.SecurityInfo{}, errors.New("Same SecurityRule exists")
	}

	addFilewallList, nextEgressSequence, err := newAddRuleFirewalls(*securityRules, projectID, searchSecurityInfo.VpcIID.SystemId, securityGroupTag, firewallList)
	if err != nil {
		return irs.SecurityInfo{}, err
	}

	for _, addFirewall := range addFilewallList {
		_, err := securityHandler.firewallInsert(addFirewall)
		if err != nil {
			errorFirewallList = append(errorFirewallList, err.Error())
			return irs.SecurityInfo{}, errors.New(strings.Join(errorFirewallList, ","))
		}
	}

	// Add the all-deny outbound rule if it is missing
	cblogger.Info("existsAllDenyOutbound ----------------- ", existsAllDenyOutbound)
	if !existsAllDenyOutbound {
		cblogger.Info("default outbound all deny does not exist, create one")
		// use the sequence after the egress rules added above, so that the deny rule name does not collide with them
		_, err = securityHandler.insertDefaultOutboundPolicy(projectID, vpcId, securityGroupTag, nextEgressSequence)
		if err != nil {
			err = fmt.Errorf("failed to add the default outbound deny rule: %w", err)
			cblogger.Error(err)
			return irs.SecurityInfo{}, err
		}
	}
	return securityHandler.GetSecurity(sgIID)
}

// newAddRuleFirewalls builds the firewalls for the rules to add, numbering them after the existing
// firewalls of the security group. It also returns the next free egress sequence, which is past the
// egress rules built here.
func newAddRuleFirewalls(rules []irs.SecurityRuleInfo, projectID, vpcID, securityGroupTag string, firewallList []compute.FirewallList) ([]compute.Firewall, int, error) {
	ingressSequence := maxFirewallSequence(firewallList, Const_GCP_Direction_INGRESS) + 1
	egressSequence := maxFirewallSequence(firewallList, Const_GCP_Direction_EGRESS) + 1

	var firewalls []compute.Firewall
	var errorList []string
	for _, item := range rules {
		firewallDirection := switchDirectionSpiderAndGCP(item.Direction, "GCP") // "GCP" when sending to GCP, "SPIDER" when used by Spider

		var fireWall compute.Firewall
		var err error
		if strings.EqualFold(firewallDirection, Const_GCP_Direction_INGRESS) {
			fireWall, err = setNewFirewall(item, projectID, vpcID, securityGroupTag, ingressSequence, Const_Firewall_Allow)
			ingressSequence++
		} else if strings.EqualFold(firewallDirection, Const_GCP_Direction_EGRESS) {
			fireWall, err = setNewFirewall(item, projectID, vpcID, securityGroupTag, egressSequence, Const_Firewall_Allow)
			egressSequence++
		} else {
			// No direction: skip
			cblogger.Info("no direction : ", firewallDirection)
			errorList = append(errorList, "there is no direction ")
			continue
		}
		if err != nil {
			errorList = append(errorList, err.Error())
		}

		firewalls = append(firewalls, fireWall)
	}

	if len(errorList) > 0 {
		return nil, 0, errors.New(strings.Join(errorList, ","))
	}
	return firewalls, egressSequence, nil
}

// RemoveRules deletes the firewalls whose rule equals a requested SecurityRule of the security group.
// Rules can only be added as allow, so only allow rules can be deleted.
func (securityHandler *GCPSecurityHandler) RemoveRules(sgIID irs.IID, securityRules *[]irs.SecurityRuleInfo) (bool, error) {
	cblogger.Debug(*securityRules)

	projectID := securityHandler.Credential.ProjectID
	securityGroupTag := sgIID.SystemId
	existsAllDenyOutbound := false
	vpcId := ""

	firewallList, err := securityHandler.firewallList(securityGroupTag)
	if err != nil {
		return false, err
	}

	var searchSecurityInfo irs.SecurityInfo
	var tempSecurityRules []irs.SecurityRuleInfo

	for _, firewallInfo := range firewallList {
		tempSecurityInfo, err := convertFromFirewallToSecurityInfo(firewallInfo) // Convert to securityInfo; it carries the name, so that name is used
		if err != nil {
			//500  convert Error
			return false, err
		}
		for _, ruleInfo := range *tempSecurityInfo.SecurityRules {
			tempSecurityRules = append(tempSecurityRules, ruleInfo)
		}
		searchSecurityInfo.VpcIID = tempSecurityInfo.VpcIID
		vpcId = tempSecurityInfo.VpcIID.SystemId

		// Check whether the default deny-all rule exists; add it if not
		if !existsAllDenyOutbound { // No need to search again once found
			for _, firewallItem := range firewallInfo.Items {
				cidr := strings.Join(firewallItem.DestinationRanges, ", ")
				if strings.Index(cidr, "0.0.0.0/0") == -1 {
					continue
				}
				if strings.EqualFold(firewallItem.Direction, Const_GCP_Direction_INGRESS) { // Check egress only
					continue
				}

				for _, firewallDeny := range firewallItem.Denied {
					if strings.EqualFold(firewallDeny.IPProtocol, "all") && len(firewallDeny.Ports) == 0 {
						existsAllDenyOutbound = true
						break
					}
				}
			}
		}
	}
	searchSecurityInfo.SecurityRules = &tempSecurityRules

	// A rule that does not exist cannot be deleted: return an error
	sameRuleList := sameRuleCheck(searchSecurityInfo.SecurityRules, securityRules, Const_SecurityRule_Remove)
	if len(*sameRuleList) > 0 {
		return false, errors.New("Same SecurityRule does not exist")
	}

	for _, securityRule := range *securityRules {
		// Extract the resource ID of the firewall to delete
		resourceId := ""
		for _, firewallInfo := range firewallList {
			for _, item := range firewallInfo.Items {
				var portArr []string
				var fromPort string
				var toPort string
				var ipProtocol string

				cidr := ""
				spiderDirection := switchDirectionSpiderAndGCP(item.Direction, "SPIDER") // "GCP" when sending to GCP, "SPIDER" when used by Spider
				if strings.EqualFold(spiderDirection, Const_Spider_Direction_OUTBOUND) {
					cidr = strings.Join(item.DestinationRanges, ", ")
				} else {
					cidr = strings.Join(item.SourceRanges, ", ")
				}

				for _, firewallRule := range item.Allowed {
					cblogger.Info("firewallRule : ", firewallRule)
					if ports := firewallRule.Ports; ports != nil {

						portArr = strings.Split(firewallRule.Ports[0], "-")
						fromPort = portArr[0]
						if len(portArr) > 1 {
							toPort = portArr[len(portArr)-1]
						} else {
							toPort = ""
						}

					} else { // Insert drops a missing port, delete fills it in
						fromPort = "-1"
						toPort = "-1"
					}

					ipProtocol = firewallRule.IPProtocol
				} // end of firewall rule

				securityFromPort := securityRule.FromPort
				securityToPort := securityRule.ToPort
				if strings.EqualFold(securityFromPort, securityToPort) && !strings.EqualFold(securityFromPort, "-1") && !strings.EqualFold(securityToPort, "-1") {
					securityToPort = ""
				}

				if !strings.EqualFold(spiderDirection, securityRule.Direction) {
					continue
				}
				if !strings.EqualFold(cidr, securityRule.CIDR) {
					continue
				}
				if !strings.EqualFold(ipProtocol, securityRule.IPProtocol) {
					continue
				}

				// Resource ID with the same conditions
				if strings.EqualFold(fromPort, securityFromPort) && strings.EqualFold(toPort, securityToPort) {
					resourceId = item.Name
					break
				}
			}

			if strings.EqualFold(resourceId, "") {
				cblogger.Info("cannot get a resourceID : ")
				continue
			}

			// Delete
			_, err := securityHandler.firewallDelete(securityGroupTag, resourceId, firewallInfo)
			if err != nil {
				return false, err
			}
		}
	}

	// Add the all-deny outbound rule if it is missing
	cblogger.Info("existsAllDenyOutbound ----------------- ", existsAllDenyOutbound)
	if !existsAllDenyOutbound {
		cblogger.Info("default outbound all deny does not exist, create one")
		maxEgessCount := maxFirewallSequence(firewallList, Const_GCP_Direction_EGRESS)
		maxEgessCount++
		_, err = securityHandler.insertDefaultOutboundPolicy(projectID, vpcId, securityGroupTag, maxEgessCount)
		if err != nil {
			err = fmt.Errorf("the rules were removed, but adding the default outbound deny rule failed: %w", err)
			cblogger.Error(err)
			return false, err
		}
	}
	return true, nil
}

// getFirewallNameFromTags returns the name if one of the tags matches
func getFirewallNameFromTags(itemName string, tags []string) string {
	// Check whether the name matches one of the tags
	for _, tag := range tags {
		// By the naming rule itemName is tag + suffix, so the tag must be a prefix of itemName
		if tag != "" && strings.Index(itemName, tag) == 0 {
			if strings.Index(itemName, tag+"-basic") == 0 {
				return itemName
			}
			if strings.Index(itemName, tag+"-i-") == 0 {
				return itemName
			}
			if strings.Index(itemName, tag+"-o-") == 0 {
				return itemName
			}
		}
	}
	return ""
}

func getTagFromTags(itemName string, tags []string) string {
	// Check whether the name matches one of the tags
	for _, tag := range tags {
		// By the naming rule itemName is tag + suffix, so the tag must be a prefix of itemName
		cblogger.Debug("itemName : ", itemName, tag, strings.Index(itemName, tag))
		if tag != "" && strings.Index(itemName, tag) == 0 {
			if strings.Index(itemName, tag+"-basic") == 0 {
				return tag
			}
			if strings.Index(itemName, tag+"-i-") == 0 {
				return tag
			}
			if strings.Index(itemName, tag+"-o-") == 0 {
				return tag
			}
		}
	}
	return ""
}

// A firewall can have several tags: check whether the name is among them
func existsNameInTags(name string, tags []string) bool {
	for _, tag := range tags {
		if strings.EqualFold(tag, name) {
			return true
		}
	}
	return false
}

// extractFirewallList groups the fetched firewallList into security groups:
// by the same tag if there is one, otherwise by item.Name.
func extractFirewallList(firewallList compute.FirewallList, reqTag string) []compute.FirewallList {

	// Group the fetched list by tag
	securityGroupNameMap := make(map[string]string)

	if reqTag != "" {
		securityGroupNameMap[reqTag] = reqTag
	} else {
		for _, item := range firewallList.Items {
			// Group by tag when the tag (or tag + suffix) matches, otherwise by name
			itemName := item.Name

			sourceTag := getTagFromTags(itemName, item.SourceTags)
			if sourceTag != "" {
				securityGroupNameMap[sourceTag] = sourceTag
				continue
			}

			targetTag := getTagFromTags(itemName, item.TargetTags)
			if targetTag != "" {
				securityGroupNameMap[targetTag] = targetTag
				continue
			}

			// Not found: use item.Name
			securityGroupNameMap[itemName] = itemName
		}
	}

	cblogger.Debug("********* ", securityGroupNameMap)
	var returnFirewallList []compute.FirewallList
	for _, sgKey := range securityGroupNameMap {
		var returnFirewall compute.FirewallList
		var returnFirewallItemList []*compute.Firewall
		for _, item := range firewallList.Items {
			if existsNameInTags(sgKey, item.SourceTags) {
				returnFirewallItemList = append(returnFirewallItemList, item)
				continue
			}
			if existsNameInTags(sgKey, item.TargetTags) {
				returnFirewallItemList = append(returnFirewallItemList, item)
				continue
			}

			if strings.EqualFold(sgKey, item.Name) {
				returnFirewallItemList = append(returnFirewallItemList, item)
			}
		}
		returnFirewall.Items = returnFirewallItemList
		returnFirewallList = append(returnFirewallList, returnFirewall)
	}

	return returnFirewallList
}

// convertFromFirewallToSecurityInfo converts a firewallList to securityInfo (conversion only).
// The securityGroupTag is used as the name if there is one, otherwise the item name.
func convertFromFirewallToSecurityInfo(firewallList compute.FirewallList) (irs.SecurityInfo, error) {
	var securityInfo irs.SecurityInfo
	var securityRules []irs.SecurityRuleInfo

	// length check
	firewallItems := firewallList.Items
	if len(firewallItems) == 0 {
		return irs.SecurityInfo{}, errors.New("The SecurityRules has no items")
	}
	for _, item := range firewallList.Items {
		securityGroupName := item.Name
		hasSecurityGroupNameFound := false

		sourceTag := getTagFromTags(item.Name, item.SourceTags)
		if sourceTag != "" {
			securityGroupName = sourceTag
			hasSecurityGroupNameFound = true
		}

		if !hasSecurityGroupNameFound {
			targetTag := getTagFromTags(item.Name, item.TargetTags)
			if targetTag != "" {
				securityGroupName = targetTag
				hasSecurityGroupNameFound = true
			}
		}
		cblogger.Debug("get security list result : ", item)

		cblogger.Debug("SourceTags : ", item.SourceTags)
		cblogger.Debug("TargetTags : ", item.TargetTags)

		spiderDirection := switchDirectionSpiderAndGCP(item.Direction, "SPIDER") // "GCP" when sending to GCP, "SPIDER" when used by Spider
		cidr := ""

		if strings.EqualFold(spiderDirection, Const_Spider_Direction_INBOUND) {
			cidr = strings.Join(item.SourceRanges, ", ")
		} else {
			cidr = strings.Join(item.DestinationRanges, ", ")
		}
		cblogger.Debug("cidr : ", cidr)

		var portArr []string
		var fromPort string
		var toPort string
		var ipProtocol string

		for _, firewallRule := range item.Allowed {
			ipProtocol = firewallRule.IPProtocol
			cblogger.Debug("ipProtocol : ", ipProtocol)
			if strings.EqualFold(ipProtocol, "all") || strings.EqualFold(ipProtocol, "icmp") {
				fromPort = "-1"
				toPort = "-1"
			} else if strings.EqualFold(ipProtocol, "tcp") || strings.EqualFold(ipProtocol, "udp") {
				if ports := firewallRule.Ports; ports != nil {
					portArr = strings.Split(firewallRule.Ports[0], "-")
					// fromPort and toPort must be within 1~65535
					fromPort = portArr[0]
					if len(portArr) > 1 {
						toPort = portArr[1]
					} else {
						toPort = fromPort
					}
				}
			} else {
				fromPort = "-1"
				toPort = "-1"
			}

			ruleInfo := irs.SecurityRuleInfo{
				FromPort:   fromPort,
				ToPort:     toPort,
				IPProtocol: ipProtocol,
				Direction:  spiderDirection,
				CIDR:       cidr,
			}
			securityRules = append(securityRules, ruleInfo)
		} // end of firewall rule

		vpcArr := strings.Split(item.Network, "/")
		vpcName := vpcArr[len(vpcArr)-1]
		securityInfo = irs.SecurityInfo{
			IId: irs.IID{
				NameId:   securityGroupName,
				SystemId: securityGroupName, // The tag if found, otherwise the item name
			},
			VpcIID: irs.IID{
				NameId:   vpcName,
				SystemId: vpcName,
			},

			SecurityRules: &securityRules,
		}
		cblogger.Debug("securityRules : ", securityRules)
		cblogger.Debug("securityRules length: ", len(securityRules))
	} // end of result.items
	cblogger.Debug("securityInfo : ", securityInfo)
	securityInfo.KeyValueList = irs.StructToKeyValueList(firewallList)
	return securityInfo, nil
}

// switchDirectionSpiderAndGCP converts the direction value: with "GCP" a Spider value (inbound) becomes GCP (INGRESS),
// with "SPIDER" a GCP value (INGRESS) becomes Spider (inbound).
func switchDirectionSpiderAndGCP(direction string, targetType string) string {
	returnDirection := direction
	// Converting to GCP returns INGRESS or EGRESS
	if strings.EqualFold(targetType, "GCP") {
		if strings.EqualFold(direction, Const_Spider_Direction_INBOUND) { //"inbound"
			returnDirection = Const_GCP_Direction_INGRESS // INGRESS
		} else {
			returnDirection = Const_GCP_Direction_EGRESS
		}
	} else if strings.EqualFold(targetType, "SPIDER") {
		if strings.EqualFold(direction, Const_GCP_Direction_INGRESS) {
			returnDirection = Const_Spider_Direction_INBOUND
		} else {
			returnDirection = Const_Spider_Direction_OUTBOUND
		}
	}
	return returnDirection
}

// sameRuleCheck checks whether the same rule exists.
// action = add: returns the rules that already exist (an existing rule is not added)
// action = remove: returns the rules that do not exist (a missing rule is not removed)
func sameRuleCheck(searchedSecurityRules *[]irs.SecurityRuleInfo, requestedSecurityRules *[]irs.SecurityRuleInfo, action string) *[]irs.SecurityRuleInfo {

	var checkResult []irs.SecurityRuleInfo
	for _, reqRule := range *requestedSecurityRules {
		hasFound := false
		reqRulePort := ""

		fromPort := reqRule.FromPort
		toPort := reqRule.ToPort

		// No ports given: -1
		// Only one given: use it for both
		// Both given: compare the smaller and the larger

		if strings.EqualFold(fromPort, "") && strings.EqualFold(toPort, "") {
			// No port means all
			fromPort = "-1"
			toPort = "-1"
			reqRulePort = fromPort
		} else if strings.EqualFold(fromPort, "") || strings.EqualFold(toPort, "") {
			if fromPort == "" {
				reqRulePort = toPort
			} else if toPort == "" {
				reqRulePort = fromPort
			} else if fromPort == toPort {
				reqRulePort = fromPort
			} else {
				reqRulePort = fromPort + "-" + toPort
			}
		} else if strings.EqualFold(fromPort, "-1") || strings.EqualFold(toPort, "-1") {
			reqRulePort = fromPort
		} else if fromPort == toPort {
			reqRulePort = fromPort
		} else {
			reqRulePort = fromPort + "-" + toPort
		}

		for _, searchedRule := range *searchedSecurityRules {
			searchedRulePort := ""
			if searchedRule.FromPort == "" {
				searchedRulePort = searchedRule.ToPort
			} else if searchedRule.ToPort == "" {
				searchedRulePort = searchedRule.FromPort
			} else if searchedRule.FromPort == searchedRule.ToPort {
				searchedRulePort = searchedRule.FromPort
			} else {
				searchedRulePort = searchedRule.FromPort + "-" + searchedRule.ToPort
			}

			if !strings.EqualFold(reqRule.Direction, searchedRule.Direction) {
				continue
			}
			if !strings.EqualFold(reqRule.IPProtocol, searchedRule.IPProtocol) {
				continue
			}
			if !strings.EqualFold(reqRulePort, searchedRulePort) {
				continue
			}
			if !strings.EqualFold(reqRule.CIDR, searchedRule.CIDR) {
				continue
			}
			cblogger.Debug("aaa : ", reqRulePort, ":"+fromPort+" : "+toPort)
			cblogger.Debug("bbb : ", searchedRulePort, ":"+searchedRule.FromPort+" : "+searchedRule.ToPort)
			cblogger.Debug("Direction : ", reqRule.Direction, ":"+searchedRule.Direction)
			cblogger.Debug("IPProtocol : ", reqRule.IPProtocol, ":"+searchedRule.IPProtocol)
			cblogger.Debug("CIDR : ", reqRule.CIDR, ":"+searchedRule.CIDR)

			// For add, no existing rule is allowed
			if action == Const_SecurityRule_Add {
				cblogger.Info("add")
				checkResult = append(checkResult, reqRule)
			}
			hasFound = true
			break
		}
		cblogger.Info(action, hasFound)
		// For remove, the rule must exist
		if !hasFound && action == Const_SecurityRule_Remove {
			cblogger.Info("remove")
			checkResult = append(checkResult, reqRule)
		}
	}
	return &checkResult
}

// maxFirewallSequence returns the max sequence of the firewalls grouped by tag
func maxFirewallSequence(firewallList []compute.FirewallList, gcpDirection string) int {
	maxSequence := 0

	namingRule := ""
	for _, firewallInfo := range firewallList {
		for _, item := range firewallInfo.Items {
			// naming rule

			if strings.EqualFold(gcpDirection, Const_GCP_Direction_INGRESS) {
				namingRule = "-i-"
			} else if strings.EqualFold(gcpDirection, Const_GCP_Direction_EGRESS) {
				namingRule = "-o-"
			} else {
				continue
			}
			str := item.Name[len(item.Name)-6:]
			if strings.Index(str, namingRule) == 0 {
				curSequence, _ := strconv.Atoi(str[3:]) // The last three digits
				if curSequence > maxSequence {
					maxSequence = curSequence
				}
				cblogger.Debug("str : ", str)
				cblogger.Debug("curSequence : ", curSequence)
			}
		}
	}

	return maxSequence
}

// firewallInsert is shared by create, add and so on.
// securityGroup is the Spider name, firewall is the GCP name.
func (securityHandler *GCPSecurityHandler) firewallInsert(firewallInfo compute.Firewall) (compute.Firewall, error) {
	projectID := securityHandler.Credential.ProjectID

	//// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: firewallInfo.Name,
		CloudOSAPI:   "Firewalls.Insert()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	res, err := securityHandler.Client.Firewalls.Insert(projectID, &firewallInfo).Do()

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return compute.Firewall{}, err
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Debug("create default firewall rule result : ", res)

	errWait := securityHandler.WaitUntilComplete(res.Name)
	if errWait != nil {
		cblogger.Errorf("Waiting for SecurityGroup creation completion failed.")
		cblogger.Error(errWait)
		return compute.Firewall{}, errWait
	}

	return firewallInfo, nil
}

// firewallDelete deletes the firewall; when a resourceID is given, only that resource is removed.
func (securityHandler *GCPSecurityHandler) firewallDelete(securityGroupTag string, firewallName string, firewallInfo compute.FirewallList) (bool, error) {
	projectID := securityHandler.Credential.ProjectID
	//
	resourceID := ""
	for _, item := range firewallInfo.Items {
		if !strings.EqualFold(firewallName, "") {
			if !strings.EqualFold(firewallName, item.Name) {
				continue
			}
			resourceID = firewallName
		}
		resourceID = item.Name
		cblogger.Info("firewallDelete ", securityGroupTag, " : ", resourceID)
		callogger := call.GetLogger("HISCALL")
		callLogInfo := call.CLOUDLOGSCHEMA{
			CloudOS:      call.GCP,
			RegionZone:   securityHandler.Region.Zone,
			ResourceType: call.SECURITYGROUP,
			ResourceName: securityGroupTag,
			CloudOSAPI:   "Firewalls.Delete()",
			ElapsedTime:  "",
			ErrorMSG:     "",
		}
		callLogStart := call.Start()

		res, err := securityHandler.Client.Firewalls.Delete(projectID, resourceID).Do()
		if err != nil {
			return false, err
		}
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))
			cblogger.Error(err)
			return false, err
		}
		callogger.Info(call.String(callLogInfo))
		cblogger.Info("remove result : ", resourceID, res)

		errWait := securityHandler.WaitUntilComplete(res.Name)
		if errWait != nil {
			cblogger.Errorf("Waiting for SecurityGroup deletion completion failed.")
			cblogger.Error(errWait)
			return false, errWait
		}
	}
	return true, nil
}

// firewallList lists the firewalls of the current project (GCP keeps all firewalls under the project).
// They are grouped by tag (the tag if present, otherwise item.Name as is).
// An empty tag returns the whole list, otherwise only the given tag is extracted from tags.
func (securityHandler *GCPSecurityHandler) firewallList(tag string) ([]compute.FirewallList, error) {
	projectID := securityHandler.Credential.ProjectID

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   securityHandler.Region.Zone,
		ResourceType: call.SECURITYGROUP,
		ResourceName: "",
		CloudOSAPI:   "Firewalls.List()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	var allItems []*compute.Firewall
	err := securityHandler.Client.Firewalls.List(projectID).Pages(securityHandler.Ctx, func(page *compute.FirewallList) error {
		allItems = append(allItems, page.Items...)
		return nil
	})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return nil, err
	}
	callogger.Info(call.String(callLogInfo))

	firewallList := extractFirewallList(compute.FirewallList{Items: allItems}, tag) // Group them
	return firewallList, nil
}

// securityGroup (firewall) is global
func (securityHandler *GCPSecurityHandler) WaitUntilComplete(resourceId string) error {

	//project string, operation string
	project := securityHandler.Credential.ProjectID

	before_time := time.Now()
	max_time := 300 // Check for at most 300 seconds

	var opSatus *compute.Operation
	var err error

	for {
		opSatus, err = securityHandler.Client.GlobalOperations.Get(project, resourceId).Do()
		if err != nil {
			return err
		}
		cblogger.Infof("==> Status : Progress : [%d] / [%s]", opSatus.Progress, opSatus.Status)

		//PENDING, RUNNING, or DONE.
		// a DONE operation can still have failed: check op.Error (see gcpOperationResult)
		if done, opErr := gcpOperationResult(opSatus); done {
			if opErr == nil {
				cblogger.Info("The request has been processed successfully, so we are ending the wait.")
			}
			return opErr
		}

		time.Sleep(time.Second * 1)
		after_time := time.Now()
		diff := after_time.Sub(before_time)
		if int(diff.Seconds()) > max_time {
			cblogger.Errorf("Forcefully ending the wait because the status of resource [%s] has not been completed for [%d] seconds.", max_time, resourceId)
			return errors.New("Forcefully ending the wait due to prolonged request completion.")
		}
	}

	return nil
}

func (securityHandler *GCPSecurityHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(securityHandler.Region, call.SECURITYGROUP, string(call.SECURITYGROUP), "ListIID()")
	start := call.Start()

	firewallList, err := securityHandler.firewallList("")
	hiscallInfo.ElapsedTime = call.Elapsed(start)

	if err != nil {
		LoggingError(hiscallInfo, err)
		cblogger.Error(err)
		return nil, err
	}
	calllogger.Info(call.String(hiscallInfo))

	var iidList []*irs.IID

	for _, firewallInfo := range firewallList {
		for _, item := range firewallInfo.Items {
			securityGroupName := item.Name
			hasSecurityGroupNameFound := false

			sourceTag := getTagFromTags(item.Name, item.SourceTags)
			if sourceTag != "" {
				securityGroupName = sourceTag
				hasSecurityGroupNameFound = true
			}

			if !hasSecurityGroupNameFound {
				targetTag := getTagFromTags(item.Name, item.TargetTags)
				if targetTag != "" {
					securityGroupName = targetTag
					hasSecurityGroupNameFound = true
				}
			}

			iid := irs.IID{
				NameId:   securityGroupName,
				SystemId: securityGroupName,
			}

			iidList = append(iidList, &iid)
		}
	}

	return iidList, nil
}

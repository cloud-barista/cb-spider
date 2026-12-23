package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/googleapi"
)

/*
*
Adderess(LB) -> pool(backend) -> firewallrule(Listener)
*/
type GCPNLBHandler struct {
	Region     idrv.RegionInfo
	Ctx        context.Context
	Client     *compute.Service
	Credential idrv.CredentialInfo
}

type Tag struct {
	Items []string
}

type AccessConfig struct {
	Kind                     string
	Type                     string //enum
	Name                     string
	NatIP                    string
	ExternalIpv6             string
	ExternalIpv6PrefixLength int
	SetPublicPtr             bool
	PublicPtrDomainName      string
	NetworkTier              string // enum
}
type AliasIpRange struct {
	IpCidrRange         string
	SubnetworkRangeName string
}
type NetworkInterface struct {
	Kind                     string
	Network                  string
	Subnetwork               string
	NetworkIP                string
	Ipv6Address              string
	InternalIpv6PrefixLength int
	Name                     string
	AccessConfigs            []AccessConfig
	Ipv6AccessConfigs        []AccessConfig
	AliasIpRanges            []AliasIpRange
	Fingerprint              string
	StackType                string // enum,
	Ipv6AccessType           string // enum,
	QueueCount               int
	NicType                  string // enum
}
type Label struct {
	String string
}
type SourceEncryptionKey struct {
	Sha256               string
	MmsKeyServiceAccount string

	RawKey          string
	RsaEncryptedKey string
	KmsKeyName      string
}
type GuestOsFeature struct {
	Type string // enum
}
type DiskEncryptionKey struct {
	RawKey               string
	RsaEncryptedKey      string
	KmsKeyName           string
	Sha256               string
	KmsKeyServiceAccount string
}
type ContentAndFileType struct {
	Content  string
	FileType string //enum
}
type ShieldedInstanceInitialState struct {
	Pk   ContentAndFileType
	Keys []ContentAndFileType
	Dbs  []ContentAndFileType
	Dbxs []ContentAndFileType
}
type InitializeParam struct {
	DiskName                    string
	SourceImage                 string
	DiskSizeGb                  string
	DiskType                    string
	SourceImageEncryptionKey    SourceEncryptionKey
	Labels                      Label
	SourceSnapshot              string
	SourceSnapshotEncryptionKey SourceEncryptionKey
	Description                 string
	ResourcePolicies            []string
	OnUpdateAction              string // enum
	ProvisionedIops             string
	Licenses                    []string
}

type Disk struct {
	Kind                         string
	Type                         string //enum,
	Mode                         string //": enum,
	Source                       string
	DeviceName                   string
	Index                        int
	Boot                         bool
	InitializeParams             InitializeParam
	AutoDelete                   bool
	Licenses                     []string
	Interface                    string //enum
	GuestOsFeatures              []GuestOsFeature
	DiskEncryptionKey            DiskEncryptionKey
	DiskSizeGb                   string
	ShieldedInstanceInitialState ShieldedInstanceInitialState
}
type KeyValue struct {
	Key   string
	Value string
}
type Metadata struct {
	Kind        string
	Fingerprint string
	Items       []KeyValue
}
type ServiceAccount struct {
	Email  string
	Scopes []string
}
type NodeAffinity struct {
	Key      string
	Operator string //enum
	Values   []string
}
type Scheduling struct {
	OnHostMaintenance         string // enum,
	AutomaticRestart          bool
	Preemptible               bool
	NodeAffinities            []NodeAffinity
	MinNodeCpus               int
	LocationHint              string
	ProvisioningModel         string // enum,
	InstanceTerminationAction string // enum
}
type GuestAccelerator struct {
	AcceleratorType  string
	AcceleratorCount int
}
type RevervationAffinity struct {
	ConsumeReservationType string // enum,
	Key                    string
	Values                 []string
}
type ShieldedInstanceConfig struct {
	EnableSecureBoot          bool
	EnableVtpm                bool
	EnableIntegrityMonitoring bool
}
type ConfidentialInstanceConfig struct {
	EnableConfidentialCompute bool
}
type AdvancedMachineFeatures struct {
	EnableNestedVirtualization bool
	ThreadsPerCore             int
	EnableUefiNetworking       bool
}
type NetworkPerformanceConfig struct {
	TotalEgressBandwidthTier string //enum
}
type Property struct {
	Description                string
	Tags                       Tag
	Fingerprint                string
	ResourceManagerTags        string
	MachineType                string
	CanIpForward               bool
	NetworkInterfaces          []NetworkInterface
	Disks                      []Disk
	Metadata                   Metadata
	ServiceAccounts            []ServiceAccount
	Scheduling                 Scheduling
	Label                      Label
	GuestAccelerators          []GuestAccelerator
	MinCpuPlatform             string
	RevervationAffinity        RevervationAffinity
	ShieldedInstanceConfig     ShieldedInstanceConfig
	ResourcePolicies           []string
	ConfidentialInstanceConfig ConfidentialInstanceConfig
	PrivateIpv6GoogleAccess    string // enum
	AdvancedMachineFeatures    AdvancedMachineFeatures
	NetworkPerformanceConfig   NetworkPerformanceConfig
}
type DiskConfig struct {
	DeviceName      string
	InstantiateFrom string // enum,
	AutoDelete      bool
	CustomImage     string
}
type SourceInstanceParam struct {
	DiskConfigs []DiskConfig
}
type InstanceTemplateInfo struct {
	Kind                 string
	Id                   string
	CreationTimestamp    string
	Name                 string
	Description          string
	Properties           Property
	SelfLink             string
	SourceInstance       string
	SourceInstanceParams SourceInstanceParam
}

const (
	//HealthCheck_types : TCP, SSL, HTTP, HTTPS
	HealthCheck_Http  string = "HTTP"
	HealthCheck_Https string = "HTTPS"
	HealthCheck_Http2 string = "HTTP2"
	HealthCheck_TCP   string = "TCP"
	HealthCheck_SSL   string = "SSL"

	HealthState_UNHEALTHY string = "UNHEALTHY"
	HealthState_HEALTHY   string = "HEALTHY"

	GCP_ForwardingRuleScheme_EXTERNAL = "EXTERNAL"
	SPIDER_LoadBalancerType_PUBLIC    = "PUBLIC"

	SCOPE_REGION = "REGION"
	SCOPE_GLOBAL = "GLOBAL"

	ErrorCode_NotFound = 404

	RequestStatus_DONE string = "DONE"

	StringSeperator_Slash string = "/"
	StringSeperator_Hypen string = "-"
	String_Empty          string = ""

	NLB_Component_HEALTHCHECKER  string = "HEALTHCHECKER"
	NLB_Component_TARGETPOOL     string = "TARGETPOOL"
	NLB_Component_FORWARDINGRULE string = "FORWARDINGRULE"
)

// CreateNLB creates an NLB: one target pool (backend), one forwarding rule (listener) and one health checker.
// GCP allows a load balancer across VPCs, but Spider requires the instances to be in the same VPC, so that must be checked.
// Architecture: one target pool and several forwarding rules, see https://cloud.google.com/load-balancing/docs/network/networklb-target-pools
// The target pool name equals the forwarding rule name, so frontend and backend must be 1:1.
func (nlbHandler *GCPNLBHandler) CreateNLB(nlbReqInfo irs.NLBInfo) (irs.NLBInfo, error) {
	cblogger.Debug("CreateNLB")
	projectID := nlbHandler.Credential.ProjectID
	regionID := nlbHandler.Region.Region

	nlbName := nlbReqInfo.IId.NameId
	cblogger.Debug("start ", projectID)

	resultMap := make(map[string]string) // Created resources, used to roll back on error

	//// validation check area
	err := nlbHandler.validateCreateNLB(nlbReqInfo)
	if err != nil {
		// 404 means it does not exist yet, which is what we want: continue
		is404, checkErr := checkErrorCode(ErrorCode_NotFound, err) // 404: not found, pass
		if is404 && checkErr {                                     // any other failure returns an error
			cblogger.Debug("existsTargetPoolChecks : ", err)
		} else {
			cblogger.Error("validateCreateNLB ", err)
			return irs.NLBInfo{}, err
		}
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   nlbHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbName,
		CloudOSAPI:   "CreateNLB()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	// backend service == target pool
	// Components: the region forwarding rule, the target pool and the health checker used by its instances

	cblogger.Info("backend TargetPool 생성 ")

	// Register a new health checker
	healthCheckerInfo := nlbReqInfo.HealthChecker
	err = nlbHandler.insertHealthCheck(regionID, nlbName, &healthCheckerInfo)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.NLBInfo{}, err // Failed at the first step: return the error
	}
	resultMap[NLB_Component_HEALTHCHECKER] = healthCheckerInfo.CspID //TargetLink
	cblogger.Info("insertTargetPoolHealthCheck -----")
	printToJson(healthCheckerInfo)
	nlbReqInfo.HealthChecker.CspID = healthCheckerInfo.CspID

	// The target pool holds the health check ID
	newTargetPool, err := nlbHandler.convertNlbInfoToTargetPool(&nlbReqInfo)
	if err != nil {
		cblogger.Error("targetPoolList convert err: ", err)
		// Roll back the earlier steps and return
		resultMsg := nlbHandler.rollbackCreatedNlbResources(regionID, resultMap)
		resultMsg += resultMsg + "(2) TargetPool " + err.Error()
		return irs.NLBInfo{}, errors.New(resultMsg)
	}
	printToJson(newTargetPool)

	targetPool, err := nlbHandler.insertTargetPool(regionID, newTargetPool)
	if err != nil {
		cblogger.Error("targetPoolList  err: ", err)
		// Roll back the earlier steps and return
		resultMsg := nlbHandler.rollbackCreatedNlbResources(regionID, resultMap)
		resultMsg += resultMsg + "(2) TargetPool " + err.Error()
		return irs.NLBInfo{}, errors.New(resultMsg)
	}
	resultMap[NLB_Component_TARGETPOOL] = targetPool.SelfLink
	printToJson(targetPool)
	cblogger.Info("backend TargetPool created ")

	cblogger.Info("frontend (forwarding rule) created ")
	// After the target pool is created, set its selfLink as the forwarding rule target
	newForwardingRule := convertNlbInfoToForwardingRule(nlbReqInfo.Listener, targetPool)
	err = nlbHandler.insertRegionForwardingRules(regionID, &newForwardingRule)
	if err != nil {
		cblogger.Error("forwardingRule err  : ", err)
		// Roll back the earlier steps and return
		resultMsg := nlbHandler.rollbackCreatedNlbResources(regionID, resultMap)
		resultMsg += resultMsg + "(3) Forwarding Rule " + err.Error()
		return irs.NLBInfo{}, errors.New(resultMsg)
	}
	cblogger.Info("forwardingRule result  : ")

	nlbIID := irs.IID{
		NameId:   nlbName,         // lb Name != targetPool name
		SystemId: targetPool.Name, // targetPool
	}
	nlbInfo, err := nlbHandler.GetNLB(nlbIID)
	if err != nil {
		resultMsg := "Successfully created NLB, but " + err.Error()
		return irs.NLBInfo{}, errors.New(resultMsg)
	}
	printToJson(nlbInfo)
	return nlbInfo, nil
}

// ListNLB lists the NLBs. GCP has no load balancer at the API level, only its components:
// load balancer => forwarding rule, listener => frontend, vmGroup => backend (target pool), health checker => HTTP health check.
// A UI-like view is a list of the forwarding rules (global and regional).
// VPC info comes from getVPCInfoFromVM, since an instance lookup cannot reach other zones of the region.
func (nlbHandler *GCPNLBHandler) ListNLB() ([]*irs.NLBInfo, error) {
	var nlbInfoList []*irs.NLBInfo

	regionID := nlbHandler.Region.Region

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   nlbHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "ListNLB",
		CloudOSAPI:   "ListNLB()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	cblogger.Info("region forwardingRules start: ", regionID)
	regionForwardingRuleList, err := nlbHandler.listRegionForwardingRules(regionID, String_Empty, String_Empty)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		cblogger.Error("regionForwardingRule  list: ", err)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return nil, err
	}

	if regionForwardingRuleList != nil {
		for _, forwardingRule := range regionForwardingRuleList.Items {
			targetPoolUrl := forwardingRule.Target
			if !strings.Contains(targetPoolUrl, "/targetPools/") {
				// Not a target pool based load balancer, so not an NLB of this driver.
				cblogger.Debug("skip the forwarding rule without a target pool: " + forwardingRule.Name)
				continue
			}
			targetLbIndex := strings.LastIndex(targetPoolUrl, StringSeperator_Slash)
			targetLbValue := forwardingRule.Target[(targetLbIndex + 1):]
			nlbInfo, err := nlbHandler.GetNLB(irs.IID{NameId: "", SystemId: targetLbValue})
			if err != nil && isGCPNotFoundError(err) && nlbHandler.isNLBGone(regionID, targetLbValue) {
				// The NLB (its target pool) was deleted after the list: leave it out. A not-found of
				// another part (e.g. a forwarding rule named differently, a health check) keeps it.
				cblogger.Infof("ListNLB: NLB %s is being deleted, so it is left out: %v", targetLbValue, err)
				continue
			}
			if err != nil {
				// Keep the NLB with the fields of the forwarding rule, and report the failed lookup.
				cblogger.Error("getNLB error. targetPoolUrl = " + targetPoolUrl)
				cblogger.Error(err)
				nlbInfo = gcpNLBBaseInfo(forwardingRule, targetLbValue)
				nlbInfo.KeyValueList = append(nlbInfo.KeyValueList, irs.KeyValue{Key: nlbLookupErrorKey, Value: err.Error()})
			}
			nlbInfoList = append(nlbInfoList, &nlbInfo)
		}
	}

	return nlbInfoList, nil
}

const nlbLookupErrorKey = "LookupError"

// isNLBGone reports whether the NLB's target pool no longer exists.
func (nlbHandler *GCPNLBHandler) isNLBGone(regionID string, targetPoolName string) bool {
	_, err := nlbHandler.Client.TargetPools.Get(nlbHandler.Credential.ProjectID, regionID, targetPoolName).Context(nlbHandler.Ctx).Do()
	return err != nil && isGCPNotFoundError(err)
}

// gcpNLBBaseInfo returns the NLB fields that a listed forwarding rule already holds, including its listener.
func gcpNLBBaseInfo(forwardingRule *compute.ForwardingRule, nlbID string) irs.NLBInfo {
	nlbType := "INTERNAL"
	if strings.EqualFold(forwardingRule.LoadBalancingScheme, GCP_ForwardingRuleScheme_EXTERNAL) {
		nlbType = SPIDER_LoadBalancerType_PUBLIC
	}
	createdTime, _ := time.Parse(time.RFC3339, forwardingRule.CreationTimestamp)
	return irs.NLBInfo{
		IId:         irs.IID{SystemId: nlbID},
		Type:        nlbType,
		Scope:       SCOPE_REGION,
		CreatedTime: createdTime,
		Listener:    convertRegionForwardingRuleToNlbListener(forwardingRule),
	}
}

// GetNLB returns the NLB; the lb name, target pool name and forwarding rule name are the same.
func (nlbHandler *GCPNLBHandler) GetNLB(nlbIID irs.IID) (irs.NLBInfo, error) {
	nlbInfo := irs.NLBInfo{}

	projectID := nlbHandler.Credential.ProjectID
	regionID := nlbHandler.Region.Region

	cblogger.Debug("projectID: ", projectID)
	cblogger.Debug("regionID: ", regionID)
	printToJson(nlbInfo)
	nlbID := nlbIID.SystemId

	// Look up the forwarding rule
	listenerInfo, err := nlbHandler.getListenerByNlbSystemID(nlbIID)
	if err != nil {
		err = fmt.Errorf("failed to get the forwarding rule (listener) of NLB %s: %w", nlbID, err)
		cblogger.Error(err)
		return irs.NLBInfo{}, err
	}

	nlbInfo.IId = nlbIID
	nlbInfo.VpcIID = irs.IID{NameId: String_Empty, SystemId: String_Empty} // VpcIID comes from an instance in the pool
	nlbInfo.Scope = SCOPE_REGION
	nlbInfo.Listener = listenerInfo

	for _, keyValue := range listenerInfo.KeyValueList {
		if strings.EqualFold(keyValue.Key, "createdTime") {
			createdTime, _ := time.Parse(
				time.RFC3339,
				keyValue.Value) // Parse the RFC3339 timestamp
			nlbInfo.CreatedTime = createdTime //RFC3339 "creationTimestamp":"2022-05-24T01:20:40.334-07:00"
		}
		if strings.EqualFold(keyValue.Key, "loadBalancerType") {
			nlbInfo.Type = keyValue.Value
		}
	}

	cblogger.Debug("regionForwardingRule end: ")

	cblogger.Debug("Targetpool start: ")

	targetPool, err := nlbHandler.getTargetPool(regionID, nlbID)
	if err != nil {
		cblogger.Info("targetPoolList  list: ", err)
		return irs.NLBInfo{}, fmt.Errorf("failed to get the target pool (VM group) of NLB %s: %w", nlbID, err)
	}

	// vms, health checker, vpc,
	err = nlbHandler.convertTargetPoolToNLBInfo(targetPool, &nlbInfo)
	if err != nil {
		return irs.NLBInfo{}, fmt.Errorf("failed to get the health checker of NLB %s: %w", nlbID, err)
	}

	cblogger.Debug("Targetpool end: ")

	nlbInfo.VMGroup.Protocol = listenerInfo.Protocol
	nlbInfo.VMGroup.Port = listenerInfo.Port
	printToJson(nlbInfo)

	return nlbInfo, nil
}

// DeleteNLB deletes the forwarding rule first and then the target pool; the health checker can be deleted at any point.
// Deleting the target pool first fails with 400 resourceInUseByAnotherResource, as the forwarding rule still uses it.
// The components are not deleted in one transaction, so an NLB can be left half deleted;
// a repeated delete request skips what is already gone and deletes only the rest.
// A 404 on delete may mean the resource is already deleted: if all three resources are gone it is a 404 error, otherwise the delete counts as done.
func (nlbHandler *GCPNLBHandler) DeleteNLB(nlbIID irs.IID) (bool, error) {
	deleteResultMap := make(map[string]error) // error == nil when the delete succeeded

	regionID := nlbHandler.Region.Region
	targetPoolName := nlbIID.SystemId

	forwardingRuleDeleteResult, err := nlbHandler.deleteRegionForwardingRules(regionID, nlbIID)
	if err != nil {
		cblogger.Error("DeleteNLB forwardingRule ", forwardingRuleDeleteResult, err)
		deleteResultMap[NLB_Component_FORWARDINGRULE] = err
	}
	cblogger.Info("DeleteNLB forwardingRuleDeleteResult ", forwardingRuleDeleteResult)

	// backend

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   nlbHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: targetPoolName,
		CloudOSAPI:   "DeleteNLB()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	err = nlbHandler.removeTargetPool(regionID, targetPoolName)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		cblogger.Error("DeleteNLB removeTargetPool  err: ", err)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		deleteResultMap[NLB_Component_TARGETPOOL] = err
	}

	// health checker
	err = nlbHandler.removeHttpHealthCheck(targetPoolName, String_Empty)
	if err != nil {
		cblogger.Error("DeleteNLB removeHttpHealthCheck  err: ", err)
		deleteResultMap[NLB_Component_HEALTHCHECKER] = err
	}

	return summarizeNLBDeleteResults(targetPoolName, deleteResultMap)
}

// errGCPNLBForwardingRuleNotFound marks that no forwarding rule of the NLB was found.
var errGCPNLBForwardingRuleNotFound = errors.New("the forwarding rule of the NLB was not found")

// isGCPNotFoundError reports whether err is a real GCP 404 (or the NLB's own forwarding-rule not-found marker).
// Other errors (network, context, operation timeout or failure) are not a proof that the resource is gone.
func isGCPNotFoundError(err error) bool {
	if errors.Is(err, errGCPNLBForwardingRuleNotFound) {
		return true
	}
	var gErr *googleapi.Error
	return errors.As(err, &gErr) && gErr.Code == ErrorCode_NotFound
}

// summarizeNLBDeleteResults turns the per-component delete errors into DeleteNLB's result.
// A component counts as already gone only on a real 404; any other error is reported as a failure.
// It used to count every error that was not a *googleapi.Error (e.g. a network error, an operation
// timeout or a failed operation) as 404, so a failed delete could be reported as success or as not found.
func summarizeNLBDeleteResults(targetPoolName string, deleteResultMap map[string]error) (bool, error) {
	returnMsg := String_Empty
	resourceIdx := 1

	resourceCountTotal := 0
	resourceCount404 := 0
	for errKey, errMsg := range deleteResultMap {
		if errMsg != nil {
			if isGCPNotFoundError(errMsg) {
				// A 404 may mean it was already deleted
				resourceCount404++
			} else {
				cblogger.Error("DeleteNLB failed: ", errKey, errMsg)
				returnMsg += "(" + strconv.Itoa(resourceIdx) + ") " + errKey + " " + errMsg.Error()
				resourceIdx++
			}
			resourceCountTotal++
		}
	}

	if resourceCountTotal > 0 && resourceCountTotal == resourceCount404 {
		return false, fmt.Errorf("the resource NLB %s was not found", targetPoolName)
	}
	if resourceIdx == 1 { // No error
		return true, nil
	}
	return false, errors.New(returnMsg)
}

//------ Frontend Control

// ChangeListener is not supported: the forwarding rule patch API can only change NetworkTier,
// so it cannot change protocol, IP or port, and an error is returned.
func (nlbHandler *GCPNLBHandler) ChangeListener(nlbIID irs.IID, listener irs.ListenerInfo) (irs.ListenerInfo, error) {

	return irs.ListenerInfo{}, errors.New("GCP_CANNOT_CHANGE_LISTENER")
}

// ChangeVMGroupInfo is not supported: VMs are excluded from VM group changes,
// and GCP does not connect the frontend and backend by protocol and IP.
func (nlbHandler *GCPNLBHandler) ChangeVMGroupInfo(nlbIID irs.IID, vmGroup irs.VMGroupInfo) (irs.VMGroupInfo, error) {

	return irs.VMGroupInfo{}, errors.New("GCP_CANNOT_CHANGE_VMGroupINFO")
}

// AddVMs adds VMs to the target pool. The instance URL is needed, so each VM is looked up from vmIID.SystemID.
// It returns the updated vmGroupInfo (the instances).
func (nlbHandler *GCPNLBHandler) AddVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (irs.VMGroupInfo, error) {
	regionID := nlbHandler.Region.Region
	targetPoolName := nlbIID.NameId

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   nlbHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: targetPoolName,
		CloudOSAPI:   "AddVMs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	err := nlbHandler.addTargetPoolInstance(regionID, targetPoolName, vmIIDs)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.VMGroupInfo{}, err
	}

	targetPool, err := nlbHandler.getTargetPool(regionID, targetPoolName)
	if err != nil {
		cblogger.Error("targetPoolList  list: ", err)
		return irs.VMGroupInfo{}, err
	}

	nlbInfo := irs.NLBInfo{}

	// Protocol and port come from the listener
	listenerInfo, err := nlbHandler.getListenerByNlbSystemID(nlbIID)
	nlbInfo.VMGroup.Protocol = listenerInfo.Protocol
	nlbInfo.VMGroup.Port = listenerInfo.Port
	err = nlbHandler.convertTargetPoolToNLBInfo(targetPool, &nlbInfo)
	if err != nil {
		return irs.VMGroupInfo{}, err
	}
	return nlbInfo.VMGroup, nil
}

// RemoveVMs removes VMs from the target pool. The instance URL is needed (it is in vmIID.SystemID).
// It returns whether the update succeeded.
func (nlbHandler *GCPNLBHandler) RemoveVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (bool, error) {
	regionID := nlbHandler.Region.Region
	targetPoolName := nlbIID.NameId

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   nlbHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: targetPoolName,
		CloudOSAPI:   "RemoveVMs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	err := nlbHandler.removeTargetPoolInstances(regionID, targetPoolName, vmIIDs)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)

		return false, err
	}
	return true, nil
}

// GetVMGroupHealthInfo returns the health check result of the VM group.
func (nlbHandler *GCPNLBHandler) GetVMGroupHealthInfo(nlbIID irs.IID) (irs.HealthInfo, error) {
	var returnHealthInfo irs.HealthInfo
	// List the instances of the vm group
	regionID := nlbHandler.Region.Region
	targetPoolName := nlbIID.NameId

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   nlbHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: targetPoolName,
		CloudOSAPI:   "GetVMGroupHealthInfo()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	targetPool, err := nlbHandler.getTargetPool(regionID, targetPoolName)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		cblogger.Error("targetPoolList  list: ", err)
	}

	allVmIIDs := []irs.IID{}
	healthyVmIIDs := []irs.IID{}
	unHealthyVmIIDs := []irs.IID{}

	for _, instanceUrl := range targetPool.Instances {
		targetPoolInstanceArr := strings.Split(instanceUrl, StringSeperator_Slash)
		instanceID := targetPoolInstanceArr[len(targetPoolInstanceArr)-1]
		instanceIID := irs.IID{SystemId: instanceID}

		instanceHealthStatusList, err := nlbHandler.getTargetPoolHealth(regionID, targetPoolName, instanceUrl)
		if err != nil {
			// The member VM can be gone while still in the target pool (e.g. just deleted):
			// report it as unhealthy instead of failing the whole query.
			cblogger.Infof("Failed to get the health of the member VM [%s], so it is reported as unhealthy : %v", instanceID, err)
			allVmIIDs = append(allVmIIDs, instanceIID)
			unHealthyVmIIDs = append(unHealthyVmIIDs, instanceIID)
			continue
		}

		healthStatusInfo := instanceHealthStatusList.HealthStatus
		allVmIIDs = append(allVmIIDs, instanceIID)

		// healthStatus is an array and only element 0 is used. A just-added member has no health result yet (empty list).
		if len(healthStatusInfo) == 0 {
			continue
		}
		if strings.EqualFold(healthStatusInfo[0].HealthState, HealthState_UNHEALTHY) {
			unHealthyVmIIDs = append(unHealthyVmIIDs, instanceIID)
		}

		if strings.EqualFold(healthStatusInfo[0].HealthState, HealthState_HEALTHY) {
			healthyVmIIDs = append(healthyVmIIDs, instanceIID)
		}
	}

	returnHealthInfo.UnHealthyVMs = &unHealthyVmIIDs
	returnHealthInfo.HealthyVMs = &healthyVmIIDs
	returnHealthInfo.AllVMs = &allVmIIDs
	printToJson(returnHealthInfo)
	return returnHealthInfo, nil
}

// ChangeHealthCheckerInfo changes the health checker (cspId = selfLink, healthCheckerName = NLB name).
// Switching to a different health checker deletes the old one and adds the new one.
func (nlbHandler *GCPNLBHandler) ChangeHealthCheckerInfo(nlbIID irs.IID, healthChecker irs.HealthCheckerInfo) (irs.HealthCheckerInfo, error) {
	regionID := nlbHandler.Region.Region
	targetPoolName := nlbIID.NameId

	// Update the health checker
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   nlbHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: targetPoolName,
		CloudOSAPI:   "ChangeHealthCheckerInfo()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	err := nlbHandler.patchHealthCheck(regionID, targetPoolName, &healthChecker)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.HealthCheckerInfo{}, err
	}
	cblogger.Info("patchTargetPoolHealthCheck -----")
	printToJson(healthChecker)

	targetPool, err := nlbHandler.getTargetPool(regionID, targetPoolName)
	if err != nil {
		cblogger.Error("targetPoolList  list: ", err)
	}
	returnHealthChecker, err := nlbHandler.extractHealthChecker(regionID, targetPool)

	if err != nil {
		cblogger.Error("get targetpool err ", err)
	}
	return returnHealthChecker, nil
}

////// private area ////////////
// region and global methods
// - GCP API-               - SPIDER API -
// backendService        -> globalBackendService
// regionBackendService  -> regionBackendService
// globalForwardingRule  -> globalForwardingRule
// forwardingRule        -> regionForwardingRule
// healthCheck           -> globalHealthCheck
// regionHealthCheck     -> regionHealthCheck
// targetPools           -> ... : AddVms, RemoveVms

// Register a region address
func (nlbHandler *GCPNLBHandler) insertRegionAddresses(regionID string, reqAddress compute.Address) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	req, err := nlbHandler.Client.Addresses.Insert(projectID, regionID, &reqAddress).Do()
	if err != nil {

	}

	err = WaitUntilComplete(nlbHandler.Client, projectID, String_Empty, req.Name, true)
	if err != nil {
		return err
	}

	return nil
}

// Delete an address
func (nlbHandler *GCPNLBHandler) removeRegionAddresses(regionID string, addressName string) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	req, err := nlbHandler.Client.Addresses.Delete(projectID, regionID, addressName).Do()
	if err != nil {

	}

	err = WaitUntilComplete(nlbHandler.Client, projectID, String_Empty, req.Name, true)
	if err != nil {
		return err
	}

	return nil
}

// Aggregated list of addresses
func (nlbHandler *GCPNLBHandler) aggregatedListRegionAddresses(filter string) (*compute.AddressAggregatedList, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	resp, err := nlbHandler.Client.Addresses.AggregatedList(projectID).Do()
	if err != nil {
		return nil, err
	}
	for _, item := range resp.Items {
		cblogger.Debug(item)
	}
	return resp, nil
}

// Get an address
func (nlbHandler *GCPNLBHandler) getRegionAddresses(regionID string, addressName string) (*compute.Address, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	addressInfo, err := nlbHandler.Client.Addresses.Get(projectID, regionID, addressName).Do()
	if err != nil {
		return nil, err
	}
	return addressInfo, nil
}

// List addresses
func (nlbHandler *GCPNLBHandler) listRegionAddresses(regionID string, filter string) (*compute.AddressList, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	var allItems []*compute.Address
	err := nlbHandler.Client.Addresses.List(projectID, regionID).Pages(nlbHandler.Ctx, func(resp *compute.AddressList) error {
		allItems = append(allItems, resp.Items...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, item := range allItems {
		cblogger.Debug(item)
	}
	return &compute.AddressList{Items: allItems}, nil
}

// Register a global address (the LB entry point)
func (nlbHandler *GCPNLBHandler) insertGlobalAddresses(reqAddress compute.Address) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	req, err := nlbHandler.Client.GlobalAddresses.Insert(projectID, &reqAddress).Do()
	if err != nil {

	}

	err = WaitUntilComplete(nlbHandler.Client, projectID, String_Empty, req.Name, true)
	if err != nil {
		return err
	}

	return nil
}

// Delete an address
func (nlbHandler *GCPNLBHandler) removeGlobalAddresses(addressName string) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	req, err := nlbHandler.Client.GlobalAddresses.Delete(projectID, addressName).Do()
	if err != nil {
		return err
	}

	err = WaitUntilComplete(nlbHandler.Client, projectID, String_Empty, req.Name, true)
	if err != nil {
		return err
	}

	return nil
}

// Get an address
func (nlbHandler *GCPNLBHandler) getGlobalAddresses(addressName string) (*compute.Address, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	addressInfo, err := nlbHandler.Client.GlobalAddresses.Get(projectID, addressName).Do()
	if err != nil {
		return nil, err
	}
	return addressInfo, nil
}

// List addresses
func (nlbHandler *GCPNLBHandler) listGlobalAddresses(filter string) (*compute.AddressList, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	var allItems []*compute.Address
	err := nlbHandler.Client.GlobalAddresses.List(projectID).Pages(nlbHandler.Ctx, func(resp *compute.AddressList) error {
		allItems = append(allItems, resp.Items...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, item := range allItems {
		cblogger.Debug(item)
	}
	return &compute.AddressList{Items: allItems}, nil
}

// Register a region forwarding rule
func (nlbHandler *GCPNLBHandler) insertRegionForwardingRules(regionID string, reqRegionForwardingRule *compute.ForwardingRule) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	req, err := nlbHandler.Client.ForwardingRules.Insert(projectID, regionID, reqRegionForwardingRule).Do()
	if err != nil {
		return err
	}

	err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, req.Name, false)
	if err != nil {
		return err
	}

	return nil
}

// deleteRegionForwardingRule deletes a single forwarding rule.
func (nlbHandler *GCPNLBHandler) deleteRegionForwardingRule(regionID string, forwardingRuleName string) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	req, err := nlbHandler.Client.ForwardingRules.Delete(projectID, regionID, forwardingRuleName).Do()
	if err != nil {
		cblogger.Error("deleteRegionForwardingRule ", err)
		return err
	}
	cblogger.Debug("req ", req)
	err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, req.Name, false)
	if err != nil {
		cblogger.Error("WaitUntilComplete ", err)
		return err
	}
	return nil
}

// deleteRegionForwardingRules deletes all forwarding rules of the NLB (used when deleting the NLB).
// It returns the deleted count / total count, and an error.
func (nlbHandler *GCPNLBHandler) deleteRegionForwardingRules(regionID string, nlbIID irs.IID) (string, error) {
	// path param
	targetPoolId := nlbIID.SystemId

	forwardingRuleList, err := nlbHandler.listRegionForwardingRules(regionID, String_Empty, targetPoolId)
	if err != nil {
		cblogger.Error("DeleteNLB forwardingRule  err: ", err)
		return String_Empty, err
	}
	deleteCount := 0
	itemLength := len(forwardingRuleList.Items)
	if itemLength == 0 {
		return String_Empty, fmt.Errorf("error 404: the forwarding rule resource of %s was not found: %w", targetPoolId, errGCPNLBForwardingRuleNotFound)
	}
	for _, forwardingRule := range forwardingRuleList.Items {
		err := nlbHandler.deleteRegionForwardingRule(regionID, forwardingRule.Name)
		if err != nil {
			cblogger.Error("deleteRegionForwardingRule ", err)
			return String_Empty, err
		}
	}
	return strconv.Itoa(deleteCount) + StringSeperator_Slash + strconv.Itoa(itemLength), nil
}

// Region ForwardingRule patch
func (nlbHandler *GCPNLBHandler) patchRegionForwardingRules(regionID string, forwardingRuleName string, patchRegionForwardingRule *compute.ForwardingRule) (*compute.ForwardingRule, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	req, err := nlbHandler.Client.ForwardingRules.Patch(projectID, regionID, forwardingRuleName, patchRegionForwardingRule).Do()
	if err != nil {
		cblogger.Error("patchRegionForwardingRules ", err)
		return &compute.ForwardingRule{}, err
	}

	printToJson(req)
	err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, req.Name, false)
	if err != nil {
		return &compute.ForwardingRule{}, err
	}

	id := req.Id
	name := req.Name
	cblogger.Debug("id = ", id, " : name = ", name)
	forwardingRule, err := nlbHandler.getRegionForwardingRules(regionID, patchRegionForwardingRule.Name)
	if err != nil {
		return &compute.ForwardingRule{}, err
	}

	cblogger.Info("ForwardingRule ", forwardingRule)
	return forwardingRule, nil
}

// Get a region forwarding rule
func (nlbHandler *GCPNLBHandler) getRegionForwardingRules(regionID string, regionForwardingRuleName string) (*compute.ForwardingRule, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID
	regionForwardingRule, err := nlbHandler.Client.ForwardingRules.Get(projectID, regionID, regionForwardingRuleName).Do()
	if err != nil {
		return nil, err
	}
	return regionForwardingRule, nil
}

// listRegionForwardingRules lists region forwarding rules.
// Pass the returned list object and use its Items.
// With a targetPoolName, only the forwarding rules of that target pool are listed.
func (nlbHandler *GCPNLBHandler) listRegionForwardingRules(regionID string, filter string, forwardingRuleName string) (*compute.ForwardingRuleList, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	var allItems []*compute.ForwardingRule
	err := nlbHandler.Client.ForwardingRules.List(projectID, regionID).Pages(nlbHandler.Ctx, func(resp *compute.ForwardingRuleList) error {
		allItems = append(allItems, resp.Items...)
		return nil
	})
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}

	if !strings.EqualFold(forwardingRuleName, String_Empty) {
		cblogger.Info("listRegionForwardingRules")

		responseForwardingRule := compute.ForwardingRuleList{}
		forwardingRuleList := []*compute.ForwardingRule{}
		for _, item := range allItems {
			forwardingRuleUrlArr := strings.Split(item.SelfLink, StringSeperator_Slash)

			itemForwardingRule := forwardingRuleUrlArr[len(forwardingRuleUrlArr)-1]

			if strings.EqualFold(itemForwardingRule, forwardingRuleName) {
				forwardingRuleList = append(forwardingRuleList, item)
				cblogger.Debug(item)
			}
		}
		responseForwardingRule.Items = forwardingRuleList
		return &responseForwardingRule, nil
	}
	return &compute.ForwardingRuleList{Items: allItems}, nil

}

// Register a global forwarding rule
func (nlbHandler *GCPNLBHandler) insertGlobalForwardingRules(regionID string, reqGlobalForwardingRule *compute.ForwardingRule) (*compute.ForwardingRule, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	req, err := nlbHandler.Client.GlobalForwardingRules.Insert(projectID, reqGlobalForwardingRule).Do()
	if err != nil {
		return &compute.ForwardingRule{}, err
	}

	err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, req.Name, true)
	if err != nil {
		return &compute.ForwardingRule{}, err
	}

	id := req.Id
	name := req.Name
	cblogger.Info("id = ", id, " : name = ", name)
	globalForwardingRule, err := nlbHandler.getGlobalForwardingRules(reqGlobalForwardingRule.Name)
	if err != nil {
		return &compute.ForwardingRule{}, err
	}

	cblogger.Info("backendService ", globalForwardingRule)
	return globalForwardingRule, nil
}

// Get a global forwarding rule
func (nlbHandler *GCPNLBHandler) getGlobalForwardingRules(forwardingRuleName string) (*compute.ForwardingRule, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	forwardingRule, err := nlbHandler.Client.GlobalForwardingRules.Get(projectID, forwardingRuleName).Do()
	if err != nil {
		return nil, err
	}
	return forwardingRule, nil
}

// List global forwarding rules
// Pass the returned list object and use its Items.
func (nlbHandler *GCPNLBHandler) listGlobalForwardingRules(filter string) (*compute.ForwardingRuleList, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	var allItems []*compute.ForwardingRule
	err := nlbHandler.Client.GlobalForwardingRules.List(projectID).Pages(nlbHandler.Ctx, func(resp *compute.ForwardingRuleList) error {
		allItems = append(allItems, resp.Items...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, item := range allItems {
		cblogger.Debug(item)
	}

	return &compute.ForwardingRuleList{Items: allItems}, nil
}

// Register a region backend service
func (nlbHandler *GCPNLBHandler) insertRegionBackendServices(regionID string, reqRegionBackendService compute.BackendService) (*compute.BackendService, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	req, err := nlbHandler.Client.RegionBackendServices.Insert(projectID, regionID, &reqRegionBackendService).Do()
	if err != nil {

	}

	err = WaitUntilComplete(nlbHandler.Client, projectID, String_Empty, req.Name, true)
	if err != nil {
		return &compute.BackendService{}, err
	}

	id := req.Id
	name := req.Name
	cblogger.Info("id = ", id, " : name = ", name)
	backendService, err := nlbHandler.getRegionBackendServices(regionID, reqRegionBackendService.Name)
	if err != nil {
		return &compute.BackendService{}, err
	}

	cblogger.Info("backendService ", backendService)
	return backendService, nil
}

// Get a region backend service
func (nlbHandler *GCPNLBHandler) getRegionBackendServices(region string, regionBackendServiceName string) (*compute.BackendService, error) {
	projectID := nlbHandler.Credential.ProjectID

	resp, err := nlbHandler.Client.RegionBackendServices.Get(projectID, region, regionBackendServiceName).Do()
	if err != nil {
		return nil, err
	}
	//backend service name : lb-seoul-backendservice

	//
	for _, item := range resp.Backends {
		cblogger.Debug(item)
		//if strings.EqualFold(item.Group,   // instance group or network endpoint group(NEG)
	}
	//// item.group // instance group or network endpoint group
	return resp, nil
}

// List region backend services
// Pass the returned list object and use its Items.
func (nlbHandler *GCPNLBHandler) listRegionBackendServices(region string, filter string) (*compute.BackendServiceList, error) {
	projectID := nlbHandler.Credential.ProjectID

	var allItems []*compute.BackendService
	err := nlbHandler.Client.RegionBackendServices.List(projectID, region).Pages(nlbHandler.Ctx, func(resp *compute.BackendServiceList) error {
		allItems = append(allItems, resp.Items...)
		return nil
	})
	if err != nil {
		return nil, err
	}

	resp := &compute.BackendServiceList{Items: allItems}
	printToJson(resp)
	for _, item := range allItems {
		cblogger.Debug(item)
		//if strings.EqualFold(item.Group,   // instance group or network endpoint group(NEG)
	}
	//// item.group // instance group or network endpoint group
	return resp, nil
}

// Register a global backend service
func (nlbHandler *GCPNLBHandler) insertGlobalBackendServices(reqBackendService compute.BackendService) (*compute.BackendService, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	req, err := nlbHandler.Client.BackendServices.Insert(projectID, &reqBackendService).Do()
	if err != nil {

	}

	err = WaitUntilComplete(nlbHandler.Client, projectID, String_Empty, req.Name, true)
	if err != nil {
		return &compute.BackendService{}, err
	}

	id := req.Id
	name := req.Name
	cblogger.Info("id = ", id, " : name = ", name)
	backendService, err := nlbHandler.getGlobalBackendServices(reqBackendService.Name)
	if err != nil {
		return &compute.BackendService{}, err
	}

	cblogger.Info("backendService ", backendService)
	return backendService, nil
}

// Get a global backend service
// func (nlbHandler *GCPNLBHandler) getBackendServices(resourceId string) (*compute.InstanceTemplate, error) {
func (nlbHandler *GCPNLBHandler) getGlobalBackendServices(backendServiceName string) (*compute.BackendService, error) {
	projectID := nlbHandler.Credential.ProjectID

	resp, err := nlbHandler.Client.BackendServices.Get(projectID, backendServiceName).Do()
	if err != nil {
		return nil, err
	}
	//backend service name : lb-seoul-backendservice

	//
	backServices := resp.Backends
	for _, item := range backServices {
		cblogger.Debug(item)
		//if strings.EqualFold(item.Group,   // instance group or network endpoint group(NEG)
	}

	return resp, nil
}

// List global backend services
// Pass the returned list object and use its Items.
func (nlbHandler *GCPNLBHandler) listGlobalBackendServices(filter string) (*compute.BackendServiceList, error) {
	projectID := nlbHandler.Credential.ProjectID

	var allItems []*compute.BackendService
	err := nlbHandler.Client.BackendServices.List(projectID).Pages(nlbHandler.Ctx, func(resp *compute.BackendServiceList) error {
		allItems = append(allItems, resp.Items...)
		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, item := range allItems {
		cblogger.Debug(item)
		//if strings.EqualFold(item.Group,   // instance group or network endpoint group(NEG)
	}
	//// item.group // instance group or network endpoint group
	return &compute.BackendServiceList{Items: allItems}, nil
}

// insertHttpHealthChecks inserts an HTTP health check (the health check used by the LB).
// cspId is a URL ending with the health checker name. There is no URL at creation, so the name is used as is.
func (nlbHandler *GCPNLBHandler) insertHttpHealthChecks(healthCheckType string, healthCheckerInfo irs.HealthCheckerInfo) (*compute.HttpHealthCheck, error) {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	port, err := strconv.ParseInt(healthCheckerInfo.Port, 10, 64)
	if err != nil {
		return &compute.HttpHealthCheck{}, err
	}
	checkIntervalSec := int64(healthCheckerInfo.Interval)
	if err != nil {
		return &compute.HttpHealthCheck{}, err
	}
	healthyThreshold := int64(healthCheckerInfo.Threshold)
	if err != nil {
		return &compute.HttpHealthCheck{}, err
	}
	timeoutSec := int64(healthCheckerInfo.Timeout)
	if err != nil {
		return &compute.HttpHealthCheck{}, err
	}

	// cspId is a URL ending with the health checker name. There is no URL at creation, so the name is used as is.
	httpHealthCheck := &compute.HttpHealthCheck{
		Name: healthCheckerInfo.CspID,
		//Description              string `json:"description,omitempty"`
		//Host : The value of the host header in the HTTP health check request. If left empty (default value), the public IP on behalf of which this health check is performed will be used.
		Port:             port, // default value:80, 1~65535
		CheckIntervalSec: checkIntervalSec,
		TimeoutSec:       timeoutSec,
		//UnhealthyThreshold : A so-far healthy instance will be marked unhealthy after this many consecutive failures. The default value is 2.
		UnhealthyThreshold: healthyThreshold,
		HealthyThreshold:   healthyThreshold,

		//RequestPath, string `json:"requestPath,omitempty"`
	}
	printToJson(httpHealthCheck)
	req, err := nlbHandler.Client.HttpHealthChecks.Insert(projectID, httpHealthCheck).Do()
	if err != nil {
		cblogger.Error(err)
		return &compute.HttpHealthCheck{}, err
	}

	err = WaitUntilComplete(nlbHandler.Client, projectID, String_Empty, req.Name, true)
	if err != nil {
		return &compute.HttpHealthCheck{}, err
	}

	id := req.Id
	name := req.Name
	cblogger.Info("id = ", id, " : name = ", name, " cspId = ", healthCheckerInfo.CspID)
	healthCheck, err := nlbHandler.getHttpHealthChecks(healthCheckerInfo.CspID)
	if err != nil {
		return healthCheck, err
	}

	cblogger.Info("healthCheck ", healthCheck)
	return nil, nil
}

// Get an HTTP health check
func (nlbHandler *GCPNLBHandler) getHttpHealthChecks(healthCheckName string) (*compute.HttpHealthCheck, error) {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	resp, err := nlbHandler.Client.HttpHealthChecks.Get(projectID, healthCheckName).Do()

	if err != nil {
		return nil, err
	}
	return resp, nil
}

// List HTTP health checks
// Pass the returned list object and use its Items.
func (nlbHandler *GCPNLBHandler) listHttpHealthChecks(filter string) (*compute.HttpHealthCheckList, error) {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	var allItems []*compute.HttpHealthCheck
	err := nlbHandler.Client.HttpHealthChecks.List(projectID).Pages(nlbHandler.Ctx, func(resp *compute.HttpHealthCheckList) error {
		allItems = append(allItems, resp.Items...)
		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, item := range allItems {
		cblogger.Debug(item)
	}

	return &compute.HttpHealthCheckList{Items: allItems}, nil
}

// TargetPool Insert
// Target pools are used for network TCP/UDP load balancing. A target pool references member instances, an associated legacy HttpHealthCheck resource, and, optionally, a backup target poo
// TODO: verify that the passed values overwrite the existing ones (update)
// To be used by AddVMs and RemoveVMs
func (nlbHandler *GCPNLBHandler) insertTargetPool(regionID string, reqTargetPool compute.TargetPool) (*compute.TargetPool, error) {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	// requestBody
	req, err := nlbHandler.Client.TargetPools.Insert(projectID, regionID, &reqTargetPool).Do()
	if err != nil {
		return &compute.TargetPool{}, err
	}
	printToJson(req)
	err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, req.Name, false)
	if err != nil {
		return &compute.TargetPool{}, err
	}

	id := req.Id
	name := req.Name
	cblogger.Info("id = ", id, " : name = ", name)
	result, err := nlbHandler.getTargetPool(regionID, reqTargetPool.Name)
	if err != nil {
		return &compute.TargetPool{}, err
	}

	cblogger.Info("insertTargetPool return targetpool ", result)
	return result, nil
}

// Get a target pool
// Target pools are used for network TCP/UDP load balancing. A target pool references member instances, an associated legacy HttpHealthCheck resource, and, optionally, a backup target poo
func (nlbHandler *GCPNLBHandler) getTargetPool(regionID string, targetPoolName string) (*compute.TargetPool, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	resp, err := nlbHandler.Client.TargetPools.Get(projectID, regionID, targetPoolName).Do()
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// List target pools
// Target pools are used for network TCP/UDP load balancing. A target pool references member instances, an associated legacy HttpHealthCheck resource, and, optionally, a backup target poo
func (nlbHandler *GCPNLBHandler) listTargetPools(regionID string, filter string) (*compute.TargetPoolList, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	var allItems []*compute.TargetPool
	err := nlbHandler.Client.TargetPools.List(projectID, regionID).Pages(nlbHandler.Ctx, func(resp *compute.TargetPoolList) error {
		allItems = append(allItems, resp.Items...)
		return nil
	})
	if err != nil {
		cblogger.Error("TargetPools.List ", err)
		return &compute.TargetPoolList{}, err
	}
	result := &compute.TargetPoolList{Items: allItems}
	printToJson(result)
	for _, item := range allItems {
		cblogger.Debug(item)
	}

	return result, nil
}

// TargetPools.AggregatedList(projectID) lists the target pools of every region of the project

// getTargetPoolHealth returns the latest health check result of an instance in the target pool.
// instanceReference takes the instance URL; the instance list comes from targetPools.get(targetPoolName).
func (nlbHandler *GCPNLBHandler) getTargetPoolHealth(regionID string, targetPoolName string, instanceUrl string) (*compute.TargetPoolInstanceHealth, error) {

	// path param
	projectID := nlbHandler.Credential.ProjectID

	instanceReference := &compute.InstanceReference{Instance: instanceUrl}

	// requestBody
	resp, err := nlbHandler.Client.TargetPools.GetHealth(projectID, regionID, targetPoolName, instanceReference).Do()
	if err != nil {
		cblogger.Error("TargetPools.GetHealth ", err)
		return nil, err
	}
	return resp, nil
}

// insertHealthCheck creates the health checker (HttpHealthChecks insert). It is independent of the target pool;
// targetPoolName is used as the health checker name. TimeoutSec should be less than checkIntervalSec.
func (nlbHandler *GCPNLBHandler) insertHealthCheck(regionID string, targetPoolName string, healthCheckerInfo *irs.HealthCheckerInfo) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	printToJson(healthCheckerInfo)
	port, err := strconv.ParseInt(healthCheckerInfo.Port, 10, 64)
	if err != nil {
		return err
	}

	// GCP Target Pool-based NLB only supports Legacy HTTP Health Checks
	// Warn if protocol is not HTTP
	if !strings.EqualFold(healthCheckerInfo.Protocol, "HTTP") {
		cblogger.Warnf("GCP Target Pool-based NLB only supports HTTP health checks, but protocol is %s. Converting to HTTP.", healthCheckerInfo.Protocol)
		cblogger.Warnf("For TCP health checks on port %s, consider using Backend Service-based NLB or ensure an HTTP service is running on the specified port.", healthCheckerInfo.Port)
		healthCheckerInfo.Protocol = "HTTP"
	}

	// queryParam
	reqHealthCheck := compute.HttpHealthCheck{}
	reqHealthCheck.Name = targetPoolName
	reqHealthCheck.HealthyThreshold = int64(healthCheckerInfo.Threshold)
	reqHealthCheck.UnhealthyThreshold = int64(healthCheckerInfo.Threshold)
	reqHealthCheck.CheckIntervalSec = int64(healthCheckerInfo.Interval)
	reqHealthCheck.TimeoutSec = int64(healthCheckerInfo.Timeout)
	reqHealthCheck.Port = port
	reqHealthCheck.RequestPath = "/" // Default HTTP path for health check
	printToJson(reqHealthCheck)
	// requestBody
	req, err := nlbHandler.Client.HttpHealthChecks.Insert(projectID, &reqHealthCheck).Do()
	if err != nil {
		return err
	}
	printToJson(req)
	err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, req.Name, true)
	if err != nil {
		return err
	}

	healthCheckerInfo.CspID = req.TargetLink
	printToJson(req)
	return nil
}

// patchHealthCheck updates the registered health checker (HttpHealthChecks patch, JSON merge patch semantics).
// The default name is the targetPoolName; when healthCheckInfo.CspID (URL) is set, its last element is the name.
// A value of 0 leaves the field unchanged. Defaults: port 80, checkIntervalSec 5, timeoutSec 5 (not above checkIntervalSec), unhealthyThreshold 2, healthThreshold 2.
func (nlbHandler *GCPNLBHandler) patchHealthCheck(regionID string, targetPoolName string, healthCheckerInfo *irs.HealthCheckerInfo) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	// queryParam
	printToJson(healthCheckerInfo)
	port, err := strconv.ParseInt(healthCheckerInfo.Port, 10, 64)
	if err != nil {
		return err
	}
	// queryParam
	reqHealthCheck := compute.HttpHealthCheck{}

	healthCheckerUrl := healthCheckerInfo.CspID
	if strings.EqualFold(healthCheckerUrl, String_Empty) {
		reqHealthCheck.Name = targetPoolName
	} else {
		healthCheckNameIndex := strings.LastIndex(healthCheckerUrl, StringSeperator_Slash)
		realHealthCheckName := healthCheckerUrl[(healthCheckNameIndex + 1):]
		reqHealthCheck.Name = realHealthCheckName
	}

	reqHealthCheck.HealthyThreshold = int64(healthCheckerInfo.Threshold)
	reqHealthCheck.UnhealthyThreshold = int64(healthCheckerInfo.Threshold)
	reqHealthCheck.CheckIntervalSec = int64(healthCheckerInfo.Interval)
	reqHealthCheck.TimeoutSec = int64(healthCheckerInfo.Timeout)
	reqHealthCheck.Port = port
	printToJson(reqHealthCheck)
	// requestBody
	req, err := nlbHandler.Client.HttpHealthChecks.Patch(projectID, targetPoolName, &reqHealthCheck).Do()
	if err != nil {
		return err
	}
	printToJson(req)
	if !strings.EqualFold(req.Status, RequestStatus_DONE) {
		err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, req.Name, true)
		if err != nil {
			return err
		}
	}

	return nil
}

// removeHttpHealthCheck deletes the registered health checker. It is independent of the target pool;
// a given health checker URL is the most accurate, so the name is taken from it.
func (nlbHandler *GCPNLBHandler) removeHttpHealthCheck(targetPoolName string, healthCheckUrl string) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID
	regionID := nlbHandler.Region.Region

	// Look up the target pool and use its values;
	// if there is no target pool, try to delete by the target pool name
	targetPool, err := nlbHandler.getTargetPool(regionID, targetPoolName)
	if err != nil {
		cblogger.Debug("targetPoolList  list for removeHttpHealthCheck: ", err)
	}
	// queryParam

	// requestBody
	healthCheckerName := targetPoolName
	if targetPool != nil {
		healthCheckIIDs := targetPool.HealthChecks
		cblogger.Info("removeHttpHealthCheck : ", healthCheckIIDs)
		for _, healthCheckUrl := range healthCheckIIDs {
			healthCheckerIndex := strings.LastIndex(healthCheckUrl, StringSeperator_Slash)
			healthCheckerName = healthCheckUrl[(healthCheckerIndex + 1):]
			cblogger.Info("removeHttpHealthCheck by targetPool ", healthCheckerName)
			req, err := nlbHandler.Client.HttpHealthChecks.Delete(projectID, healthCheckerName).Do()
			if err != nil {
				cblogger.Error("HttpHealthChecks.Delete : ", err)
				return err
			}
			err = WaitUntilComplete(nlbHandler.Client, projectID, String_Empty, req.Name, true)
			if err != nil {
				cblogger.Error("HttpHealthChecks.Delete WaitUntilComplete : ", err)
				return err
			}
		}
	} else {
		cblogger.Info("removeHttpHealthCheck by ", healthCheckerName)
		req, err := nlbHandler.Client.HttpHealthChecks.Delete(projectID, healthCheckerName).Do()
		if err != nil {
			cblogger.Error("2HttpHealthChecks.Delete : ", err)
			return err
		}
		err = WaitUntilComplete(nlbHandler.Client, projectID, String_Empty, req.Name, true)
		if err != nil {
			cblogger.Error("HttpHealthChecks.Delete WaitUntilComplete : ", err)
			return err
		}
	}
	return nil
}

// addTargetPoolHealthCheck adds a health check to the target pool; only the URL is needed.
func (nlbHandler *GCPNLBHandler) addTargetPoolHealthCheck(regionID string, targetPoolName string, healthCheckerName string) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	// queryParam
	reqHealthCheck := compute.TargetPoolsAddHealthCheckRequest{}
	healthCheckReferenceList := []*compute.HealthCheckReference{}
	healthCheckReference := compute.HealthCheckReference{}

	healthCheckReference.HealthCheck = healthCheckerName
	healthCheckReferenceList = append(healthCheckReferenceList, &healthCheckReference)
	// requestBody
	req, err := nlbHandler.Client.TargetPools.AddHealthCheck(projectID, regionID, targetPoolName, &reqHealthCheck).Do()
	printToJson(req)
	if !strings.EqualFold(req.Status, RequestStatus_DONE) {
		err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, req.Name, true)
		if err != nil {
			return err
		}
	}

	return nil
}

// removeTargetPoolHealthCheck detaches the health checker from the target pool (the link only).
// The target pool may have no health checker, which is not an error.
// The health check itself stays alive; delete it with nlbHandler.removeHttpHealthCheck.
func (nlbHandler *GCPNLBHandler) removeTargetPoolHealthCheck(regionID string, targetPoolName string, healthCheckerName string) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	// queryParam
	reqHealthCheck := compute.TargetPoolsRemoveHealthCheckRequest{}
	healthCheckReferenceList := []*compute.HealthCheckReference{}
	healthCheckReference := compute.HealthCheckReference{}

	healthCheckReference.HealthCheck = healthCheckerName
	healthCheckReferenceList = append(healthCheckReferenceList, &healthCheckReference)
	// requestBody
	req, err := nlbHandler.Client.TargetPools.RemoveHealthCheck(projectID, regionID, targetPoolName, &reqHealthCheck).Do()
	printToJson(req)
	if !strings.EqualFold(req.Status, RequestStatus_DONE) {
		err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, req.Name, true)
		if err != nil {
			return err
		}
	}
	return nil
}

// addTargetPoolInstance binds instances to the target pool; the instance parameter is the instance URL.
func (nlbHandler *GCPNLBHandler) addTargetPoolInstance(regionID string, targetPoolName string, instanceIIDs *[]irs.IID) error {
	// Path parameter
	projectID := nlbHandler.Credential.ProjectID

	// Get all zones in the region
	regionZoneHandler := GCPRegionZoneHandler{
		Client:     nlbHandler.Client,
		Credential: nlbHandler.Credential,
		Region:     nlbHandler.Region,
		Ctx:        nlbHandler.Ctx,
	}
	regionZoneInfo, err := regionZoneHandler.GetRegionZone(regionID)
	if err != nil {
		cblogger.Error("Failed to get ZoneInfo by region:", err)
		return err
	}

	if instanceIIDs == nil || len(*instanceIIDs) == 0 {
		return errors.New("instanceIIDs are empty")
	}

	// Query parameter
	instanceRequest := compute.TargetPoolsAddInstanceRequest{}
	instanceReferenceList := []*compute.InstanceReference{}

	// Iterate over each instance and find its zone
	for _, instance := range *instanceIIDs {
		found := false

		// Search for the VM in all zones within the region
		for _, zoneItem := range regionZoneInfo.ZoneList {
			// Check if the VM exists in the zone
			vm, err := nlbHandler.Client.Instances.Get(projectID, zoneItem.Name, instance.SystemId).Do()
			if err != nil {
				if isNotFoundError(err) {
					// VM not found in this zone, continue to next zone
					continue
				}
				// Other errors should stop processing
				cblogger.Errorf("Error fetching VM instance in zone %s: %v", zoneItem.Name, err)
				return err
			}

			// VM found, add its SelfLink to the instanceReferenceList
			instanceReference := &compute.InstanceReference{Instance: vm.SelfLink}
			instanceReferenceList = append(instanceReferenceList, instanceReference)
			found = true
			break // Move to the next VM in the input list
		}

		if !found {
			// Log and return an error if the VM cannot be found in any zone
			cblogger.Errorf("VM with SystemId '%s' not found in any zone of region '%s'", instance.SystemId, regionID)
			return fmt.Errorf("VM with SystemId '%s' not found in any zone of region '%s'", instance.SystemId, regionID)
		}
	}

	instanceRequest.Instances = instanceReferenceList

	// Make the API request to add instances to the TargetPool
	res, err := nlbHandler.Client.TargetPools.AddInstance(projectID, regionID, targetPoolName, &instanceRequest).Do()
	if err != nil {
		cblogger.Errorf("Failed to add instances to TargetPool '%s': %v", targetPoolName, err)
		return err
	}

	// Print the response for debugging
	printToJson(res)

	// Wait for the operation to complete
	err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, res.Name, false)
	if err != nil {
		cblogger.Errorf("Error waiting for TargetPool operation to complete: %v", err)
		return err
	}

	return nil
}

// removeTargetPoolInstances unbinds instances from the target pool; the instance parameter is the instance URL.
func (nlbHandler *GCPNLBHandler) removeTargetPoolInstances(regionID string, targetPoolName string, deleteInstanceIIDs *[]irs.IID) error {
	// Path parameter
	projectID := nlbHandler.Credential.ProjectID

	// Get all zones in the region
	regionZoneHandler := GCPRegionZoneHandler{
		Client:     nlbHandler.Client,
		Credential: nlbHandler.Credential,
		Region:     nlbHandler.Region,
		Ctx:        nlbHandler.Ctx,
	}
	regionZoneInfo, err := regionZoneHandler.GetRegionZone(regionID)
	if err != nil {
		cblogger.Error("Failed to get ZoneInfo by region:", err)
		return err
	}

	if deleteInstanceIIDs == nil || len(*deleteInstanceIIDs) == 0 {
		return errors.New("deleteInstanceIIDs are empty")
	}

	// Query parameter
	instanceRequest := compute.TargetPoolsRemoveInstanceRequest{}
	instanceReferenceList := []*compute.InstanceReference{}

	// Iterate over each instance and find its zone
	for _, instance := range *deleteInstanceIIDs {
		found := false

		// Search for the VM in all zones within the region
		for _, zoneItem := range regionZoneInfo.ZoneList {
			// Check if the VM exists in the zone
			vm, err := nlbHandler.Client.Instances.Get(projectID, zoneItem.Name, instance.SystemId).Do()
			if err != nil {
				if isNotFoundError(err) {
					// VM not found in this zone, continue to next zone
					continue
				}
				// Other errors should stop processing
				cblogger.Errorf("Error fetching VM instance in zone %s: %v", zoneItem.Name, err)
				return err
			}

			// VM found, add its SelfLink to the instanceReferenceList
			instanceReference := &compute.InstanceReference{Instance: vm.SelfLink}
			instanceReferenceList = append(instanceReferenceList, instanceReference)
			found = true
			break // Move to the next VM in the input list
		}

		if !found {
			// Log and return an error if the VM cannot be found in any zone
			cblogger.Errorf("VM with SystemId '%s' not found in any zone of region '%s'", instance.SystemId, regionID)
			return fmt.Errorf("VM with SystemId '%s' not found in any zone of region '%s'", instance.SystemId, regionID)
		}
	}

	instanceRequest.Instances = instanceReferenceList

	// Make the API request to remove instances from the TargetPool
	res, err := nlbHandler.Client.TargetPools.RemoveInstance(projectID, regionID, targetPoolName, &instanceRequest).Do()
	if err != nil {
		cblogger.Errorf("Failed to remove instances from TargetPool '%s': %v", targetPoolName, err)
		return err
	}

	// Print the response for debugging
	printToJson(res)

	// Wait for the operation to complete
	err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, res.Name, false)
	if err != nil {
		cblogger.Errorf("Error waiting for TargetPool operation to complete: %v", err)
		return err
	}

	return nil
}

// Remove the element at index from the slice
func removeElementByIndex(slice []string, index int) []string {
	sliceLen := len(slice)
	sliceLastIndex := sliceLen - 1

	if index != sliceLastIndex {
		slice[index] = slice[sliceLastIndex]
	}

	return slice[:sliceLastIndex]
}

// removeTargetPool deletes the target pool, to force-delete when things are tangled.
// E.g. if the forwarding rule creation fails after the target pool was created, the console cannot delete the target pool.
func (nlbHandler *GCPNLBHandler) removeTargetPool(regionID string, targetPoolName string) error {
	// path param
	projectID := nlbHandler.Credential.ProjectID

	// requestBody
	res, err := nlbHandler.Client.TargetPools.Delete(projectID, regionID, targetPoolName).Do()
	if err != nil {
		cblogger.Error(err)
		return err
	}

	printToJson(res)
	err = WaitUntilComplete(nlbHandler.Client, projectID, regionID, res.Name, false)
	if err != nil {
		cblogger.Error(err)
		return err
	}
	cblogger.Info("Done")

	return nil
}

// printToJson logs the value as JSON
func printToJson(class interface{}) {
	e, err := json.Marshal(class)
	if err != nil {
		cblogger.Error(err)
	}
	cblogger.Info(string(e))
}

// convertNlbInfoToForwardingRule converts the listener info to a GCP forwarding rule.
// ports, portRange and allPorts are mutually exclusive. portRange applies to TCP, UDP or SCTP and forwards to a target pool or backend service.
// networkTier defaults to PREMIUM; with an IPAddress it must equal the Address tier. Region forwarding rules allow PREMIUM and STANDARD, global ones only PREMIUM.
// subnetwork is needed for custom-mode or IPv6 external forwarding rules; network is not used for external load balancing.
func convertNlbInfoToForwardingRule(nlbListener irs.ListenerInfo, targetPool *compute.TargetPool) compute.ForwardingRule {
	loadBalancerScheme := GCP_ForwardingRuleScheme_EXTERNAL
	newForwardingRule := compute.ForwardingRule{
		Name:                targetPool.Name, // forwardingRule Name == targetPool Name
		LoadBalancingScheme: loadBalancerScheme,
		IPProtocol:          nlbListener.Protocol,
		IPAddress:           nlbListener.IP,
		PortRange:           nlbListener.Port,

		Target: targetPool.SelfLink, //Must be either a valid In-Project Forwarding Rule Target URL, a valid Service Attachment URL, or a supported Google API bundle
	}
	return newForwardingRule
}

// convertNlbInfoToTargetPool converts the NLB request info to a GCP TargetPool.
// FailoverRatio requires a backup pool. The vmID is not a URL, so the VM is looked up to set its selfLink.
// Instances[] and HealthChecks[] are resource URLs. vmGroup = TargetPool, vmGroup.cspId = targetPoolName (lbName).
func (nlbHandler *GCPNLBHandler) convertNlbInfoToTargetPool(nlbInfo *irs.NLBInfo) (compute.TargetPool, error) {
	vmList := nlbInfo.VMGroup.VMs

	projectID := nlbHandler.Credential.ProjectID
	regionID := nlbHandler.Region.Region

	// Get all zones in the region
	regionZoneHandler := GCPRegionZoneHandler{
		Client:     nlbHandler.Client,
		Credential: nlbHandler.Credential,
		Region:     nlbHandler.Region,
		Ctx:        nlbHandler.Ctx,
	}
	regionZoneInfo, err := regionZoneHandler.GetRegionZone(regionID)
	if err != nil {
		cblogger.Error("Failed to get ZoneInfo by region:", err)
		return compute.TargetPool{}, err
	}

	// Prepare instancesUrl for the TargetPool
	instancesUrl := []string{}

	for _, instance := range *vmList {
		found := false

		// Search for the VM in all zones within the region
		for _, zoneItem := range regionZoneInfo.ZoneList {
			vm, err := nlbHandler.Client.Instances.Get(projectID, zoneItem.Name, instance.SystemId).Do()
			if err != nil {
				if isNotFoundError(err) {
					continue
				}
				// Other errors should stop processing
				cblogger.Errorf("Error fetching VM instance in zone %s: %v", zoneItem.Name, err)
				return compute.TargetPool{}, err
			}
			instancesUrl = append(instancesUrl, vm.SelfLink)
			found = true
			break // Move to the next VM in the input list
		}

		if !found {
			// Log and return an error if the VM cannot be found in any zone
			cblogger.Errorf("VM with SystemId '%s' not found in any zone of region '%s'", instance.SystemId, regionID)
			return compute.TargetPool{}, fmt.Errorf("VM with SystemId '%s' not found in any zone of region '%s'", instance.SystemId, regionID)
		}
	}

	// Debug: Print the collected instancesUrl
	printToJson(instancesUrl)

	healthChecks := []string{nlbInfo.HealthChecker.CspID}

	// Create the TargetPool struct with the collected instancesUrl
	targetPool := compute.TargetPool{
		Name:         nlbInfo.IId.NameId,
		Instances:    instancesUrl,
		HealthChecks: healthChecks,
	}

	return targetPool, nil
}

// Helper function to determine if an error is a "not found" error
func isNotFoundError(err error) bool {
	if gErr, ok := err.(*googleapi.Error); ok {
		return gErr.Code == 404
	}
	return false
}

// convertTargetPoolToNLBInfo converts the fetched TargetPool to a Spider NLBInfo.
// extractVmGroup only extracts; extractHealthChecker needs the nlbHandler to look up the health checker.
func (nlbHandler *GCPNLBHandler) convertTargetPoolToNLBInfo(targetPool *compute.TargetPool, nlbInfo *irs.NLBInfo) error {
	regionID := nlbHandler.Region.Region

	// Extract the VM group info
	nlbInfo.VMGroup = extractVmGroup(targetPool, nlbInfo)

	// Extract the health checker info
	// Only the health checker ID is held, so look up its details
	healthChecker, err := nlbHandler.extractHealthChecker(regionID, targetPool)
	if err != nil {
		return err
	}
	nlbInfo.HealthChecker = healthChecker

	// Extract the VPC info
	// Extract the VPC info only when there are VMs
	if len(targetPool.Instances) > 0 {
		var vpcLookupErrs []string
		vpcFound := false
		for _, instanceUrl := range targetPool.Instances {
			targetPoolInstanceArr := strings.Split(instanceUrl, StringSeperator_Slash)
			if len(targetPoolInstanceArr) < 3 {
				continue
			}

			instanceName := targetPoolInstanceArr[len(targetPoolInstanceArr)-1]
			instanceZone := targetPoolInstanceArr[len(targetPoolInstanceArr)-3]
			vpcIID, err := nlbHandler.getVPCInfoFromVM(instanceZone, irs.IID{SystemId: instanceName})
			if err != nil {
				// a member VM can be gone while still in the target pool: try the next member
				cblogger.Infof("Failed to get the VPC from the member VM [%s], so the next member is tried : %v", instanceName, err)
				if !isGCPNotFoundError(err) {
					vpcLookupErrs = append(vpcLookupErrs, fmt.Sprintf("%s: %v", instanceName, err))
				}
				continue
			}
			nlbInfo.VpcIID = vpcIID
			vpcFound = true
			break
		}
		if !vpcFound && len(vpcLookupErrs) > 0 {
			// Member VMs that are gone leave the VPC empty; any other failure is reported.
			nlbInfo.KeyValueList = addLookupError(nlbInfo.KeyValueList, "failed to get the VPC from the member VMs: "+strings.Join(vpcLookupErrs, ", "))
		}
	} else {
		// Leave the VPC info empty when there are no VMs
		nlbInfo.VpcIID = irs.IID{NameId: String_Empty, SystemId: String_Empty}
	}

	return nil
}

// convertRegionForwardingRuleToNlbListener converts the forwarding rule to a listener;
// the port can be a range but Spider uses only one, so only the first value is used.
func convertRegionForwardingRuleToNlbListener(forwardingRule *compute.ForwardingRule) irs.ListenerInfo {
	portRange := forwardingRule.PortRange
	portArr := strings.Split(portRange, StringSeperator_Hypen)
	listenerInfo := irs.ListenerInfo{
		Protocol: forwardingRule.IPProtocol,
		IP:       forwardingRule.IPAddress,
		Port:     portArr[0],
		CspID:    forwardingRule.Name, // the full forwarding rule name
	}

	listenerInfo.KeyValueList = irs.StructToKeyValueList(forwardingRule)
	return listenerInfo
}

// getListenerByNlbSystemID looks up the listener (forwarding rule) only
func (nlbHandler *GCPNLBHandler) getListenerByNlbSystemID(nlbIID irs.IID) (irs.ListenerInfo, error) {
	listenerInfo := irs.ListenerInfo{}
	regionID := nlbHandler.Region.Region

	nlbID := nlbIID.SystemId
	// Look up the forwarding rule

	cblogger.Info("region forwardingRules start: ", regionID)
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   nlbHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbID,
		CloudOSAPI:   "GetNLB()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	regionForwardingRule, err := nlbHandler.getRegionForwardingRules(regionID, nlbID)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		cblogger.Error("regionForwardingRule  list: ", err)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.ListenerInfo{}, err
	}
	if regionForwardingRule != nil { // Guard against nil, e.g. a "no such host" dial error would otherwise panic on the nil result
		listenerInfo = convertRegionForwardingRuleToNlbListener(regionForwardingRule)

		loadBalancerType := regionForwardingRule.LoadBalancingScheme
		if strings.EqualFold(loadBalancerType, GCP_ForwardingRuleScheme_EXTERNAL) {
			loadBalancerType = SPIDER_LoadBalancerType_PUBLIC
		}

	}

	return listenerInfo, nil
}

// extractVmGroup converts the fetched TargetPool (TargetPool = backend = vmGroup) to Spider's vmGroup.
func extractVmGroup(targetPool *compute.TargetPool, nlbInfo *irs.NLBInfo) irs.VMGroupInfo {
	vmGroup := nlbInfo.VMGroup

	if targetPool.Instances != nil && len(targetPool.Instances) > 0 {
		printToJson(targetPool)

		// instances iid set
		instanceIIDs := []irs.IID{}

		for _, instanceUrl := range targetPool.Instances {
			targetPoolInstanceIndex := strings.LastIndex(instanceUrl, StringSeperator_Slash)
			targetPoolInstanceValue := instanceUrl[(targetPoolInstanceIndex + 1):]

			instanceIID := irs.IID{SystemId: targetPoolInstanceValue}
			instanceIIDs = append(instanceIIDs, instanceIID)
		}

		// A network load balancer distributes load by incoming IP protocol data such as address, port and protocol.
		// It is a pass-through load balancer: the backends receive the original client request.
		// It does not offload or proxy TLS: traffic is routed directly to the VMs.
		vmGroup.CspID = targetPool.Name
		vmGroup.VMs = &instanceIIDs

		vmGroup.KeyValueList = irs.StructToKeyValueList(targetPool.Instances)
	} else {
		// No VMs: initialize with an empty slice
		emptyVMs := make([]irs.IID, 0)
		vmGroup.VMs = &emptyVMs
		vmGroup.CspID = targetPool.Name
	}
	return vmGroup
}

// extractHealthChecker returns the health checker of the target pool as Spider's HealthCheckerInfo.
func (nlbHandler *GCPNLBHandler) extractHealthChecker(regionID string, targetPool *compute.TargetPool) (irs.HealthCheckerInfo, error) {
	returnHealthChecker := irs.HealthCheckerInfo{}

	if targetPool.Instances != nil {
		printToJson(targetPool)

		// Only the health checker ID is held, so look up its details
		for _, healthChecker := range targetPool.HealthChecks {
			printToJson(healthChecker)
			targetHealthCheckerIndex := strings.LastIndex(healthChecker, StringSeperator_Slash)
			targetHealthCheckerValue := healthChecker[(targetHealthCheckerIndex + 1):]

			targetHealthCheckerInfo, err := nlbHandler.getHttpHealthChecks(targetHealthCheckerValue)
			if err != nil {
				cblogger.Error("targetHealthCheckerInfo : ", err)
				return returnHealthChecker, err
			}
			if targetHealthCheckerInfo != nil {
				printToJson(targetHealthCheckerInfo)

				returnHealthChecker.CspID = targetHealthCheckerInfo.SelfLink
				returnHealthChecker.Protocol = HealthCheck_Http // Fixed
				returnHealthChecker.Port = strconv.FormatInt(targetHealthCheckerInfo.Port, 10)
				returnHealthChecker.Interval = int(targetHealthCheckerInfo.CheckIntervalSec)
				returnHealthChecker.Timeout = int(targetHealthCheckerInfo.TimeoutSec)
				returnHealthChecker.Threshold = int(targetHealthCheckerInfo.HealthyThreshold)
			}
			cblogger.Info("GlobalHttpHealthChecks end: ")
		}
		returnHealthChecker.KeyValueList = irs.StructToKeyValueList(targetPool.HealthChecks)
	}
	return returnHealthChecker, nil
}

// getVPCInfoFromVM looks up the VM to get the VPC. The zone can differ, so it takes the zone as a parameter
// instead of using VMHandler's GetVM.
func (nlbHandler *GCPNLBHandler) getVPCInfoFromVM(zoneID string, vmID irs.IID) (irs.IID, error) {
	projectID := nlbHandler.Credential.ProjectID

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   zoneID,
		ResourceType: call.NLB,
		ResourceName: vmID.SystemId,
		CloudOSAPI:   "getVM()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	vm, err := nlbHandler.Client.Instances.Get(projectID, zoneID, vmID.SystemId).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.IID{}, err
	}

	if len(vm.NetworkInterfaces) < 1 || vm.NetworkInterfaces[0] == nil {
		return irs.IID{}, fmt.Errorf("the VM %s has no network interface", vmID.SystemId)
	}
	vpcUrl := vm.NetworkInterfaces[0].Network
	vpcArr := strings.Split(vpcUrl, StringSeperator_Slash)
	vpcName := vpcArr[len(vpcArr)-1]
	vpcIID := irs.IID{NameId: vpcName, SystemId: vpcName}

	return vpcIID, nil
}

// getVmUrl looks up the VM URL. The zone can differ, so it takes the zone as a parameter
// instead of using VMHandler's GetVM.
func (nlbHandler *GCPNLBHandler) getVmUrl(zoneID string, vmID irs.IID) (string, error) {
	projectID := nlbHandler.Credential.ProjectID

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   zoneID,
		ResourceType: call.NLB,
		ResourceName: vmID.SystemId,
		CloudOSAPI:   "getVM()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	vm, err := nlbHandler.Client.Instances.Get(projectID, zoneID, vmID.SystemId).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return "", err
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Debug(vm)

	return vm.SelfLink, nil
}

// validateCreateNLB checks that no resource with the same NLB name exists and that the health check timeout is valid.
func (nlbHandler *GCPNLBHandler) validateCreateNLB(nlbReqInfo irs.NLBInfo) error {
	//// validation check area
	cblogger.Debug("validateCreateNLB")
	regionID := nlbHandler.Region.Region

	nlbName := nlbReqInfo.IId.NameId

	// targetPool
	_, err := nlbHandler.getTargetPool(regionID, nlbName) // Error when it does not exist
	if err != nil {
		is404, checkErr := checkErrorCode(ErrorCode_NotFound, err) // 404 (not found): pass
		if !is404 || !checkErr {                                   // Any other failure returns an error
			cblogger.Error("existsTargetPoolChecks : ", err)
			return err
		}

	} else {
		// Already exists: error
		return errors.New("Load Balancer already exists ")
	}

	// healthCheck
	_, err = nlbHandler.getHttpHealthChecks(nlbName)
	if err != nil {
		is404, checkErr := checkErrorCode(ErrorCode_NotFound, err) // 404 (not found): pass
		if !is404 || !checkErr {                                   // Any other failure returns an error
			cblogger.Error("existsHealthChecks : ", err)
			return err
		}
	} else {
		// Already exists: error
		return errors.New("Load Balancer health checker already exists ")
	}

	// forwarding rule
	_, err = nlbHandler.getRegionForwardingRules(regionID, nlbName)
	if err != nil {
		is404, checkErr := checkErrorCode(ErrorCode_NotFound, err) // 404 (not found): pass
		if !is404 || !checkErr {                                   // Any other failure returns an error
			cblogger.Error("existsListener : ", err)
			return err
		}
	} else {
		// Already exists: error
		return errors.New("Load Balancer listener already exists ")
	}

	checkIntervalSec := int64(nlbReqInfo.HealthChecker.Interval)
	if err != nil {
		return err
	}
	timeoutSec := int64(nlbReqInfo.HealthChecker.Timeout)
	if err != nil {
		return err
	}

	if checkIntervalSec < timeoutSec {
		return errors.New("The healthchecker's TimeoutSec should be less than IntervalSec ")
	}

	return nil
}

// validateDeleteNLB checks that the target resources exist before deleting.
// It returns the per-component errors, and nil when all three are missing.
func (nlbHandler *GCPNLBHandler) validateDeleteNLB(nlbIID irs.IID) (map[string]error, error) {
	//// validation check area

	validationMap := make(map[string]error)

	cblogger.Debug("validateDeleteNLB")
	regionID := nlbHandler.Region.Region

	nlbName := nlbIID.NameId

	// targetPool
	_, targetPoolErr := nlbHandler.getTargetPool(regionID, nlbName) // Not-found error when it does not exist
	validationMap[NLB_Component_TARGETPOOL] = targetPoolErr

	// healthCheck
	_, healthCheckErr := nlbHandler.getHttpHealthChecks(nlbName)
	validationMap[NLB_Component_FORWARDINGRULE] = healthCheckErr

	// forwarding rule
	_, forwardingRuleErr := nlbHandler.getRegionForwardingRules(regionID, nlbName)
	validationMap[NLB_Component_HEALTHCHECKER] = forwardingRuleErr

	// If all three are missing, the request targets a resource that does not exist
	countMap := 0
	count404 := 0
	for validKey, validErr := range validationMap {
		cblogger.Debug("validMap "+validKey, validErr)
		isValidCode, isValidErrorFormat := checkErrorCode(ErrorCode_NotFound, validErr)
		cblogger.Debug("validMap isValidCode ", isValidCode, isValidErrorFormat)
		if isValidCode && isValidErrorFormat {
			count404++
		}
		countMap++
	}
	cblogger.Debug(countMap, count404)
	if countMap == count404 {
		cblogger.Error("all not found : ")
		return nil, nil
	}
	return validationMap, nil
}

// checkErrorCode compares the code of a GCP error (a googleapi.Error) with the expected code.
// The second return value is false when err is not a GCP error.
func checkErrorCode(expectErrorCode int, err error) (bool, bool) {
	var errorCode int

	errorDetail, ok := err.(*googleapi.Error) // ok is true when the cast succeeds
	cblogger.Debug("errorDetail", errorDetail)
	cblogger.Debug("ok", ok)
	if ok {
		cblogger.Debug("Error Code %v", errorDetail.Code)
		cblogger.Debug("Error Message %v", errorDetail.Message)
		errorCode = errorDetail.Code
	}

	return errorCode == expectErrorCode, ok
}

// rollbackCreatedNlbResources deletes the created resources when an error occurs. The map holds the URL of each resource (healthChecker, targetPool).
// The result message looks like: (1) XXX deleted, (2) YYY deleted, (3) the CSP error message.
func (nlbHandler *GCPNLBHandler) rollbackCreatedNlbResources(regionID string, resourceMap map[string]string) string {
	rollbackResult := String_Empty

	// health checker
	if strings.EqualFold(resourceMap[NLB_Component_HEALTHCHECKER], String_Empty) {
		healthCheckerUrl := resourceMap[NLB_Component_HEALTHCHECKER]
		healthCheckerIndex := strings.LastIndex(healthCheckerUrl, StringSeperator_Slash)
		healthCheckerName := healthCheckerUrl[(healthCheckerIndex + 1):]

		err := nlbHandler.removeHttpHealthCheck(healthCheckerName, healthCheckerUrl)
		if err != nil {
			cblogger.Error("rollbackCreatedNlbResources removeHealthCheck  err: ", err)
			rollbackResult = "(1) HealthChecker delete error : " + err.Error()
		} else {
			rollbackResult = "(1) HealthChecker deleted"
		}
	}

	// backend
	if strings.EqualFold(resourceMap[NLB_Component_TARGETPOOL], String_Empty) {
		targetPoolUrl := resourceMap[NLB_Component_TARGETPOOL]
		targetPoolIndex := strings.LastIndex(targetPoolUrl, StringSeperator_Slash)
		targetPoolName := targetPoolUrl[(targetPoolIndex + 1):]
		err := nlbHandler.removeTargetPool(regionID, targetPoolName)
		if err != nil {
			cblogger.Error("rollbackCreatedNlbResources removeTargetPool  err: ", err)
			cblogger.Error(err)
			rollbackResult = "(2) Targetpool delete error : " + err.Error()
		} else {
			rollbackResult = "(2) Targetpool deleted"
		}
	}

	// The forwarding rule is the last step, so it needs no rollback

	return rollbackResult
}

func (NLBHandler *GCPNLBHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(NLBHandler.Region, call.NLB, string(call.NLB), "ListIID()")
	start := call.Start()

	regionID := NLBHandler.Region.Region

	regionForwardingRuleList, err := NLBHandler.listRegionForwardingRules(regionID, String_Empty, String_Empty)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		LoggingError(hiscallInfo, err)
		cblogger.Error(err)
		return nil, err
	}

	calllogger.Info(call.String(hiscallInfo))

	var iidList []*irs.IID

	if regionForwardingRuleList != nil {
		for _, forwardingRule := range regionForwardingRuleList.Items {
			targetPoolUrl := forwardingRule.Target
			targetLbIndex := strings.LastIndex(targetPoolUrl, StringSeperator_Slash)
			targetLbValue := forwardingRule.Target[(targetLbIndex + 1):]
			iid := irs.IID{NameId: "", SystemId: targetLbValue}

			iidList = append(iidList, &iid)
		}
	}

	return iidList, nil
}

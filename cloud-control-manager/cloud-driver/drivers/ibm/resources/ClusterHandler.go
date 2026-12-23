package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/globalsearchv2"
	"github.com/IBM/platform-services-go-sdk/globaltaggingv1"
	"github.com/IBM/platform-services-go-sdk/resourcemanagerv2"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ibm/utils/kubernetesserviceapiv1"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/go-openapi/strfmt"
	"github.com/hashicorp/go-version"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// Resource Names
	DefaultResourceGroup              = "Default"
	AutoscalerAddon                   = "cluster-autoscaler"
	ConfigMapNamespace                = "kube-system"
	AutoscalerConfigMap               = "iks-ca-configmap"
	AutoscalerConfigMapOptionProperty = "workerPoolsConfig.json"

	// Error Codes
	RetrieveUnableErr      = "Not visible in IBM"
	GetKubeConfigErr       = "Get Kube Config Error"
	GetAutoScalerConfigErr = "Get Autoscaler Config Map Error"

	// Retry Counts
	EnableAutoScalerRetry             = 120 // minutes
	DisableAutoScalerRetry            = 120 // minutes
	InitSecurityGroupRetry            = 120 // minutes
	RestoreDefaultSGRetry             = 120 // minutes
	UpgradeMasterRetry                = 120 // minutes
	IBM_RESOURCE_GROUP_MAX_ATTEMPTS   = 3
	IBM_RESOURCE_GROUP_LOOKUP_TIMEOUT = time.Minute
	IBM_RESOURCE_GROUP_RETRY_INTERVAL = 2 * time.Second

	// Status tags
	AutoScalerStatus    = "CB-SPIDER-PMKS-AUTOSCALER-STATUS:"
	SecurityGroupStatus = "CB-SPIDER-PMKS-SECURITYGROUP-STATUS:"
	MasterUpgradeStatus = "CB-SPIDER-PMKS-MASTERUPGRADE-STATUS:"

	// State Codes
	WAITING           = "WAITING"
	DEPLOYING         = "DEPLOYING"
	UPGRADE_DEPLOYING = "UPGRADE-DEPLOYING"
	ACTIVE            = "ACTIVE"
	UNINSTALLING      = "UNINSTALLING"
	FAILED            = "FAILED"
	INITIALIZING      = "INITIALIZING"
	INITIALIZED       = "INITIALIZED"
	UPGRADING         = "UPGRADING"
)

var autoSaclerStates []string
var securityGroupStates []string
var masterUpgradeStates []string

func init() {
	autoSaclerStates = []string{WAITING, DEPLOYING, UPGRADE_DEPLOYING, ACTIVE, UNINSTALLING, FAILED}
	for i, state := range autoSaclerStates {
		autoSaclerStates[i] = fmt.Sprintf("%s%s", AutoScalerStatus, state)
	}
	securityGroupStates = []string{INITIALIZING, INITIALIZED, FAILED}
	for i, state := range securityGroupStates {
		securityGroupStates[i] = fmt.Sprintf("%s%s", SecurityGroupStatus, state)
	}
	masterUpgradeStates = []string{WAITING, UPGRADING, FAILED}
	for i, state := range masterUpgradeStates {
		masterUpgradeStates[i] = fmt.Sprintf("%s%s", MasterUpgradeStatus, state)
	}
}

type IbmClusterHandler struct {
	CredentialInfo idrv.CredentialInfo
	Region         idrv.RegionInfo
	Ctx            context.Context
	VpcService     *vpcv1.VpcV1
	ClusterService *kubernetesserviceapiv1.KubernetesServiceApiV1
	TaggingService *globaltaggingv1.GlobalTaggingV1
	SearchService  *globalsearchv2.GlobalSearchV2
}

var defaultResourceGroupId string

func (ic *IbmClusterHandler) SupportedVersions(requestedVersion string) ([]string, error) {

	getVersionsOptions := &kubernetesserviceapiv1.GetVersionsOptions{}

	versions, _, err := ic.ClusterService.GetVersions(getVersionsOptions)
	if err != nil {
		return nil, fmt.Errorf("not found version: %v", err)
	}

	var availableVersions []string
	isSupported := false

	for versionGroup, kubeVersions := range versions {
		if versionGroup == "kubernetes" {
			for _, version := range kubeVersions {
				currentVersion := fmt.Sprintf("%d.%d.%d", *version.Major, *version.Minor, *version.Patch)
				if currentVersion == requestedVersion {
					isSupported = true
				}
				availableVersions = append(availableVersions, currentVersion)
			}
		}
	}

	if !isSupported {
		cblogger.Infof("not found version: %s", requestedVersion)
		return availableVersions, fmt.Errorf("not found version: %s", requestedVersion)
	}

	cblogger.Infof("available version %s has been verified", requestedVersion)
	return availableVersions, nil

}

func (ic *IbmClusterHandler) ensureWorkerSGOutboundAnyTCP(clusterID string) error {
	// Wait for IBM to complete security group initialization by monitoring rule count
	cblogger.Infof("Waiting for IBM to complete worker security group initialization for cluster %s...", clusterID)

	sgHandler := IbmSecurityHandler{
		CredentialInfo: ic.CredentialInfo,
		Region:         ic.Region,
		VpcService:     ic.VpcService,
		Ctx:            ic.Ctx,
		SearchService:  ic.SearchService,
	}

	// Monitor security group rules until IBM completes initialization
	// Strategy: Wait until rule count stabilizes (no changes for a period)
	// This is version-agnostic and adapts to any number of default rules IBM creates
	const minRulesBeforeStabilityCheck = 5 // Wait until at least some rules exist
	const stabilityChecks = 6              // Number of consecutive stable checks needed (60 seconds)
	const maxWaitTime = 120                // 120 * 10 seconds = 20 minutes (fallback)

	var sgInfo irs.SecurityInfo
	var err error
	var ruleCount int
	var lastRuleCount = -1
	var stableCount = 0
	var sgFoundTime = -1

	for i := 0; i < maxWaitTime; i++ {
		isMadeKubeSG, err := existSecurityGroup(irs.IID{NameId: fmt.Sprintf("kube-%s", clusterID)}, ic.VpcService, ic.Ctx)
		if err != nil {
			return fmt.Errorf("check worker SG existence: %w", err)
		} else if !isMadeKubeSG {
			if i%6 == 0 { // Log every minute if SG not found yet
				cblogger.Infof("Waiting for worker security group kube-%s to be created...", clusterID)
			}
			if i < maxWaitTime-1 {
				time.Sleep(10 * time.Second)
			}
			continue
		}
		sgInfo, err = sgHandler.GetSecurity(irs.IID{NameId: fmt.Sprintf("kube-%s", clusterID)})
		if err == nil && sgInfo.IId.SystemId != "" {
			if sgFoundTime == -1 {
				sgFoundTime = i
				cblogger.Infof("Worker security group kube-%s found, monitoring rule initialization...", clusterID)
			}

			ruleCount = len(*sgInfo.SecurityRules)

			// Only start stability check after minimum rules exist and some time has passed since SG creation
			if ruleCount >= minRulesBeforeStabilityCheck && i-sgFoundTime >= 3 {
				// Check if rule count has stabilized
				if ruleCount == lastRuleCount {
					stableCount++
					// If rule count is stable for stabilityChecks consecutive checks, consider it done
					if stableCount >= stabilityChecks {
						cblogger.Infof("Worker security group initialization complete: %d rules stable for %d seconds (cluster %s)",
							ruleCount, stabilityChecks*10, clusterID)
						break
					}
				} else {
					// Rule count changed, reset stability counter
					if lastRuleCount > 0 && ruleCount != lastRuleCount {
						cblogger.Infof("Worker SG rules changed: %d → %d (cluster %s, resetting stability counter)",
							lastRuleCount, ruleCount, clusterID)
					}
					stableCount = 0
				}
			}

			// Log progress when rule count changes or first detection
			if ruleCount != lastRuleCount {
				if lastRuleCount == -1 {
					cblogger.Infof("Worker SG for cluster %s: %d rules detected", clusterID, ruleCount)
				}
				lastRuleCount = ruleCount
			}
		} else if i%6 == 0 { // Log every minute if SG not found yet
			cblogger.Infof("Waiting for worker security group kube-%s to be created...", clusterID)
		}

		if i < maxWaitTime-1 {
			time.Sleep(10 * time.Second)
		}
	}

	if err != nil {
		return fmt.Errorf("get worker SG: %w", err)
	}
	if sgInfo.IId.SystemId == "" {
		return fmt.Errorf("worker SG not found for cluster %s", clusterID)
	}

	cblogger.Infof("Worker security group ready: %s (SystemId: %s) with %d existing rules",
		sgInfo.IId.NameId, sgInfo.IId.SystemId, len(*sgInfo.SecurityRules))

	// Check if outbound any-TCP rule already exists
	for _, rule := range *sgInfo.SecurityRules {
		if rule.Direction == "outbound" && rule.IPProtocol == "tcp" {
			// Check if it's an "any port" rule to 0.0.0.0/0
			if rule.CIDR == "0.0.0.0/0" && (rule.ToPort == "" || rule.ToPort == "-1") {
				cblogger.Infof("Outbound any-TCP rule already exists for worker SG %s, skipping", sgInfo.IId.SystemId)
				return nil
			}
		}
	}

	rule := &vpcv1.SecurityGroupRulePrototypeSecurityGroupRuleProtocolTcpudp{
		Direction: core.StringPtr("outbound"),
		Protocol:  core.StringPtr("tcp"),
		Remote:    &vpcv1.SecurityGroupRuleRemotePrototype{CIDRBlock: core.StringPtr("0.0.0.0/0")},
		PortMin:   core.Int64Ptr(1),     // any port
		PortMax:   core.Int64Ptr(65535), // any port
	}

	_, resp, createErr := ic.VpcService.CreateSecurityGroupRule(&vpcv1.CreateSecurityGroupRuleOptions{
		SecurityGroupID:            core.StringPtr(sgInfo.IId.SystemId),
		SecurityGroupRulePrototype: rule,
	})
	if createErr != nil {
		// ignore if rule already exists (HTTP 409)
		if resp != nil && resp.StatusCode == 409 {
			cblogger.Infof("Outbound any-TCP rule already exists for worker SG %s (conflict)", sgInfo.IId.SystemId)
			return nil
		}
		return fmt.Errorf("create outbound any-TCP rule: %w", createErr)
	}
	cblogger.Infof("Successfully added outbound any-TCP rule to worker SG %s", sgInfo.IId.SystemId)
	return nil
}

func (ic *IbmClusterHandler) CreateCluster(clusterReqInfo irs.ClusterInfo) (irs.ClusterInfo, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterReqInfo.IId.NameId, "CreateCluster()")
	start := call.Start()

	// validation
	validationErr := ic.validateAtCreateCluster(clusterReqInfo)
	if validationErr != nil {
		cblogger.Error(validationErr)
		LoggingError(hiscallInfo, validationErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Create Cluster. err = %s", validationErr)
	}

	//checkedVersion
	availableVersions, versionErr := ic.SupportedVersions(clusterReqInfo.Version)
	if versionErr != nil {
		LoggingError(hiscallInfo, versionErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Create Cluster. Available versions: %v. err = %s", availableVersions, versionErr)
	}

	// get resource group id
	resourceGroupId, getResourceGroupErr := ic.getDefaultResourceGroupId()
	if getResourceGroupErr != nil {
		cblogger.Error(getResourceGroupErr)
		LoggingError(hiscallInfo, getResourceGroupErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Create Cluster. err = %s", getResourceGroupErr)
	}

	// get vpc info
	vpcHandler := IbmVPCHandler{
		CredentialInfo: ic.CredentialInfo,
		Region:         ic.Region,
		VpcService:     ic.VpcService,
		Ctx:            ic.Ctx,
		SearchService:  ic.SearchService,
	}
	vpcInfo, getVpcInfoErr := vpcHandler.GetVPC(clusterReqInfo.Network.VpcIID)
	if getVpcInfoErr != nil {
		cblogger.Error(getVpcInfoErr)
		LoggingError(hiscallInfo, getVpcInfoErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Create Cluster. err = %s", getVpcInfoErr)
	}

	// get subnet info
	subnetInfo, getSubnetInfoErr := ic.validateAndGetSubnetInfo(clusterReqInfo.Network)
	if getSubnetInfoErr != nil {
		cblogger.Error(getSubnetInfoErr)
		LoggingError(hiscallInfo, getSubnetInfoErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Create Cluster. err = %s", getSubnetInfoErr)
	}

	// ensure subnet has public gateway for worker node internet access
	ensurePublicGatewayErr := ic.ensureSubnetPublicGateway(subnetInfo.IId.SystemId, vpcInfo.IId.SystemId)
	if ensurePublicGatewayErr != nil {
		cblogger.Error(ensurePublicGatewayErr)
		LoggingError(hiscallInfo, ensurePublicGatewayErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Create Cluster. err = %s", ensurePublicGatewayErr)
	}

	// check exists
	_, _, getClusterErr := ic.ClusterService.VpcGetClusterWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetClusterOptions{
		Cluster:            core.StringPtr(clusterReqInfo.IId.NameId),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		ShowResources:      core.StringPtr("false"),
	})
	if getClusterErr != nil && getClusterErr.Error() == "Not Found" {
		// get first worker pool for cluster creation
		workerPool := ic.getWorkerPoolFromNodeGroupInfo(clusterReqInfo.NodeGroupList[0], vpcInfo.IId.SystemId, subnetInfo.IId.SystemId)

		// create cluster if not exists
		_, detailedResp, createClusterErr := ic.ClusterService.VpcCreateClusterWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcCreateClusterOptions{
			DisablePublicServiceEndpoint: core.BoolPtr(false),
			KubeVersion:                  core.StringPtr(clusterReqInfo.Version),
			Name:                         core.StringPtr(clusterReqInfo.IId.NameId),
			Provider:                     core.StringPtr("vpc-gen2"),
			WorkerPool:                   &workerPool,
			XAuthResourceGroup:           core.StringPtr(resourceGroupId),
		})
		if createClusterErr != nil {
			errMsg := fmt.Sprintf("Failed to create K8s cluster: %v", createClusterErr)
			if detailedResp != nil {
				errMsg += fmt.Sprintf(" (StatusCode=%d", detailedResp.StatusCode)
				if detailedResp.Result != nil {
					if resultBytes, marshalErr := json.Marshal(detailedResp.Result); marshalErr == nil {
						errMsg += fmt.Sprintf(", Response=%s", string(resultBytes))
					}
				}
				errMsg += ")"
			}
			cblogger.Error(errMsg)
			LoggingError(hiscallInfo, createClusterErr)
			return irs.ClusterInfo{}, errors.New(errMsg)
		}

	} else if getClusterErr != nil {
		cblogger.Error(getClusterErr)
		LoggingError(hiscallInfo, getClusterErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Create Cluster. err = %s", getClusterErr)
	}

	// get created cluster info
	rawClusters, _, getClustersErr := ic.ClusterService.VpcGetClusterWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetClusterOptions{
		Cluster:            core.StringPtr(clusterReqInfo.IId.NameId),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		ShowResources:      core.StringPtr("true"),
	})
	if getClustersErr != nil {
		cblogger.Error(getClustersErr)
		LoggingError(hiscallInfo, getClustersErr)
		_, _ = ic.DeleteCluster(clusterReqInfo.IId)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Get Cluster. err = %s", getClustersErr)
	}

	if rawClusters == nil || len(*rawClusters) == 0 {
		cblogger.Error("No cluster found")
		LoggingError(hiscallInfo, errors.New("no cluster found"))
		_, _ = ic.DeleteCluster(clusterReqInfo.IId)
		return irs.ClusterInfo{}, errors.New("failed to Get Cluster: cluster not found")
	}

	rawCluster := (*rawClusters)[0]

	// Add remaining worker pools
	ic.createRemainingWorkerPools(clusterReqInfo, vpcInfo, subnetInfo, rawCluster, resourceGroupId)

	// Enable cluster-autoscaler addon and apply autoscaler option
	autoScalerErr := ic.installAutoScalerAddon(clusterReqInfo, rawCluster.Id, rawCluster.Crn, resourceGroupId, false)
	if autoScalerErr != nil {
		cblogger.Error(autoScalerErr)
		LoggingError(hiscallInfo, autoScalerErr)
		_, _ = ic.DeleteCluster(clusterReqInfo.IId)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Get Cluster. err = %s", autoScalerErr)
	}

	// Ensure worker security group has outbound any-TCP rule (after cluster is fully deployed)
	// This runs asynchronously to avoid blocking the response
	go func() {
		if err := ic.ensureWorkerSGOutboundAnyTCP(rawCluster.Id); err != nil {
			cblogger.Warnf("ensure worker SG outbound rule for cluster %s: %v", rawCluster.Id, err)
		} else {
			cblogger.Infof("Successfully ensured worker SG outbound rule for cluster %s", rawCluster.Id)
		}
	}()

	// Attach Tag
	if len(clusterReqInfo.TagList) > 0 {
		for _, tag := range clusterReqInfo.TagList {
			err := addTag(ic.TaggingService, tag, rawCluster.Crn)
			if err != nil {
				createErr := fmt.Errorf("failed to Attach Tag to Cluster err = %s", err.Error())
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
			}
		}
	}

	clusterInfo, getClusterErr := ic.GetCluster(irs.IID{SystemId: rawCluster.Id})
	if getClusterErr != nil {
		cblogger.Error(getClusterErr)
		LoggingError(hiscallInfo, getClusterErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Create Cluster. err = %s", getClusterErr)
	}

	LoggingInfo(hiscallInfo, start)

	return clusterInfo, nil
}

const clusterLookupErrorKey = "LookupError"

func (ic *IbmClusterHandler) ListCluster() ([]*irs.ClusterInfo, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, "", "ListCluster()")
	start := call.Start()

	resourceGroupId, getResourceGroupIdErr := ic.getDefaultResourceGroupId()
	if getResourceGroupIdErr != nil {
		cblogger.Error(getResourceGroupIdErr)
		LoggingError(hiscallInfo, getResourceGroupIdErr)
		return []*irs.ClusterInfo{}, fmt.Errorf("failed to List Cluster. err = %s", getResourceGroupIdErr)
	}

	clusterList, _, getClusterListErr := ic.ClusterService.VpcGetClustersWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetClustersOptions{
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		Provider:           core.StringPtr("vpc-gen2"),
	})
	if getClusterListErr != nil {
		cblogger.Error(getClusterListErr)
		LoggingError(hiscallInfo, getClusterListErr)
		return []*irs.ClusterInfo{}, fmt.Errorf("failed to List Cluster. err = %s", getClusterListErr)
	}

	var wait sync.WaitGroup
	var retMutex sync.Mutex // guards ret: the goroutines below append to it concurrently
	wait.Add(len(clusterList))
	var ret []*irs.ClusterInfo
	for _, cluster := range clusterList {
		go func() {
			defer wait.Done()
			// IKS keeps a removed cluster listed with state "deleted": leave it out, as GetCluster reports it as not found.
			if strings.EqualFold(ibmStringValue(cluster.State), clusterStateDeleted) {
				return
			}
			irsCluster, getIrsClusterErr := ic.GetCluster(irs.IID{SystemId: ibmStringValue(cluster.ID)})
			if errors.Is(getIrsClusterErr, errIbmClusterNotFound) {
				// The cluster was deleted after the list: leave it out.
				cblogger.Infof("ListCluster: cluster %s is gone, so it is left out: %v", ibmStringValue(cluster.Name), getIrsClusterErr)
				return
			}
			if getIrsClusterErr != nil {
				// Keep the cluster with the fields of the list response, and report the failed lookup.
				cblogger.Error(getIrsClusterErr)
				irsCluster = irs.ClusterInfo{
					IId:     irs.IID{NameId: ibmStringValue(cluster.Name), SystemId: ibmStringValue(cluster.ID)},
					Version: ibmStringValue(cluster.MasterKubeVersion),
				}
				irsCluster.KeyValueList = append(irsCluster.KeyValueList, irs.KeyValue{Key: clusterLookupErrorKey, Value: getIrsClusterErr.Error()})
			}
			retMutex.Lock()
			ret = append(ret, &irsCluster)
			retMutex.Unlock()
		}()
	}
	wait.Wait()

	LoggingInfo(hiscallInfo, start)

	return ret, nil
}

func (ic *IbmClusterHandler) getRawCluster(clusterIID irs.IID) (kubernetesserviceapiv1.GetClusterDetailResponse, error) {
	rawCluster := kubernetesserviceapiv1.GetClusterDetailResponse{}

	if clusterIID.NameId == "" && clusterIID.SystemId == "" {
		return rawCluster, errors.New("failed to Get Cluster. err = invalid IID")
	}

	resourceGroupId, getResourceGroupIdErr := ic.getDefaultResourceGroupId()
	if getResourceGroupIdErr != nil {
		return rawCluster, fmt.Errorf("failed to Get Cluster. err = %s", getResourceGroupIdErr)
	}

	var cluster string
	if clusterIID.SystemId != "" {
		cluster = clusterIID.SystemId
	} else {
		cluster = clusterIID.NameId
	}
	rawClusters, _, getClustersErr := ic.ClusterService.VpcGetClusterWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetClusterOptions{
		Cluster:            core.StringPtr(cluster),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		ShowResources:      core.StringPtr("true"),
	})
	if getClustersErr != nil {
		return rawCluster, fmt.Errorf("failed to Get Cluster. err = %s", getClustersErr)
	}

	for _, rCluster := range *rawClusters {
		if rCluster.Id == clusterIID.SystemId || rCluster.Name == clusterIID.NameId {
			return rCluster, nil
		}
	}

	return rawCluster, errors.New("failed to Get Cluster. err = cluster not found")
}

func (ic *IbmClusterHandler) GetCluster(clusterIID irs.IID) (irs.ClusterInfo, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "GetCluster()")
	start := call.Start()

	if clusterIID.NameId == "" && clusterIID.SystemId == "" {
		return irs.ClusterInfo{}, errors.New("failed to Get Cluster. err = invalid IID")
	}

	resourceGroupId, getResourceGroupIdErr := ic.getDefaultResourceGroupId()
	if getResourceGroupIdErr != nil {
		cblogger.Error(getResourceGroupIdErr)
		LoggingError(hiscallInfo, getResourceGroupIdErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Get Cluster. err = %s", getResourceGroupIdErr)
	}

	var cluster string
	if clusterIID.SystemId != "" {
		cluster = clusterIID.SystemId
	} else {
		cluster = clusterIID.NameId
	}
	rawClusters, getClustersRes, getClustersErr := ic.ClusterService.VpcGetClusterWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetClusterOptions{
		Cluster:            core.StringPtr(cluster),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		ShowResources:      core.StringPtr("true"),
	})
	if getClustersErr != nil {
		cblogger.Error(getClustersErr)
		LoggingError(hiscallInfo, getClustersErr)
		if isIbmHTTPNotFound(getClustersRes) {
			return irs.ClusterInfo{}, fmt.Errorf("failed to Get Cluster. err = %s: %w", getClustersErr, errIbmClusterNotFound)
		}
		return irs.ClusterInfo{}, fmt.Errorf("failed to Get Cluster. err = %s", getClustersErr)
	}

	for _, rawCluster := range *rawClusters {
		// Compare only the IDs that were given: an empty NameId must not match an empty Name.
		if (clusterIID.SystemId != "" && rawCluster.Id == clusterIID.SystemId) ||
			(clusterIID.NameId != "" && rawCluster.Name == clusterIID.NameId) {
			// IKS keeps a removed cluster readable with state "deleted" until it is cleared
			// from the dashboard. Report it as not found, so that the delete flow ends
			// right away and ListCluster leaves it out.
			if strings.EqualFold(rawCluster.State, clusterStateDeleted) {
				notFoundErr := fmt.Errorf("failed to get cluster: cluster '%s' not found (state: %s): %w", cluster, rawCluster.State, errIbmClusterNotFound)
				LoggingError(hiscallInfo, notFoundErr)
				return irs.ClusterInfo{}, notFoundErr
			}
			ret, getClusterInfoErr := ic.setClusterInfo(rawCluster)
			if getClusterInfoErr != nil {
				cblogger.Error(getClusterInfoErr)
				LoggingError(hiscallInfo, getClusterInfoErr)
				return irs.ClusterInfo{}, fmt.Errorf("failed to Get Cluster. err = %s", getClusterInfoErr)
			}
			LoggingInfo(hiscallInfo, start)
			return ret, nil
		}
	}

	notFoundErr := fmt.Errorf("failed to get cluster: cluster '%s' not found: %w", cluster, errIbmClusterNotFound)
	LoggingError(hiscallInfo, notFoundErr)
	return irs.ClusterInfo{}, notFoundErr
}

// errIbmClusterNotFound marks a GetCluster error that says the cluster itself does not exist
// (HTTP 404, no match, or IKS state "deleted"). ListCluster leaves such a cluster out.
var errIbmClusterNotFound = errors.New("the cluster does not exist")

// GenerateClusterToken generates a token for cluster authentication
// IBM does not support dynamic token generation yet
func (ic *IbmClusterHandler) GenerateClusterToken(clusterIID irs.IID) (irs.ClusterToken, error) {
	return irs.ClusterToken{}, fmt.Errorf("GenerateClusterToken is not supported for IBM clusters yet")
}

func (ic *IbmClusterHandler) DeleteCluster(clusterIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "DeleteCluster()")
	start := call.Start()

	if clusterIID.NameId == "" && clusterIID.SystemId == "" {
		return false, errors.New("failed to Delete Cluster. err = invalid IID")
	}

	// get resource group id
	resourceGroupId, getResourceGroupErr := ic.getDefaultResourceGroupId()
	if getResourceGroupErr != nil {
		cblogger.Error(getResourceGroupErr)
		LoggingError(hiscallInfo, getResourceGroupErr)
		return false, fmt.Errorf("failed to Delete Cluster. err = %s", getResourceGroupErr)
	}

	// check exists
	fullClusterIID, getClusterIIDErr := ic.getClusterIID(clusterIID)
	if getClusterIIDErr != nil {
		cblogger.Error(getClusterIIDErr)
		LoggingError(hiscallInfo, getClusterIIDErr)
		return false, fmt.Errorf("failed to Delete Cluster. err = %s", getClusterIIDErr)
	}

	rawCluster, _, getClusterErr := ic.ClusterService.VpcGetClusterWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetClusterOptions{
		Cluster:            core.StringPtr(fullClusterIID.SystemId),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		ShowResources:      core.StringPtr("false"),
	})
	if getClusterErr != nil {
		cblogger.Error(getClusterErr)
		LoggingError(hiscallInfo, getClusterErr)
		return false, fmt.Errorf("failed to Delete Cluster. err = %s", getClusterErr)
	}

	if rawCluster == nil || len(*rawCluster) == 0 {
		cblogger.Error("No cluster found for deletion")
		LoggingError(hiscallInfo, errors.New("no cluster found for deletion"))
		return false, errors.New("failed to Delete Cluster: cluster not found")
	}

	// delete cluster
	_, deleteClusterErr := ic.ClusterService.RemoveClusterWithContext(ic.Ctx, &kubernetesserviceapiv1.RemoveClusterOptions{
		IdOrName:           core.StringPtr((*rawCluster)[0].Id),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		DeleteResources:    core.StringPtr("true"),
	})
	if deleteClusterErr != nil {
		cblogger.Error(deleteClusterErr)
		LoggingError(hiscallInfo, deleteClusterErr)
		return false, fmt.Errorf("failed to Delete Cluster. err = %s", deleteClusterErr)
	}

	LoggingInfo(hiscallInfo, start)

	deleteUnusedTags(ic.TaggingService)

	return true, nil
}

// getEndpointGatewayNextHref extracts the "start" cursor from an endpoint gateway list page's Next link.
func getEndpointGatewayNextHref(next *vpcv1.PageLink) (string, error) {
	if next != nil {
		href := *next.Href
		u, err := url.Parse(href)
		if err != nil {
			return "", err
		}
		paramMap, _ := url.ParseQuery(u.RawQuery)
		if paramMap != nil {
			safe := paramMap["start"]
			if len(safe) > 0 {
				return safe[0], nil
			}
		}
	}
	return "", errors.New("NOT NEXT")
}

// getAllEndpointGateways fetches every endpoint gateway in the resource group, following pagination.
func getAllEndpointGateways(vpcService *vpcv1.VpcV1, resourceGroupId string) ([]vpcv1.EndpointGateway, error) {
	options := &vpcv1.ListEndpointGatewaysOptions{
		ResourceGroupID: core.StringPtr(resourceGroupId),
	}
	result, _, err := vpcService.ListEndpointGateways(options)
	if err != nil {
		return nil, err
	}

	var allGateways []vpcv1.EndpointGateway
	for {
		allGateways = append(allGateways, result.EndpointGateways...)
		nextstr, _ := getEndpointGatewayNextHref(result.Next)
		if nextstr == "" {
			break
		}
		options := &vpcv1.ListEndpointGatewaysOptions{
			ResourceGroupID: core.StringPtr(resourceGroupId),
			Start:           core.StringPtr(nextstr),
		}
		result, _, err = vpcService.ListEndpointGateways(options)
		if err != nil {
			return nil, fmt.Errorf("failed to list endpoint gateways during pagination: %w", err)
		}
	}
	return allGateways, nil
}

// getPublicGatewayNextHref extracts the "start" cursor from a public gateway list page's Next link.
func getPublicGatewayNextHref(next *vpcv1.PageLink) (string, error) {
	if next != nil {
		href := *next.Href
		u, err := url.Parse(href)
		if err != nil {
			return "", err
		}
		paramMap, _ := url.ParseQuery(u.RawQuery)
		if paramMap != nil {
			safe := paramMap["start"]
			if len(safe) > 0 {
				return safe[0], nil
			}
		}
	}
	return "", errors.New("NOT NEXT")
}

// getAllPublicGateways fetches every public gateway in the account, following pagination.
func getAllPublicGateways(vpcService *vpcv1.VpcV1, ctx context.Context) ([]vpcv1.PublicGateway, error) {
	options := vpcService.NewListPublicGatewaysOptions()
	result, _, err := vpcService.ListPublicGatewaysWithContext(ctx, options)
	if err != nil {
		return nil, err
	}

	var allGateways []vpcv1.PublicGateway
	for {
		allGateways = append(allGateways, result.PublicGateways...)
		nextstr, _ := getPublicGatewayNextHref(result.Next)
		if nextstr == "" {
			break
		}
		options := vpcService.NewListPublicGatewaysOptions()
		options.SetStart(nextstr)
		result, _, err = vpcService.ListPublicGatewaysWithContext(ctx, options)
		if err != nil {
			return nil, fmt.Errorf("failed to list public gateways during pagination: %w", err)
		}
	}
	return allGateways, nil
}

func (ic *IbmClusterHandler) AddNodeGroup(clusterIID irs.IID, nodeGroupReqInfo irs.NodeGroupInfo) (irs.NodeGroupInfo, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "AddNodeGroup()")
	start := call.Start()

	// validation
	validateErr := ic.validateAtAddNodeGroup(clusterIID, nodeGroupReqInfo)
	if validateErr != nil {
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Add Node Group. err = %s", validateErr)
	}

	// get resource group id
	resourceGroupId, getResourceGroupErr := ic.getDefaultResourceGroupId()
	if getResourceGroupErr != nil {
		cblogger.Error(getResourceGroupErr)
		LoggingError(hiscallInfo, getResourceGroupErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Add Node Group. err = %s", getResourceGroupErr)
	}

	irsCluster, getIrsClusterErr := ic.GetCluster(clusterIID)
	if getIrsClusterErr != nil {
		cblogger.Error(getIrsClusterErr)
		LoggingError(hiscallInfo, getIrsClusterErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Add Node Group. err = %s", getIrsClusterErr)
	}
	if irsCluster.Status == irs.ClusterCreating || irsCluster.Status == irs.ClusterDeleting {
		clusterStatusErr := fmt.Errorf("cannot Add Node Group at %s status", irsCluster.Status)
		cblogger.Error(clusterStatusErr)
		LoggingError(hiscallInfo, clusterStatusErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Add Node Group. err = %s", clusterStatusErr)
	}

	// Get Network.Subnet Info
	endpointGateways, getRawVpeListErr := getAllEndpointGateways(ic.VpcService, resourceGroupId)
	if getRawVpeListErr != nil {
		cblogger.Error(getRawVpeListErr)
		LoggingError(hiscallInfo, getRawVpeListErr)
		return irs.NodeGroupInfo{}, getRawVpeListErr
	}

	var target vpcv1.EndpointGateway
	for _, rawVpe := range endpointGateways {
		if *rawVpe.Name == fmt.Sprintf("iks-%s", irsCluster.IId.SystemId) {
			target = rawVpe
		}
	}

	var subnetIID irs.IID
	for _, ip := range target.Ips {
		if strings.Contains(ibmStringValue(ip.Name), irsCluster.IId.SystemId) {
			subnetId := ibmSubnetIDFromReservedIPHref(ibmStringValue(ip.Href))
			if subnetId == "" {
				continue
			}
			rawSubnet, _, getRawSubnetErr := ic.VpcService.GetSubnet(&vpcv1.GetSubnetOptions{
				ID: core.StringPtr(subnetId),
			})
			if getRawSubnetErr != nil {
				cblogger.Error(getRawSubnetErr)
				LoggingError(hiscallInfo, getRawSubnetErr)
				return irs.NodeGroupInfo{}, getRawSubnetErr
			}
			subnetIID.NameId = *rawSubnet.Name
			subnetIID.SystemId = *rawSubnet.ID
		}
	}

	// Check the autoscaler config map before creating the worker pool, so that this failure leaves nothing on IBM
	if nodeGroupReqInfo.OnAutoScaling {
		kubeConfigStr, getKubeConfigErr := ic.getKubeConfig(irsCluster.IId.SystemId, resourceGroupId)
		if getKubeConfigErr != nil {
			cblogger.Error(getKubeConfigErr)
			LoggingError(hiscallInfo, getKubeConfigErr)
			return irs.NodeGroupInfo{}, fmt.Errorf("failed to Add Node Group. err = %s", getKubeConfigErr)
		}
		_, getConfigMapErr := ic.getAutoScalerConfigMap(kubeConfigStr)
		if getConfigMapErr != nil {
			configMapNotExistErr := fmt.Errorf("failed to Add Node Group. err = Cannot find Auto Scaler Config Map, Please try after autoscaler addon is deployed (%s)", getConfigMapErr)
			cblogger.Error(configMapNotExistErr)
			LoggingError(hiscallInfo, configMapNotExistErr)
			return irs.NodeGroupInfo{}, configMapNotExistErr
		}
	}

	convertedSpecName := convertSpecNameForK8sAPI(nodeGroupReqInfo.VMSpecName)

	addNodeGroupResponse, _, addNodeGroupErr := ic.ClusterService.VpcCreateWorkerPoolWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcCreateWorkerPoolOptions{
		Cluster:     core.StringPtr(irsCluster.IId.SystemId),
		Flavor:      core.StringPtr(convertedSpecName),
		Isolation:   core.StringPtr("public"),
		Name:        core.StringPtr(nodeGroupReqInfo.IId.NameId),
		VpcID:       core.StringPtr(irsCluster.Network.VpcIID.SystemId),
		WorkerCount: core.Int64Ptr(int64(nodeGroupReqInfo.DesiredNodeSize)),
		Zones: []kubernetesserviceapiv1.Zone{{
			ID:       core.StringPtr(ic.Region.Zone),
			SubnetID: core.StringPtr(subnetIID.SystemId),
		}},
		Authorization:      core.StringPtr(ic.CredentialInfo.AuthToken),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
	})
	if addNodeGroupErr != nil {
		cblogger.Error(addNodeGroupErr)
		LoggingError(hiscallInfo, addNodeGroupErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Add Node Group. err = %s", addNodeGroupErr)
	}

	// The worker pool now exists on IBM but not in CB-Spider, so remove it when a later step fails
	removeNewWorkerPool := func(cause error) error {
		_, removeErr := ic.ClusterService.RemoveWorkerPoolWithContext(ic.Ctx, &kubernetesserviceapiv1.RemoveWorkerPoolOptions{
			IdOrName:           core.StringPtr(irsCluster.IId.SystemId),
			PoolidOrName:       addNodeGroupResponse.WorkerPoolID,
			XAuthResourceGroup: core.StringPtr(resourceGroupId),
		})
		if removeErr != nil {
			cblogger.Error(removeErr)
			return fmt.Errorf("failed to Add Node Group. err = %s (failed to remove worker pool %s: %s)", cause, *addNodeGroupResponse.WorkerPoolID, removeErr)
		}
		return fmt.Errorf("failed to Add Node Group. err = %s", cause)
	}

	newNodeGroup, _, getNewNodeGroupErr := ic.ClusterService.VpcGetWorkerPoolWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkerPoolOptions{
		Cluster:            core.StringPtr(irsCluster.IId.SystemId),
		Workerpool:         addNodeGroupResponse.WorkerPoolID,
		XRegion:            core.StringPtr(ic.Region.Region),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
	})
	if getNewNodeGroupErr != nil {
		cblogger.Error(getNewNodeGroupErr)
		LoggingError(hiscallInfo, getNewNodeGroupErr)
		return irs.NodeGroupInfo{}, removeNewWorkerPool(getNewNodeGroupErr)
	}

	// Apply Node Group autoscaler options
	minNodeSize, maxNodeSize := 0, 0
	if nodeGroupReqInfo.OnAutoScaling {
		irsCluster.NodeGroupList = append(irsCluster.NodeGroupList, nodeGroupReqInfo)

		applyAutoScalerOptionErr := ic.applyAutoScalerOptions(irsCluster, irsCluster.IId.SystemId, resourceGroupId)
		if applyAutoScalerOptionErr != nil {
			cblogger.Error(applyAutoScalerOptionErr)
			LoggingError(hiscallInfo, applyAutoScalerOptionErr)
			return irs.NodeGroupInfo{}, removeNewWorkerPool(applyAutoScalerOptionErr)
		}
		minNodeSize, maxNodeSize = nodeGroupReqInfo.MinNodeSize, nodeGroupReqInfo.MaxNodeSize
	}

	// Get Workers in pool
	getWorkersResult, _, getWorkersErr := ic.ClusterService.VpcGetWorkersWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkersOptions{
		Cluster:            core.StringPtr(irsCluster.IId.SystemId),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		ShowDeleted:        core.StringPtr("false"),
		Pool:               newNodeGroup.ID,
	})
	if getWorkersErr != nil {
		cblogger.Error(getWorkersErr)
		LoggingError(hiscallInfo, getWorkersErr)
		return irs.NodeGroupInfo{}, removeNewWorkerPool(getWorkersErr)
	}

	var nodesIID []irs.IID
	for _, worker := range getWorkersResult {
		nodesIID = append(nodesIID, irs.IID{
			NameId:   RetrieveUnableErr,
			SystemId: *worker.ID,
		})
	}

	LoggingInfo(hiscallInfo, start)

	return irs.NodeGroupInfo{
		IId: irs.IID{
			NameId:   *newNodeGroup.PoolName,
			SystemId: *newNodeGroup.ID,
		},
		ImageIID: irs.IID{
			NameId:   RetrieveUnableErr,
			SystemId: RetrieveUnableErr,
		},
		VMSpecName:   *newNodeGroup.Flavor,
		RootDiskType: RetrieveUnableErr,
		RootDiskSize: RetrieveUnableErr,
		KeyPairIID: irs.IID{
			NameId:   RetrieveUnableErr,
			SystemId: RetrieveUnableErr,
		},
		OnAutoScaling:   nodeGroupReqInfo.OnAutoScaling,
		DesiredNodeSize: int(*newNodeGroup.WorkerCount),
		MinNodeSize:     minNodeSize,
		MaxNodeSize:     maxNodeSize,
		Status:          ic.getNodeGroupStatusFromString(*newNodeGroup.Lifecycle.DesiredState),
		Nodes:           nodesIID,
		KeyValueList:    nil,
	}, nil
}

func (ic *IbmClusterHandler) SetNodeGroupAutoScaling(clusterIID irs.IID, nodeGroupIID irs.IID, on bool) (bool, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "SetNodeGroupAutoScaling()")
	start := call.Start()

	// validation
	if clusterIID.SystemId == "" && clusterIID.NameId == "" {
		return false, errors.New("failed to Set Node Group Auto Scaling. err = Invalid Cluster IID")
	}
	if nodeGroupIID.SystemId == "" && nodeGroupIID.NameId == "" {
		return false, errors.New("failed to Set Node Group Auto Scaling. err = Invalid Node Group IID")
	}

	// get resource group id
	resourceGroupId, getResourceGroupErr := ic.getDefaultResourceGroupId()
	if getResourceGroupErr != nil {
		cblogger.Error(getResourceGroupErr)
		LoggingError(hiscallInfo, getResourceGroupErr)
		return false, fmt.Errorf("failed to Set Node Group Auto Scaling. err = %s", getResourceGroupErr)
	}

	irsCluster, getIrsClusterErr := ic.GetCluster(clusterIID)
	if getIrsClusterErr != nil {
		cblogger.Error(getIrsClusterErr)
		LoggingError(hiscallInfo, getIrsClusterErr)
		return false, fmt.Errorf("failed to Set Node Group Auto Scaling. err = %s", getIrsClusterErr)
	}
	if irsCluster.Status == irs.ClusterCreating || irsCluster.Status == irs.ClusterDeleting || irsCluster.Status == irs.ClusterUpdating {
		clusterStatusErr := fmt.Errorf("cannot Set Node Group AutoScaling at %s status", irsCluster.Status)
		cblogger.Error(clusterStatusErr)
		LoggingError(hiscallInfo, clusterStatusErr)
		return false, fmt.Errorf("failed to Set Node Group AutoScaling. err = %s", clusterStatusErr)
	}

	nodeGroups, _, getNodeGroupsErr := ic.ClusterService.VpcGetWorkerPoolsWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkerPoolsOptions{
		Cluster:            core.StringPtr(irsCluster.IId.SystemId),
		XRegion:            core.StringPtr(ic.Region.Region),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
	})
	if getNodeGroupsErr != nil {
		cblogger.Error(getNodeGroupsErr)
		LoggingError(hiscallInfo, getNodeGroupsErr)
		return false, fmt.Errorf("failed to Set Node Group Auto Scaling. err = %s", getNodeGroupsErr)
	}

	var targetNodeGroup *kubernetesserviceapiv1.GetWorkerPoolsDetailResponse
	for _, nodeGroup := range *nodeGroups {
		if nodeGroup.Id == nodeGroupIID.SystemId || nodeGroup.PoolName == nodeGroupIID.NameId {
			targetNodeGroup = &nodeGroup
			break
		}
	}
	if targetNodeGroup == nil {
		nodeGroupNotExistErr := fmt.Errorf("failed to Set Node Group Auto Scaling. err = cannot find node group: %s", nodeGroupIID)
		cblogger.Error(nodeGroupNotExistErr)
		LoggingError(hiscallInfo, nodeGroupNotExistErr)
		return false, nodeGroupNotExistErr
	}

	nodeGroupName := targetNodeGroup.PoolName

	kubeConfigStr, getKubeConfigErr := ic.getKubeConfig(irsCluster.IId.SystemId, resourceGroupId)
	if getKubeConfigErr != nil {
		cblogger.Error(getKubeConfigErr)
		LoggingError(hiscallInfo, getKubeConfigErr)
		return false, fmt.Errorf("failed to Set Node Group Auto Scaling. err = %s", getKubeConfigErr)
	}

	var newNodeGroupInfo []irs.NodeGroupInfo
	configMap, getConfigMapErr := ic.getAutoScalerConfigMap(kubeConfigStr)
	if getConfigMapErr != nil {
		cblogger.Error(getConfigMapErr)
		LoggingError(hiscallInfo, getConfigMapErr)
		return false, fmt.Errorf("failed to Set Node Group Auto Scaling. err = %s", getConfigMapErr)
	}
	if configMap == nil {
		configMapNotExistErr := errors.New("failed to Set Node Group Auto Scaling. err = Cannot find Auto Scaler Config Map, Please try after autoscaler addon is deployed")
		cblogger.Error(configMapNotExistErr)
		LoggingError(hiscallInfo, configMapNotExistErr)
		return false, configMapNotExistErr
	} else {
		jsonProperty, exists := configMap.Data[AutoscalerConfigMapOptionProperty]
		if !exists {
			propertyNotExistErr := errors.New("failed to Set Node Group Auto Scaling. err = Cannot find Auto Scaler Config Map, Please try after autoscaler addon is deployed")
			cblogger.Error(propertyNotExistErr)
			LoggingError(hiscallInfo, propertyNotExistErr)
			return false, propertyNotExistErr
		}

		var workerPoolAutoscalerConfigs []kubernetesserviceapiv1.WorkerPoolAutoscalerConfig
		unmarshalErr := json.Unmarshal([]byte(jsonProperty), &workerPoolAutoscalerConfigs)
		if unmarshalErr != nil {
			cblogger.Error(unmarshalErr)
			LoggingError(hiscallInfo, unmarshalErr)
			return false, fmt.Errorf("failed to Set Node Group Auto Scaling. err = %s", unmarshalErr)
		}

		isIncluded := false
		for i, config := range workerPoolAutoscalerConfigs {
			if config.Name == nodeGroupName {
				isIncluded = true
				workerPoolAutoscalerConfigs[i].Enabled = on
			}
			newNodeGroupInfo = append(newNodeGroupInfo, irs.NodeGroupInfo{
				IId:           irs.IID{NameId: workerPoolAutoscalerConfigs[i].Name},
				OnAutoScaling: workerPoolAutoscalerConfigs[i].Enabled,
				MinNodeSize:   workerPoolAutoscalerConfigs[i].MinSize,
				MaxNodeSize:   workerPoolAutoscalerConfigs[i].MaxSize,
			})
		}

		if !isIncluded {
			autoScalingSettingNotExistsErr := errors.New("failed to Set Node Group Auto Scaling. err = Cannot find Node Group Auto Scaling Setting in Auto Scaler Config Map, Please try change Node Group scaling")
			cblogger.Error(autoScalingSettingNotExistsErr)
			LoggingError(hiscallInfo, autoScalingSettingNotExistsErr)
			return false, autoScalingSettingNotExistsErr
		}
	}

	updateConfigMapErr := ic.updateAutoScalerConfigMap(kubeConfigStr, newNodeGroupInfo)
	if updateConfigMapErr != nil {
		cblogger.Error(updateConfigMapErr)
		LoggingError(hiscallInfo, updateConfigMapErr)
		return false, fmt.Errorf("failed to Set Node Group Auto Scaling. err = %s", updateConfigMapErr)
	}

	LoggingInfo(hiscallInfo, start)

	return true, nil
}

func (ic *IbmClusterHandler) ChangeNodeGroupScaling(clusterIID irs.IID, nodeGroupIID irs.IID, DesiredNodeSize int, MinNodeSize int, MaxNodeSize int) (irs.NodeGroupInfo, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "ChangeNodeGroupScaling()")
	start := call.Start()

	// validation
	validateErr := ic.validateAtChangeNodeGroupScaling(clusterIID, nodeGroupIID, MinNodeSize, MaxNodeSize)
	if validateErr != nil {
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = %s", validateErr)
	}

	// get resource group id
	resourceGroupId, getResourceGroupErr := ic.getDefaultResourceGroupId()
	if getResourceGroupErr != nil {
		cblogger.Error(getResourceGroupErr)
		LoggingError(hiscallInfo, getResourceGroupErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = %s", getResourceGroupErr)
	}

	irsCluster, getIrsClusterErr := ic.GetCluster(clusterIID)
	if getIrsClusterErr != nil {
		cblogger.Error(getIrsClusterErr)
		LoggingError(hiscallInfo, getIrsClusterErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = %s", getIrsClusterErr)
	}
	if irsCluster.Status == irs.ClusterCreating || irsCluster.Status == irs.ClusterDeleting || irsCluster.Status == irs.ClusterUpdating {
		clusterStatusErr := fmt.Errorf("cannot Change Node Group Scaling at %s status", irsCluster.Status)
		cblogger.Error(clusterStatusErr)
		LoggingError(hiscallInfo, clusterStatusErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = %s", clusterStatusErr)
	}

	nodeGroups, _, getNodeGroupsErr := ic.ClusterService.VpcGetWorkerPoolsWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkerPoolsOptions{
		Cluster:            core.StringPtr(irsCluster.IId.SystemId),
		XRegion:            core.StringPtr(ic.Region.Region),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
	})
	if getNodeGroupsErr != nil {
		cblogger.Error(getNodeGroupsErr)
		LoggingError(hiscallInfo, getNodeGroupsErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = %s", getNodeGroupsErr)
	}

	var targetNodeGroup *kubernetesserviceapiv1.GetWorkerPoolsDetailResponse
	for _, nodeGroup := range *nodeGroups {
		if nodeGroup.Id == nodeGroupIID.SystemId || nodeGroup.PoolName == nodeGroupIID.NameId {
			targetNodeGroup = &nodeGroup
			break
		}
	}
	if targetNodeGroup == nil {
		nodeGroupNotExistErr := fmt.Errorf("failed to Change Node Group Scaling. err = cannot find node group: %s", nodeGroupIID)
		cblogger.Error(nodeGroupNotExistErr)
		LoggingError(hiscallInfo, nodeGroupNotExistErr)
		return irs.NodeGroupInfo{}, nodeGroupNotExistErr
	}

	// A new DesiredNodeSize resizes the worker pool with the IBM resizeWorkerPool API.
	currentSize := getIBMWorkerPoolSize(*targetNodeGroup)
	resize := DesiredNodeSize != currentSize
	var sizePerZone int64
	if resize {
		var sizeErr error
		sizePerZone, sizeErr = ibmResizeSizePerZone(*targetNodeGroup, DesiredNodeSize)
		if sizeErr != nil {
			cblogger.Error(sizeErr)
			LoggingError(hiscallInfo, sizeErr)
			return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = %s", sizeErr)
		}
	}
	nodeGroupName := targetNodeGroup.PoolName

	kubeConfigStr, getKubeConfigErr := ic.getKubeConfig(irsCluster.IId.SystemId, resourceGroupId)
	if getKubeConfigErr != nil {
		cblogger.Error(getKubeConfigErr)
		LoggingError(hiscallInfo, getKubeConfigErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = %s", getKubeConfigErr)
	}

	var newNodeGroupInfo []irs.NodeGroupInfo
	var changedNodeGroupIndex int
	configMap, getConfigMapErr := ic.getAutoScalerConfigMap(kubeConfigStr)
	if getConfigMapErr != nil {
		cblogger.Error(getConfigMapErr)
		LoggingError(hiscallInfo, getConfigMapErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = %s", getConfigMapErr)
	}
	if configMap == nil {
		configMapNotExistErr := errors.New("failed to Change Node Group Scaling. err = Cannot find Auto Scaler Config Map, Please try after autoscaler addon is deployed")
		cblogger.Error(configMapNotExistErr)
		LoggingError(hiscallInfo, configMapNotExistErr)
		return irs.NodeGroupInfo{}, configMapNotExistErr
	} else {
		jsonProperty, exists := configMap.Data[AutoscalerConfigMapOptionProperty]
		if !exists {
			propertyNotExistErr := errors.New("failed to Change Node Group Scaling. err = Cannot find Auto Scaler Config Map, Please try after autoscaler addon is deployed")
			cblogger.Error(propertyNotExistErr)
			LoggingError(hiscallInfo, propertyNotExistErr)
			return irs.NodeGroupInfo{}, propertyNotExistErr
		}

		var workerPoolAutoscalerConfigs []kubernetesserviceapiv1.WorkerPoolAutoscalerConfig
		unmarshalErr := json.Unmarshal([]byte(jsonProperty), &workerPoolAutoscalerConfigs)
		if unmarshalErr != nil {
			cblogger.Error(unmarshalErr)
			LoggingError(hiscallInfo, unmarshalErr)
			return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = %s", unmarshalErr)
		}

		isIncluded := false
		for i, config := range workerPoolAutoscalerConfigs {
			if config.Name == nodeGroupName {
				isIncluded = true
				changedNodeGroupIndex = i
				workerPoolAutoscalerConfigs[i].MinSize = MinNodeSize
				workerPoolAutoscalerConfigs[i].MaxSize = MaxNodeSize
			}
			newNodeGroupInfo = append(newNodeGroupInfo, irs.NodeGroupInfo{
				IId:           irs.IID{NameId: workerPoolAutoscalerConfigs[i].Name},
				OnAutoScaling: workerPoolAutoscalerConfigs[i].Enabled,
				MinNodeSize:   workerPoolAutoscalerConfigs[i].MinSize,
				MaxNodeSize:   workerPoolAutoscalerConfigs[i].MaxSize,
			})
		}

		if !isIncluded {
			newNodeGroupInfo = append(newNodeGroupInfo, irs.NodeGroupInfo{
				IId:           irs.IID{NameId: nodeGroupName},
				OnAutoScaling: false,
				MinNodeSize:   MinNodeSize,
				MaxNodeSize:   MaxNodeSize,
			})
			changedNodeGroupIndex = len(newNodeGroupInfo) - 1
		}
	}

	updateConfigMapErr := ic.updateAutoScalerConfigMap(kubeConfigStr, newNodeGroupInfo)
	if updateConfigMapErr != nil {
		cblogger.Error(updateConfigMapErr)
		LoggingError(hiscallInfo, updateConfigMapErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = %s", updateConfigMapErr)
	}

	desiredNodeSize := currentSize
	if resize {
		_, resizeErr := ic.ClusterService.V2ResizeWorkerPoolWithContext(ic.Ctx, &kubernetesserviceapiv1.V2ResizeWorkerPoolOptions{
			Cluster:            core.StringPtr(irsCluster.IId.SystemId),
			Workerpool:         core.StringPtr(targetNodeGroup.Id),
			Size:               core.Int64Ptr(sizePerZone),
			XAuthResourceGroup: core.StringPtr(resourceGroupId),
		})
		if resizeErr != nil {
			cblogger.Error(resizeErr)
			LoggingError(hiscallInfo, resizeErr)
			return irs.NodeGroupInfo{}, fmt.Errorf("failed to Change Node Group Scaling. err = cannot resize worker pool: %s", resizeErr)
		}
		desiredNodeSize = DesiredNodeSize
	}

	// Get Workers in pool
	getWorkersResult, _, getWorkersErr := ic.ClusterService.VpcGetWorkersWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkersOptions{
		Cluster:            core.StringPtr(irsCluster.IId.SystemId),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		ShowDeleted:        core.StringPtr("false"),
		Pool:               core.StringPtr(targetNodeGroup.Id),
	})
	if getWorkersErr != nil {
		cblogger.Error(getWorkersErr)
		LoggingError(hiscallInfo, getWorkersErr)
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to Add Node Group. err = %s", getWorkersErr)
	}

	var nodesIID []irs.IID
	for _, worker := range getWorkersResult {
		nodesIID = append(nodesIID, irs.IID{
			NameId:   RetrieveUnableErr,
			SystemId: *worker.ID,
		})
	}

	LoggingInfo(hiscallInfo, start)

	return irs.NodeGroupInfo{
		IId: irs.IID{
			NameId:   targetNodeGroup.PoolName,
			SystemId: targetNodeGroup.Id,
		},
		ImageIID: irs.IID{
			NameId:   RetrieveUnableErr,
			SystemId: RetrieveUnableErr,
		},
		VMSpecName:   targetNodeGroup.Flavor,
		RootDiskType: RetrieveUnableErr,
		RootDiskSize: RetrieveUnableErr,
		KeyPairIID: irs.IID{
			NameId:   RetrieveUnableErr,
			SystemId: RetrieveUnableErr,
		},
		OnAutoScaling:   newNodeGroupInfo[changedNodeGroupIndex].OnAutoScaling,
		DesiredNodeSize: desiredNodeSize,
		MinNodeSize:     newNodeGroupInfo[changedNodeGroupIndex].MinNodeSize,
		MaxNodeSize:     newNodeGroupInfo[changedNodeGroupIndex].MaxNodeSize,
		Status:          ic.getNodeGroupStatusFromString(targetNodeGroup.Lifecycle.DesiredState),
		Nodes:           nodesIID,
		KeyValueList:    nil,
	}, nil
}

func (ic *IbmClusterHandler) RemoveNodeGroup(clusterIID irs.IID, nodeGroupIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "RemoveNodeGroup()")
	start := call.Start()

	// validation
	if clusterIID.SystemId == "" && clusterIID.NameId == "" {
		return false, errors.New("failed to remove node group: invalid cluster IID")
	}
	if nodeGroupIID.SystemId == "" && nodeGroupIID.NameId == "" {
		return false, errors.New("failed to remove node group: invalid node group IID")
	}

	// get resource group id
	resourceGroupId, getResourceGroupErr := ic.getDefaultResourceGroupId()
	if getResourceGroupErr != nil {
		cblogger.Error(getResourceGroupErr)
		LoggingError(hiscallInfo, getResourceGroupErr)
		return false, fmt.Errorf("failed to Remove Node Group. err = %s", getResourceGroupErr)
	}

	irsCluster, getIrsClusterErr := ic.GetCluster(clusterIID)
	if getIrsClusterErr != nil {
		cblogger.Error(getIrsClusterErr)
		LoggingError(hiscallInfo, getIrsClusterErr)
		return false, fmt.Errorf("failed to Remove Node Group. err = %s", getIrsClusterErr)
	}
	if irsCluster.Status == irs.ClusterCreating || irsCluster.Status == irs.ClusterDeleting {
		clusterStatusErr := fmt.Errorf("cannot Remove Node Group at %s status", irsCluster.Status)
		cblogger.Error(clusterStatusErr)
		LoggingError(hiscallInfo, clusterStatusErr)
		return false, fmt.Errorf("failed to Remove Node Group. err = %s", clusterStatusErr)
	}

	nodeGroups, _, getNodeGroupsErr := ic.ClusterService.VpcGetWorkerPoolsWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkerPoolsOptions{
		Cluster:            core.StringPtr(irsCluster.IId.SystemId),
		XRegion:            core.StringPtr(ic.Region.Region),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
	})
	if getNodeGroupsErr != nil {
		cblogger.Error(getNodeGroupsErr)
		LoggingError(hiscallInfo, getNodeGroupsErr)
		return false, fmt.Errorf("failed to Remove Node Group. err = %s", getNodeGroupsErr)
	}

	targetNodeGroup := findIbmWorkerPool(nodeGroups, nodeGroupIID)
	if targetNodeGroup == nil {
		notFoundErr := fmt.Errorf("failed to remove node group: node group %s not found in cluster %s", nodeGroupIdentifier(nodeGroupIID), irsCluster.IId.NameId)
		cblogger.Error(notFoundErr)
		LoggingError(hiscallInfo, notFoundErr)
		return false, notFoundErr
	}

	_, removeErr := ic.ClusterService.RemoveWorkerPoolWithContext(ic.Ctx, &kubernetesserviceapiv1.RemoveWorkerPoolOptions{
		IdOrName:           core.StringPtr(irsCluster.IId.SystemId),
		PoolidOrName:       core.StringPtr(targetNodeGroup.Id),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
	})
	if removeErr != nil {
		cblogger.Error(removeErr)
		LoggingError(hiscallInfo, removeErr)
		return false, fmt.Errorf("failed to Remove Node Group. err = %s", removeErr)
	}

	LoggingInfo(hiscallInfo, start)

	return true, nil
}

// findIbmWorkerPool returns the worker pool of the node group: by its SystemId (the pool ID) when it is
// set, otherwise by its NameId (the pool name). It returns nil when the pool is not in the list.
func findIbmWorkerPool(pools *[]kubernetesserviceapiv1.GetWorkerPoolsDetailResponse, nodeGroupIID irs.IID) *kubernetesserviceapiv1.GetWorkerPoolsDetailResponse {
	if pools == nil {
		return nil
	}
	for i := range *pools {
		pool := &(*pools)[i]
		if nodeGroupIID.SystemId != "" {
			if pool.Id == nodeGroupIID.SystemId {
				return pool
			}
		} else if pool.PoolName == nodeGroupIID.NameId {
			return pool
		}
	}
	return nil
}

func nodeGroupIdentifier(nodeGroupIID irs.IID) string {
	if nodeGroupIID.SystemId != "" {
		return nodeGroupIID.SystemId
	}
	return nodeGroupIID.NameId
}

func (ic *IbmClusterHandler) UpgradeCluster(clusterIID irs.IID, newVersion string) (irs.ClusterInfo, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "UpgradeCluster()")
	start := call.Start()

	// validation
	if clusterIID.SystemId == "" && clusterIID.NameId == "" {
		return irs.ClusterInfo{}, errors.New("failed to Set Node Group Auto Scaling. err = Invalid Cluster IID")
	}
	if newVersion == "" {
		return irs.ClusterInfo{}, errors.New("failed to Set Node Group Auto Scaling. err = New Version is required")
	}

	// get resource group id
	resourceGroupId, getResourceGroupErr := ic.getDefaultResourceGroupId()
	if getResourceGroupErr != nil {
		cblogger.Error(getResourceGroupErr)
		LoggingError(hiscallInfo, getResourceGroupErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Upgrade Cluster. err = %s", getResourceGroupErr)
	}

	fullClusterIID, getClusterIIDErr := ic.getClusterIID(clusterIID)
	if getClusterIIDErr != nil {
		cblogger.Error(getClusterIIDErr)
		LoggingError(hiscallInfo, getClusterIIDErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Upgrade Cluster. err = %s", getClusterIIDErr)
	}

	prevIrsClsuter, getIrsClusterErr := ic.GetCluster(fullClusterIID)
	if getIrsClusterErr != nil {
		cblogger.Error(getIrsClusterErr)
		LoggingError(hiscallInfo, getIrsClusterErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Upgrade Cluster. err = %s", getIrsClusterErr)
	}
	// a cluster whose last upgrade failed is reported Inactive, and can be upgraded again
	if prevIrsClsuter.Status != irs.ClusterActive && !hasMasterUpgradeFailedTag(prevIrsClsuter.TagList) {
		clusterStatusErr := fmt.Errorf("failed to Upgrade Cluster. err = Cannot upgrade cluster in %s status", prevIrsClsuter.Status)
		cblogger.Error(clusterStatusErr)
		LoggingError(hiscallInfo, clusterStatusErr)
		return irs.ClusterInfo{}, clusterStatusErr
	}

	rawCluster, _, getClusterErr := ic.ClusterService.VpcGetClusterWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetClusterOptions{
		Cluster:            core.StringPtr(fullClusterIID.SystemId),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		ShowResources:      core.StringPtr("true"),
	})
	if getClusterErr != nil {
		cblogger.Error(getClusterErr)
		LoggingError(hiscallInfo, getClusterErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Upgrade Cluster. err = %s", getClusterErr)
	}

	if rawCluster == nil || len(*rawCluster) == 0 {
		cblogger.Error("No cluster found for upgrade")
		LoggingError(hiscallInfo, errors.New("no cluster found for upgrade"))
		return irs.ClusterInfo{}, errors.New("failed to Upgrade Cluster: cluster not found")
	}

	targetCluster := (*rawCluster)[0]

	// uninstall autoscaler addon
	uninstallErr := ic.uninstallAutoScalerAddon(fullClusterIID.SystemId, targetCluster.Crn, resourceGroupId)
	if uninstallErr != nil {
		cblogger.Error(uninstallErr)
		LoggingError(hiscallInfo, uninstallErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Upgrade Cluster. err = %s", uninstallErr)
	}

	// upgrade master, unless it is already at the new version (a retry after the workers failed)
	upgradeMaster := !isIbmMasterAtVersion(targetCluster.MasterKubeVersion, newVersion)
	if upgradeMaster {
		_, updateErr := ic.ClusterService.V2UpdateMasterWithContext(ic.Ctx, &kubernetesserviceapiv1.V2UpdateMasterOptions{
			Cluster:            core.StringPtr(fullClusterIID.SystemId),
			Force:              core.BoolPtr(false),
			Version:            core.StringPtr(newVersion),
			XAuthResourceGroup: core.StringPtr(resourceGroupId),
		})
		if updateErr != nil {
			cblogger.Error(updateErr)
			LoggingError(hiscallInfo, updateErr)
			return irs.ClusterInfo{}, fmt.Errorf("failed to Upgrade Cluster. err = %s", updateErr)
		}
		ic.manageStatusTag(targetCluster.Crn, MasterUpgradeStatus, WAITING)
	} else {
		ic.manageStatusTag(targetCluster.Crn, MasterUpgradeStatus, "")
	}

	// upgrade workers: IBM replaces a worker only after the master is upgraded, which takes longer than
	// this call. A failure is kept in the cluster's status tag, and GetCluster reports it.
	go func() {
		if err := ic.upgradeWorkers(fullClusterIID.SystemId, targetCluster.Crn, resourceGroupId, newVersion, upgradeMaster); err != nil {
			cblogger.Errorf("failed to upgrade the workers of cluster %s to %s: %v", fullClusterIID.SystemId, newVersion, err)
			ic.manageStatusTag(targetCluster.Crn, MasterUpgradeStatus, FAILED)
		}
	}()

	// reinstall new autoscaler
	prevIrsClsuter.Version = newVersion
	autoScalerErr := ic.installAutoScalerAddon(prevIrsClsuter, fullClusterIID.SystemId, targetCluster.Crn, resourceGroupId, true)
	if autoScalerErr != nil {
		cblogger.Error(autoScalerErr)
		LoggingError(hiscallInfo, autoScalerErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Upgrade Cluster. err = %s", autoScalerErr)
	}

	// get cluster info
	irsCluster, getIrsClusterErr := ic.GetCluster(clusterIID)
	if getIrsClusterErr != nil {
		cblogger.Error(getIrsClusterErr)
		LoggingError(hiscallInfo, getIrsClusterErr)
		return irs.ClusterInfo{}, fmt.Errorf("failed to Upgrade Cluster. err = %s", getIrsClusterErr)
	}

	LoggingInfo(hiscallInfo, start)

	return irsCluster, nil
}

func (ic *IbmClusterHandler) applyAutoScalerOptions(clusterReqInfo irs.ClusterInfo, clusterId string, resourceGroupId string) error {
	kubeConfigStr, getKubeConfigErr := ic.getKubeConfig(clusterId, resourceGroupId)
	if getKubeConfigErr != nil {
		return getKubeConfigErr
	}
	patchConfigMapErr := ic.updateAutoScalerConfigMap(kubeConfigStr, clusterReqInfo.NodeGroupList)
	if patchConfigMapErr != nil {
		return patchConfigMapErr
	}

	return nil
}

const (
	applyAutoScalerOptionsRetry    = 30
	applyAutoScalerOptionsInterval = 30 * time.Second
	autoscalerHealthPollsPerMinute = 6
)

// applyAutoScalerOptionsWithRetry writes the node groups' autoscaling options to the autoscaler
// config map, retrying while the map does not exist yet or the write fails. If it never succeeds,
// it logs the error: the options can still be set with ChangeNodeGroupScaling.
func (ic *IbmClusterHandler) applyAutoScalerOptionsWithRetry(clusterReqInfo irs.ClusterInfo, clusterId string, resourceGroupId string) {
	var err error
	for i := 0; i < applyAutoScalerOptionsRetry; i++ {
		if err = ic.applyAutoScalerOptions(clusterReqInfo, clusterId, resourceGroupId); err == nil {
			cblogger.Infof("applied the node group autoscaling options of cluster %s", clusterId)
			return
		}
		cblogger.Debugf("cannot apply the node group autoscaling options of cluster %s yet: %v", clusterId, err)
		time.Sleep(applyAutoScalerOptionsInterval)
	}
	cblogger.Errorf("failed to apply the node group autoscaling options of cluster %s: %v; use ChangeNodeGroupScaling", clusterId, err)
}

// upgradeWorkers waits until the master is at the new version (if waitMaster is set), then
// replaces every worker with one of the new version.
func (ic *IbmClusterHandler) upgradeWorkers(clusterId string, crn string, resourceGroupId string, newVersion string, waitMaster bool) error {
	if waitMaster {
		if err := ic.waitMasterUpgrade(clusterId, crn, resourceGroupId, newVersion); err != nil {
			return err
		}
	}

	workers, _, err := ic.ClusterService.VpcGetWorkersWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkersOptions{
		Cluster:            core.StringPtr(clusterId),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		ShowDeleted:        core.StringPtr("false"),
	})
	if err != nil {
		return fmt.Errorf("failed to list the workers: %w", err)
	}

	var failures []string
	for _, worker := range workers {
		_, err := ic.ClusterService.VpcReplaceWorkerWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcReplaceWorkerOptions{
			Cluster:            core.StringPtr(clusterId),
			Update:             core.BoolPtr(true),
			WorkerID:           worker.ID,
			XAuthResourceGroup: core.StringPtr(resourceGroupId),
		})
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", core.StringNilMapper(worker.ID), err))
			continue
		}
		cblogger.Infof("requested the replacement of worker %s of cluster %s", core.StringNilMapper(worker.ID), clusterId)
	}
	if len(failures) > 0 {
		return fmt.Errorf("failed to replace workers: %s", strings.Join(failures, "; "))
	}
	return nil
}

// waitMasterUpgrade waits until the master is at the new version, with no upgrade in progress.
func (ic *IbmClusterHandler) waitMasterUpgrade(clusterId string, crn string, resourceGroupId string, newVersion string) error {
	lastVersion := ""
	var lastErr error
	upgradingTagged := false
	for cnt := 0; cnt < UpgradeMasterRetry; cnt++ {
		rawCluster, _, err := ic.ClusterService.VpcGetClusterWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetClusterOptions{
			Cluster:            core.StringPtr(clusterId),
			XAuthResourceGroup: core.StringPtr(resourceGroupId),
			ShowResources:      core.StringPtr("true"),
		})
		switch {
		case err != nil:
			lastErr = err
		case rawCluster == nil || len(*rawCluster) == 0:
			lastErr = errors.New("cluster not found")
		default:
			lastErr = nil
			lastVersion = (*rawCluster)[0].MasterKubeVersion
			// while the master is upgraded, IBM shows its version as "<old> --> <new> (pending)"
			if strings.Contains(lastVersion, "-->") {
				if !upgradingTagged {
					ic.manageStatusTag(crn, MasterUpgradeStatus, UPGRADING)
					upgradingTagged = true
				}
			} else if isIbmMasterAtVersion(lastVersion, newVersion) {
				ic.manageStatusTag(crn, MasterUpgradeStatus, "")
				return nil
			}
		}
		time.Sleep(time.Minute)
	}
	if lastErr != nil {
		return fmt.Errorf("the master did not finish the upgrade in %d minutes: %w", UpgradeMasterRetry, lastErr)
	}
	return fmt.Errorf("the master did not finish the upgrade in %d minutes (version %s)", UpgradeMasterRetry, lastVersion)
}

// isIbmMasterAtVersion reports whether the master version IBM shows (e.g. "1.36.6_1543") is the given
// version, with or without the IBM patch suffix, and no upgrade is in progress.
func isIbmMasterAtVersion(masterVersion string, version string) bool {
	if masterVersion == "" || version == "" || strings.Contains(masterVersion, "-->") {
		return false
	}
	return strings.SplitN(masterVersion, "_", 2)[0] == strings.SplitN(version, "_", 2)[0]
}

// hasMasterUpgradeFailedTag reports whether the cluster tags say that its last upgrade failed.
func hasMasterUpgradeFailedTag(tags []irs.KeyValue) bool {
	for _, tag := range tags {
		if strings.EqualFold(tag.Key+":", MasterUpgradeStatus) && strings.EqualFold(tag.Value, FAILED) {
			return true
		}
	}
	return false
}

func (ic *IbmClusterHandler) manageStatusTag(crn string, tag string, status string) {
	var deleteTargets *[]string
	switch tag {
	case AutoScalerStatus:
		deleteTargets = &autoSaclerStates
	case SecurityGroupStatus:
		deleteTargets = &securityGroupStates
	case MasterUpgradeStatus:
		deleteTargets = &masterUpgradeStates
	default:
	}

	if deleteTargets != nil && len(*deleteTargets) != 0 {
		ic.TaggingService.DetachTag(&globaltaggingv1.DetachTagOptions{
			Resources: []globaltaggingv1.Resource{{
				ResourceID: core.StringPtr(crn),
			}},
			TagNames: *deleteTargets,
			TagType:  core.StringPtr("user"),
		})
	}

	if status != "" {
		ic.TaggingService.AttachTag(&globaltaggingv1.AttachTagOptions{
			Resources: []globaltaggingv1.Resource{{
				ResourceID: core.StringPtr(crn),
			}},
			TagName: core.StringPtr(fmt.Sprintf("%s%s", tag, status)),
			TagType: core.StringPtr("user"),
		})
	}
}

func (ic *IbmClusterHandler) checkIfClusterIsSupported(versionRange string, clusterK8sVersion string) bool {
	clusterVersion, err := version.NewVersion(clusterK8sVersion)
	if err != nil {
		return false
	}

	minVersion, err := version.NewVersion(strings.Split(strings.Split(versionRange, " ")[0], ">=")[1])
	if err != nil {
		return false
	}

	maxVersion, err := version.NewVersion(strings.Split(strings.Split(versionRange, " ")[1], "<")[1])
	if err != nil {
		return false
	}

	return clusterVersion.GreaterThanOrEqual(minVersion) && clusterVersion.LessThan(maxVersion)
}

func (ic *IbmClusterHandler) createRemainingWorkerPools(clusterReqInfo irs.ClusterInfo, vpcInfo irs.VPCInfo, subnetInfo irs.SubnetInfo, rawCluster kubernetesserviceapiv1.GetClusterDetailResponse, resourceGroupId string) {
	for i := 1; i < len(clusterReqInfo.NodeGroupList); i++ {
		workerPool := ic.getWorkerPoolFromNodeGroupInfo(clusterReqInfo.NodeGroupList[i], vpcInfo.IId.SystemId, subnetInfo.IId.SystemId)
		_, _, createWorkerPoolErr := ic.ClusterService.VpcCreateWorkerPoolWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcCreateWorkerPoolOptions{
			Cluster:     core.StringPtr(rawCluster.Id),
			Flavor:      workerPool.Flavor,
			Isolation:   workerPool.Isolation,
			Name:        workerPool.Name,
			VpcID:       workerPool.VpcID,
			WorkerCount: workerPool.WorkerCount,
			Zones: []kubernetesserviceapiv1.Zone{{
				ID:       core.StringPtr(ic.Region.Zone),
				SubnetID: core.StringPtr(subnetInfo.IId.SystemId),
			}},
			Authorization:      core.StringPtr(ic.CredentialInfo.AuthToken),
			XAuthResourceGroup: core.StringPtr(resourceGroupId),
			Headers:            nil,
		})
		if createWorkerPoolErr != nil {
			cblogger.Error(createWorkerPoolErr)
			ic.DeleteCluster(clusterReqInfo.IId)
		}
	}
}

func (ic *IbmClusterHandler) getAddonInfo(clusterId string, resourceGroupId string) (irs.AddonsInfo, error) {
	rawClusterAddons, _, getClusterAddonsErr := ic.ClusterService.GetClusterAddonsWithContext(ic.Ctx, &kubernetesserviceapiv1.GetClusterAddonsOptions{
		IdOrName:           core.StringPtr(clusterId),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
	})
	if getClusterAddonsErr != nil {
		return irs.AddonsInfo{}, getClusterAddonsErr
	}

	var keyValues []irs.KeyValue
	for _, clusterAddon := range rawClusterAddons {
		addonJsonValue, marshalErr := json.Marshal(clusterAddon)
		if marshalErr != nil {
			cblogger.Error(marshalErr)
		}
		keyValues = append(keyValues, irs.KeyValue{
			Key:   ibmStringValue(clusterAddon.Name),
			Value: string(addonJsonValue),
		})
	}
	clusterAddons := irs.AddonsInfo{KeyValueList: keyValues}

	// ## Don't use StructToKeyValueList() for AddonsInfo,
	// ## because Addons key-value has specific structure and it is used in installAutoScalerAddon()
	// var addons []irs.KeyValue
	// for _, addon := range rawClusterAddons {
	// 	keyValues := irs.StructToKeyValueList(addon)
	// 	addons = append(addons, keyValues...)
	// }

	// clusterAddons := irs.AddonsInfo{
	// 	KeyValueList: addons,
	// }

	return clusterAddons, nil
}

func (ic *IbmClusterHandler) getAutoScalerConfigMap(kubeConfigStr string) (*v1.ConfigMap, error) {
	k8sClient, getK8sClientErr := ic.ClusterService.GetKubernetesClient(kubeConfigStr)
	if getK8sClientErr != nil {
		return nil, getK8sClientErr
	}

	configMap, getConfigMapErr := k8sClient.CoreV1().ConfigMaps(ConfigMapNamespace).Get(context.Background(), AutoscalerConfigMap, metav1.GetOptions{})
	if getConfigMapErr != nil {
		return nil, getConfigMapErr
	}

	return configMap, nil
}

// holdActiveUntilAutoscalerReady keeps an Active cluster Creating while its cluster-autoscaler addon
// is installed or being installed but the addon's config map (iks-ca-configmap) does not exist yet.
// IKS reports the cluster as normal before the addon has created the config map, and node group
// operations that use autoscaling (e.g. AddNodeGroup with OnAutoScaling=true) fail until it exists.
// A cluster without the addon is not held, since the config map would never appear for it.
func holdActiveUntilAutoscalerReady(status irs.ClusterStatus, autoscalerExpected bool, configMapMissing bool) irs.ClusterStatus {
	if status == irs.ClusterActive && autoscalerExpected && configMapMissing {
		return irs.ClusterCreating
	}
	return status
}

// autoscalerInstallPending reports whether the autoscaler status tag says that Spider is still
// installing the addon (WAITING until the addon can be enabled, DEPLOYING or UPGRADE-DEPLOYING until
// it is healthy).
func autoscalerInstallPending(statusTag string) bool {
	return compareTag(statusTag, AutoScalerStatus, WAITING) ||
		compareTag(statusTag, AutoScalerStatus, DEPLOYING) ||
		compareTag(statusTag, AutoScalerStatus, UPGRADE_DEPLOYING)
}

// autoscalerStatusTag returns the autoscaler status tag attached to the cluster (e.g.
// "CB-SPIDER-PMKS-AUTOSCALER-STATUS:WAITING"), or "" if there is none or it cannot be read. It reads
// the tags from the Global Tagging API, which shows a tag at once, unlike Global Search.
func (ic *IbmClusterHandler) autoscalerStatusTag(crn string) string {
	if crn == "" || ic.TaggingService == nil {
		return ""
	}
	rawTags, _, err := ic.TaggingService.ListTagsWithContext(ic.Ctx, &globaltaggingv1.ListTagsOptions{
		TagType:    core.StringPtr("user"),
		Providers:  []string{"ghost"},
		AttachedTo: core.StringPtr(crn),
	})
	if err != nil {
		cblogger.Warnf("failed to read the autoscaler status tag of cluster %s: %v", crn, err)
		return ""
	}
	if rawTags == nil {
		return ""
	}
	for _, tag := range rawTags.Items {
		if tag.Name != nil && isTagStatusOf(*tag.Name, AutoScalerStatus) {
			return *tag.Name
		}
	}
	return ""
}

// autoscalerCreatePending reports whether a new cluster's autoscaler is still being installed by
// CreateCluster: its status tag is WAITING or DEPLOYING and the addon is not healthy yet. The node
// group autoscaling options requested at creation are written only after the addon is healthy, so
// the cluster is reported Creating until then. An upgrade (UPGRADE-DEPLOYING) does not count. The
// addon health check keeps a stale tag (e.g. after a server restart) from holding the cluster forever.
func autoscalerCreatePending(statusTag string, addonHealthy bool) bool {
	if addonHealthy {
		return false
	}
	return compareTag(statusTag, AutoScalerStatus, WAITING) || compareTag(statusTag, AutoScalerStatus, DEPLOYING)
}

// autoscalerAddonHealthy reports whether the cluster-autoscaler addon is listed and healthy.
func autoscalerAddonHealthy(addons irs.AddonsInfo) bool {
	for _, addon := range addons.KeyValueList {
		if addon.Key == AutoscalerAddon && strings.Contains(addon.Value, "\"healthState\":\"normal\"") {
			return true
		}
	}
	return false
}

// hasClusterAddon reports whether the cluster's addon list has the named addon.
func hasClusterAddon(addons irs.AddonsInfo, name string) bool {
	for _, addon := range addons.KeyValueList {
		if addon.Key == name {
			return true
		}
	}
	return false
}

func (ic *IbmClusterHandler) getClusterFinalStatus(clusterStatus irs.ClusterStatus, autoSaclerStatus string, securityGroupStatus string) irs.ClusterStatus {
	if compareTag(autoSaclerStatus, AutoScalerStatus, FAILED) || compareTag(securityGroupStatus, SecurityGroupStatus, FAILED) {
		return irs.ClusterInactive
	}
	if compareTag(autoSaclerStatus, AutoScalerStatus, WAITING) ||
		compareTag(autoSaclerStatus, AutoScalerStatus, DEPLOYING) ||
		compareTag(securityGroupStatus, SecurityGroupStatus, INITIALIZING) {
		return irs.ClusterCreating
	}
	if compareTag(autoSaclerStatus, AutoScalerStatus, UPGRADE_DEPLOYING) {
		return irs.ClusterUpdating
	}
	return clusterStatus
}

func (ic *IbmClusterHandler) getClusterIID(clusterIID irs.IID) (irs.IID, error) {
	if clusterIID.NameId == "" && clusterIID.SystemId == "" {
		return irs.IID{}, errors.New("failed to Get Cluster IID")
	}

	resourceGroupId, getResourceGroupIdErr := ic.getDefaultResourceGroupId()
	if getResourceGroupIdErr != nil {
		return irs.IID{}, fmt.Errorf("failed to Get Cluster IID. err = %s", getResourceGroupIdErr)
	}

	var cluster string
	if clusterIID.SystemId != "" {
		cluster = clusterIID.SystemId
	} else {
		cluster = clusterIID.NameId
	}
	rawClusters, _, getClustersErr := ic.ClusterService.VpcGetClusterWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetClusterOptions{
		Cluster:            core.StringPtr(cluster),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		ShowResources:      core.StringPtr("false"),
	})
	if getClustersErr != nil {
		return irs.IID{}, fmt.Errorf("failed to Get Cluster IID. err = %s", getClustersErr)
	}

	if rawClusters == nil || len(*rawClusters) == 0 {
		return irs.IID{}, errors.New("failed to Get Cluster IID: cluster not found")
	}

	return irs.IID{
		NameId:   (*rawClusters)[0].Name,
		SystemId: (*rawClusters)[0].Id,
	}, nil
}

// IKS cluster states that the delete flow depends on.
// https://cloud.ibm.com/docs/containers?topic=containers-cluster-states-reference
const (
	clusterStateAborted      = "aborted"       // deletion requested before the master was deployed
	clusterStateDeleting     = "deleting"      // master and workers are being deleted
	clusterStateDeleted      = "deleted"       // deleted, but not yet removed from the dashboard
	clusterStateDeleteFailed = "delete_failed" // the deletion failed; the cluster stays as it is
)

func (ic *IbmClusterHandler) getClusterStatusFromString(clusterStatus string) irs.ClusterStatus {
	switch strings.ToLower(clusterStatus) {
	// "deployed": the master is deployed and the workers are still being provisioned (observed
	// between "deploying" and "pending" while a cluster is created)
	case "requested", "deploying", "deployed", "pending":
		return irs.ClusterCreating
	case "normal":
		return irs.ClusterActive
	case "updating":
		return irs.ClusterUpdating
	case clusterStateAborted, clusterStateDeleting, clusterStateDeleted:
		return irs.ClusterDeleting
	case clusterStateDeleteFailed:
		return irs.ClusterInactive
	default:
		return irs.ClusterInactive
	}
}

// isClusterBeingDeleted reports whether the cluster is on its way out, so that its
// dependent resources (worker pools, addons, VPE, kubeconfig) may already be gone.
func isClusterBeingDeleted(state string) bool {
	switch strings.ToLower(state) {
	case clusterStateAborted, clusterStateDeleting, clusterStateDeleted:
		return true
	}
	return false
}

func (ic *IbmClusterHandler) getDefaultResourceGroupId() (string, error) {
	if defaultResourceGroupId == "" {
		var err error

		// create resource controller
		resourceManagerManagerOptions := &resourcemanagerv2.ResourceManagerV2Options{
			Authenticator: &core.IamAuthenticator{
				ApiKey: ic.CredentialInfo.ApiKey,
			},
		}
		resourceManagerService, err := resourcemanagerv2.NewResourceManagerV2UsingExternalConfig(resourceManagerManagerOptions)
		if err != nil {
			return "", err
		}
		SetIbmHTTPTimeout(resourceManagerService.Service)

		lookupCtx, cancel := context.WithTimeout(ic.Ctx, IBM_RESOURCE_GROUP_LOOKUP_TIMEOUT)
		defer cancel()
		options := &resourcemanagerv2.ListResourceGroupsOptions{Default: core.BoolPtr(true)}
		resourceGroups, _, listResourceGroupsErr := resourceManagerService.ListResourceGroupsWithContext(lookupCtx, options)
		retryInterval := IBM_RESOURCE_GROUP_RETRY_INTERVAL
		for attempt := 1; listResourceGroupsErr != nil && attempt < IBM_RESOURCE_GROUP_MAX_ATTEMPTS; attempt++ {
			if err := lookupCtx.Err(); err != nil {
				return "", fmt.Errorf("default resource group lookup cancelled: %w", err)
			}
			var networkErr net.Error
			if !errors.As(listResourceGroupsErr, &networkErr) || (!networkErr.Timeout() && !networkErr.Temporary()) {
				break
			}
			cblogger.Warnf("default resource group lookup attempt %d/%d failed with a transient network error; retrying", attempt, IBM_RESOURCE_GROUP_MAX_ATTEMPTS)
			timer := time.NewTimer(retryInterval)
			select {
			case <-lookupCtx.Done():
				timer.Stop()
				return "", fmt.Errorf("default resource group lookup cancelled: %w", lookupCtx.Err())
			case <-timer.C:
			}
			resourceGroups, _, listResourceGroupsErr = resourceManagerService.ListResourceGroupsWithContext(lookupCtx, options)
			retryInterval *= 2
		}
		if listResourceGroupsErr != nil {
			return "", fmt.Errorf("failed to list default resource groups: %w", listResourceGroupsErr)
		}

		for _, resourceGroup := range resourceGroups.Resources {
			if strings.EqualFold(*resourceGroup.Name, DefaultResourceGroup) {
				defaultResourceGroupId = *resourceGroup.ID
				return defaultResourceGroupId, nil
			}
		}

		return "", errors.New("failed to get default resource group")
	}

	return defaultResourceGroupId, nil
}

func (ic *IbmClusterHandler) getKubeConfig(clusterId string, resourceGroupId string) (string, error) {
	kubeConfig, getKubeConfigErr := ic.ClusterService.GetKubeconfigWithContext(ic.Ctx, &kubernetesserviceapiv1.GetKubeconfigOptions{
		Authorization:      core.StringPtr(ic.CredentialInfo.ApiKey),
		Cluster:            core.StringPtr(clusterId),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		Format:             core.StringPtr("yaml"),
		Admin:              core.BoolPtr(true),
		Network:            core.BoolPtr(false),
	})
	if getKubeConfigErr != nil {
		return "", getKubeConfigErr
	} else {
		resultStr, ok := kubeConfig.Result.([]byte)
		if !ok {
			return "", errors.New("failed to Get Kube Config String")
		} else {
			return string(resultStr), nil
		}
	}
}

func (ic *IbmClusterHandler) getNodeGroupStatusFromString(nodeGroupStatus string) irs.NodeGroupStatus {
	// IBM Node Group does not have Creating or Updating status
	// While creating a Node Group, its status is indicated as Active
	// While updating Node Group such as autoscale configuration, its status is indicated as Active
	switch strings.ToLower(nodeGroupStatus) {
	case "active":
		return irs.NodeGroupActive
	case "deleting":
		return irs.NodeGroupDeleting
	default:
		return irs.NodeGroupInactive
	}
}

func (ic *IbmClusterHandler) getWorkerPoolFromNodeGroupInfo(nodeGroupInfo irs.NodeGroupInfo, vpcId string, subnetId string) kubernetesserviceapiv1.VPCCreateClusterWorkerPool {
	convertedSpecName := convertSpecNameForK8sAPI(nodeGroupInfo.VMSpecName)

	return kubernetesserviceapiv1.VPCCreateClusterWorkerPool{
		Name:        core.StringPtr(nodeGroupInfo.IId.NameId),
		Flavor:      core.StringPtr(convertedSpecName),
		Isolation:   core.StringPtr("public"),
		VpcID:       core.StringPtr(vpcId),
		WorkerCount: core.Int64Ptr(int64(nodeGroupInfo.DesiredNodeSize)),
		Zones: []kubernetesserviceapiv1.VPCCreateClusterWorkerPoolZone{{
			ID:       core.StringPtr(ic.Region.Zone),
			SubnetID: core.StringPtr(subnetId),
		}},
	}
}

func (ic *IbmClusterHandler) installAutoScalerAddon(clusterReqInfo irs.ClusterInfo, clusterId string, clusterCrn string, resourceGroupId string, isUpdating bool) error {
	// check exists
	addonsInfo, _ := ic.getAddonInfo(clusterId, resourceGroupId)
	for _, addon := range addonsInfo.KeyValueList {
		if addon.Key == AutoscalerAddon && strings.Contains(addon.Value, "\"healthState\":\"normal\"") {
			ic.manageStatusTag(clusterCrn, AutoScalerStatus, ACTIVE)
			return nil
		}
	}

	// start install addon
	availableAddons, _, getAvailAddonsErr := ic.ClusterService.GetAddonsWithContext(ic.Ctx, &kubernetesserviceapiv1.GetAddonsOptions{})
	if getAvailAddonsErr != nil {
		return fmt.Errorf("failed to Create Cluster. err = %s", getAvailAddonsErr)
	}
	var availableAutoScalerAddons []kubernetesserviceapiv1.AddonCommon
	for _, availableAddon := range availableAddons {
		if *availableAddon.Name == AutoscalerAddon &&
			ic.checkIfClusterIsSupported(*availableAddon.SupportedKubeRange, clusterReqInfo.Version) {
			availableAutoScalerAddons = append(availableAutoScalerAddons, availableAddon)
		}
	}
	if len(availableAutoScalerAddons) < 1 {
		return fmt.Errorf("failed to install autoscaler addon. err = No available autoscaler addon for this Kubernetes version: %s", clusterReqInfo.Version)
	}

	addons := []kubernetesserviceapiv1.ClusterAddon{{
		Name:    availableAutoScalerAddons[0].Name,
		Version: availableAutoScalerAddons[0].Version,
	}}

	go func() {
		cnt := 0
		enableSuccess := false
		ic.manageStatusTag(clusterCrn, AutoScalerStatus, WAITING)
		for cnt < EnableAutoScalerRetry {
			_, enableAddonDetail, enableAddonErr := ic.ClusterService.ManageClusterAddonsWithContext(ic.Ctx, &kubernetesserviceapiv1.ManageClusterAddonsOptions{
				IdOrName:           core.StringPtr(clusterId),
				Addons:             addons,
				Enable:             core.BoolPtr(true),
				XAuthResourceGroup: core.StringPtr(resourceGroupId),
			})
			if enableAddonErr != nil {
				resultMap, toMapOk := enableAddonDetail.GetResultAsMap()
				if toMapOk {
					descriptionStr, toStrOk := resultMap["description"].(string)
					if toStrOk {
						if !strings.Contains(descriptionStr, "The cluster is not fully deployed, please wait a couple minutes before enabling the add-on.") {
							break
						}
					}
				}
			} else {
				enableSuccess = true
				break
			}
			time.Sleep(time.Minute)
			cnt++
		}
		if !enableSuccess {
			ic.manageStatusTag(clusterCrn, AutoScalerStatus, FAILED)
		} else {
			if isUpdating {
				ic.manageStatusTag(clusterCrn, AutoScalerStatus, UPGRADE_DEPLOYING)
			} else {
				ic.manageStatusTag(clusterCrn, AutoScalerStatus, DEPLOYING)
			}

			go func() {
				// poll often: the cluster is reported Active once the addon is healthy, so the
				// options should be written soon after that
				for cnt = 0; cnt < EnableAutoScalerRetry*autoscalerHealthPollsPerMinute; cnt++ {
					addonsInfo, _ := ic.getAddonInfo(clusterId, resourceGroupId)
					if autoscalerAddonHealthy(addonsInfo) {
						// The addon creates its config map some time after it turns healthy, and the
						// options can be written only once the map exists. Retry until they are, and mark
						// the autoscaler ACTIVE only afterwards.
						ic.applyAutoScalerOptionsWithRetry(clusterReqInfo, clusterId, resourceGroupId)
						ic.manageStatusTag(clusterCrn, AutoScalerStatus, ACTIVE)
						return
					}
					time.Sleep(time.Minute / autoscalerHealthPollsPerMinute)
				}
				ic.manageStatusTag(clusterCrn, AutoScalerStatus, FAILED)
				if !isUpdating {
					ic.DeleteCluster(clusterReqInfo.IId)
				}
			}()
		}
	}()

	return nil
}

func (ic *IbmClusterHandler) setClusterInfo(rawCluster kubernetesserviceapiv1.GetClusterDetailResponse) (irs.ClusterInfo, error) {
	// While the cluster is being deleted, its worker pools, addons and VPE disappear one by
	// one. Looking them up would only cost API calls on every delete poll, and a lookup error
	// would end the delete wait too early ("not found") or fail it. Return what the cluster
	// record itself holds.
	if isClusterBeingDeleted(rawCluster.State) {
		return ic.setDeletingClusterInfo(rawCluster), nil
	}

	resourceGroupId, getResourceGroupErr := ic.getDefaultResourceGroupId()
	if getResourceGroupErr != nil {
		return irs.ClusterInfo{}, fmt.Errorf("failed to get the default resource group: %w", getResourceGroupErr)
	}

	// Get VPC Infos
	if len(rawCluster.Vpcs) < 1 {
		return irs.ClusterInfo{}, fmt.Errorf("the cluster %s has no VPC", rawCluster.Id)
	}
	vpcIID := irs.IID{
		NameId:   "",
		SystemId: rawCluster.Vpcs[0],
	}
	vpcInfo, getVPCErr := GetRawVPC(vpcIID, ic.VpcService, ic.Ctx)
	if getVPCErr != nil {
		return irs.ClusterInfo{}, fmt.Errorf("failed to get the VPC %s of cluster %s: %w", vpcIID.SystemId, rawCluster.Id, getVPCErr)
	}
	vpcIID.NameId = *vpcInfo.Name

	// Get Addon Infos
	clusterAddons, getAddonErr := ic.getAddonInfo(rawCluster.Id, resourceGroupId)
	if getAddonErr != nil {
		return irs.ClusterInfo{}, fmt.Errorf("failed to get the addons of cluster %s: %w", rawCluster.Id, getAddonErr)
	}

	// Get Worker pool Infos
	getWorkerPoolsResult, _, getWorkerPoolErr := ic.ClusterService.VpcGetWorkerPoolsWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkerPoolsOptions{
		Cluster:            core.StringPtr(rawCluster.Id),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
	})
	if getWorkerPoolErr != nil {
		return irs.ClusterInfo{}, fmt.Errorf("failed to get the worker pools of cluster %s: %w", rawCluster.Id, getWorkerPoolErr)
	}

	var nodeGroupList []irs.NodeGroupInfo
	for _, element := range *getWorkerPoolsResult {
		// Get Workers in pool
		getWorkersResult, getWorkersRes, getWorkersErr := ic.ClusterService.VpcGetWorkersWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkersOptions{
			Cluster:            core.StringPtr(rawCluster.Id),
			XAuthResourceGroup: core.StringPtr(resourceGroupId),
			ShowDeleted:        core.StringPtr("false"),
			Pool:               core.StringPtr(element.Id),
		})
		if getWorkersErr != nil && isIbmHTTPNotFound(getWorkersRes) {
			// The worker pool was removed after the pool list: leave it out.
			cblogger.Infof("worker pool %s of cluster %s is gone, so it is left out: %v", element.Id, rawCluster.Id, getWorkersErr)
			continue
		}
		if getWorkersErr != nil {
			return irs.ClusterInfo{}, fmt.Errorf("failed to get the workers of pool %s in cluster %s: %w", element.Id, rawCluster.Id, getWorkersErr)
		}

		var nodesIID []irs.IID
		for _, worker := range getWorkersResult {
			nodesIID = append(nodesIID, irs.IID{
				NameId:   RetrieveUnableErr,
				SystemId: *worker.ID,
			})
		}

		ng := irs.NodeGroupInfo{
			IId: irs.IID{
				NameId:   element.PoolName,
				SystemId: element.Id,
			},
			ImageIID: irs.IID{
				NameId:   RetrieveUnableErr,
				SystemId: RetrieveUnableErr,
			},
			VMSpecName:   element.Flavor,
			RootDiskType: RetrieveUnableErr,
			RootDiskSize: RetrieveUnableErr,
			KeyPairIID: irs.IID{
				NameId:   RetrieveUnableErr,
				SystemId: RetrieveUnableErr,
			},
			OnAutoScaling:   false,
			DesiredNodeSize: getIBMWorkerPoolSize(element),
			MinNodeSize:     0,
			MaxNodeSize:     0,
			Status:          ic.getNodeGroupStatusFromString(element.Lifecycle.DesiredState),
			Nodes:           nodesIID,
			KeyValueList:    nil,
		}
		ng.KeyValueList = irs.StructToKeyValueList(ng)
		nodeGroupList = append(nodeGroupList, ng)
	}

	// Get Network.Subnet Info
	endpointGateways, getRawVpeListErr := getAllEndpointGateways(ic.VpcService, resourceGroupId)
	if getRawVpeListErr != nil {
		return irs.ClusterInfo{}, fmt.Errorf("failed to get the endpoint gateways of cluster %s: %w", rawCluster.Id, getRawVpeListErr)
	}

	var target vpcv1.EndpointGateway
	for _, rawVpe := range endpointGateways {
		if *rawVpe.Name == fmt.Sprintf("iks-%s", rawCluster.Id) {
			target = rawVpe
		}
	}

	var subnetIIDs []irs.IID
	for _, ip := range target.Ips {
		if strings.Contains(ibmStringValue(ip.Name), rawCluster.Id) {
			subnetId := ibmSubnetIDFromReservedIPHref(ibmStringValue(ip.Href))
			if subnetId == "" {
				continue
			}
			rawSubnet, _, getRawSubnetErr := ic.VpcService.GetSubnet(&vpcv1.GetSubnetOptions{
				ID: core.StringPtr(subnetId),
			})
			if getRawSubnetErr == nil {
				subnetIIDs = append(subnetIIDs, irs.IID{
					NameId:   *rawSubnet.Name,
					SystemId: *rawSubnet.ID,
				})
			}
		}
	}

	// Get Security Group
	sgHandler := IbmSecurityHandler{
		CredentialInfo: ic.CredentialInfo,
		Region:         ic.Region,
		VpcService:     ic.VpcService,
		Ctx:            ic.Ctx,
		SearchService:  ic.SearchService,
	}
	// kube-{clusterID} is created by IBM IKS asynchronously after cluster provisioning starts.
	// It may not exist yet when GetCluster is called immediately after CreateCluster, so treat
	// "not found" as a non-fatal condition and return an empty list rather than failing.
	var securityGroups []irs.IID
	sgInfo, sgInfoErr := sgHandler.GetSecurity(irs.IID{NameId: fmt.Sprintf("kube-%s", rawCluster.Id)})
	// Failed sub-resource lookups: reported in the LookupError entry instead of leaving fields silently empty.
	var lookupErrs []string
	if sgInfoErr != nil {
		cblogger.Warnf("Worker SG kube-%s not yet available (cluster may still be provisioning): %v", rawCluster.Id, sgInfoErr)
		if !isIbmNotFoundError(sgInfoErr) {
			lookupErrs = append(lookupErrs, fmt.Sprintf("failed to get the worker security group kube-%s: %v", rawCluster.Id, sgInfoErr))
		}
	} else {
		securityGroups = []irs.IID{sgInfo.IId}
	}

	// Convert Created Time
	createdTime, _ := strfmt.ParseDateTime(rawCluster.CreatedDate)

	// Determine Endpoint
	var serviceEndpoint string
	if rawCluster.ServiceEndpoints.PublicServiceEndpointEnabled {
		serviceEndpoint = rawCluster.ServiceEndpoints.PublicServiceEndpointURL
	} else {
		serviceEndpoint = rawCluster.ServiceEndpoints.PrivateServiceEndpointURL
	}

	// Get KubeConfig
	kubeConfigStr, getKubeConfigStrErr := ic.getKubeConfig(rawCluster.Id, resourceGroupId)
	autoscalerConfigMapMissing := false
	if getKubeConfigStrErr == nil {
		// Get Autoscaling Info
		configMap, getAutoScalerConfigMapErr := ic.getAutoScalerConfigMap(kubeConfigStr)
		if getAutoScalerConfigMapErr != nil {
			cblogger.Info("iks-ca-configmap is not yet available. The cluster may still be provisioning or initializing. Error: ", getAutoScalerConfigMapErr)
			// only a real NotFound counts: a transient API error says nothing about the config map
			autoscalerConfigMapMissing = apierrors.IsNotFound(getAutoScalerConfigMapErr)
		}

		if configMap != nil {
			if err := applyIBMNodeGroupScalingInfo(nodeGroupList, configMap.Data[AutoscalerConfigMapOptionProperty]); err != nil {
				cblogger.Warnf("Autoscaling information is unavailable: %v", err)
			}
		}
	} else {
		cblogger.Info("Kubeconfig is not yet available. The cluster may still be provisioning or initializing. Error: ", getKubeConfigStrErr)
	}

	// get cluster status
	clusterStatus := ic.getClusterStatusFromString(rawCluster.State)
	autoscalerExpected := false
	addonHealthy := autoscalerAddonHealthy(clusterAddons)
	if clusterStatus == irs.ClusterActive && (autoscalerConfigMapMissing || !addonHealthy) {
		// the addon is enabled asynchronously after CreateCluster returns (see installAutoScalerAddon),
		// so right after the cluster becomes normal it may not be listed yet: its status tag tells
		// that Spider is still installing it
		statusTag := ic.autoscalerStatusTag(rawCluster.Crn)
		if autoscalerCreatePending(statusTag, addonHealthy) {
			cblogger.Infof("cluster %s is %s on IBM, but its autoscaler is still being installed (%s); reporting %s", rawCluster.Name, rawCluster.State, statusTag, irs.ClusterCreating)
			clusterStatus = irs.ClusterCreating
		} else if autoscalerConfigMapMissing {
			autoscalerExpected = hasClusterAddon(clusterAddons, AutoscalerAddon) || autoscalerInstallPending(statusTag)
		}
	}
	if held := holdActiveUntilAutoscalerReady(clusterStatus, autoscalerExpected, autoscalerConfigMapMissing); held != clusterStatus {
		cblogger.Infof("cluster %s is %s on IBM, but its autoscaler config map %s does not exist yet; reporting %s", rawCluster.Name, rawCluster.State, AutoscalerConfigMap, held)
		clusterStatus = held
	}
	/*
	   rawTags, _, getTagsErr := ic.TaggingService.ListTagsWithContext(ic.Ctx, &globaltaggingv1.ListTagsOptions{
	                   TagType:    core.StringPtr("user"),
	                   Providers:  []string{"ghost"},
	                   AttachedTo: core.StringPtr(rawCluster.Crn),
	   })
	   if getTagsErr != nil {
	                   clusterStatus = irs.ClusterInactive
	   }

	                   autoScalerStatus := fmt.Sprintf("%s%s", AutoScalerStatus, FAILED)
	                   if rawTags != nil {
	                                   for _, tag := range rawTags.Items {
	                                                   if isTagStatusOf(*tag.Name, AutoScalerStatus) {
	                                                                   autoScalerStatus = *tag.Name
	                                                                   break
	                                                   }
	                                   }
	                   }

	                   securityGroupStatus := fmt.Sprintf("%s%s", SecurityGroupStatus, FAILED)
	                   if rawTags != nil {
	                                   for _, tag := range rawTags.Items {
	                                                   if isTagStatusOf(*tag.Name, SecurityGroupStatus) {
	                                                                   securityGroupStatus = *tag.Name
	                                                                   break
	                                                   }
	                                   }
	                   }
	                   clusterStatus = ic.getClusterFinalStatus(clusterStatus, autoScalerStatus, securityGroupStatus)
	*/
	tagHandler := IbmTagHandler{
		Region:         ic.Region,
		CredentialInfo: ic.CredentialInfo,
		VpcService:     ic.VpcService,
		ClusterService: ic.ClusterService,
		Ctx:            ic.Ctx,
		SearchService:  ic.SearchService,
	}

	tags, err := listTagWithKnownCRN(&tagHandler, irs.CLUSTER, irs.IID{NameId: rawCluster.Name, SystemId: rawCluster.Id}, &rawCluster.Crn) // CRN is in hand: skips re-reading the resource
	if err != nil {
		cblogger.Warn("Failed to get tags of the CLUSTER (" + rawCluster.Name + "). err = " + err.Error())
		lookupErrs = append(lookupErrs, "failed to get the tags: "+err.Error())
	}

	// Build result
	//return irs.ClusterInfo{
	//            IId: irs.IID{
	//                            NameId:   rawCluster.Name,
	//                            SystemId: rawCluster.Id,
	//            },
	//            Version: rawCluster.MasterKubeVersion,
	//            Network: irs.NetworkInfo{
	//                            VpcIID:            vpcIID,
	//                            SubnetIIDs:        subnetIIDs,
	//                            SecurityGroupIIDs: securityGroups,
	//                            KeyValueList:      nil,
	//            },
	//            NodeGroupList: nodeGroupList,
	//            AccessInfo: irs.AccessInfo{
	//                            Endpoint:   serviceEndpoint,
	//                            Kubeconfig: kubeConfigStr,
	//            },
	//            Addons:       clusterAddons,
	//            Status:       clusterStatus,
	//            CreatedTime:  time.Time(createdTime).Local(),
	//            TagList:      tags,
	//            KeyValueList: nil,
	//}, nil

	// UpgradeCluster replaces the workers after it returns: a failure there is reported here
	upgradeFailed := hasMasterUpgradeFailedTag(tags)
	if upgradeFailed && clusterStatus == irs.ClusterActive {
		cblogger.Infof("cluster %s is %s on IBM, but its last upgrade failed; reporting %s", rawCluster.Name, rawCluster.State, irs.ClusterInactive)
		clusterStatus = irs.ClusterInactive
	}

	clusterInfo := irs.ClusterInfo{
		IId: irs.IID{
			NameId:   rawCluster.Name,
			SystemId: rawCluster.Id,
		},
		Version: rawCluster.MasterKubeVersion,
		Network: irs.NetworkInfo{
			VpcIID:            vpcIID,
			SubnetIIDs:        subnetIIDs,
			SecurityGroupIIDs: securityGroups,
			KeyValueList: irs.StructToKeyValueList(irs.NetworkInfo{
				VpcIID:            vpcIID,
				SubnetIIDs:        subnetIIDs,
				SecurityGroupIIDs: securityGroups,
			}),
		},
		NodeGroupList: nodeGroupList,
		AccessInfo: irs.AccessInfo{
			Endpoint:   serviceEndpoint,
			Kubeconfig: kubeConfigStr,
		},
		Addons:       clusterAddons,
		Status:       clusterStatus,
		CreatedTime:  time.Time(createdTime).Local(),
		TagList:      tags,
		KeyValueList: nil,
	}

	clusterInfo.Network.KeyValueList = irs.StructToKeyValueList(clusterInfo.Network)
	clusterInfo.KeyValueList = irs.StructToKeyValueList(clusterInfo)
	for _, msg := range lookupErrs {
		clusterInfo.KeyValueList = appendLookupError(clusterInfo.KeyValueList, clusterLookupErrorKey, msg)
	}
	if upgradeFailed {
		clusterInfo.KeyValueList = append(clusterInfo.KeyValueList, irs.KeyValue{Key: clusterUpgradeErrorKey,
			Value: "the workers were not upgraded after the master upgrade (see the server log); call UpgradeCluster again"})
	}

	return clusterInfo, nil
}

// clusterUpgradeErrorKey is the KeyValueList key that GetCluster sets on a cluster whose last upgrade failed.
const clusterUpgradeErrorKey = "UpgradeError"

// setDeletingClusterInfo builds ClusterInfo from the cluster record alone, without calling
// any other API. It is used while the cluster is being deleted.
func (ic *IbmClusterHandler) setDeletingClusterInfo(rawCluster kubernetesserviceapiv1.GetClusterDetailResponse) irs.ClusterInfo {
	var vpcIID irs.IID
	if len(rawCluster.Vpcs) > 0 {
		vpcIID.SystemId = rawCluster.Vpcs[0]
	}

	var serviceEndpoint string
	if rawCluster.ServiceEndpoints.PublicServiceEndpointEnabled {
		serviceEndpoint = rawCluster.ServiceEndpoints.PublicServiceEndpointURL
	} else {
		serviceEndpoint = rawCluster.ServiceEndpoints.PrivateServiceEndpointURL
	}

	createdTime, _ := strfmt.ParseDateTime(rawCluster.CreatedDate)

	clusterInfo := irs.ClusterInfo{
		IId: irs.IID{
			NameId:   rawCluster.Name,
			SystemId: rawCluster.Id,
		},
		Version: rawCluster.MasterKubeVersion,
		Network: irs.NetworkInfo{
			VpcIID: vpcIID,
		},
		AccessInfo: irs.AccessInfo{
			Endpoint: serviceEndpoint,
		},
		Status:      ic.getClusterStatusFromString(rawCluster.State),
		CreatedTime: time.Time(createdTime).Local(),
	}

	clusterInfo.Network.KeyValueList = irs.StructToKeyValueList(clusterInfo.Network)
	clusterInfo.KeyValueList = irs.StructToKeyValueList(clusterInfo)

	return clusterInfo
}

func (ic *IbmClusterHandler) uninstallAutoScalerAddon(clusterId string, clusterCrn string, resourceGroupId string) error {
	addons := []kubernetesserviceapiv1.ClusterAddon{{
		Name: core.StringPtr(AutoscalerAddon),
	}}
	_, _, disableAddonErr := ic.ClusterService.ManageClusterAddonsWithContext(ic.Ctx, &kubernetesserviceapiv1.ManageClusterAddonsOptions{
		IdOrName:           core.StringPtr(clusterId),
		Addons:             addons,
		Enable:             core.BoolPtr(false),
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
	})
	if disableAddonErr != nil {
		return disableAddonErr
	}

	go func() {
		ic.manageStatusTag(clusterCrn, AutoScalerStatus, UNINSTALLING)

		cnt := 0
		for cnt < DisableAutoScalerRetry {
			autoScalerAddonExists := false
			addonsInfo, _ := ic.getAddonInfo(clusterId, resourceGroupId)
			for _, addon := range addonsInfo.KeyValueList {
				if addon.Key == AutoscalerAddon {
					cnt++
					autoScalerAddonExists = true
					time.Sleep(time.Minute)
					break
				}
			}
			if !autoScalerAddonExists {
				// remove autoscaler tag
				ic.manageStatusTag(clusterCrn, AutoScalerStatus, "")
				break
			}
		}
	}()

	return nil
}

func (ic *IbmClusterHandler) updateAutoScalerConfigMap(kubeConfigStr string, nodeGroupList []irs.NodeGroupInfo) error {
	k8sClient, getK8sClientErr := ic.ClusterService.GetKubernetesClient(kubeConfigStr)
	if getK8sClientErr != nil {
		return getK8sClientErr
	}

	configMap, getConfigMapErr := k8sClient.CoreV1().ConfigMaps(ConfigMapNamespace).Get(context.Background(), AutoscalerConfigMap, metav1.GetOptions{})
	if getConfigMapErr != nil {
		return getConfigMapErr
	}

	workerPoolAutoscalerConfigs := make([]kubernetesserviceapiv1.WorkerPoolAutoscalerConfig, len(nodeGroupList))
	for i, nodeGroup := range nodeGroupList {
		workerPoolAutoscalerConfigs[i].Name = nodeGroup.IId.NameId
		workerPoolAutoscalerConfigs[i].Enabled = nodeGroup.OnAutoScaling
		workerPoolAutoscalerConfigs[i].MaxSize = nodeGroup.MaxNodeSize
		workerPoolAutoscalerConfigs[i].MinSize = nodeGroup.MinNodeSize
	}

	newConfigJsonStr, marshalErr := json.Marshal(workerPoolAutoscalerConfigs)
	if marshalErr != nil {
		return marshalErr
	}
	configMap.Data[AutoscalerConfigMapOptionProperty] = string(newConfigJsonStr)

	_, updateErr := k8sClient.CoreV1().ConfigMaps(ConfigMapNamespace).Update(context.Background(), configMap, metav1.UpdateOptions{})
	if updateErr != nil {
		return updateErr
	}

	return nil
}

func (ic *IbmClusterHandler) validateAndGetSubnetInfo(networkInfo irs.NetworkInfo) (irs.SubnetInfo, error) {
	if len(networkInfo.SubnetIIDs) > 1 {
		return irs.SubnetInfo{}, errors.New("IBM Kubernetes cluster can be created with only 1 subnet per zone")
	}

	vpcHandler := IbmVPCHandler{
		CredentialInfo: ic.CredentialInfo,
		Region:         ic.Region,
		VpcService:     ic.VpcService,
		Ctx:            ic.Ctx,
		SearchService:  ic.SearchService,
	}
	vpcInfo, getVpcErr := vpcHandler.GetVPC(networkInfo.VpcIID)
	if getVpcErr != nil {
		return irs.SubnetInfo{}, getVpcErr
	}

	for _, subnetInfo := range vpcInfo.SubnetInfoList {
		if subnetInfo.IId.NameId == networkInfo.SubnetIIDs[0].NameId ||
			subnetInfo.IId.SystemId == networkInfo.SubnetIIDs[0].SystemId {
			return subnetInfo, nil
		}
	}
	return irs.SubnetInfo{}, fmt.Errorf("cannot use given subnet: %v from VPC: %v", networkInfo.SubnetIIDs[0], vpcInfo.IId)
}

func (ic *IbmClusterHandler) validateAtCreateCluster(clusterInfo irs.ClusterInfo) error {
	if clusterInfo.IId.NameId == "" {
		return errors.New("cluster name is required")
	}
	if clusterInfo.Network.VpcIID.SystemId == "" && clusterInfo.Network.VpcIID.NameId == "" {
		return fmt.Errorf("cannot identify VPC. IID: %s", clusterInfo.Network.VpcIID)
	}
	if len(clusterInfo.Network.SubnetIIDs) < 1 {
		return errors.New("at least one Subnet must be specified")
	}
	if len(clusterInfo.NodeGroupList) < 1 {
		return errors.New("at least one Node Group must be specified")
	}
	// Cancel the default version setting because the setup version will become invalid in the future.
	// if clusterInfo.Version == "" || clusterInfo.Version == "default" {
	// 	clusterInfo.Version = "1.32.9"
	// }
	for i, nodeGroup := range clusterInfo.NodeGroupList {
		if i != 0 && nodeGroup.IId.NameId == "" {
			return fmt.Errorf("node Group name is required for Node Group #%d ", i)
		}
		if err := validateIBMNodeGroupScaling(nodeGroup); err != nil {
			return err
		}
		if nodeGroup.DesiredNodeSize < 1 {
			return fmt.Errorf("DesiredNodeSize of Node Group: %s cannot be smaller than 1", nodeGroup.IId)
		}
		if nodeGroup.VMSpecName == "" {
			return errors.New("VM Spec Name is required")
		}
	}

	return nil
}

func (ic *IbmClusterHandler) validateAtAddNodeGroup(clusterIID irs.IID, nodeGroupInfo irs.NodeGroupInfo) interface{} {
	if clusterIID.SystemId == "" && clusterIID.NameId == "" {
		return errors.New("invalid Cluster IID")
	}
	if nodeGroupInfo.IId.NameId == "" {
		return errors.New("node Group name is required")
	}
	if err := validateIBMNodeGroupScaling(nodeGroupInfo); err != nil {
		return err
	}
	if nodeGroupInfo.DesiredNodeSize < 1 {
		return errors.New("DesiredNodeSize cannot be smaller than 1")
	}
	if nodeGroupInfo.VMSpecName == "" {
		return errors.New("VM Spec Name is required")
	}

	return nil
}

func validateIBMNodeGroupScaling(nodeGroup irs.NodeGroupInfo) error {
	if nodeGroup.MinNodeSize < 0 || nodeGroup.MaxNodeSize < 0 {
		return fmt.Errorf("node group scaling limits cannot be negative")
	}
	if nodeGroup.OnAutoScaling {
		if nodeGroup.MinNodeSize < 1 || nodeGroup.MaxNodeSize < nodeGroup.MinNodeSize {
			return fmt.Errorf("autoscaling requires 1 <= MinNodeSize <= MaxNodeSize")
		}
		if nodeGroup.DesiredNodeSize < nodeGroup.MinNodeSize || nodeGroup.DesiredNodeSize > nodeGroup.MaxNodeSize {
			return fmt.Errorf("DesiredNodeSize must be between MinNodeSize and MaxNodeSize")
		}
	}
	return nil
}

func (ic *IbmClusterHandler) validateAtChangeNodeGroupScaling(clusterIID irs.IID, nodeGroupIID irs.IID, minNodeSize int, maxNodeSize int) error {
	if clusterIID.SystemId == "" && clusterIID.NameId == "" {
		return errors.New("invalid Cluster IID")
	}
	if nodeGroupIID.SystemId == "" && nodeGroupIID.NameId == "" {
		return errors.New("invalid Node Group IID")
	}
	if minNodeSize < 1 {
		return errors.New("MaxNodeSize cannot be smaller than 1")
	}
	if maxNodeSize < 1 {
		return errors.New("MaxNodeSize cannot be smaller than 1")
	}

	return nil
}

func compareTag(tag string, statusCode string, status string) bool {
	return strings.EqualFold(tag, fmt.Sprintf("%s%s", statusCode, status))
}

// convertSpecNameForK8sAPI converts hyphen format to dot format for IBM Kubernetes API
// IBM VPC SDK returns hyphen format (bx2-4x16), but IBM K8s API requires dot format (bx2.4x16)
// Examples:
//
//	bx2-4x16 -> bx2.4x16
//	bx3d-128x640 -> bx3d.128x640
//	bx2-metal-96x384 -> bx2.metal.96x384 (if metal specs exist)
func convertSpecNameForK8sAPI(specName string) string {
	return strings.ReplaceAll(specName, "-", ".")
}

func isTagStatusOf(tag string, statusCode string) bool {
	return strings.Contains(tag, strings.ToLower(statusCode))
}

func (ic *IbmClusterHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, "", "ListIID()")
	start := call.Start()

	var iidList []*irs.IID

	resourceGroupId, getResourceGroupIdErr := ic.getDefaultResourceGroupId()
	if getResourceGroupIdErr != nil {
		cblogger.Error(getResourceGroupIdErr)
		LoggingError(hiscallInfo, getResourceGroupIdErr)
		return make([]*irs.IID, 0), fmt.Errorf("failed to List Cluster. err = %s", getResourceGroupIdErr)
	}

	clusterList, _, err := ic.ClusterService.VpcGetClustersWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetClustersOptions{
		XAuthResourceGroup: core.StringPtr(resourceGroupId),
		Provider:           core.StringPtr("vpc-gen2"),
	})
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return make([]*irs.IID, 0), fmt.Errorf("failed to List Cluster. err = %s", err)
	}

	for _, cluster := range clusterList {
		// IKS keeps a removed cluster listed with state "deleted": leave it out, as ListCluster does.
		if strings.EqualFold(ibmStringValue(cluster.State), clusterStateDeleted) {
			continue
		}
		var iid irs.IID

		if cluster.ID != nil {
			iid.SystemId = *cluster.ID
		}
		if cluster.Name != nil {
			iid.NameId = *cluster.Name
		}

		iidList = append(iidList, &iid)
	}

	LoggingInfo(hiscallInfo, start)

	return iidList, nil
}

// ensureSubnetPublicGateway ensures that the subnet has a public gateway attached
// If no public gateway is attached, it creates and attaches one
func (ic *IbmClusterHandler) ensureSubnetPublicGateway(subnetId, vpcId string) error {
	// Check if subnet already has a public gateway
	getSubnetPublicGatewayOptions := ic.VpcService.NewGetSubnetPublicGatewayOptions(subnetId)
	_, response, err := ic.VpcService.GetSubnetPublicGatewayWithContext(ic.Ctx, getSubnetPublicGatewayOptions)

	// If public gateway is already attached, return success
	if err == nil {
		cblogger.Infof("Subnet %s already has a public gateway attached", subnetId)
		return nil
	}

	// If error is not "Not Found", return the error
	if response == nil || response.StatusCode != 404 {
		cblogger.Errorf("Failed to check subnet public gateway: %v", err)
		return err
	}

	cblogger.Infof("Subnet %s does not have a public gateway, creating and attaching one...", subnetId)

	// Get subnet info to determine the zone
	getSubnetOptions := ic.VpcService.NewGetSubnetOptions(subnetId)
	subnet, _, getSubnetErr := ic.VpcService.GetSubnetWithContext(ic.Ctx, getSubnetOptions)
	if getSubnetErr != nil {
		cblogger.Errorf("Failed to get subnet info: %v", getSubnetErr)
		return fmt.Errorf("failed to get subnet info: %w", getSubnetErr)
	}

	// Check for existing public gateway in the same zone
	var publicGatewayId string
	publicGateways, listErr := getAllPublicGateways(ic.VpcService, ic.Ctx)
	if listErr != nil {
		cblogger.Errorf("Failed to list public gateways: %v", listErr)
		return fmt.Errorf("failed to list public gateways: %w", listErr)
	}

	// Look for an existing public gateway in the same zone and VPC
	for _, gw := range publicGateways {
		if gw.Zone != nil && gw.Zone.Name != nil && subnet.Zone != nil && subnet.Zone.Name != nil &&
			*gw.Zone.Name == *subnet.Zone.Name &&
			gw.VPC != nil && gw.VPC.ID != nil && *gw.VPC.ID == vpcId {
			publicGatewayId = *gw.ID
			cblogger.Infof("Found existing public gateway %s in zone %s", publicGatewayId, *subnet.Zone.Name)
			break
		}
	}

	// Create a new public gateway if none exists in the zone
	createdNewPGW := false
	if publicGatewayId == "" {
		cblogger.Infof("Creating new public gateway in zone %s for VPC %s", *subnet.Zone.Name, vpcId)

		createPublicGatewayOptions := ic.VpcService.NewCreatePublicGatewayOptions(
			&vpcv1.VPCIdentity{ID: &vpcId},
			&vpcv1.ZoneIdentity{Name: subnet.Zone.Name},
		)
		createPublicGatewayOptions.SetName(fmt.Sprintf("pgw-%s-%s", *subnet.Zone.Name, time.Now().Format("20060102150405")))

		newPublicGateway, _, createErr := ic.VpcService.CreatePublicGatewayWithContext(ic.Ctx, createPublicGatewayOptions)
		if createErr != nil {
			cblogger.Errorf("Failed to create public gateway: %v", createErr)
			return fmt.Errorf("failed to create public gateway: %w", createErr)
		}
		publicGatewayId = *newPublicGateway.ID
		createdNewPGW = true
		cblogger.Infof("Created new public gateway %s in zone %s", publicGatewayId, *subnet.Zone.Name)
	}

	// Attach the public gateway to the subnet
	setSubnetPublicGatewayOptions := ic.VpcService.NewSetSubnetPublicGatewayOptions(
		subnetId,
		&vpcv1.PublicGatewayIdentity{ID: &publicGatewayId},
	)

	_, _, setErr := ic.VpcService.SetSubnetPublicGatewayWithContext(ic.Ctx, setSubnetPublicGatewayOptions)
	if setErr != nil {
		if createdNewPGW {
			delOpts := ic.VpcService.NewDeletePublicGatewayOptions(publicGatewayId)
			if _, delErr := ic.VpcService.DeletePublicGatewayWithContext(ic.Ctx, delOpts); delErr != nil {
				cblogger.Warnf("rollback ensureSubnetPublicGateway: failed to delete PGW %s: %v", publicGatewayId, delErr)
			}
		}
		cblogger.Errorf("Failed to attach public gateway to subnet: %v", setErr)
		return fmt.Errorf("failed to attach public gateway to subnet: %w", setErr)
	}

	cblogger.Infof("Successfully attached public gateway %s to subnet %s", publicGatewayId, subnetId)
	return nil
}

// ibmResizeSizePerZone converts a node group size to the per-zone size that the
// IBM resizeWorkerPool API takes. A pool that the cluster autoscaler manages is
// refused, because the autoscaler sets the per-zone sizes of that pool itself.
func ibmResizeSizePerZone(pool kubernetesserviceapiv1.GetWorkerPoolsDetailResponse, desired int) (int64, error) {
	if pool.AutoscaleEnabled {
		return 0, fmt.Errorf("the cluster autoscaler manages worker pool %s; turn autoscaling off before changing DesiredNodeSize", pool.PoolName)
	}
	if desired < 1 {
		return 0, fmt.Errorf("DesiredNodeSize %d is invalid; it must be at least 1", desired)
	}
	zones := len(pool.Zones)
	if zones == 0 {
		zones = 1
	}
	if desired%zones != 0 {
		return 0, fmt.Errorf("DesiredNodeSize %d must be a multiple of the %d zones of worker pool %s, because IBM sizes worker pools per zone", desired, zones, pool.PoolName)
	}
	return int64(desired / zones), nil
}

// getIBMWorkerPoolSize returns the current target size of a worker pool across all its zones.
// IBM sizes worker pools per zone: the pool WorkerCount is the size of each zone.
// With autoscaling on, IBM keeps WorkerCount at the size the pool was created with,
// and the cluster autoscaler changes the WorkerCount of each zone instead.
func getIBMWorkerPoolSize(pool kubernetesserviceapiv1.GetWorkerPoolsDetailResponse) int {
	if len(pool.Zones) == 0 {
		return pool.WorkerCount
	}
	if !pool.AutoscaleEnabled {
		return pool.WorkerCount * len(pool.Zones)
	}
	size := 0
	for _, zone := range pool.Zones {
		size += zone.WorkerCount
	}
	return size
}

func applyIBMNodeGroupScalingInfo(nodeGroups []irs.NodeGroupInfo, data string) error {
	var configs []struct {
		Name    string `json:"name"`
		Enabled *bool  `json:"enabled"`
		MinSize *int   `json:"minSize"`
		MaxSize *int   `json:"maxSize"`
	}
	if err := json.Unmarshal([]byte(data), &configs); err != nil {
		return fmt.Errorf("cannot decode autoscaling configuration: %w", err)
	}
	seen := make(map[string]bool)
	for _, config := range configs {
		if config.Name == "" || seen[config.Name] || config.Enabled == nil || config.MinSize == nil || config.MaxSize == nil {
			return fmt.Errorf("incomplete or duplicate autoscaling configuration for worker pool %s", config.Name)
		}
		seen[config.Name] = true
		if *config.MinSize < 0 || *config.MaxSize < *config.MinSize ||
			(*config.Enabled && *config.MinSize < 1) {
			return fmt.Errorf("invalid autoscaling limits for worker pool %s", config.Name)
		}
	}
	for i := range nodeGroups {
		for _, config := range configs {
			if config.Name == nodeGroups[i].IId.NameId {
				nodeGroups[i].OnAutoScaling = *config.Enabled
				nodeGroups[i].MinNodeSize = *config.MinSize
				nodeGroups[i].MaxNodeSize = *config.MaxSize
				break
			}
		}
	}
	return nil
}

// ibmSubnetIDFromReservedIPHref returns the subnet ID from a reserved IP href
// (".../v1/subnets/<subnet-id>/reserved_ips/<id>"), or "" when the href has another form.
func ibmSubnetIDFromReservedIPHref(href string) string {
	parts := strings.Split(href, "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "subnets" {
			return parts[i+1]
		}
	}
	return ""
}

// Tencent Driver of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Tencent Driver.
//
// by CB-Spider Team, 2022.09.

package resources

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/tencent/utils/tencent"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	tencentError "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
	tke "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/tke/v20180525"
)

// calllogger
// Used before creating a common logger
// var once sync.Once
const (
	defaultContainerRuntime = "containerd"

	// defaultNodePoolOs is used when a NodeGroup is requested without an image.
	// TencentOS Server 4 is TKE's recommended node OS, and the same value as the first
	// TENCENT k8s entry in cb-tumblebug's assets/cloudimage.csv (as the AWS/GCP/Alibaba
	// drivers' defaults match their first k8s entries there).
	defaultNodePoolOs = "tlinux4_x86_64_public"

	// Tencent TKE has no first-class field to attach a Security Group to a cluster,
	// and ClusterNetworkSettings.SubnetId is only populated for CiliumOverlay/CDC
	// clusters. Both values are instead persisted as structured cluster Tags so they
	// can be reliably read back via getClusterInfo(); these keys are excluded from the
	// user-facing TagList (see getClusterInfo()).
	tagKeySecurityGroupID = "CB-SPIDER-PMKS-SECURITYGROUP-ID"
	tagKeySubnetID        = "CB-SPIDER-PMKS-SUBNET-ID"
)

type TencentClusterHandler struct {
	RegionInfo     idrv.RegionInfo
	CredentialInfo idrv.CredentialInfo
}

func (clusterHandler *TencentClusterHandler) CreateCluster(clusterReqInfo irs.ClusterInfo) (irs.ClusterInfo, error) {
	cblogger.Info("Tencent Cloud Driver: called CreateCluster()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, "CreateCluster()", "CreateCluster()")

	start := call.Start()

	//
	// Validation
	//
	err := validateAtCreateCluster(clusterReqInfo)
	if err != nil {
		err = fmt.Errorf("failed to Create Cluster :  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return irs.ClusterInfo{}, err
	}

	err = validateClusterVersion(clusterHandler, clusterReqInfo.Version)
	if err != nil {
		err = fmt.Errorf("failed to Create Cluster :  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return irs.ClusterInfo{}, err
	}

	// Convert cluster creation request
	request, err := getCreateClusterRequest(clusterHandler, clusterReqInfo)
	if err != nil {
		err := fmt.Errorf("failed to Get Create Cluster Request :  %v", err)
		cblogger.Error(err)
		return irs.ClusterInfo{}, err
	}
	res, err := tencent.CreateCluster(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, request)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err := fmt.Errorf("failed to Create Cluster :  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return irs.ClusterInfo{}, err
	}
	calllogger.Info(call.String(callLogInfo))

	// If there is NodeGroup creation information, attempt creation.
	// Currently, creation is not attempted. If decided to create, uncomment below.
	// Reason:
	// - NodeGroup creation is possible only after Cluster creation is complete.
	// - Cluster creation takes at least 10 minutes.
	// - Must wait until success before attempting creation.

	cluster_info, err := getClusterInfo(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, *res.Response.ClusterId)
	if err != nil {
		err := fmt.Errorf("failed to Get ClusterInfo :  %v", err)
		cblogger.Error(err)
		return irs.ClusterInfo{}, err
	}

	return *cluster_info, nil
}

func (clusterHandler *TencentClusterHandler) ListCluster() ([]*irs.ClusterInfo, error) {
	cblogger.Info("Tencent Cloud Driver: called ListCluster()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, "ListCluster()", "ListCluster()")

	start := call.Start()
	res, err := tencent.GetClusters(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err := fmt.Errorf("failed to Get Clusters :  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return nil, err
	}
	calllogger.Info(call.String(callLogInfo))

	cluster_info_list := make([]*irs.ClusterInfo, 0, len(res.Response.Clusters))
	for _, cluster := range res.Response.Clusters {
		if cluster == nil || cluster.ClusterId == nil {
			continue
		}
		clusterInfo, err := getClusterInfo(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, *cluster.ClusterId)
		if err != nil {
			cblogger.Error(fmt.Errorf("failed to Get ClusterInfo :  %v", err))
			// A cluster deleted after the list call is left out. Any other failure keeps the
			// cluster with the fields of the list result and the error.
			if clusterHandler.isClusterGone(*cluster.ClusterId) {
				continue
			}
			clusterInfo = &irs.ClusterInfo{
				IId:     irs.IID{NameId: derefString(cluster.ClusterName), SystemId: *cluster.ClusterId},
				Version: derefString(cluster.ClusterVersion),
				KeyValueList: []irs.KeyValue{{Key: "LookupError",
					Value: fmt.Sprintf("failed to get the cluster details: %v", err)}},
			}
		}
		cluster_info_list = append(cluster_info_list, clusterInfo)
	}

	return cluster_info_list, nil
}

// isClusterGone reports whether the cluster itself no longer exists.
func (clusterHandler *TencentClusterHandler) isClusterGone(clusterId string) bool {
	res, err := tencent.GetCluster(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterId)
	if err != nil {
		return isTencentNotFoundError(err)
	}
	return res != nil && res.Response != nil && res.Response.TotalCount != nil && *res.Response.TotalCount == 0
}

func (clusterHandler *TencentClusterHandler) GetCluster(clusterIID irs.IID) (irs.ClusterInfo, error) {
	cblogger.Info("Tencent Cloud Driver: called GetCluster()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "GetCluster()")

	start := call.Start()
	cluster_info, err := getClusterInfo(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterIID.SystemId)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err := fmt.Errorf("failed to Get ClusterInfo :  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return irs.ClusterInfo{}, err
	}
	calllogger.Info(call.String(callLogInfo))

	return *cluster_info, nil
}

// GenerateClusterToken generates a token for cluster authentication
// Tencent Cloud does not support dynamic token generation yet
func (clusterHandler *TencentClusterHandler) GenerateClusterToken(clusterIID irs.IID) (irs.ClusterToken, error) {
	return irs.ClusterToken{}, fmt.Errorf("GenerateClusterToken is not supported for Tencent Cloud clusters yet")
}

func (clusterHandler *TencentClusterHandler) DeleteCluster(clusterIID irs.IID) (bool, error) {
	cblogger.Info("Tencent Cloud Driver: called DeleteCluster()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "DeleteCluster()")

	// TKE removes the cluster from its list right away and terminates the nodes afterwards. Remember
	// the auto scaling groups of the node pools now, so the delete can wait for their nodes below.
	// (A node that has not joined the cluster yet is not listed by DescribeClusterInstances.)
	scalingGroupIds, listErr := clusterHandler.listNodePoolScalingGroupIds(clusterIID.SystemId)
	if listErr != nil {
		cblogger.Warnf("Could not list the nodes of Cluster %s; the delete will not wait for them: %v", clusterIID.SystemId, listErr)
	}
	// TKE also deletes the CLBs it created for the cluster (e.g. the API server CLB) only later: about
	// 20 minutes after the cluster delete (observed 2026-12-20). Until then they keep the security group
	// and the VPC in use. Remember them now, so the delete can wait for them below.
	lbIds, lbListErr := tencent.ListClusterLoadBalancerIds(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterIID.SystemId)
	if lbListErr != nil {
		cblogger.Warnf("Could not list the CLBs of Cluster %s; the delete will not wait for them: %v", clusterIID.SystemId, lbListErr)
	}

	start := call.Start()
	res, err := tencent.DeleteCluster(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterIID.SystemId)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err := fmt.Errorf("failed to Delete Cluster :  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return false, err
	}
	cblogger.Info("DeleteCluster(): ", res)
	calllogger.Info(call.String(callLogInfo))
	endpointRetries.reset(clusterHandler.RegionInfo.Region, clusterIID.SystemId)

	// Until the nodes are terminated, their IPs keep the subnet and the VPC in use, so a VPC delete
	// right after the cluster delete would fail. The delete was accepted, so a timeout is only logged.
	if len(scalingGroupIds) > 0 {
		if err := waitUntilInstancesGone(scalingGroupIds, tkeNodeTerminateTimeout, tkeNodeTerminateInterval, func(ids []string) (int, error) {
			return tencent.CountScalingGroupInstances(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, ids)
		}); err != nil {
			cblogger.Warnf("Cluster %s was deleted, but its nodes are not yet terminated: %v", clusterIID.SystemId, err)
		}
	}
	// The delete was accepted, so a timeout is only logged, as for the nodes.
	if len(lbIds) > 0 {
		cblogger.Infof("Waiting for the CLBs %v of Cluster %s to be deleted by TKE", lbIds, clusterIID.SystemId)
		if err := waitUntilLoadBalancersGone(lbIds, tkeClbDeleteTimeout, tkeClbDeleteInterval, func(ids []string) (int, error) {
			return tencent.CountLoadBalancers(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, ids)
		}); err != nil {
			cblogger.Warnf("Cluster %s was deleted, but its CLBs are not yet deleted: %v", clusterIID.SystemId, err)
		}
	}

	return true, nil
}

var (
	tkeNodeTerminateTimeout  = 5 * time.Minute
	tkeNodeTerminateInterval = 10 * time.Second
	tkeClbDeleteTimeout      = 30 * time.Minute
	tkeClbDeleteInterval     = 30 * time.Second
)

// listNodePoolScalingGroupIds returns the auto scaling group IDs of the cluster's node pools.
func (clusterHandler *TencentClusterHandler) listNodePoolScalingGroupIds(clusterId string) ([]string, error) {
	res, err := tencent.ListNodeGroup(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterId)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, nodePool := range res.Response.NodePoolSet {
		if id := derefString(nodePool.AutoscalingGroupId); id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// waitUntilInstancesGone polls count until no instance of the groups exists or the timeout passes.
func waitUntilInstancesGone(ids []string, timeout, interval time.Duration, count func([]string) (int, error)) error {
	return waitUntilAllGone("nodes of the auto scaling groups", ids, timeout, interval, count)
}

// waitUntilLoadBalancersGone polls until none of the CLBs exists, or the timeout.
func waitUntilLoadBalancersGone(ids []string, timeout, interval time.Duration, count func([]string) (int, error)) error {
	return waitUntilAllGone("CLBs", ids, timeout, interval, count)
}

// waitUntilAllGone polls count until it reports 0 remaining resources, or the timeout.
// what names the resources in the timeout error.
func waitUntilAllGone(what string, ids []string, timeout, interval time.Duration, count func([]string) (int, error)) error {
	deadline := time.Now().Add(timeout)
	for {
		remaining, err := count(ids)
		if err == nil && remaining == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("failed to look up the %s %v: %w", what, ids, err)
			}
			return fmt.Errorf("%d of the %s %v still exist after %v", remaining, what, ids, timeout)
		}
		time.Sleep(interval)
	}
}

func (clusterHandler *TencentClusterHandler) AddNodeGroup(clusterIID irs.IID, nodeGroupReqInfo irs.NodeGroupInfo) (irs.NodeGroupInfo, error) {
	cblogger.Info("Tencent Cloud Driver: called AddNodeGroup()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "AddNodeGroup()")

	start := call.Start()

	//
	// Validation
	//
	err := validateAtAddNodeGroup(clusterIID, nodeGroupReqInfo)
	if err != nil {
		err := fmt.Errorf("failed to Add Node Group :  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return irs.NodeGroupInfo{}, err
	}

	// Convert node group creation request
	// get cluster info. to get security_group_id
	request, err := getNodeGroupRequest(clusterHandler, clusterIID.SystemId, nodeGroupReqInfo)
	if err != nil {
		err := fmt.Errorf("failed to Get Node Group Request :  %v", err)
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}
	response, err := tencent.CreateNodeGroup(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, request)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err := fmt.Errorf("failed to Add Node Group :  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return irs.NodeGroupInfo{}, err
	}
	calllogger.Info(call.String(callLogInfo))

	node_group_info, err := getNodeGroupInfo(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterIID.SystemId, *response.Response.NodePoolId)
	if err != nil {
		err := fmt.Errorf("failed to Get Node Group Info :  %v", err)
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}

	return *node_group_info, nil
}

func (clusterHandler *TencentClusterHandler) SetNodeGroupAutoScaling(clusterIID irs.IID, nodeGroupIID irs.IID, on bool) (bool, error) {
	cblogger.Info("Tencent Cloud Driver: called SetNodeGroupAutoScaling()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "SetNodeGroupAutoScaling()")

	start := call.Start()
	temp, err := tencent.SetNodeGroupAutoScaling(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterIID.SystemId, nodeGroupIID.SystemId, on)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err := fmt.Errorf("failed to Set Node Group AutoScaling:  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return false, err
	}
	cblogger.Debug(temp.ToJsonString())
	calllogger.Info(call.String(callLogInfo))

	return true, nil
}

func (clusterHandler *TencentClusterHandler) ChangeNodeGroupScaling(clusterIID irs.IID, nodeGroupIID irs.IID, desiredNodeSize int, minNodeSize int, maxNodeSize int) (irs.NodeGroupInfo, error) {
	cblogger.Info("Tencent Cloud Driver: called ChangeNodeGroupScaling()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "ChangeNodeGroupScaling()")

	start := call.Start()

	//
	// Validation
	//
	err := validateAtChangeNodeGroupScaling(clusterIID, nodeGroupIID, minNodeSize, maxNodeSize)
	if err != nil {
		err := fmt.Errorf("failed to Change Node Group Scaling:  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return irs.NodeGroupInfo{}, err
	}

	nodegroup, err := tencent.GetNodeGroup(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterIID.SystemId, nodeGroupIID.SystemId)
	if err != nil {
		err := fmt.Errorf("failed to Get Node Group:  %v", err)
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}
	temp, err := tencent.ChangeNodeGroupScaling(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, *nodegroup.Response.NodePool.AutoscalingGroupId, uint64(desiredNodeSize), uint64(minNodeSize), uint64(maxNodeSize))
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err := fmt.Errorf("failed to Change Node Group Scaling:  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return irs.NodeGroupInfo{}, err
	}
	cblogger.Debug(temp.ToJsonString())
	calllogger.Info(call.String(callLogInfo))

	node_group_info, err := getNodeGroupInfo(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterIID.SystemId, nodeGroupIID.SystemId)
	if err != nil {
		err := fmt.Errorf("failed to Get NodeGroupInfo:  %v", err)
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}

	return *node_group_info, nil
}

func (clusterHandler *TencentClusterHandler) RemoveNodeGroup(clusterIID irs.IID, nodeGroupIID irs.IID) (bool, error) {
	cblogger.Info("Tencent Cloud Driver: called RemoveNodeGroup()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "RemoveNodeGroup()")

	start := call.Start()
	res, err := tencent.DeleteNodeGroup(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterIID.SystemId, nodeGroupIID.SystemId)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err := fmt.Errorf("failed to Delete NodeGroup:  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return false, err
	}
	cblogger.Debug(res.ToJsonString())
	calllogger.Info(call.String(callLogInfo))

	return true, nil
}

func (clusterHandler *TencentClusterHandler) UpgradeCluster(clusterIID irs.IID, newVersion string) (irs.ClusterInfo, error) {
	cblogger.Info("Tencent Cloud Driver: called UpgradeCluster()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "UpgradeCluster()")

	start := call.Start()
	err := clusterHandler.upgradeCluster(clusterIID.SystemId, newVersion)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err := fmt.Errorf("failed to Upgrade Cluster:  %w", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return irs.ClusterInfo{}, err
	}
	calllogger.Info(call.String(callLogInfo))

	clusterInfo, err := getClusterInfo(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region, clusterIID.SystemId)
	if err != nil {
		err := fmt.Errorf("failed to Get ClusterInfo:  %v", err)
		cblogger.Error(err)
		return irs.ClusterInfo{}, err
	}

	return *clusterInfo, nil
}

const (
	tencentUpgradeWaitTimeout  = 60 * time.Minute
	tencentUpgradeWaitInterval = 30 * time.Second
	tencentNodeCheckRetry      = 6

	// node upgrade types of TKE: in place to the control plane's minor version, or to its patch version
	tencentNodeUpgradeMajor = "major"
	tencentNodeUpgradeHot   = "hot"
)

// upgradeCluster upgrades the control plane, then the workers. TKE's cluster version update
// upgrades only the control plane: the nodes keep their version until they are upgraded on their own.
func (clusterHandler *TencentClusterHandler) upgradeCluster(clusterId string, newVersion string) error {
	ak, sk, region := clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region
	if clusterId == "" {
		return errors.New("cluster SystemId is required")
	}

	status, version, err := getTencentClusterStatusAndVersion(ak, sk, region, clusterId)
	if err != nil {
		return err
	}
	if !strings.EqualFold(status, "Running") {
		return fmt.Errorf("cannot upgrade a cluster in %s status", status)
	}

	if !isTencentVersion(version, newVersion) {
		res, err := tencent.UpgradeCluster(ak, sk, region, clusterId, newVersion)
		if err != nil {
			return fmt.Errorf("failed to upgrade the control plane: %w", err)
		}
		cblogger.Debug(res.ToJsonString())
		err = waitTencentUpgrade("the control plane", func() (bool, string, error) {
			status, version, err := getTencentClusterStatusAndVersion(ak, sk, region, clusterId)
			if err != nil {
				return false, "", err
			}
			return strings.EqualFold(status, "Running") && isTencentVersion(version, newVersion), status + " " + version, nil
		})
		if err != nil {
			return err
		}
	}

	// a node on an older minor version needs a major upgrade, one on an older patch version a hot upgrade
	for _, upgradeType := range []string{tencentNodeUpgradeMajor, tencentNodeUpgradeHot} {
		instanceIds, err := listTencentNodesToUpgrade(ak, sk, region, clusterId, upgradeType, newVersion)
		if err != nil {
			return err
		}
		if len(instanceIds) == 0 {
			continue
		}
		cblogger.Infof("starting the %s upgrade of nodes %v of cluster %s", upgradeType, instanceIds, clusterId)
		if _, err := tencent.UpgradeClusterInstances(ak, sk, region, clusterId, upgradeType, instanceIds); err != nil {
			return fmt.Errorf("failed to upgrade the nodes %v: %w", instanceIds, err)
		}
		err = waitTencentUpgrade(fmt.Sprintf("the %s upgrade of the nodes %v", upgradeType, instanceIds), func() (bool, string, error) {
			return getTencentNodeUpgradeProgress(ak, sk, region, clusterId)
		})
		if err != nil {
			return err
		}
	}

	// A node the upgrade could not reach would stay on the old version without an error. TKE may
	// still list an upgraded node for a short while, so look again before reporting it.
	var left []string
	for i := 0; i < tencentNodeCheckRetry; i++ {
		left = nil
		for _, upgradeType := range []string{tencentNodeUpgradeMajor, tencentNodeUpgradeHot} {
			instanceIds, err := listTencentNodesToUpgrade(ak, sk, region, clusterId, upgradeType, newVersion)
			if err != nil {
				return err
			}
			left = append(left, instanceIds...)
		}
		if len(left) == 0 {
			return nil
		}
		time.Sleep(tencentUpgradeWaitInterval)
	}
	return fmt.Errorf("the nodes %v are not on version %s after the upgrade", left, newVersion)
}

func getTencentClusterStatusAndVersion(ak, sk, region, clusterId string) (string, string, error) {
	res, err := tencent.GetCluster(ak, sk, region, clusterId)
	if err != nil {
		return "", "", fmt.Errorf("failed to get cluster %s: %w", clusterId, err)
	}
	if res.Response.TotalCount == nil || *res.Response.TotalCount == 0 || len(res.Response.Clusters) == 0 {
		return "", "", fmt.Errorf("cluster not found: cluster_id: %s", clusterId)
	}
	cluster := res.Response.Clusters[0]
	return derefString(cluster.ClusterStatus), derefString(cluster.ClusterVersion), nil
}

// listTencentNodesToUpgrade returns the nodes that the given upgrade type can upgrade and that are
// not on the new version yet.
func listTencentNodesToUpgrade(ak, sk, region, clusterId, upgradeType, newVersion string) ([]string, error) {
	items, err := tencent.ListUpgradeAbleInstances(ak, sk, region, clusterId, upgradeType)
	if err != nil {
		return nil, fmt.Errorf("failed to list the nodes to upgrade (%s): %w", upgradeType, err)
	}
	var instanceIds []string
	for _, item := range items {
		if item == nil || item.InstanceId == nil || isTencentVersion(derefString(item.Version), newVersion) {
			continue
		}
		instanceIds = append(instanceIds, *item.InstanceId)
	}
	return instanceIds, nil
}

// isTencentVersion reports whether a version TKE shows (e.g. "1.36.2-tke.2") is the given version
// (e.g. "1.36.2"), ignoring a "v" prefix and the TKE build suffix.
func isTencentVersion(version string, want string) bool {
	norm := func(v string) string {
		v = strings.TrimPrefix(strings.TrimSpace(v), "v")
		if i := strings.Index(v, "-"); i >= 0 {
			v = v[:i]
		}
		return v
	}
	return version != "" && norm(version) == norm(want)
}

// getTencentNodeUpgradeProgress reports whether the node upgrade task is done. A task that times
// out, is aborted or is paused (for example by its pre-check) is an error.
func getTencentNodeUpgradeProgress(ak, sk, region, clusterId string) (bool, string, error) {
	res, err := tencent.GetUpgradeInstanceProgress(ak, sk, region, clusterId)
	if err != nil {
		return false, "", fmt.Errorf("failed to get the node upgrade progress: %w", err)
	}
	r := res.Response
	state := derefString(r.LifeState)
	progress := fmt.Sprintf("%s %d/%d", state, derefInt64(r.Done), derefInt64(r.Total))
	switch state {
	case "done":
		return true, progress, nil
	case "timeout", "aborted", "paused", "pausing":
		var details []string
		for _, instance := range r.Instances {
			if instance == nil || derefString(instance.LifeState) == "done" {
				continue
			}
			detail := derefString(instance.InstanceID) + " " + derefString(instance.LifeState)
			if instance.CheckResult != nil {
				if b, err := json.Marshal(instance.CheckResult); err == nil {
					detail += " " + string(b)
				}
			}
			details = append(details, detail)
		}
		return false, progress, fmt.Errorf("the node upgrade ended %s: %s", state, strings.Join(details, "; "))
	}
	return false, progress, nil
}

// waitTencentUpgrade polls done until it reports true, returns an error, or the timeout passes.
func waitTencentUpgrade(what string, done func() (bool, string, error)) error {
	state := ""
	for waited := time.Duration(0); waited < tencentUpgradeWaitTimeout; waited += tencentUpgradeWaitInterval {
		ok, s, err := done()
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		state = s
		if ok {
			return nil
		}
		cblogger.Infof("waiting for %s to finish the upgrade (%s)", what, state)
		time.Sleep(tencentUpgradeWaitInterval)
	}
	return fmt.Errorf("%s did not finish the upgrade in %v (last state: %s)", what, tencentUpgradeWaitTimeout, state)
}

// extractNetworkIDsFromTags reads back the SecurityGroup/Subnet IDs that
// getCreateClusterRequest() stored as internal cluster Tags.
func extractNetworkIDsFromTags(tagSpecs []*tke.TagSpecification) (securityGroupID string, subnetID string) {
	for _, tagSpec := range tagSpecs {
		if tagSpec == nil {
			continue
		}
		for _, tag := range tagSpec.Tags {
			if tag == nil || tag.Key == nil || tag.Value == nil {
				continue
			}
			switch *tag.Key {
			case tagKeySecurityGroupID:
				securityGroupID = *tag.Value
			case tagKeySubnetID:
				subnetID = *tag.Value
			}
		}
	}
	return securityGroupID, subnetID
}

func getClusterInfo(access_key string, access_secret string, region_id string, cluster_id string) (clusterInfo *irs.ClusterInfo, err error) {

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("failed to Process getClusterInfo() : %v\n\n%v", r, string(debug.Stack()))
			cblogger.Error(err)
		}
	}()

	res, err := tencent.GetCluster(access_key, access_secret, region_id, cluster_id)
	if err != nil {
		err := fmt.Errorf("failed to Get Cluster:  %v", err)
		cblogger.Error(err)
		return nil, err
	}

	if *res.Response.TotalCount == 0 {
		// NOTE: This message must contain a token recognized by common-runtime
		// checkNotFoundError() ("not found" / "not exist"). DeleteCluster() polls
		// GetCluster() until the cluster disappears from the CSP and ends the wait
		// on that check; a message it cannot recognize turns a successful deletion
		// into an error and leaves a stale ClusterIIDInfo in the meta DB.
		err := fmt.Errorf("cluster not found: cluster_id: %s", cluster_id)
		cblogger.Error(err)
		return nil, err
	}

	// https://intl.cloud.tencent.com/document/api/457/32022#ClusterStatus
	// Cluster status (Running, Creating, Idling or Abnormal)
	health_status := *res.Response.Clusters[0].ClusterStatus
	cluster_status := irs.ClusterActive
	if strings.EqualFold(health_status, "Creating") {
		cluster_status = irs.ClusterCreating
	} else if strings.EqualFold(health_status, "Upgrading") {
		cluster_status = irs.ClusterUpdating
	} else if strings.EqualFold(health_status, "Deleting") {
		cluster_status = irs.ClusterDeleting
	} else if strings.EqualFold(health_status, "Running") {
		cluster_status = irs.ClusterActive
	} else {
		cluster_status = irs.ClusterInactive
	}

	created_at := *res.Response.Clusters[0].CreatedTime // "2022-09-09T13:10:06Z",
	datetime, err := time.Parse(time.RFC3339, created_at)
	if err != nil {
		err := fmt.Errorf("failed to Parse Create Time :  %v", err)
		cblogger.Error(err)
		panic(err)
	}
	jsonRes, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		cblogger.Error(fmt.Sprintf("Failed to marshal res: %v", err))
	} else {
		cblogger.Info(fmt.Sprintf("res in JSON format: %s", string(jsonRes)))
	}
	// SecurityGroup/Subnet are round-tripped as internal cluster Tags (see getCreateClusterRequest()).
	security_group_id, subnet_id := extractNetworkIDsFromTags(res.Response.Clusters[0].TagSpecification)

	// While the cluster is being deleted, do not look up its endpoint: an endpoint that is
	// gone (NotFound/Deleted) would make getClusterAccessInfo() request a new one for a
	// cluster that is going away.
	accessInfo := irs.AccessInfo{Endpoint: "Cluster is being deleted"}
	if cluster_status != irs.ClusterDeleting {
		accessInfo, err = getClusterAccessInfo(access_key, access_secret, region_id, cluster_id, security_group_id)
		if err != nil {
			cblogger.Error(err)
			return nil, err
		}
	}

	clusterInfo = &irs.ClusterInfo{
		IId: irs.IID{
			NameId:   *res.Response.Clusters[0].ClusterName,
			SystemId: *res.Response.Clusters[0].ClusterId,
		},
		Version: *res.Response.Clusters[0].ClusterVersion,
		Network: irs.NetworkInfo{
			VpcIID: irs.IID{
				NameId:   "",
				SystemId: *res.Response.Clusters[0].ClusterNetworkSettings.VpcId,
			},
			SecurityGroupIIDs: []irs.IID{{NameId: "", SystemId: security_group_id}},
			SubnetIIDs:        []irs.IID{{NameId: "", SystemId: subnet_id}},
		},
		Status:      cluster_status,
		CreatedTime: datetime,
		AccessInfo:  accessInfo,
		// KeyValueList: []irs.KeyValue{}, // Input flatten data
	}

	// Check and add if tags exist
	if res.Response.Clusters[0].TagSpecification != nil {
		var tagList []irs.KeyValue
		for _, tagSpec := range res.Response.Clusters[0].TagSpecification {
			if tagSpec == nil || tagSpec.Tags == nil {
				continue
			}
			for _, tag := range tagSpec.Tags {
				if tag == nil {
					continue
				}
				key := ""
				if tag.Key != nil {
					key = *tag.Key
				}
				// Internal CB-Spider bookkeeping tags (SecurityGroup/Subnet, see
				// getCreateClusterRequest()) are not part of the user-supplied TagList.
				if key == tagKeySecurityGroupID || key == tagKeySubnetID {
					continue
				}
				value := ""
				if tag.Value != nil {
					value = *tag.Value
				}
				tagList = append(tagList, irs.KeyValue{
					Key:   key,
					Value: value,
				})
			}
		}
		clusterInfo.TagList = tagList
	}

	// 2025-03-13 Changed to use StructToKeyValueList
	clusterInfo.KeyValueList = irs.StructToKeyValueList(res.Response.Clusters[0])
	// Extract & add k, v

	clusterInfo.KeyValueList = irs.StructToKeyValueList(*res.Response.Clusters[0])

	// While the cluster is being deleted, its node pools disappear one by one. Looking them
	// up would only cost API calls on every delete poll, and a lookup error would end the
	// delete wait too early ("not found") or fail it.
	if cluster_status == irs.ClusterDeleting {
		return clusterInfo, nil
	}

	// NodeGroups
	res2, err := tencent.ListNodeGroup(access_key, access_secret, region_id, cluster_id)
	if err != nil {
		err := fmt.Errorf("failed to List Node Group :  %v", err)
		cblogger.Error(err)
		return nil, err
	}

	for _, nodepool := range res2.Response.NodePoolSet {
		node_group_info, err := getNodeGroupInfo(access_key, access_secret, region_id, cluster_id, *nodepool.NodePoolId)
		if err != nil {
			err := fmt.Errorf("failed to Get Node Group Info :  %v", err)
			cblogger.Error(err)
			return nil, err
		}
		clusterInfo.NodeGroupList = append(clusterInfo.NodeGroupList, *node_group_info)
	}

	return clusterInfo, err
}

// isClusterNotReadyError reports whether err is one of the expected, non-fatal Tencent
// error conditions seen while a cluster's control plane isn't reachable yet — most
// commonly because it has no worker nodes yet (CB-Spider's Tencent driver always
// creates the cluster before any NodeGroup, see validateAtCreateCluster()).
// KUBE_CLIENT_CONNECTION_ERROR ("host must be a URL or a host:port pair: \"http://\"")
// is Tencent's error when it tries to reach the cluster's kube-apiserver to finish
// provisioning the external endpoint but there is no node/kubelet to route to yet.
func isClusterNotReadyError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "CLUSTER_IN_ABNORMAL_STAT") ||
		strings.Contains(msg, "CLUSTER_STATE_ERROR") ||
		strings.Contains(msg, "KubeClientConnection") ||
		strings.Contains(msg, "KUBE_CLIENT_CONNECTION_ERROR")
}

const (
	// maxEndpointRetries bounds how many times a CreateFailed public endpoint is torn
	// down and re-requested before CB-Spider gives up and only reports the failure.
	maxEndpointRetries = 3
)

// endpointRetryBackoff is the minimum wait after the n-th retry (n = attempts made so far)
// before the next one. The first retry is immediate: by the time Tencent reports
// CreateFailed (~5 minutes after the request), the worker node is already warmed up.
var endpointRetryBackoff = []time.Duration{0, 5 * time.Minute, 10 * time.Minute}

type endpointRetryState struct {
	attempts    int
	lastRetryAt time.Time
}

// endpointRetryTracker keeps per-cluster retry state for failed public endpoints.
// It is in-memory only: a CB-Spider restart simply grants a fresh retry budget.
type endpointRetryTracker struct {
	mu     sync.Mutex
	states map[string]*endpointRetryState
}

var endpointRetries = &endpointRetryTracker{states: map[string]*endpointRetryState{}}

func (t *endpointRetryTracker) key(region_id, cluster_id string) string {
	return region_id + "/" + cluster_id
}

func (t *endpointRetryTracker) reset(region_id, cluster_id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.states, t.key(region_id, cluster_id))
}

// acquire reports whether a retry may be issued now and, if so, records it.
// It returns the attempt number (1-based) of the granted retry, or of the last retry made.
func (t *endpointRetryTracker) acquire(region_id, cluster_id string, now time.Time) (granted bool, attempt int, nextAt time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := t.key(region_id, cluster_id)
	st, ok := t.states[k]
	if !ok {
		st = &endpointRetryState{}
		t.states[k] = st
	}
	if st.attempts >= maxEndpointRetries {
		return false, st.attempts, time.Time{}
	}
	nextAt = st.lastRetryAt.Add(endpointRetryBackoff[st.attempts])
	if st.attempts > 0 && now.Before(nextAt) {
		return false, st.attempts, nextAt
	}
	st.attempts++
	st.lastRetryAt = now
	return true, st.attempts, time.Time{}
}

// release undoes a granted retry whose teardown request did not go through,
// so the attempt is not counted against the budget.
func (t *endpointRetryTracker) release(region_id, cluster_id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if st, ok := t.states[t.key(region_id, cluster_id)]; ok && st.attempts > 0 {
		st.attempts--
		st.lastRetryAt = time.Time{}
	}
}

// retryFailedClusterEndpoint recovers a public endpoint that Tencent reports as CreateFailed.
// Tencent never retries on its own (the status stays CreateFailed indefinitely), and a
// common cause is transient: e.g. "deployment default/kubernetes-proxy not ready" when the
// proxy pod TKE deploys for the public endpoint misses its readiness window on a freshly
// joined node. The failed endpoint is deleted so that the next GetCluster()/ListCluster()
// sees NotFound and re-requests it through the regular path in getClusterAccessInfo().
// It returns the message to expose as AccessInfo.Endpoint.
func retryFailedClusterEndpoint(access_key, access_secret, region_id, cluster_id, errMsg string) string {
	granted, attempt, nextAt := endpointRetries.acquire(region_id, cluster_id, time.Now())
	if !granted {
		if nextAt.IsZero() {
			return fmt.Sprintf("Endpoint creation failed after %d retries: %s", attempt, errMsg)
		}
		return fmt.Sprintf("Endpoint creation failed: %s (retry %d/%d scheduled after %s)",
			errMsg, attempt+1, maxEndpointRetries, nextAt.Format(time.RFC3339))
	}

	cblogger.Warnf("cluster %s: public endpoint creation failed (%s); deleting it to retry (%d/%d)",
		cluster_id, errMsg, attempt, maxEndpointRetries)
	_, err := tencent.DeleteClusterEndpoint(access_key, access_secret, region_id, cluster_id)
	if err != nil {
		endpointRetries.release(region_id, cluster_id)
		if strings.Contains(err.Error(), "same type task in execution") {
			cblogger.Info(cluster_id + err.Error())
			return "Preparing...."
		}
		cblogger.Error(fmt.Errorf("failed to Delete Cluster Endpoint for retry: %v", err))
		return fmt.Sprintf("Endpoint creation failed: %s (retry error: %v)", errMsg, err)
	}
	return fmt.Sprintf("Preparing.... (retrying endpoint creation %d/%d after failure: %s)",
		attempt, maxEndpointRetries, errMsg)
}

func getClusterAccessInfo(access_key string, access_secret string, region_id string, cluster_id string, security_group_id string) (accessInfo irs.AccessInfo, err error) {

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("failed to Process getClusterAccessInfo() : %v\n\n%v", r, string(debug.Stack()))
			cblogger.Error(err)
		}
	}()

	accessInfo = irs.AccessInfo{
		Endpoint:   "Endpoint is not ready yet!",
		Kubeconfig: "Kubeconfig is not ready yet!",
	}

	// (0) Endpoint creation is a prerequisite for both the Endpoint and Kubeconfig below:
	// Tencent only starts serving ClusterExternalEndpoint/Kubeconfig once a public access
	// endpoint has actually finished being created. Drive that off the explicit endpoint
	// status (Created/Creating/NotFound/CreateFailed) rather than guessing readiness from
	// an empty ClusterExternalEndpoint string.
	statusRes, err := tencent.GetClusterEndpointStatus(access_key, access_secret, region_id, cluster_id)
	if err != nil {
		if isClusterNotReadyError(err) {
			cblogger.Info(cluster_id + err.Error())
			accessInfo.Endpoint = "Cluster is not ready yet!"
			return accessInfo, nil
		}
		// AccessInfo is a best-effort side-channel: any other (including opaque/transient
		// Tencent-side) failure here must not fail GetCluster()/ListCluster() as a whole —
		// surface it as an informational message instead of propagating a hard error.
		cblogger.Error(fmt.Errorf("failed to Get Cluster Endpoint Status:  %v", err))
		accessInfo.Endpoint = fmt.Sprintf("Endpoint status unavailable: %v", err)
		return accessInfo, nil
	}
	if statusRes == nil || statusRes.Response == nil || statusRes.Response.Status == nil {
		return accessInfo, nil
	}

	switch *statusRes.Response.Status {
	case "NotFound", "Deleted":
		// No external (public) access endpoint has been requested for this cluster yet,
		// or it was torn down (e.g. by retryFailedClusterEndpoint(); Tencent then reports
		// the undocumented "Deleted" status instead of "NotFound").
		// Request one now, by default, so the cluster becomes externally reachable
		// without requiring a separate explicit call.
		_, err := tencent.CreateClusterEndpoint(access_key, access_secret, region_id, cluster_id, security_group_id)
		if err != nil {
			if isClusterNotReadyError(err) {
				cblogger.Info(cluster_id + err.Error())
				accessInfo.Endpoint = "First, add a nodegroup."
			} else if strings.Contains(err.Error(), "same type task in execution") {
				cblogger.Error(cluster_id + err.Error())
				accessInfo.Endpoint = "Preparing...."
			} else {
				// Best-effort: don't fail GetCluster()/ListCluster() over a failed attempt
				// to (re)request the endpoint. It will be retried on the next call.
				cblogger.Error(fmt.Errorf("failed to Create Cluster Endpoint:  %v", err))
				accessInfo.Endpoint = fmt.Sprintf("Endpoint creation error: %v", err)
			}
		} else {
			accessInfo.Endpoint = "Preparing...."
		}
		return accessInfo, nil

	case "Creating":
		accessInfo.Endpoint = "Preparing...."
		return accessInfo, nil

	case "CreateFailed":
		errMsg := "unknown reason"
		if statusRes.Response.ErrorMsg != nil && *statusRes.Response.ErrorMsg != "" {
			errMsg = *statusRes.Response.ErrorMsg
		}
		accessInfo.Endpoint = retryFailedClusterEndpoint(access_key, access_secret, region_id, cluster_id, errMsg)
		return accessInfo, nil

	case "Created":
		// fall through: only now is the endpoint address (and, after that, the Kubeconfig) obtainable.
		endpointRetries.reset(region_id, cluster_id)

	default:
		return accessInfo, nil
	}

	// (1) Endpoint address
	res, err := tencent.GetClusterEndpoint(access_key, access_secret, region_id, cluster_id)
	if err != nil {
		if isClusterNotReadyError(err) {
			cblogger.Info(cluster_id + err.Error())
			accessInfo.Endpoint = "Cluster is not ready yet!"
			return accessInfo, nil
		}
		cblogger.Error(fmt.Errorf("failed to Get Cluster Endpoint:  %v", err))
		accessInfo.Endpoint = fmt.Sprintf("Endpoint unavailable: %v", err)
		return accessInfo, nil
	}
	if res == nil || res.Response == nil || res.Response.ClusterExternalEndpoint == nil || *res.Response.ClusterExternalEndpoint == "" {
		accessInfo.Endpoint = "Preparing...."
		return accessInfo, nil
	}
	accessInfo.Endpoint = *res.Response.ClusterExternalEndpoint

	// If the endpoint is not a valid value (e.g. still a temporary message),
	// do not expose the kubeconfig — it won't be externally accessible yet.
	if !strings.Contains(accessInfo.Endpoint, ":") {
		return accessInfo, nil
	}

	// (2) Kubeconfig — only obtainable once the endpoint address above is real,
	// since the API server address embedded in it must already be live.
	resKubeconfig, err := tencent.GetClusterKubeconfig(access_key, access_secret, region_id, cluster_id)
	if err != nil {
		if isClusterNotReadyError(err) {
			cblogger.Info(cluster_id + err.Error())
			accessInfo.Kubeconfig = "Cluster is not ready yet!"
			return accessInfo, nil
		}
		cblogger.Error(fmt.Errorf("failed to Get Cluster Kubeconfig:  %v", err))
		accessInfo.Kubeconfig = fmt.Sprintf("Kubeconfig unavailable: %v", err)
		return accessInfo, nil
	}

	if resKubeconfig == "" {
		accessInfo.Kubeconfig = "Preparing...."
	} else {
		accessInfo.Kubeconfig = changeDomainNameToIP(resKubeconfig, accessInfo.Endpoint)
	}

	return accessInfo, nil
}

func changeDomainNameToIP(kubeConfig string, endpoint string) string {

	TargetStr := "    server: https://"

	if kubeConfig == "" || !strings.Contains(kubeConfig, TargetStr) {
		return kubeConfig
	}
	if endpoint == "" || !strings.Contains(endpoint, ":") {
		return kubeConfig
	}

	// get IP from 1.2.3.4:443
	splits := strings.Split(endpoint, ":")
	ip := splits[0]

	// replace 'domain name' with 'ip'
	// ex) server: https://cls-amu0j0tf.ccs.tencent-cloud.com
	//     => server: https://1.2.3.4
	lines := strings.Split(kubeConfig, "\n")
	for i, line := range lines {
		if strings.Contains(line, TargetStr) {
			lines[i] = TargetStr + ip
		}
	}

	return strings.Join(lines, "\n")
}

func getNodeGroupInfo(access_key, access_secret, region_id, cluster_id, node_group_id string) (nodeGroupInfo *irs.NodeGroupInfo, err error) {

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("failed to Process getNodeGroupInfo() : %v\n\n%v", r, string(debug.Stack()))
			cblogger.Error(err)
		}
	}()

	res, err := tencent.GetNodeGroup(access_key, access_secret, region_id, cluster_id, node_group_id)
	if err != nil {
		err := fmt.Errorf("failed to Get Node Group :  %v", err)
		cblogger.Error(err)
		return nil, err
	}

	nodePool := res.Response.NodePool
	if nodePool == nil {
		err := fmt.Errorf("failed to Get Node Group :  empty NodePool in response for node group %s", node_group_id)
		cblogger.Error(err)
		return nil, err
	}

	// nodepool LifeState
	// The lifecycle state of the current node pool.
	// Valid values: creating, normal, updating, deleting, and deleted.
	health_status := derefString(nodePool.LifeState)
	status := convertNodePoolLifeState(health_status)

	auto_scale_enalbed := strings.EqualFold(derefString(nodePool.AutoscalingGroupStatus), "ENABLED")

	// Always initialize with basic info; details are filled in when the launch configuration
	// and the auto scaling group are available.
	// While a node pool is being created (Tencent's CreateClusterNodePool returns immediately)
	// or deleted, its launch configuration and ASG may not exist yet / any more, so they are
	// looked up independently and treated as optional.
	nodeGroupInfo = &irs.NodeGroupInfo{
		IId: irs.IID{
			NameId:   derefString(nodePool.Name),
			SystemId: derefString(nodePool.NodePoolId),
		},
		Status:        status,
		OnAutoScaling: auto_scale_enalbed,
		Nodes:         []irs.IID{},
		KeyValueList:  []irs.KeyValue{},
	}

	// Launch configuration: VM spec, image, root disk, and keypair.
	launchConfigId := derefString(nodePool.LaunchConfigurationId)
	if launchConfigId == "" {
		cblogger.Warnf("Node group %s (LifeState: %s) has no LaunchConfigurationId yet; VM spec, image, root disk, and keypair are left empty", node_group_id, health_status)
	} else {
		launch_config, err := tencent.GetLaunchConfiguration(access_key, access_secret, region_id, launchConfigId)
		if err != nil {
			if !isNodeGroupSubResourceUnavailableError(err) {
				err := fmt.Errorf("failed to Get Launch Configuration :  %v", err)
				cblogger.Error(err)
				return nil, err
			}
			cblogger.Warnf("Launch configuration %s of node group %s (LifeState: %s) is not available yet; VM spec, image, root disk, and keypair are left empty: %v", launchConfigId, node_group_id, health_status, err)
		} else if launch_config.Response != nil && len(launch_config.Response.LaunchConfigurationSet) > 0 && launch_config.Response.LaunchConfigurationSet[0] != nil {
			lc := launch_config.Response.LaunchConfigurationSet[0]
			nodeGroupInfo.ImageIID = irs.IID{NameId: "", SystemId: derefString(lc.ImageId)}
			nodeGroupInfo.VMSpecName = derefString(lc.InstanceType)
			if lc.SystemDisk != nil {
				nodeGroupInfo.RootDiskType = derefString(lc.SystemDisk.DiskType)
				if lc.SystemDisk.DiskSize != nil {
					nodeGroupInfo.RootDiskSize = fmt.Sprintf("%d", *lc.SystemDisk.DiskSize)
				}
			}
			if lc.LoginSettings != nil && len(lc.LoginSettings.KeyIds) > 0 {
				nodeGroupInfo.KeyPairIID = irs.IID{NameId: "", SystemId: derefString(lc.LoginSettings.KeyIds[0])}
			}
		} else {
			cblogger.Warnf("Launch configuration %s of node group %s (LifeState: %s) was not found; VM spec, image, root disk, and keypair are left empty", launchConfigId, node_group_id, health_status)
		}
	}

	// Auto scaling group: min / max / desired node size.
	asgId := derefString(nodePool.AutoscalingGroupId)
	if asgId == "" {
		cblogger.Warnf("Node group %s (LifeState: %s) has no AutoscalingGroupId yet; node sizes are left empty", node_group_id, health_status)
	} else {
		auto_scaling_group, err := tencent.GetAutoScalingGroup(access_key, access_secret, region_id, asgId)
		if err != nil {
			if !isNodeGroupSubResourceUnavailableError(err) {
				err := fmt.Errorf("failed to Get Auto Scaling Group :  %v", err)
				cblogger.Error(err)
				return nil, err
			}
			cblogger.Warnf("Auto scaling group %s of node group %s (LifeState: %s) is not available yet; node sizes are left empty: %v", asgId, node_group_id, health_status, err)
		} else if auto_scaling_group.Response != nil && len(auto_scaling_group.Response.AutoScalingGroupSet) > 0 && auto_scaling_group.Response.AutoScalingGroupSet[0] != nil {
			asg := auto_scaling_group.Response.AutoScalingGroupSet[0]
			if asg.MinSize != nil {
				nodeGroupInfo.MinNodeSize = int(*asg.MinSize)
			}
			if asg.MaxSize != nil {
				nodeGroupInfo.MaxNodeSize = int(*asg.MaxSize)
			}
			if asg.DesiredCapacity != nil {
				nodeGroupInfo.DesiredNodeSize = int(*asg.DesiredCapacity)
			}
		} else {
			cblogger.Warnf("Auto scaling group %s of node group %s (LifeState: %s) was not found; node sizes are left empty", asgId, node_group_id, health_status)
		}
	}

	nodes, err := tencent.DescribeClusterInstances(access_key, access_secret, region_id, cluster_id)
	if err != nil {
		err := fmt.Errorf("failed to Get Nodes :  %v", err)
		cblogger.Error(err)
		return nil, err
	}
	for _, node := range nodes.Response.InstanceSet {
		if node_group_id == derefString(node.NodePoolId) {
			if derefString(node.InstanceId) != "" {
				nodeGroupInfo.Nodes = append(nodeGroupInfo.Nodes, irs.IID{NameId: "", SystemId: *node.InstanceId})
			}
		}
	}

	// 2025-03-13 Changed to use StructToKeyValueList
	nodeGroupInfo.KeyValueList = irs.StructToKeyValueList(res.Response.NodePool)
	// add key value list

	nodeGroupInfo.KeyValueList = irs.StructToKeyValueList(*res.Response.NodePool)

	return nodeGroupInfo, nil
}

// isNodeGroupSubResourceUnavailableError reports whether err from DescribeLaunchConfigurations /
// DescribeAutoScalingGroups means the queried launch configuration or auto scaling group does
// not exist (yet). This is expected right after CreateClusterNodePool, which returns before
// TKE has finished provisioning the node pool's AS resources, and while a node pool is being
// deleted. Any other error (auth, throttling, internal error, ...) is not matched.
func isNodeGroupSubResourceUnavailableError(err error) bool {
	var sdkErr *tencentError.TencentCloudSDKError
	if !errors.As(err, &sdkErr) {
		return false
	}
	switch sdkErr.GetCode() {
	case "InvalidParameterValue", // observed: bare code returned for a not-yet-provisioned launch configuration
		"InvalidLaunchConfigurationId",
		"InvalidParameterValue.InvalidLaunchConfigurationId",
		"InvalidParameterValue.LaunchConfigurationNotFound",
		"ResourceNotFound.LaunchConfigurationIdNotFound",
		"InvalidParameterValue.InvalidAutoScalingGroupId",
		"ResourceNotFound.AutoScalingGroupIdNotFound":
		return true
	}
	return false
}

func derefString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefInt64(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func getCreateClusterRequest(clusterHandler *TencentClusterHandler, clusterInfo irs.ClusterInfo) (request *tke.CreateClusterRequest, err error) {

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("failed to Process getCreateClusterRequest() : %v\n\n%v", r, string(debug.Stack()))
			cblogger.Error(err)
		}
	}()

	// Read existing clusters' CIDRs directly from Tencent's typed response rather than
	// through clusterHandler.ListCluster()'s irs.ClusterInfo.KeyValueList: that list is
	// built by irs.StructToKeyValueList(), which only flattens one level, so a nested
	// field like ClusterNetworkSettings.ClusterCIDR never actually appears under a
	// "ClusterNetworkSettings.ClusterCIDR" key (nested structs are JSON-dumped under
	// their own top-level field name instead) — matching against that key would always
	// silently fail to find a used CIDR, and picking would always land on the first
	// pool candidate regardless of what's already in use.
	existingClusters, err := tencent.GetClusters(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region)
	if err != nil {
		err := fmt.Errorf("failed to List Cluster :  %v", err)
		cblogger.Error(err)
		return nil, err
	}

	usedClusterCIDRs := make(map[string]bool)
	usedServiceCIDRs := make(map[string]bool)
	if existingClusters.Response != nil {
		for _, cluster := range existingClusters.Response.Clusters {
			if cluster == nil || cluster.ClusterNetworkSettings == nil {
				continue
			}
			if cluster.ClusterNetworkSettings.ClusterCIDR != nil {
				usedClusterCIDRs[*cluster.ClusterNetworkSettings.ClusterCIDR] = true
			}
			if cluster.ClusterNetworkSettings.ServiceCIDR != nil {
				usedServiceCIDRs[*cluster.ClusterNetworkSettings.ServiceCIDR] = true
			}
		}
	}

	// 172.X.0.0/16: X Range:16, 17, ... , 31
	clusterCIDRCandidates := make([]string, 0, 16)
	for i := 16; i <= 31; i++ {
		clusterCIDRCandidates = append(clusterCIDRCandidates, fmt.Sprintf("172.%d.0.0/16", i))
	}
	clusterCIDR, err := pickUnusedCIDR(usedClusterCIDRs, clusterCIDRCandidates)
	if err != nil {
		err := fmt.Errorf("failed to Find an Unused ClusterCIDR :  %v", err)
		cblogger.Error(err)
		return nil, err
	}

	// 10.200.X.0/20: X Range:0, 16, 32, ... , 240 (16 blocks).
	// Tencent requires the ServiceCIDR mask to be between /17 and /27, so /16 (used for
	// ClusterCIDR above) is not valid here; /20 is used instead. A distinct first-two-octet
	// pool (10.200.x vs 172.x) is used so ServiceCIDR can never collide with a ClusterCIDR.
	serviceCIDRCandidates := make([]string, 0, 16)
	for i := 0; i <= 240; i += 16 {
		serviceCIDRCandidates = append(serviceCIDRCandidates, fmt.Sprintf("10.200.%d.0/20", i))
	}
	serviceCIDR, err := pickUnusedCIDR(usedServiceCIDRs, serviceCIDRCandidates)
	if err != nil {
		err := fmt.Errorf("failed to Find an Unused ServiceCIDR :  %v", err)
		cblogger.Error(err)
		return nil, err
	}

	request = tke.NewCreateClusterRequest()
	request.ClusterCIDRSettings = &tke.ClusterCIDRSettings{
		ClusterCIDR: common.StringPtr(clusterCIDR),
		ServiceCIDR: common.StringPtr(serviceCIDR),
	}

	// Tencent TKE's CreateCluster API has no field to attach a Security Group to the
	// cluster itself, and ClusterBasicSettings/ClusterNetworkSettings.SubnetId is only
	// honored for CiliumOverlay / CDC+VPC-CNI clusters (not the GR-mode clusters created
	// here), so it isn't a reliable way to recall an arbitrary Subnet either.
	// Both values are therefore round-tripped as structured cluster Tags (rather than
	// packed into ClusterDescription) and read back in getClusterInfo(). This avoids the
	// old free-text/regex approach entirely, including the historical bug where TKE
	// propagates ClusterDescription onto CVM tags during Auto Scaling scale-out and
	// certain characters (e.g. '#') broke RunInstances.
	var tags []*tke.Tag
	for _, inputTag := range clusterInfo.TagList {
		// Same propagation path as the '#' case above: an empty tag value is accepted
		// by TKE but makes the Auto Scaling scale-out call to RunInstances fail with
		// "tag value contains illegal characters", so the node group stays at 0 nodes.
		if inputTag.Value == "" {
			cblogger.Warnf("skip tag %q: an empty tag value would break node creation on scale-out", inputTag.Key)
			continue
		}
		tags = append(tags, &tke.Tag{
			Key:   common.StringPtr(inputTag.Key),
			Value: common.StringPtr(inputTag.Value),
		})
	}
	tags = append(tags,
		&tke.Tag{
			Key:   common.StringPtr(tagKeySecurityGroupID),
			Value: common.StringPtr(clusterInfo.Network.SecurityGroupIIDs[0].SystemId),
		},
		&tke.Tag{
			Key:   common.StringPtr(tagKeySubnetID),
			Value: common.StringPtr(clusterInfo.Network.SubnetIIDs[0].SystemId),
		},
	)

	request.ClusterBasicSettings = &tke.ClusterBasicSettings{
		ClusterName:    common.StringPtr(clusterInfo.IId.NameId),
		VpcId:          common.StringPtr(clusterInfo.Network.VpcIID.SystemId),
		ClusterVersion: common.StringPtr(clusterInfo.Version), // option, version: 1.22.5
		TagSpecification: []*tke.TagSpecification{{
			ResourceType: common.StringPtr("cluster"),
			Tags:         tags,
		}},
	}
	request.ClusterType = common.StringPtr("MANAGED_CLUSTER") //default value
	request.ClusterAdvancedSettings = &tke.ClusterAdvancedSettings{
		ContainerRuntime: common.StringPtr(defaultContainerRuntime),
	}

	return request, err
}

// pickUnusedCIDR returns the first entry of candidates that is not already recorded
// under keyValueKey in any of the given clusters' KeyValueList.
func pickUnusedCIDR(used map[string]bool, candidates []string) (string, error) {
	for _, cidr := range candidates {
		if !used[cidr] {
			return cidr, nil
		}
	}
	return "", fmt.Errorf("no unused CIDR block available among candidates %v", candidates)
}

func getNodeGroupRequest(clusterHandler *TencentClusterHandler, cluster_id string, nodeGroupReqInfo irs.NodeGroupInfo) (request *tke.CreateClusterNodePoolRequest, err error) {

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("failed to Process getNodeGroupRequest() : %v\n\n%v", r, string(debug.Stack()))
			cblogger.Error(err)
		}
	}()

	cluster, res := clusterHandler.GetCluster(irs.IID{SystemId: cluster_id})
	if res != nil {
		err := fmt.Errorf("failed to Get Cluster :  %v", err)
		cblogger.Error(err)
		return nil, res
	}
	vpc_id := cluster.Network.VpcIID.SystemId
	subnet_id := cluster.Network.SubnetIIDs[0].SystemId
	security_group_id := cluster.Network.SecurityGroupIIDs[0].SystemId
	disk_size, _ := strconv.ParseInt(nodeGroupReqInfo.RootDiskSize, 10, 64)

	strSystemDisk := ""
	switch {
	case nodeGroupReqInfo.RootDiskType == "" && disk_size == 0:
		strSystemDisk = ""
	case nodeGroupReqInfo.RootDiskType == "" && disk_size != 0:
		strSystemDisk = `"SystemDisk": { "DiskSize": %d },`
		strSystemDisk = fmt.Sprintf(strSystemDisk, disk_size)
	case nodeGroupReqInfo.RootDiskType != "" && disk_size == 0:
		strSystemDisk = `"SystemDisk": { "DiskType" : "%s" },`
		strSystemDisk = fmt.Sprintf(strSystemDisk, nodeGroupReqInfo.RootDiskType)
	default:
		strSystemDisk = `"SystemDisk": { "DiskType" : "%s", "DiskSize": %d },`
		strSystemDisk = fmt.Sprintf(strSystemDisk, nodeGroupReqInfo.RootDiskType, disk_size)
	}

	// '{"LaunchConfigurationName":"name","InstanceType":"S3.MEDIUM2","ImageId":"img-pi0ii46r"}'
	// "SystemDisk": { "DiskType" : "CLOUD_BSSD", "DiskSize": 50 },
	// Error occurs if ImageId is set, not set.
	launch_config_json_str := `{
		"InstanceType": "%s",
		"SecurityGroupIds": ["%s"],
		"LoginSettings": { "KeyIds" : ["%s"] },
		"InstanceChargeType": "POSTPAID_BY_HOUR",
		%s
		"InternetAccessible": {
			"InternetChargeType":"TRAFFIC_POSTPAID_BY_HOUR",
			"InternetMaxBandwidthOut": 1,
			"PublicIpAssigned": true
		}
	}`
	launch_config_json_str = fmt.Sprintf(launch_config_json_str, nodeGroupReqInfo.VMSpecName, security_group_id, nodeGroupReqInfo.KeyPairIID.SystemId, strSystemDisk)

	auto_scaling_group_json_str := `{
		"MinSize": %d,
		"MaxSize": %d,			
		"DesiredCapacity": %d,
		"VpcId": "%s",
		"SubnetIds": ["%s"]
	}`

	auto_scaling_group_json_str = fmt.Sprintf(auto_scaling_group_json_str, nodeGroupReqInfo.MinNodeSize, nodeGroupReqInfo.MaxNodeSize, nodeGroupReqInfo.DesiredNodeSize, vpc_id, subnet_id)

	request = tke.NewCreateClusterNodePoolRequest()
	request.Name = common.StringPtr(nodeGroupReqInfo.IId.NameId)
	request.ClusterId = common.StringPtr(cluster_id)
	request.LaunchConfigurePara = common.StringPtr(launch_config_json_str)
	request.AutoScalingGroupPara = common.StringPtr(auto_scaling_group_json_str)
	request.EnableAutoscale = common.BoolPtr(nodeGroupReqInfo.OnAutoScaling)
	request.InstanceAdvancedSettings = &tke.InstanceAdvancedSettings{}
	// List of registrable image names: https://www.tencentcloud.com/document/product/457/46750
	request.NodePoolOs = common.StringPtr(resolveNodePoolOs(nodeGroupReqInfo.ImageIID.SystemId)) // ex: "tlinux3.1x86_64"

	return request, err
}

// resolveNodePoolOs returns the TKE NodePoolOs for the requested NodeGroup image.
// An empty image or "default" (case-insensitive, as in the AWS/GCP drivers) means
// "no image" and resolves to defaultNodePoolOs. Without NodePoolOs, TKE falls back to
// "ubuntu16.04.1 LTSx86_64", on which the kubernetes-proxy pod behind the public endpoint
// never becomes ready on recent Kubernetes versions (the endpoint ends up CreateFailed or
// unreachable); "default" itself is not a valid NodePoolOs and TKE rejects it.
func resolveNodePoolOs(imageSystemId string) string {
	nodePoolOs := strings.TrimSpace(imageSystemId)
	if nodePoolOs == "" || strings.EqualFold(nodePoolOs, "default") {
		return defaultNodePoolOs
	}
	return nodePoolOs
}

func validateAtCreateCluster(clusterInfo irs.ClusterInfo) error {
	if clusterInfo.IId.NameId == "" {
		return fmt.Errorf("cluster name is required")
	}
	if clusterInfo.Network.VpcIID.SystemId == "" && clusterInfo.Network.VpcIID.NameId == "" {
		return fmt.Errorf("cannot identify VPC(IID=%s)", clusterInfo.Network.VpcIID)
	}
	if len(clusterInfo.Network.SubnetIIDs) < 1 {
		return fmt.Errorf("at least one Subnet must be specified")
	}
	if len(clusterInfo.Network.SecurityGroupIIDs) < 1 {
		return fmt.Errorf("at least one Security Group must be specified")
	}
	// CAUTION: Currently CB-Spider's Tencent PMKS Drivers does not support to create a cluster with nodegroups
	if len(clusterInfo.NodeGroupList) > 0 {
		return fmt.Errorf("node Group cannot be specified")
	}

	return nil
}

// validateClusterVersion checks the requested Kubernetes version against the versions
// Tencent TKE actually supports in the target region, and reports the supported list
// in the error message when the requested version is invalid.
func validateClusterVersion(clusterHandler *TencentClusterHandler, version string) error {
	if version == "" {
		return fmt.Errorf("cluster Version is required")
	}

	res, err := tencent.GetClusterVersions(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region)
	if err != nil {
		return fmt.Errorf("failed to Get Supported Cluster Versions :  %v", err)
	}
	if res == nil || res.Response == nil {
		return fmt.Errorf("failed to Get Supported Cluster Versions : empty response")
	}

	requested := strings.TrimPrefix(version, "v")
	supportedVersions := make([]string, 0, len(res.Response.VersionInstanceSet))
	for _, item := range res.Response.VersionInstanceSet {
		if item == nil || item.Version == nil || *item.Version == "" {
			continue
		}
		supported := strings.TrimPrefix(*item.Version, "v")
		supportedVersions = append(supportedVersions, supported)
		if supported == requested {
			return nil
		}
	}

	return fmt.Errorf("unsupported Cluster Version %q. Supported versions in region %q: %s", version, clusterHandler.RegionInfo.Region, strings.Join(supportedVersions, ", "))
}

func validateAtAddNodeGroup(clusterIID irs.IID, nodeGroupInfo irs.NodeGroupInfo) error {
	if clusterIID.SystemId == "" && clusterIID.NameId == "" {
		return fmt.Errorf("invalid Cluster IID")
	}
	if nodeGroupInfo.IId.NameId == "" {
		return fmt.Errorf("node Group name is required")
	}
	if nodeGroupInfo.MaxNodeSize < 1 {
		return fmt.Errorf("MaxNodeSize cannot be smaller than 1")
	}
	if nodeGroupInfo.MinNodeSize < 0 {
		return fmt.Errorf("MinNodeSize cannot be negative")
	}
	if nodeGroupInfo.DesiredNodeSize < 1 {
		return fmt.Errorf("DesiredNodeSize cannot be smaller than 1")
	}
	if nodeGroupInfo.MinNodeSize > nodeGroupInfo.MaxNodeSize ||
		nodeGroupInfo.DesiredNodeSize < nodeGroupInfo.MinNodeSize ||
		nodeGroupInfo.DesiredNodeSize > nodeGroupInfo.MaxNodeSize {
		return fmt.Errorf("DesiredNodeSize must be between MinNodeSize and MaxNodeSize")
	}
	if nodeGroupInfo.VMSpecName == "" {
		return fmt.Errorf("VM Spec Name is required")
	}

	return nil
}

func validateAtChangeNodeGroupScaling(clusterIID irs.IID, nodeGroupIID irs.IID, minNodeSize int, maxNodeSize int) error {
	if clusterIID.SystemId == "" && clusterIID.NameId == "" {
		return fmt.Errorf("invalid Cluster IID")
	}
	if nodeGroupIID.SystemId == "" && nodeGroupIID.NameId == "" {
		return fmt.Errorf("invalid Node Group IID")
	}
	if minNodeSize < 0 {
		return fmt.Errorf("MinNodeSize cannot be negative")
	}
	if maxNodeSize < 1 {
		return fmt.Errorf("MaxNodeSize cannot be smaller than 1")
	}
	if minNodeSize > maxNodeSize {
		return fmt.Errorf("MinNodeSize cannot exceed MaxNodeSize")
	}

	return nil
}

func (clusterHandler *TencentClusterHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID

	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, "ListIID", "GetClusters()")

	start := call.Start()
	res, err := tencent.GetClusters(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret, clusterHandler.RegionInfo.Region)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err := fmt.Errorf("failed to Get Clusters :  %v", err)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return iidList, err
	}
	calllogger.Debug(call.String(callLogInfo))

	for _, cluster := range res.Response.Clusters {
		iid := irs.IID{SystemId: *cluster.ClusterId}
		iidList = append(iidList, &iid)
	}
	return iidList, nil
}

// convertNodePoolLifeState maps a Tencent node pool LifeState to a Spider NodeGroupStatus.
// An unknown or empty state is Inactive, not Active, so that callers waiting for Active
// (e.g., after create) do not stop before the node pool is really ready.
func convertNodePoolLifeState(lifeState string) irs.NodeGroupStatus {
	switch strings.ToLower(lifeState) {
	case "normal":
		return irs.NodeGroupActive
	case "creating":
		return irs.NodeGroupCreating
	case "updating", "removing":
		return irs.NodeGroupUpdating
	case "deleting", "deleted":
		return irs.NodeGroupDeleting
	default:
		return irs.NodeGroupInactive
	}
}

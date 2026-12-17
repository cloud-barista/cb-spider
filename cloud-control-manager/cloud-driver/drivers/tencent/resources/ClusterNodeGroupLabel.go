// Kubernetes node labels and taints of a TKE node pool (optional NodeGroupLabelHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	tke "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/tke/v20180525"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

var _ irs.NodeGroupLabelHandler = (*TencentClusterHandler)(nil)

// TKE keeps the node labels and taints of a (regular) node pool in NodePool.Labels and NodePool.Taints
// (DescribeClusterNodePoolDetail) and changes them with ModifyClusterNodePool;
// IgnoreExistedNode=false also applies the change to the existing nodes.
// ModifyClusterNodePool returns only a RequestId, so the driver polls the node pool until it is
// normal again and shows the new values.
// The SDK sends an empty list as [] (its JSON encoder omits only nil, common/json OmitBehaviour=OmitNil);
// the API reference does not say whether [] clears the list (to be checked on TKE).
// ref: https://www.tencentcloud.com/document/api/457/38776 (ModifyClusterNodePool)
const (
	tencentNodePoolLifeStateNormal   = "normal"
	tencentNodePoolLifeStateDeleting = "deleting"
	tencentNodePoolLifeStateDeleted  = "deleted"
)

// Variables so that tests can shorten them.
var (
	tencentNodeGroupLabelWaitTimeout  = 15 * time.Minute
	tencentNodeGroupLabelWaitInterval = 10 * time.Second
)

// tencentManagedNodeLabelKey reports whether TKE manages a label or taint key: keys under the
// tencent.com and tencentcloud.com prefixes (e.g., tke.cloud.tencent.com/...).
// They are hidden from GetNodeGroupLabels and kept as they are by SetNodeGroupLabels.
func tencentManagedNodeLabelKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	i := strings.LastIndex(k, "/")
	if i < 0 {
		return false
	}
	prefix := k[:i]
	for _, domain := range []string{"tencent.com", "tencentcloud.com"} {
		if prefix == domain || strings.HasSuffix(prefix, "."+domain) {
			return true
		}
	}
	return false
}

// tencentTaintEffect converts a TKE taint effect to the Kubernetes spelling (empty means NoSchedule).
// An unknown effect is returned as it is.
func tencentTaintEffect(effect string) irs.NodeTaintEffect {
	switch strings.ToLower(strings.TrimSpace(effect)) {
	case "", "noschedule":
		return irs.NodeTaintNoSchedule
	case "prefernoschedule":
		return irs.NodeTaintPreferNoSchedule
	case "noexecute":
		return irs.NodeTaintNoExecute
	}
	return irs.NodeTaintEffect(effect)
}

func tencentSortedLabels(in []irs.KeyValue) []irs.KeyValue {
	out := append(make([]irs.KeyValue, 0, len(in)), in...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func tencentSortedTaints(in []irs.NodeTaint) []irs.NodeTaint {
	out := make([]irs.NodeTaint, 0, len(in))
	for _, t := range in {
		t.Effect = tencentTaintEffect(string(t.Effect))
		out = append(out, t)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Key != out[j].Key {
			return out[i].Key < out[j].Key
		}
		return out[i].Effect < out[j].Effect
	})
	return out
}

// tencentNodeGroupLabelInfo returns the user labels and taints of a node pool.
func tencentNodeGroupLabelInfo(pool *tke.NodePool) irs.NodeGroupLabelInfo {
	labels := []irs.KeyValue{}
	taints := []irs.NodeTaint{}
	if pool != nil {
		for _, l := range pool.Labels {
			if l == nil || tencentManagedNodeLabelKey(derefString(l.Name)) {
				continue
			}
			labels = append(labels, irs.KeyValue{Key: derefString(l.Name), Value: derefString(l.Value)})
		}
		for _, t := range pool.Taints {
			if t == nil || tencentManagedNodeLabelKey(derefString(t.Key)) {
				continue
			}
			taints = append(taints, irs.NodeTaint{Key: derefString(t.Key), Value: derefString(t.Value), Effect: tencentTaintEffect(derefString(t.Effect))})
		}
	}
	return irs.NodeGroupLabelInfo{
		Labels:          tencentSortedLabels(labels),
		Taints:          tencentSortedTaints(taints),
		ApplyScope:      irs.NodeGroupLabelApplyAllNodes,
		TaintsSupported: true,
	}
}

// tencentNodeGroupLabelsEqual reports whether the user labels and taints in info are the given ones.
func tencentNodeGroupLabelsEqual(info irs.NodeGroupLabelInfo, labels []irs.KeyValue, taints []irs.NodeTaint) bool {
	have, want := tencentSortedLabels(info.Labels), tencentSortedLabels(labels)
	if len(have) != len(want) {
		return false
	}
	for i := range have {
		if have[i] != want[i] {
			return false
		}
	}
	haveT, wantT := tencentSortedTaints(info.Taints), tencentSortedTaints(taints)
	if len(haveT) != len(wantT) {
		return false
	}
	for i := range haveT {
		if haveT[i] != wantT[i] {
			return false
		}
	}
	return true
}

// tencentNodeGroupLabelRequest builds the ModifyClusterNodePool request that replaces the user labels
// and taints of pool with the given ones and keeps the managed ones. Only Labels, Taints and
// IgnoreExistedNode=false are set; both lists are always sent, empty or not.
func tencentNodeGroupLabelRequest(clusterId, nodePoolId string, pool *tke.NodePool, labels []irs.KeyValue, taints []irs.NodeTaint) (*tke.ModifyClusterNodePoolRequest, error) {
	reqLabels := []*tke.Label{}
	reqTaints := []*tke.Taint{}
	if pool != nil {
		for _, l := range pool.Labels {
			if l != nil && tencentManagedNodeLabelKey(derefString(l.Name)) {
				reqLabels = append(reqLabels, &tke.Label{Name: common.StringPtr(derefString(l.Name)), Value: common.StringPtr(derefString(l.Value))})
			}
		}
		for _, t := range pool.Taints {
			if t != nil && tencentManagedNodeLabelKey(derefString(t.Key)) {
				reqTaints = append(reqTaints, &tke.Taint{Key: common.StringPtr(derefString(t.Key)), Value: common.StringPtr(derefString(t.Value)), Effect: common.StringPtr(derefString(t.Effect))})
			}
		}
	}
	for _, l := range tencentSortedLabels(labels) {
		if tencentManagedNodeLabelKey(l.Key) {
			return nil, fmt.Errorf("label key %q is reserved by TKE", l.Key)
		}
		reqLabels = append(reqLabels, &tke.Label{Name: common.StringPtr(l.Key), Value: common.StringPtr(l.Value)})
	}
	for _, t := range tencentSortedTaints(taints) {
		if tencentManagedNodeLabelKey(t.Key) {
			return nil, fmt.Errorf("taint key %q is reserved by TKE", t.Key)
		}
		reqTaints = append(reqTaints, &tke.Taint{Key: common.StringPtr(t.Key), Value: common.StringPtr(t.Value), Effect: common.StringPtr(string(t.Effect))})
	}

	request := tke.NewModifyClusterNodePoolRequest()
	request.ClusterId = common.StringPtr(clusterId)
	request.NodePoolId = common.StringPtr(nodePoolId)
	request.Labels = reqLabels
	request.Taints = reqTaints
	request.IgnoreExistedNode = common.BoolPtr(false)
	return request, nil
}

func (clusterHandler *TencentClusterHandler) describeNodePool(client *tke.Client, clusterId, nodePoolId string) (*tke.NodePool, error) {
	request := tke.NewDescribeClusterNodePoolDetailRequest()
	request.ClusterId = common.StringPtr(clusterId)
	request.NodePoolId = common.StringPtr(nodePoolId)
	response, err := client.DescribeClusterNodePoolDetail(request)
	if err != nil {
		return nil, err
	}
	if response.Response == nil || response.Response.NodePool == nil {
		return nil, fmt.Errorf("node pool %s has no detail", nodePoolId)
	}
	return response.Response.NodePool, nil
}

func (clusterHandler *TencentClusterHandler) GetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (irs.NodeGroupLabelInfo, error) {
	cblogger.Info("Tencent Cloud Driver: called GetNodeGroupLabels()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "GetNodeGroupLabels()")
	start := call.Start()

	client, err := clusterHandler.tkeClient()
	if err == nil {
		var pool *tke.NodePool
		if pool, err = clusterHandler.describeNodePool(client, clusterIID.SystemId, nodeGroupIID.SystemId); err == nil {
			LoggingInfo(callLogInfo, start)
			return tencentNodeGroupLabelInfo(pool), nil
		}
	}
	err = fmt.Errorf("failed to get node group labels: %w", err)
	cblogger.Error(err)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	LoggingError(callLogInfo, err)
	return irs.NodeGroupLabelInfo{}, err
}

func (clusterHandler *TencentClusterHandler) SetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID, labels []irs.KeyValue, taints []irs.NodeTaint) (irs.NodeGroupLabelInfo, error) {
	cblogger.Info("Tencent Cloud Driver: called SetNodeGroupLabels()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "SetNodeGroupLabels()")
	start := call.Start()
	fail := func(err error) (irs.NodeGroupLabelInfo, error) {
		err = fmt.Errorf("failed to set node group labels: %w", err)
		cblogger.Error(err)
		callLogInfo.ElapsedTime = call.Elapsed(start)
		LoggingError(callLogInfo, err)
		return irs.NodeGroupLabelInfo{}, err
	}
	clusterId, nodePoolId := clusterIID.SystemId, nodeGroupIID.SystemId

	client, err := clusterHandler.tkeClient()
	if err != nil {
		return fail(err)
	}
	pool, err := clusterHandler.describeNodePool(client, clusterId, nodePoolId)
	if err != nil {
		return fail(err)
	}
	current := tencentNodeGroupLabelInfo(pool)
	if tencentNodeGroupLabelsEqual(current, labels, taints) {
		cblogger.Infof("labels and taints of node pool %s are unchanged; nothing to do", nodePoolId)
		LoggingInfo(callLogInfo, start)
		return current, nil
	}

	request, err := tencentNodeGroupLabelRequest(clusterId, nodePoolId, pool, labels, taints)
	if err != nil {
		return fail(err)
	}
	response, err := client.ModifyClusterNodePool(request)
	if err != nil {
		return fail(err)
	}
	if response.Response != nil {
		cblogger.Infof("updating labels and taints of node pool %s (request %s)", nodePoolId, derefString(response.Response.RequestId))
	}

	// No operation to wait for: poll until the node pool is normal again with the new values.
	err = waitUntil(fmt.Sprintf("labels and taints of node pool %s to be updated", nodePoolId), tencentNodeGroupLabelWaitTimeout, tencentNodeGroupLabelWaitInterval, func() (bool, error) {
		p, err := clusterHandler.describeNodePool(client, clusterId, nodePoolId)
		if err != nil {
			return false, err
		}
		switch state := strings.ToLower(derefString(p.LifeState)); state {
		case tencentNodePoolLifeStateDeleting, tencentNodePoolLifeStateDeleted:
			return false, stopWaiting(fmt.Errorf("node pool %s is %s", nodePoolId, state))
		case tencentNodePoolLifeStateNormal:
			return tencentNodeGroupLabelsEqual(tencentNodeGroupLabelInfo(p), labels, taints), nil
		default:
			return false, nil
		}
	})
	if err != nil {
		return fail(err)
	}
	LoggingInfo(callLogInfo, start)
	return clusterHandler.GetNodeGroupLabels(clusterIID, nodeGroupIID)
}

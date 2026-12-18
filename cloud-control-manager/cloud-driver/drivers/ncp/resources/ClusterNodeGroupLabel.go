// Kubernetes node labels and taints of an NKS node pool (optional NodeGroupLabelHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	ncloud "github.com/NaverCloudPlatform/ncloud-sdk-go-v2/ncloud"
	vnks "github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vnks"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// NKS v2 keeps the Kubernetes labels and taints of a node pool in the node pool itself
// (GET /clusters/{uuid}/node-pool: nodePool[].labels, nodePool[].taints) and replaces each whole list with
// PUT /clusters/{uuid}/node-pool/{instanceNo}/labels  {"labels":[{"key","value"}]}
// PUT /clusters/{uuid}/node-pool/{instanceNo}/taints  {"taints":[{"key","value","effect"}]}
// The guide says the labels "are applied to all nodes in the NodePool"; taint effects use the Kubernetes spelling.
// ref: https://api.ncloud-docs.com/docs/en/nks-updatenodepoollabel
// ref: https://api.ncloud-docs.com/docs/en/nks-updatenodepooltaint
var _ irs.NodeGroupLabelHandler = (*NcpVpcClusterHandler)(nil)

const (
	ncpNodeGroupLabelApplyTimeout  = 15 * time.Minute
	ncpNodeGroupLabelApplyInterval = 15 * time.Second
)

// The driver sets no labels or taints itself (CreateCluster and AddNodeGroup send none). Keys under these
// prefixes (or their subdomains) belong to Kubernetes or NCP; they are hidden from the user and kept on Set.
var ncpManagedNodeLabelPrefixes = []string{"kubernetes.io", "k8s.io", "ncloud.com"}

// isNcpManagedNodeLabelKey reports whether a label or taint key belongs to Kubernetes or NCP.
func isNcpManagedNodeLabelKey(key string) bool {
	i := strings.LastIndex(key, "/")
	if i < 0 {
		return false
	}
	prefix := key[:i]
	for _, p := range ncpManagedNodeLabelPrefixes {
		if prefix == p || strings.HasSuffix(prefix, "."+p) {
			return true
		}
	}
	return false
}

// ncpTaintEffectToK8s maps an NKS taint effect to the Kubernetes spelling (NKS uses it already).
func ncpTaintEffectToK8s(effect string) (irs.NodeTaintEffect, error) {
	for _, e := range []irs.NodeTaintEffect{irs.NodeTaintNoSchedule, irs.NodeTaintPreferNoSchedule, irs.NodeTaintNoExecute} {
		if strings.EqualFold(effect, string(e)) {
			return e, nil
		}
	}
	return "", fmt.Errorf("unknown NKS taint effect %q", effect)
}

// ncpUserLabels returns the user labels of a node pool sorted by key.
func ncpUserLabels(labels []*vnks.NodePoolLabel) []irs.KeyValue {
	result := []irs.KeyValue{}
	for _, l := range labels {
		if l == nil || isNcpManagedNodeLabelKey(ncloud.StringValue(l.Key)) {
			continue
		}
		result = append(result, irs.KeyValue{Key: ncloud.StringValue(l.Key), Value: ncloud.StringValue(l.Value)})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Key < result[j].Key })
	return result
}

// ncpUserTaints returns the user taints of a node pool sorted by key and effect.
func ncpUserTaints(taints []*vnks.NodePoolTaint) ([]irs.NodeTaint, error) {
	result := []irs.NodeTaint{}
	for _, t := range taints {
		if t == nil || isNcpManagedNodeLabelKey(ncloud.StringValue(t.Key)) {
			continue
		}
		effect, err := ncpTaintEffectToK8s(ncloud.StringValue(t.Effect))
		if err != nil {
			return nil, err
		}
		result = append(result, irs.NodeTaint{Key: ncloud.StringValue(t.Key), Value: ncloud.StringValue(t.Value), Effect: effect})
	}
	sortNcpNodeTaints(result)
	return result, nil
}

func sortNcpNodeTaints(taints []irs.NodeTaint) {
	sort.Slice(taints, func(i, j int) bool {
		if taints[i].Key != taints[j].Key {
			return taints[i].Key < taints[j].Key
		}
		return taints[i].Effect < taints[j].Effect
	})
}

// ncpNodeGroupLabelInfo converts the labels and taints of a node pool.
func ncpNodeGroupLabelInfo(nodePool *vnks.NodePool) (irs.NodeGroupLabelInfo, error) {
	taints, err := ncpUserTaints(nodePool.Taints)
	if err != nil {
		return irs.NodeGroupLabelInfo{}, err
	}
	return irs.NodeGroupLabelInfo{
		Labels:          ncpUserLabels(nodePool.Labels),
		Taints:          taints,
		ApplyScope:      irs.NodeGroupLabelApplyAllNodes,
		TaintsSupported: true,
	}, nil
}

// ncpDesiredLabels returns the label list to PUT: the managed labels of the node pool and the given user labels.
func ncpDesiredLabels(current []*vnks.NodePoolLabel, labels []irs.KeyValue) ([]*vnks.NodePoolLabel, error) {
	result := make([]*vnks.NodePoolLabel, 0, len(current)+len(labels)) // never nil: an empty list removes all labels
	for _, l := range current {
		if l != nil && isNcpManagedNodeLabelKey(ncloud.StringValue(l.Key)) {
			result = append(result, &vnks.NodePoolLabel{Key: ncloud.String(ncloud.StringValue(l.Key)), Value: ncloud.String(ncloud.StringValue(l.Value))})
		}
	}
	for _, kv := range labels {
		if isNcpManagedNodeLabelKey(kv.Key) {
			return nil, fmt.Errorf("label key %q is managed by NKS or Kubernetes", kv.Key)
		}
		result = append(result, &vnks.NodePoolLabel{Key: ncloud.String(kv.Key), Value: ncloud.String(kv.Value)})
	}
	return result, nil
}

// ncpDesiredTaints returns the taint list to PUT: the managed taints of the node pool and the given user taints.
func ncpDesiredTaints(current []*vnks.NodePoolTaint, taints []irs.NodeTaint) ([]*vnks.NodePoolTaint, error) {
	result := make([]*vnks.NodePoolTaint, 0, len(current)+len(taints)) // never nil: an empty list removes all taints
	for _, t := range current {
		if t != nil && isNcpManagedNodeLabelKey(ncloud.StringValue(t.Key)) {
			result = append(result, ncpNodePoolTaint(ncloud.StringValue(t.Key), ncloud.StringValue(t.Value), ncloud.StringValue(t.Effect)))
		}
	}
	for _, t := range taints {
		if isNcpManagedNodeLabelKey(t.Key) {
			return nil, fmt.Errorf("taint key %q is managed by NKS or Kubernetes", t.Key)
		}
		if _, err := ncpTaintEffectToK8s(string(t.Effect)); err != nil {
			return nil, err
		}
		result = append(result, ncpNodePoolTaint(t.Key, t.Value, string(t.Effect)))
	}
	return result, nil
}

// ncpNodePoolTaint builds an NKS taint; an empty value is left out (the value is optional in NKS).
func ncpNodePoolTaint(key, value, effect string) *vnks.NodePoolTaint {
	t := &vnks.NodePoolTaint{Key: ncloud.String(key), Effect: ncloud.String(effect)}
	if value != "" {
		t.Value = ncloud.String(value)
	}
	return t
}

// ncpLabelsEqual reports whether two label lists hold the same key-value pairs, in any order.
func ncpLabelsEqual(a, b []*vnks.NodePoolLabel) bool {
	toSet := func(list []*vnks.NodePoolLabel) map[string]int {
		m := map[string]int{}
		for _, l := range list {
			if l != nil {
				m[ncloud.StringValue(l.Key)+"="+ncloud.StringValue(l.Value)]++
			}
		}
		return m
	}
	return ncpCountsEqual(toSet(a), toSet(b))
}

// ncpTaintsEqual reports whether two taint lists hold the same taints, in any order
// (a missing value equals an empty one; effects are compared without case).
func ncpTaintsEqual(a, b []*vnks.NodePoolTaint) bool {
	toSet := func(list []*vnks.NodePoolTaint) map[string]int {
		m := map[string]int{}
		for _, t := range list {
			if t != nil {
				m[ncloud.StringValue(t.Key)+"="+ncloud.StringValue(t.Value)+":"+strings.ToLower(ncloud.StringValue(t.Effect))]++
			}
		}
		return m
	}
	return ncpCountsEqual(toSet(a), toSet(b))
}

func ncpCountsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, n := range a {
		if b[k] != n {
			return false
		}
	}
	return true
}

// ncpNodePoolLabelsApplied tells whether NKS finished a label or taint change: the node pool is RUN,
// the cluster has no operation in progress, and the node pool shows the requested lists.
func ncpNodePoolLabelsApplied(clusterStatus string, nodePool *vnks.NodePool, labels []*vnks.NodePoolLabel, taints []*vnks.NodePoolTaint) bool {
	if nodePool == nil || clusterStatus == ncpClusterStatusWorking || ncloud.StringValue(nodePool.Status) != ncpNodePoolStatusRun {
		return false
	}
	return ncpLabelsEqual(nodePool.Labels, labels) && ncpTaintsEqual(nodePool.Taints, taints)
}

// ncpAPIError drops the response body of an NKS API error and keeps only its message:
// the body echoes the request context, including the IAM access key, which must not reach logs or callers.
func ncpAPIError(err error) error {
	if err == nil {
		return nil
	}
	s := err.Error()
	i := strings.Index(s, ", Body: ")
	if i < 0 {
		return err
	}
	head := s[:i]
	var body struct {
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(s[i+len(", Body: "):]), &body) == nil && body.Message != "" {
		return fmt.Errorf("%s: %s", head, body.Message)
	}
	return errors.New(head)
}

// ncpRetryOnServerError calls put again while NKS answers 5xx (it does so for a while after a previous
// node pool change has finished) until it succeeds, fails otherwise, or the deadline passes.
func ncpRetryOnServerError(deadline time.Time, interval time.Duration, put func() error) error {
	for {
		err := ncpAPIError(put())
		if err == nil || !strings.Contains(err.Error(), "Status: 5") || time.Now().Add(interval).After(deadline) {
			return err
		}
		cblogger.Infof("NKS is not ready for the change yet, retry in %v: %v", interval, err)
		time.Sleep(interval)
	}
}

// getLabelNodePool returns the node pool whose instanceNo is the node group SystemId.
func (nvch *NcpVpcClusterHandler) getLabelNodePool(clusterIID, nodeGroupIID irs.IID) (*vnks.NodePool, error) {
	if clusterIID.SystemId == "" || nodeGroupIID.SystemId == "" {
		return nil, fmt.Errorf("cluster and node group SystemId are required")
	}
	response, err := nvch.ClusterClient.V2Api.ClustersUuidNodePoolGet(nvch.Ctx, ncloud.String(clusterIID.SystemId))
	if err != nil {
		return nil, fmt.Errorf("cannot list the node pools of cluster %s: %w", clusterIID.SystemId, ncpAPIError(err))
	}
	if response != nil {
		for _, nodePool := range response.NodePool {
			if nodePool != nil && nodePool.InstanceNo != nil && fmt.Sprint(*nodePool.InstanceNo) == nodeGroupIID.SystemId {
				return nodePool, nil
			}
		}
	}
	return nil, fmt.Errorf("node pool %s not found", nodeGroupIID.SystemId)
}

func (nvch *NcpVpcClusterHandler) getClusterStatus(clusterIID irs.IID) (string, error) {
	response, err := nvch.ClusterClient.V2Api.ClustersUuidGet(nvch.Ctx, ncloud.String(clusterIID.SystemId))
	if err != nil {
		return "", ncpAPIError(err)
	}
	if response == nil || response.Cluster == nil {
		return "", fmt.Errorf("cluster %s not found", clusterIID.SystemId)
	}
	return ncloud.StringValue(response.Cluster.Status), nil
}

func (nvch *NcpVpcClusterHandler) GetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (_ irs.NodeGroupLabelInfo, retErr error) {
	hiscallInfo := GetCallLogScheme(nvch.RegionInfo.Zone, call.CLUSTER, nodeGroupIID.SystemId, "GetNodeGroupLabels()")
	start := call.Start()
	fail := func(err error) (irs.NodeGroupLabelInfo, error) {
		err = fmt.Errorf("failed to get node group labels: %w", err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.NodeGroupLabelInfo{}, err
	}
	defer func() {
		if r := recover(); r != nil {
			cblogger.Errorf("PANIC!!\n%v\n%v", r, string(debug.Stack()))
			_, retErr = fail(fmt.Errorf("unexpected panic: %v", r))
		}
	}()

	nodePool, err := nvch.getLabelNodePool(clusterIID, nodeGroupIID)
	if err != nil {
		return fail(err)
	}
	info, err := ncpNodeGroupLabelInfo(nodePool)
	if err != nil {
		return fail(err)
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

func (nvch *NcpVpcClusterHandler) SetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID, labels []irs.KeyValue, taints []irs.NodeTaint) (_ irs.NodeGroupLabelInfo, retErr error) {
	hiscallInfo := GetCallLogScheme(nvch.RegionInfo.Zone, call.CLUSTER, nodeGroupIID.SystemId, "SetNodeGroupLabels()")
	start := call.Start()
	fail := func(err error) (irs.NodeGroupLabelInfo, error) {
		err = fmt.Errorf("failed to set node group labels: %w", err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.NodeGroupLabelInfo{}, err
	}
	defer func() {
		if r := recover(); r != nil {
			cblogger.Errorf("PANIC!!\n%v\n%v", r, string(debug.Stack()))
			_, retErr = fail(fmt.Errorf("unexpected panic: %v", r))
		}
	}()

	nodePool, err := nvch.getLabelNodePool(clusterIID, nodeGroupIID)
	if err != nil {
		return fail(err)
	}
	desiredLabels, err := ncpDesiredLabels(nodePool.Labels, labels)
	if err != nil {
		return fail(err)
	}
	desiredTaints, err := ncpDesiredTaints(nodePool.Taints, taints)
	if err != nil {
		return fail(err)
	}
	labelsChanged := !ncpLabelsEqual(nodePool.Labels, desiredLabels)
	taintsChanged := !ncpTaintsEqual(nodePool.Taints, desiredTaints)

	// NKS runs one node pool operation at a time (the cluster is WORKING meanwhile),
	// so the taint change is sent after the label change has been applied.
	deadline := time.Now().Add(ncpNodeGroupLabelApplyTimeout)
	// withTaints=false: only the label change was sent, the taints may still be the old ones.
	wait := func(withTaints bool) error {
		// A read error while NKS applies the change is not final: the probe reports it as not done yet.
		what := fmt.Sprintf("node pool %s to show the accepted label and taint change", nodeGroupIID.SystemId)
		return ncpWaitUntil(what, time.Until(deadline), ncpNodeGroupLabelApplyInterval, func() (ncpWaitState, error) {
			np, err := nvch.getLabelNodePool(clusterIID, nodeGroupIID)
			if err != nil {
				return ncpWaitState{status: fmt.Sprintf("node pool not read: %v", err)}, nil
			}
			clusterStatus, err := nvch.getClusterStatus(clusterIID)
			if err != nil {
				return ncpWaitState{status: fmt.Sprintf("cluster not read: %v", err)}, nil
			}
			wantTaints := desiredTaints
			if !withTaints {
				wantTaints = np.Taints
			}
			if ncpNodePoolLabelsApplied(clusterStatus, np, desiredLabels, wantTaints) {
				nodePool = np
				return ncpWaitState{done: true}, nil
			}
			return ncpWaitState{status: fmt.Sprintf("node pool %s, cluster %s", ncloud.StringValue(np.Status), clusterStatus)}, nil
		})
	}

	if labelsChanged {
		if err := ncpRetryOnServerError(deadline, ncpNodeGroupLabelApplyInterval, func() error {
			_, err := nvch.ClusterClient.V2Api.ClustersUuidNodePoolInstanceNoLabelsPut(nvch.Ctx,
				&vnks.UpdateNodepoolLabelDto{Labels: desiredLabels},
				ncloud.String(clusterIID.SystemId), ncloud.String(nodeGroupIID.SystemId))
			return err
		}); err != nil {
			return fail(fmt.Errorf("cannot update the labels of node pool %s: %w", nodeGroupIID.SystemId, err))
		}
		if err := wait(false); err != nil {
			return fail(err)
		}
	}
	if taintsChanged {
		if err := ncpRetryOnServerError(deadline, ncpNodeGroupLabelApplyInterval, func() error {
			_, err := nvch.ClusterClient.V2Api.ClustersUuidNodePoolInstanceNoTaintsPut(nvch.Ctx,
				&vnks.UpdateNodepoolTaintDto{Taints: desiredTaints},
				ncloud.String(clusterIID.SystemId), ncloud.String(nodeGroupIID.SystemId))
			return err
		}); err != nil {
			return fail(fmt.Errorf("cannot update the taints of node pool %s: %w", nodeGroupIID.SystemId, err))
		}
		if err := wait(true); err != nil {
			return fail(err)
		}
	}

	info, err := ncpNodeGroupLabelInfo(nodePool)
	if err != nil {
		return fail(err)
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

// Kubernetes node labels of an NKS node group (optional NodeGroupLabelHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"encoding/json"
	"fmt"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	nhnsdk "github.com/cloud-barista/nhncloud-sdk-go"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// NKS keeps the Kubernetes labels of a worker node group in the node group label k8s_node_labels
// (a string in GET /v1/clusters/{cluster}/nodegroups/{nodegroup}: labels.k8s_node_labels) and replaces them with
// PATCH /v1/clusters/{cluster}/nodegroups/{nodegroup}  {"type":"k8s_node_labels","k8s_node_labels":{"k":"v",...}}
// (at most 20 labels). A change reaches only the nodes created after it.
// NKS also has a taint feature (user guide: up to 30 per node group, applied when a node is initialized),
// but the public API documents no field to read or set taints, so the driver reports TaintsSupported=false.
// ref: https://docs.nhncloud.com/en/Container/NKS/en/public-api/ (Change Kubernetes Label Configuration of a Node Group)
// ref: https://docs.nhncloud.com/en/Container/NKS/en/user-guide/ (Kubernetes Label Configuration, Kubernetes Taint Configuration)
var _ irs.NodeGroupLabelHandler = (*NhnCloudClusterHandler)(nil)

const (
	nhnLabelsK8sNodeLabels = "k8s_node_labels"
	nhnK8sNodeLabelsMax    = 20

	nhnNodeGroupLabelApplyTimeout  = 15 * time.Minute
	nhnNodeGroupLabelApplyInterval = 10 * time.Second
)

// NKS forbids these label key prefixes for users (user guide); keys under them (or their subdomains) are
// NKS's or Kubernetes'. They are hidden from the user and kept on Set.
var nhnManagedNodeLabelPrefixes = []string{"kubernetes.io", "k8s.io", "magnum.openstack.org"}

// isNhnManagedNodeLabelKey reports whether a label key belongs to Kubernetes or NKS.
func isNhnManagedNodeLabelKey(key string) bool {
	i := strings.LastIndex(key, "/")
	if i < 0 {
		return false
	}
	prefix := key[:i]
	for _, p := range nhnManagedNodeLabelPrefixes {
		if prefix == p || strings.HasSuffix(prefix, "."+p) {
			return true
		}
	}
	return false
}

// nhnParseK8sNodeLabels parses the node group label k8s_node_labels. The API guide documents it only as a
// string, while the update API takes an object, so both a JSON object and "k1=v1,k2=v2" are accepted.
// Kubernetes label keys and values cannot hold '=', ',', ';' or ':', so the split is unambiguous.
func nhnParseK8sNodeLabels(raw string) (map[string]string, error) {
	raw = strings.TrimSpace(raw)
	result := map[string]string{}
	if raw == "" || raw == "{}" {
		return result, nil
	}
	if strings.HasPrefix(raw, "{") {
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, fmt.Errorf("cannot parse k8s_node_labels %q: %w", raw, err)
		}
		for k, v := range m {
			switch value := v.(type) {
			case string:
				result[k] = value
			case nil:
				result[k] = ""
			default:
				result[k] = fmt.Sprint(value)
			}
		}
		return result, nil
	}
	for _, pair := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' }) {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		i := strings.IndexAny(pair, "=:")
		if i <= 0 {
			return nil, fmt.Errorf("cannot parse k8s_node_labels %q: %q is not a key=value pair", raw, pair)
		}
		result[strings.TrimSpace(pair[:i])] = strings.TrimSpace(pair[i+1:])
	}
	return result, nil
}

// nhnUserLabels returns the user labels sorted by key.
func nhnUserLabels(labels map[string]string) []irs.KeyValue {
	result := []irs.KeyValue{}
	for k, v := range labels {
		if isNhnManagedNodeLabelKey(k) {
			continue
		}
		result = append(result, irs.KeyValue{Key: k, Value: v})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Key < result[j].Key })
	return result
}

// nhnDesiredK8sNodeLabels returns the k8s_node_labels object to PATCH: the managed labels of the node group
// and the given user labels.
func nhnDesiredK8sNodeLabels(current map[string]string, labels []irs.KeyValue) (map[string]string, error) {
	result := map[string]string{} // never nil: an empty object removes all labels
	for k, v := range current {
		if isNhnManagedNodeLabelKey(k) {
			result[k] = v
		}
	}
	for _, kv := range labels {
		if isNhnManagedNodeLabelKey(kv.Key) {
			return nil, fmt.Errorf("label key %q is managed by NKS or Kubernetes", kv.Key)
		}
		result[kv.Key] = kv.Value
	}
	if len(result) > nhnK8sNodeLabelsMax {
		return nil, fmt.Errorf("NKS accepts at most %d Kubernetes labels per node group, %d given", nhnK8sNodeLabelsMax, len(result))
	}
	return result, nil
}

func nhnLabelMapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if w, ok := b[k]; !ok || w != v {
			return false
		}
	}
	return true
}

func nhnNodeGroupLabelInfo(labels map[string]string) irs.NodeGroupLabelInfo {
	return irs.NodeGroupLabelInfo{
		Labels:          nhnUserLabels(labels),
		Taints:          []irs.NodeTaint{},
		ApplyScope:      irs.NodeGroupLabelApplyNewNodes,
		TaintsSupported: false,
	}
}

// nhnLabelChangeState tells how far NKS got with a k8s_node_labels change, from the node group and cluster status.
// done: NKS shows the labels and no update is in progress. failed: an update that started after the
// PATCH ended in a FAILED status.
func nhnLabelChangeState(nodeGroupStatus, clusterStatus string, labelsMatch, sawInProgress bool) (done, inProgress, failed bool) {
	inProgress = strings.HasSuffix(nodeGroupStatus, "_IN_PROGRESS") || strings.HasSuffix(clusterStatus, "_IN_PROGRESS")
	if inProgress {
		return false, true, false
	}
	if sawInProgress && (strings.HasSuffix(nodeGroupStatus, "_FAILED") || strings.HasSuffix(clusterStatus, "_FAILED")) {
		return false, false, true
	}
	return labelsMatch, false, false
}

// nhnPatchK8sNodeLabels sends the NKS node group label change (not in the SDK, whose Update is a Magnum JSON patch).
func nhnPatchK8sNodeLabels(scCluster *nhnsdk.ServiceClient, clusterId, nodeGroupId string, labels map[string]string) error {
	body := map[string]interface{}{
		"type":                 nhnLabelsK8sNodeLabels,
		nhnLabelsK8sNodeLabels: labels,
	}
	var result struct {
		UUID string `json:"uuid"`
	}
	_, err := scCluster.Patch(scCluster.ServiceURL("clusters", clusterId, "nodegroups", nodeGroupId), body, &result,
		&nhnsdk.RequestOpts{OkCodes: []int{200, 202}})
	return err
}

// readNodeGroupLabels returns the cluster and node group ids, the node group labels and statuses.
func (nch *NhnCloudClusterHandler) readNodeGroupLabels(clusterIID, nodeGroupIID irs.IID) (clusterId, nodeGroupId string, labels map[string]string, nodeGroupStatus, clusterStatus, statusReason string, err error) {
	cluster, err := nhnGetRawCluster(nch.ClusterClient, clusterIID)
	if err != nil {
		return "", "", nil, "", "", "", err
	}
	nodeGroup, err := nhnGetRawNodeGroup(nch.ClusterClient, cluster.UUID, nodeGroupIID)
	if err != nil {
		return "", "", nil, "", "", "", err
	}
	if nodeGroup.Name == masterNodeGroup {
		return "", "", nil, "", "", "", fmt.Errorf("%w: node group %s is the control plane", irs.ErrNodeGroupLabelsNotSupported, nodeGroup.Name)
	}
	labels, err = nhnParseK8sNodeLabels(nodeGroup.Labels[nhnLabelsK8sNodeLabels])
	if err != nil {
		return "", "", nil, "", "", "", err
	}
	return cluster.UUID, nodeGroup.UUID, labels, nodeGroup.Status, cluster.Status, nodeGroup.StatusReason, nil
}

func (nch *NhnCloudClusterHandler) GetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (_ irs.NodeGroupLabelInfo, retErr error) {
	hiscallInfo := getCallLogScheme(nch.RegionInfo.Region, call.CLUSTER, nodeGroupIID.NameId, "GetNodeGroupLabels()")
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

	_, _, labels, _, _, _, err := nch.readNodeGroupLabels(clusterIID, nodeGroupIID)
	if err != nil {
		return fail(err)
	}
	LoggingInfo(hiscallInfo, start)
	return nhnNodeGroupLabelInfo(labels), nil
}

func (nch *NhnCloudClusterHandler) SetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID, labels []irs.KeyValue, taints []irs.NodeTaint) (_ irs.NodeGroupLabelInfo, retErr error) {
	hiscallInfo := getCallLogScheme(nch.RegionInfo.Region, call.CLUSTER, nodeGroupIID.NameId, "SetNodeGroupLabels()")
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

	if len(taints) > 0 {
		return fail(fmt.Errorf("%w: the NKS API has no field for node group taints", irs.ErrNodeGroupLabelsNotSupported))
	}
	clusterId, nodeGroupId, current, _, _, _, err := nch.readNodeGroupLabels(clusterIID, nodeGroupIID)
	if err != nil {
		return fail(err)
	}
	desired, err := nhnDesiredK8sNodeLabels(current, labels)
	if err != nil {
		return fail(err)
	}
	if nhnLabelMapsEqual(current, desired) {
		LoggingInfo(hiscallInfo, start)
		return nhnNodeGroupLabelInfo(current), nil
	}

	if err := nhnPatchK8sNodeLabels(nch.ClusterClient, clusterId, nodeGroupId, desired); err != nil {
		return fail(fmt.Errorf("cannot change the Kubernetes labels of node group %s: %w", nodeGroupId, err))
	}

	// NKS applies the change asynchronously (event NODEGROUP_UPDATE_K8S_NODE_LABELS); wait until the node group
	// shows the labels and neither the node group nor the cluster has an update in progress.
	deadline := time.Now().Add(nhnNodeGroupLabelApplyTimeout)
	sawInProgress := false
	lastState := ""
	for {
		_, _, got, ngStatus, clStatus, reason, err := nch.readNodeGroupLabels(irs.IID{SystemId: clusterId}, irs.IID{SystemId: nodeGroupId})
		if err != nil {
			lastState = err.Error()
			cblogger.Infof("node group %s: %v", nodeGroupId, err)
		} else {
			lastState = fmt.Sprintf("node group %s, cluster %s", ngStatus, clStatus)
			done, inProgress, failed := nhnLabelChangeState(ngStatus, clStatus, nhnLabelMapsEqual(got, desired), sawInProgress)
			sawInProgress = sawInProgress || inProgress
			if failed {
				return fail(fmt.Errorf("NKS did not apply the change (%s): %s", lastState, reason))
			}
			if done {
				LoggingInfo(hiscallInfo, start)
				return nhnNodeGroupLabelInfo(got), nil
			}
		}
		if time.Now().After(deadline) {
			return fail(fmt.Errorf("the change was accepted, but NKS did not show it within %v (%s)", nhnNodeGroupLabelApplyTimeout, lastState))
		}
		cblogger.Infof("Wait until node group %s shows the Kubernetes labels (%s)", nodeGroupId, lastState)
		time.Sleep(nhnNodeGroupLabelApplyInterval)
	}
}

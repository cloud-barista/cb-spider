// Kubernetes node labels and taints of an ACK node pool (optional NodeGroupLabelHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	cs2015 "github.com/alibabacloud-go/cs-20151215/v4/client"
	openapi "github.com/alibabacloud-go/darabonba-openapi/v2/client"
	"github.com/alibabacloud-go/tea/dara"
	"github.com/alibabacloud-go/tea/tea"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

var _ irs.NodeGroupLabelHandler = (*AlibabaClusterHandler)(nil)

// ACK keeps the node labels and taints of a node pool in kubernetes_config (DescribeClusterNodePoolDetail)
// and changes them with ModifyClusterNodePool; update_nodes=true also applies the change to the
// existing nodes of the node pool (a task, whose ID the response gives).
// At most 20 labels; label keys cannot start with aliyun or acs: (ACK reserves them).
// Effects are spelled as in Kubernetes (NoSchedule, NoExecute, PreferNoSchedule; default NoSchedule).
// ref: https://www.alibabacloud.com/help/en/ack/ack-managed-and-ack-dedicated/developer-reference/api-cs-2015-12-15-modifyclusternodepool
//
// The SDK request (cs-20151215) tags labels and taints with omitempty, so an empty list is not sent
// at all and ACK keeps the old ones. To remove the last label or taint, the request is sent with
// CallApi and an explicit empty list, with the same parameters the SDK uses.
const aliNodePoolMaxLabels = 20

// Variables so that tests can shorten them.
var (
	aliNodeGroupLabelWaitTimeout  = 15 * time.Minute
	aliNodeGroupLabelWaitInterval = 10 * time.Second
)

// aliManagedNodeLabelKey reports whether ACK manages a label or taint key: keys starting with aliyun
// or acs: (ACK rejects them from users) and keys under the alibabacloud.com and aliyun.com prefixes.
// They are hidden from GetNodeGroupLabels and kept as they are by SetNodeGroupLabels.
func aliManagedNodeLabelKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if strings.HasPrefix(k, "aliyun") || strings.HasPrefix(k, "acs:") {
		return true
	}
	if i := strings.LastIndex(k, "/"); i >= 0 {
		prefix := k[:i]
		for _, domain := range []string{"alibabacloud.com", "aliyun.com"} {
			if prefix == domain || strings.HasSuffix(prefix, "."+domain) {
				return true
			}
		}
	}
	return false
}

// aliTaintEffect converts an ACK taint effect to the Kubernetes spelling (ACK's default is NoSchedule).
// An unknown effect is returned as it is.
func aliTaintEffect(effect string) irs.NodeTaintEffect {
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

func aliSortedLabels(in []irs.KeyValue) []irs.KeyValue {
	out := append(make([]irs.KeyValue, 0, len(in)), in...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func aliSortedTaints(in []irs.NodeTaint) []irs.NodeTaint {
	out := make([]irs.NodeTaint, 0, len(in))
	for _, t := range in {
		t.Effect = aliTaintEffect(string(t.Effect))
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

// aliNodeGroupLabelInfo returns the user labels and taints of a node pool's kubernetes_config.
func aliNodeGroupLabelInfo(cfg *cs2015.DescribeClusterNodePoolDetailResponseBodyKubernetesConfig) irs.NodeGroupLabelInfo {
	labels := []irs.KeyValue{}
	taints := []irs.NodeTaint{}
	if cfg != nil {
		for _, l := range cfg.Labels {
			if l == nil || aliManagedNodeLabelKey(tea.StringValue(l.Key)) {
				continue
			}
			labels = append(labels, irs.KeyValue{Key: tea.StringValue(l.Key), Value: tea.StringValue(l.Value)})
		}
		for _, t := range cfg.Taints {
			if t == nil || aliManagedNodeLabelKey(tea.StringValue(t.Key)) {
				continue
			}
			taints = append(taints, irs.NodeTaint{Key: tea.StringValue(t.Key), Value: tea.StringValue(t.Value), Effect: aliTaintEffect(tea.StringValue(t.Effect))})
		}
	}
	return irs.NodeGroupLabelInfo{
		Labels:          aliSortedLabels(labels),
		Taints:          aliSortedTaints(taints),
		ApplyScope:      irs.NodeGroupLabelApplyAllNodes,
		TaintsSupported: true,
	}
}

// aliNodeGroupLabelsEqual reports whether the user labels and taints in info are the given ones.
func aliNodeGroupLabelsEqual(info irs.NodeGroupLabelInfo, labels []irs.KeyValue, taints []irs.NodeTaint) bool {
	have, want := aliSortedLabels(info.Labels), aliSortedLabels(labels)
	if len(have) != len(want) {
		return false
	}
	for i := range have {
		if have[i] != want[i] {
			return false
		}
	}
	haveT, wantT := aliSortedTaints(info.Taints), aliSortedTaints(taints)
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

// aliNodeGroupLabelBody builds the ModifyClusterNodePool body that replaces the user labels and taints
// with the given ones and keeps the managed ones of cfg. Only kubernetes_config.labels,
// kubernetes_config.taints and update_nodes are sent; both lists are always present, empty or not.
func aliNodeGroupLabelBody(cfg *cs2015.DescribeClusterNodePoolDetailResponseBodyKubernetesConfig, labels []irs.KeyValue, taints []irs.NodeTaint) (map[string]interface{}, error) {
	bodyLabels := []interface{}{}
	bodyTaints := []interface{}{}
	if cfg != nil {
		for _, l := range cfg.Labels {
			if l != nil && aliManagedNodeLabelKey(tea.StringValue(l.Key)) {
				bodyLabels = append(bodyLabels, map[string]interface{}{"key": tea.StringValue(l.Key), "value": tea.StringValue(l.Value)})
			}
		}
		for _, t := range cfg.Taints {
			if t != nil && aliManagedNodeLabelKey(tea.StringValue(t.Key)) {
				bodyTaints = append(bodyTaints, map[string]interface{}{"key": tea.StringValue(t.Key), "value": tea.StringValue(t.Value), "effect": tea.StringValue(t.Effect)})
			}
		}
	}
	for _, l := range aliSortedLabels(labels) {
		if aliManagedNodeLabelKey(l.Key) {
			return nil, fmt.Errorf("label key %q is reserved by ACK", l.Key)
		}
		bodyLabels = append(bodyLabels, map[string]interface{}{"key": l.Key, "value": l.Value})
	}
	for _, t := range aliSortedTaints(taints) {
		if aliManagedNodeLabelKey(t.Key) {
			return nil, fmt.Errorf("taint key %q is reserved by ACK", t.Key)
		}
		bodyTaints = append(bodyTaints, map[string]interface{}{"key": t.Key, "value": t.Value, "effect": string(t.Effect)})
	}
	if len(bodyLabels) > aliNodePoolMaxLabels {
		return nil, fmt.Errorf("a node pool takes at most %d labels in ACK, got %d (including %d managed by ACK)", aliNodePoolMaxLabels, len(bodyLabels), len(bodyLabels)-len(labels))
	}
	return map[string]interface{}{
		"kubernetes_config": map[string]interface{}{
			"labels": bodyLabels,
			"taints": bodyTaints,
		},
		"update_nodes": true,
	}, nil
}

// aliModifyClusterNodePoolRaw calls ModifyClusterNodePool with the given body (see above why not the
// typed SDK request) and returns the task ID.
func aliModifyClusterNodePoolRaw(csClient *cs2015.Client, clusterId, nodepoolId string, body map[string]interface{}) (string, error) {
	params := &openapi.Params{
		Action:      tea.String("ModifyClusterNodePool"),
		Version:     tea.String("2015-12-15"),
		Protocol:    tea.String("HTTPS"),
		Pathname:    tea.String("/clusters/" + url.PathEscape(clusterId) + "/nodepools/" + url.PathEscape(nodepoolId)),
		Method:      tea.String("PUT"),
		AuthType:    tea.String("AK"),
		Style:       tea.String("ROA"),
		ReqBodyType: tea.String("json"),
		BodyType:    tea.String("json"),
	}
	request := &openapi.OpenApiRequest{Headers: map[string]*string{}, Body: body}
	result, err := csClient.CallApi(params, request, &dara.RuntimeOptions{})
	if err != nil {
		return "", err
	}
	response := &cs2015.ModifyClusterNodePoolResponse{}
	if err := tea.Convert(result, response); err != nil {
		return "", fmt.Errorf("invalid ModifyClusterNodePool response: %w", err)
	}
	if response.Body == nil {
		return "", nil
	}
	return tea.StringValue(response.Body.TaskId), nil
}

func (ach *AlibabaClusterHandler) GetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (irs.NodeGroupLabelInfo, error) {
	hiscallInfo := GetCallLogScheme(ach.RegionInfo, call.CLUSTER, clusterIID.NameId, "GetNodeGroupLabels()")
	start := call.Start()
	nodepool, err := aliDescribeClusterNodePoolDetail(ach.CsClient, clusterIID.SystemId, nodeGroupIID.SystemId)
	if err == nil && nodepool == nil {
		err = fmt.Errorf("node pool %s has no detail", nodeGroupIID.SystemId)
	}
	if err != nil {
		err = fmt.Errorf("failed to get node group labels: %w", err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.NodeGroupLabelInfo{}, err
	}
	LoggingInfo(hiscallInfo, start)
	return aliNodeGroupLabelInfo(nodepool.KubernetesConfig), nil
}

func (ach *AlibabaClusterHandler) SetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID, labels []irs.KeyValue, taints []irs.NodeTaint) (irs.NodeGroupLabelInfo, error) {
	hiscallInfo := GetCallLogScheme(ach.RegionInfo, call.CLUSTER, clusterIID.NameId, "SetNodeGroupLabels()")
	start := call.Start()
	fail := func(err error) (irs.NodeGroupLabelInfo, error) {
		err = fmt.Errorf("failed to set node group labels: %w", err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.NodeGroupLabelInfo{}, err
	}
	clusterId, nodepoolId := clusterIID.SystemId, nodeGroupIID.SystemId

	nodepool, err := aliDescribeClusterNodePoolDetail(ach.CsClient, clusterId, nodepoolId)
	if err != nil {
		return fail(err)
	}
	if nodepool == nil {
		return fail(fmt.Errorf("node pool %s has no detail", nodepoolId))
	}
	current := aliNodeGroupLabelInfo(nodepool.KubernetesConfig)
	if aliNodeGroupLabelsEqual(current, labels, taints) {
		cblogger.Infof("labels and taints of node pool %s are unchanged; nothing to do", nodepoolId)
		LoggingInfo(hiscallInfo, start)
		return current, nil
	}

	body, err := aliNodeGroupLabelBody(nodepool.KubernetesConfig, labels, taints)
	if err != nil {
		return fail(err)
	}
	taskId, err := aliModifyClusterNodePoolRaw(ach.CsClient, clusterId, nodepoolId, body)
	if err != nil {
		return fail(err)
	}
	cblogger.Infof("updating labels and taints of node pool %s (task %s)", nodepoolId, taskId)

	// Wait for the task (it updates the existing nodes), then for the node pool to be active with the new values.
	taskDone := taskId == ""
	err = waitUntil(fmt.Sprintf("labels and taints of node pool %s are updated", nodepoolId), aliNodeGroupLabelWaitTimeout, aliNodeGroupLabelWaitInterval, func() (bool, error) {
		if !taskDone {
			task, err := ach.CsClient.DescribeTaskInfo(tea.String(taskId))
			if err != nil {
				return false, err
			}
			if task == nil || task.Body == nil {
				return false, fmt.Errorf("task %s has no information", taskId)
			}
			state := strings.ToLower(tea.StringValue(task.Body.State))
			switch {
			case state == "success":
				taskDone = true
			case strings.HasPrefix(state, "fail") || strings.HasPrefix(state, "cancel"):
				err := fmt.Errorf("task %s is %s", taskId, state)
				if e := task.Body.Error; e != nil {
					err = fmt.Errorf("%w: %s: %s", err, tea.StringValue(e.Code), tea.StringValue(e.Message))
				}
				return false, stopWaiting(err)
			default:
				return false, nil
			}
		}
		np, err := aliDescribeClusterNodePoolDetail(ach.CsClient, clusterId, nodepoolId)
		if err != nil {
			return false, err
		}
		if np == nil || np.Status == nil || tea.StringValue(np.Status.State) != nodepoolStatusActive {
			return false, nil
		}
		return aliNodeGroupLabelsEqual(aliNodeGroupLabelInfo(np.KubernetesConfig), labels, taints), nil
	})
	if err != nil {
		return fail(err)
	}
	LoggingInfo(hiscallInfo, start)
	return ach.GetNodeGroupLabels(clusterIID, nodeGroupIID)
}

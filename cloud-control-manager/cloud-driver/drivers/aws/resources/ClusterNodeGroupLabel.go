// Kubernetes node labels and taints of an EKS managed node group (optional NodeGroupLabelHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/eks"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

var _ irs.NodeGroupLabelHandler = (*AwsClusterHandler)(nil)

const (
	eksNodeGroupLabelUpdateTimeout  = 15 * time.Minute
	eksNodeGroupLabelUpdateInterval = 10 * time.Second
)

// The labels and taints of a managed node group (DescribeNodegroup labels/taints) are only the ones
// given through the EKS API; the labels EKS puts on the nodes itself (eks.amazonaws.com/nodegroup, ...)
// are not listed there. This driver sets none (AddNodeGroup sends no labels or taints).
// Keys under these prefixes are still treated as not the user's, in case EKS or Kubernetes reports them.
var eksManagedNodeLabelPrefixes = []string{"eks.amazonaws.com/", "kubernetes.io/", "k8s.io/"}

// isEKSManagedNodeLabelKey reports whether a label or taint key belongs to EKS or Kubernetes
// (prefix eks.amazonaws.com, kubernetes.io, k8s.io or a subdomain of the last two).
func isEKSManagedNodeLabelKey(key string) bool {
	i := strings.LastIndex(key, "/")
	if i < 0 {
		return false
	}
	prefix := key[:i+1]
	for _, p := range eksManagedNodeLabelPrefixes {
		if prefix == p || (p != "eks.amazonaws.com/" && strings.HasSuffix(prefix, "."+p)) {
			return true
		}
	}
	return false
}

// eksTaintEffectToK8s maps an EKS taint effect (NO_SCHEDULE, ...) to the Kubernetes spelling.
func eksTaintEffectToK8s(effect string) (irs.NodeTaintEffect, error) {
	switch effect {
	case eks.TaintEffectNoSchedule:
		return irs.NodeTaintNoSchedule, nil
	case eks.TaintEffectPreferNoSchedule:
		return irs.NodeTaintPreferNoSchedule, nil
	case eks.TaintEffectNoExecute:
		return irs.NodeTaintNoExecute, nil
	}
	return "", fmt.Errorf("unknown EKS taint effect %q", effect)
}

// k8sTaintEffectToEKS maps a Kubernetes taint effect to the EKS spelling.
func k8sTaintEffectToEKS(effect irs.NodeTaintEffect) (string, error) {
	switch effect {
	case irs.NodeTaintNoSchedule:
		return eks.TaintEffectNoSchedule, nil
	case irs.NodeTaintPreferNoSchedule:
		return eks.TaintEffectPreferNoSchedule, nil
	case irs.NodeTaintNoExecute:
		return eks.TaintEffectNoExecute, nil
	}
	return "", fmt.Errorf("unknown taint effect %q", effect)
}

// eksUserLabels returns the user labels of a node group sorted by key.
func eksUserLabels(labels map[string]*string) []irs.KeyValue {
	result := []irs.KeyValue{}
	for k, v := range labels {
		if isEKSManagedNodeLabelKey(k) {
			continue
		}
		result = append(result, irs.KeyValue{Key: k, Value: aws.StringValue(v)})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Key < result[j].Key })
	return result
}

// eksUserTaints returns the user taints of a node group in Kubernetes spelling, sorted by key and effect.
func eksUserTaints(taints []*eks.Taint) ([]irs.NodeTaint, error) {
	result := []irs.NodeTaint{}
	for _, t := range taints {
		if t == nil || isEKSManagedNodeLabelKey(aws.StringValue(t.Key)) {
			continue
		}
		effect, err := eksTaintEffectToK8s(aws.StringValue(t.Effect))
		if err != nil {
			return nil, err
		}
		result = append(result, irs.NodeTaint{Key: aws.StringValue(t.Key), Value: aws.StringValue(t.Value), Effect: effect})
	}
	sortNodeTaints(result)
	return result, nil
}

func sortNodeTaints(taints []irs.NodeTaint) {
	sort.Slice(taints, func(i, j int) bool {
		if taints[i].Key != taints[j].Key {
			return taints[i].Key < taints[j].Key
		}
		return taints[i].Effect < taints[j].Effect
	})
}

// eksNodeGroupLabelInfo converts the labels and taints of a DescribeNodegroup result.
func eksNodeGroupLabelInfo(labels map[string]*string, taints []*eks.Taint) (irs.NodeGroupLabelInfo, error) {
	userTaints, err := eksUserTaints(taints)
	if err != nil {
		return irs.NodeGroupLabelInfo{}, err
	}
	return irs.NodeGroupLabelInfo{
		Labels: eksUserLabels(labels),
		Taints: userTaints,
		// UpdateNodegroupConfig changes the labels and taints of the running nodes as well.
		ApplyScope:      irs.NodeGroupLabelApplyAllNodes,
		TaintsSupported: true,
	}, nil
}

// checkEKSUserNodeLabelKeys rejects keys that this driver treats as managed by EKS or Kubernetes:
// they would not show up in GetNodeGroupLabels.
func checkEKSUserNodeLabelKeys(labels []irs.KeyValue, taints []irs.NodeTaint) error {
	for _, kv := range labels {
		if isEKSManagedNodeLabelKey(kv.Key) {
			return fmt.Errorf("label key %q uses a prefix that EKS or Kubernetes manages", kv.Key)
		}
	}
	for _, t := range taints {
		if isEKSManagedNodeLabelKey(t.Key) {
			return fmt.Errorf("taint key %q uses a prefix that EKS or Kubernetes manages", t.Key)
		}
	}
	return nil
}

// eksNodeGroupLabelDelta computes the UpdateNodegroupConfig payloads that turn the current user labels
// and taints into the desired ones. Managed labels and taints are left out, so they are kept.
// A taint is identified by key and effect; a changed value is an add-or-update.
// A nil payload means no change of that kind.
func eksNodeGroupLabelDelta(currentLabels map[string]*string, currentTaints []*eks.Taint,
	labels []irs.KeyValue, taints []irs.NodeTaint) (*eks.UpdateLabelsPayload, *eks.UpdateTaintsPayload, error) {

	var labelPayload *eks.UpdateLabelsPayload
	desiredLabels := map[string]string{}
	for _, kv := range labels {
		desiredLabels[kv.Key] = kv.Value
	}
	addLabels := map[string]*string{}
	var removeLabels []*string
	for _, kv := range eksUserLabels(currentLabels) {
		if _, ok := desiredLabels[kv.Key]; !ok {
			removeLabels = append(removeLabels, aws.String(kv.Key))
		}
	}
	for _, kv := range labels {
		cur, ok := currentLabels[kv.Key]
		if !ok || aws.StringValue(cur) != kv.Value {
			addLabels[kv.Key] = aws.String(kv.Value)
		}
	}
	if len(addLabels) > 0 || len(removeLabels) > 0 {
		labelPayload = &eks.UpdateLabelsPayload{}
		if len(addLabels) > 0 {
			labelPayload.AddOrUpdateLabels = addLabels
		}
		if len(removeLabels) > 0 {
			labelPayload.RemoveLabels = removeLabels
		}
	}

	type taintID struct {
		key    string
		effect string
	}
	current := map[taintID]*eks.Taint{}
	for _, t := range currentTaints {
		if t == nil || isEKSManagedNodeLabelKey(aws.StringValue(t.Key)) {
			continue
		}
		current[taintID{aws.StringValue(t.Key), aws.StringValue(t.Effect)}] = t
	}
	desired := map[taintID]bool{}
	var addTaints, removeTaints []*eks.Taint
	sortedTaints := append([]irs.NodeTaint(nil), taints...)
	sortNodeTaints(sortedTaints)
	for _, t := range sortedTaints {
		effect, err := k8sTaintEffectToEKS(t.Effect)
		if err != nil {
			return nil, nil, err
		}
		id := taintID{t.Key, effect}
		desired[id] = true
		if cur, ok := current[id]; ok && aws.StringValue(cur.Value) == t.Value {
			continue
		}
		taint := &eks.Taint{Key: aws.String(t.Key), Effect: aws.String(effect)}
		if t.Value != "" {
			taint.Value = aws.String(t.Value)
		}
		addTaints = append(addTaints, taint)
	}
	for _, t := range currentTaints {
		if t == nil || isEKSManagedNodeLabelKey(aws.StringValue(t.Key)) {
			continue
		}
		if !desired[taintID{aws.StringValue(t.Key), aws.StringValue(t.Effect)}] {
			removeTaints = append(removeTaints, &eks.Taint{Key: t.Key, Value: t.Value, Effect: t.Effect})
		}
	}
	var taintPayload *eks.UpdateTaintsPayload
	if len(addTaints) > 0 || len(removeTaints) > 0 {
		taintPayload = &eks.UpdateTaintsPayload{AddOrUpdateTaints: addTaints, RemoveTaints: removeTaints}
	}
	return labelPayload, taintPayload, nil
}

func (ClusterHandler *AwsClusterHandler) describeNodegroupForLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (*eks.Nodegroup, error) {
	result, err := ClusterHandler.Client.DescribeNodegroup(&eks.DescribeNodegroupInput{
		ClusterName:   aws.String(clusterIID.SystemId),
		NodegroupName: aws.String(nodeGroupIID.SystemId),
	})
	if err != nil {
		return nil, err
	}
	if result.Nodegroup == nil {
		return nil, fmt.Errorf("node group %s of cluster %s has no description", nodeGroupIID.SystemId, clusterIID.SystemId)
	}
	return result.Nodegroup, nil
}

// GetNodeGroupLabels returns the user labels and taints of an EKS managed node group.
func (ClusterHandler *AwsClusterHandler) GetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (irs.NodeGroupLabelInfo, error) {
	hiscallInfo := GetCallLogScheme(ClusterHandler.Region, call.CLUSTER, clusterIID.NameId, "GetNodeGroupLabels()")
	start := call.Start()

	nodegroup, err := ClusterHandler.describeNodegroupForLabels(clusterIID, nodeGroupIID)
	if err != nil {
		getErr := fmt.Errorf("failed to get labels of node group %s: %w", nodeGroupIID.SystemId, err)
		cblogger.Error(getErr)
		LoggingError(hiscallInfo, getErr)
		return irs.NodeGroupLabelInfo{}, getErr
	}
	info, err := eksNodeGroupLabelInfo(nodegroup.Labels, nodegroup.Taints)
	if err != nil {
		getErr := fmt.Errorf("failed to get labels of node group %s: %w", nodeGroupIID.SystemId, err)
		cblogger.Error(getErr)
		LoggingError(hiscallInfo, getErr)
		return irs.NodeGroupLabelInfo{}, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

// SetNodeGroupLabels replaces the user labels and taints of an EKS managed node group with
// UpdateNodegroupConfig, waits for the update, and returns the labels and taints read back.
func (ClusterHandler *AwsClusterHandler) SetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID, labels []irs.KeyValue, taints []irs.NodeTaint) (irs.NodeGroupLabelInfo, error) {
	hiscallInfo := GetCallLogScheme(ClusterHandler.Region, call.CLUSTER, clusterIID.NameId, "SetNodeGroupLabels()")
	start := call.Start()

	fail := func(err error) (irs.NodeGroupLabelInfo, error) {
		setErr := fmt.Errorf("failed to set labels of node group %s: %w", nodeGroupIID.SystemId, err)
		cblogger.Error(setErr)
		LoggingError(hiscallInfo, setErr)
		return irs.NodeGroupLabelInfo{}, setErr
	}

	if err := checkEKSUserNodeLabelKeys(labels, taints); err != nil {
		return fail(err)
	}
	nodegroup, err := ClusterHandler.describeNodegroupForLabels(clusterIID, nodeGroupIID)
	if err != nil {
		return fail(err)
	}
	labelPayload, taintPayload, err := eksNodeGroupLabelDelta(nodegroup.Labels, nodegroup.Taints, labels, taints)
	if err != nil {
		return fail(err)
	}
	if labelPayload == nil && taintPayload == nil {
		info, err := eksNodeGroupLabelInfo(nodegroup.Labels, nodegroup.Taints)
		if err != nil {
			return fail(err)
		}
		LoggingInfo(hiscallInfo, start)
		return info, nil
	}

	result, err := ClusterHandler.Client.UpdateNodegroupConfig(&eks.UpdateNodegroupConfigInput{
		ClusterName:   aws.String(clusterIID.SystemId),
		NodegroupName: aws.String(nodeGroupIID.SystemId),
		Labels:        labelPayload,
		Taints:        taintPayload,
	})
	if err != nil {
		// EKS accepts one update at a time, and none while the node group is being created.
		if isEKSResourceInUse(err) {
			err = fmt.Errorf("node group is being created or updated; retry after it becomes Active: %w", err)
		}
		return fail(err)
	}
	if result.Update == nil || result.Update.Id == nil {
		return fail(errors.New("UpdateNodegroupConfig returned no update id"))
	}

	if err := ClusterHandler.waitNodegroupLabelUpdate(clusterIID.SystemId, nodeGroupIID.SystemId, aws.StringValue(result.Update.Id),
		eksNodeGroupLabelUpdateTimeout, eksNodeGroupLabelUpdateInterval); err != nil {
		return fail(err)
	}

	nodegroup, err = ClusterHandler.describeNodegroupForLabels(clusterIID, nodeGroupIID)
	if err != nil {
		return fail(err)
	}
	info, err := eksNodeGroupLabelInfo(nodegroup.Labels, nodegroup.Taints)
	if err != nil {
		return fail(err)
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

// waitNodegroupLabelUpdate polls DescribeUpdate until the update ends or the timeout passes.
// A label or taint update rolls out to every node, so it can take longer than a scaling update.
func (ClusterHandler *AwsClusterHandler) waitNodegroupLabelUpdate(clusterName, nodegroupName, updateID string, timeout, interval time.Duration) error {
	input := &eks.DescribeUpdateInput{
		Name:          aws.String(clusterName),
		NodegroupName: aws.String(nodegroupName),
		UpdateId:      aws.String(updateID),
	}
	deadline := time.Now().Add(timeout)
	for {
		result, err := ClusterHandler.Client.DescribeUpdate(input)
		if err != nil {
			return fmt.Errorf("failed to describe update %s: %w", updateID, err)
		}
		if result.Update != nil {
			switch aws.StringValue(result.Update.Status) {
			case eks.UpdateStatusSuccessful:
				return nil
			case eks.UpdateStatusFailed, eks.UpdateStatusCancelled:
				var reasons []string
				for _, e := range result.Update.Errors {
					reasons = append(reasons, fmt.Sprintf("%s: %s", aws.StringValue(e.ErrorCode), aws.StringValue(e.ErrorMessage)))
				}
				return fmt.Errorf("update %s %s: %s", updateID, aws.StringValue(result.Update.Status), strings.Join(reasons, "; "))
			}
		}
		if time.Now().Add(interval).After(deadline) {
			return fmt.Errorf("update %s did not finish within %v", updateID, timeout)
		}
		time.Sleep(interval)
	}
}

// Kubernetes node labels and taints of a GKE node pool (optional NodeGroupLabelHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	container "google.golang.org/api/container/v1"
	"google.golang.org/api/googleapi"
)

var _ irs.NodeGroupLabelHandler = (*GCPClusterHandler)(nil)

// GKE puts the node labels and taints of nodeConfig.labels and nodeConfig.taints on every node of
// the pool. NodePools.Update with labels or taints replaces the whole map or list and updates the
// existing nodes in place, so a change reaches all nodes.
// ref: https://cloud.google.com/kubernetes-engine/docs/how-to/update-existing-nodepools
var (
	gkeNodeGroupLabelWaitTimeout  = 15 * time.Minute
	gkeNodeGroupLabelPollInterval = 10 * time.Second
)

// gkeManagedKeyPrefixes are label and taint key prefixes that GKE itself puts on node pools
// (e.g. nvidia.com/gpu for GPU pools, sandbox.gke.io/runtime for GKE Sandbox).
var gkeManagedKeyPrefixes = []string{"cloud.google.com/", "nvidia.com/gpu", "sandbox.gke.io/", "components.gke.io/", "node.gke.io/"}

// gkeManagedLabel reports whether the node label is managed by GKE or this driver.
// The driver keeps the KeyPair SystemId of the node group in the "keypair" label.
func gkeManagedLabel(key string) bool {
	return key == GCP_PMKS_KEYPAIR_KEY || gkeManagedKey(key)
}

func gkeManagedKey(key string) bool {
	for _, p := range gkeManagedKeyPrefixes {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

func gkeTaintEffectToK8s(effect string) (irs.NodeTaintEffect, bool) {
	switch effect {
	case "NO_SCHEDULE":
		return irs.NodeTaintNoSchedule, true
	case "PREFER_NO_SCHEDULE":
		return irs.NodeTaintPreferNoSchedule, true
	case "NO_EXECUTE":
		return irs.NodeTaintNoExecute, true
	}
	return "", false
}

func gkeTaintEffectFromK8s(effect irs.NodeTaintEffect) (string, error) {
	switch effect {
	case irs.NodeTaintNoSchedule:
		return "NO_SCHEDULE", nil
	case irs.NodeTaintPreferNoSchedule:
		return "PREFER_NO_SCHEDULE", nil
	case irs.NodeTaintNoExecute:
		return "NO_EXECUTE", nil
	}
	return "", fmt.Errorf("invalid taint effect %q", effect)
}

// gkeSplitLabels separates the node pool labels into user labels (sorted by key) and the managed ones.
func gkeSplitLabels(labels map[string]string) ([]irs.KeyValue, map[string]string) {
	user := []irs.KeyValue{}
	managed := map[string]string{}
	for k, v := range labels {
		if gkeManagedLabel(k) {
			managed[k] = v
			continue
		}
		user = append(user, irs.KeyValue{Key: k, Value: v})
	}
	sort.Slice(user, func(i, j int) bool { return user[i].Key < user[j].Key })
	return user, managed
}

// gkeSplitTaints separates the node pool taints into user taints (Kubernetes spelling, sorted) and
// the ones to keep as they are: managed keys and effects this driver does not know.
func gkeSplitTaints(taints []*container.NodeTaint) ([]irs.NodeTaint, []*container.NodeTaint) {
	user := []irs.NodeTaint{}
	kept := []*container.NodeTaint{}
	for _, t := range taints {
		if t == nil {
			continue
		}
		effect, ok := gkeTaintEffectToK8s(t.Effect)
		if !ok || gkeManagedKey(t.Key) {
			kept = append(kept, t)
			continue
		}
		user = append(user, irs.NodeTaint{Key: t.Key, Value: t.Value, Effect: effect})
	}
	gkeSortTaints(user)
	return user, kept
}

func gkeSortTaints(taints []irs.NodeTaint) {
	sort.Slice(taints, func(i, j int) bool {
		if taints[i].Key != taints[j].Key {
			return taints[i].Key < taints[j].Key
		}
		if taints[i].Effect != taints[j].Effect {
			return taints[i].Effect < taints[j].Effect
		}
		return taints[i].Value < taints[j].Value
	})
}

// gkeDesiredLabels returns the full label map to send: the managed labels plus the given user labels.
func gkeDesiredLabels(current map[string]string, labels []irs.KeyValue) (map[string]string, error) {
	_, desired := gkeSplitLabels(current)
	for _, kv := range labels {
		if gkeManagedLabel(kv.Key) {
			return nil, fmt.Errorf("label key %q is managed by GKE or CB-Spider", kv.Key)
		}
		desired[kv.Key] = kv.Value
	}
	return desired, nil
}

// gkeDesiredTaints returns the full taint list to send: the kept taints plus the given user taints.
func gkeDesiredTaints(current []*container.NodeTaint, taints []irs.NodeTaint) ([]*container.NodeTaint, error) {
	_, kept := gkeSplitTaints(current)
	desired := append([]*container.NodeTaint{}, kept...)
	for _, t := range taints {
		if gkeManagedKey(t.Key) {
			return nil, fmt.Errorf("taint key %q is managed by GKE", t.Key)
		}
		effect, err := gkeTaintEffectFromK8s(t.Effect)
		if err != nil {
			return nil, err
		}
		desired = append(desired, &container.NodeTaint{Key: t.Key, Value: t.Value, Effect: effect})
	}
	return desired, nil
}

func gkeLabelsEqual(a, b map[string]string) bool {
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

func gkeTaintsEqual(a, b []*container.NodeTaint) bool {
	key := func(ts []*container.NodeTaint) []string {
		out := []string{}
		for _, t := range ts {
			if t != nil {
				out = append(out, t.Key+"\x00"+t.Value+"\x00"+t.Effect)
			}
		}
		sort.Strings(out)
		return out
	}
	ka, kb := key(a), key(b)
	if len(ka) != len(kb) {
		return false
	}
	for i := range ka {
		if ka[i] != kb[i] {
			return false
		}
	}
	return true
}

func gkeNodeGroupLabelInfo(nodePool *container.NodePool) irs.NodeGroupLabelInfo {
	info := irs.NodeGroupLabelInfo{
		Labels:          []irs.KeyValue{},
		Taints:          []irs.NodeTaint{},
		ApplyScope:      irs.NodeGroupLabelApplyAllNodes,
		TaintsSupported: true,
	}
	if nodePool != nil && nodePool.Config != nil {
		info.Labels, _ = gkeSplitLabels(nodePool.Config.Labels)
		info.Taints, _ = gkeSplitTaints(nodePool.Config.Taints)
	}
	return info
}

// gkeUpdateError makes the error of a node pool update say when the cluster or node pool is busy
// with another operation (GKE allows one operation at a time).
func gkeUpdateError(what, nodePool string, err error) error {
	var apiErr *googleapi.Error
	if errors.As(err, &apiErr) {
		msg := strings.ToLower(apiErr.Message)
		if apiErr.Code == http.StatusConflict || strings.Contains(msg, "incompatible operation") || (strings.Contains(msg, "operation") && strings.Contains(msg, "in progress")) {
			return fmt.Errorf("failed to update %s of node pool %s: the cluster or node pool is busy with another operation, retry later: %w", what, nodePool, err)
		}
	}
	return fmt.Errorf("failed to update %s of node pool %s: %w", what, nodePool, err)
}

// waitGKENodePoolOperation waits until the GKE operation is done and returns its error.
func waitGKENodePoolOperation(client *container.Service, project, zone, opName string, timeout, interval time.Duration) error {
	name := opName
	if !strings.HasPrefix(name, "projects/") {
		name = "projects/" + project + "/locations/" + zone + "/operations/" + opName
	}
	deadline := time.Now().Add(timeout)
	for {
		op, err := client.Projects.Locations.Operations.Get(name).Do()
		if err != nil {
			return fmt.Errorf("failed to get GKE operation %s: %w", opName, err)
		}
		if done, opErr := containerOperationResult(op); done {
			return opErr
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the GKE operation %s did not finish within %s", opName, timeout)
		}
		time.Sleep(interval)
	}
}

func (ClusterHandler *GCPClusterHandler) getNodePoolForLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (*container.NodePool, error) {
	hiscallInfo := GetCallLogScheme(ClusterHandler.Region, call.CLUSTER, clusterIID.NameId, "NodePools.Get()")
	parent := getParentNodePoolsAtContainer(ClusterHandler.Credential.ProjectID, ClusterHandler.Region.Zone, clusterIID.NameId, nodeGroupIID.NameId)
	start := call.Start()
	nodePool, err := ClusterHandler.ContainerClient.Projects.Locations.Clusters.NodePools.Get(parent).Do()
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err = fmt.Errorf("failed to get node pool %s of cluster %s: %w", nodeGroupIID.NameId, clusterIID.NameId, err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	LoggingInfo(hiscallInfo, start)
	return nodePool, nil
}

func (ClusterHandler *GCPClusterHandler) GetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (irs.NodeGroupLabelInfo, error) {
	nodePool, err := ClusterHandler.getNodePoolForLabels(clusterIID, nodeGroupIID)
	if err != nil {
		return irs.NodeGroupLabelInfo{}, err
	}
	return gkeNodeGroupLabelInfo(nodePool), nil
}

// updateNodePool sends one NodePools.Update and waits for its operation.
func (ClusterHandler *GCPClusterHandler) updateNodePool(clusterIID irs.IID, nodeGroupIID irs.IID, what string, rb *container.UpdateNodePoolRequest) error {
	projectID := ClusterHandler.Credential.ProjectID
	zone := ClusterHandler.Region.Zone
	parent := getParentNodePoolsAtContainer(projectID, zone, clusterIID.NameId, nodeGroupIID.NameId)

	hiscallInfo := GetCallLogScheme(ClusterHandler.Region, call.CLUSTER, clusterIID.NameId, "NodePools.Update("+what+")")
	start := call.Start()
	op, err := ClusterHandler.ContainerClient.Projects.Locations.Clusters.NodePools.Update(parent, rb).Do()
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err = gkeUpdateError(what, nodeGroupIID.NameId, err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return err
	}
	LoggingInfo(hiscallInfo, start)

	if err := waitGKENodePoolOperation(ClusterHandler.ContainerClient, projectID, zone, op.Name, gkeNodeGroupLabelWaitTimeout, gkeNodeGroupLabelPollInterval); err != nil {
		err = fmt.Errorf("failed to update %s of node pool %s: %w", what, nodeGroupIID.NameId, err)
		cblogger.Error(err)
		return err
	}
	return nil
}

// SetNodeGroupLabels replaces the user labels and taints of the node pool. Labels and taints are sent
// in two NodePools.Update calls, one after the other, each waiting for its operation, because GKE
// takes one kind of change per update request.
func (ClusterHandler *GCPClusterHandler) SetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID, labels []irs.KeyValue, taints []irs.NodeTaint) (irs.NodeGroupLabelInfo, error) {
	nodePool, err := ClusterHandler.getNodePoolForLabels(clusterIID, nodeGroupIID)
	if err != nil {
		return irs.NodeGroupLabelInfo{}, err
	}
	var currentLabels map[string]string
	var currentTaints []*container.NodeTaint
	if nodePool.Config != nil {
		currentLabels = nodePool.Config.Labels
		currentTaints = nodePool.Config.Taints
	}

	desiredLabels, err := gkeDesiredLabels(currentLabels, labels)
	if err != nil {
		return irs.NodeGroupLabelInfo{}, fmt.Errorf("failed to set node group labels: %w", err)
	}
	desiredTaints, err := gkeDesiredTaints(currentTaints, taints)
	if err != nil {
		return irs.NodeGroupLabelInfo{}, fmt.Errorf("failed to set node group taints: %w", err)
	}

	labelsChanged := !gkeLabelsEqual(currentLabels, desiredLabels)
	taintsChanged := !gkeTaintsEqual(currentTaints, desiredTaints)
	if !labelsChanged && !taintsChanged {
		return gkeNodeGroupLabelInfo(nodePool), nil
	}

	if labelsChanged {
		rb := &container.UpdateNodePoolRequest{
			Labels: &container.NodeLabels{Labels: desiredLabels, ForceSendFields: []string{"Labels"}},
		}
		if err := ClusterHandler.updateNodePool(clusterIID, nodeGroupIID, "labels", rb); err != nil {
			return irs.NodeGroupLabelInfo{}, err
		}
	}
	if taintsChanged {
		rb := &container.UpdateNodePoolRequest{
			Taints: &container.NodeTaints{Taints: desiredTaints, ForceSendFields: []string{"Taints"}},
		}
		if err := ClusterHandler.updateNodePool(clusterIID, nodeGroupIID, "taints", rb); err != nil {
			return irs.NodeGroupLabelInfo{}, err
		}
	}

	return ClusterHandler.GetNodeGroupLabels(clusterIID, nodeGroupIID)
}

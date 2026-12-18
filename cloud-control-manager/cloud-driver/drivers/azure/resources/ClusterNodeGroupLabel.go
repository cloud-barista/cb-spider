// Kubernetes node labels and taints of an AKS agent pool (optional NodeGroupLabelHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

var _ irs.NodeGroupLabelHandler = (*AzureClusterHandler)(nil)

const (
	aksNodeGroupLabelUpdateTimeout  = 15 * time.Minute
	aksNodeGroupLabelUpdateInterval = 10 * time.Second
)

// AKS puts its own labels and taints into an agent pool's nodeLabels/nodeTaints under the reserved
// prefix kubernetes.azure.com (e.g., kubernetes.azure.com/scalesetpriority=spot:NoSchedule on a spot pool).
// They are kept on update and not shown. Kubernetes' own prefixes are treated the same way.
// This driver itself sets no labels or taints on an agent pool.
// ref: https://learn.microsoft.com/en-us/azure/aks/use-labels#reserved-system-labels
var aksManagedNodeLabelPrefixes = []string{"kubernetes.azure.com/", "kubernetes.io/", "k8s.io/"}

// isAKSManagedNodeLabelKey reports whether a label or taint key belongs to AKS or Kubernetes
// (prefix kubernetes.azure.com, kubernetes.io, k8s.io or a subdomain of one of them).
func isAKSManagedNodeLabelKey(key string) bool {
	i := strings.LastIndex(key, "/")
	if i < 0 {
		return false
	}
	prefix := key[:i+1]
	for _, p := range aksManagedNodeLabelPrefixes {
		if prefix == p || strings.HasSuffix(prefix, "."+p) {
			return true
		}
	}
	return false
}

// parseAKSTaint parses an AKS taint string: "key=value:Effect" or "key:Effect".
func parseAKSTaint(s string) (irs.NodeTaint, error) {
	s = strings.TrimSpace(s)
	i := strings.LastIndex(s, ":")
	if i <= 0 || i == len(s)-1 {
		return irs.NodeTaint{}, fmt.Errorf("invalid AKS taint %q: want key[=value]:effect", s)
	}
	keyValue, effectStr := strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
	var effect irs.NodeTaintEffect
	for _, e := range []irs.NodeTaintEffect{irs.NodeTaintNoSchedule, irs.NodeTaintPreferNoSchedule, irs.NodeTaintNoExecute} {
		if strings.EqualFold(effectStr, string(e)) {
			effect = e
			break
		}
	}
	if effect == "" {
		return irs.NodeTaint{}, fmt.Errorf("invalid AKS taint %q: unknown effect %q", s, effectStr)
	}
	key, value := keyValue, ""
	if j := strings.Index(keyValue, "="); j >= 0 {
		key, value = strings.TrimSpace(keyValue[:j]), strings.TrimSpace(keyValue[j+1:])
	}
	if key == "" {
		return irs.NodeTaint{}, fmt.Errorf("invalid AKS taint %q: empty key", s)
	}
	return irs.NodeTaint{Key: key, Value: value, Effect: effect}, nil
}

// formatAKSTaint formats a taint as AKS expects it: "key=value:Effect", or "key:Effect" without a value.
func formatAKSTaint(t irs.NodeTaint) string {
	if t.Value == "" {
		return t.Key + ":" + string(t.Effect)
	}
	return t.Key + "=" + t.Value + ":" + string(t.Effect)
}

func aksSortNodeTaints(taints []irs.NodeTaint) {
	sort.Slice(taints, func(i, j int) bool {
		if taints[i].Key != taints[j].Key {
			return taints[i].Key < taints[j].Key
		}
		return taints[i].Effect < taints[j].Effect
	})
}

// aksSplitNodeLabels splits an agent pool's nodeLabels into the user labels (sorted by key) and
// the managed ones.
func aksSplitNodeLabels(nodeLabels map[string]*string) ([]irs.KeyValue, map[string]*string) {
	user := []irs.KeyValue{}
	managed := map[string]*string{}
	for k, v := range nodeLabels {
		if isAKSManagedNodeLabelKey(k) {
			managed[k] = v
			continue
		}
		value := ""
		if v != nil {
			value = *v
		}
		user = append(user, irs.KeyValue{Key: k, Value: value})
	}
	sort.Slice(user, func(i, j int) bool { return user[i].Key < user[j].Key })
	return user, managed
}

// aksSplitNodeTaints splits an agent pool's nodeTaints into the user taints (sorted by key and effect)
// and the ones to keep as they are: managed taints, and strings that do not parse as a taint.
func aksSplitNodeTaints(nodeTaints []*string) ([]irs.NodeTaint, []string) {
	user := []irs.NodeTaint{}
	var keep []string
	for _, s := range nodeTaints {
		if s == nil {
			continue
		}
		t, err := parseAKSTaint(*s)
		if err != nil {
			keep = append(keep, *s)
			continue
		}
		if isAKSManagedNodeLabelKey(t.Key) {
			keep = append(keep, *s)
			continue
		}
		user = append(user, t)
	}
	aksSortNodeTaints(user)
	return user, keep
}

// warnUnrecognizedAKSTaints logs the taint strings of an agent pool that do not parse.
// They are kept as they are on update and not shown.
func warnUnrecognizedAKSTaints(poolName string, nodeTaints []*string) {
	for _, s := range nodeTaints {
		if s == nil {
			continue
		}
		if _, err := parseAKSTaint(*s); err != nil {
			cblogger.Warnf("agent pool %s: keeping an unrecognized taint as it is: %v", poolName, err)
		}
	}
}

// aksNodeGroupLabelInfo converts an agent pool's nodeLabels and nodeTaints.
func aksNodeGroupLabelInfo(nodeLabels map[string]*string, nodeTaints []*string) irs.NodeGroupLabelInfo {
	labels, _ := aksSplitNodeLabels(nodeLabels)
	taints, _ := aksSplitNodeTaints(nodeTaints)
	return irs.NodeGroupLabelInfo{
		Labels: labels,
		Taints: taints,
		// AKS applies a nodeLabels/nodeTaints update of an agent pool to its existing nodes as well.
		ApplyScope:      irs.NodeGroupLabelApplyAllNodes,
		TaintsSupported: true,
	}
}

// checkAKSUserNodeLabelKeys rejects keys that this driver treats as managed by AKS or Kubernetes:
// they would not show up in GetNodeGroupLabels.
func checkAKSUserNodeLabelKeys(labels []irs.KeyValue, taints []irs.NodeTaint) error {
	for _, kv := range labels {
		if isAKSManagedNodeLabelKey(kv.Key) {
			return fmt.Errorf("label key %q uses a prefix that AKS or Kubernetes manages", kv.Key)
		}
	}
	for _, t := range taints {
		if isAKSManagedNodeLabelKey(t.Key) {
			return fmt.Errorf("taint key %q uses a prefix that AKS or Kubernetes manages", t.Key)
		}
	}
	return nil
}

// checkAKSSystemPoolTaints applies the AKS rule for System mode pools before anything is sent:
// a custom taint there must be PreferNoSchedule or the CriticalAddonsOnly taint (AKS error SystemPoolHasRestrictedTaint).
func checkAKSSystemPoolTaints(mode *armcontainerservice.AgentPoolMode, taints []irs.NodeTaint) error {
	if mode == nil || *mode != armcontainerservice.AgentPoolModeSystem {
		return nil
	}
	for _, t := range taints {
		if t.Effect != irs.NodeTaintPreferNoSchedule && t.Key != "CriticalAddonsOnly" {
			return fmt.Errorf("taint %s:%s is not supported on a System mode agent pool: AKS allows only PreferNoSchedule or the CriticalAddonsOnly taint there; use a User mode node group", t.Key, t.Effect)
		}
	}
	return nil
}

// aksDesiredNodeLabelsTaints builds the nodeLabels and nodeTaints to send: the managed ones as they are,
// plus the given user labels and taints. changed is false when the user labels and taints stay the same.
// The returned map and slice are never nil, so that an empty list is sent to remove all user ones.
func aksDesiredNodeLabelsTaints(nodeLabels map[string]*string, nodeTaints []*string,
	labels []irs.KeyValue, taints []irs.NodeTaint) (map[string]*string, []*string, bool) {

	currentLabels, managedLabels := aksSplitNodeLabels(nodeLabels)
	currentTaints, keepTaints := aksSplitNodeTaints(nodeTaints)

	newLabels := map[string]*string{}
	for k, v := range managedLabels {
		newLabels[k] = v
	}
	desiredLabels := make([]irs.KeyValue, 0, len(labels))
	for _, kv := range labels {
		v := kv.Value
		newLabels[kv.Key] = &v
		desiredLabels = append(desiredLabels, kv)
	}
	sort.Slice(desiredLabels, func(i, j int) bool { return desiredLabels[i].Key < desiredLabels[j].Key })

	newTaints := []*string{}
	for _, s := range keepTaints {
		v := s
		newTaints = append(newTaints, &v)
	}
	desiredTaints := append([]irs.NodeTaint{}, taints...)
	aksSortNodeTaints(desiredTaints)
	for _, t := range desiredTaints {
		s := formatAKSTaint(t)
		newTaints = append(newTaints, &s)
	}

	changed := !slices.Equal(currentLabels, desiredLabels) || !slices.Equal(currentTaints, desiredTaints)
	return newLabels, newTaints, changed
}

// aksAgentPoolName returns the agent pool name of a node group IID: NameId, or the last segment of
// the agent pool resource ID (.../agentPools/<name>).
func aksAgentPoolName(nodeGroupIID irs.IID) (string, error) {
	if nodeGroupIID.NameId != "" {
		return nodeGroupIID.NameId, nil
	}
	id := strings.TrimRight(nodeGroupIID.SystemId, "/")
	if i := strings.LastIndex(strings.ToLower(id), "/agentpools/"); i >= 0 {
		if name := id[i+len("/agentpools/"):]; name != "" && !strings.Contains(name, "/") {
			return name, nil
		}
	}
	return "", errors.New("invalid node group IID: no agent pool name")
}

// getAgentPoolForLabels reads the agent pool of a node group, with the cluster name it belongs to.
func (ac *AzureClusterHandler) getAgentPoolForLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (string, armcontainerservice.AgentPool, error) {
	poolName, err := aksAgentPoolName(nodeGroupIID)
	if err != nil {
		return "", armcontainerservice.AgentPool{}, err
	}
	cluster, err := getRawCluster(clusterIID, ac.ManagedClustersClient, ac.Ctx, ac.CredentialInfo, ac.Region)
	if err != nil {
		return "", armcontainerservice.AgentPool{}, err
	}
	if cluster.Name == nil {
		return "", armcontainerservice.AgentPool{}, errors.New("cluster has no name")
	}
	resp, err := ac.AgentPoolsClient.Get(ac.Ctx, ac.Region.Region, *cluster.Name, poolName, nil)
	if err != nil {
		return "", armcontainerservice.AgentPool{}, err
	}
	pool := resp.AgentPool
	if pool.Properties == nil {
		return "", armcontainerservice.AgentPool{}, fmt.Errorf("agent pool %s has no properties", poolName)
	}
	warnUnrecognizedAKSTaints(poolName, pool.Properties.NodeTaints)
	return *cluster.Name, pool, nil
}

// GetNodeGroupLabels returns the user labels and taints of an AKS agent pool.
func (ac *AzureClusterHandler) GetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (irs.NodeGroupLabelInfo, error) {
	hiscallInfo := GetCallLogScheme(ac.Region, call.CLUSTER, clusterIID.NameId, "GetNodeGroupLabels()")
	start := call.Start()

	_, pool, err := ac.getAgentPoolForLabels(clusterIID, nodeGroupIID)
	if err != nil {
		getErr := fmt.Errorf("failed to get labels of node group %s: %w", nodeGroupIID.NameId, err)
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.NodeGroupLabelInfo{}, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return aksNodeGroupLabelInfo(pool.Properties.NodeLabels, pool.Properties.NodeTaints), nil
}

// SetNodeGroupLabels replaces the user labels and taints of an AKS agent pool with a PUT of the
// agent pool as read (only nodeLabels and nodeTaints changed), waits for it, and returns the
// labels and taints read back.
func (ac *AzureClusterHandler) SetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID, labels []irs.KeyValue, taints []irs.NodeTaint) (irs.NodeGroupLabelInfo, error) {
	hiscallInfo := GetCallLogScheme(ac.Region, call.CLUSTER, clusterIID.NameId, "SetNodeGroupLabels()")
	start := call.Start()

	fail := func(err error) (irs.NodeGroupLabelInfo, error) {
		setErr := fmt.Errorf("failed to set labels of node group %s: %w", nodeGroupIID.NameId, err)
		cblogger.Error(setErr.Error())
		LoggingError(hiscallInfo, setErr)
		return irs.NodeGroupLabelInfo{}, setErr
	}

	if err := checkAKSUserNodeLabelKeys(labels, taints); err != nil {
		return fail(err)
	}
	poolName, err := aksAgentPoolName(nodeGroupIID)
	if err != nil {
		return fail(err)
	}
	clusterName, pool, err := ac.getAgentPoolForLabels(clusterIID, nodeGroupIID)
	if err != nil {
		return fail(err)
	}
	if err := checkAKSSystemPoolTaints(pool.Properties.Mode, taints); err != nil {
		return fail(err)
	}
	newLabels, newTaints, changed := aksDesiredNodeLabelsTaints(pool.Properties.NodeLabels, pool.Properties.NodeTaints, labels, taints)
	if !changed {
		LoggingInfo(hiscallInfo, start)
		return aksNodeGroupLabelInfo(pool.Properties.NodeLabels, pool.Properties.NodeTaints), nil
	}
	if state := pool.Properties.ProvisioningState; state != nil && *state != "Succeeded" {
		return fail(fmt.Errorf("agent pool is %s; retry after it becomes Succeeded", *state))
	}

	pool.Properties.NodeLabels = newLabels
	pool.Properties.NodeTaints = newTaints
	ctx, cancel := context.WithTimeout(ac.Ctx, aksNodeGroupLabelUpdateTimeout)
	defer cancel()
	poller, err := ac.AgentPoolsClient.BeginCreateOrUpdate(ctx, ac.Region.Region, clusterName, poolName, pool, nil)
	if err != nil {
		return fail(err)
	}
	if _, err := poller.PollUntilDone(ctx, &runtime.PollUntilDoneOptions{Frequency: aksNodeGroupLabelUpdateInterval}); err != nil {
		return fail(err)
	}

	_, pool, err = ac.getAgentPoolForLabels(clusterIID, nodeGroupIID)
	if err != nil {
		return fail(err)
	}
	LoggingInfo(hiscallInfo, start)
	return aksNodeGroupLabelInfo(pool.Properties.NodeLabels, pool.Properties.NodeTaints), nil
}

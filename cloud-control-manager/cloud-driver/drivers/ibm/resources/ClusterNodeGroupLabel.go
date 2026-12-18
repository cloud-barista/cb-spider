// Kubernetes node labels and taints of an IKS VPC worker pool (optional NodeGroupLabelHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ibm/utils/kubernetesserviceapiv1"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

var _ irs.NodeGroupLabelHandler = (*IbmClusterHandler)(nil)

// IKS keeps custom labels and taints in the worker pool and puts them on its existing and future
// workers. setWorkerPoolLabels and setWorkerPoolTaints replace all custom labels or taints of the pool;
// the system labels of the pool (ibm-cloud.kubernetes.io/...) must not be edited, so they are never sent.
// A taint is stored as "key": "value:effect". The calls return no body and no operation, so the driver
// reads the pool until it reports the new labels and taints.
// ref: https://cloud.ibm.com/docs/containers?topic=containers-worker-tag-label
var (
	ibmNodeGroupLabelWaitTimeout  = 3 * time.Minute
	ibmNodeGroupLabelPollInterval = 10 * time.Second
)

// ibmSystemKeyDomains are the key prefix domains of labels and taints that IKS or Kubernetes manage.
var ibmSystemKeyDomains = []string{"kubernetes.io", "k8s.io", "ibm.com"}

// ibmManagedKey reports whether a label or taint key belongs to IKS or Kubernetes
// (e.g. ibm-cloud.kubernetes.io/worker-pool-id).
func ibmManagedKey(key string) bool {
	i := strings.LastIndex(key, "/")
	if i < 0 {
		return false
	}
	prefix := key[:i]
	for _, d := range ibmSystemKeyDomains {
		if prefix == d || strings.HasSuffix(prefix, "."+d) || strings.HasSuffix(prefix, "-"+d) {
			return true
		}
	}
	return false
}

// ibmSplitLabels separates the pool labels into user labels (sorted by key) and system labels.
func ibmSplitLabels(labels map[string]string) ([]irs.KeyValue, map[string]string) {
	user := []irs.KeyValue{}
	system := map[string]string{}
	for k, v := range labels {
		if ibmManagedKey(k) {
			system[k] = v
			continue
		}
		user = append(user, irs.KeyValue{Key: k, Value: v})
	}
	sort.Slice(user, func(i, j int) bool { return user[i].Key < user[j].Key })
	return user, system
}

// ibmParseTaint parses an IKS taint value "value:effect".
func ibmParseTaint(key, valueEffect string) (irs.NodeTaint, bool) {
	i := strings.LastIndex(valueEffect, ":")
	if i < 0 {
		return irs.NodeTaint{}, false
	}
	effect := irs.NodeTaintEffect(valueEffect[i+1:])
	switch effect {
	case irs.NodeTaintNoSchedule, irs.NodeTaintPreferNoSchedule, irs.NodeTaintNoExecute:
	default:
		return irs.NodeTaint{}, false
	}
	return irs.NodeTaint{Key: key, Value: valueEffect[:i], Effect: effect}, true
}

func ibmFormatTaint(t irs.NodeTaint) string {
	return t.Value + ":" + string(t.Effect)
}

// ibmSplitTaints separates the pool taints into user taints (sorted) and the ones to keep as they are:
// system keys and values this driver cannot parse.
func ibmSplitTaints(taints map[string]string) ([]irs.NodeTaint, map[string]string) {
	user := []irs.NodeTaint{}
	kept := map[string]string{}
	for k, v := range taints {
		t, ok := ibmParseTaint(k, v)
		if !ok || ibmManagedKey(k) {
			kept[k] = v
			continue
		}
		user = append(user, t)
	}
	sort.Slice(user, func(i, j int) bool {
		if user[i].Key != user[j].Key {
			return user[i].Key < user[j].Key
		}
		return user[i].Effect < user[j].Effect
	})
	return user, kept
}

// ibmDesiredLabels returns the custom labels to send. System labels are not sent: IKS keeps them.
func ibmDesiredLabels(labels []irs.KeyValue) (map[string]string, error) {
	desired := map[string]string{}
	for _, kv := range labels {
		if ibmManagedKey(kv.Key) {
			return nil, fmt.Errorf("label key %q is a system label of IKS", kv.Key)
		}
		desired[kv.Key] = kv.Value
	}
	return desired, nil
}

// ibmDesiredTaints returns the taint map to send: the kept taints plus the given user taints.
// IKS keeps one taint per key.
func ibmDesiredTaints(current map[string]string, taints []irs.NodeTaint) (map[string]string, error) {
	_, desired := ibmSplitTaints(current)
	for _, t := range taints {
		if ibmManagedKey(t.Key) {
			return nil, fmt.Errorf("taint key %q is managed by IKS", t.Key)
		}
		if _, dup := desired[t.Key]; dup {
			return nil, fmt.Errorf("taint key %q is given more than once or is kept by IKS; IKS keeps one taint per key", t.Key)
		}
		desired[t.Key] = ibmFormatTaint(t)
	}
	return desired, nil
}

func ibmUserLabelMap(labels map[string]string) map[string]string {
	user, _ := ibmSplitLabels(labels)
	m := map[string]string{}
	for _, kv := range user {
		m[kv.Key] = kv.Value
	}
	return m
}

func ibmMapsEqual(a, b map[string]string) bool {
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

func ibmNodeGroupLabelInfo(pool *kubernetesserviceapiv1.GetWorkerPoolResponse) irs.NodeGroupLabelInfo {
	info := irs.NodeGroupLabelInfo{
		Labels:          []irs.KeyValue{},
		Taints:          []irs.NodeTaint{},
		ApplyScope:      irs.NodeGroupLabelApplyAllNodes,
		TaintsSupported: true,
	}
	if pool != nil {
		info.Labels, _ = ibmSplitLabels(pool.Labels)
		info.Taints, _ = ibmSplitTaints(pool.Taints)
	}
	return info
}

// ibmWorkerPoolRef addresses a worker pool in the IKS API.
type ibmWorkerPoolRef struct {
	cluster         string // cluster ID or name
	pool            string // worker pool ID
	resourceGroupId string
}

func (ic *IbmClusterHandler) resolveWorkerPoolRef(clusterIID irs.IID, nodeGroupIID irs.IID) (ibmWorkerPoolRef, error) {
	if clusterIID.SystemId == "" && clusterIID.NameId == "" {
		return ibmWorkerPoolRef{}, errors.New("invalid cluster IID")
	}
	if nodeGroupIID.SystemId == "" && nodeGroupIID.NameId == "" {
		return ibmWorkerPoolRef{}, errors.New("invalid node group IID")
	}
	resourceGroupId, err := ic.getDefaultResourceGroupId()
	if err != nil {
		return ibmWorkerPoolRef{}, err
	}
	ref := ibmWorkerPoolRef{cluster: clusterIID.SystemId, pool: nodeGroupIID.SystemId, resourceGroupId: resourceGroupId}
	if ref.cluster == "" {
		ref.cluster = clusterIID.NameId
	}
	if ref.pool == "" {
		pools, _, err := ic.ClusterService.VpcGetWorkerPoolsWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkerPoolsOptions{
			Cluster:            core.StringPtr(ref.cluster),
			XRegion:            core.StringPtr(ic.Region.Region),
			XAuthResourceGroup: core.StringPtr(resourceGroupId),
		})
		if err != nil {
			return ibmWorkerPoolRef{}, err
		}
		pool := findIbmWorkerPool(pools, nodeGroupIID)
		if pool == nil {
			return ibmWorkerPoolRef{}, fmt.Errorf("node group %s not found in cluster %s", nodeGroupIdentifier(nodeGroupIID), ref.cluster)
		}
		ref.pool = pool.Id
	}
	return ref, nil
}

func (ic *IbmClusterHandler) getWorkerPoolForLabels(clusterIID irs.IID, ref ibmWorkerPoolRef) (*kubernetesserviceapiv1.GetWorkerPoolResponse, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "VpcGetWorkerPool()")
	start := call.Start()
	pool, _, err := ic.ClusterService.VpcGetWorkerPoolWithContext(ic.Ctx, &kubernetesserviceapiv1.VpcGetWorkerPoolOptions{
		Cluster:            core.StringPtr(ref.cluster),
		Workerpool:         core.StringPtr(ref.pool),
		XRegion:            core.StringPtr(ic.Region.Region),
		XAuthResourceGroup: core.StringPtr(ref.resourceGroupId),
	})
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err = fmt.Errorf("failed to get worker pool %s of cluster %s: %w", ref.pool, ref.cluster, err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	if pool == nil {
		err = fmt.Errorf("failed to get worker pool %s of cluster %s: empty response", ref.pool, ref.cluster)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	LoggingInfo(hiscallInfo, start)
	return pool, nil
}

func (ic *IbmClusterHandler) GetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID) (irs.NodeGroupLabelInfo, error) {
	ref, err := ic.resolveWorkerPoolRef(clusterIID, nodeGroupIID)
	if err != nil {
		err = fmt.Errorf("failed to get node group labels: %w", err)
		cblogger.Error(err)
		return irs.NodeGroupLabelInfo{}, err
	}
	pool, err := ic.getWorkerPoolForLabels(clusterIID, ref)
	if err != nil {
		return irs.NodeGroupLabelInfo{}, err
	}
	return ibmNodeGroupLabelInfo(pool), nil
}

func (ic *IbmClusterHandler) SetNodeGroupLabels(clusterIID irs.IID, nodeGroupIID irs.IID, labels []irs.KeyValue, taints []irs.NodeTaint) (irs.NodeGroupLabelInfo, error) {
	fail := func(err error) (irs.NodeGroupLabelInfo, error) {
		err = fmt.Errorf("failed to set node group labels: %w", err)
		cblogger.Error(err)
		return irs.NodeGroupLabelInfo{}, err
	}
	ref, err := ic.resolveWorkerPoolRef(clusterIID, nodeGroupIID)
	if err != nil {
		return fail(err)
	}
	pool, err := ic.getWorkerPoolForLabels(clusterIID, ref)
	if err != nil {
		return irs.NodeGroupLabelInfo{}, err
	}

	desiredLabels, err := ibmDesiredLabels(labels)
	if err != nil {
		return fail(err)
	}
	desiredTaints, err := ibmDesiredTaints(pool.Taints, taints)
	if err != nil {
		return fail(err)
	}
	labelsChanged := !ibmMapsEqual(ibmUserLabelMap(pool.Labels), desiredLabels)
	taintsChanged := !ibmMapsEqual(pool.Taints, desiredTaints)
	if !labelsChanged && !taintsChanged {
		return ibmNodeGroupLabelInfo(pool), nil
	}

	if labelsChanged {
		hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "V2SetWorkerPoolLabels()")
		start := call.Start()
		_, err := ic.ClusterService.V2SetWorkerPoolLabelsWithContext(ic.Ctx, &kubernetesserviceapiv1.V2SetWorkerPoolLabelsOptions{
			Cluster:            core.StringPtr(ref.cluster),
			Workerpool:         core.StringPtr(ref.pool),
			Labels:             desiredLabels, // non-nil: an empty map removes all custom labels
			XAuthResourceGroup: core.StringPtr(ref.resourceGroupId),
		})
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		if err != nil {
			LoggingError(hiscallInfo, err)
			return fail(fmt.Errorf("worker pool %s: %w", ref.pool, err))
		}
		LoggingInfo(hiscallInfo, start)
	}
	if taintsChanged {
		hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "V2SetWorkerPoolTaints()")
		start := call.Start()
		_, err := ic.ClusterService.V2SetWorkerPoolTaintsWithContext(ic.Ctx, &kubernetesserviceapiv1.V2SetWorkerPoolTaintsOptions{
			Cluster:            core.StringPtr(ref.cluster),
			Workerpool:         core.StringPtr(ref.pool),
			Taints:             desiredTaints, // non-nil: an empty map removes all custom taints
			XAuthResourceGroup: core.StringPtr(ref.resourceGroupId),
		})
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		if err != nil {
			LoggingError(hiscallInfo, err)
			return fail(fmt.Errorf("worker pool %s: %w", ref.pool, err))
		}
		LoggingInfo(hiscallInfo, start)
	}

	// no operation to wait for: read the pool until it reports the requested labels and taints
	deadline := time.Now().Add(ibmNodeGroupLabelWaitTimeout)
	for {
		pool, err = ic.getWorkerPoolForLabels(clusterIID, ref)
		if err != nil {
			return irs.NodeGroupLabelInfo{}, err
		}
		if ibmMapsEqual(ibmUserLabelMap(pool.Labels), desiredLabels) && ibmMapsEqual(pool.Taints, desiredTaints) {
			return ibmNodeGroupLabelInfo(pool), nil
		}
		if time.Now().After(deadline) {
			return fail(fmt.Errorf("worker pool %s did not report the requested labels and taints within %s", ref.pool, ibmNodeGroupLabelWaitTimeout))
		}
		time.Sleep(ibmNodeGroupLabelPollInterval)
	}
}

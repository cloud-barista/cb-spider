// Cloud Control Manager's Rest Runtime of CB-Spider.
//
// Kubernetes node labels and taints of a node group of a Cluster.
//
// by CB-Spider Team, 2026.12.

package commonruntime

import (
	"fmt"
	"regexp"
	"strings"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// getNodeGroupLabelHandler resolves the Cluster, the node group and the driver's optional label extension.
// It returns cres.ErrNodeGroupLabelsNotSupported (wrapped) when the driver does not implement it.
func getNodeGroupLabelHandler(connectionName, clusterName, nodeGroupName string) (cres.NodeGroupLabelHandler, cres.IID, cres.IID, string, string, error) {
	handler, clusterDriverIID, connectionName, clusterName, err := getClusterHandlerAndDriverIID(connectionName, clusterName)
	if err != nil {
		return nil, cres.IID{}, cres.IID{}, "", "", err
	}
	labelHandler, ok := handler.(cres.NodeGroupLabelHandler)
	if !ok {
		return nil, cres.IID{}, cres.IID{}, "", "", fmt.Errorf("%w by the driver of connection %s", cres.ErrNodeGroupLabelsNotSupported, connectionName)
	}

	nodeGroupName, err = EmptyCheckAndTrim("nodeGroupName", nodeGroupName)
	if err != nil {
		return nil, cres.IID{}, cres.IID{}, "", "", err
	}
	_, nodeGroupDriverIID, err := getClusterDriverIIDNodeGroupDriverIID(connectionName, clusterName, nodeGroupName)
	if err != nil {
		return nil, cres.IID{}, cres.IID{}, "", "", err
	}
	// NCP: a NodeGroup stored with a temporary ID gets its real ID first
	nodeGroupDriverIID, err = resolveNCPNodeGroupDriverIID(handler, connectionName, clusterName, clusterDriverIID, nodeGroupDriverIID)
	if err != nil {
		return nil, cres.IID{}, cres.IID{}, "", "", err
	}
	return labelHandler, clusterDriverIID, nodeGroupDriverIID, connectionName, clusterName, nil
}

// GetNodeGroupLabels returns the Kubernetes node labels and taints of a node group.
func GetNodeGroupLabels(connectionName, clusterName, nodeGroupName string) (cres.NodeGroupLabelInfo, error) {
	cblog.Info("call GetNodeGroupLabels()")

	handler, clusterIID, nodeGroupIID, connectionName, clusterName, err := getNodeGroupLabelHandler(connectionName, clusterName, nodeGroupName)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupLabelInfo{}, err
	}

	clusterSPLock.RLock(connectionName, clusterName)
	defer clusterSPLock.RUnlock(connectionName, clusterName)

	info, err := handler.GetNodeGroupLabels(clusterIID, nodeGroupIID)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupLabelInfo{}, err
	}
	return normalizeNodeGroupLabelInfo(info), nil
}

// SetNodeGroupLabels replaces the user labels and taints of a node group with the given ones.
// Invalid keys, values or effects, and taints for a CSP that cannot set them, are rejected
// before anything is changed.
func SetNodeGroupLabels(connectionName, clusterName, nodeGroupName string, labels []cres.KeyValue, taints []cres.NodeTaint) (cres.NodeGroupLabelInfo, error) {
	cblog.Info("call SetNodeGroupLabels()")

	if err := ValidateNodeGroupLabels(labels, taints); err != nil {
		cblog.Error(err)
		return cres.NodeGroupLabelInfo{}, err
	}

	handler, clusterIID, nodeGroupIID, connectionName, clusterName, err := getNodeGroupLabelHandler(connectionName, clusterName, nodeGroupName)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupLabelInfo{}, err
	}

	clusterSPLock.Lock(connectionName, clusterName)
	defer clusterSPLock.Unlock(connectionName, clusterName)

	if err := checkClusterNotDeleting(connectionName, clusterName); err != nil {
		return cres.NodeGroupLabelInfo{}, err
	}

	current, err := handler.GetNodeGroupLabels(clusterIID, nodeGroupIID)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupLabelInfo{}, err
	}
	if len(taints) > 0 && !current.TaintsSupported {
		err := fmt.Errorf("%w: the CSP API cannot set taints for this node group", cres.ErrNodeGroupLabelsNotSupported)
		cblog.Error(err)
		return cres.NodeGroupLabelInfo{}, err
	}

	if labels == nil {
		labels = []cres.KeyValue{}
	}
	if taints == nil {
		taints = []cres.NodeTaint{}
	}
	info, err := handler.SetNodeGroupLabels(clusterIID, nodeGroupIID, labels, taints)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupLabelInfo{}, err
	}
	return normalizeNodeGroupLabelInfo(info), nil
}

// normalizeNodeGroupLabelInfo returns empty lists instead of null in JSON.
func normalizeNodeGroupLabelInfo(info cres.NodeGroupLabelInfo) cres.NodeGroupLabelInfo {
	if info.Labels == nil {
		info.Labels = []cres.KeyValue{}
	}
	if info.Taints == nil {
		info.Taints = []cres.NodeTaint{}
	}
	return info
}

var (
	k8sNameRegex      = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$`)
	k8sSubdomainRegex = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
)

// validateK8sLabelKey checks a Kubernetes qualified name ([prefix/]name) and rejects the prefixes
// that Kubernetes reserves for itself (kubernetes.io, k8s.io and their subdomains).
func validateK8sLabelKey(kind, key string) error {
	name := key
	if i := strings.LastIndex(key, "/"); i >= 0 {
		prefix := key[:i]
		name = key[i+1:]
		if prefix == "" || len(prefix) > 253 || !k8sSubdomainRegex.MatchString(prefix) {
			return fmt.Errorf("%s key %q has an invalid prefix", kind, key)
		}
		for _, reserved := range []string{"kubernetes.io", "k8s.io"} {
			if prefix == reserved || strings.HasSuffix(prefix, "."+reserved) {
				return fmt.Errorf("%s key %q uses the reserved prefix %s", kind, key, reserved)
			}
		}
	}
	if name == "" || len(name) > 63 || !k8sNameRegex.MatchString(name) {
		return fmt.Errorf("%s key %q is not a valid Kubernetes name (at most 63 characters of [A-Za-z0-9-_.], starting and ending with an alphanumeric)", kind, key)
	}
	return nil
}

func validateK8sLabelValue(kind, key, value string) error {
	if value == "" {
		return nil
	}
	if len(value) > 63 || !k8sNameRegex.MatchString(value) {
		return fmt.Errorf("%s value %q of key %q is not a valid Kubernetes label value", kind, value, key)
	}
	return nil
}

// ValidateNodeGroupLabels checks label and taint keys, values and effects as Kubernetes does,
// and rejects duplicates.
func ValidateNodeGroupLabels(labels []cres.KeyValue, taints []cres.NodeTaint) error {
	seen := map[string]bool{}
	for _, kv := range labels {
		if err := validateK8sLabelKey("label", kv.Key); err != nil {
			return err
		}
		if err := validateK8sLabelValue("label", kv.Key, kv.Value); err != nil {
			return err
		}
		if seen[kv.Key] {
			return fmt.Errorf("label key %q is given more than once", kv.Key)
		}
		seen[kv.Key] = true
	}

	seenTaint := map[string]bool{}
	for _, t := range taints {
		if err := validateK8sLabelKey("taint", t.Key); err != nil {
			return err
		}
		if err := validateK8sLabelValue("taint", t.Key, t.Value); err != nil {
			return err
		}
		switch t.Effect {
		case cres.NodeTaintNoSchedule, cres.NodeTaintPreferNoSchedule, cres.NodeTaintNoExecute:
		default:
			return fmt.Errorf("taint %q has an invalid effect %q (NoSchedule, PreferNoSchedule or NoExecute)", t.Key, t.Effect)
		}
		id := t.Key + ":" + string(t.Effect)
		if seenTaint[id] {
			return fmt.Errorf("taint %q with effect %s is given more than once", t.Key, t.Effect)
		}
		seenTaint[id] = true
	}
	return nil
}

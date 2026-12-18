// Cloud Driver Interface of CB-Spider.
//
// Kubernetes node labels and taints that the CSP puts on every node of a node group.
//
// by CB-Spider Team, 2026.12.

package resources

import "errors"

// NodeTaintEffect is the effect of a node taint, in Kubernetes spelling.
type NodeTaintEffect string

const (
	NodeTaintNoSchedule       NodeTaintEffect = "NoSchedule"
	NodeTaintPreferNoSchedule NodeTaintEffect = "PreferNoSchedule"
	NodeTaintNoExecute        NodeTaintEffect = "NoExecute"
)

// NodeTaint is a Kubernetes node taint.
type NodeTaint struct {
	Key    string          `json:"Key" validate:"required" example:"dedicated"`
	Value  string          `json:"Value,omitempty" example:"batch"`
	Effect NodeTaintEffect `json:"Effect" validate:"required" example:"NoSchedule"`
}

// NodeGroupLabelApplyScope tells which nodes of a node group a change of labels and taints reaches.
type NodeGroupLabelApplyScope string

const (
	NodeGroupLabelApplyAllNodes NodeGroupLabelApplyScope = "AllNodes" // existing nodes and nodes created later
	NodeGroupLabelApplyNewNodes NodeGroupLabelApplyScope = "NewNodes" // only nodes created after the change (e.g., NHN)
)

// NodeGroupLabelInfo holds the Kubernetes node labels and taints that are part of a node group's
// definition at the CSP. Unlike labels and taints set with kubectl, they stay when the CSP replaces
// or adds nodes (autoscaling, upgrade, repair).
// Labels and taints that the CSP or the driver manages itself are not included.
// @description Kubernetes Node Labels and Taints of a Node Group
type NodeGroupLabelInfo struct {
	Labels          []KeyValue               `json:"Labels"`
	Taints          []NodeTaint              `json:"Taints"`
	ApplyScope      NodeGroupLabelApplyScope `json:"ApplyScope" example:"AllNodes"`
	TaintsSupported bool                     `json:"TaintsSupported" example:"true"` // false: the CSP API cannot set taints for this node group
	KeyValueList    []KeyValue               `json:"KeyValueList,omitempty" validate:"omitempty"`
}

// NodeGroupLabelHandler is an optional extension of ClusterHandler.
// A driver whose ClusterHandler does not implement it is reported as not supporting the feature.
//
// SetNodeGroupLabels replaces the user labels and taints of the node group with the given ones
// (an empty list removes them all). Labels and taints that the CSP or the driver manages are kept.
// The runtime validates keys, values and effects before calling it, and rejects taints when
// GetNodeGroupLabels reports TaintsSupported=false.
// It returns after the CSP accepts the change; when the CSP gives an operation to wait for, the driver
// waits for it (bounded). The result is read back from the CSP.
type NodeGroupLabelHandler interface {
	GetNodeGroupLabels(clusterIID IID, nodeGroupIID IID) (NodeGroupLabelInfo, error)
	SetNodeGroupLabels(clusterIID IID, nodeGroupIID IID, labels []KeyValue, taints []NodeTaint) (NodeGroupLabelInfo, error)
}

// ErrNodeGroupLabelsNotSupported is returned when a driver does not support node group labels and taints,
// or does not support taints.
var ErrNodeGroupLabelsNotSupported = errors.New("node group labels and taints are not supported")

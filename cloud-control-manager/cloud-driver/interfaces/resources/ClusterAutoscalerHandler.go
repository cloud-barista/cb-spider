// Cloud Driver Interface of CB-Spider.
//
// Cluster autoscaler (node autoscaling) information and scale-down settings of a Kubernetes Cluster.
//
// by CB-Spider Team, 2026.12.

package resources

import "errors"

// ClusterAutoscalerMechanism tells what scales the nodes of a Cluster's node groups.
type ClusterAutoscalerMechanism string

const (
	ClusterAutoscalerBuiltIn ClusterAutoscalerMechanism = "BuiltIn" // run by the CSP control plane (e.g., AKS, GKE, TKE)
	ClusterAutoscalerAddon   ClusterAutoscalerMechanism = "Addon"   // a CSP add-on installed in the Cluster (e.g., IKS cluster-autoscaler)
	ClusterAutoscalerNone    ClusterAutoscalerMechanism = "None"    // the CSP runs no node autoscaler; the user installs one (e.g., EKS)
)

// ClusterAutoscalerScope tells where the scale-down settings apply.
type ClusterAutoscalerScope string

const (
	ClusterAutoscalerScopeCluster   ClusterAutoscalerScope = "Cluster"   // one setting for every node group of the Cluster
	ClusterAutoscalerScopeNodeGroup ClusterAutoscalerScope = "NodeGroup" // per node group; a Cluster-wide change is applied to each node group
)

// ClusterAutoscalerSettingSupport tells what the CSP API allows for one setting.
type ClusterAutoscalerSettingSupport string

const (
	ClusterAutoscalerReadWrite    ClusterAutoscalerSettingSupport = "ReadWrite"
	ClusterAutoscalerReadOnly     ClusterAutoscalerSettingSupport = "ReadOnly"  // the CSP fixes or only reports the value
	ClusterAutoscalerWriteOnly    ClusterAutoscalerSettingSupport = "WriteOnly" // the CSP API can set the value but cannot return it
	ClusterAutoscalerNotSupported ClusterAutoscalerSettingSupport = "NotSupported"
)

// ClusterAutoscalerSettings are the scale-down settings common to the CSP node autoscalers.
// A nil field is unknown (in a result) or unchanged (in a request).
// @description Scale-down settings of the node autoscaler of a Kubernetes Cluster
type ClusterAutoscalerSettings struct {
	ScaleDownEnabled              *bool    `json:"ScaleDownEnabled,omitempty" example:"true"`
	ScaleDownUnneededMinutes      *int     `json:"ScaleDownUnneededMinutes,omitempty" example:"10"`       // how long a node must be unneeded before it is removed
	ScaleDownUtilizationThreshold *float64 `json:"ScaleDownUtilizationThreshold,omitempty" example:"0.5"` // 0-1; a node below this requested share is a scale-down candidate
	ScaleDownDelayAfterAddMinutes *int     `json:"ScaleDownDelayAfterAddMinutes,omitempty" example:"10"`  // no scale-down evaluation for this long after a scale-up
}

// ClusterAutoscalerSettingsSupport tells, per setting, what the CSP API allows.
type ClusterAutoscalerSettingsSupport struct {
	ScaleDownEnabled              ClusterAutoscalerSettingSupport `json:"ScaleDownEnabled" example:"ReadWrite"`
	ScaleDownUnneededMinutes      ClusterAutoscalerSettingSupport `json:"ScaleDownUnneededMinutes" example:"ReadWrite"`
	ScaleDownUtilizationThreshold ClusterAutoscalerSettingSupport `json:"ScaleDownUtilizationThreshold" example:"ReadWrite"`
	ScaleDownDelayAfterAddMinutes ClusterAutoscalerSettingSupport `json:"ScaleDownDelayAfterAddMinutes" example:"ReadWrite"`
}

// ClusterAutoscalerInfo represents the node autoscaler of a Cluster and its scale-down settings.
// Whether each node group autoscales and its size range stay in NodeGroupInfo (OnAutoScaling, MinNodeSize, MaxNodeSize).
// @description Node Autoscaler Information of a Kubernetes Cluster
type ClusterAutoscalerInfo struct {
	Mechanism    ClusterAutoscalerMechanism       `json:"Mechanism" validate:"required" example:"BuiltIn"`
	Scope        ClusterAutoscalerScope           `json:"Scope,omitempty" example:"Cluster"`
	Settings     ClusterAutoscalerSettings        `json:"Settings"`
	Support      ClusterAutoscalerSettingsSupport `json:"Support"`
	KeyValueList []KeyValue                       `json:"KeyValueList,omitempty" validate:"omitempty"`
}

// ClusterAutoscalerHandler is an optional extension of ClusterHandler.
// A driver whose ClusterHandler does not implement it is reported as not supporting the feature.
// SetClusterAutoscaler receives only the settings that GetClusterAutoscaler reports as ReadWrite or WriteOnly
// (the runtime checks this) and returns the settings after the change.
type ClusterAutoscalerHandler interface {
	GetClusterAutoscaler(clusterIID IID) (ClusterAutoscalerInfo, error)
	SetClusterAutoscaler(clusterIID IID, settings ClusterAutoscalerSettings) (ClusterAutoscalerInfo, error)
}

// ErrClusterAutoscalerNotSupported is returned when a driver does not support the cluster autoscaler
// API or one of the requested settings.
var ErrClusterAutoscalerNotSupported = errors.New("cluster autoscaler settings are not supported")

// NotSupportedAutoscalerSettings is the Support value for a CSP whose API exposes none of the settings.
func NotSupportedAutoscalerSettings() ClusterAutoscalerSettingsSupport {
	return ClusterAutoscalerSettingsSupport{
		ScaleDownEnabled:              ClusterAutoscalerNotSupported,
		ScaleDownUnneededMinutes:      ClusterAutoscalerNotSupported,
		ScaleDownUtilizationThreshold: ClusterAutoscalerNotSupported,
		ScaleDownDelayAfterAddMinutes: ClusterAutoscalerNotSupported,
	}
}

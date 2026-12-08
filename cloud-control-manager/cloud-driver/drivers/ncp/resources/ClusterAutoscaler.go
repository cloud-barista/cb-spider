// Node autoscaler information and scale-down settings of a Kubernetes Cluster (optional ClusterAutoscalerHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// NKS runs the cluster autoscaler for node pools with autoscale enabled. Its scale-down values are fixed
// by NCP and documented, not exposed by the NKS API; the driver reports the documented values as ReadOnly.
// ref: https://guide.ncloud-docs.com/docs/en/k8s-k8suse-clusterautoscaler
const (
	ncpNksScaleDownUnneededMinutes      = 10
	ncpNksScaleDownUtilizationThreshold = 0.5
)

func (nvch *NcpVpcClusterHandler) GetClusterAutoscaler(clusterIID irs.IID) (irs.ClusterAutoscalerInfo, error) {
	if _, err := nvch.GetCluster(clusterIID); err != nil {
		return irs.ClusterAutoscalerInfo{}, err
	}
	unneeded, threshold := ncpNksScaleDownUnneededMinutes, ncpNksScaleDownUtilizationThreshold
	support := irs.NotSupportedAutoscalerSettings()
	support.ScaleDownUnneededMinutes = irs.ClusterAutoscalerReadOnly
	support.ScaleDownUtilizationThreshold = irs.ClusterAutoscalerReadOnly
	return irs.ClusterAutoscalerInfo{
		Mechanism: irs.ClusterAutoscalerBuiltIn,
		Scope:     irs.ClusterAutoscalerScopeCluster,
		Settings:  irs.ClusterAutoscalerSettings{ScaleDownUnneededMinutes: &unneeded, ScaleDownUtilizationThreshold: &threshold},
		Support:   support,
		KeyValueList: []irs.KeyValue{
			{Key: "Note", Value: "scale-down values are fixed by NCP (documented in the NKS guide), not read from the API"},
		},
	}, nil
}

func (nvch *NcpVpcClusterHandler) SetClusterAutoscaler(clusterIID irs.IID, settings irs.ClusterAutoscalerSettings) (irs.ClusterAutoscalerInfo, error) {
	return irs.ClusterAutoscalerInfo{}, irs.ErrClusterAutoscalerNotSupported
}

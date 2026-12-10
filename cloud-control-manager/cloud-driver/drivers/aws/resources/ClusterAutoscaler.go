// Node autoscaler information and scale-down settings of a Kubernetes Cluster (optional ClusterAutoscalerHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// GetClusterAutoscaler: an EKS managed node group keeps only min/max/desired sizes on its Auto Scaling group.
// EKS runs no node autoscaler for it; the user installs Cluster Autoscaler or Karpenter, whose settings
// are Kubernetes objects, not EKS API values. (EKS Auto Mode is not used by this driver.)
// ref: https://docs.aws.amazon.com/eks/latest/userguide/autoscaling.html
func (ClusterHandler *AwsClusterHandler) GetClusterAutoscaler(clusterIID irs.IID) (irs.ClusterAutoscalerInfo, error) {
	if _, err := ClusterHandler.GetCluster(clusterIID); err != nil {
		return irs.ClusterAutoscalerInfo{}, err
	}
	return irs.ClusterAutoscalerInfo{
		Mechanism: irs.ClusterAutoscalerNone,
		Support:   irs.NotSupportedAutoscalerSettings(),
		KeyValueList: []irs.KeyValue{
			{Key: "Note", Value: "EKS managed node groups do not autoscale unless Cluster Autoscaler or Karpenter is installed in the cluster"},
		},
	}, nil
}

func (ClusterHandler *AwsClusterHandler) SetClusterAutoscaler(clusterIID irs.IID, settings irs.ClusterAutoscalerSettings) (irs.ClusterAutoscalerInfo, error) {
	return irs.ClusterAutoscalerInfo{}, irs.ErrClusterAutoscalerNotSupported
}

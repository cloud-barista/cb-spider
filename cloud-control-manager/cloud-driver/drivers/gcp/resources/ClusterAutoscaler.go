// Node autoscaler information and scale-down settings of a Kubernetes Cluster (optional ClusterAutoscalerHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"fmt"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// GetClusterAutoscaler: GKE runs the cluster autoscaler in its control plane. The GKE API exposes only
// the cluster autoscaling profile (BALANCED or OPTIMIZE_UTILIZATION), not the individual scale-down values.
// ref: https://cloud.google.com/kubernetes-engine/docs/concepts/cluster-autoscaler
func (ClusterHandler *GCPClusterHandler) GetClusterAutoscaler(clusterIID irs.IID) (irs.ClusterAutoscalerInfo, error) {
	hiscallInfo := GetCallLogScheme(ClusterHandler.Region, call.CLUSTER, clusterIID.NameId, "GetClusterAutoscaler()")
	parent := getParentClusterAtContainer(ClusterHandler.Credential.ProjectID, ClusterHandler.Region.Zone, clusterIID.NameId)
	start := call.Start()
	resp, err := ClusterHandler.ContainerClient.Projects.Locations.Clusters.Get(parent).Do()
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		err = fmt.Errorf("failed to get cluster %s: %v", clusterIID.NameId, err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.ClusterAutoscalerInfo{}, err
	}
	LoggingInfo(hiscallInfo, start)

	profile := "BALANCED" // the GKE default when the field is unset
	if resp.Autoscaling != nil && resp.Autoscaling.AutoscalingProfile != "" && resp.Autoscaling.AutoscalingProfile != "PROFILE_UNSPECIFIED" {
		profile = resp.Autoscaling.AutoscalingProfile
	}
	return irs.ClusterAutoscalerInfo{
		Mechanism: irs.ClusterAutoscalerBuiltIn,
		Scope:     irs.ClusterAutoscalerScopeCluster,
		Support:   irs.NotSupportedAutoscalerSettings(),
		KeyValueList: []irs.KeyValue{
			{Key: "AutoscalingProfile", Value: profile},
			{Key: "Note", Value: "GKE exposes only the autoscaling profile; scale-down values are managed by GKE"},
		},
	}, nil
}

func (ClusterHandler *GCPClusterHandler) SetClusterAutoscaler(clusterIID irs.IID, settings irs.ClusterAutoscalerSettings) (irs.ClusterAutoscalerInfo, error) {
	return irs.ClusterAutoscalerInfo{}, irs.ErrClusterAutoscalerNotSupported
}

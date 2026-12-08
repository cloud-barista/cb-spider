// Node autoscaler information and scale-down settings of a Kubernetes Cluster (optional ClusterAutoscalerHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// AKS runs the cluster autoscaler in its control plane. Its settings are the cluster's autoScalerProfile,
// shared by every node pool that has enableAutoScaling. The profile has no switch for scale-down alone.
// ref: https://learn.microsoft.com/en-us/azure/aks/cluster-autoscaler#use-the-cluster-autoscaler-profile
var azureAutoscalerSupport = irs.ClusterAutoscalerSettingsSupport{
	ScaleDownEnabled:              irs.ClusterAutoscalerNotSupported,
	ScaleDownUnneededMinutes:      irs.ClusterAutoscalerReadWrite,
	ScaleDownUtilizationThreshold: irs.ClusterAutoscalerReadWrite,
	ScaleDownDelayAfterAddMinutes: irs.ClusterAutoscalerReadWrite,
}

func (ac *AzureClusterHandler) GetClusterAutoscaler(clusterIID irs.IID) (irs.ClusterAutoscalerInfo, error) {
	hiscallInfo := GetCallLogScheme(ac.Region, call.CLUSTER, clusterIID.NameId, "GetClusterAutoscaler()")
	start := call.Start()
	cluster, err := getRawCluster(clusterIID, ac.ManagedClustersClient, ac.Ctx, ac.CredentialInfo, ac.Region)
	if err != nil {
		getErr := fmt.Errorf("Failed to Get Cluster Autoscaler. err = %w", err)
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.ClusterAutoscalerInfo{}, getErr
	}
	info, err := azureAutoscalerInfo(&cluster)
	if err != nil {
		LoggingError(hiscallInfo, err)
		return irs.ClusterAutoscalerInfo{}, err
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

func (ac *AzureClusterHandler) SetClusterAutoscaler(clusterIID irs.IID, settings irs.ClusterAutoscalerSettings) (irs.ClusterAutoscalerInfo, error) {
	hiscallInfo := GetCallLogScheme(ac.Region, call.CLUSTER, clusterIID.NameId, "SetClusterAutoscaler()")
	start := call.Start()
	if settings.ScaleDownEnabled != nil {
		return irs.ClusterAutoscalerInfo{}, fmt.Errorf("%w: ScaleDownEnabled", irs.ErrClusterAutoscalerNotSupported)
	}
	cluster, err := getRawCluster(clusterIID, ac.ManagedClustersClient, ac.Ctx, ac.CredentialInfo, ac.Region)
	if err != nil {
		setErr := fmt.Errorf("Failed to Set Cluster Autoscaler. err = %w", err)
		cblogger.Error(setErr.Error())
		LoggingError(hiscallInfo, setErr)
		return irs.ClusterAutoscalerInfo{}, setErr
	}
	if getClusterStatus(&cluster) != irs.ClusterActive {
		setErr := errors.New("Failed to Set Cluster Autoscaler. err = Cluster's status must be Active")
		LoggingError(hiscallInfo, setErr)
		return irs.ClusterAutoscalerInfo{}, setErr
	}
	if cluster.Properties.AutoScalerProfile == nil {
		cluster.Properties.AutoScalerProfile = &armcontainerservice.ManagedClusterPropertiesAutoScalerProfile{}
	}
	profile := cluster.Properties.AutoScalerProfile
	if v := settings.ScaleDownUnneededMinutes; v != nil {
		s := fmt.Sprintf("%dm", *v)
		profile.ScaleDownUnneededTime = &s
	}
	if v := settings.ScaleDownDelayAfterAddMinutes; v != nil {
		s := fmt.Sprintf("%dm", *v)
		profile.ScaleDownDelayAfterAdd = &s
	}
	if v := settings.ScaleDownUtilizationThreshold; v != nil {
		s := strconv.FormatFloat(*v, 'f', -1, 64)
		profile.ScaleDownUtilizationThreshold = &s
	}

	// The profile is part of the ManagedCluster resource: a PUT of the cluster as read, as UpgradeCluster does.
	poller, err := ac.ManagedClustersClient.BeginCreateOrUpdate(ac.Ctx, ac.Region.Region, *cluster.Name, cluster, nil)
	if err != nil {
		setErr := fmt.Errorf("Failed to Set Cluster Autoscaler. err = %w", err)
		cblogger.Error(setErr.Error())
		LoggingError(hiscallInfo, setErr)
		return irs.ClusterAutoscalerInfo{}, setErr
	}
	result, err := poller.PollUntilDone(ac.Ctx, nil)
	if err != nil {
		setErr := fmt.Errorf("Failed to Set Cluster Autoscaler. err = %w", err)
		cblogger.Error(setErr.Error())
		LoggingError(hiscallInfo, setErr)
		return irs.ClusterAutoscalerInfo{}, setErr
	}
	info, err := azureAutoscalerInfo(&result.ManagedCluster)
	if err != nil {
		LoggingError(hiscallInfo, err)
		return irs.ClusterAutoscalerInfo{}, err
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

func azureAutoscalerInfo(cluster *armcontainerservice.ManagedCluster) (irs.ClusterAutoscalerInfo, error) {
	info := irs.ClusterAutoscalerInfo{
		Mechanism: irs.ClusterAutoscalerBuiltIn,
		Scope:     irs.ClusterAutoscalerScopeCluster,
		Support:   azureAutoscalerSupport,
	}
	if cluster.Properties == nil || cluster.Properties.AutoScalerProfile == nil {
		// AKS returns no profile until a node pool enables autoscaling; the documented defaults then apply.
		info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "AutoScalerProfile", Value: "not set (AKS defaults)"})
		return info, nil
	}
	p := cluster.Properties.AutoScalerProfile
	var err error
	if info.Settings.ScaleDownUnneededMinutes, err = azureMinutes(p.ScaleDownUnneededTime); err != nil {
		return irs.ClusterAutoscalerInfo{}, err
	}
	if info.Settings.ScaleDownDelayAfterAddMinutes, err = azureMinutes(p.ScaleDownDelayAfterAdd); err != nil {
		return irs.ClusterAutoscalerInfo{}, err
	}
	if p.ScaleDownUtilizationThreshold != nil {
		f, perr := strconv.ParseFloat(*p.ScaleDownUtilizationThreshold, 64)
		if perr != nil {
			return irs.ClusterAutoscalerInfo{}, fmt.Errorf("invalid scale-down-utilization-threshold %q: %s", *p.ScaleDownUtilizationThreshold, perr)
		}
		info.Settings.ScaleDownUtilizationThreshold = &f
	}
	if p.Expander != nil {
		info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "Expander", Value: string(*p.Expander)})
	}
	if p.ScanInterval != nil {
		info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "ScanInterval", Value: *p.ScanInterval})
	}
	return info, nil
}

// azureMinutes converts an AKS duration such as "10m" to whole minutes.
func azureMinutes(s *string) (*int, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	d, err := time.ParseDuration(*s)
	if err != nil {
		return nil, fmt.Errorf("invalid autoscaler duration %q: %s", *s, err)
	}
	m := int(d.Round(time.Minute) / time.Minute)
	return &m, nil
}

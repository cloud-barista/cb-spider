// Cloud Control Manager's Rest Runtime of CB-Spider.
//
// Cluster autoscaler (node autoscaling) information and scale-down settings of a Kubernetes Cluster.
//
// by CB-Spider Team, 2026.12.

package commonruntime

import (
	"fmt"
	"strings"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// getClusterAutoscalerHandler resolves the Cluster and the driver's optional autoscaler extension.
// It returns cres.ErrClusterAutoscalerNotSupported (wrapped) when the driver does not implement it.
func getClusterAutoscalerHandler(connectionName, clusterName string) (cres.ClusterAutoscalerHandler, cres.IID, string, string, error) {
	handler, clusterDriverIID, connectionName, clusterName, err := getClusterHandlerAndDriverIID(connectionName, clusterName)
	if err != nil {
		return nil, cres.IID{}, "", "", err
	}
	asHandler, ok := handler.(cres.ClusterAutoscalerHandler)
	if !ok {
		return nil, cres.IID{}, "", "", fmt.Errorf("%w by the driver of connection %s", cres.ErrClusterAutoscalerNotSupported, connectionName)
	}
	return asHandler, clusterDriverIID, connectionName, clusterName, nil
}

// GetClusterAutoscaler returns the node autoscaler of a Cluster and its scale-down settings.
func GetClusterAutoscaler(connectionName string, clusterName string) (cres.ClusterAutoscalerInfo, error) {
	cblog.Info("call GetClusterAutoscaler()")

	handler, clusterDriverIID, connectionName, clusterName, err := getClusterAutoscalerHandler(connectionName, clusterName)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterAutoscalerInfo{}, err
	}

	clusterSPLock.RLock(connectionName, clusterName)
	defer clusterSPLock.RUnlock(connectionName, clusterName)

	info, err := handler.GetClusterAutoscaler(clusterDriverIID)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterAutoscalerInfo{}, err
	}
	return info, nil
}

// SetClusterAutoscaler changes the scale-down settings given (non-nil) and leaves the others as they are.
// A setting that the CSP cannot write is rejected with cres.ErrClusterAutoscalerNotSupported (wrapped)
// before anything is changed.
func SetClusterAutoscaler(connectionName string, clusterName string, settings cres.ClusterAutoscalerSettings) (cres.ClusterAutoscalerInfo, error) {
	cblog.Info("call SetClusterAutoscaler()")

	if err := ValidateClusterAutoscalerSettings(settings); err != nil {
		cblog.Error(err)
		return cres.ClusterAutoscalerInfo{}, err
	}

	handler, clusterDriverIID, connectionName, clusterName, err := getClusterAutoscalerHandler(connectionName, clusterName)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterAutoscalerInfo{}, err
	}

	clusterSPLock.Lock(connectionName, clusterName)
	defer clusterSPLock.Unlock(connectionName, clusterName)

	if err := checkClusterNotDeleting(connectionName, clusterName); err != nil {
		return cres.ClusterAutoscalerInfo{}, err
	}

	current, err := handler.GetClusterAutoscaler(clusterDriverIID)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterAutoscalerInfo{}, err
	}
	if err := checkClusterAutoscalerWritable(settings, current.Support); err != nil {
		cblog.Error(err)
		return cres.ClusterAutoscalerInfo{}, err
	}

	info, err := handler.SetClusterAutoscaler(clusterDriverIID, settings)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterAutoscalerInfo{}, err
	}
	return info, nil
}

// ValidateClusterAutoscalerSettings checks the ranges every CSP accepts and that something is requested.
func ValidateClusterAutoscalerSettings(s cres.ClusterAutoscalerSettings) error {
	if s.ScaleDownEnabled == nil && s.ScaleDownUnneededMinutes == nil && s.ScaleDownUtilizationThreshold == nil && s.ScaleDownDelayAfterAddMinutes == nil {
		return fmt.Errorf("no cluster autoscaler setting is given")
	}
	if v := s.ScaleDownUnneededMinutes; v != nil && (*v < 1 || *v > 1440) {
		return fmt.Errorf("ScaleDownUnneededMinutes(%d) must be between 1 and 1440", *v)
	}
	if v := s.ScaleDownDelayAfterAddMinutes; v != nil && (*v < 1 || *v > 1440) {
		return fmt.Errorf("ScaleDownDelayAfterAddMinutes(%d) must be between 1 and 1440", *v)
	}
	if v := s.ScaleDownUtilizationThreshold; v != nil && (*v <= 0 || *v > 1) {
		return fmt.Errorf("ScaleDownUtilizationThreshold(%g) must be greater than 0 and at most 1", *v)
	}
	return nil
}

func checkClusterAutoscalerWritable(s cres.ClusterAutoscalerSettings, support cres.ClusterAutoscalerSettingsSupport) error {
	writable := func(v cres.ClusterAutoscalerSettingSupport) bool {
		return v == cres.ClusterAutoscalerReadWrite || v == cres.ClusterAutoscalerWriteOnly
	}
	var denied []string
	if s.ScaleDownEnabled != nil && !writable(support.ScaleDownEnabled) {
		denied = append(denied, "ScaleDownEnabled("+string(support.ScaleDownEnabled)+")")
	}
	if s.ScaleDownUnneededMinutes != nil && !writable(support.ScaleDownUnneededMinutes) {
		denied = append(denied, "ScaleDownUnneededMinutes("+string(support.ScaleDownUnneededMinutes)+")")
	}
	if s.ScaleDownUtilizationThreshold != nil && !writable(support.ScaleDownUtilizationThreshold) {
		denied = append(denied, "ScaleDownUtilizationThreshold("+string(support.ScaleDownUtilizationThreshold)+")")
	}
	if s.ScaleDownDelayAfterAddMinutes != nil && !writable(support.ScaleDownDelayAfterAddMinutes) {
		denied = append(denied, "ScaleDownDelayAfterAddMinutes("+string(support.ScaleDownDelayAfterAddMinutes)+")")
	}
	if len(denied) > 0 {
		return fmt.Errorf("%w for this CSP: %s", cres.ErrClusterAutoscalerNotSupported, strings.Join(denied, ", "))
	}
	return nil
}

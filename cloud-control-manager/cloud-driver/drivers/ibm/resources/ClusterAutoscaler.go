// Node autoscaler information and scale-down settings of a Kubernetes Cluster (optional ClusterAutoscalerHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// IKS runs the cluster autoscaler as an add-on in the cluster (this driver installs it at CreateCluster).
// Its settings are keys of the kube-system/iks-ca-configmap ConfigMap, which this driver already
// manages for the worker pools (workerPoolsConfig.json). A changed key restarts the autoscaler pods.
// ref: https://cloud.ibm.com/docs/containers?topic=containers-cluster-scaling-install-addon-enable#ca-configmap
const (
	ibmCAScaleDownEnabled              = "scaleDownEnabled"
	ibmCAScaleDownUnneededTime         = "scaleDownUnneededTime"
	ibmCAScaleDownUtilizationThreshold = "scaleDownUtilizationThreshold"
	ibmCAScaleDownDelayAfterAdd        = "scaleDownDelayAfterAdd"
)

// documented defaults, used when the ConfigMap does not have the key
var ibmCADefaults = map[string]string{
	ibmCAScaleDownEnabled:              "true",
	ibmCAScaleDownUnneededTime:         "10m",
	ibmCAScaleDownUtilizationThreshold: "0.5",
	ibmCAScaleDownDelayAfterAdd:        "10m",
}

var ibmAutoscalerSupport = irs.ClusterAutoscalerSettingsSupport{
	ScaleDownEnabled:              irs.ClusterAutoscalerReadWrite,
	ScaleDownUnneededMinutes:      irs.ClusterAutoscalerReadWrite,
	ScaleDownUtilizationThreshold: irs.ClusterAutoscalerReadWrite,
	ScaleDownDelayAfterAddMinutes: irs.ClusterAutoscalerReadWrite,
}

func (ic *IbmClusterHandler) autoscalerKubeConfig(clusterIID irs.IID) (string, error) {
	resourceGroupId, err := ic.getDefaultResourceGroupId()
	if err != nil {
		return "", err
	}
	iid, err := ic.getClusterIID(clusterIID)
	if err != nil {
		return "", err
	}
	return ic.getKubeConfig(iid.SystemId, resourceGroupId)
}

func (ic *IbmClusterHandler) GetClusterAutoscaler(clusterIID irs.IID) (irs.ClusterAutoscalerInfo, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "GetClusterAutoscaler()")
	start := call.Start()
	fail := func(err error) (irs.ClusterAutoscalerInfo, error) {
		err = fmt.Errorf("Failed to Get Cluster Autoscaler. err = %w", err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.ClusterAutoscalerInfo{}, err
	}
	kubeConfigStr, err := ic.autoscalerKubeConfig(clusterIID)
	if err != nil {
		return fail(err)
	}
	configMap, err := ic.getAutoScalerConfigMap(kubeConfigStr)
	if err != nil {
		return fail(fmt.Errorf("the cluster autoscaler add-on is not ready (%s/%s): %s", ConfigMapNamespace, AutoscalerConfigMap, err))
	}
	info, err := ibmAutoscalerInfo(configMap)
	if err != nil {
		return fail(err)
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

func (ic *IbmClusterHandler) SetClusterAutoscaler(clusterIID irs.IID, settings irs.ClusterAutoscalerSettings) (irs.ClusterAutoscalerInfo, error) {
	hiscallInfo := GetCallLogScheme(ic.Region, call.CLUSTER, clusterIID.NameId, "SetClusterAutoscaler()")
	start := call.Start()
	fail := func(err error) (irs.ClusterAutoscalerInfo, error) {
		err = fmt.Errorf("Failed to Set Cluster Autoscaler. err = %w", err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.ClusterAutoscalerInfo{}, err
	}
	kubeConfigStr, err := ic.autoscalerKubeConfig(clusterIID)
	if err != nil {
		return fail(err)
	}
	k8sClient, err := ic.ClusterService.GetKubernetesClient(kubeConfigStr)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	configMap, err := k8sClient.CoreV1().ConfigMaps(ConfigMapNamespace).Get(ctx, AutoscalerConfigMap, metav1.GetOptions{})
	if err != nil {
		return fail(err)
	}
	if configMap.Data == nil {
		configMap.Data = map[string]string{}
	}
	if v := settings.ScaleDownEnabled; v != nil {
		configMap.Data[ibmCAScaleDownEnabled] = strconv.FormatBool(*v)
	}
	if v := settings.ScaleDownUnneededMinutes; v != nil {
		configMap.Data[ibmCAScaleDownUnneededTime] = fmt.Sprintf("%dm", *v)
	}
	if v := settings.ScaleDownDelayAfterAddMinutes; v != nil {
		configMap.Data[ibmCAScaleDownDelayAfterAdd] = fmt.Sprintf("%dm", *v)
	}
	if v := settings.ScaleDownUtilizationThreshold; v != nil {
		configMap.Data[ibmCAScaleDownUtilizationThreshold] = strconv.FormatFloat(*v, 'f', -1, 64)
	}
	updated, err := k8sClient.CoreV1().ConfigMaps(ConfigMapNamespace).Update(ctx, configMap, metav1.UpdateOptions{})
	if err != nil {
		return fail(err)
	}
	info, err := ibmAutoscalerInfo(updated)
	if err != nil {
		return fail(err)
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

func ibmAutoscalerInfo(configMap *v1.ConfigMap) (irs.ClusterAutoscalerInfo, error) {
	if configMap == nil {
		return irs.ClusterAutoscalerInfo{}, errors.New("no autoscaler ConfigMap")
	}
	info := irs.ClusterAutoscalerInfo{
		Mechanism: irs.ClusterAutoscalerAddon,
		Scope:     irs.ClusterAutoscalerScopeCluster,
		Support:   ibmAutoscalerSupport,
	}
	var defaulted []string
	value := func(key string) string {
		if v, ok := configMap.Data[key]; ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		defaulted = append(defaulted, key)
		return ibmCADefaults[key]
	}

	enabled, err := strconv.ParseBool(value(ibmCAScaleDownEnabled))
	if err != nil {
		return irs.ClusterAutoscalerInfo{}, fmt.Errorf("invalid %s: %s", ibmCAScaleDownEnabled, err)
	}
	info.Settings.ScaleDownEnabled = &enabled
	if info.Settings.ScaleDownUnneededMinutes, err = ibmMinutes(ibmCAScaleDownUnneededTime, value(ibmCAScaleDownUnneededTime)); err != nil {
		return irs.ClusterAutoscalerInfo{}, err
	}
	if info.Settings.ScaleDownDelayAfterAddMinutes, err = ibmMinutes(ibmCAScaleDownDelayAfterAdd, value(ibmCAScaleDownDelayAfterAdd)); err != nil {
		return irs.ClusterAutoscalerInfo{}, err
	}
	threshold, err := strconv.ParseFloat(value(ibmCAScaleDownUtilizationThreshold), 64)
	if err != nil {
		return irs.ClusterAutoscalerInfo{}, fmt.Errorf("invalid %s: %s", ibmCAScaleDownUtilizationThreshold, err)
	}
	info.Settings.ScaleDownUtilizationThreshold = &threshold

	info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "ConfigMap", Value: ConfigMapNamespace + "/" + AutoscalerConfigMap})
	if len(defaulted) > 0 {
		info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "DocumentedDefaultsFor", Value: strings.Join(defaulted, ",")})
	}
	if v, ok := configMap.Data["expander"]; ok {
		info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "Expander", Value: v})
	}
	return info, nil
}

// ibmMinutes converts an add-on duration such as "10m" to whole minutes; a bare number is minutes.
func ibmMinutes(key, s string) (*int, error) {
	if n, err := strconv.Atoi(s); err == nil {
		return &n, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return nil, fmt.Errorf("invalid %s %q: %s", key, s, err)
	}
	m := int(d.Round(time.Minute) / time.Minute)
	return &m, nil
}

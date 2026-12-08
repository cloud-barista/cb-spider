// Node autoscaler information and scale-down settings of a Kubernetes Cluster (optional ClusterAutoscalerHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	cs2015 "github.com/alibabacloud-go/cs-20151215/v4/client"
	"github.com/alibabacloud-go/tea/tea"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// ACK runs its node autoscaler (goatscaler on Kubernetes 1.24 or later) in the control plane.
// The settings are written with CreateAutoscalingConfig; ACK has no API to read them back, and keeps them
// in the kube-system/autoscaler-meta ConfigMap (key autoscaler-meta, JSON), which this driver reads.
// The ACK names differ from the upstream cluster-autoscaler flags (ACK API reference, 2026-04):
//   - cool_down_duration: from when a node is eligible for scale-in to the scale-in -> ScaleDownUnneededMinutes
//   - unneeded_duration:  after a scale-out, no scale-in for this long          -> ScaleDownDelayAfterAddMinutes
//
// Both accept 1 to 60 minutes; utilization_threshold accepts 0.1 to 1.
// The reference gives minutes as plain numbers ("10"), but ACK (goatscaler) rejects them
// (InvalidAddonConfig: does not match '^[0-9]+(\.[0-9]+)?[smh]...$', 2026-12-06) and takes "10m";
// scan_interval likewise needs "60s". ACK writes autoscaler-meta before that check, so a plain number
// may be found there after a rejected request: it is read as minutes (seconds for scan_interval).
// ref: https://www.alibabacloud.com/help/en/ack/ack-managed-and-ack-dedicated/developer-reference/api-cs-2015-12-15-createautoscalingconfig
const (
	aliAutoscalerMetaNamespace = "kube-system"
	aliAutoscalerMetaName      = "autoscaler-meta"
	aliAutoscalerMetaKey       = "autoscaler-meta"
	aliAutoscalerMaxMinutes    = 60
	aliAutoscalerMinThreshold  = 0.1
)

var alibabaAutoscalerSupport = irs.ClusterAutoscalerSettingsSupport{
	ScaleDownEnabled:              irs.ClusterAutoscalerReadWrite,
	ScaleDownUnneededMinutes:      irs.ClusterAutoscalerReadWrite,
	ScaleDownUtilizationThreshold: irs.ClusterAutoscalerReadWrite,
	ScaleDownDelayAfterAddMinutes: irs.ClusterAutoscalerReadWrite,
}

// aliAutoscalerMeta is the part of autoscaler-meta that CreateAutoscalingConfig takes.
type aliAutoscalerMeta struct {
	ScalerType                 string `json:"scaler-type"`
	UnneededDuration           string `json:"unneeded_duration"`
	CoolDownDuration           string `json:"cool_down_duration"`
	UtilizationThreshold       string `json:"utilization_threshold"`
	GpuUtilizationThreshold    string `json:"gpu_utilization_threshold"`
	ScaleDownEnabled           *bool  `json:"scale_down_enabled"`
	ScanInterval               string `json:"scan_interval"`
	Expander                   string `json:"expander"`
	ScaleUpFromZero            *bool  `json:"scale_up_from_zero"`
	DaemonsetEvictionForNodes  *bool  `json:"daemonset_eviction_for_nodes"`
	MaxGracefulTerminationSec  *int32 `json:"max_graceful_termination_sec"`
	SkipNodesWithSystemPods    *bool  `json:"skip_nodes_with_system_pods"`
	SkipNodesWithLocalStorage  *bool  `json:"skip_nodes_with_local_storage"`
	MinReplicaCount            *int32 `json:"min_replica_count"`
	RecycleNodeDeletionEnabled *bool  `json:"recycle_node_deletion_enabled"`
	ResourceVersion            string `json:"-"`
}

func (ach *AlibabaClusterHandler) autoscalerKubeClient(clusterId string) (*kubernetes.Clientset, error) {
	kubeconfig, err := aliDescribeClusterUserKubeconfig(ach.CsClient, clusterId)
	if err != nil {
		return nil, err
	}
	restConfig, err := clientcmd.RESTConfigFromKubeConfig([]byte(kubeconfig))
	if err != nil {
		return nil, err
	}
	restConfig.Timeout = 30 * time.Second
	return kubernetes.NewForConfig(restConfig)
}

func readAliAutoscalerMeta(ctx context.Context, client *kubernetes.Clientset) (*aliAutoscalerMeta, error) {
	cm, err := client.CoreV1().ConfigMaps(aliAutoscalerMetaNamespace).Get(ctx, aliAutoscalerMetaName, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("node autoscaling is not configured for the cluster (%s/%s): %v", aliAutoscalerMetaNamespace, aliAutoscalerMetaName, err)
	}
	meta := &aliAutoscalerMeta{}
	if err := json.Unmarshal([]byte(cm.Data[aliAutoscalerMetaKey]), meta); err != nil {
		return nil, fmt.Errorf("invalid %s/%s: %v", aliAutoscalerMetaNamespace, aliAutoscalerMetaName, err)
	}
	meta.ResourceVersion = cm.ResourceVersion
	return meta, nil
}

func (ach *AlibabaClusterHandler) GetClusterAutoscaler(clusterIID irs.IID) (irs.ClusterAutoscalerInfo, error) {
	hiscallInfo := GetCallLogScheme(ach.RegionInfo, call.CLUSTER, clusterIID.NameId, "GetClusterAutoscaler()")
	start := call.Start()
	fail := func(err error) (irs.ClusterAutoscalerInfo, error) {
		err = fmt.Errorf("failed to get cluster autoscaler: %w", err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.ClusterAutoscalerInfo{}, err
	}
	client, err := ach.autoscalerKubeClient(clusterIID.SystemId)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	meta, err := readAliAutoscalerMeta(ctx, client)
	if err != nil {
		return fail(err)
	}
	info, err := alibabaAutoscalerInfo(meta)
	if err != nil {
		return fail(err)
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

func (ach *AlibabaClusterHandler) SetClusterAutoscaler(clusterIID irs.IID, settings irs.ClusterAutoscalerSettings) (irs.ClusterAutoscalerInfo, error) {
	hiscallInfo := GetCallLogScheme(ach.RegionInfo, call.CLUSTER, clusterIID.NameId, "SetClusterAutoscaler()")
	start := call.Start()
	fail := func(err error) (irs.ClusterAutoscalerInfo, error) {
		err = fmt.Errorf("failed to set cluster autoscaler: %w", err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.ClusterAutoscalerInfo{}, err
	}
	for name, v := range map[string]*int{"ScaleDownUnneededMinutes": settings.ScaleDownUnneededMinutes, "ScaleDownDelayAfterAddMinutes": settings.ScaleDownDelayAfterAddMinutes} {
		if v != nil && *v > aliAutoscalerMaxMinutes {
			// a value the CSP cannot take: reported as not supported (501), not as a CSP failure
			return irs.ClusterAutoscalerInfo{}, fmt.Errorf("%w: %s(%d): ACK accepts 1 to %d minutes", irs.ErrClusterAutoscalerNotSupported, name, *v, aliAutoscalerMaxMinutes)
		}
	}
	if v := settings.ScaleDownUtilizationThreshold; v != nil && *v < aliAutoscalerMinThreshold {
		return irs.ClusterAutoscalerInfo{}, fmt.Errorf("%w: ScaleDownUtilizationThreshold(%g): ACK accepts %g to 1", irs.ErrClusterAutoscalerNotSupported, *v, aliAutoscalerMinThreshold)
	}

	client, err := ach.autoscalerKubeClient(clusterIID.SystemId)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	meta, err := readAliAutoscalerMeta(ctx, client)
	if err != nil {
		return fail(err)
	}

	// The API reference does not say whether omitted fields keep their values, so send the whole
	// configuration as read, with only the requested settings changed.
	request, err := aliAutoscalingConfigRequest(meta, settings)
	if err != nil {
		return fail(err)
	}
	if _, err := ach.CsClient.CreateAutoscalingConfig(tea.String(clusterIID.SystemId), request); err != nil {
		return fail(err)
	}

	// ACK updates autoscaler-meta asynchronously; wait until it shows the change.
	var info irs.ClusterAutoscalerInfo
	for {
		updated, err := readAliAutoscalerMeta(ctx, client)
		if err == nil && updated.ResourceVersion != meta.ResourceVersion {
			if info, err = alibabaAutoscalerInfo(updated); err != nil {
				return fail(err)
			}
			break
		}
		select {
		case <-ctx.Done():
			return fail(fmt.Errorf("the change was accepted, but %s/%s was not updated in time", aliAutoscalerMetaNamespace, aliAutoscalerMetaName))
		case <-time.After(3 * time.Second):
		}
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

func aliAutoscalingConfigRequest(meta *aliAutoscalerMeta, s irs.ClusterAutoscalerSettings) (*cs2015.CreateAutoscalingConfigRequest, error) {
	coolDown, err := aliMinutes("cool_down_duration", meta.CoolDownDuration)
	if err != nil {
		return nil, err
	}
	unneeded, err := aliMinutes("unneeded_duration", meta.UnneededDuration)
	if err != nil {
		return nil, err
	}
	if s.ScaleDownUnneededMinutes != nil {
		coolDown = s.ScaleDownUnneededMinutes
	}
	if s.ScaleDownDelayAfterAddMinutes != nil {
		unneeded = s.ScaleDownDelayAfterAddMinutes
	}
	threshold := meta.UtilizationThreshold
	if s.ScaleDownUtilizationThreshold != nil {
		threshold = strconv.FormatFloat(*s.ScaleDownUtilizationThreshold, 'f', -1, 64)
	}
	scaleDown := meta.ScaleDownEnabled
	if s.ScaleDownEnabled != nil {
		scaleDown = s.ScaleDownEnabled
	}

	req := &cs2015.CreateAutoscalingConfigRequest{
		UtilizationThreshold:       nonEmpty(threshold),
		GpuUtilizationThreshold:    nonEmpty(meta.GpuUtilizationThreshold),
		ScaleDownEnabled:           scaleDown,
		Expander:                   nonEmpty(meta.Expander),
		ScaleUpFromZero:            meta.ScaleUpFromZero,
		DaemonsetEvictionForNodes:  meta.DaemonsetEvictionForNodes,
		MaxGracefulTerminationSec:  meta.MaxGracefulTerminationSec,
		SkipNodesWithSystemPods:    meta.SkipNodesWithSystemPods,
		SkipNodesWithLocalStorage:  meta.SkipNodesWithLocalStorage,
		MinReplicaCount:            meta.MinReplicaCount,
		RecycleNodeDeletionEnabled: meta.RecycleNodeDeletionEnabled,
	}
	if coolDown != nil {
		req.CoolDownDuration = tea.String(fmt.Sprintf("%dm", *coolDown))
	}
	if unneeded != nil {
		req.UnneededDuration = tea.String(fmt.Sprintf("%dm", *unneeded))
	}
	if v := strings.TrimSpace(meta.ScanInterval); v != "" {
		if _, err := strconv.Atoi(v); err == nil {
			v += "s"
		}
		req.ScanInterval = tea.String(v)
	}
	return req, nil
}

func alibabaAutoscalerInfo(meta *aliAutoscalerMeta) (irs.ClusterAutoscalerInfo, error) {
	info := irs.ClusterAutoscalerInfo{
		Mechanism: irs.ClusterAutoscalerBuiltIn,
		Scope:     irs.ClusterAutoscalerScopeCluster,
		Support:   alibabaAutoscalerSupport,
	}
	var err error
	if info.Settings.ScaleDownUnneededMinutes, err = aliMinutes("cool_down_duration", meta.CoolDownDuration); err != nil {
		return irs.ClusterAutoscalerInfo{}, err
	}
	if info.Settings.ScaleDownDelayAfterAddMinutes, err = aliMinutes("unneeded_duration", meta.UnneededDuration); err != nil {
		return irs.ClusterAutoscalerInfo{}, err
	}
	if meta.UtilizationThreshold != "" {
		f, perr := strconv.ParseFloat(meta.UtilizationThreshold, 64)
		if perr != nil {
			return irs.ClusterAutoscalerInfo{}, fmt.Errorf("invalid utilization_threshold %q: %v", meta.UtilizationThreshold, perr)
		}
		info.Settings.ScaleDownUtilizationThreshold = &f
	}
	if meta.ScaleDownEnabled != nil {
		v := *meta.ScaleDownEnabled
		info.Settings.ScaleDownEnabled = &v
	}
	info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "ConfigMap", Value: aliAutoscalerMetaNamespace + "/" + aliAutoscalerMetaName})
	if meta.ScalerType != "" {
		info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "ScalerType", Value: meta.ScalerType})
	}
	if meta.Expander != "" {
		info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "Expander", Value: meta.Expander})
	}
	return info, nil
}

// aliMinutes converts "10m" or "10" (minutes) to whole minutes.
func aliMinutes(key, s string) (*int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		return &n, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return nil, fmt.Errorf("invalid %s %q: %v", key, s, err)
	}
	m := int(d.Round(time.Minute) / time.Minute)
	return &m, nil
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return tea.String(s)
}

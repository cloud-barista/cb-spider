// Node autoscaler information and scale-down settings of a Kubernetes Cluster (optional ClusterAutoscalerHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/cloud-barista/nhncloud-sdk-go/openstack/containerinfra/v1/nodegroups"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// NKS keeps the cluster autoscaler settings per node group
// (GET/POST /v1/clusters/{cluster}/nodegroups/{nodegroup}/autoscale).
// A Cluster-wide request is applied to every node group whose autoscaler is enabled.
// The utilization threshold is a percentage in NKS and a fraction (0-1) in CB-Spider.
// ref: https://docs.nhncloud.com/en/Container/NKS/en/public-api/
var nhnAutoscalerSupport = irs.ClusterAutoscalerSettingsSupport{
	ScaleDownEnabled:              irs.ClusterAutoscalerReadWrite,
	ScaleDownUnneededMinutes:      irs.ClusterAutoscalerReadWrite,
	ScaleDownUtilizationThreshold: irs.ClusterAutoscalerReadWrite,
	ScaleDownDelayAfterAddMinutes: irs.ClusterAutoscalerReadWrite,
}

type nhnNodeGroupAutoscale struct {
	name      string
	id        string
	autoscale *nodegroups.Autoscale
}

func (nch *NhnCloudClusterHandler) listNodeGroupAutoscale(clusterIID irs.IID) (string, []nhnNodeGroupAutoscale, error) {
	cluster, err := nhnGetRawCluster(nch.ClusterClient, clusterIID)
	if err != nil {
		return "", nil, err
	}
	nodeGroupList, err := nhnGetNodeGroupList(nch.ClusterClient, cluster.UUID)
	if err != nil {
		return "", nil, err
	}
	var result []nhnNodeGroupAutoscale
	for _, nodeGroup := range nodeGroupList {
		if nodeGroup.Name == masterNodeGroup {
			continue
		}
		autoscale, err := nhnGetNodeGroupAutoscale(nch.ClusterClient, cluster.UUID, nodeGroup.UUID)
		if err != nil {
			return "", nil, err
		}
		result = append(result, nhnNodeGroupAutoscale{name: nodeGroup.Name, id: nodeGroup.UUID, autoscale: autoscale})
	}
	return cluster.UUID, result, nil
}

func (nch *NhnCloudClusterHandler) GetClusterAutoscaler(clusterIID irs.IID) (irs.ClusterAutoscalerInfo, error) {
	hiscallInfo := getCallLogScheme(nch.RegionInfo.Region, call.CLUSTER, clusterIID.NameId, "GetClusterAutoscaler()")
	start := call.Start()
	_, list, err := nch.listNodeGroupAutoscale(clusterIID)
	if err != nil {
		err = fmt.Errorf("failed to get cluster autoscaler: %w", err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.ClusterAutoscalerInfo{}, err
	}
	LoggingInfo(hiscallInfo, start)
	return nhnAutoscalerInfo(list), nil
}

func (nch *NhnCloudClusterHandler) SetClusterAutoscaler(clusterIID irs.IID, settings irs.ClusterAutoscalerSettings) (irs.ClusterAutoscalerInfo, error) {
	hiscallInfo := getCallLogScheme(nch.RegionInfo.Region, call.CLUSTER, clusterIID.NameId, "SetClusterAutoscaler()")
	start := call.Start()
	fail := func(err error) (irs.ClusterAutoscalerInfo, error) {
		err = fmt.Errorf("failed to set cluster autoscaler: %w", err)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.ClusterAutoscalerInfo{}, err
	}

	// Check NKS ranges before any node group is changed, so that a request is applied to all or none.
	if err := nhnCheckAutoscalerSettings(settings); err != nil {
		return fail(err)
	}
	clusterId, list, err := nch.listNodeGroupAutoscale(clusterIID)
	if err != nil {
		return fail(err)
	}
	applied := 0
	for _, ng := range list {
		if !ng.autoscale.CaEnable {
			continue // NKS takes scale-down settings only with the autoscaler on; enabling it is SetNodeGroupAutoScaling's job
		}
		enable := true
		opts := nodegroups.SetAutoscaleOpts{
			CaEnable:                 &enable,
			CaMinNodeCount:           ng.autoscale.CaMinNodeCount,
			CaMaxNodeCount:           ng.autoscale.CaMaxNodeCount,
			CaScaleDownUnneededTime:  ng.autoscale.CaScaleDownUnneededTime,
			CaScaleDownUtilThresh:    ng.autoscale.CaScaleDownUtilThresh,
			CaScaleDownDelayAfterAdd: ng.autoscale.CaScaleDownDelayAfterAdd,
		}
		scaleDown := ng.autoscale.CaScaleDownEnable
		if v := settings.ScaleDownEnabled; v != nil {
			scaleDown = *v
		}
		opts.CaScaleDownEnable = &scaleDown
		if v := settings.ScaleDownUnneededMinutes; v != nil {
			opts.CaScaleDownUnneededTime = *v
		}
		if v := settings.ScaleDownDelayAfterAddMinutes; v != nil {
			opts.CaScaleDownDelayAfterAdd = *v
		}
		if v := settings.ScaleDownUtilizationThreshold; v != nil {
			opts.CaScaleDownUtilThresh = int(math.Round(*v * 100))
		}
		if _, err := nodegroups.SetAutoscale(nch.ClusterClient, clusterId, ng.id, opts).Extract(); err != nil {
			return fail(fmt.Errorf("node group %s: %v", ng.name, err))
		}
		applied++
	}
	if applied == 0 {
		return fail(fmt.Errorf("no node group of the cluster has the autoscaler enabled"))
	}

	// NKS applies the change asynchronously (the cluster is UPDATE_IN_PROGRESS for about a minute and
	// the autoscale API keeps returning the old values until then); wait until every node group shows it.
	deadline := time.Now().Add(nhnAutoscalerApplyTimeout)
	for {
		_, list, err = nch.listNodeGroupAutoscale(clusterIID)
		if err == nil && nhnAutoscaleApplied(list, settings) {
			break
		}
		if time.Now().After(deadline) {
			return fail(fmt.Errorf("the change was accepted, but NKS did not show it within %v", nhnAutoscalerApplyTimeout))
		}
		time.Sleep(nhnAutoscalerApplyInterval)
	}
	LoggingInfo(hiscallInfo, start)
	return nhnAutoscalerInfo(list), nil
}

const (
	nhnAutoscalerApplyTimeout  = 5 * time.Minute
	nhnAutoscalerApplyInterval = 10 * time.Second
)

// nhnAutoscaleApplied tells whether every node group with the autoscaler on shows the requested settings.
func nhnAutoscaleApplied(list []nhnNodeGroupAutoscale, s irs.ClusterAutoscalerSettings) bool {
	for _, ng := range list {
		a := ng.autoscale
		if !a.CaEnable {
			continue
		}
		if (s.ScaleDownEnabled != nil && a.CaScaleDownEnable != *s.ScaleDownEnabled) ||
			(s.ScaleDownUnneededMinutes != nil && a.CaScaleDownUnneededTime != *s.ScaleDownUnneededMinutes) ||
			(s.ScaleDownDelayAfterAddMinutes != nil && a.CaScaleDownDelayAfterAdd != *s.ScaleDownDelayAfterAddMinutes) ||
			(s.ScaleDownUtilizationThreshold != nil && a.CaScaleDownUtilThresh != int(math.Round(*s.ScaleDownUtilizationThreshold*100))) {
			return false
		}
	}
	return true
}

// NKS ranges (user guide, cluster autoscaler settings): scale-down unneeded time 1 to 1440 minutes,
// delay after add 10 to 1440 minutes (NKS returns 400 below 10), utilization threshold 1 to 100 percent.
const (
	nhnAutoscalerMaxMinutes         = 1440
	nhnAutoscalerMinDelayAfterAdd   = 10
	nhnAutoscalerMinUnneededMinutes = 1
)

func nhnCheckAutoscalerSettings(s irs.ClusterAutoscalerSettings) error {
	if v := s.ScaleDownUnneededMinutes; v != nil && (*v < nhnAutoscalerMinUnneededMinutes || *v > nhnAutoscalerMaxMinutes) {
		return fmt.Errorf("%w: ScaleDownUnneededMinutes(%d): NKS accepts %d to %d minutes", irs.ErrClusterAutoscalerNotSupported, *v, nhnAutoscalerMinUnneededMinutes, nhnAutoscalerMaxMinutes)
	}
	if v := s.ScaleDownDelayAfterAddMinutes; v != nil && (*v < nhnAutoscalerMinDelayAfterAdd || *v > nhnAutoscalerMaxMinutes) {
		return fmt.Errorf("%w: ScaleDownDelayAfterAddMinutes(%d): NKS accepts %d to %d minutes", irs.ErrClusterAutoscalerNotSupported, *v, nhnAutoscalerMinDelayAfterAdd, nhnAutoscalerMaxMinutes)
	}
	if v := s.ScaleDownUtilizationThreshold; v != nil {
		if p := int(math.Round(*v * 100)); p < 1 || p > 100 {
			return fmt.Errorf("%w: ScaleDownUtilizationThreshold(%g): NKS accepts 0.01 to 1 (1 to 100 percent)", irs.ErrClusterAutoscalerNotSupported, *v)
		}
	}
	return nil
}

// nhnAutoscalerInfo reports the settings of the autoscaling node groups when they all agree;
// each node group's values are listed in KeyValueList.
func nhnAutoscalerInfo(list []nhnNodeGroupAutoscale) irs.ClusterAutoscalerInfo {
	info := irs.ClusterAutoscalerInfo{
		Mechanism: irs.ClusterAutoscalerBuiltIn,
		Scope:     irs.ClusterAutoscalerScopeNodeGroup,
		Support:   nhnAutoscalerSupport,
	}
	var settings []irs.ClusterAutoscalerSettings
	for _, ng := range list {
		a := ng.autoscale
		if !a.CaEnable {
			info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "NodeGroup:" + ng.name, Value: "autoscaler disabled"})
			continue
		}
		enabled, unneeded, delay := a.CaScaleDownEnable, a.CaScaleDownUnneededTime, a.CaScaleDownDelayAfterAdd
		threshold := float64(a.CaScaleDownUtilThresh) / 100
		settings = append(settings, irs.ClusterAutoscalerSettings{
			ScaleDownEnabled:              &enabled,
			ScaleDownUnneededMinutes:      &unneeded,
			ScaleDownUtilizationThreshold: &threshold,
			ScaleDownDelayAfterAddMinutes: &delay,
		})
		info.KeyValueList = append(info.KeyValueList, irs.KeyValue{
			Key: "NodeGroup:" + ng.name,
			Value: strings.Join([]string{
				"ScaleDownEnabled=" + strconv.FormatBool(enabled),
				"ScaleDownUnneededMinutes=" + strconv.Itoa(unneeded),
				"ScaleDownUtilizationThreshold=" + strconv.FormatFloat(threshold, 'f', -1, 64),
				"ScaleDownDelayAfterAddMinutes=" + strconv.Itoa(delay),
			}, ","),
		})
	}
	if len(settings) == 0 {
		return info
	}
	first := settings[0]
	same := true
	for _, s := range settings[1:] {
		if *s.ScaleDownEnabled != *first.ScaleDownEnabled || *s.ScaleDownUnneededMinutes != *first.ScaleDownUnneededMinutes ||
			*s.ScaleDownUtilizationThreshold != *first.ScaleDownUtilizationThreshold || *s.ScaleDownDelayAfterAddMinutes != *first.ScaleDownDelayAfterAddMinutes {
			same = false
			break
		}
	}
	if same {
		info.Settings = first
	}
	return info
}

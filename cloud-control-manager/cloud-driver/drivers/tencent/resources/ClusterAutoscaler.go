// Node autoscaler information and scale-down settings of a Kubernetes Cluster (optional ClusterAutoscalerHandler).
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"fmt"
	"math"
	"strconv"

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
	tke "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/tke/v20180525"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// TKE runs the cluster autoscaler for node pools and keeps one option set per cluster
// (DescribeClusterAsGroupOption / ModifyClusterAsGroupOptionAttribute).
// The utilization threshold is a percentage in TKE and a fraction (0-1) in CB-Spider.
// ref: https://www.tencentcloud.com/document/api/457/32005 (ClusterAsGroupOption)
var tencentAutoscalerSupport = irs.ClusterAutoscalerSettingsSupport{
	ScaleDownEnabled:              irs.ClusterAutoscalerReadWrite,
	ScaleDownUnneededMinutes:      irs.ClusterAutoscalerReadWrite,
	ScaleDownUtilizationThreshold: irs.ClusterAutoscalerReadWrite,
	ScaleDownDelayAfterAddMinutes: irs.ClusterAutoscalerReadWrite,
}

func (clusterHandler *TencentClusterHandler) tkeClient() (*tke.Client, error) {
	credential := common.NewCredential(clusterHandler.CredentialInfo.ClientId, clusterHandler.CredentialInfo.ClientSecret)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	return tke.NewClient(credential, clusterHandler.RegionInfo.Region, cpf)
}

func (clusterHandler *TencentClusterHandler) describeAsGroupOption(client *tke.Client, clusterId string) (*tke.ClusterAsGroupOption, error) {
	request := tke.NewDescribeClusterAsGroupOptionRequest()
	request.ClusterId = common.StringPtr(clusterId)
	response, err := client.DescribeClusterAsGroupOption(request)
	if err != nil {
		return nil, err
	}
	if response.Response == nil || response.Response.ClusterAsGroupOption == nil {
		return &tke.ClusterAsGroupOption{}, nil
	}
	return response.Response.ClusterAsGroupOption, nil
}

func (clusterHandler *TencentClusterHandler) GetClusterAutoscaler(clusterIID irs.IID) (irs.ClusterAutoscalerInfo, error) {
	cblogger.Info("Tencent Cloud Driver: called GetClusterAutoscaler()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "GetClusterAutoscaler()")
	start := call.Start()

	client, err := clusterHandler.tkeClient()
	if err == nil {
		var option *tke.ClusterAsGroupOption
		option, err = clusterHandler.describeAsGroupOption(client, clusterIID.SystemId)
		callLogInfo.ElapsedTime = call.Elapsed(start)
		if err == nil {
			calllogger.Info(call.String(callLogInfo))
			return tencentAutoscalerInfo(option), nil
		}
	}
	err = fmt.Errorf("failed to get cluster autoscaler: %w", err)
	cblogger.Error(err)
	callLogInfo.ErrorMSG = err.Error()
	calllogger.Error(call.String(callLogInfo))
	return irs.ClusterAutoscalerInfo{}, err
}

func (clusterHandler *TencentClusterHandler) SetClusterAutoscaler(clusterIID irs.IID, settings irs.ClusterAutoscalerSettings) (irs.ClusterAutoscalerInfo, error) {
	cblogger.Info("Tencent Cloud Driver: called SetClusterAutoscaler()")
	callLogInfo := GetCallLogScheme(clusterHandler.RegionInfo, call.CLUSTER, clusterIID.NameId, "SetClusterAutoscaler()")
	start := call.Start()

	fail := func(err error) (irs.ClusterAutoscalerInfo, error) {
		err = fmt.Errorf("failed to set cluster autoscaler: %w", err)
		cblogger.Error(err)
		callLogInfo.ElapsedTime = call.Elapsed(start)
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		return irs.ClusterAutoscalerInfo{}, err
	}

	client, err := clusterHandler.tkeClient()
	if err != nil {
		return fail(err)
	}
	// Send the whole option set as read, with only the requested settings changed.
	option, err := clusterHandler.describeAsGroupOption(client, clusterIID.SystemId)
	if err != nil {
		return fail(err)
	}
	if v := settings.ScaleDownEnabled; v != nil {
		option.IsScaleDownEnabled = common.BoolPtr(*v)
	}
	if v := settings.ScaleDownUnneededMinutes; v != nil {
		option.ScaleDownUnneededTime = common.Int64Ptr(int64(*v))
	}
	if v := settings.ScaleDownDelayAfterAddMinutes; v != nil {
		option.ScaleDownDelay = common.Int64Ptr(int64(*v))
	}
	if v := settings.ScaleDownUtilizationThreshold; v != nil {
		option.ScaleDownUtilizationThreshold = common.Int64Ptr(int64(math.Round(*v * 100)))
	}

	request := tke.NewModifyClusterAsGroupOptionAttributeRequest()
	request.ClusterId = common.StringPtr(clusterIID.SystemId)
	request.ClusterAsGroupOption = option
	if _, err := client.ModifyClusterAsGroupOptionAttribute(request); err != nil {
		return fail(err)
	}

	option, err = clusterHandler.describeAsGroupOption(client, clusterIID.SystemId)
	if err != nil {
		return fail(err)
	}
	callLogInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Info(call.String(callLogInfo))
	return tencentAutoscalerInfo(option), nil
}

func tencentAutoscalerInfo(option *tke.ClusterAsGroupOption) irs.ClusterAutoscalerInfo {
	info := irs.ClusterAutoscalerInfo{
		Mechanism: irs.ClusterAutoscalerBuiltIn,
		Scope:     irs.ClusterAutoscalerScopeCluster,
		Support:   tencentAutoscalerSupport,
	}
	if option.IsScaleDownEnabled != nil {
		v := *option.IsScaleDownEnabled
		info.Settings.ScaleDownEnabled = &v
	}
	if option.ScaleDownUnneededTime != nil {
		v := int(*option.ScaleDownUnneededTime)
		info.Settings.ScaleDownUnneededMinutes = &v
	}
	if option.ScaleDownDelay != nil {
		v := int(*option.ScaleDownDelay)
		info.Settings.ScaleDownDelayAfterAddMinutes = &v
	}
	if option.ScaleDownUtilizationThreshold != nil {
		v := float64(*option.ScaleDownUtilizationThreshold) / 100
		info.Settings.ScaleDownUtilizationThreshold = &v
	}
	if option.Expander != nil {
		info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "Expander", Value: *option.Expander})
	}
	if option.MaxEmptyBulkDelete != nil {
		info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "MaxEmptyBulkDelete", Value: strconv.FormatInt(*option.MaxEmptyBulkDelete, 10)})
	}
	return info
}

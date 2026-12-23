// Tencent Driver of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Tencent Driver.
//
// by CB-Spider Team, 2022.09.

package tencent

import (
	"regexp"

	as "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/as/v20180419"
	clb "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/clb/v20180317"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
	cvm "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cvm/v20170312"
	tke "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/tke/v20180525"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

func CreateCluster(secret_id string, secret_key string, region_id string, request *tke.CreateClusterRequest) (*tke.CreateClusterResponse, error) {

	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	response, err := client.CreateCluster(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func GetClusters(secret_id string, secret_key string, region_id string) (*tke.DescribeClustersResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	var allClusters []*tke.Cluster
	var offset int64 = 0
	limit := int64(100)
	var lastResponse *tke.DescribeClustersResponse

	for {
		request := tke.NewDescribeClustersRequest()
		request.Offset = &offset
		request.Limit = &limit

		response, err := client.DescribeClusters(request)
		if err != nil {
			return nil, err
		}
		lastResponse = response

		allClusters = append(allClusters, response.Response.Clusters...)
		if response.Response.TotalCount == nil || int64(len(allClusters)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}

	lastResponse.Response.Clusters = allClusters
	return lastResponse, nil
}

func GetCluster(secret_id string, secret_key string, region_id string, cluster_id string) (*tke.DescribeClustersResponse, error) {

	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewDescribeClustersRequest()
	request.ClusterIds = common.StringPtrs([]string{cluster_id})
	response, err := client.DescribeClusters(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func DeleteCluster(secret_id string, secret_key string, region_id string, cluster_id string) (*tke.DeleteClusterResponse, error) {

	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)
	request := tke.NewDeleteClusterRequest()

	request.ClusterId = common.StringPtr(cluster_id)
	request.InstanceDeleteMode = common.StringPtr("terminate") // or "retain"
	response, err := client.DeleteCluster(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func GetClusterVersions(secret_id string, secret_key string, region_id string) (*tke.DescribeVersionsResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewDescribeVersionsRequest()
	response, err := client.DescribeVersions(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func CreateNodeGroup(secret_id string, secret_key string, region_id string, request *tke.CreateClusterNodePoolRequest) (*tke.CreateClusterNodePoolResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)

	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)
	response, err := client.CreateClusterNodePool(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func ListNodeGroup(secret_id string, secret_key string, region_id string, cluster_id string) (*tke.DescribeClusterNodePoolsResponse, error) {

	credential := common.NewCredential(secret_id, secret_key)

	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewDescribeClusterNodePoolsRequest()
	request.ClusterId = common.StringPtr(cluster_id)
	response, err := client.DescribeClusterNodePools(request)
	if err != nil {
		return nil, err
	}
	return response, nil
}

func GetNodeGroup(secret_id string, secret_key string, region_id string, cluster_id string, nodegroup_id string) (*tke.DescribeClusterNodePoolDetailResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewDescribeClusterNodePoolDetailRequest()
	request.ClusterId = common.StringPtr(cluster_id)
	request.NodePoolId = common.StringPtr(nodegroup_id)

	response, err := client.DescribeClusterNodePoolDetail(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func DeleteNodeGroup(secret_id string, secret_key string, region_id string, cluster_id string, nodepool_id string) (*tke.DeleteClusterNodePoolResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewDeleteClusterNodePoolRequest()

	request.ClusterId = common.StringPtr(cluster_id)
	request.NodePoolIds = common.StringPtrs([]string{nodepool_id})
	request.KeepInstance = common.BoolPtr(false)

	response, err := client.DeleteClusterNodePool(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func SetNodeGroupAutoScaling(secret_id string, secret_key string, region_id string, cluster_id string, nodepool_id string, enable bool) (*tke.ModifyClusterNodePoolResponse, error) {

	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewModifyClusterNodePoolRequest()

	request.ClusterId = common.StringPtr(cluster_id)
	request.NodePoolId = common.StringPtr(nodepool_id)
	request.EnableAutoscale = common.BoolPtr(enable)

	response, err := client.ModifyClusterNodePool(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func ChangeNodeGroupScaling(secret_id string, secret_key string, region_id string, autoscaling_id string, desired_count uint64, min_count uint64, max_count uint64) (*as.ModifyAutoScalingGroupResponse, error) {

	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "as.tencentcloudapi.com"
	client, _ := as.NewClient(credential, region_id, cpf)

	request := as.NewModifyAutoScalingGroupRequest()
	request.AutoScalingGroupId = common.StringPtr(autoscaling_id)
	request.DesiredCapacity = common.Uint64Ptr(desired_count)
	request.MinSize = common.Uint64Ptr(min_count)
	request.MaxSize = common.Uint64Ptr(max_count)

	response, err := client.ModifyAutoScalingGroup(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func UpgradeCluster(secret_id string, secret_key string, region_id string, cluster_id string, version string) (*tke.UpdateClusterVersionResponse, error) {

	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewUpdateClusterVersionRequest()
	request.ClusterId = common.StringPtr(cluster_id)
	request.DstVersion = common.StringPtr(version)

	response, err := client.UpdateClusterVersion(request)

	if err != nil {
		return nil, err
	}

	return response, nil
}

func GetAutoScalingGroup(secret_id string, secret_key string, region_id string, auto_scaling_group_id string) (*as.DescribeAutoScalingGroupsResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)

	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "as.tencentcloudapi.com"
	client, _ := as.NewClient(credential, region_id, cpf)

	request := as.NewDescribeAutoScalingGroupsRequest()
	request.AutoScalingGroupIds = common.StringPtrs([]string{auto_scaling_group_id})

	response, err := client.DescribeAutoScalingGroups(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func GetLaunchConfiguration(secret_id string, secret_key string, region_id string, launch_config_id string) (*as.DescribeLaunchConfigurationsResponse, error) {
	// Required steps:
	// Instantiate an authentication object. The Tencent Cloud account key pair `secretId` and `secretKey` need to be passed in as the input parameters
	// This example uses the way to read from the environment variable, so you need to set these two values in the environment variable in advance
	// You can also write the key pair directly into the code, but be careful not to copy, upload, or share the code to others
	// Query the CAM key: https://console.cloud.tencent.com/cam/capi
	credential := common.NewCredential(secret_id, secret_key)

	// Optional steps:
	// Instantiate a client configuration object. You can specify the timeout period and other configuration items
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "as.tencentcloudapi.com"
	// Instantiate an client object
	// The second parameter is the region information. You can directly enter the string "ap-guangzhou" or import the preset constant
	client, _ := as.NewClient(credential, region_id, cpf)

	// Instantiate a request object. You can further set the request parameters according to the API called and actual conditions
	request := as.NewDescribeLaunchConfigurationsRequest()

	request.LaunchConfigurationIds = common.StringPtrs([]string{launch_config_id})

	// The returned "resp" is an instance of the DescribeLaunchConfigurationsResponse class which corresponds to the request object
	response, err := client.DescribeLaunchConfigurations(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func DescribeSecurityGroups(secret_id string, secret_key string, region_id string) (*vpc.DescribeSecurityGroupsResponse, error) {

	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "vpc.tencentcloudapi.com"

	client, _ := vpc.NewClient(credential, region_id, cpf)

	request := vpc.NewDescribeSecurityGroupsRequest()

	response, err := client.DescribeSecurityGroups(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

// DescribeClusterInstances returns all instances (nodes) of the cluster, reading every page.
func DescribeClusterInstances(secret_id string, secret_key string, region_id string, cluster_id string) (*tke.DescribeClusterInstancesResponse, error) {

	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	var all *tke.DescribeClusterInstancesResponse
	var offset, limit int64 = 0, 100
	for {
		request := tke.NewDescribeClusterInstancesRequest()
		request.ClusterId = common.StringPtr(cluster_id)
		request.Offset = common.Int64Ptr(offset)
		request.Limit = common.Int64Ptr(limit)

		response, err := client.DescribeClusterInstances(request)
		if err != nil {
			return nil, err
		}
		if all == nil {
			all = response
		} else {
			all.Response.InstanceSet = append(all.Response.InstanceSet, response.Response.InstanceSet...)
		}
		if int64(len(response.Response.InstanceSet)) < limit {
			break
		}
		offset += limit
	}

	return all, nil
}

// CountScalingGroupInstances returns how many CVM instances of the auto scaling groups still exist
// (a terminated instance is no longer listed). Node pool nodes carry their group in a tag even
// before they join the cluster.
func CountScalingGroupInstances(secret_id string, secret_key string, region_id string, scaling_group_ids []string) (int, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "cvm.tencentcloudapi.com"
	client, _ := cvm.NewClient(credential, region_id, cpf)

	count := 0
	for start := 0; start < len(scaling_group_ids); start += 5 { // at most 5 values per filter
		end := start + 5
		if end > len(scaling_group_ids) {
			end = len(scaling_group_ids)
		}
		request := cvm.NewDescribeInstancesRequest()
		request.Filters = []*cvm.Filter{{
			Name:   common.StringPtr("tag:tencentcloud:autoscaling:auto-scaling-group-id"),
			Values: common.StringPtrs(scaling_group_ids[start:end]),
		}}
		request.Limit = common.Int64Ptr(1)
		response, err := client.DescribeInstances(request)
		if err != nil {
			return 0, err
		}
		if response.Response.TotalCount != nil {
			count += int(*response.Response.TotalCount)
		}
	}
	return count, nil
}

// ListClusterLoadBalancerIds returns the IDs of the CLBs that TKE created and owns for the cluster
// (e.g. the API server CLB "<cluster-id>_default_kubernetes-extranet"). TKE tags them with
// tke-clusterId=<cluster-id> and tke-lifecycle-owner=tke, and deletes them itself after the cluster.
func ListClusterLoadBalancerIds(secret_id string, secret_key string, region_id string, cluster_id string) ([]string, error) {
	if cluster_id == "" {
		return nil, nil
	}
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "clb.tencentcloudapi.com"
	client, _ := clb.NewClient(credential, region_id, cpf)

	var ids []string
	const limit = 100
	for offset := int64(0); ; offset += limit {
		request := clb.NewDescribeLoadBalancersRequest()
		request.Filters = clusterLoadBalancerFilters(cluster_id)
		request.Offset = common.Int64Ptr(offset)
		request.Limit = common.Int64Ptr(limit)
		response, err := client.DescribeLoadBalancers(request)
		if err != nil {
			return nil, err
		}
		for _, lb := range response.Response.LoadBalancerSet {
			if lb != nil && lb.LoadBalancerId != nil {
				ids = append(ids, *lb.LoadBalancerId)
			}
		}
		if len(response.Response.LoadBalancerSet) < limit {
			return ids, nil
		}
	}
}

// clusterLoadBalancerFilters returns the DescribeLoadBalancers filters for the CLBs that TKE owns for the cluster.
func clusterLoadBalancerFilters(cluster_id string) []*clb.Filter {
	return []*clb.Filter{
		{Name: common.StringPtr("tag:tke-clusterId"), Values: common.StringPtrs([]string{cluster_id})},
		{Name: common.StringPtr("tag:tke-lifecycle-owner"), Values: common.StringPtrs([]string{"tke"})},
	}
}

// CountLoadBalancers returns how many of the given CLBs still exist.
func CountLoadBalancers(secret_id string, secret_key string, region_id string, load_balancer_ids []string) (int, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "clb.tencentcloudapi.com"
	client, _ := clb.NewClient(credential, region_id, cpf)

	count := 0
	for start := 0; start < len(load_balancer_ids); start += 20 { // at most 20 IDs per request
		end := start + 20
		if end > len(load_balancer_ids) {
			end = len(load_balancer_ids)
		}
		request := clb.NewDescribeLoadBalancersRequest()
		request.LoadBalancerIds = common.StringPtrs(load_balancer_ids[start:end])
		request.Limit = common.Int64Ptr(20)
		response, err := client.DescribeLoadBalancers(request)
		if err != nil {
			return 0, err
		}
		count += len(response.Response.LoadBalancerSet)
	}
	return count, nil
}

func CreateClusterEndpoint(secret_id string, secret_key string, region_id string,
	cluster_id string, security_group_id string) (*tke.CreateClusterEndpointResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewCreateClusterEndpointRequest()
	request.ClusterId = common.StringPtr(cluster_id)
	request.SecurityGroup = common.StringPtr(security_group_id)
	request.IsExtranet = common.BoolPtr(true)
	response, err := client.CreateClusterEndpoint(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func DeleteClusterEndpoint(secret_id string, secret_key string, region_id string, cluster_id string) (*tke.DeleteClusterEndpointResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewDeleteClusterEndpointRequest()
	request.ClusterId = common.StringPtr(cluster_id)
	request.IsExtranet = common.BoolPtr(true)
	response, err := client.DeleteClusterEndpoint(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func GetClusterEndpoint(secret_id string, secret_key string, region_id string, cluster_id string) (*tke.DescribeClusterEndpointsResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewDescribeClusterEndpointsRequest()
	request.ClusterId = common.StringPtr(cluster_id)
	response, err := client.DescribeClusterEndpoints(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func GetClusterEndpointStatus(secret_id string, secret_key string, region_id string, cluster_id string) (*tke.DescribeClusterEndpointStatusResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewDescribeClusterEndpointStatusRequest()
	request.ClusterId = common.StringPtr(cluster_id)
	request.IsExtranet = common.BoolPtr(true)

	response, err := client.DescribeClusterEndpointStatus(request)
	if err != nil {
		return nil, err
	}

	return response, nil
}

func GetClusterKubeconfig(secret_id string, secret_key string, region_id string, cluster_id string) (string, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewDescribeClusterKubeconfigRequest()
	request.ClusterId = common.StringPtr(cluster_id)
	response, err := client.DescribeClusterKubeconfig(request)
	if err != nil {
		return "nil", err
	}

	kubeconfig := *response.Response.Kubeconfig

	// Tencent TKE returns kubeconfig YAML where user/name identifier fields are
	// bare integers (UIN account IDs, e.g. 100000123456). kubectl (client-go)
	// requires these fields to be YAML strings. Fix by quoting them directly on
	// the raw YAML string — more reliable than a marshal/unmarshal round-trip
	// which re-introduces integer types via yaml.v2 map[interface{}]interface{}.
	kubeconfig = reKubeconfigIntegerField.ReplaceAllString(kubeconfig, `${1}"${2}"`)

	return kubeconfig, nil
}

// reKubeconfigIntegerField matches kubeconfig YAML lines where a string-typed
// identifier field (user, name, current-context) contains a bare integer value.
// Tencent TKE UIN account IDs (e.g. 100000123456) are returned as integers by
// the DescribeClusterKubeconfig API but kubectl expects them as strings.
var reKubeconfigIntegerField = regexp.MustCompile(`(?m)^([ \t]*(?:user|name|current-context): )(\d+)[ \t]*$`)

// ListUpgradeAbleInstances returns the cluster nodes that an upgrade of the given type can upgrade:
// "major" (in place, to the control plane's minor version) or "hot" (in place, to its patch version).
func ListUpgradeAbleInstances(secret_id string, secret_key string, region_id string, cluster_id string, upgrade_type string) ([]*tke.UpgradeAbleInstancesItem, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	var items []*tke.UpgradeAbleInstancesItem
	var offset int64
	const limit int64 = 100
	for {
		request := tke.NewCheckInstancesUpgradeAbleRequest()
		request.ClusterId = common.StringPtr(cluster_id)
		request.UpgradeType = common.StringPtr(upgrade_type)
		request.Offset = common.Int64Ptr(offset)
		request.Limit = common.Int64Ptr(limit)
		response, err := client.CheckInstancesUpgradeAble(request)
		if err != nil {
			return nil, err
		}
		page := response.Response.UpgradeAbleInstances
		items = append(items, page...)
		if len(page) == 0 || response.Response.Total == nil || int64(len(items)) >= *response.Response.Total {
			return items, nil
		}
		offset += limit
	}
}

// UpgradeClusterInstances starts an upgrade task of the given type for the given nodes.
func UpgradeClusterInstances(secret_id string, secret_key string, region_id string, cluster_id string, upgrade_type string, instance_ids []string) (*tke.UpgradeClusterInstancesResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewUpgradeClusterInstancesRequest()
	request.ClusterId = common.StringPtr(cluster_id)
	request.Operation = common.StringPtr("create")
	request.UpgradeType = common.StringPtr(upgrade_type)
	request.InstanceIds = common.StringPtrs(instance_ids)
	return client.UpgradeClusterInstances(request)
}

// GetUpgradeInstanceProgress returns the progress of the cluster's node upgrade task.
func GetUpgradeInstanceProgress(secret_id string, secret_key string, region_id string, cluster_id string) (*tke.GetUpgradeInstanceProgressResponse, error) {
	credential := common.NewCredential(secret_id, secret_key)
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Endpoint = "tke.tencentcloudapi.com"
	client, _ := tke.NewClient(credential, region_id, cpf)

	request := tke.NewGetUpgradeInstanceProgressRequest()
	request.ClusterId = common.StringPtr(cluster_id)
	request.Limit = common.Int64Ptr(100)
	return client.GetUpgradeInstanceProgress(request)
}

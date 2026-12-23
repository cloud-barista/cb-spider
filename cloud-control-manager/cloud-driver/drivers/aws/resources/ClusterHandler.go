package resources

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/autoscaling"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/eks"
	"github.com/aws/aws-sdk-go/service/elb"
	"github.com/aws/aws-sdk-go/service/iam"
	"github.com/aws/aws-sdk-go/service/sts"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AwsClusterHandler struct {
	Region         idrv.RegionInfo
	CredentialInfo idrv.CredentialInfo // used by the aws-sdk-go-v2 EKS client (ClusterEBSCSIPodIdentity.go)
	Client         *eks.EKS
	EC2Client      *ec2.EC2
	ELBClient      *elb.ELB // Classic ELB client, used to clean up Load Balancers that EKS clusters auto-create (ref: cloud-barista/cb-spider#1208)
	Iam            *iam.IAM
	StsClient      *sts.STS
	AutoScaling    *autoscaling.AutoScaling
	TagHandler     *AwsTagHandler
}

const (
	NODEGROUP_TAG string = "nodegroup"

	// Tag that the Kubernetes in-tree AWS cloud provider attaches to a Classic Load Balancer
	// it auto-creates for a type=LoadBalancer Service. EKS does not clean these up on cluster
	// deletion, so cb-spider has to find and remove them itself. (ref: cloud-barista/cb-spider#1208)
	k8sClusterOwnershipTagPrefix = "kubernetes.io/cluster/"
	k8sClusterOwnershipTagValue  = "owned"

	clusterStatusCreating = "CREATING"
	clusterStatusActive   = "ACTIVE"
	clusterStatusDeleting = "DELETING"
	clusterStatusFailed   = "FAILED"
	clusterStatusUpdating = "UPDATING"
	clusterStatusPending  = "PENDING"

	nodeGroupStatusCreating     = "CREATING"
	nodeGroupStatusActive       = "ACTIVE"
	nodeGroupStatusUpdating     = "UPDATING"
	nodeGroupStatusDeleting     = "DELETING"
	nodeGroupStatusCreateFailed = "CREATE_FAILED"
	nodeGroupStatusDeleteFailed = "DELETE_FAILED"
	nodeGroupStatusDegraded     = "DEGRADED"
)

const (
	// set up EKS token duration: 15 minutes (max 1 hour)
	EKS_TOKEN_DURATION = 15 * time.Minute

	httpPutResponseHopLimitIs2 = 2
)

// getServerAddress returns the Spider server address from SERVER_ADDRESS env variable
func getServerAddress() string {
	hostEnv := os.Getenv("SERVER_ADDRESS")
	if hostEnv == "" {
		return "localhost:1024"
	}

	// "1.2.3.4" or "localhost"
	if !strings.Contains(hostEnv, ":") {
		return hostEnv + ":1024"
	}

	// ":31024" => "localhost:31024"
	if strings.HasPrefix(hostEnv, ":") {
		return "localhost" + hostEnv
	}

	// "1.2.3.4:31024" or "localhost:31024"
	return hostEnv
}

//------ Cluster Management

/*
	AWS Cluster requires a Role as a prerequisite.
	For now, roleName is set to spider-eks-role; the Role's ARN is looked up at creation time.
*/

//------ AMI Analysis Helper Functions

// eksAMITypes is the single source of truth for supported EKS AMI Type strings.
// Hardcoded due to AWS SDK v1.39.4 (2021) lacking recent AMI type constants.
// TODO: After upgrading to AWS SDK v1.50+, replace with eks.AMITypes_Values()
// Excludes deprecated AL2 types (K8s ≤1.32 only) and CUSTOM type.
var eksAMITypes = []string{
	"AL2023_x86_64_STANDARD",
	"AL2023_ARM_64_STANDARD",
	"AL2023_x86_64_NVIDIA",
	"AL2023_ARM_64_NVIDIA",
	"AL2023_x86_64_NEURON",
	"BOTTLEROCKET_ARM_64",
	"BOTTLEROCKET_x86_64",
	"BOTTLEROCKET_ARM_64_NVIDIA",
	"BOTTLEROCKET_x86_64_NVIDIA",
	"WINDOWS_CORE_2019_x86_64",
	"WINDOWS_FULL_2019_x86_64",
	"WINDOWS_CORE_2022_x86_64",
	"WINDOWS_FULL_2022_x86_64",
	"WINDOWS_CORE_2025_x86_64",
	"WINDOWS_FULL_2025_x86_64",
}

// isValidEKSAMIType reports whether s is a known EKS AMI Type string.
// EKS AMI Types are predefined constants (e.g. AL2023_x86_64_STANDARD) and must
// NOT be confused with EC2 AMI IDs (ami-xxxxxxxxxxxxxxxxx).
// When a caller passes an EKS AMI Type directly, it is forwarded to AWS EKS as-is.
func isValidEKSAMIType(s string) bool {
	for _, t := range eksAMITypes {
		if t == s {
			return true
		}
	}
	return false
}

// isEC2LaunchTemplateID reports whether s is an EC2 Launch Template ID (lt-[0-9a-f]{17}).
func isEC2LaunchTemplateID(s string) bool {
	if !strings.HasPrefix(s, "lt-") {
		return false
	}
	suffix := s[3:]
	if len(suffix) != 17 {
		return false
	}
	for _, c := range suffix {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// getAvailableAMITypesMessage returns a human-readable list of supported EKS AMI Types.
func getAvailableAMITypesMessage() string {
	msg := "Available EKS AMI Types:\n- " + strings.Join(eksAMITypes, "\n- ")
	msg += "\n\n⚠️  Important Notes:"
	msg += "\n- AL2023 types require Kubernetes ≥ 1.30"
	msg += "\n- Bottlerocket types support all Kubernetes versions"
	msg += "\n- For Windows workloads, use WINDOWS_* types"
	msg += "\n\nRefer to AWS EKS documentation for detailed compatibility."
	return msg
}

// ------ Cluster Management
func (ClusterHandler *AwsClusterHandler) CreateCluster(clusterReqInfo irs.ClusterInfo) (irs.ClusterInfo, error) {
	// validation check

	reqSecurityGroupIds := clusterReqInfo.Network.SecurityGroupIIDs
	var securityGroupIds []*string
	for _, securityGroupIID := range reqSecurityGroupIds {
		securityGroupIds = append(securityGroupIds, aws.String(securityGroupIID.SystemId))
	}

	reqSubnetIds := clusterReqInfo.Network.SubnetIIDs
	var subnetIds []*string
	for _, subnetIID := range reqSubnetIds {
		subnetIds = append(subnetIds, aws.String(subnetIID.SystemId))
	}

	// AWS requires a pre-created Role. The role name is currently fixed as follows (to be improved later).
	// Example) cluster: cloud-barista-eks-cluster-role, Node: cloud-barista-eks-nodegroup-role
	eksRoleName := "cloud-barista-eks-cluster-role"
	// get or create Role Arn
	eksRole, err := ClusterHandler.getOrCreateEKSClusterRole(eksRoleName)
	if err != nil {
		cblogger.Error(err)
		// role is required.
		return irs.ClusterInfo{}, fmt.Errorf("failed to get or create EKS cluster role: %w", err)
	}
	roleArn := eksRole.Role.Arn

	reqK8sVersion := clusterReqInfo.Version

	tagsMap, err := ConvertTagListToTagsMap(clusterReqInfo.TagList, clusterReqInfo.IId.NameId)
	if err != nil {
		return irs.ClusterInfo{}, fmt.Errorf("failed to convert tags map: %w", err)
	}

	// create cluster
	input := &eks.CreateClusterInput{
		Name: aws.String(clusterReqInfo.IId.NameId),
		ResourcesVpcConfig: &eks.VpcConfigRequest{
			SecurityGroupIds: securityGroupIds,
			SubnetIds:        subnetIds,
		},
		RoleArn: roleArn,
		Tags:    tagsMap,
	}

	// EKS version handling (Spider input format: "1.23.4" / AWS format: "1.23")
	if reqK8sVersion != "" {
		arrVer := strings.Split(reqK8sVersion, ".")
		switch len(arrVer) {
		case 2: // use as-is
			input.Version = aws.String(reqK8sVersion)
		case 3: // take only the first two parts (normal input format)
			input.Version = aws.String(arrVer[0] + "." + arrVer[1])
		default: // for other cases, the CSP default (latest version) is applied
		}
	}

	cblogger.Debug(input)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   ClusterHandler.Region.Zone,
		ResourceType: call.CLUSTER,
		ResourceName: clusterReqInfo.IId.NameId,
		CloudOSAPI:   "CreateCluster()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := ClusterHandler.Client.CreateCluster(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case eks.ErrCodeResourceInUseException:
				cblogger.Error(eks.ErrCodeResourceInUseException, aerr.Error())
			case eks.ErrCodeResourceLimitExceededException:
				cblogger.Error(eks.ErrCodeResourceLimitExceededException, aerr.Error())
			case eks.ErrCodeInvalidParameterException:
				cblogger.Error(eks.ErrCodeInvalidParameterException, aerr.Error())
			case eks.ErrCodeClientException:
				cblogger.Error(eks.ErrCodeClientException, aerr.Error())
			case eks.ErrCodeServerException:
				cblogger.Error(eks.ErrCodeServerException, aerr.Error())
			case eks.ErrCodeServiceUnavailableException:
				cblogger.Error(eks.ErrCodeServiceUnavailableException, aerr.Error())
			case eks.ErrCodeUnsupportedAvailabilityZoneException:
				cblogger.Error(eks.ErrCodeUnsupportedAvailabilityZoneException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return irs.ClusterInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug(result)

	/*// Changed from Sync Call to Async Call - Issue:#716
	//----- wait until Status=COMPLETE -----//  :  check via cluster describe .status
	errWait := ClusterHandler.WaitUntilClusterActive(result.Cluster.Identity.String())
	if errWait != nil {
		cblogger.Error(errWait)
		return irs.ClusterInfo{}, errWait
	}
	*/

	/*
		// add node groups
		clusterIID := irs.IID{NameId: clusterReqInfo.IId.NameId, SystemId: result.Cluster.Identity.String()}
		nodeGroupInfoList := clusterReqInfo.NodeGroupList
		for _, nodeGroupInfo := range nodeGroupInfoList {
			resultNodeGroupInfo, nodeGroupErr := ClusterHandler.AddNodeGroup(clusterIID, nodeGroupInfo)
			if nodeGroupErr != nil {
				cblogger.Error(err.Error())
			}
			cblogger.Debug(resultNodeGroupInfo)

		//----- wait until Status=COMPLETE -----//  :  query after all Nodegroups are created
	*/

	clusterReqInfo.IId.SystemId = *result.Cluster.Name
	clusterInfo, errClusterInfo := ClusterHandler.GetCluster(clusterReqInfo.IId)
	if errClusterInfo != nil {
		cblogger.Error(errClusterInfo.Error())
		return irs.ClusterInfo{}, errClusterInfo
	}
	clusterInfo.IId.NameId = clusterReqInfo.IId.NameId
	clusterInfo.TagList, _ = ClusterHandler.TagHandler.ListTag(irs.CLUSTER, clusterInfo.IId)

	//--- install CSI driver and pod identity agent for EBS
	csiagenterr := ClusterHandler.InstallEBSCSIDriverAndPodIdentityAgentIfNotExists(clusterInfo.IId.SystemId)
	if csiagenterr != nil {
		cblogger.Errorf("Failed to install EBS CSI Driver and pod identity agent: %v", csiagenterr)
		return irs.ClusterInfo{}, csiagenterr
	}
	//--- end of install CSI driver for EBS

	return clusterInfo, nil
}

// WaitUntilNodegroupActive waits until the Nodegroup reaches Active state.
func (ClusterHandler *AwsClusterHandler) WaitUntilNodegroupActive(clusterName string, nodegroupName string) error {
	cblogger.Debugf("Cluster Name : [%s] / NodegroupName : [%s]", clusterName, nodegroupName)
	input := &eks.DescribeNodegroupInput{
		ClusterName:   aws.String(clusterName),
		NodegroupName: aws.String(nodegroupName),
	}

	err := ClusterHandler.Client.WaitUntilNodegroupActive(input)
	if err != nil {
		cblogger.Errorf("failed to wait until Nodegroup Active : %v", err)
		return err
	}
	cblogger.Debug("=========WaitUntilNodegroupActive() done")
	return nil
}

// WaitUntilClusterActive waits until the Cluster reaches Active state.
func (ClusterHandler *AwsClusterHandler) WaitUntilClusterActive(clusterName string) error {
	cblogger.Debugf("Cluster Name : [%s]", clusterName)
	input := &eks.DescribeClusterInput{
		Name: aws.String(clusterName),
	}

	// The AWS SDK's WaitUntilClusterActive internally implements a polling mechanism.
	err := ClusterHandler.Client.WaitUntilClusterActive(input)
	if err != nil {
		cblogger.Errorf("failed to wait until cluster Active: %v", err)
		return err
	}
	cblogger.Debug("=========WaitUntilClusterActive() ended")
	return nil
}

func (ClusterHandler *AwsClusterHandler) ListCluster() ([]*irs.ClusterInfo, error) {
	if ClusterHandler == nil {
		cblogger.Error("ClusterHandlerIs nil")
		return nil, errors.New("ClusterHandler is nil")

	}

	cblogger.Debug(ClusterHandler)
	if ClusterHandler.Client == nil {
		cblogger.Error(" ClusterHandler.Client Is nil")
		return nil, errors.New("ClusterHandler is nil")
	}

	input := &eks.ListClustersInput{}
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   ClusterHandler.Region.Zone,
		ResourceType: call.CLUSTER,
		ResourceName: "List()",
		CloudOSAPI:   "ListClusters()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	// ListClusters returns at most 100 clusters per page: read every page.
	var clusterNames []*string
	err := ClusterHandler.Client.ListClustersPages(input, func(page *eks.ListClustersOutput, lastPage bool) bool {
		clusterNames = append(clusterNames, page.Clusters...)
		return true
	})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case eks.ErrCodeInvalidParameterException:
				cblogger.Error(eks.ErrCodeInvalidParameterException, aerr.Error())
			case eks.ErrCodeClientException:
				cblogger.Error(eks.ErrCodeClientException, aerr.Error())
			case eks.ErrCodeServerException:
				cblogger.Error(eks.ErrCodeServerException, aerr.Error())
			case eks.ErrCodeServiceUnavailableException:
				cblogger.Error(eks.ErrCodeServiceUnavailableException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug(clusterNames)

	clusterList := []*irs.ClusterInfo{}
	for _, clusterName := range clusterNames {
		name := aws.StringValue(clusterName)
		clusterInfo, err := ClusterHandler.GetCluster(irs.IID{SystemId: name})
		if err != nil {
			if isEKSNotFound(err) {
				// The cluster was deleted after ListClusters: leave it out, as GetCluster reports it as not found.
				cblogger.Infof("ListCluster: cluster %s is gone, so it is left out: %v", name, err)
				continue
			}
			// Keep the cluster with its name, and report the failed lookup.
			cblogger.Error(err)
			clusterInfo = irs.ClusterInfo{IId: irs.IID{SystemId: name}}
			clusterInfo.KeyValueList = append(clusterInfo.KeyValueList, irs.KeyValue{Key: clusterLookupErrorKey, Value: err.Error()})
		}
		clusterList = append(clusterList, &clusterInfo)
	}
	return clusterList, nil

}

const clusterLookupErrorKey = "LookupError"

// hasLookupError reports whether a KeyValueList carries a LookupError entry.
func hasLookupError(kvList []irs.KeyValue) bool {
	for _, kv := range kvList {
		if kv.Key == clusterLookupErrorKey {
			return true
		}
	}
	return false
}

func (ClusterHandler *AwsClusterHandler) GetCluster(clusterIID irs.IID) (irs.ClusterInfo, error) {
	input := &eks.DescribeClusterInput{
		Name: aws.String(clusterIID.SystemId),
	}

	cblogger.Debug(input)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   ClusterHandler.Region.Zone,
		ResourceType: call.CLUSTER,
		ResourceName: clusterIID.SystemId,
		CloudOSAPI:   "DescribeCluster()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := ClusterHandler.Client.DescribeCluster(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case eks.ErrCodeResourceNotFoundException:
				cblogger.Error(eks.ErrCodeResourceNotFoundException, aerr.Error())
			case eks.ErrCodeClientException:
				cblogger.Error(eks.ErrCodeClientException, aerr.Error())
			case eks.ErrCodeServerException:
				cblogger.Error(eks.ErrCodeServerException, aerr.Error())
			case eks.ErrCodeServiceUnavailableException:
				cblogger.Error(eks.ErrCodeServiceUnavailableException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return irs.ClusterInfo{}, fmt.Errorf("failed to describe cluster %s: %w", clusterIID.SystemId, err)
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug(result)

	if result.Cluster == nil {
		return irs.ClusterInfo{}, fmt.Errorf("cluster %s not found (empty DescribeCluster result)", clusterIID.SystemId)
	}

	clusterInfo := irs.ClusterInfo{
		IId:         irs.IID{NameId: "", SystemId: aws.StringValue(result.Cluster.Name)},
		Version:     aws.StringValue(result.Cluster.Version),
		CreatedTime: aws.TimeValue(result.Cluster.CreatedAt),
		Status:      convertClusterStatusToClusterInfoStatus(aws.StringValue(result.Cluster.Status)),
		AccessInfo:  irs.AccessInfo{},
	}
	/*
		NodeGroupList []NodeGroupInfo
		Addons        AddonsInfo
	*/

	if !reflect.ValueOf(result.Cluster.Endpoint).IsNil() {
		clusterInfo.AccessInfo.Endpoint = *result.Cluster.Endpoint
	}
	// The CertificateAuthority and Endpoint are not set while the cluster is being created or deleted.
	if result.Cluster.Endpoint != nil && result.Cluster.CertificateAuthority != nil && result.Cluster.CertificateAuthority.Data != nil {
		clusterInfo.AccessInfo.Kubeconfig = ClusterHandler.getKubeConfig(result)
	}

	if !reflect.ValueOf(result.Cluster.ResourcesVpcConfig).IsNil() {
		clusterInfo.Network.VpcIID = irs.IID{SystemId: aws.StringValue(result.Cluster.ResourcesVpcConfig.VpcId)}

		// Subnet handling
		if len(result.Cluster.ResourcesVpcConfig.SubnetIds) > 0 {
			for _, curSubnetId := range result.Cluster.ResourcesVpcConfig.SubnetIds {
				clusterInfo.Network.SubnetIIDs = append(clusterInfo.Network.SubnetIIDs, irs.IID{SystemId: aws.StringValue(curSubnetId)})
			}
		}

		// Cluster security group handling
		//@TODO - This security group is auto-created at cluster creation time, so it is intentionally excluded from the CB security group list for now.
		if !reflect.ValueOf(result.Cluster.ResourcesVpcConfig.ClusterSecurityGroupId).IsNil() {
			//if *result.Cluster.ResourcesVpcConfig.ClusterSecurityGroupId != "" {
			/*
				for _, curSecurityGroupId := range result.Cluster.ResourcesVpcConfig.SecurityGroupIds {
					clusterInfo.Network.SecurityGroupIIDs = append(clusterInfo.Network.SecurityGroupIIDs, irs.IID{SystemId: *curSecurityGroupId})
				}
			*/
		}

		// Security group handling: corresponds to "additional security groups"
		if len(result.Cluster.ResourcesVpcConfig.SecurityGroupIds) > 0 {
			for _, curSecurityGroupId := range result.Cluster.ResourcesVpcConfig.SecurityGroupIds {
				clusterInfo.Network.SecurityGroupIIDs = append(clusterInfo.Network.SecurityGroupIIDs, irs.IID{SystemId: aws.StringValue(curSecurityGroupId)})
			}
		}
	}

	// Using irs.StructToKeyValueList()
	clusterInfo.KeyValueList = irs.StructToKeyValueList(result.Cluster)
	clusterInfo.Network.KeyValueList = irs.StructToKeyValueList(result.Cluster.ResourcesVpcConfig)

	clusterInfo.TagList = itemTags(ClusterHandler.TagHandler, irs.CLUSTER, clusterInfo.IId, &clusterInfo.KeyValueList)

	// While the cluster is being deleted, its node groups and addons are being deleted too.
	// Looking them up would only cost API calls on every delete poll, and a lookup error
	// ("not found") would end the delete wait too early. Return what the cluster record holds.
	if clusterInfo.Status == irs.ClusterDeleting {
		return clusterInfo, nil
	}

	// Node group handling
	resNodeGroupList, errNodeGroup := ClusterHandler.ListNodeGroup(clusterInfo.IId)
	if errNodeGroup != nil {
		errNodeGroup = fmt.Errorf("failed to get the node groups of cluster %s: %w", clusterIID.SystemId, errNodeGroup)
		cblogger.Error(errNodeGroup)
		return irs.ClusterInfo{}, errNodeGroup
	}

	cblogger.Debug(resNodeGroupList)

	// Node group type conversion
	for _, curNodeGroup := range resNodeGroupList {
		cblogger.Debugf("Node Group : [%s]", curNodeGroup.IId.NameId)
		// A node group whose lookup failed carries only its LookupError: keep it.
		if !hasLookupError(curNodeGroup.KeyValueList) {
			curNodeGroup.KeyValueList = irs.StructToKeyValueList(curNodeGroup)
		}
		clusterInfo.NodeGroupList = append(clusterInfo.NodeGroupList, *curNodeGroup)
	}

	// Addons handling
	addons, err := ClusterHandler.ListAddons(clusterIID)
	if err != nil {
		err = fmt.Errorf("failed to get the addons of cluster %s: %w", clusterIID.SystemId, err)
		cblogger.Error(err)
		return irs.ClusterInfo{}, err
	}
	clusterInfo.Addons = addons

	cblogger.Debug(clusterInfo)

	return clusterInfo, nil
}

func (ClusterHandler *AwsClusterHandler) ListAddons(clusterIID irs.IID) (irs.AddonsInfo, error) {
	input := &eks.ListAddonsInput{
		ClusterName: aws.String(clusterIID.SystemId),
	}

	result, err := ClusterHandler.Client.ListAddons(input)
	if err != nil {
		cblogger.Error(err)
		return irs.AddonsInfo{}, err
	}

	addonsInfo := irs.AddonsInfo{}
	for _, addonName := range result.Addons {
		if addonName == nil {
			continue
		}
		addonInfo, err := ClusterHandler.GetAddon(clusterIID, *addonName)
		if err != nil {
			cblogger.Error(err)
			// An addon removed after the list call is left out; any other failure is
			// reported instead of dropping the addon without a word.
			if !isEKSNotFound(err) {
				addonsInfo.KeyValueList = append(addonsInfo.KeyValueList, irs.KeyValue{Key: clusterLookupErrorKey,
					Value: fmt.Sprintf("failed to get the addon %s: %v", *addonName, err)})
			}
			continue
		}
		addonsInfo.KeyValueList = append(addonsInfo.KeyValueList, addonInfo.KeyValueList...)
	}

	return addonsInfo, nil
}

func (ClusterHandler *AwsClusterHandler) GetAddon(clusterIID irs.IID, addonName string) (irs.AddonsInfo, error) {
	input := &eks.DescribeAddonInput{
		ClusterName: aws.String(clusterIID.SystemId),
		AddonName:   aws.String(addonName),
	}

	result, err := ClusterHandler.Client.DescribeAddon(input)
	if err != nil {
		cblogger.Error(err)
		return irs.AddonsInfo{}, err
	}

	addonInfo := irs.AddonsInfo{
		KeyValueList: irs.StructToKeyValueList(result.Addon),
	}

	return addonInfo, nil
}

func (ClusterHandler *AwsClusterHandler) getKubeConfig(clusterDesc *eks.DescribeClusterOutput) string {
	// Return dynamic token kubeconfig instead of static token
	return ClusterHandler.getDynamicKubeConfig(clusterDesc)
}

// getStaticKubeConfig generates kubeconfig with embedded static token
func (ClusterHandler *AwsClusterHandler) getStaticKubeConfig(clusterDesc *eks.DescribeClusterOutput) string {

	cluster := clusterDesc.Cluster

	// create kubeconfig with EKS token
	token, _, err := ClusterHandler.generateEKSToken(*cluster.Name)
	if err != nil {
		cblogger.Errorf("Failed to generate EKS token: %v", err)
		// empty token when error occurs
		token = ""
	}

	// Generate kubeconfig content with the token
	kubeconfigContent := fmt.Sprintf(`apiVersion: v1
clusters:
- cluster:
    server: %s
    certificate-authority-data: %s
  name: %s
contexts:
- context:
    cluster: %s
    user: aws-token
  name: %s
current-context: %s
kind: Config
preferences: {}
users:
- name: aws-token
  user:
    token: %s
`, *cluster.Endpoint, *cluster.CertificateAuthority.Data, *cluster.Name, *cluster.Name, *cluster.Name, *cluster.Name, token)

	return kubeconfigContent
}

// getDynamicKubeConfig generates kubeconfig with exec-based dynamic token
// Credentials are read from ~/.cb-spider/.spider-credential file at kubectl execution time
// The credentials file should contain: SPIDER_USERNAME=<username> and SPIDER_PASSWORD=<password>
func (ClusterHandler *AwsClusterHandler) getDynamicKubeConfig(clusterDesc *eks.DescribeClusterOutput) string {

	cluster := clusterDesc.Cluster

	// Get Spider server address from environment variable
	serverAddr := getServerAddress()

	// Generate kubeconfig content with exec-based dynamic token
	// Credentials are sourced from ~/.cb-spider/.spider-credential at runtime (not embedded in kubeconfig)
	kubeconfigContent := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- cluster:
    server: %s
    certificate-authority-data: %s
  name: %s
contexts:
- context:
    cluster: %s
    user: aws-dynamic-token
  name: %s
current-context: %s
users:
- name: aws-dynamic-token
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1
      interactiveMode: Never
      command: sh
      args:
      - -c
      - ". ~/.cb-spider/.spider-credential && curl -s -u \"$SPIDER_USERNAME:$SPIDER_PASSWORD\" \"http://%s/spider/cluster/CLUSTER_NAME_PLACEHOLDER/token?ConnectionName=CONNECTION_NAME_PLACEHOLDER\""
`, *cluster.Endpoint, *cluster.CertificateAuthority.Data, *cluster.Name, *cluster.Name, *cluster.Name, *cluster.Name, serverAddr)

	return kubeconfigContent
}

// create EKS token using AWS STS
// generateEKSToken returns the EKS bearer token and the time it stops being accepted.
//
// The expiry is derived from the presigned URL itself (X-Amz-Date + X-Amz-Expires) rather
// than from time.Now(), so it tracks the value STS actually enforces even if the duration
// constant changes. One minute is subtracted for cushion, mirroring the official
// aws-iam-authenticator, so that a request started just before the boundary does not
// arrive after it (clock skew, network latency, signing-time drift).
// Ref: kubernetes-sigs/aws-iam-authenticator pkg/token/token.go
//
// A zero expiry is returned when it cannot be determined; callers must treat that as
// "unknown" rather than "expired".
func (ClusterHandler *AwsClusterHandler) generateEKSToken(clusterName string) (string, time.Time, error) {
	if ClusterHandler.StsClient == nil {
		return "", time.Time{}, fmt.Errorf("STS client not available")
	}

	// create request for GetCallerIdentity
	input := &sts.GetCallerIdentityInput{}
	req, _ := ClusterHandler.StsClient.GetCallerIdentityRequest(input)

	req.HTTPRequest.Header.Set("x-k8s-aws-id", clusterName)

	// set 15 minutes expiration for presigned URL(max is 1 hour)
	duration := EKS_TOKEN_DURATION
	presignedURL, err := req.Presign(duration)
	if err != nil {
		cblogger.Errorf("Failed to create presigned URL: %v", err)
		return "", time.Time{}, fmt.Errorf("failed to create presigned URL: %w", err)
	}

	encodedURL := base64.RawURLEncoding.EncodeToString([]byte(presignedURL))

	// prepend "k8s-aws-v1." to the encoded URL
	token := "k8s-aws-v1." + encodedURL

	return token, eksTokenExpiry(presignedURL), nil
}

// eksTokenExpiryCushion is subtracted from the presigned URL expiry so that a request
// started just before the boundary is not rejected on arrival. The official
// aws-iam-authenticator uses the same one-minute cushion.
const eksTokenExpiryCushion = 1 * time.Minute

// eksTokenExpiry reads X-Amz-Date and X-Amz-Expires from a presigned STS URL and returns
// when the derived token stops being usable. It returns the zero time when the URL cannot
// be parsed, which callers treat as "expiry unknown".
func eksTokenExpiry(presignedURL string) time.Time {
	u, err := url.Parse(presignedURL)
	if err != nil {
		cblogger.Errorf("Failed to parse presigned URL for token expiry: %v", err)
		return time.Time{}
	}

	q := u.Query()
	// X-Amz-Date is the signing time in the SigV4 basic format (e.g. 20260902T051500Z).
	signedAt, err := time.Parse("20060102T150405Z", q.Get("X-Amz-Date"))
	if err != nil {
		cblogger.Errorf("Failed to parse X-Amz-Date for token expiry: %v", err)
		return time.Time{}
	}

	secs, err := strconv.ParseInt(q.Get("X-Amz-Expires"), 10, 64)
	if err != nil || secs <= 0 {
		cblogger.Errorf("Failed to parse X-Amz-Expires for token expiry: %v", err)
		return time.Time{}
	}

	expiresAt := signedAt.Add(time.Duration(secs) * time.Second).Add(-eksTokenExpiryCushion)
	if !expiresAt.After(signedAt) {
		// Duration shorter than the cushion; reporting a past time would be worse than
		// reporting nothing, so treat it as unknown.
		return time.Time{}
	}
	return expiresAt
}

// GenerateClusterToken generates a token for cluster authentication
// This implements the ClusterHandler interface
func (ClusterHandler *AwsClusterHandler) GenerateClusterToken(clusterIID irs.IID) (irs.ClusterToken, error) {
	cblogger.Info("call GenerateClusterToken()")

	// For EKS, we need the cluster name to generate token
	clusterName := clusterIID.SystemId
	if clusterName == "" {
		clusterName = clusterIID.NameId
	}

	if clusterName == "" {
		return irs.ClusterToken{}, fmt.Errorf("cluster name is required for token generation")
	}

	// Generate EKS token using existing function
	token, expiresAt, err := ClusterHandler.generateEKSToken(clusterName)
	if err != nil {
		cblogger.Errorf("Failed to generate cluster token: %v", err)
		return irs.ClusterToken{}, fmt.Errorf("failed to generate cluster token: %w", err)
	}

	return irs.ClusterToken{Token: token, ExpiresAt: expiresAt}, nil
}

func (ClusterHandler *AwsClusterHandler) DeleteCluster(clusterIID irs.IID) (bool, error) {
	cblogger.Infof("Cluster Name : %s", clusterIID.SystemId)

	// Get the cluster's VPC before deletion so that, once the cluster is gone, we can look for
	// any Load Balancer(and its dedicated Security Group) that the Kubernetes in-tree AWS cloud
	// provider auto-created for a type=LoadBalancer Service. EKS never cleans these up itself.
	// (ref: https://github.com/cloud-barista/cb-spider/issues/1208)
	clusterVpcId := ClusterHandler.getClusterVpcId(clusterIID.SystemId)

	// EKS refuses to delete a cluster that still has node groups (ResourceInUseException).
	// Delete them first and wait until they are gone.
	if err := ClusterHandler.deleteNodeGroupsAndWait(clusterIID.SystemId); err != nil {
		cblogger.Error(err)
		return false, err
	}

	input := &eks.DeleteClusterInput{
		Name: aws.String(clusterIID.SystemId),
	}

	cblogger.Debug(input)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   ClusterHandler.Region.Zone,
		ResourceType: call.CLUSTER,
		ResourceName: clusterIID.SystemId,
		CloudOSAPI:   "DeleteCluster()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := ClusterHandler.Client.DeleteCluster(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case eks.ErrCodeResourceInUseException:
				cblogger.Error(eks.ErrCodeResourceInUseException, aerr.Error())
			case eks.ErrCodeResourceNotFoundException:
				cblogger.Error(eks.ErrCodeResourceNotFoundException, aerr.Error())
			case eks.ErrCodeClientException:
				cblogger.Error(eks.ErrCodeClientException, aerr.Error())
			case eks.ErrCodeServerException:
				cblogger.Error(eks.ErrCodeServerException, aerr.Error())
			case eks.ErrCodeServiceUnavailableException:
				cblogger.Error(eks.ErrCodeServiceUnavailableException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return false, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug(result)

	// Clean up the Load Balancers only after the cluster is gone: until then, the cloud provider
	// in the control plane recreates a Load Balancer whose Service still exists, and the cluster
	// security group still references the Load Balancer's security group.
	if err := ClusterHandler.waitUntilClusterGone(clusterIID.SystemId); err != nil {
		// The delete was accepted: let the caller keep waiting for the cluster to go away.
		cblogger.Errorf("Skipped the Load Balancer cleanup of Cluster(%s): %v", clusterIID.SystemId, err)
	} else {
		ClusterHandler.cleanupOwnedLoadBalancers(clusterIID.SystemId, clusterVpcId)
	}

	/*
		waitInput := &eks.DescribeClusterInput{
			Name: aws.String(clusterIID.SystemId),
		}
		err = ClusterHandler.Client.WaitUntilClusterDeleted(waitInput)
		if err != nil {
			return false, err
		}
	*/

	return true, nil
}

// Limits for the EKS delete waits (variables for tests).
var (
	eksDeleteWaitTimeout  = 20 * time.Minute
	eksDeleteWaitInterval = 15 * time.Second
)

// deleteNodeGroupsAndWait deletes every node group of the cluster and waits until they are gone.
func (ClusterHandler *AwsClusterHandler) deleteNodeGroupsAndWait(clusterName string) error {
	listResult, err := ClusterHandler.Client.ListNodegroups(&eks.ListNodegroupsInput{ClusterName: aws.String(clusterName)})
	if err != nil {
		if isEKSNotFound(err) {
			return nil
		}
		return fmt.Errorf("failed to list the node groups of cluster %s: %w", clusterName, err)
	}

	for _, ngName := range listResult.Nodegroups {
		_, err := ClusterHandler.Client.DeleteNodegroup(&eks.DeleteNodegroupInput{
			ClusterName:   aws.String(clusterName),
			NodegroupName: ngName,
		})
		// ResourceInUse: the node group is already being deleted.
		if err != nil && !isEKSNotFound(err) && !isEKSResourceInUse(err) {
			return fmt.Errorf("failed to delete node group %s of cluster %s: %w", aws.StringValue(ngName), clusterName, err)
		}
		cblogger.Infof("Deleting node group(%s) of Cluster(%s)", aws.StringValue(ngName), clusterName)
	}

	for _, ngName := range listResult.Nodegroups {
		name := aws.StringValue(ngName)
		err := waitUntilEKSResourceGone("node group "+name, eksDeleteWaitTimeout, eksDeleteWaitInterval, func() (string, error) {
			out, err := ClusterHandler.Client.DescribeNodegroup(&eks.DescribeNodegroupInput{
				ClusterName:   aws.String(clusterName),
				NodegroupName: ngName,
			})
			if err != nil || out.Nodegroup == nil {
				return "", err
			}
			return aws.StringValue(out.Nodegroup.Status), nil
		})
		if err != nil {
			return fmt.Errorf("failed to delete the node groups of cluster %s: %w", clusterName, err)
		}
	}
	return nil
}

// waitUntilClusterGone waits until DescribeCluster no longer finds the cluster.
func (ClusterHandler *AwsClusterHandler) waitUntilClusterGone(clusterName string) error {
	return waitUntilEKSResourceGone("cluster "+clusterName, eksDeleteWaitTimeout, eksDeleteWaitInterval, func() (string, error) {
		out, err := ClusterHandler.Client.DescribeCluster(&eks.DescribeClusterInput{Name: aws.String(clusterName)})
		if err != nil || out.Cluster == nil {
			return "", err
		}
		return aws.StringValue(out.Cluster.Status), nil
	})
}

// waitUntilEKSResourceGone polls describe until it reports the resource as not found. It fails
// when the resource ends in a failed state (DELETE_FAILED, FAILED), when describe returns
// another error, or after timeout.
func waitUntilEKSResourceGone(what string, timeout, interval time.Duration, describe func() (string, error)) error {
	deadline := time.Now().Add(timeout)
	for {
		status, err := describe()
		if err != nil {
			if isEKSNotFound(err) {
				return nil
			}
			return fmt.Errorf("failed to look up %s: %w", what, err)
		}
		switch status {
		case eks.NodegroupStatusDeleteFailed, eks.ClusterStatusFailed:
			return fmt.Errorf("%s ended in the %s state", what, status)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s is still %s after %v", what, status, timeout)
		}
		time.Sleep(interval)
	}
}

func isEKSNotFound(err error) bool {
	var aerr awserr.Error
	return errors.As(err, &aerr) && aerr.Code() == eks.ErrCodeResourceNotFoundException
}

func isEKSResourceInUse(err error) bool {
	var aerr awserr.Error
	return errors.As(err, &aerr) && aerr.Code() == eks.ErrCodeResourceInUseException
}

// getClusterVpcId looks up the VPC that a cluster runs in. Returns "" (not an error) if the
// cluster can't be described anymore, since DeleteCluster must still proceed in that case.
func (ClusterHandler *AwsClusterHandler) getClusterVpcId(clusterName string) string {
	descResult, err := ClusterHandler.Client.DescribeCluster(&eks.DescribeClusterInput{
		Name: aws.String(clusterName),
	})
	if err != nil {
		cblogger.Warnf("Failed to describe Cluster(%s) before deletion: %v", clusterName, err)
		return ""
	}
	if descResult.Cluster == nil || descResult.Cluster.ResourcesVpcConfig == nil || descResult.Cluster.ResourcesVpcConfig.VpcId == nil {
		return ""
	}
	return *descResult.Cluster.ResourcesVpcConfig.VpcId
}

// cleanupOwnedLoadBalancers removes any Classic Load Balancer(and its dedicated Security Group)
// that the Kubernetes in-tree AWS cloud provider auto-created in clusterVpcId for a
// type=LoadBalancer Service on this cluster. This is a best-effort cleanup that runs after the
// EKS cluster is already gone: failures are logged but never turn a successful cluster deletion
// into an error. (ref: https://github.com/cloud-barista/cb-spider/issues/1208)
func (ClusterHandler *AwsClusterHandler) cleanupOwnedLoadBalancers(clusterName string, clusterVpcId string) {
	if clusterVpcId == "" || ClusterHandler.ELBClient == nil {
		return
	}

	ownedLBNames, ownedSecurityGroupIds, err := ClusterHandler.findOwnedLoadBalancers(clusterName, clusterVpcId)
	if err != nil {
		cblogger.Errorf("Failed to search Load Balancers auto-created by Cluster(%s): %v", clusterName, err)
		return
	}

	for _, lbName := range ownedLBNames {
		if _, err := ClusterHandler.ELBClient.DeleteLoadBalancer(&elb.DeleteLoadBalancerInput{
			LoadBalancerName: aws.String(lbName),
		}); err != nil {
			cblogger.Errorf("Failed to delete Load Balancer(%s) auto-created by Cluster(%s): %v", lbName, clusterName, err)
		} else {
			cblogger.Infof("Deleted Load Balancer(%s) auto-created by Cluster(%s)", lbName, clusterName)
		}
	}

	if ClusterHandler.EC2Client == nil {
		return
	}
	for _, sgId := range ownedSecurityGroupIds {
		if err := loopDeleteSecurityGroup(ClusterHandler.EC2Client, &ec2.DeleteSecurityGroupInput{
			GroupId: aws.String(sgId),
		}); err != nil {
			cblogger.Errorf("Failed to delete Security Group(%s) used by Cluster(%s)'s Load Balancer: %v", sgId, clusterName, err)
		} else {
			cblogger.Infof("Deleted Security Group(%s) used by Cluster(%s)'s Load Balancer", sgId, clusterName)
		}
	}
}

// findOwnedLoadBalancers returns the names and Security Group IDs of every Classic Load Balancer
// in clusterVpcId that is tagged "kubernetes.io/cluster/<clusterName>: owned" — the tag the
// Kubernetes in-tree AWS cloud provider sets on Load Balancers it creates for that cluster.
func (ClusterHandler *AwsClusterHandler) findOwnedLoadBalancers(clusterName string, clusterVpcId string) ([]string, []string, error) {
	securityGroupsByLBName := map[string][]string{}

	input := &elb.DescribeLoadBalancersInput{}
	for {
		result, err := ClusterHandler.ELBClient.DescribeLoadBalancers(input)
		if err != nil {
			return nil, nil, err
		}
		for _, lb := range result.LoadBalancerDescriptions {
			if lb.LoadBalancerName == nil || lb.VPCId == nil || *lb.VPCId != clusterVpcId {
				continue
			}
			var sgIds []string
			for _, sgId := range lb.SecurityGroups {
				if sgId != nil {
					sgIds = append(sgIds, *sgId)
				}
			}
			securityGroupsByLBName[*lb.LoadBalancerName] = sgIds
		}
		if result.NextMarker == nil || *result.NextMarker == "" {
			break
		}
		input.Marker = result.NextMarker
	}

	if len(securityGroupsByLBName) == 0 {
		return nil, nil, nil
	}

	candidateNames := make([]string, 0, len(securityGroupsByLBName))
	for name := range securityGroupsByLBName {
		candidateNames = append(candidateNames, name)
	}

	ownershipTagKey := k8sClusterOwnershipTagPrefix + clusterName

	var ownedNames []string
	var ownedSecurityGroupIds []string
	seenSecurityGroupIds := map[string]bool{}

	// DescribeTags accepts at most 20 Load Balancer names per call.
	const describeTagsBatchSize = 20
	for i := 0; i < len(candidateNames); i += describeTagsBatchSize {
		end := i + describeTagsBatchSize
		if end > len(candidateNames) {
			end = len(candidateNames)
		}
		batch := candidateNames[i:end]
		names := make([]*string, len(batch))
		for j, name := range batch {
			names[j] = aws.String(name)
		}

		tagResult, err := ClusterHandler.ELBClient.DescribeTags(&elb.DescribeTagsInput{LoadBalancerNames: names})
		if err != nil {
			return nil, nil, err
		}

		for _, tagDesc := range tagResult.TagDescriptions {
			if tagDesc.LoadBalancerName == nil {
				continue
			}
			for _, tag := range tagDesc.Tags {
				if tag.Key == nil || *tag.Key != ownershipTagKey {
					continue
				}
				if tag.Value == nil || *tag.Value != k8sClusterOwnershipTagValue {
					continue
				}
				ownedNames = append(ownedNames, *tagDesc.LoadBalancerName)
				for _, sgId := range securityGroupsByLBName[*tagDesc.LoadBalancerName] {
					if !seenSecurityGroupIds[sgId] {
						seenSecurityGroupIds[sgId] = true
						ownedSecurityGroupIds = append(ownedSecurityGroupIds, sgId)
					}
				}
				break
			}
		}
	}

	return ownedNames, ownedSecurityGroupIds, nil
}

// ------ NodeGroup Management

/*
Uses the same subnets as Cluster.NetworkInfo.
On AddNodeGroup, the target Cluster info is retrieved and applied.
If a different Subnet is required for a NodeGroup, discuss separately.
//https://github.com/cloud-barista/cb-spider/wiki/Provider-Managed-Kubernetes-and-Driver-API
*/
func (ClusterHandler *AwsClusterHandler) AddNodeGroup(clusterIID irs.IID, nodeGroupReqInfo irs.NodeGroupInfo) (irs.NodeGroupInfo, error) {
	// validation check
	if nodeGroupReqInfo.MaxNodeSize < 1 { // MaxNodeSize must be at least 1
		return irs.NodeGroupInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "The MaxNodeSize value must be greater than or equal to 1.", nil)
	}
	// AWS EKS cannot create a managed node group with autoscaling disabled.
	// Reject it explicitly rather than silently ignoring the requested value.
	// https://github.com/cloud-barista/cb-spider/issues/1496
	if !nodeGroupReqInfo.OnAutoScaling {
		return irs.NodeGroupInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST,
			"OnAutoScaling=false is not supported in AWS EKS. "+
				"A managed node group is always backed by an Auto Scaling group. "+
				"Please set OnAutoScaling=true and use Min/Max/Desired node size to control the node count.", nil)
	}

	// get or create Role Arn
	eksRoleName := "cloud-barista-eks-nodegroup-role"
	eksRole, err := ClusterHandler.getOrCreateEKSNodeGroupRole(eksRoleName)
	if err != nil {
		cblogger.Error(err)
		// role is required.
		return irs.NodeGroupInfo{}, fmt.Errorf("failed to get or create EKS node group role: %w", err)
	}
	roleArn := eksRole.Role.Arn

	clusterInfo, err := ClusterHandler.GetCluster(clusterIID)
	if err != nil {
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}

	// Clusters created by an earlier version run the EBS CSI driver on the node role through IMDS,
	// which fails on nodes with IMDS hop limit 1. Best effort: a failure here must not block the node group.
	if err := ClusterHandler.ensureEBSCSIDriverPodIdentity(clusterIID.SystemId); err != nil {
		cblogger.Errorf("Failed to ensure EBS CSI driver pod identity: %v", err)
	}

	networkInfo := clusterInfo.Network
	var subnetList []*string
	for _, subnet := range networkInfo.SubnetIIDs {
		subnetId := subnet.SystemId // copy to a local variable; appending subnet.SystemId directly would capture the loop pointer
		subnetList = append(subnetList, &subnetId)
	}

	cblogger.Debug("Final Subnet List")
	// Iterate over subnet IDs and enable Auto-assign public IPv4 address via ModifySubnetAttribute.
	for _, subnetIdPtr := range subnetList {
		input := &ec2.ModifySubnetAttributeInput{
			MapPublicIpOnLaunch: &ec2.AttributeBooleanValue{
				Value: aws.Bool(true),
			},
			SubnetId: subnetIdPtr,
		}
		_, err := ClusterHandler.EC2Client.ModifySubnetAttribute(input)
		if err != nil {
			errmsg := "error during ModifySubnetAttribute to MapPublicIpOnLaunch=TRUE on subnet : " + *subnetIdPtr
			cblogger.Error(err)
			cblogger.Error(errmsg)
			// return irs.NodeGroupInfo{}, errors.New(errmsg) // commented out to continue processing remaining subnets in the loop
		}
	}

	cblogger.Debug("Subnet list")
	cblogger.Debug(subnetList)

	var nodeSecurityGroupList []*string
	for _, securityGroup := range networkInfo.SecurityGroupIIDs {
		nodeSecurityGroupList = append(nodeSecurityGroupList, &securityGroup.SystemId)
	}

	// ============================================================
	// AMI Analysis & EKS AMI Type Mapping
	// ============================================================

	receivedImageName := nodeGroupReqInfo.ImageIID.SystemId
	cblogger.Infof("Received ImageIID.SystemId: '%s'", receivedImageName)

	var amiType string
	var useLaunchTemplate bool
	var launchTemplateID *string
	var launchTemplateVersion *string

	if receivedImageName == "" || strings.EqualFold(receivedImageName, "default") {
		// Preserve existing behavior.
		cblogger.Info("No ImageName provided (empty or 'default'), using default: AL2023_x86_64_STANDARD")
		amiType = "AL2023_x86_64_STANDARD"
	} else if isValidEKSAMIType(receivedImageName) {
		// Preserve existing behavior.
		cblogger.Infof("EKS AMI Type directly specified: %s", receivedImageName)
		amiType = receivedImageName
	} else if isEC2LaunchTemplateID(receivedImageName) {
		// Launch Template ID provided directly — reference as-is without creating a new one.
		// The Launch Template must include bootstrap UserData; cb-spider does not create or modify it.
		cblogger.Infof("Launch Template ID detected: %s — referencing directly", receivedImageName)
		amiType = "CUSTOM"
		useLaunchTemplate = true
		launchTemplateID = aws.String(receivedImageName)
		launchTemplateVersion = aws.String("$Latest")
	} else {
		// Unsupported format: raw AMI ID (ami-xxx) or unrecognized string.
		// Automatic mapping from AMI ID to EKS AMI type has been removed.
		// Direct AMI ID usage via Launch Template auto-creation is planned as a separate issue.
		return irs.NodeGroupInfo{}, fmt.Errorf(
			"unsupported ImageIID value: '%s'.\n\n"+
				"Supported formats:\n"+
				"  1. EKS AMI Type identifier (e.g. AL2023_x86_64_STANDARD)\n"+
				"  2. EC2 Launch Template ID (e.g. lt-0123456789abcdef0)\n"+
				"  3. Empty string or 'default' (uses AL2023_x86_64_STANDARD)\n\n"+
				"Raw EC2 AMI IDs (ami-xxx) are not directly supported.\n"+
				"To use a custom AMI, create an EC2 Launch Template with the AMI ID\n"+
				"and bootstrap UserData, then pass its ID as ImageIID.SystemId.\n\n%s",
			receivedImageName, getAvailableAMITypesMessage())
	}

	cblogger.Infof("Creating NodeGroup with AmiType: %s", amiType)

	// ============================================================

	tags := map[string]string{}
	tags["key"] = NODEGROUP_TAG
	tags["value"] = nodeGroupReqInfo.IId.NameId

	input := &eks.CreateNodegroupInput{
		// Set mapped AMI type - AWS EKS automatically uses the latest EKS-optimized AMI for this type
		AmiType: aws.String(amiType),

		ClusterName:   aws.String(clusterIID.SystemId),         //uri, required
		NodegroupName: aws.String(nodeGroupReqInfo.IId.NameId), // required
		Tags:          aws.StringMap(tags),
		NodeRole:      roleArn,
		ScalingConfig: &eks.NodegroupScalingConfig{
			DesiredSize: aws.Int64(int64(nodeGroupReqInfo.DesiredNodeSize)),
			MaxSize:     aws.Int64(int64(nodeGroupReqInfo.MaxNodeSize)),
			MinSize:     aws.Int64(int64(nodeGroupReqInfo.MinNodeSize)),
		},
		Subnets: subnetList,

		RemoteAccess: &eks.RemoteAccessConfig{
			Ec2SshKey:            &nodeGroupReqInfo.KeyPairIID.SystemId,
			SourceSecurityGroups: nodeSecurityGroupList,
		},
	}

	// Set optional fields beyond the required ones
	rootDiskSize, _ := strconv.ParseInt(nodeGroupReqInfo.RootDiskSize, 10, 64)
	if rootDiskSize > 0 {
		input.DiskSize = aws.Int64(rootDiskSize)
	}

	if useLaunchTemplate {
		input.LaunchTemplate = &eks.LaunchTemplateSpecification{
			Id:      launchTemplateID,
			Version: launchTemplateVersion,
		}
		// DiskSize cannot be combined with LaunchTemplate.
		input.DiskSize = nil
	}

	if !strings.EqualFold(nodeGroupReqInfo.VMSpecName, "") {
		var nodeSpec []string
		nodeSpec = append(nodeSpec, nodeGroupReqInfo.VMSpecName) //"p2.xlarge"
		input.InstanceTypes = aws.StringSlice(nodeSpec)
	}

	cblogger.Debug(input)

	result, err := ClusterHandler.Client.CreateNodegroup(input) // async
	if err != nil {
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}

	cblogger.Debug(result)

	nodegroupName := result.Nodegroup.NodegroupName

	// To modify instances' metadata options, wait until nodegroup is active: #1487
	errWait := ClusterHandler.WaitUntilNodegroupActive(clusterIID.SystemId, *nodegroupName)
	if errWait != nil {
		cblogger.Error(errWait)
		return irs.NodeGroupInfo{}, errWait
	}

	nodeGroup, err := ClusterHandler.GetNodeGroup(clusterIID, irs.IID{NameId: nodeGroupReqInfo.IId.NameId, SystemId: *nodegroupName})
	if err != nil {
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}
	nodeGroup.IId.NameId = nodeGroupReqInfo.IId.NameId

	// Update HttpPutReponseHopLimit as 2: #1487
	for _, node := range nodeGroup.Nodes {
		err = ModifyInstanceMetadataOptionsHttpPutResponseHopLimit(ClusterHandler.EC2Client, node.SystemId, httpPutResponseHopLimitIs2)
		if err != nil {
			cblogger.Error(err)
		}
	}

	return nodeGroup, nil
}

// installs the EBS CSI driver and pod identity agent only if they doesn't exist
func (ClusterHandler *AwsClusterHandler) InstallEBSCSIDriverAndPodIdentityAgentIfNotExists(clusterID string) error {
	// Check if EBS CSI driver already exists
	addonListParams := &eks.ListAddonsInput{
		ClusterName: aws.String(clusterID),
	}

	addonList, err := ClusterHandler.Client.ListAddons(addonListParams)
	if err != nil {
		cblogger.Errorf("Failed to list addons: %v", err)
		return err
	}

	// Check if EBS CSI driver is already installed
	csiDriverExists := false
	podIdentityAgentExists := false
	for _, addon := range addonList.Addons {
		if aws.StringValue(addon) == ebsCSIDriverAddonName {
			csiDriverExists = true
		} else if aws.StringValue(addon) == "eks-pod-identity-agent" {
			podIdentityAgentExists = true
		}
	}

	// An EBS CSI driver installed by an earlier version has no Pod Identity association.
	if csiDriverExists {
		if err := ClusterHandler.ensureEBSCSIDriverPodIdentity(clusterID); err != nil {
			cblogger.Errorf("Failed to ensure EBS CSI driver pod identity: %v", err)
		}
	}

	// Install CSI driver and pod identity agent only if it doesn't exist
	if csiDriverExists && podIdentityAgentExists {
		cblogger.Infof("EBS CSI driver and pod identity agent already exist in cluster %s", clusterID)
		return nil
	}

	// Install the pod identity agent first: the EBS CSI controller gets its credentials through it.
	var errPodIdentityAgent error
	if !podIdentityAgentExists {
		errPodIdentityAgent = ClusterHandler.installPodIdentityAgent(clusterID)
		if errPodIdentityAgent != nil {
			cblogger.Errorf("Failed to install pod identity agent: %v", errPodIdentityAgent)
		}
	}

	var errCsiDriver error
	if !csiDriverExists {
		errCsiDriver = ClusterHandler.installEBSCSIDriver(clusterID)
		if errCsiDriver != nil {
			cblogger.Errorf("Failed to install EBS CSI driver: %v", errCsiDriver)
		}
	}

	if errCsiDriver != nil || errPodIdentityAgent != nil {
		return errors.Join(errCsiDriver, errPodIdentityAgent)
	}

	return nil
}

func (ClusterHandler *AwsClusterHandler) installPodIdentityAgent(clusterID string) error {
	addonName := "eks-pod-identity-agent" // Eks pod identity agent, don't change

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	input := &eks.CreateAddonInput{
		ClusterName:      aws.String(clusterID),
		AddonName:        aws.String(addonName),
		ResolveConflicts: aws.String("OVERWRITE"),
	}

	_, err := ClusterHandler.Client.CreateAddonWithContext(ctx, input)
	if err != nil {
		cblogger.Errorf("Failed to install pod identity agent: %v", err)
		return err
	}
	return nil
}

func (ClusterHandler *AwsClusterHandler) ListNodeGroup(clusterIID irs.IID) ([]*irs.NodeGroupInfo, error) {
	input := &eks.ListNodegroupsInput{
		ClusterName: aws.String(clusterIID.SystemId),
	}
	cblogger.Debug(input)

	// ListNodegroups returns at most 100 node groups per page: read every page.
	var nodeGroupNames []*string
	err := ClusterHandler.Client.ListNodegroupsPages(input, func(page *eks.ListNodegroupsOutput, lastPage bool) bool {
		nodeGroupNames = append(nodeGroupNames, page.Nodegroups...)
		return true
	})
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}
	nodeGroupInfoList := []*irs.NodeGroupInfo{}
	for _, nodeGroupName := range nodeGroupNames {
		if nodeGroupName == nil {
			continue
		}
		nodeGroupInfo, err := ClusterHandler.GetNodeGroup(clusterIID, irs.IID{SystemId: *nodeGroupName})
		if err != nil {
			cblogger.Error(err)
			// A node group deleted after the list call is left out. Any other failure keeps
			// the node group, with only its name and the error, instead of dropping it.
			if !isEKSNotFound(err) {
				nodeGroupInfoList = append(nodeGroupInfoList, &irs.NodeGroupInfo{
					IId: irs.IID{NameId: *nodeGroupName, SystemId: *nodeGroupName},
					KeyValueList: []irs.KeyValue{{Key: clusterLookupErrorKey,
						Value: fmt.Sprintf("failed to get the node group %s: %v", *nodeGroupName, err)}},
				})
			}
			continue
		}
		nodeGroupInfoList = append(nodeGroupInfoList, &nodeGroupInfo)
	}
	return nodeGroupInfoList, nil
}

func (ClusterHandler *AwsClusterHandler) GetNodeGroup(clusterIID irs.IID, nodeGroupIID irs.IID) (irs.NodeGroupInfo, error) {
	cblogger.Debugf("Cluster SystemId : [%s] / NodeGroup SystemId : [%s]", clusterIID.SystemId, nodeGroupIID.SystemId)

	input := &eks.DescribeNodegroupInput{
		ClusterName:   aws.String(clusterIID.SystemId),   //required
		NodegroupName: aws.String(nodeGroupIID.SystemId), // required
	}

	result, err := ClusterHandler.Client.DescribeNodegroup(input)
	cblogger.Debug("===> Node Group Invocation Result")
	cblogger.Debug(result)
	if err != nil {
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}

	nodeGroupInfo, err := ClusterHandler.convertNodeGroup(result)
	if err != nil {
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}
	return nodeGroupInfo, nil
}

func (ClusterHandler *AwsClusterHandler) GetAutoScalingGroups(autoScalingGroupName string) ([]irs.IID, error) {
	input := &autoscaling.DescribeAutoScalingGroupsInput{
		AutoScalingGroupNames: []*string{
			aws.String(autoScalingGroupName),
		},
	}

	result, err := ClusterHandler.AutoScaling.DescribeAutoScalingGroups(input)
	cblogger.Debug(result)

	if err != nil {
		cblogger.Error(err)
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case autoscaling.ErrCodeInvalidNextToken:
				cblogger.Error(autoscaling.ErrCodeInvalidNextToken, aerr.Error())
			case autoscaling.ErrCodeResourceContentionFault:
				cblogger.Error(autoscaling.ErrCodeResourceContentionFault, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}

	nodeList := []irs.IID{}
	//AutoScalingGroups
	if len(result.AutoScalingGroups) > 0 {
		for _, curGroup := range result.AutoScalingGroups[0].Instances {
			cblogger.Debugf("   ====> [%s]", *curGroup.InstanceId)
			nodeList = append(nodeList, irs.IID{SystemId: *curGroup.InstanceId})
		}
	}

	cblogger.Debug("**VM Instance List**")
	cblogger.Debug(nodeList)
	return nodeList, nil
}

/*
AWS EKS has no API to enable/disable autoscaling for a managed node group:
a managed node group is always backed by an Auto Scaling group, and
NodegroupScalingConfig carries only desiredSize/minSize/maxSize.

Therefore an "on" request is a no-op success, and an "off" request is rejected
with an explicit error so that the caller is made aware of the AWS behavior
instead of receiving a silent (false, nil).
https://github.com/cloud-barista/cb-spider/issues/1496
*/
func (ClusterHandler *AwsClusterHandler) SetNodeGroupAutoScaling(clusterIID irs.IID, nodeGroupIID irs.IID, on bool) (bool, error) {
	cblogger.Infof("Cluster SystemId : [%s] / NodeGroup SystemId : [%s] / OnAutoScaling : [%t]", clusterIID.SystemId, nodeGroupIID.SystemId, on)

	if !on {
		err := awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST,
			"Disabling autoscaling is not supported in AWS EKS. "+
				"A managed node group is always backed by an Auto Scaling group. "+
				"Please use the ChangeNodeGroupScaling API to adjust Min/Max/Desired node size instead.", nil)
		cblogger.Error(err)
		return false, err
	}

	// Already on; nothing to change.
	return true, nil
}

func (ClusterHandler *AwsClusterHandler) ChangeNodeGroupScaling(clusterIID irs.IID, nodeGroupIID irs.IID,
	DesiredNodeSize int, MinNodeSize int, MaxNodeSize int) (irs.NodeGroupInfo, error) {
	cblogger.Infof("Cluster SystemId : [%s] / NodeGroup SystemId : [%s] / DesiredNodeSize : [%d] / MinNodeSize : [%d] / MaxNodeSize : [%d]", clusterIID.SystemId, nodeGroupIID.SystemId, DesiredNodeSize, MinNodeSize, MaxNodeSize)

	// Change the scaling through EKS rather than the node group's Auto Scaling group.
	// EKS syncs a directly changed Auto Scaling group back into its scalingConfig only
	// after several minutes, so the node group kept reporting the old sizes meanwhile.
	input := &eks.UpdateNodegroupConfigInput{
		ClusterName:   aws.String(clusterIID.SystemId),
		NodegroupName: aws.String(nodeGroupIID.SystemId),
		ScalingConfig: &eks.NodegroupScalingConfig{
			DesiredSize: aws.Int64(int64(DesiredNodeSize)),
			MinSize:     aws.Int64(int64(MinNodeSize)),
			MaxSize:     aws.Int64(int64(MaxNodeSize)),
		},
	}

	result, err := ClusterHandler.Client.UpdateNodegroupConfig(input)
	if err != nil {
		// EKS accepts one update at a time, and none while the node group is being created.
		if aerr, ok := err.(awserr.Error); ok && aerr.Code() == eks.ErrCodeResourceInUseException {
			err = awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST,
				fmt.Sprintf("node group %s is being created or updated; retry after it becomes Active (%s)",
					nodeGroupIID.SystemId, aerr.Message()), nil)
		}
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}

	// DescribeNodegroup reports the new sizes only after the update completes (a few seconds).
	err = ClusterHandler.waitUntilNodegroupUpdateDone(clusterIID.SystemId, nodeGroupIID.SystemId, aws.StringValue(result.Update.Id))
	if err != nil {
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}

	nodeGroupInfo, err := ClusterHandler.GetNodeGroup(clusterIID, nodeGroupIID)
	if err != nil {
		cblogger.Error(err)
		return irs.NodeGroupInfo{}, err
	}
	return nodeGroupInfo, nil
}

// waitUntilNodegroupUpdateDone polls a node group update until it ends, and returns
// an error if it does not succeed. aws-sdk-go v1 has no waiter for EKS updates.
func (ClusterHandler *AwsClusterHandler) waitUntilNodegroupUpdateDone(clusterName string, nodegroupName string, updateId string) error {
	input := &eks.DescribeUpdateInput{
		Name:          aws.String(clusterName),
		NodegroupName: aws.String(nodegroupName),
		UpdateId:      aws.String(updateId),
	}

	const interval = 3 * time.Second
	const timeout = 2 * time.Minute
	for waited := time.Duration(0); waited < timeout; waited += interval {
		result, err := ClusterHandler.Client.DescribeUpdate(input)
		if err != nil {
			return err
		}

		switch aws.StringValue(result.Update.Status) {
		case eks.UpdateStatusSuccessful:
			return nil
		case eks.UpdateStatusFailed, eks.UpdateStatusCancelled:
			var reasons []string
			for _, e := range result.Update.Errors {
				reasons = append(reasons, fmt.Sprintf("%s: %s", aws.StringValue(e.ErrorCode), aws.StringValue(e.ErrorMessage)))
			}
			return fmt.Errorf("node group %s update %s %s: %s", nodegroupName, updateId,
				aws.StringValue(result.Update.Status), strings.Join(reasons, "; "))
		}
		time.Sleep(interval)
	}
	return fmt.Errorf("node group %s update %s did not finish within %v", nodegroupName, updateId, timeout)
}

func (ClusterHandler *AwsClusterHandler) RemoveNodeGroup(clusterIID irs.IID, nodeGroupIID irs.IID) (bool, error) {
	cblogger.Infof("Cluster SystemId : [%s] / NodeGroup SystemId : [%s]", clusterIID.SystemId, nodeGroupIID.SystemId)

	input := &eks.DeleteNodegroupInput{
		ClusterName:   aws.String(clusterIID.SystemId),   //required
		NodegroupName: aws.String(nodeGroupIID.SystemId), // required
	}

	result, err := ClusterHandler.Client.DeleteNodegroup(input)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	cblogger.Debug(result)

	return true, nil
}

// UpgradeCluster upgrades the K8s version of both the Control Plane and Node Groups (worker nodes).
func (ClusterHandler *AwsClusterHandler) UpgradeCluster(clusterIID irs.IID, newVersion string) (irs.ClusterInfo, error) {
	cblogger.Infof("Cluster SystemId : [%s] / Request New Version : [%s]", clusterIID.SystemId, newVersion)

	// Retrieve current cluster info and compare versions
	currentClusterInfo, err := ClusterHandler.GetCluster(clusterIID)
	if err != nil {
		cblogger.Errorf("Failed to get current cluster info: %v", err)
		return irs.ClusterInfo{}, err
	}

	currentVersion := currentClusterInfo.Version
	cblogger.Infof("Current cluster version: %s, Target version: %s", currentVersion, newVersion)

	// Check whether the Control Plane needs an upgrade
	needsControlPlaneUpgrade := currentVersion != newVersion

	// List all Node Groups to determine which ones need an upgrade
	nodeGroups, err := ClusterHandler.ListNodeGroup(clusterIID)
	if err != nil {
		cblogger.Errorf("Failed to list node groups: %v", err)
		return irs.ClusterInfo{}, err
	}

	// Determine which Node Groups need an upgrade: EKS rejects an update to the version a node group already has
	var nodeGroupsToUpgrade []*irs.NodeGroupInfo
	for _, nodeGroup := range nodeGroups {
		// Check the Node Group version
		nodeGroupVersion := ""
		for _, kv := range nodeGroup.KeyValueList {
			if kv.Key == "Version" {
				nodeGroupVersion = kv.Value
				break
			}
		}

		// If the version cannot be determined or differs from the target version
		if nodeGroupVersion == "" || nodeGroupVersion != newVersion {
			nodeGroupsToUpgrade = append(nodeGroupsToUpgrade, nodeGroup)
			cblogger.Infof("Node group %s needs upgrade from version %s to %s",
				nodeGroup.IId.SystemId, nodeGroupVersion, newVersion)
		}
	}
	needsNodeGroupUpgrade := len(nodeGroupsToUpgrade) > 0

	// Early return if no upgrade is needed
	if !needsControlPlaneUpgrade && !needsNodeGroupUpgrade {
		cblogger.Info("Both control plane and all node groups are already at target version. No upgrade needed.")
		return currentClusterInfo, nil
	}

	if needsControlPlaneUpgrade {
		cblogger.Infof("Control plane needs upgrade from version %s to %s", currentVersion, newVersion)
	} else {
		cblogger.Info("Control plane is already at target version. Only node groups will be upgraded.")
	}

	// Upgrade the Control Plane
	if needsControlPlaneUpgrade {
		input := &eks.UpdateClusterVersionInput{
			Name:    aws.String(clusterIID.SystemId),
			Version: aws.String(newVersion),
		}

		cblogger.Debug("Upgrading control plane with input:", input)

		// logger for HisCall
		callogger := call.GetLogger("HISCALL")
		callLogInfo := call.CLOUDLOGSCHEMA{
			CloudOS:      call.AWS,
			RegionZone:   ClusterHandler.Region.Zone,
			ResourceType: call.CLUSTER,
			ResourceName: clusterIID.SystemId,
			CloudOSAPI:   "UpdateClusterVersion()",
			ElapsedTime:  "",
			ErrorMSG:     "",
		}
		callLogStart := call.Start()

		result, err := ClusterHandler.Client.UpdateClusterVersion(input)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))

			if aerr, ok := err.(awserr.Error); ok {
				switch aerr.Code() {
				case eks.ErrCodeInvalidParameterException:
					cblogger.Error(eks.ErrCodeInvalidParameterException, aerr.Error())
				case eks.ErrCodeClientException:
					cblogger.Error(eks.ErrCodeClientException, aerr.Error())
				case eks.ErrCodeResourceNotFoundException:
					cblogger.Error(eks.ErrCodeResourceNotFoundException, aerr.Error())
				case eks.ErrCodeServerException:
					cblogger.Error(eks.ErrCodeServerException, aerr.Error())
				case eks.ErrCodeInvalidRequestException:
					cblogger.Error(eks.ErrCodeInvalidRequestException, aerr.Error())
				default:
					cblogger.Error(aerr.Error())
				}
			} else {
				cblogger.Error(err.Error())
			}
			return irs.ClusterInfo{}, err
		}
		callogger.Info(call.String(callLogInfo))
		cblogger.Infof("Control plane upgrade initiated: %s", *result.Update.Id)

		// Wait for the update itself: the cluster turns ACTIVE again also when the update fails.
		cblogger.Info("Waiting for control plane upgrade to complete...")
		errWait := ClusterHandler.waitEKSUpdate(clusterIID.SystemId, "", aws.StringValue(result.Update.Id), eksUpgradeWaitTimeout, eksUpgradeWaitInterval)
		if errWait != nil {
			cblogger.Errorf("Control plane upgrade failed: %v", errWait)
			return irs.ClusterInfo{}, fmt.Errorf("failed to upgrade the control plane of cluster %s to %s: %w", clusterIID.SystemId, newVersion, errWait)
		}
		cblogger.Info("Control plane upgrade completed successfully")

		// Additional wait time after Control Plane upgrade
		cblogger.Info("Control plane marked as ACTIVE, waiting additional time for version propagation...")
		time.Sleep(120 * time.Second) // wait 2 minutes

		// Re-verify Control Plane version
		checkInput := &eks.DescribeClusterInput{
			Name: aws.String(clusterIID.SystemId),
		}
		checkResult, checkErr := ClusterHandler.Client.DescribeCluster(checkInput)
		if checkErr != nil {
			cblogger.Errorf("Failed to verify cluster version: %v", checkErr)
			return irs.ClusterInfo{}, fmt.Errorf("failed to verify the control plane version of cluster %s: %w", clusterIID.SystemId, checkErr)
		}
		cblogger.Infof("Verified control plane version: %s", aws.StringValue(checkResult.Cluster.Version))
		if aws.StringValue(checkResult.Cluster.Version) != newVersion {
			return irs.ClusterInfo{}, fmt.Errorf("control plane of cluster %s is at version %s after the upgrade to %s",
				clusterIID.SystemId, aws.StringValue(checkResult.Cluster.Version), newVersion)
		}
	}

	// Check for active operations before Node Group upgrade and add exponential backoff retry logic
	maxRetries := 10
	retryInterval := 60 // seconds
	backoffFactor := 1.5

	currentInterval := retryInterval
	for i := 0; i < maxRetries; i++ {
		// Check if the cluster is in a state ready for Node Group upgrade
		clusterStatus, err := ClusterHandler.checkClusterOperationStatus(clusterIID)
		if err != nil {
			cblogger.Errorf("Error checking cluster status: %v", err)
			break // continue with Node Group upgrade even if status check fails
		}

		if clusterStatus == "ACTIVE" {
			break // proceed with node group upgrade
		}

		if i == maxRetries-1 {
			cblogger.Warnf("Cluster not in ACTIVE state after %d retries. Proceeding with node group upgrades anyway.", maxRetries)
			break
		}

		cblogger.Infof("Cluster is in %s state, waiting %d seconds before retrying (%d/%d)",
			clusterStatus, currentInterval, i+1, maxRetries)
		time.Sleep(time.Duration(currentInterval) * time.Second)

		// Apply exponential backoff
		currentInterval = int(float64(currentInterval) * backoffFactor)
	}

	// Upgrade Node Groups
	if needsNodeGroupUpgrade {
		cblogger.Info("Starting node group upgrades...")

		// Track failed Node Group upgrades
		upgradeFailures := []string{}

		for _, nodeGroup := range nodeGroupsToUpgrade {
			cblogger.Infof("Upgrading node group: %s to version: %s", nodeGroup.IId.SystemId, newVersion)

			// Retry logic for Node Group upgrade
			maxNodeGroupRetries := 3
			var updateErr error
			var nodeGroupUpdateResult *eks.UpdateNodegroupVersionOutput

			for retry := 0; retry < maxNodeGroupRetries; retry++ {
				updateNodeGroupInput := &eks.UpdateNodegroupVersionInput{
					ClusterName:   aws.String(clusterIID.SystemId),
					NodegroupName: aws.String(nodeGroup.IId.SystemId),
					Version:       aws.String(newVersion),
				}

				callogger := call.GetLogger("HISCALL")
				nodeGroupCallLogInfo := call.CLOUDLOGSCHEMA{
					CloudOS:      call.AWS,
					RegionZone:   ClusterHandler.Region.Zone,
					ResourceType: call.CLUSTER,
					ResourceName: nodeGroup.IId.SystemId,
					CloudOSAPI:   "UpdateNodegroupVersion()",
					ElapsedTime:  "",
					ErrorMSG:     "",
				}
				nodeGroupCallLogStart := call.Start()

				nodeGroupUpdateResult, updateErr = ClusterHandler.Client.UpdateNodegroupVersion(updateNodeGroupInput)
				nodeGroupCallLogInfo.ElapsedTime = call.Elapsed(nodeGroupCallLogStart)

				if updateErr == nil {
					// Upgrade request succeeded
					callogger.Info(call.String(nodeGroupCallLogInfo))
					cblogger.Infof("Node group update initiated for %s: %s",
						nodeGroup.IId.SystemId, *nodeGroupUpdateResult.Update.Id)
					break
				}

				// Log on error
				nodeGroupCallLogInfo.ErrorMSG = updateErr.Error()
				callogger.Info(call.String(nodeGroupCallLogInfo))
				cblogger.Errorf("Attempt %d: Failed to upgrade node group %s: %v",
					retry+1, nodeGroup.IId.SystemId, updateErr)

				if retry < maxNodeGroupRetries-1 {
					retryDelay := (retry + 1) * 60 // progressive increase: 60s, 120s, ...
					cblogger.Infof("Retrying node group upgrade in %d seconds (%d/%d)",
						retryDelay, retry+1, maxNodeGroupRetries)
					time.Sleep(time.Duration(retryDelay) * time.Second)
				}
			}

			if updateErr != nil {
				// Failed after all retries
				cblogger.Errorf("Failed to upgrade node group %s after %d attempts: %v",
					nodeGroup.IId.SystemId, maxNodeGroupRetries, updateErr)
				upgradeFailures = append(upgradeFailures,
					fmt.Sprintf("NodeGroup %s: %v", nodeGroup.IId.SystemId, updateErr))
				continue // continue upgrading remaining node groups
			}

			// Upgrade node groups sequentially one by one (no parallel processing).
			// Wait for the update itself: the node group turns ACTIVE again also when the update fails,
			// for example when a PodDisruptionBudget keeps a node from being drained.
			cblogger.Infof("Waiting for node group %s upgrade to complete...", nodeGroup.IId.SystemId)
			errWaitNodeGroup := ClusterHandler.waitEKSUpdate(clusterIID.SystemId, nodeGroup.IId.SystemId,
				aws.StringValue(nodeGroupUpdateResult.Update.Id), eksUpgradeWaitTimeout, eksUpgradeWaitInterval)
			if errWaitNodeGroup != nil {
				cblogger.Errorf("Node group %s upgrade failed: %v", nodeGroup.IId.SystemId, errWaitNodeGroup)
				upgradeFailures = append(upgradeFailures,
					fmt.Sprintf("NodeGroup %s: %v", nodeGroup.IId.SystemId, errWaitNodeGroup))
			} else {
				cblogger.Infof("Node group %s upgraded successfully", nodeGroup.IId.SystemId)
			}
		}

		if len(upgradeFailures) > 0 {
			cblogger.Errorf("Some node groups failed to upgrade: %s", strings.Join(upgradeFailures, "; "))
			return irs.ClusterInfo{}, fmt.Errorf("failed to upgrade node groups of cluster %s to %s: %s",
				clusterIID.SystemId, newVersion, strings.Join(upgradeFailures, "; "))
		}
		cblogger.Info("All node group upgrades completed successfully")
	} else {
		cblogger.Info("No node groups need upgrading")
	}

	// Verify final state and return updated cluster info
	cblogger.Info("Fetching updated cluster information")
	updatedClusterInfo, err := ClusterHandler.GetCluster(clusterIID)
	if err != nil {
		cblogger.Errorf("Failed to get updated cluster info: %v", err)
		return irs.ClusterInfo{}, err
	}

	// Verify upgrade result
	if updatedClusterInfo.Version != newVersion {
		return irs.ClusterInfo{}, fmt.Errorf("cluster %s is at version %s after the upgrade to %s",
			clusterIID.SystemId, updatedClusterInfo.Version, newVersion)
	}
	cblogger.Info("Cluster upgrade completed successfully")

	return updatedClusterInfo, nil
}

const (
	eksUpgradeWaitTimeout  = 60 * time.Minute
	eksUpgradeWaitInterval = 30 * time.Second
)

// waitEKSUpdate polls DescribeUpdate until a cluster update (nodegroupName is "") or a node group
// update ends, and returns an error if it does not succeed.
func (ClusterHandler *AwsClusterHandler) waitEKSUpdate(clusterName, nodegroupName, updateID string, timeout, interval time.Duration) error {
	input := &eks.DescribeUpdateInput{
		Name:     aws.String(clusterName),
		UpdateId: aws.String(updateID),
	}
	if nodegroupName != "" {
		input.NodegroupName = aws.String(nodegroupName)
	}
	deadline := time.Now().Add(timeout)
	for {
		result, err := ClusterHandler.Client.DescribeUpdate(input)
		if err != nil {
			return fmt.Errorf("failed to describe update %s: %w", updateID, err)
		}
		if result.Update != nil {
			switch aws.StringValue(result.Update.Status) {
			case eks.UpdateStatusSuccessful:
				return nil
			case eks.UpdateStatusFailed, eks.UpdateStatusCancelled:
				var reasons []string
				for _, e := range result.Update.Errors {
					reasons = append(reasons, fmt.Sprintf("%s: %s", aws.StringValue(e.ErrorCode), aws.StringValue(e.ErrorMessage)))
				}
				return fmt.Errorf("update %s %s: %s", updateID, aws.StringValue(result.Update.Status), strings.Join(reasons, "; "))
			}
		}
		if time.Now().Add(interval).After(deadline) {
			return fmt.Errorf("update %s did not finish within %v", updateID, timeout)
		}
		time.Sleep(interval)
	}
}

// Helper function to check if cluster has active operations
func (ClusterHandler *AwsClusterHandler) checkClusterOperationStatus(clusterIID irs.IID) (string, error) {
	input := &eks.DescribeClusterInput{
		Name: aws.String(clusterIID.SystemId),
	}

	result, err := ClusterHandler.Client.DescribeCluster(input)
	if err != nil {
		return "", err
	}

	return *result.Cluster.Status, nil
}

func (ClusterHandler *AwsClusterHandler) getRole(role irs.IID) (*iam.GetRoleOutput, error) {
	input := &iam.GetRoleInput{
		RoleName: aws.String(role.SystemId),
	}

	result, err := ClusterHandler.Iam.GetRole(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case iam.ErrCodeNoSuchEntityException:
				cblogger.Error(iam.ErrCodeNoSuchEntityException, aerr.Error())
			case iam.ErrCodeServiceFailureException:
				cblogger.Error(iam.ErrCodeServiceFailureException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}

	return result, nil
}

// getOrCreateEKSClusterRole gets or creates EKS cluster role if it doesn't exist
func (ClusterHandler *AwsClusterHandler) getOrCreateEKSClusterRole(roleName string) (*iam.GetRoleOutput, error) {
	cblogger.Infof("Getting or creating EKS cluster role: %s", roleName)

	// Try to get existing role (without logging error if not found)
	input := &iam.GetRoleInput{
		RoleName: aws.String(roleName),
	}

	result, err := ClusterHandler.Iam.GetRole(input)
	if err == nil {
		cblogger.Infof("EKS cluster role already exists: %s", roleName)
		return result, nil
	}

	// Check if error is NoSuchEntityException
	if aerr, ok := err.(awserr.Error); ok {
		if aerr.Code() != iam.ErrCodeNoSuchEntityException {
			// Log error only if it's not NoSuchEntityException
			cblogger.Error(aerr.Error())
			return nil, fmt.Errorf("failed to get role: %w", err)
		}
		// NoSuchEntityException is expected, don't log as error
		cblogger.Debugf("Role %s does not exist, will create it", roleName)
	} else {
		cblogger.Error(err.Error())
		return nil, fmt.Errorf("failed to get role: %w", err)
	}

	// Role doesn't exist, create it
	cblogger.Infof("Creating EKS cluster role: %s", roleName)
	err = ClusterHandler.createEKSClusterRole(roleName)
	if err != nil {
		return nil, fmt.Errorf("failed to create EKS cluster role: %w", err)
	}

	// Get the newly created role
	result, err = ClusterHandler.Iam.GetRole(input)
	if err != nil {
		return nil, fmt.Errorf("failed to get newly created role: %w", err)
	}

	cblogger.Infof("Successfully created and retrieved EKS cluster role: %s", roleName)
	return result, nil
}

// getOrCreateEKSNodeGroupRole gets or creates EKS node group role if it doesn't exist
func (ClusterHandler *AwsClusterHandler) getOrCreateEKSNodeGroupRole(roleName string) (*iam.GetRoleOutput, error) {
	cblogger.Infof("Getting or creating EKS node group role: %s", roleName)

	// Try to get existing role (without logging error if not found)
	input := &iam.GetRoleInput{
		RoleName: aws.String(roleName),
	}

	result, err := ClusterHandler.Iam.GetRole(input)
	if err == nil {
		cblogger.Infof("EKS node group role already exists: %s", roleName)
		return result, nil
	}

	// Check if error is NoSuchEntityException
	if aerr, ok := err.(awserr.Error); ok {
		if aerr.Code() != iam.ErrCodeNoSuchEntityException {
			// Log error only if it's not NoSuchEntityException
			cblogger.Error(aerr.Error())
			return nil, fmt.Errorf("failed to get role: %w", err)
		}
		// NoSuchEntityException is expected, don't log as error
		cblogger.Debugf("Role %s does not exist, will create it", roleName)
	} else {
		cblogger.Error(err.Error())
		return nil, fmt.Errorf("failed to get role: %w", err)
	}

	// Role doesn't exist, create it
	cblogger.Infof("Creating EKS node group role: %s", roleName)
	err = ClusterHandler.createEKSNodeGroupRole(roleName)
	if err != nil {
		return nil, fmt.Errorf("failed to create EKS node group role: %w", err)
	}

	// Get the newly created role
	result, err = ClusterHandler.Iam.GetRole(input)
	if err != nil {
		return nil, fmt.Errorf("failed to get newly created role: %w", err)
	}

	cblogger.Infof("Successfully created and retrieved EKS node group role: %s", roleName)
	return result, nil
}

// createEKSClusterRole creates IAM role for EKS cluster with required policies
func (ClusterHandler *AwsClusterHandler) createEKSClusterRole(roleName string) error {
	cblogger.Infof("Creating EKS cluster role: %s", roleName)

	// Trust policy for EKS service
	trustPolicy := `{
		"Version": "2012-10-17",
		"Statement": [
			{
				"Effect": "Allow",
				"Principal": {
					"Service": "eks.amazonaws.com"
				},
				"Action": "sts:AssumeRole"
			}
		]
	}`

	// Create role
	createRoleInput := &iam.CreateRoleInput{
		RoleName:                 aws.String(roleName),
		AssumeRolePolicyDocument: aws.String(trustPolicy),
		Description:              aws.String("IAM role for Cloud-Barista EKS cluster"),
		Tags: []*iam.Tag{
			{
				Key:   aws.String("ManagedBy"),
				Value: aws.String("Cloud-Barista-Spider"),
			},
		},
	}

	_, err := ClusterHandler.Iam.CreateRole(createRoleInput)
	if err != nil {
		cblogger.Errorf("Failed to create role: %v", err)
		return fmt.Errorf("failed to create role: %w", err)
	}

	cblogger.Infof("Successfully created role: %s", roleName)

	// Attach required policy: AmazonEKSClusterPolicy
	policyArn := "arn:aws:iam::aws:policy/AmazonEKSClusterPolicy"
	attachPolicyInput := &iam.AttachRolePolicyInput{
		RoleName:  aws.String(roleName),
		PolicyArn: aws.String(policyArn),
	}

	_, err = ClusterHandler.Iam.AttachRolePolicy(attachPolicyInput)
	if err != nil {
		cblogger.Errorf("Failed to attach policy %s: %v", policyArn, err)
		return fmt.Errorf("failed to attach policy %s: %w", policyArn, err)
	}

	cblogger.Infof("Successfully attached policy %s to role %s", policyArn, roleName)

	// Wait a bit for IAM changes to propagate
	cblogger.Info("Waiting for IAM changes to propagate...")
	time.Sleep(10 * time.Second)

	return nil
}

// createEKSNodeGroupRole creates IAM role for EKS node group with required policies
func (ClusterHandler *AwsClusterHandler) createEKSNodeGroupRole(roleName string) error {
	cblogger.Infof("Creating EKS node group role: %s", roleName)

	// Trust policy for EC2 service
	trustPolicy := `{
		"Version": "2012-10-17",
		"Statement": [
			{
				"Effect": "Allow",
				"Principal": {
					"Service": "ec2.amazonaws.com"
				},
				"Action": "sts:AssumeRole"
			}
		]
	}`

	// Create role
	createRoleInput := &iam.CreateRoleInput{
		RoleName:                 aws.String(roleName),
		AssumeRolePolicyDocument: aws.String(trustPolicy),
		Description:              aws.String("IAM role for Cloud-Barista EKS node group"),
		Tags: []*iam.Tag{
			{
				Key:   aws.String("ManagedBy"),
				Value: aws.String("Cloud-Barista-Spider"),
			},
		},
	}

	_, err := ClusterHandler.Iam.CreateRole(createRoleInput)
	if err != nil {
		cblogger.Errorf("Failed to create role: %v", err)
		return fmt.Errorf("failed to create role: %w", err)
	}

	cblogger.Infof("Successfully created role: %s", roleName)

	// Attach required policies
	requiredPolicies := []string{
		"arn:aws:iam::aws:policy/AmazonEKSWorkerNodePolicy",
		"arn:aws:iam::aws:policy/AmazonEKS_CNI_Policy",
		"arn:aws:iam::aws:policy/AmazonEC2ContainerRegistryPullOnly",
		"arn:aws:iam::aws:policy/service-role/AmazonEBSCSIDriverPolicy",
	}

	for _, policyArn := range requiredPolicies {
		attachPolicyInput := &iam.AttachRolePolicyInput{
			RoleName:  aws.String(roleName),
			PolicyArn: aws.String(policyArn),
		}

		_, err = ClusterHandler.Iam.AttachRolePolicy(attachPolicyInput)
		if err != nil {
			cblogger.Errorf("Failed to attach policy %s: %v", policyArn, err)
			return fmt.Errorf("failed to attach policy %s: %w", policyArn, err)
		}

		cblogger.Infof("Successfully attached policy %s to role %s", policyArn, roleName)
	}

	// Wait a bit for IAM changes to propagate
	cblogger.Info("Waiting for IAM changes to propagate...")
	time.Sleep(10 * time.Second)

	return nil
}

/*
Convert EKS NodeGroup info to Spider NodeGroup
*/
func (NodeGroupHandler *AwsClusterHandler) convertNodeGroup(nodeGroupOutput *eks.DescribeNodegroupOutput) (irs.NodeGroupInfo, error) {
	nodeGroupInfo := irs.NodeGroupInfo{}
	PrintToJson(nodeGroupOutput)

	nodeGroup := nodeGroupOutput.Nodegroup

	nodeGroupInfo.Status = convertNodeGroupStatusToNodeGroupInfoStatus(aws.StringValue(nodeGroup.Status))
	instanceTypeList := nodeGroup.InstanceTypes // spec

	rootDiskSize := nodeGroup.DiskSize
	nodeGroupTagList := nodeGroup.Tags
	scalingConfig := nodeGroup.ScalingConfig
	nodeGroupName := nodeGroup.NodegroupName

	// The runtime builds the response ImageIID.NameId from SystemId, so set both (same as GCP/Azure).
	amiType := aws.StringValue(nodeGroup.AmiType) // e.g. AL2023_x86_64_STANDARD, AL2023_ARM_64_STANDARD
	nodeGroupInfo.ImageIID = irs.IID{NameId: amiType, SystemId: amiType}

	// query the VM nodes: extract the VM list from the Auto Scaling group list
	//"Resources":{"AutoScalingGroups":[{"Name":"eks-cb-eks-nodegroup-test-fec135d9-c812-8862-e3b0-7b773ce70d2e"}],

	if !reflect.ValueOf(nodeGroup.Resources).IsNil() {
		// The Auto Scaling group list can be empty (e.g. while the node group is created).
		if len(nodeGroup.Resources.AutoScalingGroups) > 0 && nodeGroup.Resources.AutoScalingGroups[0] != nil {
			autoscalingGroupName := aws.StringValue(nodeGroup.Resources.AutoScalingGroups[0].Name) //"eks-cb-eks-node-test02a-aws-9cc2876a-d3cb-2c25-55a8-9a19c431e716"
			cblogger.Debugf("autoscalingGroupName : [%s]", autoscalingGroupName)

			if autoscalingGroupName != "" {
				nodeList, errNodeList := NodeGroupHandler.GetAutoScalingGroups(autoscalingGroupName)
				if errNodeList != nil {
					return irs.NodeGroupInfo{}, errNodeList
				}

				nodeGroupInfo.Nodes = nodeList
			}
		}
	}

	if scalingConfig != nil {
		nodeGroupInfo.DesiredNodeSize = int(aws.Int64Value(scalingConfig.DesiredSize))
		nodeGroupInfo.MinNodeSize = int(aws.Int64Value(scalingConfig.MinSize))
		nodeGroupInfo.MaxNodeSize = int(aws.Int64Value(scalingConfig.MaxSize))
	}

	// AWS EKS: a managed node group is always backed by an Auto Scaling group.
	// EKS exposes no API to toggle autoscaling on/off -- NodegroupScalingConfig
	// carries only desiredSize/minSize/maxSize -- so this is always reported as true.
	// https://github.com/cloud-barista/cb-spider/issues/1496
	//
	// Note: "true" means the node group is ASG-backed and scalable within Min/Max,
	// not that a Cluster Autoscaler is currently running in the cluster.
	nodeGroupInfo.OnAutoScaling = true

	if nodeGroupTagList == nil {
		nodeGroupTagList = make(map[string]*string)     // initialize after nil check
		nodeGroupTagList[NODEGROUP_TAG] = nodeGroupName // if no value, set to nodeGroupName
	}
	nodeGroupTag := ""
	for key, val := range nodeGroupTagList {
		if val == nil {
			continue
		}
		if strings.EqualFold(key, "value") || strings.EqualFold(key, NODEGROUP_TAG) {
			nodeGroupTag = *val
			break
		}
		cblogger.Debug(key, *val)
	}
	cblogger.Debug("nodeGroupName=", aws.StringValue(nodeGroupName))
	cblogger.Debug("tag=", nodeGroupTagList[NODEGROUP_TAG])
	nodeGroupInfo.IId = irs.IID{
		NameId:   nodeGroupTag, // name from TAG
		SystemId: aws.StringValue(nodeGroupName),
	}
	// instanceTypes is empty when the node group's launch template sets the instance type.
	if len(instanceTypeList) > 0 {
		nodeGroupInfo.VMSpecName = aws.StringValue(instanceTypeList[0])
	}

	if !reflect.ValueOf(nodeGroup.RemoteAccess).IsNil() {
		if !reflect.ValueOf(nodeGroup.RemoteAccess.Ec2SshKey).IsNil() {
			nodeGroupInfo.KeyPairIID = irs.IID{
				SystemId: *nodeGroup.RemoteAccess.Ec2SshKey,
			}
		}
	}

	nodeGroupInfo.RootDiskSize = strconv.FormatInt(aws.Int64Value(rootDiskSize), 10)

	// Using irs.StructToKeyValueList()
	nodeGroupInfo.KeyValueList = irs.StructToKeyValueList(nodeGroup)

	PrintToJson(nodeGroupInfo)
	return nodeGroupInfo, nil
}

func convertNodeGroupStatusToNodeGroupInfoStatus(nodeGroupStatus string) irs.NodeGroupStatus {
	status := irs.NodeGroupInactive
	if strings.EqualFold(nodeGroupStatus, nodeGroupStatusCreating) {
		status = irs.NodeGroupCreating
	} else if strings.EqualFold(nodeGroupStatus, nodeGroupStatusUpdating) {
		status = irs.NodeGroupUpdating
	} else if strings.EqualFold(nodeGroupStatus, nodeGroupStatusCreateFailed) {
		status = irs.NodeGroupInactive
	} else if strings.EqualFold(nodeGroupStatus, nodeGroupStatusDeleteFailed) {
		status = irs.NodeGroupInactive
	} else if strings.EqualFold(nodeGroupStatus, nodeGroupStatusDegraded) {
		status = irs.NodeGroupInactive
	} else if strings.EqualFold(nodeGroupStatus, nodeGroupStatusDeleting) {
		status = irs.NodeGroupDeleting
	} else if strings.EqualFold(nodeGroupStatus, nodeGroupStatusActive) {
		status = irs.NodeGroupActive
	}

	return status
}

func convertClusterStatusToClusterInfoStatus(clusterStatus string) irs.ClusterStatus {
	status := irs.ClusterInactive
	if strings.EqualFold(clusterStatus, clusterStatusCreating) {
		status = irs.ClusterCreating
	} else if strings.EqualFold(clusterStatus, clusterStatusUpdating) {
		status = irs.ClusterUpdating
	} else if strings.EqualFold(clusterStatus, clusterStatusFailed) {
		status = irs.ClusterInactive
	} else if strings.EqualFold(clusterStatus, clusterStatusPending) {
		status = irs.ClusterInactive
	} else if strings.EqualFold(clusterStatus, clusterStatusDeleting) {
		status = irs.ClusterDeleting
	} else if strings.EqualFold(clusterStatus, clusterStatusActive) {
		status = irs.ClusterActive
	}

	return status
}

func (ClusterHandler *AwsClusterHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID
	input := &eks.ListClustersInput{}

	callLogInfo := GetCallLogScheme(ClusterHandler.Region, call.CLUSTER, "ListIID", "ListClusters()")
	start := call.Start()

	// ListClusters returns at most 100 clusters per page: read every page.
	err := ClusterHandler.Client.ListClustersPages(input, func(page *eks.ListClustersOutput, lastPage bool) bool {
		for _, clusterName := range page.Clusters {
			iid := irs.IID{SystemId: aws.StringValue(clusterName)}
			iidList = append(iidList, &iid)
		}
		return true
	})
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return nil, err
	}
	calllogger.Info(call.String(callLogInfo))

	return iidList, nil
}

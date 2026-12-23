package resources

//https://docs.aws.amazon.com/sdk-for-go/api/service/elb

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/aws/request"

	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/elbv2"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AwsNLBHandler struct {
	Region     idrv.RegionInfo
	Client     *elbv2.ELBV2
	VMClient   *ec2.EC2
	TagHandler *AwsTagHandler
}

type TargetGroupInfo struct {
	VMGroup       irs.VMGroupInfo
	HealthChecker irs.HealthCheckerInfo
}

// Function to convert tag list to ec2 tags array
// nameValue : Automatically adds the "Name" Tag when there is no "Name" Tag in the tagList, and specifies the value you want to use for the "Name" Tag.
func ConvertTagListToTags(tagList []irs.KeyValue, nameValue ...string) ([]*elbv2.Tag, error) {
	// Convert KeyValue list to ec2.Tag list
	var elbTags []*elbv2.Tag
	for _, kv := range tagList {
		elbTags = append(elbTags, &elbv2.Tag{
			Key:   aws.String(kv.Key),
			Value: aws.String(kv.Value),
		})
	}

	// Add a "Name" tag if nameValue is provided using a variable argument
	if len(nameValue) > 0 && nameValue[0] != "" {
		nameTagExists := false
		for _, tag := range elbTags {
			if *tag.Key == "Name" {
				nameTagExists = true
				break
			}
		}
		if !nameTagExists {
			elbTags = append(elbTags, &elbv2.Tag{
				Key:   aws.String("Name"),
				Value: aws.String(nameValue[0]),
			})
		}
	}

	// If no tags are provided, return an empty slice
	if len(elbTags) == 0 {
		return []*elbv2.Tag{}, nil
	}

	return elbTags, nil
}

func (NLBHandler *AwsNLBHandler) CreateListener(nlbReqInfo irs.NLBInfo) (*elbv2.CreateListenerOutput, error) {

	// Convert TagList to ec2 Tags array
	tags, err := ConvertTagListToTags(nlbReqInfo.TagList, nlbReqInfo.IId.NameId)
	if err != nil {
		return nil, fmt.Errorf("failed to convert tag list: %w", err)
	}

	input := &elbv2.CreateListenerInput{
		DefaultActions: []*elbv2.Action{
			{
				TargetGroupArn: aws.String(nlbReqInfo.VMGroup.CspID), // ARN of the created VMGroup (target group)
				Type:           aws.String("forward"),
			},
		},
		LoadBalancerArn: aws.String(nlbReqInfo.IId.SystemId),      // ARN of the created NLB
		Protocol:        aws.String(nlbReqInfo.Listener.Protocol), // AWS NLB : TCP, TLS, UDP, or TCP_UDP
		Tags:            tags,
	}

	// validate and set the listener port
	if nlbReqInfo.Listener.Port != "" {
		if n, err := strconv.ParseInt(nlbReqInfo.Listener.Port, 10, 64); err == nil {
			input.SetPort(n)
		} else {
			cblogger.Error(nlbReqInfo.Listener.Port, "is not number!!")
			return nil, err
		}
	} else {
		return nil, errors.New("InvalidNumberFormat : Listener.Port is null")
	}

	result, err := NLBHandler.Client.CreateListener(input)
	cblogger.Debug(result)

	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeDuplicateListenerException:
				cblogger.Error(elbv2.ErrCodeDuplicateListenerException, aerr.Error())
			case elbv2.ErrCodeTooManyListenersException:
				cblogger.Error(elbv2.ErrCodeTooManyListenersException, aerr.Error())
			case elbv2.ErrCodeTooManyCertificatesException:
				cblogger.Error(elbv2.ErrCodeTooManyCertificatesException, aerr.Error())
			case elbv2.ErrCodeLoadBalancerNotFoundException:
				cblogger.Error(elbv2.ErrCodeLoadBalancerNotFoundException, aerr.Error())
			case elbv2.ErrCodeTargetGroupNotFoundException:
				cblogger.Error(elbv2.ErrCodeTargetGroupNotFoundException, aerr.Error())
			case elbv2.ErrCodeTargetGroupAssociationLimitException:
				cblogger.Error(elbv2.ErrCodeTargetGroupAssociationLimitException, aerr.Error())
			case elbv2.ErrCodeInvalidConfigurationRequestException:
				cblogger.Error(elbv2.ErrCodeInvalidConfigurationRequestException, aerr.Error())
			case elbv2.ErrCodeIncompatibleProtocolsException:
				cblogger.Error(elbv2.ErrCodeIncompatibleProtocolsException, aerr.Error())
			case elbv2.ErrCodeSSLPolicyNotFoundException:
				cblogger.Error(elbv2.ErrCodeSSLPolicyNotFoundException, aerr.Error())
			case elbv2.ErrCodeCertificateNotFoundException:
				cblogger.Error(elbv2.ErrCodeCertificateNotFoundException, aerr.Error())
			case elbv2.ErrCodeUnsupportedProtocolException:
				cblogger.Error(elbv2.ErrCodeUnsupportedProtocolException, aerr.Error())
			case elbv2.ErrCodeTooManyRegistrationsForTargetIdException:
				cblogger.Error(elbv2.ErrCodeTooManyRegistrationsForTargetIdException, aerr.Error())
			case elbv2.ErrCodeTooManyTargetsException:
				cblogger.Error(elbv2.ErrCodeTooManyTargetsException, aerr.Error())
			case elbv2.ErrCodeTooManyActionsException:
				cblogger.Error(elbv2.ErrCodeTooManyActionsException, aerr.Error())
			case elbv2.ErrCodeInvalidLoadBalancerActionException:
				cblogger.Error(elbv2.ErrCodeInvalidLoadBalancerActionException, aerr.Error())
			case elbv2.ErrCodeTooManyUniqueTargetGroupsPerLoadBalancerException:
				cblogger.Error(elbv2.ErrCodeTooManyUniqueTargetGroupsPerLoadBalancerException, aerr.Error())
			case elbv2.ErrCodeALPNPolicyNotSupportedException:
				cblogger.Error(elbv2.ErrCodeALPNPolicyNotSupportedException, aerr.Error())
			case elbv2.ErrCodeTooManyTagsException:
				cblogger.Error(elbv2.ErrCodeTooManyTagsException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}

	cblogger.Debug("Listener creation result")
	cblogger.Debug(result)

	return result, nil
}

func (NLBHandler *AwsNLBHandler) CreateTargetGroup(nlbReqInfo irs.NLBInfo) (*elbv2.CreateTargetGroupOutput, error) {
	// Convert TagList to ec2 Tags array
	tags, err := ConvertTagListToTags(nlbReqInfo.TagList, nlbReqInfo.IId.NameId)
	if err != nil {
		return nil, fmt.Errorf("failed to convert tag list: %w", err)
	}

	input := &elbv2.CreateTargetGroupInput{
		Name:       aws.String(nlbReqInfo.IId.NameId),
		TargetType: aws.String("instance"), // instance , ip, lambda

		Protocol: aws.String(nlbReqInfo.VMGroup.Protocol),
		VpcId:    aws.String(nlbReqInfo.VpcIID.SystemId),

		// health check
		HealthCheckProtocol: aws.String(nlbReqInfo.HealthChecker.Protocol),
		HealthCheckPort:     aws.String(nlbReqInfo.HealthChecker.Port),
		Tags:                tags,
	}

	// validate and set the target group port
	if nlbReqInfo.VMGroup.Port != "" {
		if n, err := strconv.ParseInt(nlbReqInfo.VMGroup.Port, 10, 64); err == nil {
			input.SetPort(n)
		} else {
			cblogger.Error(nlbReqInfo.VMGroup.Port, "is not number!!")
			return nil, err
		}
	} else {
		return nil, errors.New("InvalidNumberFormat : VMGroup.Port is null")
	}

	// interval
	// Health check interval '60' not supported for target groups with the TCP protocol. Must be one of the following values '[10, 30]'.
	if nlbReqInfo.HealthChecker.Interval > 0 {
		input.HealthCheckIntervalSeconds = aws.Int64(int64(nlbReqInfo.HealthChecker.Interval))
	}

	// timeout: custom timeouts are not supported for TCP (HTTP supports them, but an NLB is limited to TCP)
	if nlbReqInfo.HealthChecker.Timeout > 0 {
		input.HealthCheckTimeoutSeconds = aws.Int64(int64(nlbReqInfo.HealthChecker.Timeout))
	}

	// threshold
	if nlbReqInfo.HealthChecker.Threshold > 0 {
		input.HealthyThresholdCount = aws.Int64(int64(nlbReqInfo.HealthChecker.Threshold))

		// TCP requires HealthyThresholdCount and UnhealthyThresholdCount to be equal.
		// HealthChecker has a single Threshold, so both counts get the same value.
		input.UnhealthyThresholdCount = aws.Int64(int64(nlbReqInfo.HealthChecker.Threshold))
	}

	result, err := NLBHandler.Client.CreateTargetGroup(input)
	cblogger.Debug(result)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeDuplicateTargetGroupNameException:
				cblogger.Error(elbv2.ErrCodeDuplicateTargetGroupNameException, aerr.Error())
			case elbv2.ErrCodeTooManyTargetGroupsException:
				cblogger.Error(elbv2.ErrCodeTooManyTargetGroupsException, aerr.Error())
			case elbv2.ErrCodeInvalidConfigurationRequestException:
				cblogger.Error(elbv2.ErrCodeInvalidConfigurationRequestException, aerr.Error())
			case elbv2.ErrCodeTooManyTagsException:
				cblogger.Error(elbv2.ErrCodeTooManyTagsException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}

	cblogger.Debug("TargetGroup creation result")
	cblogger.Debug(result)

	return result, nil
}

// ExtractNlbSubnets extracts the subnets to use for the NLB (one per AZ).
func (NLBHandler *AwsNLBHandler) ExtractNlbSubnets(vpcId string) ([]*string, error) {
	// VPCHandler does not return enough information, so this is implemented here
	input := &ec2.DescribeSubnetsInput{
		Filters: []*ec2.Filter{
			{
				Name: aws.String("vpc-id"),
				Values: []*string{
					aws.String(vpcId),
				},
			},
		},
	}

	result, err := NLBHandler.VMClient.DescribeSubnets(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}

	cblogger.Debug(result)

	mapZone := map[string]string{} // one subnet per AZ only: mapZone[AZ] = subnet
	cblogger.Debug("Retrieve available Subnet list")
	for _, curSubnet := range result.Subnets {
		cblogger.Debugf("[%s] AZ [%s] Subnet", *curSubnet.AvailabilityZone, *curSubnet.SubnetId)
		mapZone[*curSubnet.AvailabilityZone] = *curSubnet.SubnetId
	}

	// keep only the final subnet list
	cblogger.Info("Final selected Subnet list for NLB usage")
	subnetList := []*string{}
	for key, val := range mapZone {
		cblogger.Infof("AZ[%s] Subnet[%s]", key, val)
		subnetList = append(subnetList, aws.String(val))
	}

	return subnetList, nil
}

// ExtractVmSubnets extracts the subnets of the given VMs (currently unused).
// An NLB takes one subnet per AZ and AddVMs may have to handle AZs that are not registered yet,
// so ExtractNlbSubnets (one subnet per AZ of the VPC) is used when creating an NLB instead.
// Do not use this as is: the AZ lookup is not implemented, so only one subnet of all selected VMs is returned.
// TODO: look up the AZ name of each subnet instead of the fixed "az" key, and add paging to the VM lookup if needed.
func (NLBHandler *AwsNLBHandler) ExtractVmSubnets(VMs *[]irs.IID) ([]*string, error) {
	cblogger.Debug(VMs)
	if len(*VMs) == 0 {
		return nil, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "No VM information to query.", nil)
	}

	input := &ec2.DescribeInstancesInput{
		InstanceIds: []*string{},
	}

	for _, cur := range *VMs {
		input.InstanceIds = append(input.InstanceIds, aws.String(cur.SystemId))
	}

	result, err := NLBHandler.VMClient.DescribeInstances(input)
	if err != nil {
		cblogger.Error(err.Error())
	}

	cblogger.Debug(result)
	cblogger.Infof("Number of retrieved VM information: [%d]", len(result.Reservations))
	if len(result.Reservations) == 0 {
		cblogger.Error("No VM information retrieved.")
		return nil, awserr.New(CUSTOM_ERR_CODE_NOTFOUND, "VM information was not found.", nil)
	}

	if len(*VMs) != len(result.Reservations) {
		cblogger.Errorf("The requested VM count [%d] does not match the retrieved VM count [%d].", len(*VMs), len(result.Reservations))
		return nil, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, fmt.Sprintf("Requested number of VMs [%d] and queried number of VMs [%d] do not match.", len(*VMs), len(result.Reservations)), nil)
	}

	mapZone := map[string]string{} // one subnet per AZ only: mapZone[AZ] = subnet
	for _, i := range result.Reservations {
		for _, vm := range i.Instances {
			cblogger.Debugf("[%s] EC2 Subnet : [%s]", *vm.InstanceId, *vm.SubnetId)
			mapZone["az"] = *vm.SubnetId // TODO: use the real AZ name instead of the "az" key
		}
	}

	// keep only the final subnet list
	subnetList := []*string{}
	for key, val := range mapZone {
		cblogger.Debugf("AZ[%s] Subnet[%s]", key, val)
		subnetList = append(subnetList, aws.String(val))
	}

	return subnetList, nil
}

func (NLBHandler *AwsNLBHandler) CheckHealthCheckerValidation(reqHealthCheckerInfo irs.HealthCheckerInfo) error {
	if reqHealthCheckerInfo.Interval > 0 {
		// TCP, TLS, UDP and TCP_UDP only support a health check interval of 10 or 30.
		if strings.EqualFold(reqHealthCheckerInfo.Protocol, "TCP") || strings.EqualFold(reqHealthCheckerInfo.Protocol, "TLS") || strings.EqualFold(reqHealthCheckerInfo.Protocol, "UDP") || strings.EqualFold(reqHealthCheckerInfo.Protocol, "TCP_UDP") {
			if reqHealthCheckerInfo.Interval == 10 || reqHealthCheckerInfo.Interval == 30 {
				cblogger.Debugf("===================> Health check interval value validation: Passed: [%d]", reqHealthCheckerInfo.Interval)
			} else {
				cblogger.Errorf("===================> Health check interval value validation: Failed - Input value: [%d]", reqHealthCheckerInfo.Interval)
				cblogger.Error("The health check interval for TCP protocol must be either 10 or 30.")
				return awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "The health check interval for TCP protocol can only be 10 or 30.", nil)
			}

		}
	}

	// timeout validation
	//InvalidConfigurationRequest: Custom health check timeouts are not supported for health checks for target groups with the TCP protocol
	if reqHealthCheckerInfo.Timeout > 0 {
		if strings.EqualFold(reqHealthCheckerInfo.Protocol, "TCP") {
			cblogger.Errorf("===================> TCP protocol does not support health check timeout value setting")
			return awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "Custom health check timeouts are not supported for health checks for target groups with the TCP protocol.", nil)
		} else {
			cblogger.Debugf("===================> Health check timeout value validation: Passed: [%d] (Not TCP protocol)", reqHealthCheckerInfo.Timeout)
		}
	}

	return nil
}

func (NLBHandler *AwsNLBHandler) CheckCreateValidation(nlbReqInfo irs.NLBInfo) error {

	// An NLB alone cannot take a representative IP: an EIP must be set per subnet (one per AZ of the VPC) and CB does not receive per-AZ subnets, so an IP cannot be assigned.
	if nlbReqInfo.Listener.IP != "" {
		return awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "The current version of cb-spider does not support the function to set IP to the AWS listener.", nil)
	}

	// DNS names must be set up through Route53
	if nlbReqInfo.Listener.DNSName != "" {
		return awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "The current version of cb-spider does not support the function to set DNSName to the AWS listener.", nil)
	}

	return NLBHandler.CheckHealthCheckerValidation(nlbReqInfo.HealthChecker)
}

func (NLBHandler *AwsNLBHandler) CreateNLB(nlbReqInfo irs.NLBInfo) (irs.NLBInfo, error) {
	cblogger.Debug(nlbReqInfo)

	// check whether an NLB with the same name already exists
	isExist, errNLBInfo := NLBHandler.IsExistNLB(nlbReqInfo.IId.NameId)
	if errNLBInfo != nil {
		cblogger.Error(errNLBInfo.Error())
		return irs.NLBInfo{}, errNLBInfo
	}

	// the name is already in use
	if isExist {
		return irs.NLBInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "An NLB with the same name already exists.", nil)
	}

	// validate the request beforehand so that the delete path is rarely needed
	errValidation := NLBHandler.CheckCreateValidation(nlbReqInfo)
	if errValidation != nil {
		cblogger.Error(errValidation)
		return irs.NLBInfo{}, errValidation
	}

	// extract the subnets

	vmSubnets, errVmInfo := NLBHandler.ExtractNlbSubnets(nlbReqInfo.VpcIID.SystemId)
	if errVmInfo != nil {
		cblogger.Error(errVmInfo)
		return irs.NLBInfo{}, errVmInfo
	}

	// Convert TagList to ec2 Tags array
	tags, err := ConvertTagListToTags(nlbReqInfo.TagList, nlbReqInfo.IId.NameId)
	if err != nil {
		return irs.NLBInfo{}, fmt.Errorf("failed to convert tag list: %w", err)
	}

	input := &elbv2.CreateLoadBalancerInput{
		Name: aws.String(nlbReqInfo.IId.NameId),
		Type: aws.String("network"),
		// Subnets lets AWS assign the IPs. To assign requested EIPs, use SubnetMappings with the EIP allocation IDs instead of Subnets.

		// Scheme: "internal" uses private IPs; the default "internet-facing" needs public subnets.
		Tags: tags,
	}

	if nlbReqInfo.Listener.IP == "" {
		input.Subnets = vmSubnets
	} else {
		// An NLB alone cannot take a representative IP: an EIP must be set per subnet (one per AZ) and CB does not receive per-AZ subnets, so a fixed IP cannot be assigned.
		return irs.NLBInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "The current version of cb-spider does not support the function to set IP to the AWS listener.", nil)

		// TODO: pick one subnet per EIP, look up the EIP allocation IDs and fill SubnetMappings
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbReqInfo.IId.NameId,
		CloudOSAPI:   "CreateLoadBalancer()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := NLBHandler.Client.CreateLoadBalancer(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeDuplicateLoadBalancerNameException:
				cblogger.Error(elbv2.ErrCodeDuplicateLoadBalancerNameException, aerr.Error())
			case elbv2.ErrCodeTooManyLoadBalancersException:
				cblogger.Error(elbv2.ErrCodeTooManyLoadBalancersException, aerr.Error())
			case elbv2.ErrCodeInvalidConfigurationRequestException:
				cblogger.Error(elbv2.ErrCodeInvalidConfigurationRequestException, aerr.Error())
			case elbv2.ErrCodeSubnetNotFoundException:
				cblogger.Error(elbv2.ErrCodeSubnetNotFoundException, aerr.Error())
			case elbv2.ErrCodeInvalidSubnetException:
				cblogger.Error(elbv2.ErrCodeInvalidSubnetException, aerr.Error())
			case elbv2.ErrCodeInvalidSecurityGroupException:
				cblogger.Error(elbv2.ErrCodeInvalidSecurityGroupException, aerr.Error())
			case elbv2.ErrCodeInvalidSchemeException:
				cblogger.Error(elbv2.ErrCodeInvalidSchemeException, aerr.Error())
			case elbv2.ErrCodeTooManyTagsException:
				cblogger.Error(elbv2.ErrCodeTooManyTagsException, aerr.Error())
			case elbv2.ErrCodeDuplicateTagKeysException:
				cblogger.Error(elbv2.ErrCodeDuplicateTagKeysException, aerr.Error())
			case elbv2.ErrCodeResourceInUseException:
				cblogger.Error(elbv2.ErrCodeResourceInUseException, aerr.Error())
			case elbv2.ErrCodeAllocationIdNotFoundException:
				cblogger.Error(elbv2.ErrCodeAllocationIdNotFoundException, aerr.Error())
			case elbv2.ErrCodeAvailabilityZoneNotSupportedException:
				cblogger.Error(elbv2.ErrCodeAvailabilityZoneNotSupportedException, aerr.Error())
			case elbv2.ErrCodeOperationNotPermittedException:
				cblogger.Error(elbv2.ErrCodeOperationNotPermittedException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}

		return irs.NLBInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("[%s] NLB creation completed - LoadBalancerArn: [%s]", nlbReqInfo.IId.NameId, *result.LoadBalancers[0].LoadBalancerArn)
	cblogger.Debug(result)

	nlbReqInfo.IId.SystemId = *result.LoadBalancers[0].LoadBalancerArn // keep the ARN in the request for listener creation and cleanup on failure

	// create the target group
	targetGroup, errTargetGroup := NLBHandler.CreateTargetGroup(nlbReqInfo)
	if errTargetGroup != nil {
		cblogger.Error(errTargetGroup.Error())

		// delete the NLB and related resources created so far
		cblogger.Infof("Starting NLB [%s] and related resources deletion due to VM group creation failure!!", nlbReqInfo.IId.NameId)
		_, errNlbInfo := NLBHandler.DeleteNLB(nlbReqInfo.IId)
		if errNlbInfo != nil {
			cblogger.Errorf("Failed to delete NLB [%s] and related resources due to VM group creation failure!!", nlbReqInfo.IId.NameId)
			cblogger.Error(errNlbInfo.Error())
			// if the cleanup fails, still return the original creation error
		} else {
			cblogger.Infof("NLB [%s] and related resources deletion completed due to VM group creation failure!!", nlbReqInfo.IId.NameId)
		}

		return irs.NLBInfo{}, errTargetGroup
	}

	cblogger.Debug(targetGroup)

	// add the VMs to the target group
	_, errAddVms := NLBHandler.AddVMs(nlbReqInfo.IId, nlbReqInfo.VMGroup.VMs)
	if errAddVms != nil {
		cblogger.Error(errAddVms.Error())

		// delete the NLB and related resources created so far
		cblogger.Infof("Starting NLB [%s] and related resources deletion due to failed addition of instances to the created VM group!!", nlbReqInfo.IId.NameId)
		_, errNlbInfo := NLBHandler.DeleteNLB(nlbReqInfo.IId)
		if errNlbInfo != nil {
			cblogger.Errorf("Failed to delete NLB [%s] and related resources due to failed addition of instances to the created VM group!!", nlbReqInfo.IId.NameId)
			cblogger.Error(errNlbInfo.Error())
			// if the cleanup fails, still return the original creation error
		} else {
			cblogger.Infof("NLB [%s] and related resources deletion completed due to failed addition of instances to the created VM group!!", nlbReqInfo.IId.NameId)
		}

		return irs.NLBInfo{}, errAddVms
	}

	// create the listener
	nlbReqInfo.VMGroup.CspID = *targetGroup.TargetGroups[0].TargetGroupArn // keep the ARN in the request for listener creation
	listener, errListener := NLBHandler.CreateListener(nlbReqInfo)
	if errListener != nil {
		cblogger.Error(errListener.Error())

		// delete the NLB and related resources created so far
		cblogger.Infof("Starting NLB [%s] and related resources deletion due to listener creation failure!!", nlbReqInfo.IId.NameId)
		_, errNlbInfo := NLBHandler.DeleteNLB(nlbReqInfo.IId)
		if errNlbInfo != nil {
			cblogger.Errorf("Failed to delete NLB [%s] and related resources due to listener creation failure!!", nlbReqInfo.IId.NameId)
			cblogger.Error(errNlbInfo.Error())
			// if the cleanup fails, still return the original creation error
		} else {
			cblogger.Infof("NLB [%s] and related resources deletion completed due to listener creation failure!!", nlbReqInfo.IId.NameId)
		}

		return irs.NLBInfo{}, errListener
	}

	cblogger.Debug(listener)

	// refresh with the latest info
	nlbInfo, errNLBInfo := NLBHandler.GetNLB(nlbReqInfo.IId)
	if errNLBInfo != nil {
		cblogger.Error(errNLBInfo.Error())
		return irs.NLBInfo{}, errNLBInfo
	}

	// GetNLB fills in the NameId, so it need not be set here

	return nlbInfo, nil
}

func (NLBHandler *AwsNLBHandler) ListNLB() ([]*irs.NLBInfo, error) {
	input := &elbv2.DescribeLoadBalancersInput{}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "LIST()",
		CloudOSAPI:   "DescribeLoadBalancers()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	var loadBalancers []*elbv2.LoadBalancer
	err := NLBHandler.Client.DescribeLoadBalancersPages(input, func(page *elbv2.DescribeLoadBalancersOutput, lastPage bool) bool {
		loadBalancers = append(loadBalancers, page.LoadBalancers...)
		return !lastPage
	})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeLoadBalancerNotFoundException:
				cblogger.Error(elbv2.ErrCodeLoadBalancerNotFoundException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}
	callogger.Info(call.String(callLogInfo))

	var results []*irs.NLBInfo
	for _, curNLB := range loadBalancers {
		if !strings.EqualFold(*curNLB.Type, "network") {
			cblogger.Infof("%s Load balancer is not under management, so it is skipped - [%s]", *curNLB.Type, *curNLB.LoadBalancerName)
			continue
		}
		// A load balancer whose details cannot be read (e.g. one being deleted) must not
		// fail the whole list: keep it with the fields from DescribeLoadBalancers and
		// report the failure in its KeyValueList (key nlbLookupErrorKey).
		nlbInfo, errNLBInfo := NLBHandler.ExtractNLBInfo(curNLB)
		if errNLBInfo != nil {
			if isAwsLoadBalancerNotFound(errNLBInfo) {
				// The load balancer was deleted after DescribeLoadBalancers: leave it out.
				cblogger.Infof("ListNLB: NLB [%s] is gone, so it is left out: %v", aws.StringValue(curNLB.LoadBalancerName), errNLBInfo)
				continue
			}
			cblogger.Warnf("ListNLB: failed to get details for NLB [%s]; using the list fields only: %v", aws.StringValue(curNLB.LoadBalancerName), errNLBInfo)
			nlbInfo = awsNLBBaseInfo(curNLB)
			nlbInfo.KeyValueList = append(nlbInfo.KeyValueList, irs.KeyValue{Key: nlbLookupErrorKey, Value: errNLBInfo.Error()})
		}
		nlbInfo.TagList = itemTags(NLBHandler.TagHandler, irs.NLB, nlbInfo.IId, &nlbInfo.KeyValueList)

		results = append(results, &nlbInfo)
	}

	return results, nil
}

// isAwsLoadBalancerNotFound reports whether err says that the load balancer itself does not exist.
func isAwsLoadBalancerNotFound(err error) bool {
	var aerr awserr.Error
	return errors.As(err, &aerr) && aerr.Code() == elbv2.ErrCodeLoadBalancerNotFoundException
}

// nlbLookupErrorKey is the KeyValueList key that ListNLB sets on an NLB whose details
// could not be read. Its value is the error message.
const nlbLookupErrorKey = "LookupError"

// awsNLBBaseInfo builds the NLB fields that DescribeLoadBalancers returns by itself.
func awsNLBBaseInfo(nlbResInfo *elbv2.LoadBalancer) irs.NLBInfo {
	nlbInfo := irs.NLBInfo{
		IId:          irs.IID{NameId: aws.StringValue(nlbResInfo.LoadBalancerName), SystemId: aws.StringValue(nlbResInfo.LoadBalancerArn)},
		VpcIID:       irs.IID{SystemId: aws.StringValue(nlbResInfo.VpcId)},
		Type:         "PUBLIC",
		Scope:        "REGION",
		CreatedTime:  aws.TimeValue(nlbResInfo.CreatedTime),
		KeyValueList: irs.StructToKeyValueList(nlbResInfo),
	}
	return nlbInfo
}

// IsExistNLB checks whether an NLB with the given name already exists.
func (NLBHandler *AwsNLBHandler) IsExistNLB(nlbName string) (bool, error) {

	input := &elbv2.DescribeLoadBalancersInput{
		Names: []*string{
			aws.String(nlbName),
		},
	}

	result, err := NLBHandler.Client.DescribeLoadBalancers(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeLoadBalancerNotFoundException:
				return false, nil
			}
		}
		return false, err
	}

	if len(result.LoadBalancers) > 0 {
		return true, nil
	}
	return false, nil
}

func (NLBHandler *AwsNLBHandler) GetNLB(nlbIID irs.IID) (irs.NLBInfo, error) {
	cblogger.Info("NLB IID : ", nlbIID.SystemId)
	if nlbIID.SystemId == "" {
		cblogger.Error("IID value is Null.")
		return irs.NLBInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "nlbIID.systemId value of the input parameter is empty.", nil)
	}

	input := &elbv2.DescribeLoadBalancersInput{
		LoadBalancerArns: []*string{
			aws.String(nlbIID.SystemId),
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbIID.SystemId,
		CloudOSAPI:   "DescribeLoadBalancers()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := NLBHandler.Client.DescribeLoadBalancers(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(result)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeLoadBalancerNotFoundException:
				cblogger.Error(elbv2.ErrCodeLoadBalancerNotFoundException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return irs.NLBInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	if len(result.LoadBalancers) > 0 {
		nlbInfo, errInfo := NLBHandler.ExtractNLBInfo(result.LoadBalancers[0])
		if errInfo != nil {
			return irs.NLBInfo{}, errInfo
		}

		nlbInfo.TagList, _ = NLBHandler.TagHandler.ListTag(irs.NLB, nlbInfo.IId)

		return nlbInfo, nil
	} else {
		return irs.NLBInfo{}, errors.New("InvalidNLBArn.NotFound: The NLB Arn '" + nlbIID.SystemId + "' does not exist")
	}
}

func (NLBHandler *AwsNLBHandler) ExtractListenerInfo(nlbIID irs.IID) (irs.ListenerInfo, error) {
	// a listener exists only for an NLB, so look it up by the NLB ARN
	inputListener := &elbv2.DescribeListenersInput{
		LoadBalancerArn: aws.String(nlbIID.SystemId),
	}

	resListener, err := NLBHandler.Client.DescribeListeners(inputListener)
	if err != nil {
		cblogger.Error(err)
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeListenerNotFoundException:
				cblogger.Error(elbv2.ErrCodeListenerNotFoundException, aerr.Error())
				// No ErrCodeListenerNotFoundException has been seen for an NLB without listeners, but treat NotFound as normal like the target group, just in case.
				cblogger.Info("Listener Not Found is not treated as an error for retrieval and deletion logic.")
				return irs.ListenerInfo{}, nil
			case elbv2.ErrCodeLoadBalancerNotFoundException:
				cblogger.Error(elbv2.ErrCodeLoadBalancerNotFoundException, aerr.Error())
			case elbv2.ErrCodeUnsupportedProtocolException:
				cblogger.Error(elbv2.ErrCodeUnsupportedProtocolException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return irs.ListenerInfo{}, err
	}

	cblogger.Debug(resListener)

	if len(resListener.Listeners) > 0 {
		retListenerInfo := irs.ListenerInfo{
			CspID:    *resListener.Listeners[0].ListenerArn,
			Protocol: *resListener.Listeners[0].Protocol, // TCP|UDP
		}
		retListenerInfo.Port = strconv.FormatInt(*resListener.Listeners[0].Port, 10)

		// Use irs.StructToKeyValueList to populate KeyValueList
		retListenerInfo.KeyValueList = irs.StructToKeyValueList(resListener.Listeners[0])

		return retListenerInfo, nil
	} else {
		return irs.ListenerInfo{}, nil
	}
}

func (NLBHandler *AwsNLBHandler) ExtractVMGroupInfo(nlbIID irs.IID) (TargetGroupInfo, error) {
	targetGroupInfo := TargetGroupInfo{}
	input := &elbv2.DescribeTargetGroupsInput{
		Names: []*string{aws.String(nlbIID.NameId)}, // search by NLB name because the link to the target group can be lost
	}

	result, err := NLBHandler.Client.DescribeTargetGroups(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeLoadBalancerNotFoundException:
				cblogger.Error(elbv2.ErrCodeLoadBalancerNotFoundException, aerr.Error())
			case elbv2.ErrCodeTargetGroupNotFoundException:
				cblogger.Error(elbv2.ErrCodeTargetGroupNotFoundException, aerr.Error())

				// Do nothing: the target group may be missing after a failed creation or a deletion in the AWS console, and List/Delete must not fail on it.
				cblogger.Info("For retrieval and deletion logic, Target Group Not Found is not treated as an error.")
				return TargetGroupInfo{}, nil
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return TargetGroupInfo{}, err
	}
	cblogger.Debug(result)

	if len(result.TargetGroups) > 0 {
		retVMGroupInfo := irs.VMGroupInfo{
			CspID:    *result.TargetGroups[0].TargetGroupArn,
			Protocol: *result.TargetGroups[0].Protocol, // TCP|UDP
		}
		retVMGroupInfo.Port = strconv.FormatInt(*result.TargetGroups[0].Port, 10)
		targetGroupInfo.VMGroup = retVMGroupInfo

		// also fill the health checker info
		targetGroupInfo.HealthChecker = irs.HealthCheckerInfo{
			CspID:     *result.TargetGroups[0].TargetGroupArn,
			Protocol:  *result.TargetGroups[0].HealthCheckProtocol,
			Port:      *result.TargetGroups[0].HealthCheckPort,
			Interval:  int(*result.TargetGroups[0].HealthCheckIntervalSeconds),
			Timeout:   int(*result.TargetGroups[0].HealthCheckTimeoutSeconds),
			Threshold: int(*result.TargetGroups[0].HealthyThresholdCount),
		}

		// Use irs.StructToKeyValueList to populate KeyValueList
		targetGroupInfo.VMGroup.KeyValueList = irs.StructToKeyValueList(result.TargetGroups[0])
		targetGroupInfo.HealthChecker.KeyValueList = irs.StructToKeyValueList(result.TargetGroups[0])

		// VM lists by health state
		targetHealthInfo, errHealthInfo := NLBHandler.ExtractVMGroupHealthInfo(*result.TargetGroups[0].TargetGroupArn)
		if errHealthInfo != nil {
			// The target group was deleted after DescribeTargetGroups: there are no targets
			// to report, which is not a lookup error of the NLB.
			var aerr awserr.Error
			if errors.As(errHealthInfo, &aerr) && aerr.Code() == elbv2.ErrCodeTargetGroupNotFoundException {
				return TargetGroupInfo{}, nil
			}
			return TargetGroupInfo{}, errHealthInfo
		}
		targetGroupInfo.VMGroup.VMs = targetHealthInfo.AllVMs

		return targetGroupInfo, nil
	} else {
		return TargetGroupInfo{}, nil
	}
}

// ExtractHealthCheckerInfo lists the health state (instance / port / state) of the targets of a target group. Not used by Spider.
func (NLBHandler *AwsNLBHandler) ExtractHealthCheckerInfo(targetGroupArn string) ([]*elbv2.TargetHealthDescription, error) {
	input := &elbv2.DescribeTargetHealthInput{
		TargetGroupArn: aws.String(targetGroupArn),
	}

	result, err := NLBHandler.Client.DescribeTargetHealth(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeInvalidTargetException:
				cblogger.Error(elbv2.ErrCodeInvalidTargetException, aerr.Error())
			case elbv2.ErrCodeTargetGroupNotFoundException:
				cblogger.Error(elbv2.ErrCodeTargetGroupNotFoundException, aerr.Error())
			case elbv2.ErrCodeHealthUnavailableException:
				cblogger.Error(elbv2.ErrCodeHealthUnavailableException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}

	cblogger.Debug(result)

	return result.TargetHealthDescriptions, nil
}

func (NLBHandler *AwsNLBHandler) ExtractNLBInfo(nlbResInfo *elbv2.LoadBalancer) (irs.NLBInfo, error) {
	retNLBInfo := awsNLBBaseInfo(nlbResInfo)

	// VM group
	cblogger.Info("VM Group information retrieval started")
	retTargetGroupInfo, errVMGroupInfo := NLBHandler.ExtractVMGroupInfo(retNLBInfo.IId) // search by NLB name
	// a 404 NotFound is not an error: the target group may be unlinked or not created yet
	if errVMGroupInfo != nil {
		errVMGroupInfo = fmt.Errorf("failed to get the target group of NLB %s: %w", retNLBInfo.IId.NameId, errVMGroupInfo)
		cblogger.Error(errVMGroupInfo.Error())
		return irs.NLBInfo{}, errVMGroupInfo
	}
	retNLBInfo.VMGroup = retTargetGroupInfo.VMGroup
	retNLBInfo.HealthChecker = retTargetGroupInfo.HealthChecker

	// listener
	cblogger.Info("Listener information retrieval started")
	retListenerInfo, errListener := NLBHandler.ExtractListenerInfo(retNLBInfo.IId) // search by NLB ARN
	if errListener != nil {
		errListener = fmt.Errorf("failed to get the listener of NLB %s: %w", retNLBInfo.IId.NameId, errListener)
		cblogger.Error(errListener.Error())
		return irs.NLBInfo{}, errListener
	}

	// set the NLB DNS name on the listener when a listener exists
	if retListenerInfo.Port != "" {
		retListenerInfo.DNSName = *nlbResInfo.DNSName
	}
	retNLBInfo.Listener = retListenerInfo

	// IP: when fixed IPs are assigned per AZ, set them as the listener IP
	eips := ""
	for _, curSubnet := range nlbResInfo.AvailabilityZones {
		cblogger.Debug(curSubnet)
		// IpAddress is set only for an Elastic IP; an internal NLB has only a private address.
		if len(curSubnet.LoadBalancerAddresses) > 0 && curSubnet.LoadBalancerAddresses[0] != nil && curSubnet.LoadBalancerAddresses[0].IpAddress != nil {
			if eips == "" {
				eips = *curSubnet.LoadBalancerAddresses[0].IpAddress
			} else {
				eips = eips + "," + *curSubnet.LoadBalancerAddresses[0].IpAddress
			}
		}
	}
	retNLBInfo.Listener.IP = eips

	return retNLBInfo, nil
}

func (NLBHandler *AwsNLBHandler) DeleteListener(listenerArn *string) (bool, error) {
	input := &elbv2.DeleteListenerInput{
		ListenerArn: listenerArn,
	}

	result, err := NLBHandler.Client.DeleteListener(input)
	if err != nil {
		cblogger.Errorf("Listener[%s] deleted failed", *listenerArn)
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeListenerNotFoundException:
				cblogger.Error(elbv2.ErrCodeListenerNotFoundException, aerr.Error())
			case elbv2.ErrCodeResourceInUseException:
				cblogger.Error(elbv2.ErrCodeResourceInUseException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return false, err
	}

	cblogger.Infof("Listener[%s] deleted complate", *listenerArn)
	cblogger.Debug(result)

	return true, nil
}

func (NLBHandler *AwsNLBHandler) DeleteTargetGroup(targetGroupArn *string) (bool, error) {
	input := &elbv2.DeleteTargetGroupInput{
		TargetGroupArn: targetGroupArn,
	}

	result, err := NLBHandler.Client.DeleteTargetGroup(input)
	if err != nil {
		cblogger.Errorf("TargetGroup[%s] deleted failed", *targetGroupArn)
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeResourceInUseException:
				cblogger.Error(elbv2.ErrCodeResourceInUseException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return false, err
	}

	cblogger.Infof("TargetGroup[%s] deleted complate", *targetGroupArn)
	cblogger.Debug(result)

	return true, nil
}

// TODO: consider ignoring TargetGroup and Listener deletion errors and still deleting the NLB
func (NLBHandler *AwsNLBHandler) DeleteNLB(nlbIID irs.IID) (bool, error) {
	// look up the NLB so that its target group and listener are deleted together
	nlbInfo, errNlbInfo := NLBHandler.GetNLB(nlbIID)
	if errNlbInfo != nil {
		cblogger.Error(errNlbInfo.Error())
		return false, errNlbInfo
	}

	cblogger.Debug("NLB information to be deleted")
	cblogger.Debug(nlbInfo)

	// delete the listener, if any
	if nlbInfo.Listener.CspID != "" {
		cblogger.Infof("[%s] Listener deletion started", nlbInfo.Listener.CspID)

		_, errDeleteListener := NLBHandler.DeleteListener(&nlbInfo.Listener.CspID)
		if errDeleteListener != nil {
			cblogger.Error(errDeleteListener.Error())
			return false, errDeleteListener
		}
	}

	// delete the target group, if any (the listener must be deleted first, otherwise ResourceInUse: the target group is in use by a listener or a rule)
	if nlbInfo.VMGroup.CspID != "" {
		cblogger.Infof("[%s] TargetGroup deletion started", nlbInfo.VMGroup.CspID)
		errDeleteTargetGroup := NLBHandler.deleteTargetGroupWhenFree(nlbInfo.VMGroup.CspID)
		if errDeleteTargetGroup != nil {
			cblogger.Error(errDeleteTargetGroup.Error())
			return false, errDeleteTargetGroup
		}
	}

	// delete the NLB
	input := &elbv2.DeleteLoadBalancerInput{
		LoadBalancerArn: aws.String(nlbInfo.IId.SystemId),
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbIID.NameId,
		CloudOSAPI:   "DeleteLoadBalancer()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := NLBHandler.Client.DeleteLoadBalancer(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		cblogger.Errorf("Failed to delete NLB [%s]", nlbIID.SystemId)
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeLoadBalancerNotFoundException:
				cblogger.Error(elbv2.ErrCodeLoadBalancerNotFoundException, aerr.Error())
			case elbv2.ErrCodeOperationNotPermittedException:
				cblogger.Error(elbv2.ErrCodeOperationNotPermittedException, aerr.Error())
			case elbv2.ErrCodeResourceInUseException:
				cblogger.Error(elbv2.ErrCodeResourceInUseException, aerr.Error())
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

	// DeleteLoadBalancer is async: wait until the NLB and its network interfaces are gone,
	// otherwise a following subnet/VPC/security group delete fails with DependencyViolation.
	if err := NLBHandler.waitUntilNLBGone(nlbInfo.IId.SystemId); err != nil {
		cblogger.Error(err)
		return false, err
	}

	cblogger.Infof("NLB [%s] deleted successfully", nlbIID.SystemId)

	return true, nil
}

const (
	nlbDeleteWaitTimeout        = 10 * time.Minute
	nlbDeleteWaitInterval       = 10 * time.Second
	nlbTargetGroupInUseTimeout  = 2 * time.Minute
	nlbTargetGroupInUseInterval = 5 * time.Second
)

// deleteTargetGroupWhenFree deletes the target group, retrying while AWS still reports it in use
// by the listener that was just deleted (ResourceInUse). Other errors fail at once.
func (NLBHandler *AwsNLBHandler) deleteTargetGroupWhenFree(targetGroupArn string) error {
	return waitUntilGone("target group "+targetGroupArn+" to be deleted", nlbTargetGroupInUseTimeout, nlbTargetGroupInUseInterval, func() (bool, error) {
		_, err := NLBHandler.DeleteTargetGroup(aws.String(targetGroupArn))
		if err == nil {
			return true, nil
		}
		if awsErrCode(err) == elbv2.ErrCodeResourceInUseException {
			return false, nil
		}
		return false, stopWaiting(err)
	})
}

// waitUntilNLBGone waits until DescribeLoadBalancers no longer finds the NLB and then until the
// NLB's network interfaces ("ELB net/<name>/<id>") are released.
func (NLBHandler *AwsNLBHandler) waitUntilNLBGone(nlbArn string) error {
	err := NLBHandler.Client.WaitUntilLoadBalancersDeletedWithContext(aws.BackgroundContext(),
		&elbv2.DescribeLoadBalancersInput{LoadBalancerArns: []*string{aws.String(nlbArn)}},
		request.WithWaiterDelay(request.ConstantWaiterDelay(nlbDeleteWaitInterval)),
		request.WithWaiterMaxAttempts(int(nlbDeleteWaitTimeout/nlbDeleteWaitInterval)))
	if err != nil {
		return fmt.Errorf("failed to wait until NLB %s is deleted: %w", nlbArn, err)
	}

	if NLBHandler.VMClient == nil {
		return nil
	}
	eniDesc, err := nlbENIDescription(nlbArn)
	if err != nil {
		cblogger.Warnf("skip waiting for the network interfaces of NLB %s: %v", nlbArn, err)
		return nil
	}
	input := &ec2.DescribeNetworkInterfacesInput{
		Filters: []*ec2.Filter{{Name: aws.String("description"), Values: []*string{aws.String(eniDesc)}}},
	}
	return waitUntilGone("network interfaces of NLB "+nlbArn+" to be released", nlbDeleteWaitTimeout, nlbDeleteWaitInterval, func() (bool, error) {
		out, err := NLBHandler.VMClient.DescribeNetworkInterfaces(input)
		if err != nil {
			return false, err
		}
		if len(out.NetworkInterfaces) > 0 {
			cblogger.Infof("waiting for %d network interface(s) of NLB %s to be released", len(out.NetworkInterfaces), nlbArn)
			return false, nil
		}
		return true, nil
	})
}

// ChangeListener changes only the protocol and port of the listener.
func (NLBHandler *AwsNLBHandler) ChangeListener(nlbIID irs.IID, listener irs.ListenerInfo) (irs.ListenerInfo, error) {
	if nlbIID.SystemId == "" {
		cblogger.Error("IID value is Null.")
		return irs.ListenerInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "nlbIID.systemId value of the input parameter is empty.", nil)
	}

	// look up the listener ARN
	listenerInfo, errListener := NLBHandler.ExtractListenerInfo(nlbIID)
	if errListener != nil {
		cblogger.Error(errListener.Error())
		return irs.ListenerInfo{}, errListener
	}

	if listenerInfo.CspID == "" {
		cblogger.Error("Cannot find the ARN value of the listener associated with the NLB")
		return irs.ListenerInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "Listener associated with NLB does not exist.", nil)
	}

	input := &elbv2.ModifyListenerInput{
		ListenerArn: aws.String(listenerInfo.CspID),
	}

	// change the protocol
	if listener.Protocol != "" {
		input.Protocol = aws.String(listener.Protocol)
	}

	// change the port
	if listener.Port != "" {
		if n, err := strconv.ParseInt(listener.Port, 10, 64); err == nil {
			input.SetPort(n)
		} else {
			cblogger.Error(listener.Port, "is not number!!")
			return irs.ListenerInfo{}, err
		}
	}

	cblogger.Info("Listener information modification started")
	cblogger.Info(input)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbIID.NameId,
		CloudOSAPI:   "ModifyListener()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := NLBHandler.Client.ModifyListener(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeDuplicateListenerException:
				cblogger.Error(elbv2.ErrCodeDuplicateListenerException, aerr.Error())
			case elbv2.ErrCodeTooManyListenersException:
				cblogger.Error(elbv2.ErrCodeTooManyListenersException, aerr.Error())
			case elbv2.ErrCodeTooManyCertificatesException:
				cblogger.Error(elbv2.ErrCodeTooManyCertificatesException, aerr.Error())
			case elbv2.ErrCodeListenerNotFoundException:
				cblogger.Error(elbv2.ErrCodeListenerNotFoundException, aerr.Error())
			case elbv2.ErrCodeTargetGroupNotFoundException:
				cblogger.Error(elbv2.ErrCodeTargetGroupNotFoundException, aerr.Error())
			case elbv2.ErrCodeTargetGroupAssociationLimitException:
				cblogger.Error(elbv2.ErrCodeTargetGroupAssociationLimitException, aerr.Error())
			case elbv2.ErrCodeIncompatibleProtocolsException:
				cblogger.Error(elbv2.ErrCodeIncompatibleProtocolsException, aerr.Error())
			case elbv2.ErrCodeSSLPolicyNotFoundException:
				cblogger.Error(elbv2.ErrCodeSSLPolicyNotFoundException, aerr.Error())
			case elbv2.ErrCodeCertificateNotFoundException:
				cblogger.Error(elbv2.ErrCodeCertificateNotFoundException, aerr.Error())
			case elbv2.ErrCodeInvalidConfigurationRequestException:
				cblogger.Error(elbv2.ErrCodeInvalidConfigurationRequestException, aerr.Error())
			case elbv2.ErrCodeUnsupportedProtocolException:
				cblogger.Error(elbv2.ErrCodeUnsupportedProtocolException, aerr.Error())
			case elbv2.ErrCodeTooManyRegistrationsForTargetIdException:
				cblogger.Error(elbv2.ErrCodeTooManyRegistrationsForTargetIdException, aerr.Error())
			case elbv2.ErrCodeTooManyTargetsException:
				cblogger.Error(elbv2.ErrCodeTooManyTargetsException, aerr.Error())
			case elbv2.ErrCodeTooManyActionsException:
				cblogger.Error(elbv2.ErrCodeTooManyActionsException, aerr.Error())
			case elbv2.ErrCodeInvalidLoadBalancerActionException:
				cblogger.Error(elbv2.ErrCodeInvalidLoadBalancerActionException, aerr.Error())
			case elbv2.ErrCodeTooManyUniqueTargetGroupsPerLoadBalancerException:
				cblogger.Error(elbv2.ErrCodeTooManyUniqueTargetGroupsPerLoadBalancerException, aerr.Error())
			case elbv2.ErrCodeALPNPolicyNotSupportedException:
				cblogger.Error(elbv2.ErrCodeALPNPolicyNotSupportedException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		callogger.Info(call.String(callLogInfo))

		return irs.ListenerInfo{}, err
	}

	cblogger.Infof("Listener information modification completed")
	cblogger.Debug(result)

	// return the NLB listener info, which also needs the NLB DNS name
	nlbInfo, errNLBInfo := NLBHandler.GetNLB(nlbIID)
	if errNLBInfo != nil {
		cblogger.Error(errNLBInfo.Error())
		return irs.ListenerInfo{}, errNLBInfo
	}
	return nlbInfo.Listener, nil

}

func (NLBHandler *AwsNLBHandler) ChangeVMGroupInfo(nlbIID irs.IID, vmGroup irs.VMGroupInfo) (irs.VMGroupInfo, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbIID.NameId,
		CloudOSAPI:   "ChangeVMGroupInfo()",
		ElapsedTime:  "",
		ErrorMSG:     "Changing VMGroup information is not supported",
	}
	callLogStart := call.Start()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	return irs.VMGroupInfo{}, awserr.New(CUSTOM_ERR_CODE_METHOD_NOT_ALLOWED, "Changing VMGroup information is not supported.", nil)
}

// TODO: when adding VMs, handle subnets not yet registered with the NLB (add and validate)
// TODO: handle instances that use another subnet of an AZ that is already registered
func (NLBHandler *AwsNLBHandler) AddVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (irs.VMGroupInfo, error) {
	if nlbIID.NameId == "" || nlbIID.SystemId == "" {
		cblogger.Error("IID value is null.")
		return irs.VMGroupInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "nlbIID value of the input parameter is empty.", nil)
	}

	// look up the VM group for the target group ARN and port
	retTargetGroupInfo, errVMGroupInfo := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		return irs.VMGroupInfo{}, errVMGroupInfo
	}

	// there is no target group for the NLB
	if retTargetGroupInfo.VMGroup.Port == "" {
		cblogger.Errorf("Cannot add the requested instances because there is no VM Group associated with the NLB [%s]", nlbIID.NameId)
		return irs.VMGroupInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "VM Group does not exist to add the instance.", nil)
	}

	// extract the port
	targetPort, _ := strconv.ParseInt(retTargetGroupInfo.VMGroup.Port, 10, 64)
	iTagetPort := aws.Int64(targetPort)

	input := &elbv2.RegisterTargetsInput{
		TargetGroupArn: aws.String(retTargetGroupInfo.VMGroup.CspID),
	}

	// register the VMs
	for _, curVM := range *vmIIDs {
		input.Targets = append(input.Targets, &elbv2.TargetDescription{Id: aws.String(curVM.SystemId), Port: iTagetPort})
	}

	// If no VMs to add, skip RegisterTargets call and return current VM group info
	if len(*vmIIDs) == 0 {
		cblogger.Infof("No VMs to add to VM group (%s), skipping RegisterTargets call", retTargetGroupInfo.VMGroup.CspID)
		return retTargetGroupInfo.VMGroup, nil
	}

	cblogger.Infof("Information of instances scheduled to be added to VM group (%s)", retTargetGroupInfo.VMGroup.CspID)
	cblogger.Info(input)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbIID.NameId,
		CloudOSAPI:   "RegisterTargets()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := NLBHandler.Client.RegisterTargets(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeTargetGroupNotFoundException:
				cblogger.Error(elbv2.ErrCodeTargetGroupNotFoundException, aerr.Error())
			case elbv2.ErrCodeTooManyTargetsException:
				cblogger.Error(elbv2.ErrCodeTooManyTargetsException, aerr.Error())
			case elbv2.ErrCodeInvalidTargetException:
				cblogger.Error(elbv2.ErrCodeInvalidTargetException, aerr.Error())
			case elbv2.ErrCodeTooManyRegistrationsForTargetIdException:
				cblogger.Error(elbv2.ErrCodeTooManyRegistrationsForTargetIdException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return irs.VMGroupInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("Instances added to VM group (%s) successfully", retTargetGroupInfo.VMGroup.CspID)
	cblogger.Debug(result)

	// reload to return the latest info
	retTargetGroupInfo, errVMGroupInfo = NLBHandler.ExtractVMGroupInfo(nlbIID)
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		return irs.VMGroupInfo{}, errVMGroupInfo
	}

	return retTargetGroupInfo.VMGroup, nil
}

func (NLBHandler *AwsNLBHandler) RemoveVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (bool, error) {
	if nlbIID.NameId == "" || nlbIID.SystemId == "" {
		cblogger.Error("IID value is Null.")
		return false, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "nlbIID value of the input parameter is empty.", nil)
	}

	// look up the VM group for the target group ARN
	retTargetGroupInfo, errVMGroupInfo := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		return false, errVMGroupInfo
	}

	// there is no target group for the NLB
	if retTargetGroupInfo.VMGroup.Port == "" {
		cblogger.Errorf("Cannot remove the requested instances because there is no VM Group associated with the NLB [%s]", nlbIID.NameId)
		return false, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "VM Group does not exist to remove the instance.", nil)
	}

	input := &elbv2.DeregisterTargetsInput{
		TargetGroupArn: aws.String(retTargetGroupInfo.VMGroup.CspID),
	}

	// deregister the VMs
	for _, curVM := range *vmIIDs {
		input.Targets = append(input.Targets, &elbv2.TargetDescription{Id: aws.String(curVM.SystemId)})
	}

	cblogger.Infof("Information of instances scheduled to be removed from VM group (%s)", retTargetGroupInfo.VMGroup.CspID)
	cblogger.Info(input)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbIID.NameId,
		CloudOSAPI:   "DeregisterTargets()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := NLBHandler.Client.DeregisterTargets(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeTargetGroupNotFoundException:
				cblogger.Error(elbv2.ErrCodeTargetGroupNotFoundException, aerr.Error())
			case elbv2.ErrCodeInvalidTargetException:
				cblogger.Error(elbv2.ErrCodeInvalidTargetException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return false, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("Instances successfully removed from VM group (%s)", retTargetGroupInfo.VMGroup.CspID)
	cblogger.Debug(result)

	return true, nil
}

// ExtractVMGroupHealthInfo is separate from GetVMGroupHealthInfo to avoid an infinite loop when ExtractVMGroupInfo calls it.
// https://docs.aws.amazon.com/elasticloadbalancing/latest/APIReference/API_TargetHealth.html
func (NLBHandler *AwsNLBHandler) ExtractVMGroupHealthInfo(targetGroupArn string) (irs.HealthInfo, error) {
	input := &elbv2.DescribeTargetHealthInput{
		TargetGroupArn: aws.String(targetGroupArn),
	}

	result, err := NLBHandler.Client.DescribeTargetHealth(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeInvalidTargetException:
				cblogger.Error(elbv2.ErrCodeInvalidTargetException, aerr.Error())
			case elbv2.ErrCodeTargetGroupNotFoundException:
				cblogger.Error(elbv2.ErrCodeTargetGroupNotFoundException, aerr.Error())
			case elbv2.ErrCodeHealthUnavailableException:
				cblogger.Error(elbv2.ErrCodeHealthUnavailableException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return irs.HealthInfo{}, err
	}

	cblogger.Debug(result)

	retHealthInfo := irs.HealthInfo{}
	allVMs := []irs.IID{}
	healthyVMs := []irs.IID{}
	unHealthyVMs := []irs.IID{}
	for _, cur := range result.TargetHealthDescriptions {
		cblogger.Debug(cur.TargetHealth.State)
		// 'draining' means the target was deregistered (RemoveVMs) and only finishes in-flight
		// connections for the deregistration delay (default 300s). It is no longer a member, so do not
		// list it: it used to show up for minutes after RemoveVMs returned (verified on AWS).
		if cur.TargetHealth != nil && strings.EqualFold(aws.StringValue(cur.TargetHealth.State), elbv2.TargetHealthStateEnumDraining) {
			cblogger.Infof("[%s] is draining (deregistered); not listed as a member", aws.StringValue(cur.Target.Id))
			continue
		}
		allVMs = append(allVMs, irs.IID{SystemId: *cur.Target.Id})

		// handle by state: initial | healthy | unhealthy | unused | draining | unavailable
		if strings.EqualFold(*cur.TargetHealth.State, "healthy") {
			healthyVMs = append(healthyVMs, irs.IID{SystemId: *cur.Target.Id})
		} else { // like other CSPs, every state other than healthy counts as unhealthy
			unHealthyVMs = append(unHealthyVMs, irs.IID{SystemId: *cur.Target.Id})
		}
	}

	retHealthInfo.AllVMs = &allVMs
	retHealthInfo.HealthyVMs = &healthyVMs
	retHealthInfo.UnHealthyVMs = &unHealthyVMs
	return retHealthInfo, nil
}

// TODO: AWS has five states (healthy, unhealthy, unused, initial, draining); decide which of them count as unhealthy in the result
func (NLBHandler *AwsNLBHandler) GetVMGroupHealthInfo(nlbIID irs.IID) (irs.HealthInfo, error) {
	if nlbIID.SystemId == "" {
		cblogger.Error("IID value is Null.")
		return irs.HealthInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "nlbIID.systemId value of the input parameter is empty.", nil)
	}

	// look up the VM group for the target group ARN
	retTargetGroupInfo, errVMGroupInfo := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		return irs.HealthInfo{}, errVMGroupInfo
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbIID.NameId,
		CloudOSAPI:   "DescribeTargetHealth()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := NLBHandler.ExtractVMGroupHealthInfo(retTargetGroupInfo.VMGroup.CspID)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return irs.HealthInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	return result, nil
}

func (NLBHandler *AwsNLBHandler) ChangeHealthCheckerInfo(nlbIID irs.IID, healthChecker irs.HealthCheckerInfo) (irs.HealthCheckerInfo, error) {
	if nlbIID.SystemId == "" {
		cblogger.Error("IID value is Null.")
		return irs.HealthCheckerInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "nlbIID.systemId value of the input parameter is empty.", nil)
	}

	// validate the input
	errCheckValidaton := NLBHandler.CheckHealthCheckerValidation(healthChecker)
	if errCheckValidaton != nil {
		return irs.HealthCheckerInfo{}, errCheckValidaton
	}

	// the interval of a TCP target group cannot be changed after creation
	if healthChecker.Interval > 0 {
		if strings.EqualFold(healthChecker.Protocol, "TCP") {
			cblogger.Errorf("===================> TCP protocol does not support interval value change")
			return irs.HealthCheckerInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "You cannot change the health check interval for a target group with the TCP protocol.", nil)
		}
	}

	// look up the VM group for the target group ARN
	retTargetGroupInfo, errVMGroupInfo := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		return irs.HealthCheckerInfo{}, errVMGroupInfo
	}

	input := &elbv2.ModifyTargetGroupInput{
		TargetGroupArn: aws.String(retTargetGroupInfo.VMGroup.CspID),
	}

	// the protocol of an NLB cannot be changed
	if healthChecker.Protocol != "" {
		input.HealthCheckProtocol = aws.String(healthChecker.Protocol)
	}

	if healthChecker.Port != "" {
		input.HealthCheckPort = aws.String(healthChecker.Port)
	}

	// health check interval
	// Health check interval '60' not supported for target groups with the TCP protocol. Must be one of the following values '[10, 30]'.
	if healthChecker.Interval > 0 {
		input.HealthCheckIntervalSeconds = aws.Int64(int64(healthChecker.Interval))
	}

	// timeout: custom timeouts are not supported for TCP (HTTP supports them, but an NLB is limited to TCP)
	if healthChecker.Timeout > 0 {
		input.HealthCheckTimeoutSeconds = aws.Int64(int64(healthChecker.Timeout))
	}

	// threshold
	if healthChecker.Threshold > 0 {
		input.HealthyThresholdCount = aws.Int64(int64(healthChecker.Threshold))

		// TCP requires HealthyThresholdCount and UnhealthyThresholdCount to be equal
		if strings.EqualFold(healthChecker.Protocol, "TCP") {
			input.UnhealthyThresholdCount = aws.Int64(int64(healthChecker.Threshold))
		}
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbIID.NameId,
		CloudOSAPI:   "ModifyTargetGroup()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := NLBHandler.Client.ModifyTargetGroup(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeTargetGroupNotFoundException:
				cblogger.Error(elbv2.ErrCodeTargetGroupNotFoundException, aerr.Error())
			case elbv2.ErrCodeInvalidConfigurationRequestException:
				cblogger.Error(elbv2.ErrCodeInvalidConfigurationRequestException, aerr.Error())
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return irs.HealthCheckerInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("Health information modification completed")
	cblogger.Debug(result)

	// reload the latest info; it may still be stale because the change takes time to apply
	retTargetGroupInfo, errVMGroupInfo = NLBHandler.ExtractVMGroupInfo(nlbIID)
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		// the change succeeded, so a failed reload is not returned as an error
	}

	return retTargetGroupInfo.HealthChecker, nil
}

func (NLBHandler *AwsNLBHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID
	input := &elbv2.DescribeLoadBalancersInput{}

	callLogInfo := GetCallLogScheme(NLBHandler.Region, call.NLB, "ListIID", "DescribeLoadBalancers()")
	start := call.Start()

	err := NLBHandler.Client.DescribeLoadBalancersPages(input, func(page *elbv2.DescribeLoadBalancersOutput, lastPage bool) bool {
		for _, curNLB := range page.LoadBalancers {

			iid := irs.IID{SystemId: *curNLB.LoadBalancerArn}
			iidList = append(iidList, &iid)
		}
		return !lastPage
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

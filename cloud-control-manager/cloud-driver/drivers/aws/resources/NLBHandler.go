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

	//"github.com/aws/aws-sdk-go/service/elb"

	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/elbv2"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AwsNLBHandler struct {
	Region idrv.RegionInfo
	//Client *elb.ELB
	Client     *elbv2.ELBV2 //elbV2
	VMClient   *ec2.EC2
	TagHandler *AwsTagHandler // 2024-07-18 TagHandler add
}

type TargetGroupInfo struct {
	VMGroup       irs.VMGroupInfo
	HealthChecker irs.HealthCheckerInfo
	/*
		IId		IID 	// {NameId, SystemId}
		VpcIID		IID	// {NameId, SystemId}

		Type		string	// PUBLIC(V) | INTERNAL
		Scope		string	// REGION(V) | GLOBAL

		//------ Frontend
		Listener	ListenerInfo

		//------ Backend
	*/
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
				TargetGroupArn: aws.String(nlbReqInfo.VMGroup.CspID), //생성된 VMGroup(타겟그룹)의 ARN
				Type:           aws.String("forward"),
			},
		},
		LoadBalancerArn: aws.String(nlbReqInfo.IId.SystemId), //생성된 NLB의 ARN 값
		//Port:            aws.Int64(80), //숫자 값 검증 후 적용
		Protocol: aws.String(nlbReqInfo.Listener.Protocol), // AWS NLB : TCP, TLS, UDP, or TCP_UDP
		Tags:     tags,
	}

	//리스너 포트 포메팅 검증 및 셋팅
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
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
		//Port:     aws.Int64(80),	//숫자 값 검증 후 적용

		Protocol: aws.String(nlbReqInfo.VMGroup.Protocol),
		VpcId:    aws.String(nlbReqInfo.VpcIID.SystemId),

		//헬스체크
		HealthCheckProtocol: aws.String(nlbReqInfo.HealthChecker.Protocol),
		HealthCheckPort:     aws.String(nlbReqInfo.HealthChecker.Port),
		//HealthCheckIntervalSeconds: aws.Int64(int64(nlbReqInfo.HealthChecker.Interval)), // 5초이상	// 0 이상의 값이 있을 때만 설정하도록 변경
		//HealthCheckTimeoutSeconds: aws.Int64(int64(nlbReqInfo.HealthChecker.Timeout)), // 0 이상의 값이 있을 때만 설정하도록 변경
		Tags: tags,
	}

	//AWS TargetGroup 포트 포메팅 검증 및 셋팅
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

	//============
	//헬스체크
	//============
	// 인터벌 설정
	// Health check interval '60' not supported for target groups with the TCP protocol. Must be one of the following values '[10, 30]'.
	if nlbReqInfo.HealthChecker.Interval > 0 {
		input.HealthCheckIntervalSeconds = aws.Int64(int64(nlbReqInfo.HealthChecker.Interval))
	}

	// 타임아웃 설정 - TCP는 타임아웃 설정 기능 미지원. (HTTP는 설정 가능 하지만 NLB라서 TCP 외에는 셋팅 불가)
	if nlbReqInfo.HealthChecker.Timeout > 0 {
		input.HealthCheckTimeoutSeconds = aws.Int64(int64(nlbReqInfo.HealthChecker.Timeout))
	}

	// Threshold 설정
	if nlbReqInfo.HealthChecker.Threshold > 0 {
		input.HealthyThresholdCount = aws.Int64(int64(nlbReqInfo.HealthChecker.Threshold))

		//TCP는 HealthyThresholdCount와 UnhealthyThresholdCount 값을 동일하게 설정해야 함.
		// nlbReqInfo.HealthChecker.Threshold 에 Threshold 값밖에 없기 때문에 healthy Threshold, unhealthy Threshold 모두 같은 값으로 setting
		//if strings.EqualFold(nlbReqInfo.HealthChecker.Protocol, "TCP") {
		input.UnhealthyThresholdCount = aws.Int64(int64(nlbReqInfo.HealthChecker.Threshold))
		//}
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
			cblogger.Error(err.Error())
		}
		return nil, err
	}

	cblogger.Debug("TargetGroup creation result")
	cblogger.Debug(result)

	return result, nil
}

// NLB에서 사용할 서브넷 정보를 추출함.
func (NLBHandler *AwsNLBHandler) ExtractNlbSubnets(vpcId string) ([]*string, error) {
	//VPCHandler의 경우 리턴 정보가 부족해서 이 곳에 새로 구현 함.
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

	//cblogger.Debug(input)
	result, err := NLBHandler.VMClient.DescribeSubnets(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
			cblogger.Error(err.Error())
		}
		return nil, err
	}

	cblogger.Debug(result)

	//서브넷 정보 추출
	mapZone := map[string]string{} //AZ별 1개의 서브넷만 사용 가능하기 때문에 중복을 제거 함. (형식) mapZone["AZ"]="서브넷"
	cblogger.Debug("Retrieve available Subnet list")
	for _, curSubnet := range result.Subnets {
		cblogger.Debugf("[%s] AZ [%s] Subnet", *curSubnet.AvailabilityZone, *curSubnet.SubnetId)
		mapZone[*curSubnet.AvailabilityZone] = *curSubnet.SubnetId
	}

	//최종 사용할 서브넷 목록만 추출함.
	cblogger.Info("Final selected Subnet list for NLB usage")
	subnetList := []*string{}
	for key, val := range mapZone {
		cblogger.Infof("AZ[%s] Subnet[%s]", key, val)
		subnetList = append(subnetList, aws.String(val))
	}

	return subnetList, nil
}

// NLB는 AZ별 1개의 서브넷만 선택 가능한데 NLB 생성 요청 정보에는 Subnet 정보가 없어서
// 성능을 위해 가급적 등록할 VM이 속한 AZ별 Subnet을 추출하려 했으나...
// NLB에 VM을 추가하는 AddVMS 처리시에 등록되지 않은 AZ를 추가로 처리해야 하기 때문에 현재는 이 함수의 로직을 잠시 보류하고...
// NLB 생성시 전달 받은 VPC에 존재하는 AZ별 서브넷 1개를 랜덤으로 선택하는 방안으로 대체함.(ExtractNlbSubnets)
//
// 성능 등을 감안할 때 ExtractVmSubnets 방식이 좋을 수 있기에 현재 로직은 보관해 놓지만...
// AZ 정보를 조회하는 로직은 아직 구현하지 않은 상태라서 선택된 전체 VM중 1개의 Subnet만 선택되기에 바로 사용하면 안 됨.
//
// TODO : 서브넷의 AZ 이름을 조회해서 "az" KEY대신 실제 AZ 이름으로 처리해야 함. / 필요한 경우 VM정보 조회 시 페이징 로직도 구현해야 함.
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

	//VM의 서브넷 정보 추출
	mapZone := map[string]string{} //AZ별 1개의 서브넷만 사용 가능하기 때문에 중복을 제거 함. mapZone["AZ"]="서브넷"
	for _, i := range result.Reservations {
		for _, vm := range i.Instances {
			cblogger.Debugf("[%s] EC2 Subnet : [%s]", *vm.InstanceId, *vm.SubnetId)
			mapZone["az"] = *vm.SubnetId // @TODO 서브넷의 AZ 이름을 조회해서 "az" KEY대신 실제 AZ 이름으로 처리해야 함.
		}
	}

	//최종 사용할 서브넷 목록만 추출함.
	subnetList := []*string{}
	for key, val := range mapZone {
		cblogger.Debugf("AZ[%s] Subnet[%s]", key, val)
		subnetList = append(subnetList, aws.String(val))
	}

	/*
		VmHandler := AwsVMHandler{Client: NLBHandler.VMClient}
		for _, cur := range *VMs {
			cblogger.Debugf("======>VM ID : [%s]", cur.SystemId)
			vmInfo, errGetVM := VmHandler.GetVM(cur)
			if errGetVM != nil {
				return nil, errGetVM
			}
			cblogger.Debugf("=====> 서브넷 정보 : [%s]", vmInfo.SubnetIID.SystemId)
			subnetList = append(subnetList, aws.String(vmInfo.SubnetIID.SystemId))
		}
	*/

	return subnetList, nil
}

func (NLBHandler *AwsNLBHandler) CheckHealthCheckerValidation(reqHealthCheckerInfo irs.HealthCheckerInfo) error {
	if reqHealthCheckerInfo.Interval > 0 {
		//TCP, TLS, UDP, or TCP_UDP의 경우 Health check interval은 10이나 30만 가능함.
		// The approximate amount of time, in seconds, between health checks of an individual target.
		// If the target group protocol is TCP, TLS, UDP, or TCP_UDP, the supported values are 10 and 30 seconds.
		// If the target group protocol is HTTP or HTTPS, the default is 30 seconds.
		// If the target group protocol is GENEVE, the default is 10 seconds.
		// If the target type is lambda, the default is 35 seconds
		if strings.EqualFold(reqHealthCheckerInfo.Protocol, "TCP") || strings.EqualFold(reqHealthCheckerInfo.Protocol, "TLS") || strings.EqualFold(reqHealthCheckerInfo.Protocol, "UDP") || strings.EqualFold(reqHealthCheckerInfo.Protocol, "TCP_UDP") {
			//헬스 체크 인터벌 값 검증
			if reqHealthCheckerInfo.Interval == 10 || reqHealthCheckerInfo.Interval == 30 {
				cblogger.Debugf("===================> Health check interval value validation: Passed: [%d]", reqHealthCheckerInfo.Interval)
			} else {
				cblogger.Errorf("===================> Health check interval value validation: Failed - Input value: [%d]", reqHealthCheckerInfo.Interval)
				cblogger.Error("The health check interval for TCP protocol must be either 10 or 30.")
				return awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "The health check interval for TCP protocol can only be 10 or 30.", nil)
			}

		}
	}

	//타임 아웃 값 검증
	//InvalidConfigurationRequest: Custom health check timeouts are not supported for health checks for target groups with the TCP protocol
	// The amount of time, in seconds, during which no response from a target means a failed health check.
	// For target groups with a protocol of HTTP, HTTPS, or GENEVE, the default is 5 seconds.
	// For target groups with a protocol of TCP or TLS, this value must be 6 seconds for HTTP health checks and 10 seconds for TCP and HTTPS health checks.
	// If the target type is lambda, the default is 30 seconds.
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

// &elbv2.CreateTargetGroupInput
func (NLBHandler *AwsNLBHandler) CheckCreateValidation(nlbReqInfo irs.NLBInfo) error {
	//&elbv2.CreateTargetGroupInput

	// NLB 단독으로 대표 IP를 지정할 수 없으며 VPC의 AZ별 1개의 서브넷마다 EIP를 지정해야 하는데 현재의 CB는 AZ별 Subnet 정보를 전달 받지 않기 때문에 IP를 할당할 수 없음.
	if nlbReqInfo.Listener.IP != "" {
		return awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "The current version of cb-spider does not support the function to set IP to the AWS listener.", nil)
	}

	//DNS 설정을 위해서는 Route53을 이용해야 함.
	if nlbReqInfo.Listener.DNSName != "" {
		return awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "The current version of cb-spider does not support the function to set DNSName to the AWS listener.", nil)
	}

	return NLBHandler.CheckHealthCheckerValidation(nlbReqInfo.HealthChecker)
	//return nil
}

// ------ NLB Management
func (NLBHandler *AwsNLBHandler) CreateNLB(nlbReqInfo irs.NLBInfo) (irs.NLBInfo, error) {
	cblogger.Debug(nlbReqInfo)

	//================================
	// 동일 네임 NLB가 이미 존재하는지 체크
	//================================
	isExist, errNLBInfo := NLBHandler.IsExistNLB(nlbReqInfo.IId.NameId)
	if errNLBInfo != nil {
		cblogger.Error(errNLBInfo.Error())
		return irs.NLBInfo{}, errNLBInfo
	}

	//신규 생성이 아닌 경우
	if isExist {
		return irs.NLBInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "An NLB with the same name already exists.", nil)
	}

	//최대한 삭제 로직을 태우지 않기 위해 NLB 생성에 문제가 없는지 사전에 검증한다.
	errValidation := NLBHandler.CheckCreateValidation(nlbReqInfo)
	if errValidation != nil {
		cblogger.Error(errValidation)
		return irs.NLBInfo{}, errValidation
	}

	//==================
	//서브넷 정보 추출
	//==================

	//vmSubnets, errVmInfo := NLBHandler.ExtractVmSubnets(nlbReqInfo.VMGroup.VMs)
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
		Type: aws.String("network"), //NLB 생성
		//Subnets: vmSubnets,             // E-IP 할당 없이 AWS자체 IP 할당 기능 사용 시
		//SubnetMappings: []*elbv2.SubnetMapping{},	// 사용자가 요청한 EIP를 할당 하고 싶은 경우 Subnets 대신 EIP의 할당ID와 함께 SubnetMappings을 이용하면 됨.

		//Scheme: aws.String("internal"),	// private IP 이용
		//Scheme: aws.String("Internet-facing"),	//Default - 퍼블릭 서브넷 필요(public subnet)
		/*
			Subnets: []*string{
				//aws.String(vmInfo.SubnetIID.SystemId),
				//aws.String("subnet-0d30ee6b367974a39"), //New-CB-Subnet-NLB-1a1
				//aws.String("subnet-07a53d994a52abfe1"), //New-CB-Subnet-NLB-1c2
				//aws.String("subnet-0cf7417f83fd0fd47"), //New-CB-Subnet-NLB-1d1
			},
		*/
		Tags: tags,
	}

	if nlbReqInfo.Listener.IP == "" {
		input.Subnets = vmSubnets
	} else {
		// NLB 단독으로 대표 IP를 지정할 수 없으며 VPC의 AZ별 1개의 서브넷마다 EIP를 지정해야 하는데
		// 현재의 CB는 AZ별 Subnet 정보를 전달 받지 않기 때문에 고정 IP를 할당할 수 없음.
		return irs.NLBInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "The current version of cb-spider does not support the function to set IP to the AWS listener.", nil)

		/*
			1. EIP를 지정하고 싶은 서브넷 1개 (또는 EIP당 서브넷 1개씩)을 선정 함.
			2. 셋팅할 EIP의 할당ID를 조회 함.
			3. SubnetMappings 정보를 채움.
		*/
		//input.SubnetMappings = []*elbv2.SubnetMapping{{AllocationId: aws.String(""), SubnetId: aws.String("")}}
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
			cblogger.Error(err.Error())
		}

		return irs.NLBInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("[%s] NLB creation completed - LoadBalancerArn: [%s]", nlbReqInfo.IId.NameId, *result.LoadBalancers[0].LoadBalancerArn)
	cblogger.Debug(result)

	nlbReqInfo.IId.SystemId = *result.LoadBalancers[0].LoadBalancerArn //리스너 생성및 장애시 삭제 처리를 위해 Req에 LoadBalancerArn 정보를 셋팅함.

	//================
	// 타겟그룹 생성
	//================
	targetGroup, errTargetGroup := NLBHandler.CreateTargetGroup(nlbReqInfo)
	if errTargetGroup != nil {
		cblogger.Error(errTargetGroup.Error())

		//생성된 NLB 포함 리소스들 삭제
		cblogger.Infof("Starting NLB [%s] and related resources deletion due to VM group creation failure!!", nlbReqInfo.IId.NameId)
		_, errNlbInfo := NLBHandler.DeleteNLB(nlbReqInfo.IId)
		if errNlbInfo != nil {
			cblogger.Errorf("Failed to delete NLB [%s] and related resources due to VM group creation failure!!", nlbReqInfo.IId.NameId)
			cblogger.Error(errNlbInfo.Error())
			//만약 NLB 포함 관련 리소스 정보 제거에 실패해도 생성 에러 메시지 유지를 위해 다른 작업은 진행하지 않음.
		} else {
			cblogger.Infof("NLB [%s] and related resources deletion completed due to VM group creation failure!!", nlbReqInfo.IId.NameId)
		}

		return irs.NLBInfo{}, errTargetGroup
	}

	cblogger.Debug(targetGroup)

	//===================
	// 타겟그룹에 VM 추가
	//===================
	_, errAddVms := NLBHandler.AddVMs(nlbReqInfo.IId, nlbReqInfo.VMGroup.VMs)
	if errAddVms != nil {
		cblogger.Error(errAddVms.Error())

		//생성된 NLB 포함 리소스들 삭제
		cblogger.Infof("Starting NLB [%s] and related resources deletion due to failed addition of instances to the created VM group!!", nlbReqInfo.IId.NameId)
		_, errNlbInfo := NLBHandler.DeleteNLB(nlbReqInfo.IId)
		if errNlbInfo != nil {
			cblogger.Errorf("Failed to delete NLB [%s] and related resources due to failed addition of instances to the created VM group!!", nlbReqInfo.IId.NameId)
			cblogger.Error(errNlbInfo.Error())
			//만약 NLB 포함 관련 리소스 정보 제거에 실패해도 생성 에러 메시지 유지를 위해 다른 작업은 진행하지 않음.
		} else {
			cblogger.Infof("NLB [%s] and related resources deletion completed due to failed addition of instances to the created VM group!!", nlbReqInfo.IId.NameId)
		}

		return irs.NLBInfo{}, errAddVms
	}

	//================
	// 리스너 생성
	//================
	nlbReqInfo.VMGroup.CspID = *targetGroup.TargetGroups[0].TargetGroupArn //리스너 생성을 위해 Req에 TargetGroupArn 정보를 셋팅함.
	listener, errListener := NLBHandler.CreateListener(nlbReqInfo)
	if errListener != nil {
		cblogger.Error(errListener.Error())

		//생성된 NLB 포함 리소스들 삭제
		cblogger.Infof("Starting NLB [%s] and related resources deletion due to listener creation failure!!", nlbReqInfo.IId.NameId)
		_, errNlbInfo := NLBHandler.DeleteNLB(nlbReqInfo.IId)
		if errNlbInfo != nil {
			cblogger.Errorf("Failed to delete NLB [%s] and related resources due to listener creation failure!!", nlbReqInfo.IId.NameId)
			cblogger.Error(errNlbInfo.Error())
			//만약 NLB 포함 관련 리소스 정보 제거에 실패해도 생성 에러 메시지 유지를 위해 다른 작업은 진행하지 않음.
		} else {
			cblogger.Infof("NLB [%s] and related resources deletion completed due to listener creation failure!!", nlbReqInfo.IId.NameId)
		}

		return irs.NLBInfo{}, errListener
	}

	cblogger.Debug(listener)

	//================================
	// 가장 최신 정보로 정보를 갱신 함.
	//================================
	nlbInfo, errNLBInfo := NLBHandler.GetNLB(nlbReqInfo.IId)
	if errNLBInfo != nil {
		cblogger.Error(errNLBInfo.Error())
		return irs.NLBInfo{}, errNLBInfo
	}

	//Name이 필수라서 GetNLB에서 NameId 값을 채워서 리턴하기 때문에 강제로 설정할 필요 없음.
	//nlbInfo.IId.NameId = nlbReqInfo.IId.NameId // cb-spider를 위해 NameId 설정

	return nlbInfo, nil
}

func (NLBHandler *AwsNLBHandler) ListNLB() ([]*irs.NLBInfo, error) {
	input := &elbv2.DescribeLoadBalancersInput{
		//LoadBalancerArns: []*string{
		//	aws.String("arn:aws:elasticloadbalancing:us-west-2:123456789012:loadbalancer/app/my-load-balancer/50dc6c495c0c9188"),
		//},
	}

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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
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
		nlbInfo, errNLBInfo := NLBHandler.GetNLB(irs.IID{SystemId: *curNLB.LoadBalancerArn})
		if errNLBInfo != nil {
			cblogger.Error(errNLBInfo.Error())
			return nil, err
		}

		results = append(results, &nlbInfo)
	}

	return results, nil
}

// NLB 생성전에 NLB가 이미 존재하는지 체크 함.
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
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
	//리스너는 NLB와 연결되어야만 생성 가능하기에 Arn으로 조회 함.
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
				//Test 결과 NLB에 리스너가 할당되지 않아도 지금은 ErrCodeListenerNotFoundException 예외는 발생하지 않고 정상 결과로 처리되지만
				//만약을 위해서 TargetGroup처럼 NotFound의 경우 정상 처리 함.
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
			cblogger.Error(err.Error())
		}
		return irs.ListenerInfo{}, err
	}

	cblogger.Debug(resListener)

	if len(resListener.Listeners) > 0 {
		retListenerInfo := irs.ListenerInfo{
			CspID:    *resListener.Listeners[0].ListenerArn,
			Protocol: *resListener.Listeners[0].Protocol, // TCP|UDP
			//IP       string // Auto Generated and attached
			//DNSName  string // Optional, Auto Generated and attached
		}
		retListenerInfo.Port = strconv.FormatInt(*resListener.Listeners[0].Port, 10)

		//Key Value 처리
		// keyValueList, _ := ConvertKeyValueList(resListener.Listeners[0])
		// retListenerInfo.KeyValueList = keyValueList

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
		//LoadBalancerArn: aws.String(nlbIID.SystemId),
		Names: []*string{aws.String(nlbIID.NameId)}, //TargetGroup과 연결이 끊기는 경우가 있어서 NLB 이름으로 검색함.
	}

	result, err := NLBHandler.Client.DescribeTargetGroups(input)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			case elbv2.ErrCodeLoadBalancerNotFoundException:
				cblogger.Error(elbv2.ErrCodeLoadBalancerNotFoundException, aerr.Error())
			case elbv2.ErrCodeTargetGroupNotFoundException:
				cblogger.Error(elbv2.ErrCodeTargetGroupNotFoundException, aerr.Error())

				//TargetGroup 정보가 없는 경우 생성 도중 실패나 AWS 콘솔 등에서 삭제된 경우를 감안해서 List및 삭제 작업 시 발생할 에러를 방지하기 위해 아무런 처리도 하지 않음.
				cblogger.Info("For retrieval and deletion logic, Target Group Not Found is not treated as an error.")
				return TargetGroupInfo{}, nil
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
			cblogger.Error(err.Error())
		}
		return TargetGroupInfo{}, err
	}
	cblogger.Debug(result)

	if len(result.TargetGroups) > 0 {
		retVMGroupInfo := irs.VMGroupInfo{
			CspID:    *result.TargetGroups[0].TargetGroupArn,
			Protocol: *result.TargetGroups[0].Protocol, // TCP|UDP
			//VMs[]
		}
		retVMGroupInfo.Port = strconv.FormatInt(*result.TargetGroups[0].Port, 10)
		targetGroupInfo.VMGroup = retVMGroupInfo

		//=================================
		//HealthCheckerInfo 정보도 함께 처리
		//=================================
		targetGroupInfo.HealthChecker = irs.HealthCheckerInfo{
			CspID:     *result.TargetGroups[0].TargetGroupArn,
			Protocol:  *result.TargetGroups[0].HealthCheckProtocol,
			Port:      *result.TargetGroups[0].HealthCheckPort,
			Interval:  int(*result.TargetGroups[0].HealthCheckIntervalSeconds),
			Timeout:   int(*result.TargetGroups[0].HealthCheckTimeoutSeconds),
			Threshold: int(*result.TargetGroups[0].HealthyThresholdCount),
		}

		//================
		//Key Value 처리
		//================
		// keyValueList, _ := ConvertKeyValueList(result.TargetGroups[0])
		// targetGroupInfo.VMGroup.KeyValueList = keyValueList

		// Use irs.StructToKeyValueList to populate KeyValueList
		targetGroupInfo.VMGroup.KeyValueList = irs.StructToKeyValueList(result.TargetGroups[0])
		targetGroupInfo.HealthChecker.KeyValueList = irs.StructToKeyValueList(result.TargetGroups[0])

		//=========================
		// 헬스 상태별 VM 목록 처리
		//=========================
		targetHealthInfo, errHealthInfo := NLBHandler.ExtractVMGroupHealthInfo(*result.TargetGroups[0].TargetGroupArn)
		if errHealthInfo != nil {
			return TargetGroupInfo{}, errHealthInfo
		}
		targetGroupInfo.VMGroup.VMs = targetHealthInfo.AllVMs

		return targetGroupInfo, nil
	} else {
		return TargetGroupInfo{}, nil
	}
}

// 타겟 그룹에 있는 인스턴스들의 헬스 상태 목록 조회 - 현재 바리스타에서 미사용
// "인스턴스 / 포트 / 헬스 상태"의 배열
func (NLBHandler *AwsNLBHandler) ExtractHealthCheckerInfo(targetGroupArn string) ([]*elbv2.TargetHealthDescription, error) {
	input := &elbv2.DescribeTargetHealthInput{
		//TargetGroupArn : aws.String(nlbIID.SystemId),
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
			cblogger.Error(err.Error())
		}
		return nil, err
	}

	cblogger.Debug(result)

	return result.TargetHealthDescriptions, nil
}

func (NLBHandler *AwsNLBHandler) ExtractNLBInfo(nlbResInfo *elbv2.LoadBalancer) (irs.NLBInfo, error) {
	retNLBInfo := irs.NLBInfo{
		IId:         irs.IID{NameId: *nlbResInfo.LoadBalancerName, SystemId: *nlbResInfo.LoadBalancerArn},
		VpcIID:      irs.IID{SystemId: *nlbResInfo.VpcId},
		Type:        "PUBLIC",
		Scope:       "REGION",
		CreatedTime: *nlbResInfo.CreatedTime,
	}

	/*
		//AZ 정보 등 누락되는 정보가 많아서 KeyValueList는 일일이 직접 대입 대신에 ConvertKeyValueList() 유틸 함수를 사용함.
		keyValueList := []irs.KeyValue{
			//{Key: "LoadBalancerArn", Value: *nlbResInfo.LoadBalancerArn},
		}
		if !reflect.ValueOf(nlbResInfo.State).IsNil() {
			keyValueList = append(keyValueList, irs.KeyValue{Key: "State", Value: *nlbResInfo.State.Code}) //Code: "provisioning"
		}

		if !reflect.ValueOf(nlbResInfo.LoadBalancerArn).IsNil() {
			keyValueList = append(keyValueList, irs.KeyValue{Key: "LoadBalancerArn", Value: *nlbResInfo.LoadBalancerArn})
		}
	*/

	// keyValueList, _ := ConvertKeyValueList(nlbResInfo)
	// retNLBInfo.KeyValueList = keyValueList

	// Use irs.StructToKeyValueList to populate KeyValueList
	retNLBInfo.KeyValueList = irs.StructToKeyValueList(nlbResInfo)

	//==================
	// VM Group 처리
	//==================
	cblogger.Info("VM Group information retrieval started")
	retTargetGroupInfo, errVMGroupInfo := NLBHandler.ExtractVMGroupInfo(retNLBInfo.IId) //NLB Name으로 검색함.
	//NLB에 연결되지 않았거나 아직 생성되지 않은 TargetGroup을 감안해서 404 Notfound는 에러처리 하지 않음
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		return irs.NLBInfo{}, errVMGroupInfo
	}
	retNLBInfo.VMGroup = retTargetGroupInfo.VMGroup
	retNLBInfo.HealthChecker = retTargetGroupInfo.HealthChecker

	//==================
	// 리스너 처리
	//==================
	cblogger.Info("Listener information retrieval started")
	retListenerInfo, errListener := NLBHandler.ExtractListenerInfo(retNLBInfo.IId) //NLB Arn으로 검색 함.
	if errListener != nil {
		cblogger.Error(errListener.Error())
		return irs.NLBInfo{}, errListener
	}

	// 리스너 정보가 존재하면 NLB의 DNS 정보를 리스너에 셋팅해줌.
	if retListenerInfo.Port != "" {
		retListenerInfo.DNSName = *nlbResInfo.DNSName
	}
	retNLBInfo.Listener = retListenerInfo

	//=================
	// IP 정보 추출
	//=================
	// NLB의 AZ별 고정IP 주소가 할당된 경우 추출해서 리스너의 IP에 세팅 함.
	eips := ""
	for _, curSubnet := range nlbResInfo.AvailabilityZones {
		cblogger.Debug(curSubnet)
		if len(curSubnet.LoadBalancerAddresses) > 0 {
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
			cblogger.Error(err.Error())
		}
		return false, err
	}

	cblogger.Infof("TargetGroup[%s] deleted complate", *targetGroupArn)
	cblogger.Debug(result)

	return true, nil
}

// @TODO : 상황봐서 TargetGroup과 Listener 삭제 시 발생하는 오류는 무시하고 NLB 삭제까지 진행할 것
func (NLBHandler *AwsNLBHandler) DeleteNLB(nlbIID irs.IID) (bool, error) {
	//타겟 그룹과 리스너가 존재할 경우 함께 삭제하기 위해 삭제할 NLB의 정보를 조회 함.
	nlbInfo, errNlbInfo := NLBHandler.GetNLB(nlbIID)
	if errNlbInfo != nil {
		cblogger.Error(errNlbInfo.Error())
		return false, errNlbInfo
	}

	cblogger.Debug("NLB information to be deleted")
	cblogger.Debug(nlbInfo)

	//=========================
	// Listener 삭제
	//=========================
	// Listener 정보가 있는 경우에만 진행
	//nlbInfo.Listener = irs.ListenerInfo{}
	if nlbInfo.Listener.CspID != "" {
		cblogger.Infof("[%s] Listener deletion started", nlbInfo.Listener.CspID)

		_, errDeleteListener := NLBHandler.DeleteListener(&nlbInfo.Listener.CspID)
		if errDeleteListener != nil {
			cblogger.Error(errDeleteListener.Error())
			return false, errDeleteListener
		}
	}

	//=========================
	// TargetGroup 삭제
	//=========================
	// TargetGroup 정보가 있는 경우에만 진행
	// TargetGroup 삭제 전에 연결된 Listener부터 삭제 해야 함.
	// 	ResourceInUse: Target group 'arn:aws:elasticloadbalancing:ap-northeast-1:050864702683:targetgroup/cb-nlb-test01/013fca42c7472109' is currently in use by a listener or a rule
	//if !reflect.ValueOf(nlbInfo.VMGroup).IsNil() && nlbInfo.VMGroup.CspID != "" {
	//nlbInfo.VMGroup = irs.VMGroupInfo{}
	if nlbInfo.VMGroup.CspID != "" {
		cblogger.Infof("[%s] TargetGroup deletion started", nlbInfo.VMGroup.CspID)
		errDeleteTargetGroup := NLBHandler.deleteTargetGroupWhenFree(nlbInfo.VMGroup.CspID)
		if errDeleteTargetGroup != nil {
			cblogger.Error(errDeleteTargetGroup.Error())
			return false, errDeleteTargetGroup
		}
	}

	//=========================
	// NLB 삭제
	//=========================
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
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

// ------ Frontend Control
// Protocol 하고 Port 정보만 변경 가능
func (NLBHandler *AwsNLBHandler) ChangeListener(nlbIID irs.IID, listener irs.ListenerInfo) (irs.ListenerInfo, error) {
	if nlbIID.SystemId == "" {
		cblogger.Error("IID value is Null.")
		return irs.ListenerInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "nlbIID.systemId value of the input parameter is empty.", nil)
	}

	//리스너의 ARN 값을 조회함.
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
		/*
			DefaultActions: []*elbv2.Action{
				{
					TargetGroupArn: aws.String(""),	//cb-spider는 타겟그룹 변경 기능이 없음.
					Type:           aws.String("forward"),
				},
			},
		*/
		ListenerArn: aws.String(listenerInfo.CspID),
		//Protocol: aws.String(nlbReqInfo.Listener.Protocol), // AWS NLB : TCP, TLS, UDP, or TCP_UDP
	}

	//리스너 프로토콜 변경
	if listener.Protocol != "" {
		input.Protocol = aws.String(listener.Protocol)
	}

	//리스너 포트 변경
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
			cblogger.Error(err.Error())
		}
		callogger.Info(call.String(callLogInfo))

		return irs.ListenerInfo{}, err
	}

	cblogger.Infof("Listener information modification completed")
	cblogger.Debug(result)

	//변경된 최종 리스너 정보를 리턴 함.
	/*
		listenerInfo, errListener = NLBHandler.ExtractListenerInfo(nlbIID)
		if errListener != nil {
			cblogger.Error(errListener.Error())
			return irs.ListenerInfo{}, errListener
		}
		return listenerInfo, nil
	*/

	//ListenerInfo의 DNS 등의 정보 때문에 NLB 정보 조회후 리턴 함.
	nlbInfo, errNLBInfo := NLBHandler.GetNLB(nlbIID)
	if errNLBInfo != nil {
		cblogger.Error(errNLBInfo.Error())
		return irs.ListenerInfo{}, errNLBInfo
	}
	return nlbInfo.Listener, nil

}

// ------ Backend Control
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

// @TODO : VM 추가 시 NLB에 등록되지 않은 서브넷의 경우 추가 및 검증 로직 필요
// @TODO : 이미 등록된 AZ의 다른 서브넷을 사용하는 Instance 처리 필요
func (NLBHandler *AwsNLBHandler) AddVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (irs.VMGroupInfo, error) {
	if nlbIID.NameId == "" || nlbIID.SystemId == "" {
		cblogger.Error("IID value is null.")
		return irs.VMGroupInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "nlbIID value of the input parameter is empty.", nil)
	}

	//TargetGroup ARN및 사용할 Port 정보를 조회하기 위해 VM그룹 정보를 조회 함.
	retTargetGroupInfo, errVMGroupInfo := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		return irs.VMGroupInfo{}, errVMGroupInfo
	}

	//NLB과 관련된 Target 그룹이 존재하지 않을 경우
	if retTargetGroupInfo.VMGroup.Port == "" {
		cblogger.Errorf("Cannot add the requested instances because there is no VM Group associated with the NLB [%s]", nlbIID.NameId)
		return irs.VMGroupInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "VM Group does not exist to add the instance.", nil)
	}

	// Port 정보 추출
	targetPort, _ := strconv.ParseInt(retTargetGroupInfo.VMGroup.Port, 10, 64)
	iTagetPort := aws.Int64(targetPort)

	input := &elbv2.RegisterTargetsInput{
		TargetGroupArn: aws.String(retTargetGroupInfo.VMGroup.CspID),
		/*
			Targets: []*elbv2.TargetDescription{
				{
					//Id: aws.String("i-008778f60fd7ae3fa"),
					//Port: aws.Int64(1234),
					//Port: iTagetPort,
				},
			},
		*/
	}

	// 추가할 VM 인스턴스 처리
	//targetList := []elbv2.TargetDescription{}
	for _, curVM := range *vmIIDs {
		//targetList = append(targetList, elbv2.TargetDescription{Id: aws.String(curVM.SystemId), Port: iTagetPort})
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

	//input.Targets = &targetList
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
			cblogger.Error(err.Error())
		}
		return irs.VMGroupInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("Instances added to VM group (%s) successfully", retTargetGroupInfo.VMGroup.CspID)
	cblogger.Debug(result)

	//최신 정보 전달을 위해 다시 호출함.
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

	//TargetGroup ARN을 조회하기 위해 VM그룹 정보를 조회 함.
	retTargetGroupInfo, errVMGroupInfo := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		return false, errVMGroupInfo
	}

	//NLB과 관련된 Target 그룹이 존재하지 않을 경우
	if retTargetGroupInfo.VMGroup.Port == "" {
		cblogger.Errorf("Cannot remove the requested instances because there is no VM Group associated with the NLB [%s]", nlbIID.NameId)
		return false, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "VM Group does not exist to remove the instance.", nil)
	}

	input := &elbv2.DeregisterTargetsInput{
		TargetGroupArn: aws.String(retTargetGroupInfo.VMGroup.CspID),
		/*
			Targets: []*elbv2.TargetDescription{
				{
					//Id: aws.String("i-008778f60fd7ae3fa"),
				},
			},
		*/
	}

	// 삭제할 VM 인스턴스 처리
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
			// Print the error, cast err to awserr.Error to get the Code and Message from an error.
			cblogger.Error(err.Error())
		}
		return false, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("Instances successfully removed from VM group (%s)", retTargetGroupInfo.VMGroup.CspID)
	cblogger.Debug(result)

	return true, nil
}

// ExtractVMGroupInfo에서 GetVMGroupHealthInfo를 호출하는 형태로 사용되면 발생할 무한 루프 방지를 위해 별도의 함수로 분리 함.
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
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

		//상태별 결과 처리
		//initial | healthy | unhealthy | unused | draining | unavailable
		if strings.EqualFold(*cur.TargetHealth.State, "healthy") {
			healthyVMs = append(healthyVMs, irs.IID{SystemId: *cur.Target.Id})
			/*
				} else if strings.EqualFold(*cur.TargetHealth.State, "unhealthy") {
					unHealthyVMs = append(unHealthyVMs, irs.IID{SystemId: *cur.Target.Id})
				} else if strings.EqualFold(*cur.TargetHealth.State, "initial") || strings.EqualFold(*cur.TargetHealth.State, "unused") || strings.EqualFold(*cur.TargetHealth.State, "draining") || strings.EqualFold(*cur.TargetHealth.State, "unavailable") {
					cblogger.Infof("[%s] Instance는 [%s] 상태라서 Skip함.", *cur.Target.Id, *cur.TargetHealth.State)
					continue
			*/
		} else { //다른 CSP에 맞추기 위해 healthy 외의 상태를 모두 unhealthy로 처리 함.
			//cblogger.Errorf("미정의 VM Health 상태[%s]", cur.TargetHealth.State)
			unHealthyVMs = append(unHealthyVMs, irs.IID{SystemId: *cur.Target.Id})
		}
	}

	retHealthInfo.AllVMs = &allVMs
	retHealthInfo.HealthyVMs = &healthyVMs
	retHealthInfo.UnHealthyVMs = &unHealthyVMs
	return retHealthInfo, nil
}

// @TODO : 5가지의 상태(Healthy / Unhealthy / Unused / Initial / Draining)가 존재 하기 때문에 리턴 객체에 담을 Unhealthy의 범위 확정이 필요 함.
func (NLBHandler *AwsNLBHandler) GetVMGroupHealthInfo(nlbIID irs.IID) (irs.HealthInfo, error) {
	if nlbIID.SystemId == "" {
		cblogger.Error("IID value is Null.")
		return irs.HealthInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "nlbIID.systemId value of the input parameter is empty.", nil)
	}

	//TargetGroup ARN을 조회하기 위해 VM그룹 정보를 조회 함.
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

	//입력 파라메터 값을 검증 함.
	errCheckValidaton := NLBHandler.CheckHealthCheckerValidation(healthChecker)
	if errCheckValidaton != nil {
		return irs.HealthCheckerInfo{}, errCheckValidaton
	}

	//TCP의 경우 인터벌은 생성 후 변경 불가
	if healthChecker.Interval > 0 {
		if strings.EqualFold(healthChecker.Protocol, "TCP") {
			cblogger.Errorf("===================> TCP protocol does not support interval value change")
			return irs.HealthCheckerInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "You cannot change the health check interval for a target group with the TCP protocol.", nil)
		}
	}

	//TargetGroup ARN을 조회하기 위해 VM그룹 정보를 조회 함.
	retTargetGroupInfo, errVMGroupInfo := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		return irs.HealthCheckerInfo{}, errVMGroupInfo
	}

	input := &elbv2.ModifyTargetGroupInput{
		//HealthCheckPort:     aws.String("443"),
		//HealthCheckProtocol: aws.String("HTTPS"),
		TargetGroupArn: aws.String(retTargetGroupInfo.VMGroup.CspID),
	}

	// NLB의 경우 프로토콜 변경 불가
	if healthChecker.Protocol != "" {
		input.HealthCheckProtocol = aws.String(healthChecker.Protocol)
	}

	if healthChecker.Port != "" {
		input.HealthCheckPort = aws.String(healthChecker.Port)
	}

	//============
	//헬스체크
	//============
	// 인터벌 설정
	// Health check interval '60' not supported for target groups with the TCP protocol. Must be one of the following values '[10, 30]'.
	if healthChecker.Interval > 0 {
		input.HealthCheckIntervalSeconds = aws.Int64(int64(healthChecker.Interval))
	}

	// 타임아웃 설정 - TCP는 타임아웃 설정 기능 미지원. (HTTP는 설정 가능 하지만 NLB라서 TCP 외에는 셋팅 불가)
	if healthChecker.Timeout > 0 {
		input.HealthCheckTimeoutSeconds = aws.Int64(int64(healthChecker.Timeout))
	}

	// Threshold 설정
	if healthChecker.Threshold > 0 {
		input.HealthyThresholdCount = aws.Int64(int64(healthChecker.Threshold))

		//TCP는 HealthyThresholdCount와 UnhealthyThresholdCount 값을 동일하게 설정해야 함.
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
			// Print the error, cast err to awserr.Error to get the Code and
			// Message from an error.
			cblogger.Error(err.Error())
		}
		return irs.HealthCheckerInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("Health information modification completed")
	cblogger.Debug(result)

	//최신 정보 조회
	//최종 반영까지 시간이 걸리기 때문에 이전 정보를 수신할 확률이 높음.
	retTargetGroupInfo, errVMGroupInfo = NLBHandler.ExtractVMGroupInfo(nlbIID)
	if errVMGroupInfo != nil {
		cblogger.Error(errVMGroupInfo.Error())
		//return irs.HealthCheckerInfo{}, errVMGroupInfo
		//정보 변경은 성공했기 때문에 굳이 정보 조회 실패의 경우 굳이 에러를 리턴하지 않음.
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
			// if !strings.EqualFold(*curNLB.Type, "network") {
			// 	cblogger.Infof("%s Load balancer is not under management, so it is skipped - [%s]", *curNLB.Type, *curNLB.LoadBalancerName)
			// 	continue
			// }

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

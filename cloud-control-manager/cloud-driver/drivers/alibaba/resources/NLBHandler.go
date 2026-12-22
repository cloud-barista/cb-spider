package resources

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/slb"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/vpc"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	"strconv"
	"strings"
	"time"
)

type AlibabaNLBHandler struct {
	Region idrv.RegionInfo
	//Client *ecs.Client
	Client    *slb.Client
	VMClient  *ecs.Client
	VpcClient *vpc.Client
}

type AlibabaNLBBackendServer struct {
	ServerId    string `json:"ServerId"`
	Port        int    `json:"Port,omitempty"`
	Weight      int    `json:"Weight"`
	Description string `json:"Description,omitempty"`
	Type        string `json:"Type"`
	ServerIp    string `json:"ServerIp,omitempty"`
}

const (
	ListenerProtocol_TCP string = "tcp"
	ListenerProtocol_UDP string = "udp"

	BackendServerType_ECS       string = "ecs"
	LoadBalancerSpec_SLBS1SMALL string = "slb.s1.small"

	ALI_LoadBalancerAddressType_INTERNET = "internet"
	ALI_LoadBalancerAddressType_INTRANET = "intranet"
	SPIDER_LoadBalancerType_PUBLIC       = "PUBLIC"
	SPIDER_LoadBalancerType_PRIVATE      = "PRIVATE"

	SCOPE_REGION = "REGION"
	SCOPE_GLOBAL = "GLOBAL"

	ServerHealthStatus_NORMAL      string = "normal"
	ServerHealthStatus_ABNORMAL    string = "abnormal"
	ServerHealthStatus_unavailable string = "unavailable"
)

/*
https://www.alibabacloud.com/help/en/server-load-balancer/latest/createloadbalancer-2

	An NLB with the same name can be created; the ID differs.
*/
func (NLBHandler *AlibabaNLBHandler) CreateNLB(nlbReqInfo irs.NLBInfo) (nlbInfo irs.NLBInfo, err error) {
	// validation Check
	//// validation check area
	err = NLBHandler.validateCreateNLB(nlbReqInfo)
	if err != nil {
		cblogger.Error("validateCreateNLB ", err)
		return irs.NLBInfo{}, err
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbReqInfo.IId.NameId,
		CloudOSAPI:   "CreateLoadBalancer()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	// create the loadbalancer

	// add Listener + health checker

	// add vms

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	loadBalancerRequest := slb.CreateCreateLoadBalancerRequest()
	loadBalancerRequest.LoadBalancerName = nlbReqInfo.IId.NameId

	if strings.EqualFold(nlbReqInfo.Type, SPIDER_LoadBalancerType_PUBLIC) { // ali : internet/intranet spider : PUBLIC/PRIVATE
		loadBalancerRequest.AddressType = ALI_LoadBalancerAddressType_INTERNET
	} else {
		loadBalancerRequest.AddressType = ALI_LoadBalancerAddressType_INTRANET
	}

	// The maximum bandwidth of the listener. Unit: Mbit/s.
	// Valid values: 1 to 5120. For a pay-by-bandwidth Internet-facing CLB instance, you can specify the maximum bandwidth of each listener. The sum of maximum bandwidth of all listeners cannot exceed the maximum bandwidth of the CLB instance.
	//loadBalancerRequest.Bandwidth = 10

	loadBalancerRequest.VpcId = nlbReqInfo.VpcIID.SystemId

	//loadBalancerRequest.VSwitchId = ""

	// masterzone, slavezone not required
	//loadBalancerRequest.MasterZoneId = NLBHandler.Region.Zone
	//loadBalancerRequest.SlaveZoneId

	//loadBalancerRequest.InternetChargeType = "" // paybytraffic (default): pay-by-data-transfer , paybybandwidth: pay-by-bandwidth
	loadBalancerRequest.PayType = "PayOnDemand"
	// slb.s1.small, slb.s2.small, slb.s2.medium, slb.s3.small, slb.s3.medium, slb.s3.large
	// If InstanceChargeType is set to PayByCLCU, the LoadBalancerSpec parameter is invalid and you do not need to set this parameter.
	loadBalancerRequest.LoadBalancerSpec = "slb.s1.small" // required

	if nlbReqInfo.TagList != nil && len(nlbReqInfo.TagList) > 0 {

		nlbTags := []slb.CreateLoadBalancerTag{}
		for _, nlbTag := range nlbReqInfo.TagList {
			tag0 := slb.CreateLoadBalancerTag{
				Key:   nlbTag.Key,
				Value: nlbTag.Value,
			}
			nlbTags = append(nlbTags, tag0)

		}
		loadBalancerRequest.Tag = &nlbTags
	}

	response, err := NLBHandler.Client.CreateLoadBalancer(loadBalancerRequest)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return irs.NLBInfo{}, err
	}
	cblogger.Debug(response)

	// Delete the CLB unless the creation completes. Its listeners are deleted together.
	// This also runs during a panic; the panic itself is not recovered here.
	completed := false
	defer func() {
		if completed {
			return
		}
		delErr := retryNLBCall(nlbRollbackDeleteAttempts, "DeleteLoadBalancer "+response.LoadBalancerId, func() error {
			deleteRequest := slb.CreateDeleteLoadBalancerRequest()
			deleteRequest.LoadBalancerId = response.LoadBalancerId
			_, e := NLBHandler.Client.DeleteLoadBalancer(deleteRequest)
			return e
		})
		if delErr != nil {
			cblogger.Errorf("failed to roll back CLB %s: %v", response.LoadBalancerId, delErr)
			callLogInfo.ErrorMSG = delErr.Error()
			callogger.Info(call.String(callLogInfo))
			if err != nil {
				err = fmt.Errorf("%w; failed to roll back CLB %s: %v", err, response.LoadBalancerId, delErr)
			}
			return
		}
		cblogger.Infof("rolled back CLB %s", response.LoadBalancerId)
	}()

	nlbIID := irs.IID{NameId: nlbReqInfo.IId.NameId, SystemId: response.LoadBalancerId}

	////// add Listener /////
	nlbListener, err := NLBHandler.AddLoadBalancerListener(nlbIID, nlbReqInfo)
	if err != nil {
		return irs.NLBInfo{}, err
	}
	// A created listener is Inactive until it is started
	cblogger.Debug(nlbListener)

	////// add VM Group /////
	nlbVmGroup, err := NLBHandler.addBackendServer(nlbIID, nlbReqInfo)
	if err != nil {
		return irs.NLBInfo{}, err
	}
	cblogger.Debug(nlbVmGroup)

	// The CLB is already created, so retry the lookup before rolling it back:
	// the error may be temporary, such as throttling.
	err = retryNLBCall(nlbCreateGetAttempts, "GetNLB "+response.LoadBalancerId, func() error {
		var getErr error
		nlbInfo, getErr = NLBHandler.GetNLB(irs.IID{SystemId: response.LoadBalancerId})
		return getErr
	})
	if err != nil {
		return irs.NLBInfo{}, fmt.Errorf("failed to get CLB %s after creation: %w", response.LoadBalancerId, err)
	}

	completed = true
	return nlbInfo, nil
}

/*
List all load balancers
*/
func (NLBHandler *AlibabaNLBHandler) ListNLB() ([]*irs.NLBInfo, error) {

	//DescribeLoadBalancers
	cblogger.Debug("Start")

	request := slb.CreateDescribeLoadBalancersRequest()
	request.RegionId = NLBHandler.Region.Region
	request.PageNumber = requests.NewInteger(1)
	request.PageSize = requests.NewInteger(50)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "DescribeLoadBalancers()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	var loadBalancers []slb.LoadBalancer
	curPage := 1
	callLogStart := call.Start()
	for {
		result, err := NLBHandler.Client.DescribeLoadBalancers(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			return nil, err
		}

		cblogger.Info("result count ", result.TotalCount)
		loadBalancers = append(loadBalancers, result.LoadBalancers.LoadBalancer...)
		if len(result.LoadBalancers.LoadBalancer) == 0 || len(loadBalancers) >= result.TotalCount {
			break
		}
		curPage++
		request.PageNumber = requests.NewInteger(curPage)
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	nlbInfoList := []*irs.NLBInfo{}
	for i := range loadBalancers { // the list call returns little; details come from GetNLB
		curLB := &loadBalancers[i]
		nlbInfo, nlbErr := NLBHandler.GetNLB(irs.IID{SystemId: curLB.LoadBalancerId})
		if nlbErr != nil {
			cblogger.Error(nlbErr)
			// An NLB deleted after the list call is left out. The not-found must be the NLB's
			// own: a missing listener or backend keeps the NLB.
			if isAlibabaNotFoundError(nlbErr) && NLBHandler.isNLBGone(curLB.LoadBalancerId) {
				continue
			}
			// Any other failure keeps the NLB with the fields of the list result and the error.
			nlbInfo = irs.NLBInfo{
				IId:    irs.IID{NameId: curLB.LoadBalancerName, SystemId: curLB.LoadBalancerId},
				VpcIID: irs.IID{SystemId: curLB.VpcId},
				Scope:  SCOPE_REGION,
				Type:   SPIDER_LoadBalancerType_PRIVATE,
			}
			if strings.EqualFold(ALI_LoadBalancerAddressType_INTERNET, curLB.AddressType) {
				nlbInfo.Type = SPIDER_LoadBalancerType_PUBLIC
			}
			nlbInfo.KeyValueList = append(irs.StructToKeyValueList(curLB), irs.KeyValue{Key: nlbLookupErrorKey,
				Value: fmt.Sprintf("failed to get the NLB details: %v", nlbErr)})
		}
		nlbInfoList = append(nlbInfoList, &nlbInfo)
	}

	return nlbInfoList, nil
}

// nlbLookupErrorKey is the KeyValueList key that ListNLB sets on an NLB whose details could not be read.
const nlbLookupErrorKey = "LookupError"

// isNLBGone reports whether the load balancer itself no longer exists.
func (NLBHandler *AlibabaNLBHandler) isNLBGone(nlbID string) bool {
	request := slb.CreateDescribeLoadBalancerAttributeRequest()
	request.LoadBalancerId = nlbID
	_, err := NLBHandler.Client.DescribeLoadBalancerAttribute(request)
	return err != nil && isAlibabaNotFoundError(err)
}

func (NLBHandler *AlibabaNLBHandler) GetNLB(nlbIID irs.IID) (irs.NLBInfo, error) {
	var nlbInfo irs.NLBInfo
	vmGroup := irs.VMGroupInfo{}
	healthChecker := irs.HealthCheckerInfo{}

	request := slb.CreateDescribeLoadBalancerAttributeRequest()
	request.LoadBalancerId = nlbIID.SystemId

	lbAttributeResponse, err := NLBHandler.Client.DescribeLoadBalancerAttribute(request)
	if err != nil {
		return irs.NLBInfo{}, err
	}

	nlbIID.NameId = lbAttributeResponse.LoadBalancerName
	nlbInfo.IId = nlbIID

	if strings.EqualFold(ALI_LoadBalancerAddressType_INTERNET, lbAttributeResponse.AddressType) {
		nlbInfo.Type = SPIDER_LoadBalancerType_PUBLIC
	} else {
		nlbInfo.Type = SPIDER_LoadBalancerType_PRIVATE
	}

	nlbInfo.Scope = SCOPE_REGION

	// Spider fixes the listener to one, although several are possible
	listener := irs.ListenerInfo{}
	listenerProtocolAndPortList := lbAttributeResponse.ListenerPortsAndProtocol.ListenerPortAndProtocol // nested structure
	cblogger.Debug("listenerProtocolAndPortList")
	cblogger.Debug(listenerProtocolAndPortList)
	for _, listenerProtocolAndPort := range listenerProtocolAndPortList {
		cblogger.Debug(listenerProtocolAndPort)
		listener.Protocol = listenerProtocolAndPort.ListenerProtocol
		listener.IP = lbAttributeResponse.Address
		listener.Port = strconv.Itoa(listenerProtocolAndPort.ListenerPort)
		//DNSName		string	// Optional, Auto Generated and attached
		listener.CspID = lbAttributeResponse.ResourceGroupId
		//KeyValueList []KeyValue
		break
	}
	nlbInfo.Listener = listener

	// add tags if any
	tagList := []irs.KeyValue{}

	for _, aliTag := range lbAttributeResponse.Tags.Tag {
		sTag := irs.KeyValue{}
		sTag.Key = aliTag.TagKey
		sTag.Value = aliTag.TagValue

		tagList = append(tagList, sTag)
	}
	nlbInfo.TagList = tagList

	// Detailed listener info: move into the loop if there are several listeners; the detail differs by protocol
	if strings.EqualFold(listener.Protocol, ListenerProtocol_TCP) {
		responseNlbInfo, err := NLBHandler.describeLoadBalancerTcpListenerAttribute(nlbIID, listener)
		if err != nil {
			return irs.NLBInfo{}, err
		}

		vmGroup = responseNlbInfo.VMGroup
		healthChecker = responseNlbInfo.HealthChecker
		healthChecker.KeyValueList = irs.StructToKeyValueList(responseNlbInfo)
	} else if strings.EqualFold(listener.Protocol, ListenerProtocol_UDP) {
		responseNlbInfo, err := NLBHandler.describeLoadBalancerUdpListenerAttribute(nlbIID, listener)
		if err != nil {
			return irs.NLBInfo{}, err
		}

		vmGroup = responseNlbInfo.VMGroup
		healthChecker = responseNlbInfo.HealthChecker
		healthChecker.KeyValueList = irs.StructToKeyValueList(responseNlbInfo)
	}

	vms := make([]irs.IID, 0)
	backendServerList := lbAttributeResponse.BackendServers.BackendServer
	for _, backendServer := range backendServerList {
		// Return the ECS instance ID as SystemId; NLBManager resolves NameId from meta_db.
		vms = append(vms, irs.IID{SystemId: backendServer.ServerId})
	}

	// VpcIID: obtained directly from the CLB attribute response (no VM lookup needed).
	if lbAttributeResponse.VpcId != "" {
		nlbInfo.VpcIID = irs.IID{SystemId: lbAttributeResponse.VpcId}
	}

	// VMGroup
	vmGroup.VMs = &vms
	nlbInfo.VMGroup = vmGroup

	// Health checker
	nlbInfo.HealthChecker = healthChecker

	createdTime, _ := time.Parse(
		time.RFC3339,
		lbAttributeResponse.CreateTime) // RFC3339 format, e.g. "2022-07-05T07:54:37Z"
	nlbInfo.CreatedTime = createdTime
	nlbInfo.KeyValueList = irs.StructToKeyValueList(lbAttributeResponse)
	return nlbInfo, nil
}

/*
Delete NLB
After you delete an SLB instance, the listeners and tags added to the SLB instance are deleted.
*/
func (NLBHandler *AlibabaNLBHandler) DeleteNLB(nlbIID irs.IID) (bool, error) {
	request := slb.CreateDeleteLoadBalancerRequest()

	request.LoadBalancerId = nlbIID.SystemId

	response, err := NLBHandler.Client.DeleteLoadBalancer(request)
	if err != nil {
		cblogger.Error(err.Error())
		return false, err
	}
	cblogger.Debug(response)

	// wait until the CLB is gone, so that a VSwitch or VPC delete right after this call is not
	// rejected while the CLB still holds its address in the VSwitch
	err = waitUntil("NLB "+nlbIID.SystemId+" is deleted", nlbDeleteWaitTimeout, nlbDeleteWaitInterval, func() (bool, error) {
		describeRequest := slb.CreateDescribeLoadBalancersRequest()
		describeRequest.LoadBalancerId = nlbIID.SystemId
		result, err := NLBHandler.Client.DescribeLoadBalancers(describeRequest)
		if err != nil {
			return false, err
		}
		return len(result.LoadBalancers.LoadBalancer) == 0, nil
	})
	if err != nil {
		cblogger.Error(err)
		return false, err
	}
	return true, nil
}

//------ Frontend Control

/*
Spider wants to change protocol, ip and port of a listener,
but in Alibaba the listener key is loadbalancerId + port, so no parameter can be changed.

Only the healthcheck can be modified; this version returns an error.
If needed, consider deleting and re-adding.
*/
func (NLBHandler *AlibabaNLBHandler) ChangeListener(nlbIID irs.IID, listener irs.ListenerInfo) (irs.ListenerInfo, error) {
	return irs.ListenerInfo{}, errors.New("ALIBABA_CANNOT_CHANGE_LISTENER")
}

// ------ Backend Control
func (NLBHandler *AlibabaNLBHandler) ChangeVMGroupInfo(nlbIID irs.IID, vmGroup irs.VMGroupInfo) (irs.VMGroupInfo, error) {
	return irs.VMGroupInfo{}, errors.New("ALIBABA_CANNOT_CHANGE_VMGROUP")
}

/*
Add VMs to the loadBalancer
VMs only
*/
func (NLBHandler *AlibabaNLBHandler) AddVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (irs.VMGroupInfo, error) {
	nlbReqInfo := irs.NLBInfo{}
	vmGroup := irs.VMGroupInfo{}
	vmGroup.VMs = vmIIDs

	nlbReqInfo.VMGroup = vmGroup
	returnVmGroup, err := NLBHandler.addBackendServer(nlbIID, nlbReqInfo)

	return returnVmGroup, err
}

/*
Remove VMs from the loadBalancer
VMs only
*/
func (NLBHandler *AlibabaNLBHandler) RemoveVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (bool, error) {
	nlbReqInfo := irs.NLBInfo{}
	vmGroup := irs.VMGroupInfo{}
	vmGroup.VMs = vmIIDs

	nlbReqInfo.VMGroup = vmGroup
	result, err := NLBHandler.removeBackendServer(nlbIID, nlbReqInfo)
	return result, err
}

func (NLBHandler *AlibabaNLBHandler) GetVMGroupHealthInfo(nlbIID irs.IID) (irs.HealthInfo, error) {
	returnHealthInfo := irs.HealthInfo{}
	allVMs := []irs.IID{}
	healthyVMs := []irs.IID{}
	unHealthyVMs := []irs.IID{}
	//AllVMs       *[]IID nameId, systemId
	//HealthyVMs   *[]IID
	//UnHealthyVMs *[]IID

	request := slb.CreateDescribeHealthStatusRequest()
	request.LoadBalancerId = nlbIID.SystemId

	response, err := NLBHandler.Client.DescribeHealthStatus(request)
	if err != nil {
		cblogger.Error(err.Error())
		return returnHealthInfo, err
	}
	cblogger.Debug(response)

	for _, backendServer := range response.BackendServers.BackendServer {
		if strings.EqualFold(backendServer.ServerHealthStatus, ServerHealthStatus_NORMAL) {
			healthyVMs = append(healthyVMs, irs.IID{SystemId: backendServer.ServerId})
		} else { // abnomal or unavailable
			unHealthyVMs = append(unHealthyVMs, irs.IID{SystemId: backendServer.ServerId})
		}
		allVMs = append(allVMs, irs.IID{SystemId: backendServer.ServerId})
	}

	returnHealthInfo.HealthyVMs = &healthyVMs
	returnHealthInfo.UnHealthyVMs = &unHealthyVMs
	returnHealthInfo.AllVMs = &allVMs
	printToJson(returnHealthInfo)
	return returnHealthInfo, nil
}

/*
The HealthChecker info actually lives in the listener.
So find the listener for nlbId and port,
set all info in nlbInfo (lb ID, listener protocol, port, healthchecker info) and modify the healthchecker info
*/
func (NLBHandler *AlibabaNLBHandler) ChangeHealthCheckerInfo(nlbIID irs.IID, healthChecker irs.HealthCheckerInfo) (irs.HealthCheckerInfo, error) {
	returnHealthChecker := irs.HealthCheckerInfo{}

	// get the loadbalancer
	request := slb.CreateDescribeLoadBalancerAttributeRequest()
	request.LoadBalancerId = nlbIID.SystemId

	lbAttributeResponse, err := NLBHandler.Client.DescribeLoadBalancerAttribute(request)
	if err != nil {
		cblogger.Error(err.Error())
		return returnHealthChecker, err
	}
	cblogger.Debug(lbAttributeResponse)

	// extract the listener info
	listener := irs.ListenerInfo{}
	listenerProtocolAndPortList := lbAttributeResponse.ListenerPortsAndProtocol.ListenerPortAndProtocol // nested structure
	for _, listenerProtocolAndPort := range listenerProtocolAndPortList {
		cblogger.Debug(listenerProtocolAndPort)
		listener.Protocol = listenerProtocolAndPort.ListenerProtocol
		listener.IP = lbAttributeResponse.Address
		listener.Port = strconv.Itoa(listenerProtocolAndPort.ListenerPort)
		break
	}

	// set the healthchecker info to modify
	nlbReqInfo := irs.NLBInfo{}
	nlbReqInfo.IId = nlbIID
	nlbReqInfo.Listener = listener
	nlbReqInfo.HealthChecker = healthChecker

	// modify the healthchecker info in the listener
	if strings.EqualFold(listener.Protocol, ListenerProtocol_TCP) {
		responseHealthChecker, err := NLBHandler.modifyLoadBalancerTcpHealthChecker(nlbIID, nlbReqInfo)
		if err != nil {
			return returnHealthChecker, err
		}
		returnHealthChecker = responseHealthChecker
	} else if strings.EqualFold(listener.Protocol, ListenerProtocol_UDP) {
		responseHealthChecker, err := NLBHandler.modifyLoadBalancerUdpHealthChecker(nlbIID, nlbReqInfo)
		if err != nil {
			return returnHealthChecker, err
		}
		returnHealthChecker = responseHealthChecker
	} else {
		return returnHealthChecker, errors.New("Invalid protocol " + listener.Protocol)
	}

	// healthchecker info return
	return returnHealthChecker, nil
}

//////////
/*
//A listener receives client requests and input streams and forwards them to the VM group in the backend zone.
//	One NLB has one listener, made of the listening protocol, IP and listening port.
//	The protocol can be TCP or UDP; the IP is generated and managed by the CSP or the target driver.
//	The listening port can be set in the range 1-65535.
//Note: DNS-Name mapping for the listener IP is a future consideration
//https://www.alibabacloud.com/help/en/server-load-balancer/latest/createloadbalancertcplistener

Newly created listeners are in the stopped state. After a listener is created, you must call the StartLoadBalancerListener operation to start the listener. This way, the listener can forward network traffic.

*/
func (NLBHandler *AlibabaNLBHandler) AddLoadBalancerListener(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (irs.ListenerInfo, error) {
	listener := nlbReqInfo.Listener
	healthChecker := nlbReqInfo.HealthChecker

	listenerProtocol := listener.Protocol
	healthCheckerProtocol := healthChecker.Protocol
	if listenerProtocol != healthCheckerProtocol {
		return irs.ListenerInfo{}, errors.New("ALIBABA_HEALTHCHECK_PROTOCOL_NOT_SAME_LISTENER_PROTOCOL. " + listener.Protocol + ":" + healthCheckerProtocol)
	}

	var returnListener irs.ListenerInfo
	if listener.Protocol == "TCP" {

		responseListener, err := NLBHandler.addLoadBalancerTcpListener(nlbIID, nlbReqInfo)
		if err != nil {
			return irs.ListenerInfo{}, err
		}
		returnListener = responseListener
	} else if listener.Protocol == "UDP" {
		responseListener, err := NLBHandler.addLoadBalancerUdpListener(nlbIID, nlbReqInfo)
		if err != nil {
			return irs.ListenerInfo{}, err
		}
		returnListener = responseListener
	} else {
		return irs.ListenerInfo{}, errors.New("Invalid protocol " + listener.Protocol)
	}

	// Listener start
	responseListener, err := NLBHandler.startLoadBalancerListener(nlbIID, nlbReqInfo)
	if err != nil {
		return irs.ListenerInfo{}, err
	}
	returnListener = responseListener
	return returnListener, nil
}

/*
Start a stopped listener
Callable only in the stopped state
A created listener is stopped, so it must be started.
*/
func (NLBHandler *AlibabaNLBHandler) startLoadBalancerListener(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (irs.ListenerInfo, error) {
	listener := nlbReqInfo.Listener

	listenerRequest := slb.CreateStartLoadBalancerListenerRequest()

	listenerRequest.LoadBalancerId = nlbIID.SystemId
	listenerRequest.ListenerProtocol = listener.Protocol
	listenerRequest.ListenerPort = requests.Integer(listener.Port)
	//listenerRequest.RegionId = NLBHandler.Region.Region

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "startLoadBalancerListener()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	response, err := NLBHandler.Client.StartLoadBalancerListener(listenerRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return irs.ListenerInfo{}, err
	}

	requestId := response.RequestId
	cblogger.Debug(response)
	cblogger.Debug(requestId)
	return irs.ListenerInfo{}, nil
}

/*
// Register a TCP listener for the loadbalancer

	mandatory : loadBalancerId, Bandwidth, ListenerPort, RegionID
	BackendServerport: required when adding VMs; for a vServer Group, set its VServerGroupId
*/
func (NLBHandler *AlibabaNLBHandler) addLoadBalancerTcpListener(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (irs.ListenerInfo, error) {
	listener := nlbReqInfo.Listener
	healthChecker := nlbReqInfo.HealthChecker
	vmGroup := nlbReqInfo.VMGroup

	cblogger.Debug(listener)
	listenerRequest := slb.CreateCreateLoadBalancerTCPListenerRequest()

	//// set listener area
	listenerRequest.LoadBalancerId = nlbIID.SystemId
	listenerRequest.Bandwidth = requests.NewInteger(-1) //For a pay-by-data-transfer Internet-facing Classic Load Balancer (CLB) instance, set the value to -1. This indicates that the maximum bandwidth value is unlimited.
	listenerRequest.ListenerPort = requests.Integer(listener.Port)
	listenerRequest.RegionId = NLBHandler.Region.Region // same region for now

	// The BackendServerPort or VServerGroupId is required at lease one
	listenerRequest.BackendServerPort = requests.Integer(vmGroup.Port) // 1 to 65535.	If the VServerGroupId parameter is not set, this parameter is required.

	//// set health checker area
	listenerRequest.HealthCheckType = "tcp"
	listenerRequest.HealthCheckConnectPort = requests.Integer(healthChecker.Port)
	listenerRequest.HealthyThreshold = requests.NewInteger(healthChecker.Threshold)
	listenerRequest.UnhealthyThreshold = requests.NewInteger(healthChecker.Threshold)
	listenerRequest.HealthCheckConnectTimeout = requests.NewInteger(healthChecker.Timeout)
	listenerRequest.HealthCheckInterval = requests.NewInteger(healthChecker.Interval)

	// set only the mandatory fields

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "DescribeLoadBalancers()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	cblogger.Debug(listenerRequest)
	response, err := NLBHandler.Client.CreateLoadBalancerTCPListener(listenerRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return irs.ListenerInfo{}, err
	}
	cblogger.Debug(response)
	requestId := response.RequestId
	cblogger.Debug(response)
	cblogger.Debug(requestId)
	return irs.ListenerInfo{}, nil
}

func (NLBHandler *AlibabaNLBHandler) addLoadBalancerUdpListener(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (irs.ListenerInfo, error) {
	listener := nlbReqInfo.Listener
	healthChecker := nlbReqInfo.HealthChecker
	vmGroup := nlbReqInfo.VMGroup

	listenerRequest := slb.CreateCreateLoadBalancerUDPListenerRequest()

	//// set listener area
	listenerRequest.LoadBalancerId = nlbIID.SystemId
	listenerRequest.Bandwidth = requests.NewInteger(-1) //For a pay-by-data-transfer Internet-facing Classic Load Balancer (CLB) instance, set the value to -1. This indicates that the maximum bandwidth value is unlimited.
	listenerRequest.ListenerPort = requests.Integer(listener.Port)
	listenerRequest.RegionId = NLBHandler.Region.Region                // same region for now
	listenerRequest.BackendServerPort = requests.Integer(vmGroup.Port) // 1 to 65535.	If the VServerGroupId parameter is not set, this parameter is required.

	//listenerRequest.Scheduler = "wrr"

	listenerRequest.HealthCheckType = "udp"
	listenerRequest.HealthCheckConnectPort = requests.Integer(healthChecker.Port)          // 1 to 65535. If this parameter is not set, the port specified by BackendServerPort is used for health checks.
	listenerRequest.HealthyThreshold = requests.NewInteger(healthChecker.Threshold)        // 2 to 10.
	listenerRequest.UnhealthyThreshold = requests.NewInteger(healthChecker.Threshold)      // 2 to 10.
	listenerRequest.HealthCheckConnectTimeout = requests.NewInteger(healthChecker.Timeout) // 1 to 300.
	listenerRequest.HealthCheckInterval = requests.NewInteger(healthChecker.Interval)      // 1 to 50

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "AddLoadBalancerUdpListener()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	response, err := NLBHandler.Client.CreateLoadBalancerUDPListener(listenerRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return irs.ListenerInfo{}, err
	}

	requestId := response.RequestId
	cblogger.Debug(response)
	cblogger.Debug(requestId)
	return irs.ListenerInfo{}, nil
}

/*
// Modify a listener

		: Protocol and Port cannot be modified, and IP is not set.
		So an Alibaba listener cannot be modified in cb-spider at present.

	    Protocol     string
	    IP           string
	    Port         string
	    DNSName      string
	    CspID        string
	    KeyValueList []KeyValue

		ps: a string converts to Integer with requests.Integer, an int with requests.NewInteger
*/
func (NLBHandler *AlibabaNLBHandler) modifyLoadBalancerTcpListener(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (irs.ListenerInfo, error) {
	listener := nlbReqInfo.Listener
	cblogger.Debug(listener)
	listenerRequest := slb.CreateSetLoadBalancerTCPListenerAttributeRequest()
	listenerRequest.LoadBalancerId = nlbIID.SystemId
	listenerRequest.Bandwidth = requests.NewInteger(-1) //For a pay-by-data-transfer Internet-facing Classic Load Balancer (CLB) instance, set the value to -1. This indicates that the maximum bandwidth value is unlimited.
	listenerRequest.ListenerPort = requests.Integer(listener.Port)
	listenerRequest.RegionId = NLBHandler.Region.Region // same region for now

	// set only the mandatory fields

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "DescribeLoadBalancers()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	cblogger.Debug(listenerRequest)
	response, err := NLBHandler.Client.SetLoadBalancerTCPListenerAttribute(listenerRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return irs.ListenerInfo{}, err
	}
	cblogger.Debug(response)
	requestId := response.RequestId
	cblogger.Debug(response)
	cblogger.Debug(requestId)
	return irs.ListenerInfo{}, nil
}

/*
//modifyLoadBalancerUdpListener

	Same as the TCP Listener except the request object and function names
	Kept separate because other listeners such as HTTP may be added.
*/
func (NLBHandler *AlibabaNLBHandler) modifyLoadBalancerUdpListener(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (irs.ListenerInfo, error) {
	listener := nlbReqInfo.Listener
	cblogger.Debug(listener)
	listenerRequest := slb.CreateSetLoadBalancerUDPListenerAttributeRequest()
	listenerRequest.LoadBalancerId = nlbIID.SystemId
	listenerRequest.Bandwidth = requests.NewInteger(-1) //For a pay-by-data-transfer Internet-facing Classic Load Balancer (CLB) instance, set the value to -1. This indicates that the maximum bandwidth value is unlimited.
	listenerRequest.ListenerPort = requests.Integer(listener.Port)
	listenerRequest.RegionId = NLBHandler.Region.Region // same region for now

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "DescribeLoadBalancers()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	cblogger.Debug(listenerRequest)
	response, err := NLBHandler.Client.SetLoadBalancerUDPListenerAttribute(listenerRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return irs.ListenerInfo{}, err
	}
	cblogger.Debug(response)
	requestId := response.RequestId
	cblogger.Debug(response)
	cblogger.Debug(requestId)
	return irs.ListenerInfo{}, nil
}

// Attempts for the calls retried by CreateNLB, and the base wait between attempts.
// The wait grows with each attempt: interval, 2*interval, ...
var (
	nlbCreateGetAttempts      = 3
	nlbRollbackDeleteAttempts = 3
	nlbRetryInterval          = 3 * time.Second
)

// retryNLBCall calls fn until it succeeds or attempts calls have failed,
// and returns the last error.
func retryNLBCall(attempts int, what string, fn func() error) error {
	var err error
	for i := 1; i <= attempts; i++ {
		if err = fn(); err == nil {
			return nil
		}
		if i < attempts {
			cblogger.Warnf("%s failed (attempt %d/%d), retrying: %v", what, i, attempts, err)
			time.Sleep(time.Duration(i) * nlbRetryInterval)
		}
	}
	return err
}

/*
	Currently the Default ServerGroup is used; VMGroup is not used.
	// CreateVServerGroup

Examples:

	ECS instance: [{ "ServerId": "i-xxxxxxxxx", "Weight": "100", "Type": "ecs", "Port": "80", "Description": "test-112" }].
	ENI: [{ "ServerId": "eni-xxxxxxxxx", "Weight": "100", "Type": "eni", "ServerIp": "192.168.**.**", "Port":"80","Description":"test-112" }]
	ENI with multiple IP addresses: [{ "ServerId": "eni-xxxxxxxxx", "Weight": "100", "Type": "eni", "ServerIp": "192.168.**.**", "Port":"80","Description":"test-112" },{ "ServerId": "eni-xxxxxxxxx", "Weight": "100", "Type": "eni", "ServerIp": "172.166.**.**", "Port":"80","Description":"test-113" }]

You can add at most 20 backend servers to a CLB instance in each request.
*/
func (NLBHandler *AlibabaNLBHandler) addVMGroupInfo(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (irs.VMGroupInfo, error) {
	vmGroup := nlbReqInfo.VMGroup

	vmGroupRequest := slb.CreateCreateVServerGroupRequest()
	vmGroupRequest.LoadBalancerId = nlbIID.SystemId
	vmGroupRequest.VServerGroupName = nlbIID.NameId // the same name as the LB is fine

	vmHandler := AlibabaVMHandler{
		Client:    NLBHandler.VMClient,
		VpcClient: NLBHandler.VpcClient,
		Region:    NLBHandler.Region,
	}

	maxVmCount := 20
	vmCount := len(*vmGroup.VMs)
	if maxVmCount < vmCount {
		return irs.VMGroupInfo{}, errors.New("You can add at most 20 backend servers to a CLB instance in each request " + strconv.Itoa(vmCount))
	}

	remainingWeight := 100 // total weight
	weight := 100 / vmCount

	var vms []string
	for vmIndex, vmIId := range *vmGroup.VMs {

		backendServer := AlibabaNLBBackendServer{}
		backendServer.ServerId = vmIId.SystemId
		// look up the vm and set the backendServer info
		vmInfo, _ := vmHandler.GetVM(nlbIID)
		// IP
		backendServer.ServerIp = vmInfo.PublicIP

		// Port
		backendServer.Port, _ = strconv.Atoi(vmGroup.Port)

		// Weight
		if vmIndex == vmCount-1 {
			backendServer.Weight = remainingWeight
		} else {
			backendServer.Weight = weight
			remainingWeight -= weight
		}

		// type( ecs : elastic compute service instance / eni : elastic network interface )
		backendServer.Type = "ecs"
		backendServerJson, err := json.Marshal(backendServer)
		if err != nil {
			return irs.VMGroupInfo{}, err
		}
		vms = append(vms, string(backendServerJson))
	}
	vmGroupRequest.VServerGroupName = "[" + strings.Join(vms, ",") + "]" //
	// The value of this parameter must be a STRING list in the JSON format. You can specify up to 20 elements in each request.
	//vmGroupRequest.BackendServers

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "AddLoadBalancerUdpListener()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	response, err := NLBHandler.Client.CreateVServerGroup(vmGroupRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return irs.VMGroupInfo{}, err
	}

	requestId := response.RequestId
	cblogger.Debug(response)
	cblogger.Debug(requestId)

	vmGroup.CspID = response.VServerGroupId
	return vmGroup, nil
}

/*
// Add instances only, using the Default ServerGroup without a Vserver Group
Examples:

	ECS instance: [{ "ServerId": "i-xxxxxxxxx", "Weight": "100", "Type": "ecs", "Port":"80","Description":"test-112" }]
	ENI: [{ "ServerId": "eni-xxxxxxxxx", "Weight": "100", "Type": "eni", "ServerIp": "192.168.**.**", "Port":"80","Description":"test-112" }]
	ENI with multiple IP addresses: [{ "ServerId": "eni-xxxxxxxxx", "Weight": "100", "Type": "eni", "ServerIp": "192.168.**.**", "Port":"80","Description":"test-113" },{ "ServerId": "eni-xxxxxxxxx", "Weight": "100", "Type": "eni", "ServerIp": "172.166.**.**", "Port":"80","Description":"test-113" }]
	Elastic container instance: [{ "ServerId": "eci-xxxxxxxxx", "Weight": "100", "Type": "eci", "ServerIp": "192.168.**.**", "Port":"80","Description":"test-114" }]
*/
func (NLBHandler *AlibabaNLBHandler) addBackendServer(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (irs.VMGroupInfo, error) {
	vmGroup := nlbReqInfo.VMGroup

	// If no VMs provided, return empty VMGroupInfo
	if vmGroup.VMs == nil || len(*vmGroup.VMs) == 0 {
		emptyVMs := make([]irs.IID, 0)
		returnVmGroup := irs.VMGroupInfo{
			Protocol: vmGroup.Protocol,
			Port:     vmGroup.Port,
			VMs:      &emptyVMs,
		}
		return returnVmGroup, nil
	}

	backendServersRequest := slb.CreateAddBackendServersRequest()
	backendServersRequest.LoadBalancerId = nlbIID.SystemId

	maxVmCount := 20
	vmCount := len(*vmGroup.VMs)
	if maxVmCount < vmCount {
		return irs.VMGroupInfo{}, errors.New("You can add at most 20 backend servers to a CLB instance in each request " + strconv.Itoa(vmCount))
	}

	remainingWeight := 100 // total weight
	weight := 100 / vmCount

	var vms []string
	var returnVms []irs.IID
	for vmIndex, vmIId := range *vmGroup.VMs {

		backendServer := AlibabaNLBBackendServer{ServerId: vmIId.SystemId}

		// Weight
		if vmIndex == vmCount-1 {
			backendServer.Weight = remainingWeight
		} else {
			backendServer.Weight = weight
			remainingWeight -= weight
		}

		// Type: ecs (elastic compute service instance)
		// ServerIp and Port are optional for ecs-type CLB backends and are omitted
		// to avoid validation errors (empty/zero values rejected by the Alibaba API).
		backendServer.Type = "ecs"

		backendServerJson, err := json.Marshal(backendServer)
		if err != nil {
			return irs.VMGroupInfo{}, err
		}
		vms = append(vms, string(backendServerJson))

		// refresh the vmGroup info
		returnVms = append(returnVms, vmIId)
	}
	backendServersRequest.BackendServers = "[" + strings.Join(vms, ",") + "]"
	cblogger.Debug("backendServersRequest---")
	cblogger.Debug(backendServersRequest)
	// The value of this parameter must be a STRING list in the JSON format. You can specify up to 20 elements in each request.
	//vmGroupRequest.BackendServers

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "addBackendServer()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	response, err := NLBHandler.Client.AddBackendServers(backendServersRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return irs.VMGroupInfo{}, err
	}

	requestId := response.RequestId
	cblogger.Debug(response)
	cblogger.Debug(requestId)

	vmGroup.VMs = &returnVms
	printToJson(vmGroup)
	return vmGroup, nil
}

/*
		ex) only ecs is used at present
	    Remove an ECS instance: [{"ServerId":"i-bp1fq61enf4loa5i****", "Type": "ecs","Weight":"100"}]
	    Remove an ENI: [{"ServerId":"eni-2ze1sdp5****","Type": "eni","Weight":"100"}]
*/
func (NLBHandler *AlibabaNLBHandler) removeBackendServer(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (bool, error) {
	vmGroup := nlbReqInfo.VMGroup

	backendServersRequest := slb.CreateRemoveBackendServersRequest()
	backendServersRequest.LoadBalancerId = nlbIID.SystemId

	var vms []string
	for _, vmIId := range *vmGroup.VMs {
		backendServer := AlibabaNLBBackendServer{ServerId: vmIId.SystemId}

		// type( ecs : elastic compute service instance / eni : elastic network interface / eci : elastic container instance )
		backendServer.Type = "ecs" // fixed to ecs for now

		backendServerJson, err := json.Marshal(backendServer)
		if err != nil {
			return false, err
		}
		vms = append(vms, string(backendServerJson))

	}
	backendServersRequest.BackendServers = "[" + strings.Join(vms, ",") + "]"

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "addBackendServer()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	response, err := NLBHandler.Client.RemoveBackendServers(backendServersRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return false, err
	}

	//LoadBalancerId string                               `json:"LoadBalancerId" xml:"LoadBalancerId"`
	//RequestId      string                               `json:"RequestId" xml:"RequestId"`
	//BackendServers BackendServersInRemoveBackendServers `json:"BackendServers" xml:"BackendServers"
	printToJson(response)
	return true, nil
}

/*
Actually a listener modification, but only the healthchecker part changes, hence modify health checker.
TCP can change the protocol (http or tcp); UDP cannot change the protocol.
*/
func (NLBHandler *AlibabaNLBHandler) modifyLoadBalancerTcpHealthChecker(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (irs.HealthCheckerInfo, error) {
	listener := nlbReqInfo.Listener
	healthChecker := nlbReqInfo.HealthChecker
	cblogger.Debug(listener)
	listenerRequest := slb.CreateSetLoadBalancerTCPListenerAttributeRequest()

	// required key
	listenerRequest.LoadBalancerId = nlbIID.SystemId
	listenerRequest.ListenerPort = requests.Integer(listener.Port)

	// set only the healthchecker values
	if !strings.EqualFold(healthChecker.Protocol, "") { // healthchecker protocol can be changed
		if strings.EqualFold(healthChecker.Protocol, "tcp") || strings.EqualFold(healthChecker.Protocol, "http") {
			listenerRequest.HealthCheckType = healthChecker.Protocol
		} else {
			return irs.HealthCheckerInfo{}, errors.New("The appropriate value for the healthcheck protocol is tcp and http ")
		}
	}
	if !strings.EqualFold(healthChecker.Port, "") { // healthchecker port can be changed
		listenerRequest.HealthCheckConnectPort = requests.Integer(healthChecker.Port)
	}
	if healthChecker.Threshold >= 2 && healthChecker.Threshold <= 10 {
		listenerRequest.HealthyThreshold = requests.NewInteger(healthChecker.Threshold)
		listenerRequest.UnhealthyThreshold = requests.NewInteger(healthChecker.Threshold)
	} else {
		return irs.HealthCheckerInfo{}, errors.New("The appropriate value for the threshold is 2 to 10")
	}
	if healthChecker.Timeout >= 1 && healthChecker.Timeout <= 300 {
		listenerRequest.HealthCheckConnectTimeout = requests.NewInteger(healthChecker.Timeout)
	} else {
		return irs.HealthCheckerInfo{}, errors.New("The appropriate value for the timeout is 1 to 300")
	}
	if healthChecker.Interval >= 1 && healthChecker.Interval <= 50 {
		listenerRequest.HealthCheckInterval = requests.NewInteger(healthChecker.Interval)
	} else {
		return irs.HealthCheckerInfo{}, errors.New("The appropriate value for the interval is 1 to 50")
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "SetLoadBalancerTCPListenerAttribute()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	printToJson(listenerRequest)
	response, err := NLBHandler.Client.SetLoadBalancerTCPListenerAttribute(listenerRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return irs.HealthCheckerInfo{}, err
	}
	cblogger.Debug(response)
	requestId := response.RequestId
	cblogger.Debug(response)
	cblogger.Debug(requestId)

	responseNlbInfo, err := NLBHandler.describeLoadBalancerTcpListenerAttribute(nlbIID, listener)
	if err != nil {
		return irs.HealthCheckerInfo{}, err
	}
	return responseNlbInfo.HealthChecker, nil
}

/*
Actually a listener modification, but only the healthchecker part changes, hence modify health checker.
UDP cannot change the protocol; only the port.
*/
func (NLBHandler *AlibabaNLBHandler) modifyLoadBalancerUdpHealthChecker(nlbIID irs.IID, nlbReqInfo irs.NLBInfo) (irs.HealthCheckerInfo, error) {
	listener := nlbReqInfo.Listener
	healthChecker := nlbReqInfo.HealthChecker
	cblogger.Debug(listener)
	listenerRequest := slb.CreateSetLoadBalancerUDPListenerAttributeRequest()

	// required key
	listenerRequest.LoadBalancerId = nlbIID.SystemId
	listenerRequest.ListenerPort = requests.Integer(listener.Port)

	// set only the healthchecker values
	if !strings.EqualFold(healthChecker.Port, "") { // healthchecker port can be changed
		listenerRequest.HealthCheckConnectPort = requests.Integer(healthChecker.Port)
	}
	if healthChecker.Threshold >= 2 && healthChecker.Threshold <= 10 {
		listenerRequest.HealthyThreshold = requests.NewInteger(healthChecker.Threshold)
		listenerRequest.UnhealthyThreshold = requests.NewInteger(healthChecker.Threshold)
	} else {
		return irs.HealthCheckerInfo{}, errors.New("The appropriate value for the threshold is 2 to 10")
	}
	if healthChecker.Timeout >= 1 && healthChecker.Timeout <= 300 {
		listenerRequest.HealthCheckConnectTimeout = requests.NewInteger(healthChecker.Timeout)
	} else {
		return irs.HealthCheckerInfo{}, errors.New("The appropriate value for the timeout is 1 to 300")
	}
	if healthChecker.Interval >= 1 && healthChecker.Interval <= 50 {
		listenerRequest.HealthCheckInterval = requests.NewInteger(healthChecker.Interval)
	} else {
		return irs.HealthCheckerInfo{}, errors.New("The appropriate value for the interval is 1 to 50")
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "List()",
		CloudOSAPI:   "SetLoadBalancerUDPListenerAttribute()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	printToJson(listenerRequest)
	response, err := NLBHandler.Client.SetLoadBalancerUDPListenerAttribute(listenerRequest)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		return irs.HealthCheckerInfo{}, err
	}
	cblogger.Debug(response)
	requestId := response.RequestId
	cblogger.Debug(response)
	cblogger.Debug(requestId)

	responseNlbInfo, err := NLBHandler.describeLoadBalancerUdpListenerAttribute(nlbIID, listener)
	if err != nil {
		return irs.HealthCheckerInfo{}, err
	}
	return responseNlbInfo.HealthChecker, nil
}

/*
Get the TCP listener and set it into the CB-Spider object
The caller extracts the values it needs
*/
func (NLBHandler *AlibabaNLBHandler) describeLoadBalancerTcpListenerAttribute(nlbIID irs.IID, listener irs.ListenerInfo) (irs.NLBInfo, error) {
	nlbInfo := irs.NLBInfo{}
	vmGroup := irs.VMGroupInfo{}
	healthChecker := irs.HealthCheckerInfo{}

	// query
	listenerAttributeRequest := slb.CreateDescribeLoadBalancerTCPListenerAttributeRequest()
	listenerAttributeRequest.LoadBalancerId = nlbIID.SystemId
	listenerAttributeRequest.ListenerPort = requests.Integer(listener.Port)
	printToJson(listener)
	printToJson(listenerAttributeRequest)
	listenerAttributeResponse, err := NLBHandler.Client.DescribeLoadBalancerTCPListenerAttribute(listenerAttributeRequest)
	if err != nil {
		cblogger.Error(err.Error())
		return irs.NLBInfo{}, err
	}

	// the backend info lives here, so set it first
	vmGroup.Protocol = listener.Protocol
	vmGroup.Port = strconv.Itoa(listenerAttributeResponse.BackendServerPort)

	// the health checker info lives here, so set it
	healthChecker.Protocol = listener.Protocol
	healthChecker.Port = strconv.Itoa(listenerAttributeResponse.HealthCheckConnectPort)
	healthChecker.Threshold = listenerAttributeResponse.HealthyThreshold
	healthChecker.Timeout = listenerAttributeResponse.HealthCheckConnectTimeout
	healthChecker.Interval = listenerAttributeResponse.HealthCheckInterval

	nlbInfo.IId = nlbIID
	nlbInfo.VMGroup = vmGroup
	nlbInfo.HealthChecker = healthChecker
	nlbInfo.KeyValueList = irs.StructToKeyValueList(listenerAttributeResponse)
	return nlbInfo, nil
}

/*
Get the UDP listener and set it into the CB-Spider object
The caller extracts the values it needs
*/
func (NLBHandler *AlibabaNLBHandler) describeLoadBalancerUdpListenerAttribute(nlbIID irs.IID, listener irs.ListenerInfo) (irs.NLBInfo, error) {
	nlbInfo := irs.NLBInfo{}
	vmGroup := irs.VMGroupInfo{}
	healthChecker := irs.HealthCheckerInfo{}

	// query
	listenerAttributeRequest := slb.CreateDescribeLoadBalancerUDPListenerAttributeRequest()
	listenerAttributeRequest.LoadBalancerId = nlbIID.SystemId
	listenerAttributeRequest.ListenerPort = requests.Integer(listener.Port)
	printToJson(listener)
	printToJson(listenerAttributeRequest)
	listenerAttributeResponse, err := NLBHandler.Client.DescribeLoadBalancerUDPListenerAttribute(listenerAttributeRequest)
	if err != nil {
		cblogger.Error(err.Error())
		return irs.NLBInfo{}, err
	}

	// the backend info lives here, so set it first
	vmGroup.Protocol = listener.Protocol
	vmGroup.Port = strconv.Itoa(listenerAttributeResponse.BackendServerPort)

	// the health checker info lives here, so set it
	healthChecker.Protocol = listener.Protocol
	healthChecker.Port = strconv.Itoa(listenerAttributeResponse.HealthCheckConnectPort)
	healthChecker.Threshold = listenerAttributeResponse.HealthyThreshold
	healthChecker.Timeout = listenerAttributeResponse.HealthCheckConnectTimeout
	healthChecker.Interval = listenerAttributeResponse.HealthCheckInterval

	nlbInfo.IId = nlbIID
	nlbInfo.VMGroup = vmGroup
	nlbInfo.HealthChecker = healthChecker
	return nlbInfo, nil
}

/*
Validation check on LB creation

udplistener : You cannot specify ports 250, 4789, or 4790 for UDP listeners. They are system reserved ports.
*/
func (NLBHandler *AlibabaNLBHandler) validateCreateNLB(nlbReqInfo irs.NLBInfo) error {
	// lb

	// listener
	listener := nlbReqInfo.Listener

	// listener port : 1 to 65535
	portVal, err := strconv.Atoi(listener.Port)
	if err != nil {
		return errors.New("The appropriate value for the listener port is 1 to 65535. " + listener.Port)
	}
	if portVal < 1 || portVal > 66535 {
		return errors.New("The appropriate value for the listener port is 1 to 65535. " + listener.Port)
	}

	// vm
	vmGroup := nlbReqInfo.VMGroup
	maxVmCount := 20
	if vmGroup.VMs != nil {
		vmCount := len(*vmGroup.VMs)
		if maxVmCount < vmCount {
			return errors.New("You can add at most 20 backend servers to a CLB instance in each request " + strconv.Itoa(vmCount))
		}
	}

	// health check
	healthChecker := nlbReqInfo.HealthChecker
	if healthChecker.Threshold >= 2 && healthChecker.Threshold <= 10 {
	} else {
		return errors.New("The appropriate value for the threshold is 2 to 10")
	}
	if healthChecker.Timeout >= 1 && healthChecker.Timeout <= 300 {
	} else {
		return errors.New("The appropriate value for the timeout is 1 to 300")
	}
	if healthChecker.Interval >= 1 && healthChecker.Interval <= 50 {
	} else {
		return errors.New("The appropriate value for the interval is 1 to 50")
	}

	return nil
}

func (NLBHandler *AlibabaNLBHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID

	request := slb.CreateDescribeLoadBalancersRequest()
	request.PageNumber = requests.NewInteger(1)
	request.PageSize = requests.NewInteger(50)
	request.RegionId = NLBHandler.Region.Region

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "ListIID()",
		CloudOSAPI:   "DescribeLoadBalancers()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	var totalCount = 0
	curPage := 1
	for {
		result, err := NLBHandler.Client.DescribeLoadBalancers(request)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			return iidList, err
		}

		cblogger.Info("result count ", result.TotalCount)
		cblogger.Info(result)

		for _, curLB := range result.LoadBalancers.LoadBalancer {
			cblogger.Debugf("[%s] NLB information retrieval", curLB.LoadBalancerId)
			iid := irs.IID{SystemId: curLB.LoadBalancerId}
			iidList = append(iidList, &iid)
		}

		totalCount = len(iidList)
		cblogger.Debugf("Total number of nlb across CSP: [%d] - Current page: [%d] - Accumulated result count: [%d]", result.TotalCount, curPage, totalCount)
		if totalCount >= result.TotalCount {
			break
		}
		curPage++
		request.PageNumber = requests.NewInteger(curPage)
	}
	cblogger.Debug(iidList)
	return iidList, nil
}

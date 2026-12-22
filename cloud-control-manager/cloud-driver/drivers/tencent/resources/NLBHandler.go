package resources

import (
	"errors"
	"fmt"
	"strconv"

	"strings"

	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	//"github.com/davecgh/go-spew/spew"

	clb "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/clb/v20180317"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	tencentvpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

type TencentNLBHandler struct {
	Region    idrv.RegionInfo
	Client    *clb.Client
	VpcClient *tencentvpc.Client
}

const (
	//
	LoadBalancerSet_Status_Creating uint64 = 0
	LoadBalancerSet_Status_Running  uint64 = 1

	Tencent_LoadBalancerType_Open     string = "OPEN" // to Spider "PUBLIC
	Tencent_LoadBalancerType_INTERNAL string = "INTERNAL"
	Spider_LoadBalancerType_PUBLIC    string = "PUBLIC" // to Tencent "OPEN"
	Spider_LoadBalancerType_INTERNAL  string = "INTERNAL"

	// Request Status : Succeeded, Failed, Progress
	Request_Status_Succeeded int64 = 0
	Request_Status_Failed    int64 = 1
	Request_Status_Progress  int64 = 2

	// Request Status : Running, Done
	Request_Status_Running string = "Running"
	Request_Status_Done    string = "Done"

	Protocol_TCP string = "TCP"
	Protocol_UDP string = "UDP"
)

/*
CreateNLB creates an NLB.
vpc required
*/
func (NLBHandler *TencentNLBHandler) CreateNLB(nlbReqInfo irs.NLBInfo) (irs.NLBInfo, error) {
	////// validation check area //////
	// Check for a duplicate NLB name
	existName, errExist := NLBHandler.nlbExist(nlbReqInfo.IId.NameId)
	if errExist != nil {
		cblogger.Error(errExist)
		return irs.NLBInfo{}, errExist
	}
	if existName {
		return irs.NLBInfo{}, errors.New("A NLB with the name " + nlbReqInfo.IId.NameId + " already exists.")
	}

	healthCheckerProtocol := nlbReqInfo.HealthChecker.Protocol
	healthCheckerTimeOut := int64(nlbReqInfo.HealthChecker.Timeout)
	healthCheckerInterval := int64(nlbReqInfo.HealthChecker.Interval)
	healthCheckerThreshold := int64(nlbReqInfo.HealthChecker.Threshold)
	if healthCheckerTimeOut > 0 && healthCheckerInterval > 0 && healthCheckerTimeOut > healthCheckerInterval {
		return irs.NLBInfo{}, errors.New("HealthCheck.IntervalTime should not be less than HealthCheck.TimeOut")
	}

	listenerProtocol := nlbReqInfo.Listener.Protocol
	listenerPort, portErr := strconv.ParseInt(nlbReqInfo.Listener.Port, 10, 64)
	if portErr != nil {
		return irs.NLBInfo{}, portErr
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: nlbReqInfo.IId.NameId,
		CloudOSAPI:   "CreateLoadBalancer()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	nlbResult := irs.NLBInfo{}

	// Build the NLB request
	nlbRequest := clb.NewCreateLoadBalancerRequest()

	nlbRequest.LoadBalancerName = common.StringPtr(nlbReqInfo.IId.NameId)

	if strings.EqualFold(nlbReqInfo.Type, "") || strings.EqualFold(nlbReqInfo.Type, Spider_LoadBalancerType_PUBLIC) {
		nlbRequest.LoadBalancerType = common.StringPtr(Tencent_LoadBalancerType_Open)
	} else {
		nlbRequest.LoadBalancerType = common.StringPtr(Tencent_LoadBalancerType_INTERNAL)
	}

	// Both PUBLIC and INTERNAL NLB can be created within VPC
	nlbRequest.VpcId = common.StringPtr(nlbReqInfo.VpcIID.SystemId)

	var tags []*clb.TagInfo
	for _, inputTag := range nlbReqInfo.TagList {
		tags = append(tags, &clb.TagInfo{
			TagKey:   common.StringPtr(inputTag.Key),
			TagValue: common.StringPtr(inputTag.Value),
		})
	}
	nlbRequest.Tags = tags

	nlbResponse, nlbErr := NLBHandler.Client.CreateLoadBalancer(nlbRequest)
	if nlbErr != nil {
		return irs.NLBInfo{}, nlbErr
	}

	cblogger.Debug(nlbResponse.ToJsonString())
	newNLBId := *nlbResponse.Response.LoadBalancerIds[0]
	cblogger.Debug(newNLBId)

	// Wait until the NLB is running
	curStatus, statusErr := NLBHandler.WaitForRun(irs.IID{SystemId: newNLBId})
	if statusErr != nil {
		return irs.NLBInfo{}, statusErr
	}

	// Create the listener (listener + health checker)
	if curStatus == Request_Status_Running {

		listenerRequest := clb.NewCreateListenerRequest()

		listenerRequest.HealthCheck = &clb.HealthCheck{}
		listenerRequest.LoadBalancerId = common.StringPtr(newNLBId)
		listenerRequest.Ports = common.Int64Ptrs([]int64{listenerPort})
		listenerRequest.Protocol = common.StringPtr(listenerProtocol)
		listenerRequest.ListenerNames = common.StringPtrs([]string{nlbReqInfo.IId.NameId})

		// set the health checker port only when given
		if !strings.EqualFold(nlbReqInfo.HealthChecker.Port, "") {
			healthPort, healthErr := strconv.ParseInt(nlbReqInfo.HealthChecker.Port, 10, 64)
			if healthErr != nil {
				return irs.NLBInfo{}, healthErr
			}
			listenerRequest.HealthCheck.CheckPort = common.Int64Ptr(healthPort)
		}

		if healthCheckerTimeOut > 0 {
			listenerRequest.HealthCheck.TimeOut = common.Int64Ptr(healthCheckerTimeOut)
		}
		if healthCheckerInterval > 0 {
			listenerRequest.HealthCheck.IntervalTime = common.Int64Ptr(healthCheckerInterval)
		}
		if healthCheckerThreshold > 0 {
			listenerRequest.HealthCheck.HealthNum = common.Int64Ptr(healthCheckerThreshold)
		}
		if !strings.EqualFold(nlbReqInfo.HealthChecker.Protocol, "") {
			listenerRequest.HealthCheck.CheckType = common.StringPtr(nlbReqInfo.HealthChecker.Protocol)
		}

		// for a UDP listener, the health checker CheckType and ContextType are fixed
		if strings.EqualFold(listenerProtocol, "UDP") {
			listenerRequest.HealthCheck.CheckType = common.StringPtr("CUSTOM")
			listenerRequest.HealthCheck.ContextType = common.StringPtr("TEXT")
		}

		// set the domain when the health checker protocol is HTTP
		if strings.EqualFold(healthCheckerProtocol, "HTTP") {
			listenerRequest.HealthCheck.HttpCheckDomain = common.StringPtr("")
		}

		listenerResponse, listenerErr := NLBHandler.Client.CreateListener(listenerRequest)
		if listenerErr != nil {
			cblogger.Errorf("NLB CreateListner err: %s", listenerErr.Error())
			cblogger.Errorf("delete abnormal nlb")
			_, err := NLBHandler.DeleteNLB(irs.IID{SystemId: newNLBId})
			if err != nil {
				return irs.NLBInfo{}, err
			}
			return irs.NLBInfo{}, listenerErr
		}

		cblogger.Info("%s", listenerResponse.ToJsonString())

		newListenerId := *listenerResponse.Response.ListenerIds[0]

		// Wait until the listener is created
		listStatus, listStatErr := NLBHandler.WaitForDone(*listenerResponse.Response.RequestId)
		if listStatErr != nil {
			return irs.NLBInfo{}, listStatErr
		}

		// Attach the VMs
		if listStatus == Request_Status_Done {
			// If no VMs provided, skip registration and return NLB info
			if nlbReqInfo.VMGroup.VMs == nil || len(*nlbReqInfo.VMGroup.VMs) == 0 {
				nlbInfo, nlbInfoErr := NLBHandler.GetNLB(irs.IID{SystemId: newNLBId})
				if nlbInfoErr != nil {
					return irs.NLBInfo{}, nlbInfoErr
				}
				nlbResult = nlbInfo
			} else {
				backendPort, backendErr := strconv.ParseInt(nlbReqInfo.VMGroup.Port, 10, 64)
				if backendErr != nil {
					return irs.NLBInfo{}, backendErr
				}

				targetRequest := clb.NewRegisterTargetsRequest()

				targetRequest.LoadBalancerId = common.StringPtr(newNLBId)
				targetRequest.ListenerId = common.StringPtr(newListenerId)
				targetRequest.Targets = []*clb.Target{}
				for _, target := range *nlbReqInfo.VMGroup.VMs {
					targetRequest.Targets = append(targetRequest.Targets, &clb.Target{
						InstanceId: common.StringPtr(target.SystemId),
						Port:       common.Int64Ptr(backendPort),
					})
				}

				cblogger.Debug(targetRequest.ToJsonString())

				targetResponse, targetErr := NLBHandler.Client.RegisterTargets(targetRequest)
				if targetErr != nil {
					cblogger.Errorf("NLB RegisterTargets err: %s", listenerErr.Error())
					cblogger.Errorf("delete abnormal nlb")
					_, err := NLBHandler.DeleteNLB(irs.IID{SystemId: newNLBId})
					if err != nil {
						return irs.NLBInfo{}, err
					}
					return irs.NLBInfo{}, targetErr
				}
				cblogger.Info("%s", targetResponse.ToJsonString())

				// Wait until the VMs are attached
				targetStatus, targetStatErr := NLBHandler.WaitForDone(*targetResponse.Response.RequestId)
				if targetStatErr != nil {
					return irs.NLBInfo{}, targetStatErr
				}

				if targetStatus == Request_Status_Done {

					nlbInfo, nlbInfoErr := NLBHandler.GetNLB(irs.IID{SystemId: newNLBId})
					if nlbInfoErr != nil {
						return irs.NLBInfo{}, nlbInfoErr
					}

					nlbResult = nlbInfo
				}
			}
		}
	}

	callogger.Info(call.String(callLogInfo))

	cblogger.Info("%s", nlbResponse.ToJsonString())

	return nlbResult, nil
}

/*
ListNLB lists all NLBs (TCP/UDP).
*/
func (NLBHandler *TencentNLBHandler) ListNLB() ([]*irs.NLBInfo, error) {
	cblogger.Info("Start")

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "ListNLB",
		CloudOSAPI:   "DescribeLoadBalancers()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	var loadBalancerSet []*clb.LoadBalancer
	var offset int64 = 0
	limit := int64(100)

	callLogStart := call.Start()
	for {
		request := clb.NewDescribeLoadBalancersRequest()
		request.Offset = &offset
		request.Limit = &limit

		response, err := NLBHandler.Client.DescribeLoadBalancers(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))
			cblogger.Error(err)
			return nil, err
		}
		cblogger.Debug(response.ToJsonString())

		loadBalancerSet = append(loadBalancerSet, response.Response.LoadBalancerSet...)
		if response.Response.TotalCount == nil || uint64(len(loadBalancerSet)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Debug(call.String(callLogInfo))

	cblogger.Debug("NLB count : ", len(loadBalancerSet))

	var nlbInfoList []*irs.NLBInfo
	for _, curNLB := range loadBalancerSet {
		cblogger.Debugf("[%s] NLB information retrieval - [%s]", *curNLB.LoadBalancerId, *curNLB.LoadBalancerName)
		var (
			nlbInfo irs.NLBInfo
			nlbErr  error
		)
		func() {
			// Guard against panics caused by partial or terminating NLB state on CSP.
			defer func() {
				if r := recover(); r != nil {
					nlbErr = fmt.Errorf("recovered panic while reading the NLB: %v", r)
				}
			}()
			nlbInfo, nlbErr = NLBHandler.nlbInfoFromLoadBalancer(curNLB)
		}()

		if nlbErr != nil && (isTencentNotFoundError(nlbErr) || errors.Is(nlbErr, errTencentNLBGone)) &&
			NLBHandler.isNLBGone(derefString(curNLB.LoadBalancerId)) {
			// The NLB was deleted after DescribeLoadBalancers (e.g. InvalidParameter.LBIdNotFound): leave it out.
			// A not-found of a sub-resource (target, listener) keeps the NLB.
			cblogger.Infof("NLB [%s] is gone, so it is left out: %v", *curNLB.LoadBalancerId, nlbErr)
			continue
		}
		if nlbErr != nil {
			// Keep the NLB with the fields of the list response, and report the failed lookup.
			cblogger.Warnf("failed to get the details of NLB [%s]: %v", *curNLB.LoadBalancerId, nlbErr)
			nlbInfo = tencentNLBBaseInfo(curNLB)
			nlbInfo.KeyValueList = append(nlbInfo.KeyValueList, irs.KeyValue{Key: nlbLookupErrorKey, Value: nlbErr.Error()})
		}
		nlbInfoList = append(nlbInfoList, &nlbInfo)
	}

	cblogger.Debugf("Number of returned result items: [%d]", len(nlbInfoList))

	return nlbInfoList, nil
}

/*
GetNLB returns the NLB.
*/
func (NLBHandler *TencentNLBHandler) GetNLB(nlbIID irs.IID) (irs.NLBInfo, error) {
	cblogger.Debug("NLB IID : ", nlbIID.SystemId)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "GetNLB",
		CloudOSAPI:   "DescribeLoadBalancers()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := clb.NewDescribeLoadBalancersRequest()
	request.LoadBalancerIds = common.StringPtrs([]string{nlbIID.SystemId})
	callLogStart := call.Start()
	response, err := NLBHandler.Client.DescribeLoadBalancers(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		cblogger.Errorf("An API error has returned: %s", err.Error())
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		return irs.NLBInfo{}, err
	}
	callogger.Debug(call.String(callLogInfo))

	cblogger.Debug("NLB Count : ", *response.Response.TotalCount)
	if *response.Response.TotalCount < 1 {
		return irs.NLBInfo{}, errors.New("Notfound: '" + nlbIID.SystemId + "' NLB Not found")
	}

	return NLBHandler.nlbInfoFromLoadBalancer(response.Response.LoadBalancerSet[0])
}

const nlbLookupErrorKey = "LookupError"

// errTencentNLBGone is returned when DescribeLoadBalancers no longer returns the NLB.
var errTencentNLBGone = errors.New("no LoadBalancer found")

// isNLBGone reports whether the load balancer itself no longer exists.
func (NLBHandler *TencentNLBHandler) isNLBGone(nlbID string) bool {
	request := clb.NewDescribeLoadBalancersRequest()
	request.LoadBalancerIds = common.StringPtrs([]string{nlbID})
	response, err := NLBHandler.Client.DescribeLoadBalancers(request)
	if err != nil {
		return isTencentNotFoundError(err)
	}
	return response.Response == nil || len(response.Response.LoadBalancerSet) == 0
}

// nlbInfoFromLoadBalancer builds the NLB info from a DescribeLoadBalancers item,
// reading its VPC, listener, health checker and targets.
func (NLBHandler *TencentNLBHandler) nlbInfoFromLoadBalancer(lb *clb.LoadBalancer) (irs.NLBInfo, error) {
	nlbIID := irs.IID{SystemId: derefString(lb.LoadBalancerId)}

	nlbInfo, nlbErr := NLBHandler.ExtractNLBDescribeInfo(lb)
	if nlbErr != nil && isTencentVPCNotFoundError(nlbErr) {
		// The VPC is gone but the NLB still exists: keep the VPC ID from the NLB and leave its name empty.
		cblogger.Infof("the VPC %s of NLB %s is gone, so the VPC name is left empty: %v", derefString(lb.VpcId), nlbIID.SystemId, nlbErr)
		nlbInfo, nlbErr = tencentNLBBaseInfo(lb), nil
	}
	if nlbErr != nil {
		return irs.NLBInfo{}, fmt.Errorf("failed to get the VPC %s of NLB %s: %w", derefString(lb.VpcId), nlbIID.SystemId, nlbErr)
	}
	listener, listenerErr := NLBHandler.ExtractListenerInfo(nlbIID)
	if listenerErr != nil {
		return irs.NLBInfo{}, fmt.Errorf("failed to get the listener of NLB %s: %w", nlbIID.SystemId, listenerErr)
	}
	healthChecker, healthCheckerErr := NLBHandler.ExtractHealthCheckerInfo(nlbIID)
	if healthCheckerErr != nil {
		return irs.NLBInfo{}, fmt.Errorf("failed to get the health checker of NLB %s: %w", nlbIID.SystemId, healthCheckerErr)
	}
	vmGroup, vmGroupErr := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if vmGroupErr != nil {
		return irs.NLBInfo{}, fmt.Errorf("failed to get the VM group (targets) of NLB %s: %w", nlbIID.SystemId, vmGroupErr)
	}
	nlbInfo.Listener = listener
	nlbInfo.HealthChecker = healthChecker
	nlbInfo.VMGroup = vmGroup
	nlbInfo.TagList = tencentNLBTags(lb)

	cblogger.Debug(nlbInfo)

	return nlbInfo, nil
}

// isTencentVPCNotFoundError reports whether err says that a VPC does not exist: a Tencent API
// not-found error, or the "VPC Not found" error that GetVPC returns for an empty result.
func isTencentVPCNotFoundError(err error) bool {
	return isTencentNotFoundError(err) || strings.Contains(err.Error(), "VPC Not found")
}

// tencentNLBBaseInfo returns the NLB fields that a DescribeLoadBalancers item already holds,
// without further API calls. The VPC name is left empty.
func tencentNLBBaseInfo(lb *clb.LoadBalancer) irs.NLBInfo {
	nlbType := Spider_LoadBalancerType_INTERNAL
	if strings.EqualFold(derefString(lb.LoadBalancerType), Tencent_LoadBalancerType_Open) {
		nlbType = Spider_LoadBalancerType_PUBLIC
	}
	createTime, _ := time.Parse("2006-01-02 15:04:05", derefString(lb.CreateTime))
	return irs.NLBInfo{
		IId:         irs.IID{SystemId: derefString(lb.LoadBalancerId), NameId: derefString(lb.LoadBalancerName)},
		VpcIID:      irs.IID{SystemId: derefString(lb.VpcId)},
		CreatedTime: createTime,
		Type:        nlbType,
		Scope:       "REGION",
		TagList:     tencentNLBTags(lb),
	}
}

func tencentNLBTags(lb *clb.LoadBalancer) []irs.KeyValue {
	tagList := []irs.KeyValue{}
	for _, tag := range lb.Tags {
		if tag == nil {
			continue
		}
		tagList = append(tagList, irs.KeyValue{Key: derefString(tag.TagKey), Value: derefString(tag.TagValue)})
	}
	return tagList
}

func (NLBHandler *TencentNLBHandler) DeleteNLB(nlbIID irs.IID) (bool, error) {
	cblogger.Debug("NLB IID : ", nlbIID.SystemId)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "DeleteNLB",
		CloudOSAPI:   "DeleteLoadBalancer()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := clb.NewDeleteLoadBalancerRequest()
	request.LoadBalancerIds = common.StringPtrs([]string{nlbIID.SystemId})
	callLogStart := call.Start()
	response, err := NLBHandler.Client.DeleteLoadBalancer(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		cblogger.Errorf("An API error has returned: %s", err.Error())
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		return false, err
	}

	callogger.Debug(call.String(callLogInfo))

	// DeleteLoadBalancer is asynchronous: wait for its task, then until the CLB is no longer listed,
	// so that a following delete of the VPC or subnet does not fail on the CLB still using it.
	if response != nil && response.Response != nil && response.Response.RequestId != nil {
		if _, err := NLBHandler.WaitForDone(*response.Response.RequestId); err != nil {
			return false, fmt.Errorf("failed to wait for the deletion task of the NLB %s: %w", nlbIID.SystemId, err)
		}
	}
	if err := NLBHandler.waitForNLBGone(nlbIID.SystemId); err != nil {
		cblogger.Error(err)
		return false, err
	}

	return true, nil
}

// waitForNLBGone polls DescribeLoadBalancers until the CLB is no longer listed.
func (NLBHandler *TencentNLBHandler) waitForNLBGone(nlbId string) error {
	return waitUntil("the deletion of the NLB "+nlbId, deleteWaitTimeout, deleteWaitInterval, func() (bool, error) {
		request := clb.NewDescribeLoadBalancersRequest()
		request.LoadBalancerIds = common.StringPtrs([]string{nlbId})
		response, err := NLBHandler.Client.DescribeLoadBalancers(request)
		if err != nil {
			if isTencentNotFoundError(err) {
				return true, nil
			}
			return false, err
		}
		if response.Response == nil {
			return false, errors.New("empty DescribeLoadBalancers response")
		}
		return len(response.Response.LoadBalancerSet) == 0, nil
	})
}

func (NLBHandler *TencentNLBHandler) ChangeListener(nlbIID irs.IID, listener irs.ListenerInfo) (irs.ListenerInfo, error) {

	return irs.ListenerInfo{}, errors.New("TENCENT_CANNOT_CHANGE_LISTENER")
}

func (NLBHandler *TencentNLBHandler) ChangeVMGroupInfo(nlbIID irs.IID, vmGroup irs.VMGroupInfo) (irs.VMGroupInfo, error) {

	vmGroupInfo, vmGroupInfoErr := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if vmGroupInfoErr != nil {
		return irs.VMGroupInfo{}, vmGroupInfoErr
	}

	newNLBId := nlbIID.SystemId
	vmGroupInfoResult := irs.VMGroupInfo{}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "ChangeVMGroupInfo",
		CloudOSAPI:   "ModifyTargetPort()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := clb.NewDescribeListenersRequest()
	request.LoadBalancerId = common.StringPtr(newNLBId)
	response, err := NLBHandler.Client.DescribeListeners(request)
	if err != nil {
		return irs.VMGroupInfo{}, err
	}

	newListenerId := *response.Response.Listeners[0].ListenerId
	port, portErr := strconv.ParseInt(vmGroupInfo.Port, 10, 64)
	if portErr != nil {
		return irs.VMGroupInfo{}, portErr
	}
	newPort, newPortErr := strconv.ParseInt(vmGroup.Port, 10, 64)
	if newPortErr != nil {
		return irs.VMGroupInfo{}, newPortErr
	}

	modifyTargetRequest := clb.NewModifyTargetPortRequest()

	modifyTargetRequest.LoadBalancerId = common.StringPtr(newNLBId)
	modifyTargetRequest.ListenerId = common.StringPtr(newListenerId)
	modifyTargetRequest.Targets = []*clb.Target{}
	if vmGroupInfo.VMs != nil {
		for _, target := range *vmGroupInfo.VMs {
			modifyTargetRequest.Targets = append(modifyTargetRequest.Targets, &clb.Target{
				InstanceId: common.StringPtr(target.SystemId),
				Port:       common.Int64Ptr(port),
			})
		}
	}

	modifyTargetRequest.NewPort = common.Int64Ptr(newPort)

	modifyTargetResponse, modifyTargetErr := NLBHandler.Client.ModifyTargetPort(modifyTargetRequest)
	if modifyTargetErr != nil {
		return irs.VMGroupInfo{}, modifyTargetErr
	}

	callogger.Debug(call.String(callLogInfo))

	targetStatus, targetStatErr := NLBHandler.WaitForDone(*modifyTargetResponse.Response.RequestId)
	if targetStatErr != nil {
		return irs.VMGroupInfo{}, targetStatErr
	}

	if targetStatus == Request_Status_Done {
		result, resultErr := NLBHandler.ExtractVMGroupInfo(nlbIID)
		if resultErr != nil {
			return irs.VMGroupInfo{}, resultErr
		}
		vmGroupInfoResult = result
	}

	return vmGroupInfoResult, nil

}

func (NLBHandler *TencentNLBHandler) AddVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (irs.VMGroupInfo, error) {

	newNLBId := nlbIID.SystemId

	vmGroupInfoResult := irs.VMGroupInfo{}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "AddVMs",
		CloudOSAPI:   "RegisterTargets()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := clb.NewDescribeListenersRequest()
	request.LoadBalancerId = common.StringPtr(newNLBId)
	response, err := NLBHandler.Client.DescribeListeners(request)
	if err != nil {
		return irs.VMGroupInfo{}, err
	}

	newListenerId := *response.Response.Listeners[0].ListenerId

	backendPort := int64(0)
	vmGroupInfo, vmGroupInfoErr := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if vmGroupInfoErr != nil {
		backendPort = *response.Response.Listeners[0].Port
	} else {
		// If Port is empty (no VMs exist), use Listener port
		if vmGroupInfo.Port == "" {
			backendPort = *response.Response.Listeners[0].Port
		} else {
			port, portErr := strconv.ParseInt(vmGroupInfo.Port, 10, 64)
			if portErr != nil {
				return irs.VMGroupInfo{}, portErr
			}
			backendPort = port
		}
	}

	targetRequest := clb.NewRegisterTargetsRequest()

	targetRequest.LoadBalancerId = common.StringPtr(newNLBId)
	targetRequest.ListenerId = common.StringPtr(newListenerId)
	targetRequest.Targets = []*clb.Target{}
	for _, target := range *vmIIDs {
		targetRequest.Targets = append(targetRequest.Targets, &clb.Target{
			InstanceId: common.StringPtr(target.SystemId),
			Port:       common.Int64Ptr(backendPort),
		})
	}

	cblogger.Debug(targetRequest.ToJsonString())

	targetResponse, targetErr := NLBHandler.Client.RegisterTargets(targetRequest)
	if targetErr != nil {
		return irs.VMGroupInfo{}, targetErr
	}
	cblogger.Debug("%s", targetResponse.ToJsonString())

	callogger.Debug(call.String(callLogInfo))

	// Wait until the VMs are attached
	targetStatus, targetStatErr := NLBHandler.WaitForDone(*targetResponse.Response.RequestId)
	if targetStatErr != nil {
		return irs.VMGroupInfo{}, targetStatErr
	}

	if targetStatus == Request_Status_Done {
		vmGroupInfo, vmGroupInfoErr := NLBHandler.ExtractVMGroupInfo(nlbIID)
		if vmGroupInfoErr != nil {
			return irs.VMGroupInfo{}, vmGroupInfoErr
		}
		vmGroupInfoResult = vmGroupInfo
	}

	return vmGroupInfoResult, nil
}

func (NLBHandler *TencentNLBHandler) RemoveVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (bool, error) {
	newNLBId := nlbIID.SystemId
	//vmGroupInfoResult := irs.VMGroupInfo{}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "RemoveVMs",
		CloudOSAPI:   "DeregisterTargets()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := clb.NewDescribeListenersRequest()
	request.LoadBalancerId = common.StringPtr(newNLBId)
	response, err := NLBHandler.Client.DescribeListeners(request)
	if err != nil {
		return false, err
	}

	newListenerId := *response.Response.Listeners[0].ListenerId
	backendPort := int64(0)
	vmGroupInfo, vmGroupInfoErr := NLBHandler.ExtractVMGroupInfo(nlbIID)
	if vmGroupInfoErr != nil {
		return false, vmGroupInfoErr
	} else {
		port, portErr := strconv.ParseInt(vmGroupInfo.Port, 10, 64)
		if portErr != nil {
			return false, portErr
		}
		backendPort = port

	}

	targetRequest := clb.NewDeregisterTargetsRequest()

	targetRequest.LoadBalancerId = common.StringPtr(newNLBId)
	targetRequest.ListenerId = common.StringPtr(newListenerId)
	targetRequest.Targets = []*clb.Target{}
	for _, target := range *vmIIDs {
		targetRequest.Targets = append(targetRequest.Targets, &clb.Target{
			InstanceId: common.StringPtr(target.SystemId),
			Port:       common.Int64Ptr(backendPort),
		})
	}

	cblogger.Debug(targetRequest.ToJsonString())

	targetResponse, targetErr := NLBHandler.Client.DeregisterTargets(targetRequest)
	if targetErr != nil {
		return false, targetErr
	}
	cblogger.Debug("%s", targetResponse.ToJsonString())

	callogger.Debug(call.String(callLogInfo))

	return true, nil

}

func (NLBHandler *TencentNLBHandler) GetVMGroupHealthInfo(nlbIID irs.IID) (irs.HealthInfo, error) {
	cblogger.Info("NLB IID : ", nlbIID.SystemId)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "GetVMGroupHealthInfo",
		CloudOSAPI:   "DescribeTargetHealth()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := clb.NewDescribeTargetHealthRequest()
	request.LoadBalancerIds = common.StringPtrs([]string{nlbIID.SystemId})
	response, err := NLBHandler.Client.DescribeTargetHealth(request)
	if err != nil {
		cblogger.Errorf("An API error has returned: %s", err.Error())
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		return irs.HealthInfo{}, err
	}

	callogger.Info(call.String(callLogInfo))

	vmGroup := response.Response.LoadBalancers[0].Listeners[0].Rules[0].Targets

	allVMs := []irs.IID{}
	healthyVMs := []irs.IID{}
	unHealthyVMs := []irs.IID{}

	for _, vm := range vmGroup {
		allVMs = append(allVMs, irs.IID{SystemId: *vm.TargetId})
		if *vm.HealthStatus {
			healthyVMs = append(healthyVMs, irs.IID{SystemId: *vm.TargetId})
		} else {
			unHealthyVMs = append(unHealthyVMs, irs.IID{SystemId: *vm.TargetId})
		}
	}

	healthInfo := irs.HealthInfo{}
	healthInfo.AllVMs = &allVMs
	healthInfo.HealthyVMs = &healthyVMs
	healthInfo.UnHealthyVMs = &unHealthyVMs

	return healthInfo, nil
}

func (NLBHandler *TencentNLBHandler) ChangeHealthCheckerInfo(nlbIID irs.IID, healthChecker irs.HealthCheckerInfo) (irs.HealthCheckerInfo, error) {

	newNLBId := nlbIID.SystemId

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   NLBHandler.Region.Zone,
		ResourceType: call.NLB,
		ResourceName: "ChangeHealthCheckerInfo",
		CloudOSAPI:   "ModifyListener()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := clb.NewDescribeListenersRequest()
	request.LoadBalancerId = common.StringPtr(newNLBId)
	response, err := NLBHandler.Client.DescribeListeners(request)
	if err != nil {
		return irs.HealthCheckerInfo{}, err
	}

	newListenerId := *response.Response.Listeners[0].ListenerId
	listenerProtocol := *response.Response.Listeners[0].Protocol
	healthCheckerProtocol := healthChecker.Protocol
	healthCheckerTimeOut := int64(healthChecker.Timeout)
	healthCheckerInterval := int64(healthChecker.Interval)
	healthCheckerThreshold := int64(healthChecker.Threshold)
	if healthCheckerTimeOut > 0 && healthCheckerInterval > 0 && healthCheckerTimeOut > healthCheckerInterval {
		return irs.HealthCheckerInfo{}, errors.New("HealthCheck.IntervalTime should not be less than HealthCheck.TimeOut")
	}

	changeHealthCheckerRequest := clb.NewModifyListenerRequest()

	changeHealthCheckerRequest.HealthCheck = &clb.HealthCheck{}
	changeHealthCheckerRequest.LoadBalancerId = common.StringPtr(newNLBId)
	changeHealthCheckerRequest.ListenerId = common.StringPtr(newListenerId)

	// set the health checker port only when given
	if !strings.EqualFold(healthChecker.Port, "") {
		healthPort, healthErr := strconv.ParseInt(healthChecker.Port, 10, 64)
		if healthErr != nil {
			return irs.HealthCheckerInfo{}, healthErr
		}
		changeHealthCheckerRequest.HealthCheck.CheckPort = common.Int64Ptr(healthPort)
	}

	if healthCheckerTimeOut > 0 {
		changeHealthCheckerRequest.HealthCheck.TimeOut = common.Int64Ptr(healthCheckerTimeOut)
	}
	if healthCheckerInterval > 0 {
		changeHealthCheckerRequest.HealthCheck.IntervalTime = common.Int64Ptr(healthCheckerInterval)
	}
	if healthCheckerThreshold > 0 {
		changeHealthCheckerRequest.HealthCheck.HealthNum = common.Int64Ptr(healthCheckerThreshold)
	}
	if !strings.EqualFold(healthCheckerProtocol, "") {
		changeHealthCheckerRequest.HealthCheck.CheckType = common.StringPtr(healthCheckerProtocol)
	}

	// for a UDP listener, the health checker CheckType and ContextType are fixed
	if strings.EqualFold(listenerProtocol, "UDP") {
		changeHealthCheckerRequest.HealthCheck.CheckType = common.StringPtr("CUSTOM")
		changeHealthCheckerRequest.HealthCheck.ContextType = common.StringPtr("TEXT")
	}

	// set the domain and version when the health checker protocol is HTTP
	if strings.EqualFold(healthCheckerProtocol, "HTTP") {
		changeHealthCheckerRequest.HealthCheck.HttpCheckDomain = common.StringPtr("")
		changeHealthCheckerRequest.HealthCheck.HttpVersion = common.StringPtr("HTTP/1.1")
	}

	changeHealthCheckerResponse, err := NLBHandler.Client.ModifyListener(changeHealthCheckerRequest)
	if err != nil {
		return irs.HealthCheckerInfo{}, err
	}

	callogger.Info(call.String(callLogInfo))

	// Wait until the listener change is applied
	changeStatus, changeStatErr := NLBHandler.WaitForDone(*changeHealthCheckerResponse.Response.RequestId)
	if changeStatErr != nil {
		return irs.HealthCheckerInfo{}, changeStatErr
	}
	cblogger.Debug(changeStatus)

	healthCheckerResult, healthErr := NLBHandler.ExtractHealthCheckerInfo(nlbIID)
	if healthErr != nil {
		return irs.HealthCheckerInfo{}, healthErr
	}

	return healthCheckerResult, nil

}

// CLB instance status (creating, running)
func (NLBHandler *TencentNLBHandler) WaitForRun(nlbIID irs.IID) (string, error) {
	waitStatus := "Running"

	err := waitUntil("the NLB "+nlbIID.SystemId+" to be running", 120*time.Second, time.Second, func() (bool, error) {
		request := clb.NewDescribeLoadBalancersRequest()
		request.LoadBalancerIds = common.StringPtrs([]string{nlbIID.SystemId})
		response, err := NLBHandler.Client.DescribeLoadBalancers(request)
		if err != nil {
			return false, err
		}
		if response.Response == nil || len(response.Response.LoadBalancerSet) == 0 ||
			response.Response.LoadBalancerSet[0].Status == nil {
			return false, nil // not listed yet
		}
		curStatus := *response.Response.LoadBalancerSet[0].Status
		cblogger.Info("===>NLB Status : ", curStatus)
		return curStatus == LoadBalancerSet_Status_Running, nil
	})
	if err != nil {
		cblogger.Error(err)
		return "Failed", err
	}

	return waitStatus, nil
}

// Current status of a task (succeeded==Done, failed, in progress)
func (NLBHandler *TencentNLBHandler) WaitForDone(requestId string) (string, error) {
	waitStatus := "Done"

	err := waitUntil("the CLB task "+requestId, 120*time.Second, time.Second, func() (bool, error) {
		request := clb.NewDescribeTaskStatusRequest()
		request.TaskId = common.StringPtr(requestId)
		response, err := NLBHandler.Client.DescribeTaskStatus(request)
		if err != nil {
			return false, err
		}
		if response.Response == nil || response.Response.Status == nil {
			return false, errors.New("empty DescribeTaskStatus response")
		}
		requestStatus := *response.Response.Status
		cblogger.Info("===>request status : ", requestStatus)
		if requestStatus == Request_Status_Failed {
			return false, stopWaiting(fmt.Errorf("the CLB task %s failed", requestId))
		}
		return requestStatus == Request_Status_Succeeded, nil
	})
	if err != nil {
		cblogger.Error(err)
		return "Failed", err
	}

	return waitStatus, nil
}

/*
nlbExist checks whether an NLB with the given name exists.
Returns false if no resource has the name, true otherwise.
*/
func (NLBHandler *TencentNLBHandler) nlbExist(chkName string) (bool, error) {
	cblogger.Debugf("chkName : %s", chkName)

	request := clb.NewDescribeLoadBalancersRequest()
	request.LoadBalancerName = common.StringPtr(chkName)

	response, err := NLBHandler.Client.DescribeLoadBalancers(request)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	if *response.Response.TotalCount < 1 {
		return false, nil
	}

	cblogger.Infof("NLB 정보 찾음 - NLBId:[%s] / NLBName:[%s]", *response.Response.LoadBalancerSet[0].LoadBalancerId, *response.Response.LoadBalancerSet[0].LoadBalancerName)
	return true, nil
}

/*
ExtractNLBDescribeInfo converts the query result to Spider's NLBInfo.
*/
func (NLBHandler *TencentNLBHandler) ExtractNLBDescribeInfo(nlbInfo *clb.LoadBalancer) (irs.NLBInfo, error) {

	// Get the VPC name
	VPCHandler := TencentVPCHandler{
		Region: NLBHandler.Region,
		Client: NLBHandler.VpcClient,
	}
	cblogger.Debug(VPCHandler)

	retVpcInfo, errVpcInfo := VPCHandler.GetVPC(irs.IID{SystemId: *nlbInfo.VpcId})
	if errVpcInfo != nil {
		cblogger.Error(errVpcInfo)
		return irs.NLBInfo{}, errVpcInfo
	}

	cblogger.Debug(retVpcInfo)

	vpcId := retVpcInfo.IId.SystemId
	vpcName := retVpcInfo.IId.NameId

	// Convert the creation time format
	createTime, _ := time.Parse("2006-01-02 15:04:05", *nlbInfo.CreateTime)

	// Convert the NLB type to the NLBInfo value
	nlbType := ""
	if strings.EqualFold(*nlbInfo.LoadBalancerType, Tencent_LoadBalancerType_Open) {
		nlbType = Spider_LoadBalancerType_PUBLIC
	} else {
		nlbType = Spider_LoadBalancerType_INTERNAL
	}

	// Fill in NLBInfo
	resNLBInfo := irs.NLBInfo{

		IId:         irs.IID{SystemId: *nlbInfo.LoadBalancerId, NameId: *nlbInfo.LoadBalancerName},
		VpcIID:      irs.IID{SystemId: vpcId, NameId: vpcName},
		CreatedTime: createTime,
		Type:        nlbType,
		Scope:       "REGION",
	}

	if nlbInfo.Tags != nil {
		var tagList []irs.KeyValue
		for _, tag := range nlbInfo.Tags {
			tagList = append(tagList, irs.KeyValue{
				Key:   *tag.TagKey,
				Value: *tag.TagValue,
			})
		}
		resNLBInfo.TagList = tagList
	}
	resNLBInfo.KeyValueList = irs.StructToKeyValueList(nlbInfo)
	return resNLBInfo, nil
}

/*
ExtractListenerInfo queries the listener by NLB name and converts it to NLBInfo.Listener.
The VIP used as the listener IP is taken from the NLB.
*/
func (NLBHandler *TencentNLBHandler) ExtractListenerInfo(nlbIID irs.IID) (irs.ListenerInfo, error) {
	cblogger.Info("NLB IID : ", nlbIID.SystemId)

	// Get the listener info
	request := clb.NewDescribeListenersRequest()
	request.LoadBalancerId = common.StringPtr(nlbIID.SystemId)
	response, err := NLBHandler.Client.DescribeListeners(request)
	if err != nil {
		cblogger.Errorf("An API error has returned: %s", err.Error())
		return irs.ListenerInfo{}, err
	}

	// An NLB without a listener (e.g. one still being set up or whose listener was removed)
	// leaves the protocol and port empty: a missing sub-resource is not a lookup error.
	resListenerInfo := irs.ListenerInfo{}
	if len(response.Response.Listeners) > 0 && response.Response.Listeners[0] != nil {
		resListenerInfo.Protocol = derefString(response.Response.Listeners[0].Protocol)
		if response.Response.Listeners[0].Port != nil {
			resListenerInfo.Port = strconv.FormatInt(*response.Response.Listeners[0].Port, 10)
		}
	}

	// Get the VIP (listener IP)
	ipRequest := clb.NewDescribeLoadBalancersRequest()
	ipRequest.LoadBalancerIds = common.StringPtrs([]string{nlbIID.SystemId})
	ipResponse, ipErr := NLBHandler.Client.DescribeLoadBalancers(ipRequest)
	if ipErr != nil {
		cblogger.Errorf("An API error has returned: %s", ipErr.Error())
		return irs.ListenerInfo{}, ipErr
	}

	// Check if LoadBalancerSet exists
	if ipResponse.Response.LoadBalancerSet == nil || len(ipResponse.Response.LoadBalancerSet) == 0 {
		return irs.ListenerInfo{}, fmt.Errorf("%w: %s", errTencentNLBGone, nlbIID.SystemId)
	}

	// Set IP from LoadBalancerVips if available
	if ipResponse.Response.LoadBalancerSet[0].LoadBalancerVips != nil && len(ipResponse.Response.LoadBalancerSet[0].LoadBalancerVips) > 0 {
		resListenerInfo.IP = *ipResponse.Response.LoadBalancerSet[0].LoadBalancerVips[0]
	} else {
		resListenerInfo.IP = ""
	}

	// Set DNSName from Domain if available
	if ipResponse.Response.LoadBalancerSet[0].Domain != nil {
		resListenerInfo.DNSName = *ipResponse.Response.LoadBalancerSet[0].Domain
	}

	resListenerInfo.KeyValueList = irs.StructToKeyValueList(ipResponse.Response.LoadBalancerSet[0])

	return resListenerInfo, nil
}

/*
ExtractVMGroupInfo returns the VM group info.
*/
func (NLBHandler *TencentNLBHandler) ExtractVMGroupInfo(nlbIID irs.IID) (irs.VMGroupInfo, error) {
	cblogger.Info("NLB IID : ", nlbIID.SystemId)

	request := clb.NewDescribeTargetsRequest()
	request.LoadBalancerId = common.StringPtr(nlbIID.SystemId)
	response, err := NLBHandler.Client.DescribeTargets(request)

	if err != nil {
		cblogger.Errorf("An API error has returned: %s", err.Error())
		return irs.VMGroupInfo{}, err
	}

	vms := make([]irs.IID, 0)
	resVmInfo := irs.VMGroupInfo{
		Protocol: Protocol_TCP,
		VMs:      &vms,
	}

	if len(response.Response.Listeners) == 0 {
		return resVmInfo, nil
	}

	cblogger.Debug(response.Response.Listeners[0].Targets)

	if len(response.Response.Listeners[0].Targets) == 0 {
		// Return empty VM group when no targets exist
		return resVmInfo, nil
	}

	// https://intl.cloud.tencent.com/ko/document/product/214/6151
	// If you use a layer-4 listener (i.e., layer-4 protocol forwarding),
	// the CLB instance will establish a TCP connection with the real server on the listening port,
	// and directly forward requests to the real server.
	// for TCP and UDP listeners, the real server protocol is TCP
	resVmInfo.Port = strconv.FormatInt(*response.Response.Listeners[0].Targets[0].Port, 10)

	for _, target := range response.Response.Listeners[0].Targets {
		vms = append(vms, irs.IID{SystemId: *target.InstanceId, NameId: *target.InstanceName})
	}

	return resVmInfo, nil
}

/*
ExtractHealthCheckerInfo returns the health checker info.
*/
func (NLBHandler *TencentNLBHandler) ExtractHealthCheckerInfo(nlbIID irs.IID) (irs.HealthCheckerInfo, error) {
	cblogger.Info("NLB IID : ", nlbIID.SystemId)

	request := clb.NewDescribeListenersRequest()
	request.LoadBalancerId = common.StringPtr(nlbIID.SystemId)
	response, err := NLBHandler.Client.DescribeListeners(request)

	if err != nil {
		cblogger.Errorf("An API error has returned: %s", err.Error())
		return irs.HealthCheckerInfo{}, err
	}

	cblogger.Debug(response.ToJsonString())

	// An NLB without a listener has no health check: leave it empty instead of failing.
	if len(response.Response.Listeners) == 0 || response.Response.Listeners[0] == nil {
		return irs.HealthCheckerInfo{}, nil
	}

	tencentHealthCheck := response.Response.Listeners[0].HealthCheck
	// Return empty health check info when health check configuration is absent.
	if tencentHealthCheck == nil {
		return irs.HealthCheckerInfo{}, nil
	}

	resHealthCheckerInfo := irs.HealthCheckerInfo{
		Protocol:  *tencentHealthCheck.CheckType,
		Interval:  int(*tencentHealthCheck.IntervalTime),
		Timeout:   int(*tencentHealthCheck.TimeOut),
		Threshold: int(*tencentHealthCheck.HealthNum),
	}

	// checkPort is omitempty and absent when unset
	if tencentHealthCheck.CheckPort != nil {
		resHealthCheckerInfo.Port = strconv.FormatInt(*tencentHealthCheck.CheckPort, 10)
	}

	resHealthCheckerInfo.KeyValueList = irs.StructToKeyValueList(tencentHealthCheck)
	return resHealthCheckerInfo, nil

}

func (NLBHandler *TencentNLBHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID

	callLogInfo := GetCallLogScheme(NLBHandler.Region, call.CLUSTER, "ListIID", "DescribeLoadBalancers()")

	var offset int64 = 0
	limit := int64(100)

	start := call.Start()
	for {
		request := clb.NewDescribeLoadBalancersRequest()
		request.Offset = &offset
		request.Limit = &limit

		response, err := NLBHandler.Client.DescribeLoadBalancers(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(start)
			callLogInfo.ErrorMSG = err.Error()
			calllogger.Error(call.String(callLogInfo))
			return nil, err
		}
		cblogger.Debug("NLB count : ", *response.Response.TotalCount)

		for _, curNLB := range response.Response.LoadBalancerSet {
			iid := irs.IID{SystemId: *curNLB.LoadBalancerId}
			iidList = append(iidList, &iid)
		}

		if response.Response.TotalCount == nil || uint64(len(iidList)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}
	callLogInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Debug(call.String(callLogInfo))

	return iidList, nil
}

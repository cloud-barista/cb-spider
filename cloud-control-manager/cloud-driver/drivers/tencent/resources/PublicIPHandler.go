// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// Tencent Cloud EIP (Elastic IP) Handler
//
// by CB-Spider Team, 2025.06.

package resources

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	tencentvpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

type TencentPublicIPHandler struct {
	Region    idrv.RegionInfo
	VPCClient *tencentvpc.Client
}

// Fix 9: ListIID - pagination loop using Offset/Limit.
func (h *TencentPublicIPHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(h.Region, call.PUBLICIP, "ListIID", "DescribeAddresses()")
	start := call.Start()

	var iidList []*irs.IID
	var offset int64 = 0
	const limit int64 = 100

	for {
		req := tencentvpc.NewDescribeAddressesRequest()
		req.Offset = common.Int64Ptr(offset)
		req.Limit = common.Int64Ptr(limit)

		resp, err := h.VPCClient.DescribeAddresses(req)
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		if err != nil {
			cblogger.Error(err)
			LoggingError(hiscallInfo, err)
			return nil, err
		}

		for _, eip := range resp.Response.AddressSet {
			nameId := tencentEIPNameId(eip)
			iidList = append(iidList, &irs.IID{NameId: nameId, SystemId: *eip.AddressId})
		}

		fetched := offset + int64(len(resp.Response.AddressSet))
		if resp.Response.TotalCount == nil || fetched >= *resp.Response.TotalCount || len(resp.Response.AddressSet) == 0 {
			break
		}
		offset += limit
	}

	LoggingInfo(hiscallInfo, start)
	return iidList, nil
}

func (h *TencentPublicIPHandler) CreatePublicIP(reqInfo irs.PublicIPInfo) (irs.PublicIPInfo, error) {
	hiscallInfo := GetCallLogScheme(h.Region, call.PUBLICIP, reqInfo.IId.NameId, "AllocateAddresses()")
	start := call.Start()

	req := tencentvpc.NewAllocateAddressesRequest()
	req.AddressCount = common.Int64Ptr(1)
	req.InternetServiceProvider = common.StringPtr("BGP")
	req.AddressType = common.StringPtr("EIP")

	// Set tags including Name
	tags := []*tencentvpc.Tag{{Key: common.StringPtr("Name"), Value: common.StringPtr(reqInfo.IId.NameId)}}
	for _, kv := range reqInfo.TagList {
		tags = append(tags, &tencentvpc.Tag{Key: common.StringPtr(kv.Key), Value: common.StringPtr(kv.Value)})
	}
	req.Tags = tags

	requestedAt := time.Now()
	resp, err := h.VPCClient.AllocateAddresses(req)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		// Tencent can allocate the EIP even when the call fails (e.g. InternalError).
		// Release any EIP this request created, so it is not left behind unmanaged.
		if cleanupErr := h.releaseEipsCreatedByFailedAllocate(reqInfo.IId.NameId, requestedAt); cleanupErr != nil {
			return irs.PublicIPInfo{}, fmt.Errorf("%v; also failed to release an EIP created by the failed request: %v", err, cleanupErr)
		}
		return irs.PublicIPInfo{}, err
	}
	LoggingInfo(hiscallInfo, start)

	if len(resp.Response.AddressSet) == 0 {
		return irs.PublicIPInfo{}, fmt.Errorf("AllocateAddresses returned empty set")
	}

	allocID := *resp.Response.AddressSet[0]

	// Tencent EIP starts in CREATING status — wait until UNBIND (available) and IP is assigned.
	for i := 0; i < 30; i++ {
		info, getErr := h.GetPublicIP(irs.IID{NameId: reqInfo.IId.NameId, SystemId: allocID})
		if getErr == nil && info.PublicIPAddress != "" && info.PublicIPAddress != "NA" {
			return info, nil
		}
		time.Sleep(2 * time.Second)
	}
	return h.GetPublicIP(irs.IID{NameId: reqInfo.IId.NameId, SystemId: allocID})
}

// releaseEipsCreatedByFailedAllocate finds an EIP that a failed AllocateAddresses call
// created anyway and releases it. An EIP counts only if its Name tag equals nameId,
// it is not bound, and it was created at or after the request (with clock skew allowed),
// so an existing EIP with the same Name tag is never touched. The Name tag shows up in
// DescribeAddresses about 10 seconds after the EIP is created, so the lookup is retried.
func (h *TencentPublicIPHandler) releaseEipsCreatedByFailedAllocate(nameId string, requestedAt time.Time) error {
	const (
		lookups        = 8
		lookupInterval = 10 * time.Second
		clockSkew      = 2 * time.Minute
	)
	for i := 0; i < lookups; i++ {
		if i > 0 {
			time.Sleep(lookupInterval)
		}
		req := tencentvpc.NewDescribeAddressesRequest()
		req.Filters = []*tencentvpc.Filter{
			{Name: common.StringPtr("tag:Name"), Values: []*string{common.StringPtr(nameId)}},
		}
		resp, err := h.VPCClient.DescribeAddresses(req)
		if err != nil {
			cblogger.Warnf("lookup %d/%d of EIPs named %s after a failed AllocateAddresses failed: %v", i+1, lookups, nameId, err)
			continue
		}
		if resp.Response == nil {
			continue
		}
		var errs []string
		released := 0
		for _, eip := range resp.Response.AddressSet {
			id := derefTencentStr(eip.AddressId)
			if id == "" || !isEipCreatedByRequest(eip, requestedAt, clockSkew) {
				continue
			}
			cblogger.Warnf("AllocateAddresses failed but created EIP %s (Name %s); releasing it", id, nameId)
			if _, err := h.DeletePublicIP(irs.IID{NameId: nameId, SystemId: id}); err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", id, err))
				continue
			}
			released++
		}
		if len(errs) > 0 {
			return fmt.Errorf("%s", strings.Join(errs, "; "))
		}
		if released > 0 {
			// The request asks for one EIP (AddressCount=1).
			return nil
		}
	}
	return nil
}

// isEipCreatedByRequest reports whether eip is unbound and was created at or after
// requestedAt minus clockSkew. An EIP without a parsable creation time is not counted.
func isEipCreatedByRequest(eip *tencentvpc.Address, requestedAt time.Time, clockSkew time.Duration) bool {
	switch derefTencentStr(eip.AddressStatus) {
	case "BIND", "BINDING", "BIND_ENI":
		return false
	}
	created, err := time.Parse(time.RFC3339, derefTencentStr(eip.CreatedTime))
	if err != nil {
		return false
	}
	return !created.Before(requestedAt.Add(-clockSkew))
}

// Fix 9: ListPublicIP - pagination loop using Offset/Limit.
func (h *TencentPublicIPHandler) ListPublicIP() ([]*irs.PublicIPInfo, error) {
	hiscallInfo := GetCallLogScheme(h.Region, call.PUBLICIP, "All", "DescribeAddresses()")
	start := call.Start()

	var infoList []*irs.PublicIPInfo
	var offset int64 = 0
	const limit int64 = 100

	for {
		req := tencentvpc.NewDescribeAddressesRequest()
		req.Offset = common.Int64Ptr(offset)
		req.Limit = common.Int64Ptr(limit)

		resp, err := h.VPCClient.DescribeAddresses(req)
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		if err != nil {
			cblogger.Error(err)
			LoggingError(hiscallInfo, err)
			return nil, err
		}

		for _, eip := range resp.Response.AddressSet {
			info := extractTencentPublicIPInfo(eip)
			infoList = append(infoList, &info)
		}

		fetched := offset + int64(len(resp.Response.AddressSet))
		if resp.Response.TotalCount == nil || fetched >= *resp.Response.TotalCount || len(resp.Response.AddressSet) == 0 {
			break
		}
		offset += limit
	}

	LoggingInfo(hiscallInfo, start)
	if infoList == nil {
		infoList = []*irs.PublicIPInfo{}
	}
	return infoList, nil
}

func (h *TencentPublicIPHandler) GetPublicIP(publicIPIID irs.IID) (irs.PublicIPInfo, error) {
	hiscallInfo := GetCallLogScheme(h.Region, call.PUBLICIP, publicIPIID.NameId, "DescribeAddresses()")
	start := call.Start()

	req := tencentvpc.NewDescribeAddressesRequest()
	if publicIPIID.SystemId != "" {
		req.AddressIds = []*string{common.StringPtr(publicIPIID.SystemId)}
	} else {
		req.Filters = []*tencentvpc.Filter{
			{Name: common.StringPtr("address-name"), Values: []*string{common.StringPtr(publicIPIID.NameId)}},
		}
	}

	resp, err := h.VPCClient.DescribeAddresses(req)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.PublicIPInfo{}, err
	}
	LoggingInfo(hiscallInfo, start)

	if len(resp.Response.AddressSet) == 0 {
		return irs.PublicIPInfo{}, fmt.Errorf("PublicIP not found: %s", publicIPIID.NameId)
	}

	info := extractTencentPublicIPInfo(resp.Response.AddressSet[0])
	if publicIPIID.NameId != "" {
		info.IId.NameId = publicIPIID.NameId
	}
	return info, nil
}

func (h *TencentPublicIPHandler) DeletePublicIP(publicIPIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(h.Region, call.PUBLICIP, publicIPIID.NameId, "ReleaseAddresses()")
	start := call.Start()

	systemId := publicIPIID.SystemId
	if systemId == "" {
		info, err := h.GetPublicIP(publicIPIID)
		if err != nil {
			return false, err
		}
		systemId = info.IId.SystemId
	}

	req := tencentvpc.NewReleaseAddressesRequest()
	req.AddressIds = []*string{common.StringPtr(systemId)}

	resp, err := h.VPCClient.ReleaseAddresses(req)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	LoggingInfo(hiscallInfo, start)

	// ReleaseAddresses is asynchronous: wait for its task, then until the EIP is no longer listed.
	if resp.Response != nil {
		if err := h.waitTask(resp.Response.TaskId); err != nil {
			cblogger.Error(err)
			return false, err
		}
	}
	if err := h.waitEipGone(systemId); err != nil {
		cblogger.Error(err)
		return false, err
	}

	return true, nil
}

// waitEipGone polls DescribeAddresses until the EIP is no longer listed.
func (h *TencentPublicIPHandler) waitEipGone(addressId string) error {
	return waitUntil("the release of the EIP "+addressId, deleteWaitTimeout, deleteWaitInterval, func() (bool, error) {
		req := tencentvpc.NewDescribeAddressesRequest()
		req.AddressIds = []*string{common.StringPtr(addressId)}
		resp, err := h.VPCClient.DescribeAddresses(req)
		if err != nil {
			if isTencentNotFoundError(err) {
				return true, nil
			}
			return false, err
		}
		if resp.Response == nil {
			return false, fmt.Errorf("empty DescribeAddresses response")
		}
		return len(resp.Response.AddressSet) == 0, nil
	})
}

// extractTencentPublicIPInfo converts a Tencent Address to irs.PublicIPInfo.
// Fix 6: set OwnedNIC when NetworkInterfaceId is set (ENI-bound EIP), otherwise OwnedVM.
//
//	Also set OwnedPrivateIP from PrivateAddressIp.
//
// Fix 7: proper status mapping for all Tencent EIP statuses.
func extractTencentPublicIPInfo(eip *tencentvpc.Address) irs.PublicIPInfo {
	nameId := tencentEIPNameId(eip)

	// Fix 7: map all known Tencent EIP statuses
	var status irs.PublicIPStatus
	if eip.AddressStatus != nil {
		// In-progress states keep the previous state until the task ends: BINDING is still Available
		// and UNBINDING is still Associated, the same as how Tencent accepts the next operation.
		switch *eip.AddressStatus {
		case "BIND", "BIND_ENI", "UNBINDING":
			status = irs.PublicIPAssociated
		default:
			// UNBIND, BINDING, OFFLINING, CREATING
			status = irs.PublicIPAvailable
		}
	} else {
		status = irs.PublicIPAvailable
	}

	info := irs.PublicIPInfo{
		IId:             irs.IID{NameId: nameId, SystemId: *eip.AddressId},
		PublicIPAddress: derefTencentStr(eip.AddressIp),
		Status:          status,
		CreatedTime:     time.Time{},
	}

	// Fix 6: distinguish NIC-bound vs VM-bound EIP using NetworkInterfaceId field.
	// When NetworkInterfaceId is set the EIP is bound to an ENI (BIND_ENI or secondary IP on ENI).
	if eip.NetworkInterfaceId != nil && *eip.NetworkInterfaceId != "" {
		info.OwnedNIC = irs.IID{NameId: *eip.NetworkInterfaceId, SystemId: *eip.NetworkInterfaceId}
	} else if eip.InstanceId != nil && *eip.InstanceId != "" {
		info.OwnedVM = irs.IID{NameId: *eip.InstanceId, SystemId: *eip.InstanceId}
	}

	// Fix 6: set OwnedPrivateIP from PrivateAddressIp field
	if eip.PrivateAddressIp != nil && *eip.PrivateAddressIp != "" {
		info.OwnedPrivateIP = *eip.PrivateAddressIp
	}

	var tagList []irs.KeyValue
	for _, t := range eip.TagSet {
		if t.Key != nil && *t.Key != "Name" {
			tagList = append(tagList, irs.KeyValue{Key: derefTencentStr(t.Key), Value: derefTencentStr(t.Value)})
		}
	}
	info.TagList = tagList

	info.KeyValueList = []irs.KeyValue{
		{Key: "AddressId", Value: *eip.AddressId},
		{Key: "AddressStatus", Value: derefTencentStr(eip.AddressStatus)},
		{Key: "AddressType", Value: derefTencentStr(eip.AddressType)},
	}

	return info
}

func tencentEIPNameId(eip *tencentvpc.Address) string {
	for _, t := range eip.TagSet {
		if t.Key != nil && *t.Key == "Name" && t.Value != nil {
			return *t.Value
		}
	}
	if eip.AddressName != nil && *eip.AddressName != "" {
		return *eip.AddressName
	}
	return *eip.AddressId
}

func derefTencentStr(s *string) string {
	if s == nil {
		return "NA"
	}
	return *s
}

// AssociatePublicIP binds a Tencent EIP to a CVM instance or ENI.
// Fix 8: support NIC-level association when nicIID is provided.
func (h *TencentPublicIPHandler) AssociatePublicIP(publicIPIID irs.IID, vmIID irs.IID, nicIID irs.IID, privateIP string) (irs.PublicIPInfo, error) {
	hiscallInfo := GetCallLogScheme(h.Region, call.PUBLICIP, publicIPIID.NameId, "AssociateAddress()")
	start := call.Start()

	info, err := h.GetPublicIP(publicIPIID)
	if err != nil {
		return irs.PublicIPInfo{}, err
	}

	req := tencentvpc.NewAssociateAddressRequest()
	req.AddressId = common.StringPtr(info.IId.SystemId)

	// Fix 8: use ENI-level association when nicIID is provided.
	// Tencent requires both NetworkInterfaceId AND PrivateIpAddress for ENI binding.
	// If privateIP is empty (auto), fetch the NIC's primary private IP.
	if nicIID.SystemId != "" || nicIID.NameId != "" {
		nicSystemId := nicIID.SystemId
		if nicSystemId == "" {
			nicSystemId = nicIID.NameId
		}
		req.NetworkInterfaceId = common.StringPtr(nicSystemId)

		ip := privateIP
		if ip == "" {
			// Tencent requires PrivateIpAddress; fetch primary IP from the ENI.
			nicReq := tencentvpc.NewDescribeNetworkInterfacesRequest()
			nicReq.NetworkInterfaceIds = []*string{common.StringPtr(nicSystemId)}
			if nicResp, e := h.VPCClient.DescribeNetworkInterfaces(nicReq); e == nil &&
				len(nicResp.Response.NetworkInterfaceSet) > 0 {
				for _, pip := range nicResp.Response.NetworkInterfaceSet[0].PrivateIpAddressSet {
					if pip.Primary != nil && *pip.Primary && pip.PrivateIpAddress != nil {
						ip = *pip.PrivateIpAddress
						break
					}
				}
			}
		}
		if ip != "" {
			req.PrivateIpAddress = common.StringPtr(ip)
		}
	} else {
		instanceId := vmIID.SystemId
		if instanceId == "" {
			instanceId = vmIID.NameId
		}
		req.InstanceId = common.StringPtr(instanceId)
	}

	resp, err := h.VPCClient.AssociateAddress(req)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.PublicIPInfo{}, err
	}
	LoggingInfo(hiscallInfo, start)

	// Wait for the async task itself: the EIP status can change before the task ends, and the next
	// operation on the EIP is rejected with MutexTaskRunning until then.
	if err := h.waitTask(resp.Response.TaskId); err != nil {
		cblogger.Error(err)
		return irs.PublicIPInfo{}, err
	}

	// Tencent AssociateAddress is async (BINDING): wait for BIND/BIND_ENI, otherwise a disassociate or
	// delete right after it is rejected with AddressStatusNotPermit.
	if err := h.waitEipStatus(info.IId.SystemId, "BIND", "BIND_ENI"); err != nil {
		cblogger.Error(err)
		return irs.PublicIPInfo{}, err
	}

	return h.GetPublicIP(publicIPIID)
}

// waitTask polls DescribeTaskResult until the async task ends (2s interval, 2 minutes).
// A missing or non-numeric task ID is skipped (the status wait still applies).
// API errors are tolerated up to maxConsecutiveWaitErrors in a row.
func (h *TencentPublicIPHandler) waitTask(taskId *string) error {
	if taskId == nil || *taskId == "" {
		return nil
	}
	id, err := strconv.ParseUint(*taskId, 10, 64)
	if err != nil {
		cblogger.Infof("skip waiting for the task: unexpected task ID %q", *taskId)
		return nil
	}
	const interval = 2 * time.Second
	const timeout = 2 * time.Minute
	lastResult := ""
	errCount := 0
	for deadline := time.Now().Add(timeout); ; {
		req := tencentvpc.NewDescribeTaskResultRequest()
		req.TaskId = common.Uint64Ptr(id)
		resp, err := h.VPCClient.DescribeTaskResult(req)
		if err != nil {
			errCount++
			if errCount >= maxConsecutiveWaitErrors {
				return fmt.Errorf("failed to get the Tencent task %d result %d times in a row: %w", id, errCount, err)
			}
			cblogger.Infof("failed to get the task %d result while waiting, retrying: %v", id, err)
		} else if resp.Response != nil && resp.Response.Result != nil {
			errCount = 0
			lastResult = *resp.Response.Result
			switch lastResult {
			case "SUCCESS":
				return nil
			case "FAILED":
				return fmt.Errorf("the Tencent task %d failed", id)
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the Tencent task %d is still %q after waiting %v", id, lastResult, timeout)
		}
		time.Sleep(interval)
	}
}

// waitEipStatus polls the EIP until its AddressStatus is one of wantStatus (2s interval, 2 minutes).
// API errors are tolerated up to maxConsecutiveWaitErrors in a row.
func (h *TencentPublicIPHandler) waitEipStatus(addressId string, wantStatus ...string) error {
	const interval = 2 * time.Second
	const timeout = 2 * time.Minute
	lastStatus := ""
	errCount := 0
	for deadline := time.Now().Add(timeout); ; {
		req := tencentvpc.NewDescribeAddressesRequest()
		req.AddressIds = []*string{common.StringPtr(addressId)}
		resp, err := h.VPCClient.DescribeAddresses(req)
		if err != nil {
			errCount++
			if errCount >= maxConsecutiveWaitErrors {
				return fmt.Errorf("failed to get the EIP %s status %d times in a row: %w", addressId, errCount, err)
			}
			cblogger.Infof("failed to get the EIP %s status while waiting, retrying: %v", addressId, err)
		} else if resp.Response == nil || len(resp.Response.AddressSet) == 0 {
			return fmt.Errorf("the EIP %s is not found while waiting for %v", addressId, wantStatus)
		} else {
			errCount = 0
			lastStatus = derefTencentStr(resp.Response.AddressSet[0].AddressStatus)
			for _, want := range wantStatus {
				if lastStatus == want {
					return nil
				}
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the EIP %s is still %s after waiting %v for %v", addressId, lastStatus, timeout, wantStatus)
		}
		time.Sleep(interval)
	}
}

// DisassociatePublicIP unbinds a Tencent EIP from a CVM instance.
func (h *TencentPublicIPHandler) DisassociatePublicIP(publicIPIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(h.Region, call.PUBLICIP, publicIPIID.NameId, "DisassociateAddress()")
	start := call.Start()

	info, err := h.GetPublicIP(publicIPIID)
	if err != nil {
		return false, err
	}
	if info.Status != irs.PublicIPAssociated {
		return false, fmt.Errorf("PublicIP %s is not associated", publicIPIID.NameId)
	}

	req := tencentvpc.NewDisassociateAddressRequest()
	req.AddressId = common.StringPtr(info.IId.SystemId)

	resp, err := h.VPCClient.DisassociateAddress(req)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	LoggingInfo(hiscallInfo, start)

	// Wait for the async task itself: the EIP becomes UNBIND before the task ends, and a delete right
	// after it is rejected with MutexTaskRunning until then.
	if err := h.waitTask(resp.Response.TaskId); err != nil {
		cblogger.Error(err)
		return false, err
	}

	// Tencent DisassociateAddress is async (UNBINDING): wait for UNBIND.
	if err := h.waitEipStatus(info.IId.SystemId, "UNBIND"); err != nil {
		cblogger.Error(err)
		return false, err
	}
	return true, nil
}

// RemoveDefaultPublicIP releases the CSP-native auto-assigned "ordinary
// public IP" (WanIP, as opposed to an EIP) from a running instance via
// ReturnNormalAddresses. This is a ONE-WAY operation: Tencent does not allow
// rebinding an ordinary public IP once released, and does not automatically
// assign a new one afterward - the instance simply has no public IP until
// an EIP is associated instead. DescribeAddresses excludes WanIP-type
// addresses from its default result set, so the address-type filter must be
// passed explicitly to find it.
func (h *TencentPublicIPHandler) RemoveDefaultPublicIP(vmIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(h.Region, call.PUBLICIP, vmIID.NameId, "ReturnNormalAddresses()")
	start := call.Start()

	describeReq := tencentvpc.NewDescribeAddressesRequest()
	describeReq.Filters = []*tencentvpc.Filter{
		{Name: common.StringPtr("instance-id"), Values: common.StringPtrs([]string{vmIID.SystemId})},
		{Name: common.StringPtr("address-type"), Values: common.StringPtrs([]string{"WanIP"})},
	}
	describeResp, err := h.VPCClient.DescribeAddresses(describeReq)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	if describeResp.Response == nil || len(describeResp.Response.AddressSet) == 0 {
		err := fmt.Errorf("no ordinary public IP (WanIP) found attached to VM %s", vmIID.NameId)
		cblogger.Error(err)
		return false, err
	}

	var addressIps []*string
	for _, addr := range describeResp.Response.AddressSet {
		if addr.AddressIp != nil {
			addressIps = append(addressIps, addr.AddressIp)
		}
	}

	returnReq := tencentvpc.NewReturnNormalAddressesRequest()
	returnReq.AddressIps = addressIps
	_, err = h.VPCClient.ReturnNormalAddresses(returnReq)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	LoggingInfo(hiscallInfo, start)

	return true, nil
}

// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by devunet@mz.co.kr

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
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

type TencentVPCHandler struct {
	Region idrv.RegionInfo
	Client *vpc.Client
}

func (VPCHandler *TencentVPCHandler) CreateVPC(vpcReqInfo irs.VPCReqInfo) (irs.VPCInfo, error) {
	cblogger.Debug(vpcReqInfo)

	//=================================================
	// 동일 이름 생성 방지 추가(cb-spider 요청 필수 기능)
	//=================================================
	isExist, errExist := VPCHandler.isExist(vpcReqInfo.IId.NameId)
	if errExist != nil {
		cblogger.Error(errExist)
		return irs.VPCInfo{}, errExist
	}
	if isExist {
		return irs.VPCInfo{}, errors.New("A VPC with the name " + vpcReqInfo.IId.NameId + " already exists.")
	}

	zoneId := VPCHandler.Region.Zone // default
	cblogger.Infof("Zone : %s", zoneId)
	// if zoneId == "" { // vpc 자체는 region dependency임.
	// 	cblogger.Error("Connection information does not contain Zone information.")
	// 	return irs.VPCInfo{}, errors.New("Connection information does not contain Zone information.")
	// }

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcReqInfo.IId.NameId,
		CloudOSAPI:   "CreateVpc()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	//=========================
	// VPC 생성
	//=========================
	request := vpc.NewCreateVpcRequest()
	request.VpcName = common.StringPtr(vpcReqInfo.IId.NameId)
	request.CidrBlock = common.StringPtr(vpcReqInfo.IPv4_CIDR)

	var tags []*vpc.Tag
	for _, inputTag := range vpcReqInfo.TagList {
		tags = append(tags, &vpc.Tag{
			Key:   common.StringPtr(inputTag.Key),
			Value: common.StringPtr(inputTag.Value),
		})
	}

	request.Tags = tags

	callLogStart := call.Start()
	response, err := VPCHandler.Client.CreateVpc(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	cblogger.Debug(response.ToJsonString())
	//cblogger.Debug(result)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.VPCInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	newVpcId := *response.Response.Vpc.VpcId // Subnet이 포함된 정보를 전달해야 하기 때문에 생성된 VPC Id를 보관함.

	//=========================
	// Subnet 생성
	//========================
	requestSubnet := vpc.NewCreateSubnetsRequest()

	requestSubnet.VpcId = common.StringPtr(newVpcId)
	requestSubnet.Subnets = []*vpc.SubnetInput{}

	for _, curSubnet := range vpcReqInfo.SubnetInfoList {
		cblogger.Infof("[%s] Subnet processing", curSubnet.IId.NameId)
		subnetZoneId := zoneId
		if curSubnet.Zone != "" {
			subnetZoneId = curSubnet.Zone
		}

		reqSubnet := &vpc.SubnetInput{
			CidrBlock:  common.StringPtr(curSubnet.IPv4_CIDR),
			SubnetName: common.StringPtr(curSubnet.IId.NameId),
			Zone:       common.StringPtr(subnetZoneId),
			//RouteTableId: common.StringPtr("route"),
		}
		requestSubnet.Subnets = append(requestSubnet.Subnets, reqSubnet)
	}

	requestSubnet.Tags = tags

	responseSubnet, errSubnet := VPCHandler.Client.CreateSubnets(requestSubnet)
	if errSubnet != nil {
		cblogger.Error(errSubnet)
		// rollback: the VPC was created, so it must not be left behind
		return irs.VPCInfo{}, VPCHandler.rollbackCreateVPC(newVpcId, errSubnet)
	}
	cblogger.Debug(responseSubnet.ToJsonString())

	createdSubnetIds := []string{}
	for _, subnet := range responseSubnet.Response.SubnetSet {
		if subnet != nil && subnet.SubnetId != nil {
			createdSubnetIds = append(createdSubnetIds, *subnet.SubnetId)
		}
	}

	// Get the latest VPC info including the created subnets. Tencent's Describe APIs are eventually
	// consistent: right after the create, GetVPC can return "VPC Not found" or a VPC without its new
	// subnets (observed with concurrent VPC creates), so wait until the VPC and all subnets are visible.
	retVpcInfo, errVpc := VPCHandler.waitForVPCWithSubnets(newVpcId, createdSubnetIds)
	if errVpc != nil {
		cblogger.Error(errVpc)
		return irs.VPCInfo{}, VPCHandler.rollbackCreateVPC(newVpcId, errVpc)
	}
	retVpcInfo.IId.NameId = vpcReqInfo.IId.NameId // 생성 시에는 NameId는 cb-spider를 위해 요청 받은 값을 그대로 리턴해야 함.

	return retVpcInfo, nil
}

const (
	vpcCreateVisibleMaxTry   = 20
	vpcCreateVisibleInterval = 3 * time.Second
)

// waitForVPCWithSubnets gets the VPC until it is found with all the given subnets (up to ~60 seconds).
func (VPCHandler *TencentVPCHandler) waitForVPCWithSubnets(vpcId string, subnetIds []string) (irs.VPCInfo, error) {
	var lastErr error
	for try := 1; try <= vpcCreateVisibleMaxTry; try++ {
		vpcInfo, err := VPCHandler.GetVPC(irs.IID{SystemId: vpcId})
		if err == nil {
			found := map[string]bool{}
			for _, subnet := range vpcInfo.SubnetInfoList {
				found[subnet.IId.SystemId] = true
			}
			missing := []string{}
			for _, id := range subnetIds {
				if !found[id] {
					missing = append(missing, id)
				}
			}
			if len(missing) == 0 {
				return vpcInfo, nil
			}
			err = fmt.Errorf("subnets %v of VPC %s are not visible yet", missing, vpcId)
		}
		lastErr = err
		cblogger.Infof("waiting for the created VPC %s to be visible (try %d/%d): %v", vpcId, try, vpcCreateVisibleMaxTry, err)
		time.Sleep(vpcCreateVisibleInterval)
	}
	return irs.VPCInfo{}, fmt.Errorf("the created VPC %s is not visible with all its subnets: %w", vpcId, lastErr)
}

// rollbackCreateVPC deletes a VPC (and its subnets) created by a failed CreateVPC and returns the cause,
// with the rollback error if the rollback failed too.
func (VPCHandler *TencentVPCHandler) rollbackCreateVPC(vpcId string, cause error) error {
	cblogger.Infof("<<ROLLBACK:TRY:VPC-CSP>> %s", vpcId)
	if _, err := VPCHandler.DeleteVPC(irs.IID{SystemId: vpcId}); err != nil {
		cblogger.Error(err)
		return fmt.Errorf("%v; failed to roll back the created VPC %s: %v", cause, vpcId, err)
	}
	return fmt.Errorf("%v; the created VPC %s was rolled back", cause, vpcId)
}

// VPC 정보를 추출함
func ExtractVpcDescribeInfo(vpcInfo *vpc.Vpc) irs.VPCInfo {
	// cblogger.Debug("전달 받은 내용")
	// cblogger.Debug(vpcInfo)
	resVpcInfo := irs.VPCInfo{
		//NameId는 사용되지 않기 때문에 전달할 필요가 없지만 Tencent는 Name도 필수로 들어가니 전달함.
		IId:       irs.IID{SystemId: *vpcInfo.VpcId, NameId: *vpcInfo.VpcName},
		IPv4_CIDR: *vpcInfo.CidrBlock,
	}

	if vpcInfo.TagSet != nil {
		var tagList []irs.KeyValue
		for _, tag := range vpcInfo.TagSet {
			tagList = append(tagList, irs.KeyValue{
				Key:   *tag.Key,
				Value: *tag.Value,
			})
		}
		resVpcInfo.TagList = tagList
	}

	// 2025-03-13 StructToKeyValueList 사용으로 변경
	resVpcInfo.KeyValueList = irs.StructToKeyValueList(vpcInfo)
	return resVpcInfo
}

func (VPCHandler *TencentVPCHandler) ListVPC() ([]*irs.VPCInfo, error) {
	cblogger.Info("Start")

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: "ListVPC",
		CloudOSAPI:   "DescribeVpcs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	var vpcSet []*vpc.Vpc
	var offset uint64 = 0
	limit := uint64(100)

	callLogStart := call.Start()
	for {
		request := vpc.NewDescribeVpcsRequest()
		request.Offset = common.StringPtr(strconv.FormatUint(offset, 10))
		request.Limit = common.StringPtr(strconv.FormatUint(limit, 10))

		response, err := VPCHandler.Client.DescribeVpcs(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))
			cblogger.Error(err)
			return nil, err
		}
		cblogger.Debug(response.ToJsonString())

		vpcSet = append(vpcSet, response.Response.VpcSet...)
		if response.Response.TotalCount == nil || uint64(len(vpcSet)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("VPC Count : ", len(vpcSet))

	var vpcInfoList []*irs.VPCInfo
	for _, curVpc := range vpcSet {
		cblogger.Debugf("[%s] VPC Infomation reteive - [%s]", *curVpc.VpcId, *curVpc.VpcName)
		vpcInfo, vpcErr := VPCHandler.GetVPC(irs.IID{SystemId: *curVpc.VpcId})
		// cblogger.Info("==>조회 결과")
		// cblogger.Debug(vpcInfo)
		if vpcErr != nil {
			cblogger.Error(vpcErr)
			return nil, vpcErr
		}
		vpcInfoList = append(vpcInfoList, &vpcInfo)
	}

	cblogger.Debugf("Number of Return Results List : [%d]", len(vpcInfoList))
	// cblogger.Debug(vpcInfoList)
	return vpcInfoList, nil
}

// cb-spider 정책상 이름 기반으로 중복 생성을 막아야 함.
func (VPCHandler *TencentVPCHandler) isExist(chkName string) (bool, error) {
	cblogger.Debugf("chkName : %s", chkName)

	request := vpc.NewDescribeVpcsRequest()
	request.Filters = []*vpc.Filter{
		&vpc.Filter{
			Name:   common.StringPtr("vpc-name"),
			Values: common.StringPtrs([]string{chkName}),
		},
	}

	response, err := VPCHandler.Client.DescribeVpcs(request)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	if *response.Response.TotalCount < 1 {
		return false, nil
	}

	cblogger.Infof("VPC information found - VpcId:[%s] / VpcName:[%s]", *response.Response.VpcSet[0].VpcId, *response.Response.VpcSet[0].VpcName)
	return true, nil
}

func (VPCHandler *TencentVPCHandler) GetVPC(vpcIID irs.IID) (irs.VPCInfo, error) {
	cblogger.Info("VPC IID : ", vpcIID.SystemId)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: "GetVPC",
		CloudOSAPI:   "DescribeVpcs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := vpc.NewDescribeVpcsRequest()
	request.VpcIds = common.StringPtrs([]string{vpcIID.SystemId})

	callLogStart := call.Start()
	response, err := VPCHandler.Client.DescribeVpcs(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		cblogger.Errorf("An API error has returned: %s", err.Error())
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		return irs.VPCInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug("Number of VPCs : ", *response.Response.TotalCount)
	if *response.Response.TotalCount < 1 {
		return irs.VPCInfo{}, errors.New("Notfound: '" + vpcIID.SystemId + "' VPC Not found")
	}

	vpcInfo := ExtractVpcDescribeInfo(response.Response.VpcSet[0])
	cblogger.Debug(vpcInfo)

	//=======================
	// Subnet 처리
	//=======================
	var errSubnet error
	vpcInfo.SubnetInfoList, errSubnet = VPCHandler.ListSubnet(vpcIID.SystemId)
	if errSubnet != nil {
		callogger.Error(errSubnet)
		return vpcInfo, errSubnet
	}

	return vpcInfo, nil
}

func (VPCHandler *TencentVPCHandler) DeleteVPC(vpcIID irs.IID) (bool, error) {
	cblogger.Infof("Delete VPC : [%s]", vpcIID.SystemId)

	// Delete the subnets first, then the VPC.
	// DeleteVpc alone kept failing with "ResourceInUse: UsedIp" for an hour after a TKE cluster (with a
	// removed node pool) in the VPC was deleted, although the subnet showed no used IP. An explicit
	// DeleteSubnet succeeded and the VPC could be deleted shortly after (observed 2026-11-30).
	// Subnets are deleted only if none of them has a used IP, so that a VPC still in use (e.g. a VM in one
	// subnet) fails as a whole as before, instead of losing only its empty subnets.
	// Right after the last user of an IP is gone (e.g. the nodes of a deleted TKE cluster), Tencent
	// still counts the IP as used for a while: first in the subnet (AvailableIpAddressCount), then in
	// the VPC (DeleteVpc fails with "ResourceInUse: UsedIp"). Observed: the node CVM and ENI were gone
	// 22s after the cluster delete, the subnet count cleared at ~50s and DeleteVpc succeeded at 91s
	// (~150s in another run). While nothing in the VPC holds an IP, wait for the counts to catch up.
	deadline := time.Now().Add(vpcIpReleaseWaitTimeout)
	var subnetIds []string
	err := retryWhileVpcIpsReleasing(deadline, vpcIpReleaseWaitInterval, func() error {
		var getErr error
		subnetIds, getErr = VPCHandler.getEmptySubnetIds(vpcIID.SystemId)
		return getErr
	}, func(error) (bool, error) {
		return VPCHandler.vpcIpsReleasing(vpcIID.SystemId, true)
	})
	if err != nil {
		cblogger.Error(err)
		return false, err
	}
	for _, subnetId := range subnetIds {
		if _, err := VPCHandler.RemoveSubnet(vpcIID, irs.IID{SystemId: subnetId}); err != nil {
			if strings.Contains(err.Error(), "ResourceNotFound") || strings.Contains(err.Error(), "NotFound") {
				continue // already deleted
			}
			return false, fmt.Errorf("failed to delete the subnet %s before deleting the VPC %s: %w",
				subnetId, vpcIID.SystemId, err)
		}
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcIID.SystemId,
		CloudOSAPI:   "DeleteVpc()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := vpc.NewDeleteVpcRequest()
	request.VpcId = common.StringPtr(vpcIID.SystemId)

	callLogStart := call.Start()
	err = retryWhileVpcIpsReleasing(deadline, vpcIpReleaseWaitInterval, func() error {
		_, deleteErr := VPCHandler.Client.DeleteVpc(request)
		return deleteErr
	}, func(deleteErr error) (bool, error) {
		if !isTencentUsedIpInUse(deleteErr) {
			return false, nil
		}
		// The subnets are deleted by now, so only an ENI could still hold an IP.
		return VPCHandler.vpcIpsReleasing(vpcIID.SystemId, false)
	})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		cblogger.Errorf("An API error has returned: %s", err.Error())
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		return false, err
	}
	callogger.Info(call.String(callLogInfo))

	return true, nil
}

var (
	vpcIpReleaseWaitTimeout  = 5 * time.Minute
	vpcIpReleaseWaitInterval = 15 * time.Second
)

// retryWhileVpcIpsReleasing runs attempt until it succeeds, or until it fails and releasing reports
// that the failure is not only Tencent's IP count catching up, or until the deadline. It returns the
// last attempt error.
func retryWhileVpcIpsReleasing(deadline time.Time, interval time.Duration, attempt func() error, releasing func(error) (bool, error)) error {
	for {
		err := attempt()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		ok, checkErr := releasing(err)
		if checkErr != nil {
			cblogger.Warnf("could not check whether the IPs of the VPC are being released: %v", checkErr)
			return err
		}
		if !ok {
			return err
		}
		cblogger.Infof("the VPC still counts released IPs as used; retrying in %v: %v", interval, err)
		time.Sleep(interval)
	}
}

// isTencentUsedIpInUse reports whether err is "ResourceInUse ... UsedIp", the DeleteVpc error for a
// VPC that Tencent still counts as having a used IP.
func isTencentUsedIpInUse(err error) bool {
	return err != nil && strings.Contains(err.Error(), "ResourceInUse") && strings.Contains(err.Error(), "UsedIp")
}

// vpcIpsReleasing reports whether nothing in the VPC holds an IP: no ENI (a CVM, also a TKE node, has
// one) and, if checkSubnets, no IP listed by DescribeUsedIpAddress in any subnet. Then a used IP count
// is only Tencent catching up after a release.
func (VPCHandler *TencentVPCHandler) vpcIpsReleasing(vpcId string, checkSubnets bool) (bool, error) {
	eniRequest := vpc.NewDescribeNetworkInterfacesRequest()
	eniRequest.Filters = []*vpc.Filter{{Name: common.StringPtr("vpc-id"), Values: common.StringPtrs([]string{vpcId})}}
	eniRequest.Limit = common.Uint64Ptr(1)
	eniResponse, err := VPCHandler.Client.DescribeNetworkInterfaces(eniRequest)
	if err != nil {
		return false, err
	}
	if n := countOrLen(eniResponse.Response.TotalCount, len(eniResponse.Response.NetworkInterfaceSet)); n > 0 {
		cblogger.Infof("VPC %s still has %d ENIs; its used IPs are not only being released", vpcId, n)
		return false, nil
	}
	if !checkSubnets {
		return true, nil
	}

	subnetRequest := vpc.NewDescribeSubnetsRequest()
	subnetRequest.Filters = []*vpc.Filter{{Name: common.StringPtr("vpc-id"), Values: common.StringPtrs([]string{vpcId})}}
	subnetRequest.Limit = common.StringPtr("100")
	subnetResponse, err := VPCHandler.Client.DescribeSubnets(subnetRequest)
	if err != nil {
		return false, err
	}
	for _, subnet := range subnetResponse.Response.SubnetSet {
		if subnet.SubnetId == nil {
			continue
		}
		ipRequest := vpc.NewDescribeUsedIpAddressRequest()
		ipRequest.VpcId = common.StringPtr(vpcId)
		ipRequest.SubnetId = subnet.SubnetId
		ipRequest.Limit = common.Uint64Ptr(100)
		ipResponse, err := VPCHandler.Client.DescribeUsedIpAddress(ipRequest)
		if err != nil {
			return false, err
		}
		if holders := activeIpHolders(ipResponse.Response.IpAddressStates); len(holders) > 0 {
			cblogger.Infof("subnet %s of VPC %s still has IPs used by %v; they are not only being released", *subnet.SubnetId, vpcId, holders)
			return false, nil
		}
	}
	return true, nil
}

// activeIpHolders returns the resources that hold the used IPs, leaving out CVM instances (ins-) and
// ENIs (eni-): the VPC has no ENI left when this is called, so those entries are still listed only
// because Tencent has not caught up yet (seen for ~30s after the CVM was gone).
func activeIpHolders(states []*vpc.IpAddressStates) []string {
	var holders []string
	for _, state := range states {
		if state == nil {
			continue
		}
		resourceId := ""
		if state.ResourceId != nil {
			resourceId = *state.ResourceId
		}
		if strings.HasPrefix(resourceId, "ins-") || strings.HasPrefix(resourceId, "eni-") {
			continue
		}
		resourceType := ""
		if state.ResourceType != nil {
			resourceType = *state.ResourceType
		}
		holders = append(holders, fmt.Sprintf("%s(%s)", resourceId, resourceType))
	}
	return holders
}

// countOrLen returns the total count of a list response, or the length of the returned page when the
// response has no total count.
func countOrLen(total *uint64, pageLen int) uint64 {
	if total != nil {
		return *total
	}
	return uint64(pageLen)
}

// getEmptySubnetIds returns the IDs of all subnets of the VPC. It returns an error, without deleting
// anything, if any subnet has a used IP address (AvailableIpAddressCount < TotalIpAddressCount).
func (VPCHandler *TencentVPCHandler) getEmptySubnetIds(vpcId string) ([]string, error) {
	var subnetIds, inUse []string
	var offset, limit uint64 = 0, 100
	for {
		request := vpc.NewDescribeSubnetsRequest()
		request.Filters = []*vpc.Filter{{Name: common.StringPtr("vpc-id"), Values: common.StringPtrs([]string{vpcId})}}
		request.Offset = common.StringPtr(strconv.FormatUint(offset, 10))
		request.Limit = common.StringPtr(strconv.FormatUint(limit, 10))
		response, err := VPCHandler.Client.DescribeSubnets(request)
		if err != nil {
			return nil, err
		}
		for _, subnet := range response.Response.SubnetSet {
			if subnet.SubnetId == nil {
				continue
			}
			subnetIds = append(subnetIds, *subnet.SubnetId)
			if subnet.AvailableIpAddressCount != nil && subnet.TotalIpAddressCount != nil &&
				*subnet.AvailableIpAddressCount < *subnet.TotalIpAddressCount {
				inUse = append(inUse, fmt.Sprintf("%s(%d IPs in use)", *subnet.SubnetId,
					*subnet.TotalIpAddressCount-*subnet.AvailableIpAddressCount))
			}
		}
		if uint64(len(response.Response.SubnetSet)) < limit {
			break
		}
		offset += limit
	}
	if len(inUse) > 0 {
		return nil, fmt.Errorf("VPC %s is in use: its subnets %v have used IP addresses", vpcId, inUse)
	}
	return subnetIds, nil
}

func (VPCHandler *TencentVPCHandler) ListSubnet(reqVpcId string) ([]irs.SubnetInfo, error) {
	cblogger.Infof("reqVpcId : [%s]", reqVpcId)
	var arrSubnetInfoList []irs.SubnetInfo

	/*
		// logger for HisCall
		callogger := call.GetLogger("HISCALL")
		callLogInfo := call.CLOUDLOGSCHEMA{
			CloudOS:      call.TENCENT,
			RegionZone:   VPCHandler.Region.Zone,
			ResourceType: call.VPCSUBNET,
			ResourceName: "ListSubnet - VpcId:" + reqVpcId,
			CloudOSAPI:   "DescribeSubnets()",
			ElapsedTime:  "",
			ErrorMSG:     "",
		}
	*/

	var subnetSet []*vpc.Subnet
	var offset uint64 = 0
	limit := uint64(100)

	for {
		request := vpc.NewDescribeSubnetsRequest()
		request.Filters = []*vpc.Filter{
			&vpc.Filter{
				Name:   common.StringPtr("vpc-id"),
				Values: common.StringPtrs([]string{reqVpcId}),
			},
		}
		request.Offset = common.StringPtr(strconv.FormatUint(offset, 10))
		request.Limit = common.StringPtr(strconv.FormatUint(limit, 10))

		// callLogStart := call.Start()
		response, err := VPCHandler.Client.DescribeSubnets(request)
		// callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		//cblogger.Debug(response.ToJsonString())
		cblogger.Debug(response)
		if err != nil {
			// callLogInfo.ErrorMSG = err.Error()
			// callogger.Error(call.String(callLogInfo))
			cblogger.Error(err)
			return nil, err
		}
		// callogger.Info(call.String(callLogInfo))

		subnetSet = append(subnetSet, response.Response.SubnetSet...)
		if response.Response.TotalCount == nil || uint64(len(subnetSet)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}

	for _, curSubnet := range subnetSet {
		cblogger.Infof("[%s] Check Subnet Information", *curSubnet.SubnetId)
		resSubnetInfo := irs.SubnetInfo{
			IId:       irs.IID{SystemId: *curSubnet.SubnetId, NameId: *curSubnet.SubnetName},
			IPv4_CIDR: *curSubnet.CidrBlock,
			//Status:    *subnetInfo.State,
		}

		if curSubnet.TagSet != nil {
			var tagList []irs.KeyValue
			for _, tag := range curSubnet.TagSet {
				tagList = append(tagList, irs.KeyValue{
					Key:   *tag.Key,
					Value: *tag.Value,
				})
			}
			resSubnetInfo.TagList = tagList
		}

		// 2025-03-13 StructToKeyValueList 사용으로 변경
		resSubnetInfo.KeyValueList = irs.StructToKeyValueList(curSubnet)
		// keyValueList := []irs.KeyValue{
		// 	{Key: "VpcId", Value: *curSubnet.VpcId},
		// 	{Key: "IsDefault", Value: strconv.FormatBool(*curSubnet.IsDefault)},
		// 	{Key: "AvailabilityZone", Value: *curSubnet.Zone},
		// }
		// resSubnetInfo.KeyValueList = keyValueList
		arrSubnetInfoList = append(arrSubnetInfoList, resSubnetInfo)
	}

	return arrSubnetInfoList, nil
}

// 동일 이름으로 생성되는 것을 막기 위해 중복 체크함.
// reqSubnetNameId : 서브넷 Name
func (VPCHandler *TencentVPCHandler) isExistSubnet(reqSubnetNameId string) (bool, error) {
	cblogger.Infof("reqSubnetNameId : [%s]", reqSubnetNameId)

	request := vpc.NewDescribeSubnetsRequest()
	request.Filters = []*vpc.Filter{
		&vpc.Filter{
			Name:   common.StringPtr("subnet-name"),
			Values: common.StringPtrs([]string{reqSubnetNameId}),
		},
	}

	//cblogger.Debug(request)
	response, err := VPCHandler.Client.DescribeSubnets(request)
	//cblogger.Debug("서브넷 실행 결과")
	//cblogger.Debug(response)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	if *response.Response.TotalCount < 1 {
		return false, nil
	}

	return true, nil
}

func (VPCHandler *TencentVPCHandler) AddSubnet(vpcIID irs.IID, subnetInfo irs.SubnetInfo) (irs.VPCInfo, error) {
	cblogger.Infof("[%s] Add Subnet - CIDR : %s", subnetInfo.IId.NameId, subnetInfo.IPv4_CIDR)

	zoneId := VPCHandler.Region.Zone
	if subnetInfo.Zone != "" {
		zoneId = subnetInfo.Zone
	}
	cblogger.Infof("Zone : %s", zoneId)
	if zoneId == "" {
		cblogger.Error("Connection information does not contain Zone information.")
		return irs.VPCInfo{}, errors.New("Connection information does not contain Zone information.")
	}

	if subnetInfo.IId.NameId == "" {
		return irs.VPCInfo{}, errors.New("No SubnetId information to create.")
	}

	isExit, errSubnetInfo := VPCHandler.isExistSubnet(subnetInfo.IId.NameId)
	if errSubnetInfo != nil {
		cblogger.Error(errSubnetInfo)
		return irs.VPCInfo{}, errSubnetInfo
	}

	cblogger.Info("Subnet presence or absence : ")
	cblogger.Info(isExit)

	if isExit {
		cblogger.Errorf("[%S] returns an error with existing information without creating it because Subnet already exists.", subnetInfo.IId.NameId)
		return irs.VPCInfo{}, errors.New("InvalidVNetwork.Duplicate: The Subnet '" + subnetInfo.IId.NameId + "' already exists.")
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcIID.SystemId,
		CloudOSAPI:   "CreateSubnet()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := vpc.NewCreateSubnetRequest()

	request.VpcId = common.StringPtr(vpcIID.SystemId)
	request.SubnetName = common.StringPtr(subnetInfo.IId.NameId)
	request.CidrBlock = common.StringPtr(subnetInfo.IPv4_CIDR)
	request.Zone = common.StringPtr(zoneId)

	var tags []*vpc.Tag
	for _, inputTag := range subnetInfo.TagList {
		tags = append(tags, &vpc.Tag{
			Key:   common.StringPtr(inputTag.Key),
			Value: common.StringPtr(inputTag.Value),
		})
	}

	request.Tags = tags

	callLogStart := call.Start()
	response, err := VPCHandler.Client.CreateSubnet(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	cblogger.Debug(response.ToJsonString())
	cblogger.Debug(response)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.VPCInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	retVpcInfo, errVpcInfo := VPCHandler.GetVPC(vpcIID)
	if errVpcInfo != nil {
		cblogger.Error(errVpcInfo)
		return irs.VPCInfo{}, err
	}

	//retVpcInfo.SubnetInfoList[0].IId.NameId = vpcReqInfo.IId.NameId // 생성 시에는 NameId는 요청 받은 값으로 리턴해야 함.

	return retVpcInfo, nil
}

func (VPCHandler *TencentVPCHandler) RemoveSubnet(vpcIID irs.IID, subnetIID irs.IID) (bool, error) {
	cblogger.Infof("[%s] Delete [%s] Subnet on VPC", vpcIID.SystemId, subnetIID.SystemId)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcIID.SystemId,
		CloudOSAPI:   "DeleteSubnet()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := vpc.NewDeleteSubnetRequest()
	request.SubnetId = common.StringPtr(subnetIID.SystemId)

	callLogStart := call.Start()
	response, err := VPCHandler.Client.DeleteSubnet(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return false, err
	}
	cblogger.Debug(response.ToJsonString())
	callogger.Info(call.String(callLogInfo))

	return true, nil
}

func (vpcHandler *TencentVPCHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID

	callLogInfo := GetCallLogScheme(vpcHandler.Region, call.VPCSUBNET, "ListIID", "DescribeVpcs()")

	var offset uint64 = 0
	limit := uint64(100)

	start := call.Start()
	for {
		request := vpc.NewDescribeVpcsRequest()
		request.Offset = common.StringPtr(strconv.FormatUint(offset, 10))
		request.Limit = common.StringPtr(strconv.FormatUint(limit, 10))

		response, err := vpcHandler.Client.DescribeVpcs(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(start)
			callLogInfo.ErrorMSG = err.Error()
			calllogger.Error(call.String(callLogInfo))
			cblogger.Error(err)
			return nil, err
		}
		cblogger.Debug(response.ToJsonString())

		for _, curVpc := range response.Response.VpcSet {
			cblogger.Debugf("[%s] VPC information retrieval", *curVpc.VpcId)
			iid := irs.IID{SystemId: *curVpc.VpcId}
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

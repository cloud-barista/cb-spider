// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by zephy@mz.co.kr, 2019.09.
// by devunet@mz.co.kr, 2020.04.

// VPC & Subnet 처리 (AlibabaCloud's Subnet --> VSwitch 임)
package resources

import (
	"errors"
	"fmt"
	"strings"
	"time"

	//vpc "github.com/alibabacloud-go/vpc-20160428/v6/client"

	cs2015 "github.com/alibabacloud-go/cs-20151215/v4/client"
	ecs2014 "github.com/alibabacloud-go/ecs-20140526/v4/client"
	"github.com/alibabacloud-go/tea/tea"
	vpc2016 "github.com/alibabacloud-go/vpc-20160428/v6/client"
	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/vpc"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	/*
		"github.com/aliyun/alibaba-cloud-sdk-go/sdk/errors"
		"github.com/aliyun/alibaba-cloud-sdk-go/services/vpc"
		idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
		irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
		"github.com/davecgh/go-spew/spew"
	*/)

type AlibabaVPCHandler struct {
	Region idrv.RegionInfo
	Client *vpc.Client

	// Used by DeleteVPC to clean up the NAT Gateway that CreateCluster creates in the VPC
	Vpc2016Client *vpc2016.Client
	CsClient      *cs2015.Client
	EcsClient     *ecs2014.Client
}

func (VPCHandler *AlibabaVPCHandler) CreateVPC(vpcReqInfo irs.VPCReqInfo) (irs.VPCInfo, error) {
	cblogger.Debug(vpcReqInfo)

	request := vpc.CreateCreateVpcRequest()
	request.Scheme = "https"
	request.VpcName = vpcReqInfo.IId.NameId
	request.CidrBlock = vpcReqInfo.IPv4_CIDR

	// tag 받아서 배열로 추가

	if vpcReqInfo.TagList != nil && len(vpcReqInfo.TagList) > 0 {

		vpcTags := []vpc.CreateVpcTag{}
		for _, vpcTag := range vpcReqInfo.TagList {
			tag0 := vpc.CreateVpcTag{
				Key:   vpcTag.Key,
				Value: vpcTag.Value,
			}
			vpcTags = append(vpcTags, tag0)

		}
		request.Tag = &vpcTags
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcReqInfo.IId.NameId,
		CloudOSAPI:   "CreateVpc()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	response, err := VPCHandler.Client.CreateVpc(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Info(response)
	//cblogger.Debug(response)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.VPCInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	//VPC를 생성하면 Pending 상태라서 Subnet을 추가할 수 없기 때문에 Available로 바뀔 때까지 대기함.
	err = VPCHandler.WaitForRun(response.VpcId)
	if err != nil {
		cblogger.Error(err)
		return irs.VPCInfo{}, err
	}

	//==========================
	// Subnet 생성
	//==========================
	cblogger.Info("Subnet creation started")
	//var resSubnetList []irs.SubnetInfo
	for _, curSubnet := range vpcReqInfo.SubnetInfoList {
		cblogger.Infof("[%s] Subnet 생성", curSubnet.IId.NameId)
		resSubnet, errSubnet := VPCHandler.CreateSubnet(response.VpcId, curSubnet)

		cblogger.Info(resSubnet)
		if errSubnet != nil {
			return irs.VPCInfo{}, errSubnet
		}
	}

	//생성된 Subnet을 포함한 VPC의 최신 정보를 조회함.
	retVpcInfo, errVpc := VPCHandler.GetVPC(irs.IID{SystemId: response.VpcId})
	if errVpc != nil {
		cblogger.Error(errVpc)
		return irs.VPCInfo{}, errVpc
	}
	retVpcInfo.IId.NameId = vpcReqInfo.IId.NameId // NameId는 요청 받은 값으로 리턴해야 함.

	// if vpcReqInfo.TagList != nil && len(vpcReqInfo.TagList) > 0 {
	// 	//tagHandler.Client, tagHandler.Region, resType, resIID, key
	// 	for _, vpcTag := range vpcReqInfo.TagList {
	// 		response, err := AddVpcTags(VPCHandler.Client, VPCHandler.Region, irs.RSType("VPC"), retVpcInfo.IId, vpcTag)
	// 		cblogger.Info("AddVpcTage", response)
	// 		if err != nil {
	// 			cblogger.Error(errVpc)
	// 		}
	// 		cblogger.Debug("vpc add tag response ", response)
	// 	}
	// }
	return retVpcInfo, nil
}

func (VPCHandler *AlibabaVPCHandler) CreateSubnet(vpcId string, reqSubnetInfo irs.SubnetInfo) (irs.SubnetInfo, error) {
	cblogger.Debug(reqSubnetInfo)

	/*
		vpcInfo, errVpcInfo := VPCHandler.GetSubnet(reqSubnetInfo.IId.SystemId)
		if errVpcInfo == nil {
			cblogger.Errorf("이미 [%S] Subnet이 존재하기 때문에 생성하지 않고 기존 정보와 함께 에러를 리턴함.", reqSubnetInfo.IId.SystemId)
			cblogger.Info(vpcInfo)
			return vpcInfo, errors.New("InvalidVNetwork.Duplicate: The Subnet '" + reqSubnetInfo.IId.SystemId + "' already exists.")
		}
	*/

	zoneId := VPCHandler.Region.Zone
	if reqSubnetInfo.Zone != "" {
		zoneId = reqSubnetInfo.Zone
	}
	//서브넷 생성
	request := vpc.CreateCreateVSwitchRequest()
	request.Scheme = "https"
	request.VpcId = vpcId
	request.CidrBlock = reqSubnetInfo.IPv4_CIDR
	request.VSwitchName = reqSubnetInfo.IId.NameId
	request.ZoneId = zoneId
	// 0717 tag 추가

	if reqSubnetInfo.TagList != nil && len(reqSubnetInfo.TagList) > 0 {

		subnetTags := []vpc.CreateVSwitchTag{}
		for _, vpcTag := range reqSubnetInfo.TagList {
			tag0 := vpc.CreateVSwitchTag{
				Key:   vpcTag.Key,
				Value: vpcTag.Value,
			}
			subnetTags = append(subnetTags, tag0)

		}
		request.Tag = &subnetTags
	}

	/////

	cblogger.Info(request)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   zoneId,
		ResourceType: call.VPCSUBNET,
		ResourceName: reqSubnetInfo.IId.NameId,
		CloudOSAPI:   "CreateVSwitch()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	response, err := VPCHandler.Client.CreateVSwitch(request)
	cblogger.Info(response)
	if err != nil {
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err.Error())
		return irs.SubnetInfo{}, err
	}
	if err := VPCHandler.WaitForSubnetAvailable(response.VSwitchId); err != nil {
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err.Error())
		return irs.SubnetInfo{}, err
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))
	//cblogger.Debug(response)

	//subnetInfo, errSunetInfo := VPCHandler.GetSubnet(response.VSwitchId)
	subnetInfo, errSunetInfo := GetSubnet(VPCHandler.Client, response.VSwitchId, zoneId)
	if errSunetInfo != nil {
		cblogger.Error(subnetInfo)
		return irs.SubnetInfo{}, errSunetInfo
	}

	return subnetInfo, nil
}

func (VPCHandler *AlibabaVPCHandler) ListVPC() ([]*irs.VPCInfo, error) {
	cblogger.Info("Start")

	request := vpc.CreateDescribeVpcsRequest()
	request.Scheme = "https"
	request.PageNumber = requests.NewInteger(1)
	request.PageSize = requests.NewInteger(50)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: "List()",
		CloudOSAPI:   "DescribeVpcs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	var vpcInfoList []*irs.VPCInfo
	var vpcIds []string
	curPage := 1
	callLogStart := call.Start()
	for {
		result, err := VPCHandler.Client.DescribeVpcs(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			return nil, err
		}

		for _, curVpc := range result.Vpcs.Vpc {
			vpcIds = append(vpcIds, curVpc.VpcId)
		}

		if len(vpcIds) >= result.TotalCount {
			break
		}
		curPage++
		request.PageNumber = requests.NewInteger(curPage)
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	for _, vpcId := range vpcIds {
		cblogger.Infof("[%s] VPC information retrieval", vpcId)
		vpcInfo, vpcErr := VPCHandler.GetVPC(irs.IID{SystemId: vpcId})
		if vpcErr != nil {
			return nil, vpcErr
		}
		vpcInfoList = append(vpcInfoList, &vpcInfo)
	}

	return vpcInfoList, nil
}

// VPC 정보를 추출함
func ExtractVpcDescribeInfo(vpcInfo *vpc.Vpc) irs.VPCInfo {
	aliVpcInfo := irs.VPCInfo{
		IId:       irs.IID{NameId: vpcInfo.VpcName, SystemId: vpcInfo.VpcId},
		IPv4_CIDR: vpcInfo.CidrBlock,
	}

	tagList := []irs.KeyValue{}
	for _, aliTag := range vpcInfo.Tags.Tag {
		sTag := irs.KeyValue{}
		sTag.Key = aliTag.Key
		sTag.Value = aliTag.Value

		tagList = append(tagList, sTag)
	}
	aliVpcInfo.TagList = tagList

	// 2025-03-13 StructToKeyValueList 사용으로 변경
	aliVpcInfo.KeyValueList = irs.StructToKeyValueList(vpcInfo)
	// keyValueList := []irs.KeyValue{
	// 	{Key: "IsDefault", Value: strconv.FormatBool(vpcInfo.IsDefault)},
	// 	{Key: "Status", Value: vpcInfo.Status},
	// 	{Key: "VRouterId", Value: vpcInfo.VRouterId},
	// 	{Key: "RegionId", Value: vpcInfo.RegionId},
	// }
	// aliVpcInfo.KeyValueList = keyValueList

	return aliVpcInfo
}

// Pending , Available
func (VPCHandler *AlibabaVPCHandler) WaitForRun(vpcId string) error {
	cblogger.Debug("======> Waiting until VPC is running.")

	maxRetryCnt := 20
	curRetryCnt := 0
	status := ""
	request := vpc.CreateDescribeVpcsRequest()
	request.Scheme = "https"
	request.VpcId = vpcId

	for {
		result, err := VPCHandler.Client.DescribeVpcs(request)
		if err != nil {
			return err
		}

		if len(result.Vpcs.Vpc) < 1 {
			return errors.New("Not found")
		}

		status = result.Vpcs.Vpc[0].Status
		cblogger.Info("===>VPC Status : ", status)
		if strings.EqualFold(status, "Pending") {
			curRetryCnt++
			cblogger.Debug("Waiting for 1 second and then querying because the VPC status is not Available.")
			time.Sleep(time.Second * 3)
			if curRetryCnt > maxRetryCnt {
				cblogger.Error("Forcing termination as the VPC status remains unchanged as Available for a long time.")
			}
		} else {
			if strings.EqualFold(status, "Available") {
				break
			} else {
				return errors.New("Unknown VPC Status value.")
			}
		}
	}

	return nil
}

func (VPCHandler *AlibabaVPCHandler) WaitForSubnetAvailable(vSwitchId string) error {
	cblogger.Debugf("======> Waiting until VSwitch [%s] is available.", vSwitchId)

	maxRetryCnt := 20
	curRetryCnt := 0

	request := vpc.CreateDescribeVSwitchesRequest()
	request.Scheme = "https"
	request.VSwitchId = vSwitchId

	for {
		result, err := VPCHandler.Client.DescribeVSwitches(request)
		if err != nil {
			return err
		}

		if len(result.VSwitches.VSwitch) < 1 {
			return errors.New("VSwitch [" + vSwitchId + "] not found while waiting for Available status.")
		}

		status := result.VSwitches.VSwitch[0].Status
		cblogger.Infof("===>VSwitch [%s] Status : %s", vSwitchId, status)
		if strings.EqualFold(status, "Available") {
			cblogger.Infof("VSwitch [%s] is now Available.", vSwitchId)
			break
		}

		curRetryCnt++
		if curRetryCnt > maxRetryCnt {
			return errors.New("Timeout: VSwitch [" + vSwitchId + "] did not become Available within 1 minute.")
		}
		cblogger.Debugf("Waiting for VSwitch [%s] to become Available. (%d/%d)", vSwitchId, curRetryCnt, maxRetryCnt)
		time.Sleep(time.Second * 3)
	}

	return nil
}

func (VPCHandler *AlibabaVPCHandler) WaitForSubnetDeleted(vSwitchId string) error {
	cblogger.Debugf("======> Waiting until VSwitch [%s] is deleted.", vSwitchId)

	maxRetryCnt := 20
	curRetryCnt := 0

	request := vpc.CreateDescribeVSwitchesRequest()
	request.Scheme = "https"
	request.VSwitchId = vSwitchId

	for {
		result, err := VPCHandler.Client.DescribeVSwitches(request)
		if err != nil {
			return err
		}

		if len(result.VSwitches.VSwitch) < 1 {
			cblogger.Infof("VSwitch [%s] deletion confirmed.", vSwitchId)
			break
		}

		curRetryCnt++
		if curRetryCnt > maxRetryCnt {
			return errors.New("Timeout: VSwitch [" + vSwitchId + "] deletion did not complete within 1 minute.")
		}
		cblogger.Debugf("Waiting for VSwitch [%s] deletion. (%d/%d)", vSwitchId, curRetryCnt, maxRetryCnt)
		time.Sleep(time.Second * 3)
	}

	return nil
}

func (VPCHandler *AlibabaVPCHandler) WaitForVPCDeleted(vpcId string) error {
	cblogger.Debugf("======> Waiting until VPC [%s] is deleted.", vpcId)

	maxRetryCnt := 20
	curRetryCnt := 0

	request := vpc.CreateDescribeVpcsRequest()
	request.Scheme = "https"
	request.VpcId = vpcId

	for {
		result, err := VPCHandler.Client.DescribeVpcs(request)
		if err != nil {
			return err
		}

		if len(result.Vpcs.Vpc) < 1 {
			cblogger.Infof("VPC [%s] deletion confirmed.", vpcId)
			break
		}

		curRetryCnt++
		if curRetryCnt > maxRetryCnt {
			return errors.New("Timeout: VPC [" + vpcId + "] deletion did not complete within 1 minute.")
		}
		cblogger.Debugf("Waiting for VPC [%s] deletion. (%d/%d)", vpcId, curRetryCnt, maxRetryCnt)
		time.Sleep(time.Second * 3)
	}

	return nil
}

func (VPCHandler *AlibabaVPCHandler) GetVPC(vpcIID irs.IID) (irs.VPCInfo, error) {
	cblogger.Info("VPC IID : ", vpcIID.SystemId)

	request := vpc.CreateDescribeVpcsRequest()
	request.Scheme = "https"
	request.VpcId = vpcIID.SystemId

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcIID.SystemId,
		CloudOSAPI:   "DescribeVpcs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := VPCHandler.Client.DescribeVpcs(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(result)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return irs.VPCInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("VPC Count : ", len(result.Vpcs.Vpc))
	//if result.TotalCount < 1 {
	if len(result.Vpcs.Vpc) < 1 {
		return irs.VPCInfo{}, errors.New("Notfound: '" + vpcIID.SystemId + "' VPC Not found")
	}

	vpcInfo := ExtractVpcDescribeInfo(&result.Vpcs.Vpc[0])
	//cblogger.Debug(vpcInfo)

	//==========================
	// VPC의 서브넷들 처리
	//==========================
	var subnetInfoList []irs.SubnetInfo
	for _, curSubnet := range result.Vpcs.Vpc[0].VSwitchIds.VSwitchId {
		//cblogger.Infof("\n\n\n\n")
		//cblogger.Infof("---------------------------------------------------------------------")
		cblogger.Infof("[%s] VSwitch Information retrieval", curSubnet)
		// subnetInfo, errSubnet := VPCHandler.GetSubnet(curSubnet)
		subnetInfo, errSubnet := GetSubnet(VPCHandler.Client, curSubnet, VPCHandler.Region.Zone)

		if errSubnet != nil {
			// a VSwitch being deleted can vanish between DescribeVpcs and DescribeVSwitches: skip it
			if msg := errSubnet.Error(); strings.Contains(msg, "Not found") || strings.Contains(msg, "NotFound") || strings.Contains(msg, "does not exist") {
				cblogger.Infof("[%s] VSwitch no longer exists, so it is skipped", curSubnet)
				continue
			}
			cblogger.Errorf("[%s] VSwitch Information retrieval failed", curSubnet)
			cblogger.Error(errSubnet)
			return irs.VPCInfo{}, errSubnet
		}
		//cblogger.Infof("    =====> [%s] 조회 결과", curSubnet)
		//cblogger.Debug(subnetInfo)
		subnetInfoList = append(subnetInfoList, subnetInfo)
	}
	//cblogger.Info("===========> 서브넷 목록")
	//cblogger.Debug(subnetInfoList)

	vpcInfo.SubnetInfoList = subnetInfoList
	return vpcInfo, nil
}

//@TODO : 라우트 삭제 로직이 없어서 VPC가 삭제 안되는 현상이 있어서 라우트 정보를 조회해서 삭제하려다 서브넷 삭제 후 특정 시간 이후에 Route가 자동으로 삭제되기 때문에 임시로 4초 대기 후 VPC를 삭제하도록 로직을 변경함.
//@TODO : VPCHandler로 생성하지 않은 VPC의 경우 다른 서비스가 있을 수 있기 때문에 관련 서비스들을 조회후 삭제하는 로직이 필요할 수 있음.
/*
  - 삭제 오류
	자동 할당된 Route가 남아있어서 삭제가 안되는 듯.
	ErrorCode: Forbbiden
	Recommend:
	RequestId: 8871BF19-330B-4F00-93ED-D886F2CE066F
	Message: Active custom route in vpc.)
*/
func (VPCHandler *AlibabaVPCHandler) DeleteVPC(vpcIID irs.IID) (bool, error) {
	cblogger.Infof("Delete VPC : [%s]", vpcIID.SystemId)

	//Subnet 등으 연계된 인프라 제거를 위해 VPC 정보를 조회함.
	vpcInfo, errVpcInfo := VPCHandler.GetVPC(vpcIID)
	if errVpcInfo != nil {
		return false, errVpcInfo
	}

	// The NAT Gateway created by CreateCluster occupies a VSwitch, so remove it first
	errNat := VPCHandler.cleanUpClusterNatGateways(vpcIID.SystemId)
	if errNat != nil {
		return false, errNat
	}

	//=================
	// Subnet삭제
	//=================
	for _, curSubnet := range vpcInfo.SubnetInfoList {
		cblogger.Infof("[%s] VSwitch deletion processing", curSubnet.IId.SystemId)
		_, errSubnet := VPCHandler.DeleteSubnet(curSubnet.IId)
		if errSubnet != nil {
			return false, errSubnet
		}
	}

	//=====================
	// 라우트를 제거해야 삭제 가능 함.
	//=================
	//특정 시간 이후 자동 삭제되니 라우트 삭제 대신 3초 대기후 시도해 봄.
	time.Sleep(time.Second * 3)

	cblogger.Infof("[%s] Deleting VPC.", vpcInfo.IId.SystemId)
	//cblogger.Info("VPC 제거를 위해 생성된 IGW / Route들 제거 시작")

	request := vpc.CreateDeleteVpcRequest()
	request.Scheme = "https"
	request.VpcId = vpcIID.SystemId

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcIID.SystemId,
		CloudOSAPI:   "DeleteVpc()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	response, err := VPCHandler.Client.DeleteVpc(request)
	cblogger.Info(response)
	if err != nil {
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Infof("[%s] VPC Delete fail", vpcIID.SystemId)
		cblogger.Error(err.Error())
		return false, err
	}

	if err := VPCHandler.WaitForVPCDeleted(vpcIID.SystemId); err != nil {
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return false, err
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))
	return true, nil
}

func (VPCHandler *AlibabaVPCHandler) DeleteSubnet(subnetIID irs.IID) (bool, error) {
	cblogger.Infof("Delete VSwitch : [%s]", subnetIID.SystemId)

	request := vpc.CreateDeleteVSwitchRequest()
	request.Scheme = "https"
	request.VSwitchId = subnetIID.SystemId

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: subnetIID.SystemId,
		CloudOSAPI:   "DeleteVSwitch()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	response, err := VPCHandler.Client.DeleteVSwitch(request)
	cblogger.Info(response)
	if err != nil {
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Infof("[%s] VSwitch Delete fail", subnetIID.SystemId)
		cblogger.Error(err.Error())
		return false, err
	}

	if err := VPCHandler.WaitForSubnetDeleted(subnetIID.SystemId); err != nil {
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return false, err
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))
	return true, nil
}

// Subnet(VSwitch) 정보를 추출함
func ExtractSubnetDescribeInfo(subnetInfo vpc.VSwitch) irs.SubnetInfo {
	vNetworkInfo := irs.SubnetInfo{
		IId:       irs.IID{NameId: subnetInfo.VSwitchName, SystemId: subnetInfo.VSwitchId},
		IPv4_CIDR: subnetInfo.CidrBlock,
		Zone:      subnetInfo.ZoneId,
	}
	/////
	// 0717 tag 추출

	tagList := []irs.KeyValue{}
	for _, aliTag := range subnetInfo.Tags.Tag {
		sTag := irs.KeyValue{}
		sTag.Key = aliTag.Key
		sTag.Value = aliTag.Value

		tagList = append(tagList, sTag)
	}
	vNetworkInfo.TagList = tagList

	/////
	// 2025-03-13 StructToKeyValueList 사용으로 변경
	vNetworkInfo.KeyValueList = irs.StructToKeyValueList(subnetInfo)
	// keyValueList := []irs.KeyValue{
	// 	{Key: "Status", Value: subnetInfo.Status},
	// 	{Key: "IsDefault", Value: strconv.FormatBool(subnetInfo.IsDefault)},
	// 	{Key: "ZoneId", Value: subnetInfo.ZoneId},
	// }
	// vNetworkInfo.KeyValueList = keyValueList

	return vNetworkInfo
}

func (VPCHandler *AlibabaVPCHandler) AddSubnet(vpcIID irs.IID, subnetInfo irs.SubnetInfo) (irs.VPCInfo, error) {
	cblogger.Infof("[%s] Subnet 추가 - CIDR : %s", subnetInfo.IId.NameId, subnetInfo.IPv4_CIDR)
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcIID.SystemId,
		CloudOSAPI:   "CreateSubnet()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	resSubnet, errSubnet := VPCHandler.CreateSubnet(vpcIID.SystemId, subnetInfo)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if errSubnet != nil {
		callLogInfo.ErrorMSG = errSubnet.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(errSubnet)
		return irs.VPCInfo{}, errSubnet
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Info(resSubnet)

	//#330이슈 처리
	vpcInfo, errVpcInfo := VPCHandler.GetVPC(vpcIID)
	if errVpcInfo != nil {
		cblogger.Error(errVpcInfo)
		return irs.VPCInfo{}, errVpcInfo
	}

	findSubnet := false
	cblogger.Debug("============== Checking Values =========")
	for posSubnet, curSubnetInfo := range vpcInfo.SubnetInfoList {
		cblogger.Debugf("%d - [%s] Subnet processing started", posSubnet, curSubnetInfo.IId.SystemId)
		if resSubnet.IId.SystemId == curSubnetInfo.IId.SystemId {
			cblogger.Infof("Discovered additional requested [%s] Subnet. - SystemID:[%s]", subnetInfo.IId.NameId, curSubnetInfo.IId.SystemId)
			//for ~ range는 포인터가 아니라서 값 수정이 안됨. for loop으로 직접 서브넷을 체크하거나 vpcInfo의 배열의 값을 수정해야 함.
			cblogger.Infof("Index position: %d", posSubnet)
			//vpcInfo.SubnetInfoList[posSubnet].IId.NameId = "테스트~"
			vpcInfo.SubnetInfoList[posSubnet].IId.NameId = subnetInfo.IId.NameId
			findSubnet = true
			break
		}
	}

	if !findSubnet {
		cblogger.Errorf("Subnet creation was successful, but the information [%s] requested for the [%s] subnet could not be found in the VPC's subnet list.", subnetInfo.IId.NameId, resSubnet.IId.SystemId)
		return irs.VPCInfo{}, errors.New("MismatchSubnet.NotFound: No SysmteId[" + resSubnet.IId.SystemId + "] found for newly created Subnet[" + subnetInfo.IId.NameId + "].")
	}

	return vpcInfo, nil

	//return irs.VPCInfo{}, nil
}

func (VPCHandler *AlibabaVPCHandler) RemoveSubnet(vpcIID irs.IID, subnetIID irs.IID) (bool, error) {
	cblogger.Infof("[%s] VPC의 [%s] Subnet Delete", vpcIID.SystemId, subnetIID.SystemId)

	return VPCHandler.DeleteSubnet(subnetIID)
}

func (VPCHandler *AlibabaVPCHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID

	request := vpc.CreateDescribeVpcsRequest()
	request.Scheme = "https"
	request.PageNumber = requests.NewInteger(1)
	request.PageSize = requests.NewInteger(50)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   VPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: "ListIID()",
		CloudOSAPI:   "DescribeVpcs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	cblogger.Debug(VPCHandler.Region)
	//request.RegionId = "cn-beijing"

	var totalCount = 0
	curPage := 1
	for {
		result, err := VPCHandler.Client.DescribeVpcs(request)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		cblogger.Debug(result)
		//cblogger.Debug(result)
		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			return iidList, err
		}
		callogger.Debug(call.String(callLogInfo))

		for _, curVpc := range result.Vpcs.Vpc {
			cblogger.Debugf("[%s] VPC information retrieval", curVpc.VpcId)
			iid := irs.IID{SystemId: curVpc.VpcId}
			iidList = append(iidList, &iid)
		}

		totalCount = len(iidList)
		cblogger.Debugf("Total number of vpcs across CSP: [%d] - Current page: [%d] - Accumulated result count: [%d]", result.TotalCount, curPage, totalCount)
		if totalCount >= result.TotalCount {
			break
		}
		curPage++
		request.PageNumber = requests.NewInteger(curPage)
	}
	return iidList, nil
}

// cleanUpClusterNatGateways removes the Internet NAT Gateway and its EIPs that CreateCluster created in the VPC.
// The NAT Gateway serves every cluster and VM in the VPC, so it is kept while any of them remains.
// In that case the VPC cannot be deleted anyway, and DeleteVpc returns the dependency error.
func (VPCHandler *AlibabaVPCHandler) cleanUpClusterNatGateways(vpcId string) error {
	if VPCHandler.Vpc2016Client == nil || VPCHandler.CsClient == nil || VPCHandler.EcsClient == nil {
		return nil
	}
	regionId := VPCHandler.Region.Region

	ngws, err := getClusterNatGatewaysInVpc(VPCHandler.Vpc2016Client, regionId, vpcId)
	if err != nil {
		return fmt.Errorf("failed to get the NAT Gateway created for clusters in VPC(%s): %v", vpcId, err)
	}
	if len(ngws) == 0 {
		return nil
	}

	existCluster, err := existNotDeletedClusterInVpc(VPCHandler.CsClient, regionId, vpcId)
	if err != nil {
		return fmt.Errorf("failed to check clusters in VPC(%s): %v", vpcId, err)
	}
	existInstance, err := existInstanceInVpc(VPCHandler.EcsClient, regionId, vpcId)
	if err != nil {
		return fmt.Errorf("failed to check instances in VPC(%s): %v", vpcId, err)
	}
	if existCluster || existInstance {
		cblogger.Infof("VPC(%s) still has a cluster or an instance. The NAT Gateway created for clusters is kept.", vpcId)
		return nil
	}

	var natGatewayIds []string
	for _, ngw := range ngws {
		natGatewayId := tea.StringValue(ngw.NatGatewayId)
		cleanNatGatewayWithEip(VPCHandler.Vpc2016Client, regionId, natGatewayId)
		cblogger.Infof("Internet NAT Gateway(ID=%s) created for clusters will be deleted.", natGatewayId)
		natGatewayIds = append(natGatewayIds, natGatewayId)
	}
	return waitUntilNatGatewaysAreDeleted(VPCHandler.Vpc2016Client, regionId, vpcId, natGatewayIds)
}

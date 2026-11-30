package resources

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	cim "github.com/cloud-barista/cb-spider/cloud-info-manager"
)

type AlibabaDiskHandler struct {
	Region idrv.RegionInfo
	Client *ecs.Client
}

type DiskSize struct {
	diskType    string
	diskMinSize int64
	diskMaxSize int64
	unit        string
}

const (
	ALIBABA_DISK_STATUS_AVAILABLE = "Available"
	ALIBABA_DISK_STATUS_INUSE     = "In_use"
	ALIBABA_DISK_STATUS_ATTACHING = "Attaching"
	ALIBABA_DISK_STATUS_DETACHING = "Detaching"
	ALIBABA_DISK_STATUS_CREATING  = "Creating"
	ALIBABA_DISK_STATUS_REINITING = "ReIniting"
)

/*
*
create 시 특정 instance에 바로 attach 가능하나 CB-SPIDER에서는 사용하지 않음
*/
func (diskHandler *AlibabaDiskHandler) CreateDisk(diskReqInfo irs.DiskInfo) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(diskHandler.Region, call.DISK, diskReqInfo.IId.NameId, "CreateDisk()")
	start := call.Start()

	cblogger.Info("Start CreateDisk : ", diskReqInfo)

	// #issue 1067 : 입력받은 zone에 생성
	zoneId := diskHandler.Region.Zone
	if diskReqInfo.Zone != "" {
		zoneId = diskReqInfo.Zone
	}

	// get available disk types in this zone
	availableDiskTypes, err := getDiskTypesByZone(diskHandler.Client, zoneId)
	if err != nil {
		return irs.DiskInfo{}, err
	}

	err = validateCreateDisk(&diskReqInfo, availableDiskTypes)
	if err != nil {
		return irs.DiskInfo{}, err
	}

	destinationResource := "DataDisk"
	resourceType := "disk" // instance, disk, reservedinstance, ddh
	//client *ecs.Client, regionId string, zoneId string, resourceType string, destinationResource string, categoryValue string
	_, err = DescribeAvailableResource(diskHandler.Client, diskHandler.Region.Region, zoneId, resourceType, destinationResource, diskReqInfo.DiskType)
	if err != nil {
		return irs.DiskInfo{}, err
	}

	request := ecs.CreateCreateDiskRequest()
	request.Scheme = "https"
	// 필수 Req Name
	request.ZoneId = zoneId
	request.DiskName = diskReqInfo.IId.NameId
	request.DiskCategory = diskReqInfo.DiskType
	request.Size = requests.Integer(diskReqInfo.DiskSize)

	request.Tag = &[]ecs.CreateDiskTag{ // Default Hidden Tags Info
		{
			Key:   CBMetaDefaultTagName,  // "cbCat",
			Value: CBMetaDefaultTagValue, // "cbAlibaba",
		},
	}

	//cblogger.Debug(request)
	// Creates a new custom Image with the given name
	result, err := diskHandler.Client.CreateDisk(request)
	hiscallInfo.ElapsedTime = call.Elapsed(start)

	if err != nil {
		LoggingError(hiscallInfo, err)
		cblogger.Errorf("Unable to create Disk: %s, %v.", diskReqInfo.IId.NameId, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	cblogger.Infof("Created Disk %q %s\n %s\n", result.DiskId, diskReqInfo.IId.NameId, result.RequestId)
	//cblogger.Debug(result)

	// Wait until the new disk is 'Available' (CreateDisk is asynchronous), up to 10 minutes.
	diskReady := false
	for i := 0; i < 300; i++ {
		disk, descErr := DescribeDiskByDiskId(diskHandler.Client, diskHandler.Region, irs.IID{SystemId: result.DiskId})
		if descErr == nil && disk.Status == ALIBABA_DISK_STATUS_AVAILABLE && len(disk.OperationLocks.OperationLock) == 0 {
			diskReady = true
			break
		}
		time.Sleep(2 * time.Second)
	}
	if !diskReady {
		waitErr := fmt.Errorf("the Disk [%s] did not become Available within 10 minutes", result.DiskId)
		cblogger.Error(waitErr)
		LoggingError(hiscallInfo, waitErr)
		return irs.DiskInfo{}, waitErr
	}

	// 생성된 Disk 정보 획득 후, Image 정보 리턴
	diskInfo, err := diskHandler.GetDisk(irs.IID{SystemId: result.DiskId})
	if err != nil {
		return irs.DiskInfo{}, err
	}

	// Add Tag
	if diskReqInfo.TagList != nil {
		// TagHandler.AddTag
		for _, diskTag := range diskReqInfo.TagList {
			cblogger.Debug("aliTag ", diskTag)
			response, err := AddEcsTags(diskHandler.Client, diskHandler.Region, irs.RSType(irs.DISK), diskInfo.IId, diskTag)
			if err != nil {
				cblogger.Error(err)
				//return tag, err
			}
			cblogger.Debug("AddEcsTags response", response)
		}
	}

	return diskInfo, nil
}

/*
*
Root-Disk, Data-Disk 구분 없이 모든 Disk 목록을 제공한다.
*/
func (diskHandler *AlibabaDiskHandler) ListDisk() ([]*irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(diskHandler.Region, call.DISK, "Disk", "ListDisk()")
	start := call.Start()

	cblogger.Debug("Start")
	var diskInfoList []*irs.DiskInfo

	aliDiskInfoList, err := DescribeDisks(diskHandler.Client, diskHandler.Region, irs.IID{}, nil)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	calllogger.Info(call.String(hiscallInfo))

	//regionID := diskHandler.Region.Region
	//
	//request := ecs.CreateDescribeDisksRequest()
	//request.Scheme = "https"
	//request.RegionId = regionID
	//
	//if CBPageOn {
	//	request.PageNumber = requests.NewInteger(CBPageNumber)
	//	request.PageSize = requests.NewInteger(CBPageSize)
	//}
	//
	//// logger for HisCall
	//callogger := call.GetLogger("HISCALL")
	//callLogInfo := call.CLOUDLOGSCHEMA{
	//	CloudOS:      call.ALIBABA,
	//	RegionZone:   diskHandler.Region.Zone,
	//	ResourceType: call.DISK,
	//	ResourceName: "ListDisk()",
	//	CloudOSAPI:   "DescribeDisks()",
	//	ElapsedTime:  "",
	//	ErrorMSG:     "",
	//}
	//
	//callLogStart := call.Start()
	//
	//var totalCount = 0
	//curPage := CBPageNumber
	//for {
	//	cblogger.Debug(request)
	//	result, err := diskHandler.Client.DescribeDisks(request)
	//	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	//	//cblogger.Debug(result) //출력 정보가 너무 많아서 생략
	//	if err != nil {
	//		callLogInfo.ErrorMSG = err.Error()
	//		callogger.Error(call.String(callLogInfo))
	//
	//		cblogger.Errorf("Unable to get Images, %v", err)
	//		return nil, err
	//	}
	//	callogger.Info(call.String(callLogInfo))
	//
	//	//cnt := 0
	//	for _, cur := range result.Disks.Disk {
	//		cblogger.Debugf("[%s] Image 정보 처리", cur.ImageId)
	//		diskInfo, err := ExtractDiskDescribeInfo(&cur)
	//		if err != nil {
	//			cblogger.Error(err)
	//		}
	//		diskInfoList = append(diskInfoList, &diskInfo)
	//	}
	//
	//	if CBPageOn {
	//		totalCount = len(diskInfoList)
	//		cblogger.Infof("CSP 전체 이미지 갯수 : [%d] - 현재 페이지:[%d] - 누적 결과 개수:[%d]", result.TotalCount, curPage, totalCount)
	//		if totalCount >= result.TotalCount {
	//			break
	//		}
	//		curPage++
	//		request.PageNumber = requests.NewInteger(curPage)
	//	} else {
	//		break
	//	}
	//}
	//cblogger.Debug(imageInfoList)

	for _, aliDisk := range aliDiskInfoList {
		diskInfo, err := ExtractDiskDescribeInfo(&aliDisk)
		if err != nil {
			continue
		}
		diskInfoList = append(diskInfoList, &diskInfo)
	}

	return diskInfoList, nil
}

func (diskHandler *AlibabaDiskHandler) GetDisk(diskIID irs.IID) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(diskHandler.Region, call.DISK, diskIID.NameId, "GetDisk()")
	start := call.Start()

	cblogger.Infof("diskID : ", diskIID.SystemId)

	resultDisk, err := DescribeDiskByDiskId(diskHandler.Client, diskHandler.Region, diskIID)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))
	//request := ecs.CreateDescribeDisksRequest()
	//request.Scheme = "https"
	//
	//// request.Status = "Available"
	//// request.ActionType = "*"
	//
	//diskIIDList := []string{diskIID.SystemId}
	//diskJson, err := json.Marshal(diskIIDList)
	//if err != nil {
	//
	//}
	////diskIIDList := []string{"\"" + diskIID.SystemId + "\""}
	//request.DiskIds = string(diskJson)
	//
	//// logger for HisCall
	//callogger := call.GetLogger("HISCALL")
	//callLogInfo := call.CLOUDLOGSCHEMA{
	//	CloudOS:      call.ALIBABA,
	//	RegionZone:   diskHandler.Region.Zone,
	//	ResourceType: call.DISK,
	//	ResourceName: diskIID.SystemId,
	//	CloudOSAPI:   "DescribeDisks()",
	//	ElapsedTime:  "",
	//	ErrorMSG:     "",
	//}
	//
	//callLogStart := call.Start()
	//result, err := diskHandler.Client.DescribeDisks(request)
	//callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	//
	//cblogger.Info(result)
	//if err != nil {
	//	callLogInfo.ErrorMSG = err.Error()
	//	callogger.Error(call.String(callLogInfo))
	//
	//	cblogger.Errorf("Unable to get Images, %v", err)
	//	return irs.DiskInfo{}, err
	//}
	//callogger.Info(call.String(callLogInfo))
	//
	//if result.TotalCount < 1 {
	//	return irs.DiskInfo{}, errors.New("Notfound: '" + diskIID.SystemId + "' Disks Not found")
	//}
	//
	//diskInfo, err := ExtractDiskDescribeInfo(&result.Disks.Disk[0])

	diskInfo, err := ExtractDiskDescribeInfo(&resultDisk)
	return diskInfo, err
}

func (diskHandler *AlibabaDiskHandler) ChangeDiskSize(diskIID irs.IID, size string) (bool, error) {
	hiscallInfo := GetCallLogScheme(diskHandler.Region, call.DISK, diskIID.NameId, "ChangeDiskSize()")
	start := call.Start()

	diskInfo, err := diskHandler.GetDisk(diskIID)
	if err != nil {
		return false, err
	}

	err = validateModifyDisk(diskInfo, size)
	if err != nil {
		return false, err
	}

	request := ecs.CreateResizeDiskRequest()
	request.DiskId = diskIID.SystemId
	request.NewSize = requests.Integer(size)

	result, err := diskHandler.Client.ResizeDisk(request)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	cblogger.Debug(result)
	if err != nil {
		LoggingError(hiscallInfo, err)

		cblogger.Errorf("Unable to resize Disk: %s, %v.", diskIID.SystemId, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	cblogger.Infof("Successfully resized %q Disk\n", diskIID.SystemId)

	return true, nil
}

func (diskHandler *AlibabaDiskHandler) DeleteDisk(diskIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(diskHandler.Region, call.DISK, diskIID.NameId, "DeleteDisk()")
	start := call.Start()

	cblogger.Infof("DeleteDisk : [%s]", diskIID.SystemId)
	// Delete the Image by Id

	request := ecs.CreateDeleteDiskRequest()
	request.Scheme = "https"

	request.DiskId = diskIID.SystemId

	// A disk that is still initializing right after creation is rejected with
	// IncorrectDiskStatus.Initializing although its status is already 'Available': retry a while.
	result, err := diskHandler.Client.DeleteDisk(request)
	for i := 0; i < 20 && err != nil && strings.Contains(err.Error(), "IncorrectDiskStatus.Initializing"); i++ {
		time.Sleep(3 * time.Second)
		result, err = diskHandler.Client.DeleteDisk(request)
	}
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	cblogger.Debug(result)
	if err != nil {
		LoggingError(hiscallInfo, err)

		cblogger.Errorf("Unable to delete Disk: %s, %v.", diskIID.SystemId, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	cblogger.Infof("Successfully deleted %q Disk\n", diskIID.SystemId)

	return true, nil
}

func (diskHandler *AlibabaDiskHandler) AttachDisk(diskIID irs.IID, ownerVM irs.IID) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(diskHandler.Region, call.DISK, diskIID.NameId, "AttachDisk()")
	start := call.Start()

	diskInfo, err := diskHandler.GetDisk(diskIID)
	if err != nil {
		return irs.DiskInfo{}, err
	}
	// check disk status : "available" state only
	if diskInfo.Status != irs.DiskStatus("Available") {
		return irs.DiskInfo{}, errors.New(string("The disk must be in the Available state : " + diskInfo.Status))
	}

	vmHandler := AlibabaVMHandler{Client: diskHandler.Client}
	vmStatus, err := vmHandler.GetVMStatus(ownerVM)
	// check instance status : "running", "stopped" status only
	if err != nil {
		cblogger.Error(err.Error())
		return irs.DiskInfo{}, err
	}

	if vmStatus != irs.VMStatus("Running") && vmStatus != irs.VMStatus("Suspended") {
		return irs.DiskInfo{}, errors.New(string("The instance state must be in the running or stopped. [" + vmStatus + "]"))
	}

	cblogger.Infof("AttachDisk : [%s]", diskIID.SystemId)
	// Delete the Image by Id

	request := ecs.CreateAttachDiskRequest()
	request.Scheme = "https"

	request.DiskId = diskIID.SystemId
	request.InstanceId = ownerVM.SystemId

	// logger for HisCall
	//callogger := call.GetLogger("HISCALL")
	//callLogInfo := call.CLOUDLOGSCHEMA{
	//	CloudOS:      call.ALIBABA,
	//	RegionZone:   diskHandler.Region.Zone,
	//	ResourceType: call.DISK,
	//	ResourceName: diskIID.SystemId,
	//	CloudOSAPI:   "AttachDisk()",
	//	ElapsedTime:  "",
	//	ErrorMSG:     "",
	//}
	//
	//callLogStart := call.Start()
	//result, err := diskHandler.Client.AttachDisk(request)
	// Same as DeleteDisk: retry while the new disk is still initializing.
	err = AttachDisk(diskHandler.Client, diskHandler.Region, ownerVM, diskIID)
	for i := 0; i < 20 && err != nil && strings.Contains(err.Error(), "IncorrectDiskStatus.Initializing"); i++ {
		time.Sleep(3 * time.Second)
		err = AttachDisk(diskHandler.Client, diskHandler.Region, ownerVM, diskIID)
	}
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	//callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		cblogger.Errorf("Unable to attach Disk: %s, %v.", diskIID.SystemId, err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// AttachDisk is async ('Attaching'): wait until the disk is 'In_use' on this VM, so the owner is set
	// right after the response (it used to be empty; verified on Alibaba)
	if err := diskHandler.waitDiskStatus(diskIID.SystemId, ALIBABA_DISK_STATUS_INUSE, ownerVM.SystemId); err != nil {
		cblogger.Errorf("Unable to attach Disk: %s, %v.", diskIID.SystemId, err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}

	cblogger.Infof("Successfully attached  %q Disk\n", diskIID.SystemId)
	newDiskInfo, err := diskHandler.GetDisk(irs.IID{SystemId: diskIID.SystemId})

	return newDiskInfo, err
}

/*
*
The disk must be attached to an ECS instance and in the In Use (In_Use) state.
The instance from which you want to detach the data disk must be in the Running (Running) or Stopped (Stopped) state.
The instance from which you want to detach the system disk must be in the Stopped (Stopped) state.
If OperationLocks in the response contains "LockReason" : "security" when you query information of an instance, the instance is locked for security reasons and all operations cannot take effect on the instance.
DetachDisk is an asynchronous operation. It takes about 1 minute for a disk to be detached from an instance after the operation is called.
*/
func (diskHandler *AlibabaDiskHandler) DetachDisk(diskIID irs.IID, ownerVM irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(diskHandler.Region, call.DISK, diskIID.NameId, "DetachDisk()")
	start := call.Start()

	diskInfo, err := diskHandler.GetDisk(diskIID)
	if err != nil {
		return false, err
	}
	// check disk status : "available" state only
	if diskInfo.Status != irs.DiskStatus("Attached") {
		return false, errors.New(string("The disk must be attached to an instance " + diskInfo.Status))
	}

	vmHandler := AlibabaVMHandler{Client: diskHandler.Client}
	vmStatus, err := vmHandler.GetVMStatus(ownerVM)
	// check instance status : "running", "stopped" status only
	if err != nil {
		cblogger.Error(err.Error())
		return false, err
	}

	cblogger.Info("===>VM Status : ", vmStatus)

	if vmStatus != irs.VMStatus("Running") && vmStatus != irs.VMStatus("Suspended") {
		return false, errors.New(string("The instance state must be in the running or stopped. [" + vmStatus + "]"))
	}

	cblogger.Infof("AttachDisk : [%s]", diskIID.SystemId)
	// Delete the Image by Id

	request := ecs.CreateDetachDiskRequest()
	request.Scheme = "https"

	request.DiskId = diskIID.SystemId
	request.InstanceId = ownerVM.SystemId

	result, err := diskHandler.Client.DetachDisk(request)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	cblogger.Debug(result)
	if err != nil {
		LoggingError(hiscallInfo, err)

		cblogger.Errorf("Unable to detach Disk: %s, %v.", diskIID.SystemId, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// DetachDisk is async ('Detaching'): wait until the disk is 'Available'
	if err := diskHandler.waitDiskStatus(diskIID.SystemId, ALIBABA_DISK_STATUS_AVAILABLE, ""); err != nil {
		cblogger.Errorf("Unable to detach Disk: %s, %v.", diskIID.SystemId, err)
		LoggingError(hiscallInfo, err)
		return false, err
	}

	cblogger.Infof("Successfully detached  %q Disk\n", diskIID.SystemId)
	return true, nil
}

// waitDiskStatus waits (up to 5 minutes) until the disk has the Alibaba status (and, if instanceId is
// given, is attached to that instance). It returns an error on timeout or if the disk ends up on another instance.
func (diskHandler *AlibabaDiskHandler) waitDiskStatus(diskId string, status string, instanceId string) error {
	const interval = 3 * time.Second
	const timeout = 5 * time.Minute
	lastStatus := ""
	for deadline := time.Now().Add(timeout); ; {
		disk, err := DescribeDiskByDiskId(diskHandler.Client, diskHandler.Region, irs.IID{SystemId: diskId})
		if err != nil {
			return fmt.Errorf("failed to get the Disk [%s] while waiting for '%s': %v", diskId, status, err)
		}
		lastStatus = disk.Status
		if disk.Status == status {
			if instanceId == "" || disk.InstanceId == instanceId {
				return nil
			}
			return fmt.Errorf("the Disk [%s] is attached to another instance [%s]", diskId, disk.InstanceId)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the Disk [%s] did not become '%s' within %v (last status: %s)", diskId, status, timeout, lastStatus)
		}
		time.Sleep(interval)
	}
}

/*
*
Disk 생성시 validation check
  - DiskType
  - DiskType 별 min/max capacity check
*/
func validateCreateDisk(diskReqInfo *irs.DiskInfo, availableDiskTypesInThisZone []string) error {
	cloudOSMetaInfo, err := cim.GetCloudOSMetaInfo("ALIBABA")
	if err != nil {
		cblogger.Error(err)
		return err
	}
	if diskReqInfo.DiskType == "" || diskReqInfo.DiskType == "default" {
		for _, diskSizeOfType := range cloudOSMetaInfo.RootDiskSize {
			diskSizeArr := strings.Split(diskSizeOfType, "|")
			if ContainString(availableDiskTypesInThisZone, diskSizeArr[0]) {
				diskReqInfo.DiskType = diskSizeArr[0]
				break
			}
		}
		if (diskReqInfo.DiskType == "" || diskReqInfo.DiskType == "default") && len(availableDiskTypesInThisZone) > 0 {
			diskReqInfo.DiskType = availableDiskTypesInThisZone[0]
		}
	}
	if diskReqInfo.DiskSize == "" || diskReqInfo.DiskSize == "default" {
		diskReqInfo.DiskSize = "20"
		for _, diskSizeOfType := range cloudOSMetaInfo.RootDiskSize {
			diskSizeArr := strings.Split(diskSizeOfType, "|")
			if strings.EqualFold(diskReqInfo.DiskType, diskSizeArr[0]) {
				diskReqInfo.DiskSize = diskSizeArr[1]
				break
			}
		}
	}
	if _, err := strconv.ParseInt(diskReqInfo.DiskSize, 10, 64); err != nil {
		return err
	}
	return nil
}

func validateModifyDisk(diskReqInfo irs.DiskInfo, diskSize string) error {
	orgDiskSize, err := strconv.ParseInt(diskReqInfo.DiskSize, 10, 64)
	if err != nil {
		return err
	}
	targetDiskSize, err := strconv.ParseInt(diskSize, 10, 64)
	if err != nil {
		return err
	}
	if orgDiskSize >= targetDiskSize {
		return errors.New("Target DiskSize : " + diskSize + " must be greater than Original DiskSize " + diskReqInfo.DiskSize)
	}
	return nil
}

// https://pkg.go.dev/github.com/aliyun/alibaba-cloud-sdk-go/services/ecs?tab=doc#Image
// package ecs v1.61.170 Latest Published: Apr 30, 2020
// Image 정보를 추출함
func ExtractDiskDescribeInfo(aliDisk *ecs.Disk) (irs.DiskInfo, error) {

	diskInfo := irs.DiskInfo{
		IId: irs.IID{NameId: aliDisk.DiskName, SystemId: aliDisk.DiskId},
	}

	diskInfo.DiskSize = strconv.Itoa(aliDisk.Size)
	diskInfo.DiskType = aliDisk.Category
	diskInfo.Zone = aliDisk.ZoneId
	diskInfo.CreatedTime, _ = time.Parse(
		time.RFC3339,
		aliDisk.CreationTime)
	diskInfo.OwnerVM = irs.IID{SystemId: aliDisk.InstanceId}
	diskStatus, errStatus := convertAlibabaDiskStatusToDiskStatus(aliDisk.Status)

	if aliDisk.Tags.Tag != nil {
		var tagList []irs.KeyValue
		for _, tag := range aliDisk.Tags.Tag {
			tagList = append(tagList, irs.KeyValue{
				Key:   tag.TagKey,
				Value: tag.TagValue,
			})
		}
		diskInfo.TagList = tagList
	}

	if errStatus != nil {
		// An unmapped (e.g. new or transitional) CSP status must not fail the whole GetDisk (and so ListDisk):
		// report DiskError; the raw CSP status stays in KeyValueList ("Status").
		cblogger.Info(errStatus)
	}
	diskInfo.Status = diskStatus

	// 2025-03-13 StructToKeyValueList 사용으로 변경
	diskInfo.KeyValueList = irs.StructToKeyValueList(aliDisk)
	// keyValueList := []irs.KeyValue{
	// 	{Key: "CreationTime", Value: aliDisk.CreationTime},
	// 	{Key: "AttachedTime", Value: aliDisk.AttachedTime},
	// 	{Key: "DetachedTime", Value: aliDisk.DetachedTime},
	// 	{Key: "ExpiredTime", Value: aliDisk.ExpiredTime},

	// 	{Key: "SerialNumber", Value: aliDisk.SerialNumber},
	// 	{Key: "Status", Value: aliDisk.Status}, // In_use, Available, Attaching, Detaching, Creating, ReIniting
	// 	{Key: "Size", Value: strconv.Itoa(aliDisk.Size)},
	// 	{Key: "Category", Value: aliDisk.Category},
	// 	{Key: "Type", Value: aliDisk.Type},                         // system, data
	// 	{Key: "PerformanceLevel", Value: aliDisk.PerformanceLevel}, // PL0, PL1, PL2, PL3
	// 	{Key: "BdfId", Value: aliDisk.BdfId},
	// 	{Key: "EnableAutoSnapshot", Value: strconv.FormatBool(aliDisk.EnableAutoSnapshot)},
	// 	{Key: "StorageSetId", Value: aliDisk.StorageSetId},
	// 	{Key: "StorageSetPartitionNumber", Value: strconv.Itoa(aliDisk.StorageSetPartitionNumber)},

	// 	{Key: "aliDiskId", Value: aliDisk.DiskId},
	// 	{Key: "DeleteAutoSnapshot", Value: strconv.FormatBool(aliDisk.DeleteAutoSnapshot)},
	// 	{Key: "Encrypted", Value: strconv.FormatBool(aliDisk.Encrypted)},
	// 	{Key: "IOPS", Value: strconv.Itoa(aliDisk.IOPS)},
	// 	{Key: "IOPSRead", Value: strconv.Itoa(aliDisk.IOPSRead)},
	// 	{Key: "IOPSWrite", Value: strconv.Itoa(aliDisk.IOPSWrite)},
	// 	{Key: "Throughput", Value: strconv.Itoa(aliDisk.Throughput)},
	// 	{Key: "MountInstanceNum", Value: strconv.Itoa(aliDisk.MountInstanceNum)},

	// 	{Key: "Description", Value: aliDisk.Description},
	// 	{Key: "Device", Value: aliDisk.Device},
	// 	{Key: "aliDiskName", Value: aliDisk.DiskName},
	// 	{Key: "Portable", Value: strconv.FormatBool(aliDisk.Portable)},
	// 	{Key: "ImageId", Value: aliDisk.ImageId},
	// 	{Key: "KMSKeyId", Value: aliDisk.KMSKeyId},

	// 	{Key: "DeleteWithInstance", Value: strconv.FormatBool(aliDisk.DeleteWithInstance)},

	// 	{Key: "SourceSnapshotId", Value: aliDisk.SourceSnapshotId},
	// 	{Key: "AutoSnapshotPolicyId", Value: aliDisk.AutoSnapshotPolicyId},
	// 	{Key: "EnableAutomatedSnapshotPolicy", Value: strconv.FormatBool(aliDisk.EnableAutomatedSnapshotPolicy)},
	// 	{Key: "InstanceId", Value: aliDisk.InstanceId},
	// 	{Key: "RegionId", Value: aliDisk.RegionId},
	// 	{Key: "ZoneId", Value: aliDisk.ZoneId},

	// 	{Key: "aliDiskChargeType", Value: aliDisk.DiskChargeType},
	// 	{Key: "ResourceGroupId", Value: aliDisk.ResourceGroupId},
	// 	{Key: "ProductCode", Value: aliDisk.ProductCode},
	// 	{Key: "MultiAttach", Value: aliDisk.MultiAttach},

	// 	{Key: "ResourceGroupId", Value: aliDisk.ResourceGroupId},
	// }

	// //keyValueList = append(keyValueList, irs.KeyValue{Key: "Description", Value: disk.Description})
	// diskInfo.KeyValueList = keyValueList
	return diskInfo, nil
}

/*
*
Alibaba 의 DiskStatus 를 CB-SPIDER의 DiskStatus 로 변환
*/
func convertAlibabaDiskStatusToDiskStatus(aliDiskStaus string) (irs.DiskStatus, error) {
	var returnStatus irs.DiskStatus

	switch aliDiskStaus {
	case ALIBABA_DISK_STATUS_INUSE:
		returnStatus = irs.DiskAttached
	case ALIBABA_DISK_STATUS_AVAILABLE:
		returnStatus = irs.DiskAvailable //
	case ALIBABA_DISK_STATUS_ATTACHING:
		returnStatus = irs.DiskAvailable
	case ALIBABA_DISK_STATUS_DETACHING:
		// still attached until the detach ends (it used to read as Deleting)
		returnStatus = irs.DiskAttached
	case ALIBABA_DISK_STATUS_CREATING:
		returnStatus = irs.DiskCreating
	case ALIBABA_DISK_STATUS_REINITING:
		returnStatus = irs.DiskCreating
	default:
		returnStatus = irs.DiskError
		return returnStatus, errors.New("Invalid DiskStatus: " + aliDiskStaus)
	}
	return returnStatus, nil
}

/*
DISK IID 목록 조회
*/
func (diskHandler *AlibabaDiskHandler) ListIID() ([]*irs.IID, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   diskHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: "ListIID()",
		CloudOSAPI:   "DescribeDisksIdOnly()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	iidList, err := DescribeDisksIdOnly(diskHandler.Client, diskHandler.Region)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callogger.Error(call.String(callLogInfo))
		return iidList, err
	}
	return iidList, err

}

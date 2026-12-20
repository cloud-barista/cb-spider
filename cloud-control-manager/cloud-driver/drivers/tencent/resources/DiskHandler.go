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
	cim "github.com/cloud-barista/cb-spider/cloud-info-manager"
	cbs "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cbs/v20170312"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
)

type TencentDiskHandler struct {
	Region idrv.RegionInfo
	Client *cbs.Client
}

const (
	Disk_Status_Attached   = "ATTACHED"
	Disk_Status_Unattached = "UNATTACHED"
	Disk_Status_ToRecycle  = "TORECYCLE" // terminated and moved to the recycle bin
)

const (
	diskCreateWaitTimeout  = 3 * time.Minute
	diskCreateWaitInterval = 2 * time.Second
)

/*
CreateDisks is asynchronous: DescribeDisks may not list the new disk for a short time.
CreateDisk waits until the disk is listed as UNATTACHED or ATTACHED (waitForDiskCreated).
*/
func (DiskHandler *TencentDiskHandler) CreateDisk(diskReqInfo irs.DiskInfo) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskReqInfo.IId.NameId, "CreateDisk()")
	start := call.Start()

	existName, errExist := DiskHandler.diskExist(diskReqInfo.IId.NameId)
	if errExist != nil {
		cblogger.Error(errExist)
		return irs.DiskInfo{}, errExist
	}
	if existName {
		return irs.DiskInfo{}, errors.New("A disk with the name " + diskReqInfo.IId.NameId + " already exists.")
	}

	// Disks are region based; created in the given zone if one is specified.
	zone := DiskHandler.Region.Zone
	if diskReqInfo.Zone != "" {
		zone = diskReqInfo.Zone
	}

	request := cbs.NewCreateDisksRequest()
	request.Placement = &cbs.Placement{Zone: common.StringPtr(zone)}
	request.DiskChargeType = common.StringPtr("POSTPAID_BY_HOUR")

	var tags []*cbs.Tag
	for _, inputTag := range diskReqInfo.TagList {
		tags = append(tags, &cbs.Tag{
			Key:   common.StringPtr(inputTag.Key),
			Value: common.StringPtr(inputTag.Value),
		})
	}
	request.Tags = tags

	diskErr := validateDisk(&diskReqInfo)
	if diskErr != nil {
		cblogger.Error(diskErr)
		return irs.DiskInfo{}, diskErr
	}

	diskSize, sizeErr := strconv.ParseUint(diskReqInfo.DiskSize, 10, 64)
	if sizeErr != nil {
		return irs.DiskInfo{}, sizeErr
	}

	request.DiskSize = common.Uint64Ptr(diskSize)
	request.DiskType = common.StringPtr(diskReqInfo.DiskType)
	request.DiskName = common.StringPtr(diskReqInfo.IId.NameId)

	response, err := DiskHandler.Client.CreateDisks(request)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	newDiskId := *response.Response.DiskIdSet[0]
	cblogger.Debug(newDiskId)

	if err := DiskHandler.waitForDiskCreated(newDiskId); err != nil {
		newErr := fmt.Errorf("disk %s was requested but is not available yet: %w", newDiskId, err)
		cblogger.Error(newErr)
		DiskHandler.terminateDiskAfterFailedCreate(newDiskId)
		return irs.DiskInfo{}, newErr
	}

	diskInfo, diskInfoErr := DiskHandler.GetDisk(irs.IID{SystemId: newDiskId})
	if diskInfoErr != nil {
		cblogger.Error(diskInfoErr)
		return irs.DiskInfo{}, diskInfoErr
	}

	return diskInfo, nil
}

func (DiskHandler *TencentDiskHandler) ListDisk() ([]*irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, "Disk", "ListDisk()")
	start := call.Start()

	diskInfoList := []*irs.DiskInfo{}

	diskSet, err := DescribeDisks(DiskHandler.Client, nil)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	calllogger.Info(call.String(hiscallInfo))

	for _, disk := range diskSet {
		diskInfo, diskInfoErr := convertDiskInfo(disk)
		if diskInfoErr != nil {
			cblogger.Error(diskInfoErr)
			return nil, diskInfoErr
		}

		diskInfoList = append(diskInfoList, &diskInfo)
	}

	return diskInfoList, nil
}

func (DiskHandler *TencentDiskHandler) GetDisk(diskIID irs.IID) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "GetDisk()")
	start := call.Start()

	targetDisk, err := DescribeDisksByDiskID(DiskHandler.Client, diskIID)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	diskInfo, diskInfoErr := convertDiskInfo(&targetDisk)
	if diskInfoErr != nil {
		cblogger.Error(diskInfoErr)
		return irs.DiskInfo{}, diskInfoErr
	}

	return diskInfo, nil
}

func (DiskHandler *TencentDiskHandler) ChangeDiskSize(diskIID irs.IID, size string) (bool, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "ChangeDiskSize()")
	start := call.Start()

	diskInfo, diskInfoErr := DiskHandler.GetDisk(diskIID)
	if diskInfoErr != nil {
		return false, diskInfoErr
	}

	diskSizeErr := validateChangeDiskSize(diskInfo, size)
	if diskSizeErr != nil {
		return false, diskSizeErr
	}

	newSize, sizeErr := strconv.ParseUint(size, 10, 64)
	if sizeErr != nil {
		cblogger.Error(sizeErr)
		return false, sizeErr
	}

	request := cbs.NewResizeDiskRequest()

	request.DiskId = common.StringPtr(diskIID.SystemId)
	request.DiskSize = common.Uint64Ptr(newSize)

	_, err := DiskHandler.Client.ResizeDisk(request)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	return true, nil
}

func (DiskHandler *TencentDiskHandler) DeleteDisk(diskIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "DeleteDisk()")
	start := call.Start()

	request := cbs.NewTerminateDisksRequest()

	request.DiskIds = common.StringPtrs([]string{diskIID.SystemId})

	_, err := DiskHandler.Client.TerminateDisks(request)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// TerminateDisks is asynchronous: wait until the disk is gone or in the recycle bin.
	if err := DiskHandler.waitForDiskTerminated(diskIID.SystemId); err != nil {
		cblogger.Error(err)
		return false, err
	}

	return true, nil
}

// waitForDiskCreated polls DescribeDisks until the new disk is listed as UNATTACHED or ATTACHED.
func (DiskHandler *TencentDiskHandler) waitForDiskCreated(diskId string) error {
	return waitUntil("the creation of the disk "+diskId, diskCreateWaitTimeout, diskCreateWaitInterval, func() (bool, error) {
		disks, err := DescribeDisks(DiskHandler.Client, []irs.IID{{SystemId: diskId}})
		if err != nil {
			if isTencentNotFoundError(err) {
				return false, nil
			}
			return false, err
		}
		return isDiskCreated(disks, diskId)
	})
}

// isDiskCreated reports whether the disk is listed as UNATTACHED or ATTACHED.
// A disk not listed yet, or in a transitional state, is not created yet.
// A disk already in the recycle bin ends the wait with an error.
func isDiskCreated(disks []*cbs.Disk, diskId string) (bool, error) {
	for _, disk := range disks {
		if disk == nil || disk.DiskId == nil || *disk.DiskId != diskId || disk.DiskState == nil {
			continue
		}
		switch *disk.DiskState {
		case Disk_Status_Unattached, Disk_Status_Attached:
			return true, nil
		case Disk_Status_ToRecycle:
			return false, stopWaiting(fmt.Errorf("disk %s is in the recycle bin (%s)", diskId, Disk_Status_ToRecycle))
		}
	}
	return false, nil
}

// terminateDiskAfterFailedCreate tries once to terminate a disk that CreateDisk is reporting as
// failed, so that it is not left behind. A failure is only logged: the disk may not be listed yet.
func (DiskHandler *TencentDiskHandler) terminateDiskAfterFailedCreate(diskId string) {
	request := cbs.NewTerminateDisksRequest()
	request.DiskIds = common.StringPtrs([]string{diskId})
	if _, err := DiskHandler.Client.TerminateDisks(request); err != nil {
		cblogger.Warnf("failed to terminate disk %s after a failed CreateDisk; check and delete it manually: %v", diskId, err)
		return
	}
	cblogger.Infof("terminated disk %s after a failed CreateDisk", diskId)
}

// waitForDiskTerminated polls DescribeDisks until the disk is no longer listed or is TORECYCLE.
func (DiskHandler *TencentDiskHandler) waitForDiskTerminated(diskId string) error {
	return waitUntil("the deletion of the disk "+diskId, deleteWaitTimeout, deleteWaitInterval, func() (bool, error) {
		disks, err := DescribeDisks(DiskHandler.Client, []irs.IID{{SystemId: diskId}})
		if err != nil {
			if isTencentNotFoundError(err) {
				return true, nil
			}
			return false, err
		}
		for _, disk := range disks {
			if disk != nil && disk.DiskId != nil && *disk.DiskId == diskId {
				return disk.DiskState != nil && *disk.DiskState == Disk_Status_ToRecycle, nil
			}
		}
		return true, nil
	})
}

func (DiskHandler *TencentDiskHandler) AttachDisk(diskIID irs.IID, ownerVM irs.IID) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "AttachDisk()")
	start := call.Start()

	_, attachErr := AttachDisk(DiskHandler.Client, irs.IID{SystemId: diskIID.SystemId}, irs.IID{SystemId: ownerVM.SystemId})
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if attachErr != nil {
		cblogger.Error(attachErr)
		LoggingError(hiscallInfo, attachErr)
		return irs.DiskInfo{}, attachErr
	}
	calllogger.Info(call.String(hiscallInfo))

	_, statusErr := WaitForDone(DiskHandler.Client, irs.IID{SystemId: diskIID.SystemId}, Disk_Status_Attached)
	if statusErr != nil {
		return irs.DiskInfo{}, statusErr
	}

	diskInfo, diskInfoErr := DiskHandler.GetDisk(irs.IID{SystemId: diskIID.SystemId})
	if diskInfoErr != nil {
		cblogger.Error(diskInfoErr)
		return irs.DiskInfo{}, diskInfoErr
	}

	return diskInfo, nil
}

func (DiskHandler *TencentDiskHandler) DetachDisk(diskIID irs.IID, ownerVM irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "DetachDisk()")
	start := call.Start()

	request := cbs.NewDetachDisksRequest()

	request.DiskIds = common.StringPtrs([]string{diskIID.SystemId})

	_, err := DiskHandler.Client.DetachDisks(request)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	_, statusErr := WaitForDone(DiskHandler.Client, irs.IID{SystemId: diskIID.SystemId}, Disk_Status_Unattached)
	if statusErr != nil {
		return false, statusErr
	}

	return true, nil
}

func convertDiskInfo(diskResp *cbs.Disk) (irs.DiskInfo, error) {
	diskInfo := irs.DiskInfo{}

	diskInfo.IId = irs.IID{NameId: *diskResp.DiskName, SystemId: *diskResp.DiskId}
	diskInfo.DiskType = *diskResp.DiskType
	diskInfo.DiskSize = strconv.FormatInt(int64(*diskResp.DiskSize), 10)
	diskInfo.OwnerVM.SystemId = *diskResp.InstanceId
	diskInfo.CreatedTime, _ = time.Parse("2006-01-02 15:04:05", *diskResp.CreateTime)
	diskInfo.Status = convertTenStatusToDiskStatus(diskResp)
	diskInfo.Zone = *diskResp.Placement.Zone

	if diskResp.Tags != nil {
		var tagList []irs.KeyValue
		for _, tag := range diskResp.Tags {
			tagList = append(tagList, irs.KeyValue{
				Key:   *tag.Key,
				Value: *tag.Value,
			})
			diskInfo.TagList = tagList
		}
	}

	diskInfo.KeyValueList = irs.StructToKeyValueList(diskResp)
	return diskInfo, nil
}

// convertTenStatusToDiskStatus maps the Tencent DiskState (UNATTACHED, ATTACHING, ATTACHED, DETACHING,
// EXPANDING, ROLLBACKING, TORECYCLE, DUMPING) to a Spider disk status.
func convertTenStatusToDiskStatus(diskInfo *cbs.Disk) irs.DiskStatus {
	if diskInfo.DiskState != nil {
		switch *diskInfo.DiskState {
		case Disk_Status_ToRecycle:
			// Terminated: in the recycle bin, not usable any more.
			return irs.DiskDeleting
		case Disk_Status_Attached:
			return irs.DiskAttached
		case Disk_Status_Unattached:
			return irs.DiskAvailable
		}
	}

	// Transitional states (ATTACHING, DETACHING, EXPANDING, ...) or no state: use the attachment flag.
	if diskInfo.Attached != nil && *diskInfo.Attached {
		return irs.DiskAttached
	}
	return irs.DiskAvailable
}

func validateDisk(diskReqInfo *irs.DiskInfo) error {
	cloudOSMetaInfo, err := cim.GetCloudOSMetaInfo("TENCENT")
	if err != nil {
		cblogger.Error(err)
		return err
	}
	defaultType, defaultSize := "CLOUD_PREMIUM", "50"
	if len(cloudOSMetaInfo.RootDiskSize) > 0 {
		diskSizeArr := strings.Split(cloudOSMetaInfo.RootDiskSize[0], "|")
		if len(diskSizeArr) > 1 {
			defaultType, defaultSize = diskSizeArr[0], diskSizeArr[1]
		}
	}
	if diskReqInfo.DiskType == "" || diskReqInfo.DiskType == "default" {
		diskReqInfo.DiskType = defaultType
	}
	if diskReqInfo.DiskSize == "" || diskReqInfo.DiskSize == "default" {
		diskReqInfo.DiskSize = defaultSize
	}
	if _, err := strconv.ParseInt(diskReqInfo.DiskSize, 10, 64); err != nil {
		cblogger.Error(err)
		return err
	}
	return nil
}

func validateChangeDiskSize(diskInfo irs.DiskInfo, newSize string) error {
	diskSize, err := strconv.ParseInt(diskInfo.DiskSize, 10, 64)
	if err != nil {
		cblogger.Error(err)
		return err
	}
	newDiskSize, err := strconv.ParseInt(newSize, 10, 64)
	if err != nil {
		cblogger.Error(err)
		return err
	}
	if diskSize >= newDiskSize {
		return errors.New("Target Disk Size: " + newSize + " must be larger than existing Disk Size " + diskInfo.DiskSize)
	}
	return nil
}

/*
diskExist checks whether a disk with the given name exists.
Returns false if no resource has the name, true otherwise.
*/
func (DiskHandler *TencentDiskHandler) diskExist(chkName string) (bool, error) {
	cblogger.Debugf("chkName : %s", chkName)

	request := cbs.NewDescribeDisksRequest()

	request.Filters = []*cbs.Filter{
		{
			Name:   common.StringPtr("disk-name"),
			Values: common.StringPtrs([]string{chkName}),
		},
	}

	response, err := DiskHandler.Client.DescribeDisks(request)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	if *response.Response.TotalCount < 1 {
		return false, nil
	}

	cblogger.Infof("Found disk information - DiskId:[%s] / DiskName:[%s]", *response.Response.DiskSet[0].DiskId, *response.Response.DiskSet[0].DiskName)
	return true, nil
}

func (DiskHandler *TencentDiskHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID
	callLogInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, "Disk", "ListIID()")

	start := call.Start()
	diskSet, err := DescribeDisks(DiskHandler.Client, nil)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(callLogInfo, err)
		return nil, err
	}
	calllogger.Debug(call.String(callLogInfo))

	for _, disk := range diskSet {
		iid := irs.IID{SystemId: *disk.DiskId}
		iidList = append(iidList, &iid)
	}
	return iidList, nil
}

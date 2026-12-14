// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by ETRI, 2024.01.

package resources

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	// "github.com/davecgh/go-spew/spew"

	ktvpcsdk "github.com/cloud-barista/ktcloudvpc-sdk-go"
	volumes2 "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/blockstorage/v2/volumes"
	vattach "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/compute/v2/extensions/volumeattach"
	"github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/compute/v2/servers"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const (
	DefaultDataDiskSize      string = "100"
	DefaultDiskUsagePlanType string = "hourly"
)

type KTVpcDiskHandler struct {
	RegionInfo   idrv.RegionInfo
	VMClient     *ktvpcsdk.ServiceClient
	VolumeClient *ktvpcsdk.ServiceClient
}

func (diskHandler *KTVpcDiskHandler) CreateDisk(diskReqInfo irs.DiskInfo) (irs.DiskInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called CreateDisk()")
	callLogInfo := getCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, diskReqInfo.IId.NameId, "CreateDisk()")

	if strings.EqualFold(diskReqInfo.IId.NameId, "") {
		newErr := fmt.Errorf("Invalid Disk NameId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	if strings.EqualFold(diskHandler.RegionInfo.Zone, "") {
		newErr := fmt.Errorf("Invalid Zone Info!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	reqDiskType := diskReqInfo.DiskType // 'default', 'HDD' or 'SSD'
	reqDiskSize := diskReqInfo.DiskSize // 10~2000(GB)

	if strings.EqualFold(reqDiskType, "") || strings.EqualFold(reqDiskType, "default") {
		reqDiskType = "SSD" // Default to SSD
	} else if strings.EqualFold(reqDiskType, "HDD") {
		reqDiskType = "HDD"
	} else if strings.EqualFold(reqDiskType, "SSD") {
		reqDiskType = "SSD"
	} else {
		newErr := fmt.Errorf("Invalid Disk Type!!")
		cblogger.Error(newErr.Error())
	}

	if strings.EqualFold(reqDiskSize, "") || strings.EqualFold(reqDiskSize, "default") {
		reqDiskSize = DefaultDataDiskSize // In case, Volume Size is not specified.
	}

	reqDiskSizeInt, err := strconv.Atoi(reqDiskSize)
	if err != nil {
		newErr := fmt.Errorf("Failed to Convert Disk Size to Int. type. [%v]", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	create0pts := volumes2.CreateOpts{
		AvailabilityZone: diskHandler.RegionInfo.Zone,
		Size:             reqDiskSizeInt,
		Name:             diskReqInfo.IId.NameId,
		UsagePlanType:    DefaultDiskUsagePlanType,
	}
	// cblogger.Info("\n### Disk create 0pts : ")
	// spew.Dump(create0pts)
	// cblogger.Info("\n")

	start := call.Start()
	diskResult, err := volumes2.Create(diskHandler.VolumeClient, create0pts).Extract()
	if err != nil {
		newErr := fmt.Errorf("Failed to Create New Disk Volume. [%v]", err.Error())
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	loggingInfo(callLogInfo, start)

	// Because there are functions that use 'NameId', Input NameId too
	newDiskIID := irs.IID{NameId: diskResult.Name, SystemId: diskResult.ID}

	// Wait for created VM info to be inquired
	curStatus, err := diskHandler.waitForDiskCreation(newDiskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Wait to Get Disk Info. [%v]", err.Error())
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	cblogger.Infof("==> Disk Status of [%s] : [%s]", newDiskIID.NameId, curStatus)

	// Check VM Deploy Status
	diskResult, err = volumes2.Get(diskHandler.VolumeClient, diskResult.ID).Extract()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the KT Disk Info!! : [%v]", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	newDiskInfo, err := diskHandler.mappingDiskInfo(*diskResult)
	if err != nil {
		newErr := fmt.Errorf("Failed to Map Disk Info. : [%v]", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	return newDiskInfo, nil
}

func (diskHandler *KTVpcDiskHandler) ListDisk() ([]*irs.DiskInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called ListDisk()")
	callLogInfo := getCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, "ListDisk()", "ListDisk()")

	listOpts := volumes2.ListOpts{}
	start := call.Start()
	allPages, err := volumes2.List(diskHandler.VolumeClient, listOpts).AllPages()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get KT Cloud Volume list!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return nil, newErr
	}
	loggingInfo(callLogInfo, start)

	ktVolumeList, err := volumes2.ExtractVolumes(allPages)
	if err != nil {
		newErr := fmt.Errorf("Failed to Extract KT Cloud Volume list!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return nil, newErr
	}
	// spew.Dump(ktVolumeList)

	var volumeInfoList []*irs.DiskInfo
	for _, volume := range ktVolumeList {
		volumeInfo, err := diskHandler.mappingDiskInfo(volume)
		if err != nil {
			newErr := fmt.Errorf("Failed to Get Disk Info list!! : [%v] ", err)
			cblogger.Error(newErr.Error())
			loggingError(callLogInfo, newErr)
			return nil, newErr
		}
		volumeInfoList = append(volumeInfoList, &volumeInfo)
	}
	return volumeInfoList, nil
}

func (diskHandler *KTVpcDiskHandler) GetDisk(diskIID irs.IID) (irs.DiskInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called GetDisk()")
	callLogInfo := getCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, diskIID.SystemId, "GetDisk()")

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	start := call.Start()
	ktVolumeInfo, err := volumes2.Get(diskHandler.VolumeClient, diskIID.SystemId).Extract()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the KT Disk Info!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	loggingInfo(callLogInfo, start)
	// cblogger.Info(ktVolumeInfo)
	// spew.Dump(ktVolumeInfo)

	volumeInfo, err := diskHandler.mappingDiskInfo(*ktVolumeInfo)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Disk Info!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	return volumeInfo, nil
}

func (diskHandler *KTVpcDiskHandler) ChangeDiskSize(diskIID irs.IID, newDiskSize string) (bool, error) {
	cblogger.Info("KT Cloud VPC Driver: called ChangeDiskSize()")

	return false, fmt.Errorf("Does not support ChangeDiskSize() yet!!")
}

func (diskHandler *KTVpcDiskHandler) DeleteDisk(diskIID irs.IID) (bool, error) {
	cblogger.Info("KT Cloud VPC Driver: called DeleteDisk()")
	callLogInfo := getCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, "DeleteDisk()", "DeleteDisk()")

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return false, newErr
	}

	// curStatus, err := diskHandler.getDiskStatus(diskIID)
	// if err != nil {
	// 	newErr := fmt.Errorf("Failed to Get the Disk Status : [%v] ", err)
	// 	cblogger.Error(newErr.Error())
	// 	return false, newErr
	// } else if strings.EqualFold(string(curStatus), string(irs.DiskAttached)) {
	// 	newErr := fmt.Errorf("Failed to Delete the Disk Volume. The Disk Status is 'Attached'.")
	// 	cblogger.Error(newErr.Error())
	// 	loggingError(callLogInfo, newErr)
	// 	return false, newErr
	// }

	delOpts := volumes2.DeleteOpts{
		Cascade: true, // Delete all snapshots of this volume as well.
	}
	start := call.Start()
	delErr := volumes2.Delete(diskHandler.VolumeClient, diskIID.SystemId, delOpts).ExtractErr()
	if delErr != nil && strings.Contains(strings.ToLower(delErr.Error()), "attached") {
		// KT Cloud can leave a volume 'in-use' with an attachment to a VM that was already terminated.
		// Release only such stale attachments, then retry the delete once.
		released, relErr := diskHandler.releaseStaleAttachments(diskIID.SystemId)
		if relErr != nil {
			cblogger.Errorf("Could not release stale attachments of the Disk [%s] : [%v]", diskIID.SystemId, relErr)
		} else if released {
			delErr = volumes2.Delete(diskHandler.VolumeClient, diskIID.SystemId, delOpts).ExtractErr()
		} else {
			cblogger.Errorf("The Disk [%s] has no stale attachment to release (it is attached to an existing VM, or KT reports no attachment)", diskIID.SystemId)
		}
	}
	if delErr != nil {
		newErr := fmt.Errorf("Failed to Delete the Disk Volume!! : [%v] ", delErr)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return false, newErr
	}
	loggingInfo(callLogInfo, start)

	// Volume deletion is asynchronous; wait until the volume is gone so that a failure ('error_deleting') is reported.
	if waitErr := diskHandler.waitForDiskDeletion(diskIID.SystemId); waitErr != nil {
		newErr := fmt.Errorf("failed to wait for the disk [%s] to be deleted: %w", diskIID.SystemId, waitErr)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return false, newErr
	}

	return true, nil
}

// waitForDiskDeletion waits until the volume returns 'not found', failing fast on 'error_deleting'.
func (diskHandler *KTVpcDiskHandler) waitForDiskDeletion(volumeId string) error {
	return waitUntilGone(5*time.Minute, 5*time.Second, func() (bool, error) {
		vol, err := volumes2.Get(diskHandler.VolumeClient, volumeId).Extract()
		if err != nil {
			if isKTNotFoundErr(err) {
				return true, nil
			}
			return false, err
		}
		return diskDeletionDone(vol.Status)
	})
}

// diskDeletionDone classifies a KT volume status seen while waiting for the volume deletion.
func diskDeletionDone(status string) (bool, error) {
	switch strings.ToLower(status) {
	case "deleted":
		return true, nil
	case "error_deleting":
		return false, fmt.Errorf("the disk status is '%s': %w", status, errTerminalState)
	}
	return false, nil
}

func (diskHandler *KTVpcDiskHandler) AttachDisk(diskIID irs.IID, vmIID irs.IID) (irs.DiskInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called AttachDisk()")
	callLogInfo := getCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, diskIID.SystemId, "AttachDisk()")

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	} else if strings.EqualFold(vmIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	curStatus, err := diskHandler.getDiskStatus(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Disk Status : [%v] ", err)
		cblogger.Error(newErr.Error())
		return irs.DiskInfo{}, newErr
	} else if strings.EqualFold(string(curStatus), string(irs.DiskAttached)) {
		newErr := fmt.Errorf("Failed to Attach the Disk Volume. The Disk is already 'Attached'.")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	start := call.Start()
	createOpts := vattach.CreateOpts{
		VolumeID: diskIID.SystemId,
	}
	_, createErr := vattach.Create(diskHandler.VMClient, vmIID.SystemId, createOpts).Extract()
	if createErr != nil {
		newErr := fmt.Errorf("Failed to Attach the Disk Volume!! : [%v] ", createErr)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	loggingInfo(callLogInfo, start)

	// Wait for Disk Attachment finished
	curStatus, waitErr := diskHandler.waitForDiskAttachment(diskIID)
	if waitErr != nil {
		newErr := fmt.Errorf("Failed to Wait to Get Disk Info. [%v]", waitErr.Error())
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	cblogger.Infof("==> Disk Status : [%s]", string(curStatus))

	diskInfo, err := diskHandler.GetDisk(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Disk Info!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	return diskInfo, nil
}

func (diskHandler *KTVpcDiskHandler) DetachDisk(diskIID irs.IID, vmIID irs.IID) (bool, error) {
	cblogger.Info("KT Cloud VPC Driver: called DetachDisk()")
	callLogInfo := getCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, diskIID.SystemId, "DetachDisk()")

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return false, newErr
	} else if strings.EqualFold(vmIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return false, newErr
	}

	curStatus, err := diskHandler.getDiskStatus(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Disk Status : [%v] ", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	} else if !strings.EqualFold(string(curStatus), string(irs.DiskAttached)) {
		newErr := fmt.Errorf("Failed to Detach the Disk Volume. The Disk Status is Not 'Attached'.")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return false, newErr
	}

	isBootable, err := diskHandler.isBootableDisk(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Bootable Disk Info. : [%v] ", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	} else if isBootable {
		newErr := fmt.Errorf("Failed to Detach the Disk Volume. The Disk is 'Bootable Disk and Attached'.")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return false, newErr
	}

	start := call.Start()
	delErr := vattach.Delete(diskHandler.VMClient, vmIID.SystemId, diskIID.SystemId).ExtractErr()
	if delErr != nil {
		newErr := fmt.Errorf("Failed to Detach the Disk Volume!! : [%v] ", delErr)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return false, newErr
	}
	loggingInfo(callLogInfo, start)

	// The detach is async ('detaching' is reported as Attached): wait until the disk is Available,
	// so that a Get, attach or delete right after this sees the detached disk.
	if waitErr := diskHandler.waitForDiskDetachment(diskIID); waitErr != nil {
		newErr := fmt.Errorf("Failed to Wait for the Disk Detachment. [%v]", waitErr)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return false, newErr
	}

	return true, nil
}

// Waiting for up to 5 minutes during Disk Detachment until the Disk is Available
func (diskHandler *KTVpcDiskHandler) waitForDiskDetachment(diskIID irs.IID) error {
	const interval = 2 * time.Second
	const timeout = 5 * time.Minute
	for deadline := time.Now().Add(timeout); ; {
		curStatus, err := diskHandler.getDiskStatus(diskIID)
		if err != nil {
			return fmt.Errorf("Failed to Get the Disk Status of [%s] : [%v]", diskIID.NameId, err)
		}
		switch curStatus {
		case irs.DiskAvailable:
			return nil
		case irs.DiskError:
			return fmt.Errorf("The Disk [%s] status is '%s' during the Disk 'Detachment'", diskIID.NameId, curStatus)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Despite waiting for %v, the Disk [%s] status is '%s'", timeout, diskIID.NameId, curStatus)
		}
		cblogger.Infof("The Disk is still [%s], so wait during the Disk 'Detachment'.", curStatus)
		time.Sleep(interval)
	}
}

// Waiting for up to 500 seconds during Disk creation until Disk info. can be get
func (diskHandler *KTVpcDiskHandler) waitForDiskCreation(diskIID irs.IID) (irs.DiskStatus, error) {
	cblogger.Info("===> Since Disk info. cannot be retrieved immediately after Disk creation, it waits until running.")

	curRetryCnt := 0
	maxRetryCnt := 500
	for {
		curStatus, err := diskHandler.getDiskStatus(diskIID)
		if err != nil {
			newErr := fmt.Errorf("Failed to Get the Disk Status of [%s] : [%v] ", diskIID.NameId, err)
			cblogger.Error(newErr.Error())
			return "Failed. ", newErr
		} else {
			cblogger.Infof("Succeeded in Getting the Disk Status of [%s] : [%s]", diskIID.NameId, string(curStatus))
		}

		cblogger.Infof("===> Disk Status : [%s]", string(curStatus))

		switch string(curStatus) {
		case "Creating":
			curRetryCnt++
			cblogger.Infof("The Disk is still 'Creating', so wait for a second more before inquiring the Disk info.")
			time.Sleep(time.Second * 2)
			if curRetryCnt > maxRetryCnt {
				newErr := fmt.Errorf("Despite waiting for a long time(%d sec), the Disk status is %s, so it is forcibly finished.", maxRetryCnt, string(curStatus))
				cblogger.Error(newErr.Error())
				return "Failed. ", newErr
			}
		default:
			cblogger.Infof("===> ### The Disk 'Creation' is finished, stopping the waiting.")
			return curStatus, nil
			//break
		}
	}
}

// Waiting for up to 500 seconds during Disk Attachment
func (diskHandler *KTVpcDiskHandler) waitForDiskAttachment(diskIID irs.IID) (irs.DiskStatus, error) {
	curRetryCnt := 0
	maxRetryCnt := 500
	for {
		curStatus, err := diskHandler.getDiskStatus(diskIID)
		if err != nil {
			newErr := fmt.Errorf("Failed to Get the Disk Status of [%s] : [%v] ", diskIID.NameId, err)
			cblogger.Error(newErr.Error())
			return "Failed. ", newErr
		} else {
			cblogger.Infof("Succeeded in Getting the Disk Status of [%s] : [%s]", diskIID.NameId, curStatus)
		}

		cblogger.Infof("===> Disk Status : [%s]", string(curStatus))

		switch string(curStatus) {
		case string(irs.DiskCreating), string(irs.DiskAvailable), string(irs.DiskDeleting), string(irs.DiskError), "Unknown":
			curRetryCnt++
			cblogger.Infof("The Disk is still [%s], so wait for a second more during the Disk 'Attachment'.", string(curStatus))
			time.Sleep(time.Second * 2)
			if curRetryCnt > maxRetryCnt {
				newErr := fmt.Errorf("Despite waiting for a long time(%d sec), the Disk status is '%s', so it is forcibly finished.", maxRetryCnt, string(curStatus))
				cblogger.Error(newErr.Error())
				return "Failed. ", newErr
			}
		default:
			cblogger.Infof("===> ### The Disk 'Attachment' is finished, stopping the waiting.")
			return curStatus, nil
			//break
		}
	}
}

func (diskHandler *KTVpcDiskHandler) getDiskStatus(diskIID irs.IID) (irs.DiskStatus, error) {
	cblogger.Info("KT Cloud VPC Driver: called getDiskStatus()")

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		return irs.DiskError, newErr
	}

	diskResult, err := volumes2.Get(diskHandler.VolumeClient, diskIID.SystemId).Extract()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the KT Disk Info!! : [%v]", err)
		cblogger.Error(newErr.Error())
		return irs.DiskError, newErr
	}

	cblogger.Infof("# diskResult.Status of KT Cloud : [%s]", diskResult.Status)
	diskStatus := convertDiskStatus(diskResult.Status)

	return diskStatus, nil
}

func convertDiskStatus(diskStatus string) irs.DiskStatus {
	cblogger.Info("KT Cloud VPC Driver: called convertDiskStatus()")

	var resultStatus irs.DiskStatus
	switch strings.ToLower(diskStatus) {
	case "creating":
		resultStatus = irs.DiskCreating
	case "available":
		resultStatus = irs.DiskAvailable
	case "in-use":
		resultStatus = irs.DiskAttached
	// Transitional statuses are reported with the 5 standard statuses (Creating, Available, Attached,
	// Deleting, Error): a disk keeps its previous status until the attach/detach is done.
	case "attaching", "reserved": // 'reserved' precedes 'attaching' in the Cinder attach flow
		resultStatus = irs.DiskAvailable
	case "detaching":
		resultStatus = irs.DiskAttached
	case "deleting":
		resultStatus = irs.DiskDeleting
	case "error":
		resultStatus = irs.DiskError
	case "error_deleting":
		resultStatus = irs.DiskError
	case "error_backing-up":
		resultStatus = irs.DiskError
	case "error_restoring":
		resultStatus = irs.DiskError
	case "error_extending":
		resultStatus = irs.DiskError
	default:
		resultStatus = "Unknown"
	}

	return resultStatus
}

func (diskHandler *KTVpcDiskHandler) isBootableDisk(diskIID irs.IID) (bool, error) {
	cblogger.Info("KT Cloud VPC Driver: called isBootableDisk()")

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	diskResult, err := volumes2.Get(diskHandler.VolumeClient, diskIID.SystemId).Extract()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the KT Disk Info!! : [%v]", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	isBootable, err := strconv.ParseBool(diskResult.Bootable)
	if err != nil {
		newErr := fmt.Errorf("Failed to Parse the String value!! : [%v]", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	return isBootable, nil
}

func (diskHandler *KTVpcDiskHandler) mappingDiskInfo(volume volumes2.Volume) (irs.DiskInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called mappingDiskInfo()")
	// cblogger.Info("\n\n### volume : ")
	// spew.Dump(volume)
	// cblogger.Info("\n")

	// Convert to KTC
	convertedTime, err := convertTimeToKTC(volume.CreatedAt)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Converted Time. [%v]", err)
		return irs.DiskInfo{}, newErr
	}

	diskInfo := irs.DiskInfo{
		IId: irs.IID{
			SystemId: volume.ID,
		},
		Zone:        volume.AvailabilityZone,
		DiskSize:    strconv.Itoa(volume.Size),
		Status:      convertDiskStatus(volume.Status),
		CreatedTime: convertedTime,

		KeyValueList: irs.StructToKeyValueList(volume),
	}

	if strings.EqualFold(volume.Name, "") { // Bootable disk
		diskInfo.IId.NameId = "Auto_Created_Booting_Disk"
	} else {
		diskInfo.IId.NameId = volume.Name
	}

	if strings.Contains(volume.VolumeType, "HDD") { // Ex) volume.VolumeType : "HDD-2000iops"
		diskInfo.DiskType = "HDD"
	} else if strings.Contains(volume.VolumeType, "SSD") {
		diskInfo.DiskType = "SSD"
	}

	if volume.Attachments != nil && len(volume.Attachments) > 0 {
		for _, attachment := range volume.Attachments {
			// ### Because of the abnormal cases of KT Cloud Volume aftger VM Terminateon(Except Not exist VM)
			ktVm, err := servers.Get(diskHandler.VMClient, attachment.ServerID).Extract()
			if err != nil {
				// Expected while the attached VM is being (or was just) deleted, so not logged as an error
				cblogger.Infof("Failed to Get the VM [%s] of the Disk attachment : [%v]", attachment.ServerID, err)
				// return irs.DiskInfo{}, newErr
			} else if !strings.EqualFold(ktVm.Name, "") {
				diskInfo.OwnerVM = irs.IID{
					NameId:   ktVm.Name,
					SystemId: attachment.ServerID,
				}
			}
		}
	}

	// Check if 'Image Name' value exists and add it to the key/value list
	keyValue := irs.KeyValue{}
	if imageName, exists := volume.VolumeImageMetadata["image_name"]; exists {
		keyValue = irs.KeyValue{Key: "ImageName", Value: imageName}
	} else {
		cblogger.Info("Image Name not found in volume info.")
	}
	diskInfo.KeyValueList = append(diskInfo.KeyValueList, keyValue)

	return diskInfo, nil
}

func (diskHandler *KTVpcDiskHandler) getImageNameandIDWithDiskID(diskId string) (irs.IID, error) {
	cblogger.Info("KT Cloud VPC Driver: called getImageNameandIDWithDiskID()")

	if strings.EqualFold(diskId, "") {
		newErr := fmt.Errorf("Invalid Disk ID!!")
		cblogger.Error(newErr.Error())
		return irs.IID{}, newErr
	}

	diskResult, err := volumes2.Get(diskHandler.VolumeClient, diskId).Extract()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the KT Disk Info!! : [%v]", err)
		cblogger.Error(newErr.Error())
		return irs.IID{}, newErr
	}

	var imageIID irs.IID
	bootable, err := strconv.ParseBool(diskResult.Bootable)
	if err != nil {
		newErr := fmt.Errorf("Failed to Parse the String to Bool!! : [%v]", err)
		return irs.IID{}, newErr
	}
	if bootable {
		// Extract the image name
		imageName, ok := diskResult.VolumeImageMetadata["image_name"]
		if !ok {
			cblogger.Info("Image Name not found")
		}

		// Extract the image id
		imageId, ok := diskResult.VolumeImageMetadata["image_id"]
		if !ok {
			cblogger.Info("Image ID not found")
		}

		if !strings.EqualFold(imageName, "") && !strings.EqualFold(imageId, "") {
			imageIID.NameId = imageName
			imageIID.SystemId = imageId
		} else {
			newErr := fmt.Errorf("Failed to Get the KT Disk Info!! : [%v]", err)
			cblogger.Error(newErr.Error())
			return irs.IID{}, newErr
		}
	} else {
		newErr := fmt.Errorf("The Disk Volume is Not Bootable!!")
		return irs.IID{}, newErr
	}

	return imageIID, nil
}

func (diskHandler *KTVpcDiskHandler) getKtVolumeList() ([]volumes2.Volume, error) {
	cblogger.Info("KT Cloud VPC Driver: called getKtVolumeList()")
	callLogInfo := getCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, "getKtVolumeList()", "getKtVolumeList()")

	listOpts := volumes2.ListOpts{}
	start := call.Start()
	allPages, err := volumes2.List(diskHandler.VolumeClient, listOpts).AllPages()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get KT Cloud Volume Pages!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return nil, newErr
	}
	loggingInfo(callLogInfo, start)

	ktVolumeList, err := volumes2.ExtractVolumes(allPages)
	if err != nil {
		newErr := fmt.Errorf("Failed to Extract KT Cloud Volume list!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return nil, newErr
	}
	// spew.Dump(ktVolumeList)

	if len(ktVolumeList) < 1 {
		newErr := fmt.Errorf("KT Cloud Volume does Not Exist!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return nil, newErr
	}
	return ktVolumeList, nil
}

func (diskHandler *KTVpcDiskHandler) ListIID() ([]*irs.IID, error) {
	cblogger.Info("Cloud driver: called ListIID()!!")
	callLogInfo := getCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, "ListIID()", "ListIID()")

	listOpts := volumes2.ListOpts{}
	start := call.Start()
	allPages, err := volumes2.List(diskHandler.VolumeClient, listOpts).AllPages()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get KT Cloud Volume list!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}
	loggingInfo(callLogInfo, start)

	ktVolumeList, err := volumes2.ExtractVolumes(allPages)
	if err != nil {
		newErr := fmt.Errorf("Failed to Extract KT Cloud Volume list!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	if len(ktVolumeList) < 1 {
		cblogger.Info("### There is No Disk!!")
		return nil, nil
	}

	var iidList []*irs.IID
	for _, volume := range ktVolumeList {
		iid := &irs.IID{}
		if strings.EqualFold(volume.Name, "") { // Bootable disk
			iid = &irs.IID{
				NameId:   "Auto_Created_Booting_Disk",
				SystemId: volume.ID,
			}
		} else {
			iid = &irs.IID{
				NameId:   volume.Name,
				SystemId: volume.ID,
			}
		}
		iidList = append(iidList, iid)
	}
	return iidList, nil
}

// isKTNotFoundErr reports whether err is a 'not found' from KT Cloud. KT can return it as an HTTP 400
// whose body is {"itemNotFound":{"code":404,...}}, so the message is checked as well as the type.
func isKTNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	var e404 ktvpcsdk.ErrDefault404
	if errors.As(err, &e404) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "itemnotfound") || strings.Contains(msg, "could not be found")
}

// releaseStaleAttachments detaches the attachments of a volume whose VM no longer exists.
// KT Cloud can leave a volume 'in-use' with an attachment to a terminated VM, which blocks DeleteDisk.
// KT's Cinder rejects a volume-side detach of a Nova attachment (409 ConflictNovaUsingAttachment),
// but the Compute API detach (os-volume_attachments) still works for the terminated VM
// once its soft-delete has finished.
// Nothing is touched if any attached VM still exists.
// It returns true when stale attachments were released and the volume became 'available'.
func (diskHandler *KTVpcDiskHandler) releaseStaleAttachments(volumeId string) (bool, error) {
	vol, err := volumes2.Get(diskHandler.VolumeClient, volumeId).Extract()
	if err != nil {
		return false, err
	}
	if len(vol.Attachments) == 0 {
		return false, nil
	}
	for _, att := range vol.Attachments {
		_, err := servers.Get(diskHandler.VMClient, att.ServerID).Extract()
		if err == nil {
			return false, nil // attached to an existing VM: not stale
		}
		if !isKTNotFoundErr(err) {
			return false, err
		}
	}
	for _, att := range vol.Attachments {
		cblogger.Infof("Releasing the stale attachment of the Disk [%s] to the terminated VM [%s]", volumeId, att.ServerID)
		// Right after VM deletion, KT keeps the VM in task_state 'soft-deleting' for a while (the VM is
		// already 404 to Get) and rejects the detach with 409; retry until that finishes.
		var detachErr error
		for i := 0; i < 15; i++ {
			detachErr = vattach.Delete(diskHandler.VMClient, att.ServerID, volumeId).ExtractErr()
			if detachErr == nil || !strings.Contains(detachErr.Error()+ktErrBody(detachErr), "soft-deleting") {
				break
			}
			time.Sleep(4 * time.Second)
		}
		if detachErr != nil {
			return false, fmt.Errorf("failed to detach the Disk [%s] from the terminated VM [%s] : %v%s", volumeId, att.ServerID, detachErr, ktErrBody(detachErr))
		}
	}
	for i := 0; i < 30; i++ {
		vol, err = volumes2.Get(diskHandler.VolumeClient, volumeId).Extract()
		if err == nil && strings.EqualFold(vol.Status, "available") {
			return true, nil
		}
		time.Sleep(2 * time.Second)
	}
	return false, fmt.Errorf("the Disk [%s] did not become 'available' after releasing its stale attachments", volumeId)
}

// ktErrBody returns the response body of a KT API error, if any, to show why a request was rejected.
func ktErrBody(err error) string {
	var e ktvpcsdk.ErrUnexpectedResponseCode
	if errors.As(err, &e) && len(e.Body) > 0 {
		return " (" + string(e.Body) + ")"
	}
	return ""
}

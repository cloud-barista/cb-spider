// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by ETRI, 2022.09.

package resources

import (
	"fmt"
	// "io/ioutil"
	// "os"
	"strconv"
	"strings"
	"time"
	// "github.com/davecgh/go-spew/spew"

	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/ncloud"
	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vserver"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const (
	DefaultDiskSize	string = "100"
	// DefaultDiskSize	string = "10" : makes an error
)

type NcpVpcDiskHandler struct {
	RegionInfo    idrv.RegionInfo
	VMClient      *vserver.APIClient
}

// ### Caution : Incase of NCP VPC, there must be a created VM to create a new disk volume.
func (diskHandler *NcpVpcDiskHandler) CreateDisk(diskReqInfo irs.DiskInfo) (irs.DiskInfo, error) {
	cblogger.Info("NCP VPC Driver: called CreateDisk()")	
	InitLog()
	callLogInfo := GetCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, diskReqInfo.IId.NameId, "CreateDisk()") // HisCall logging

	if strings.EqualFold(diskReqInfo.IId.NameId, "") {
		newErr := fmt.Errorf("Invalid Disk NameId!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	
	// ### In case of KVM based VM and Bockstorage
	// ### Bloack storage size : In case of KVM Block Storage : Min : 100, Max : 16380 GB(in 10 GB increments)
	// The API manual is incorrect.
	reqDiskType := diskReqInfo.DiskType // Option : 'default', FB1, FB2, CB1, CB2 or the aliases 'HDD'(FB1) and 'SSD'(CB1)
	reqDiskSizeGbStr := diskReqInfo.DiskSize

	reqDiskTypeKVM, err := ncpKvmVolumeType(reqDiskType, false)
	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(callLogInfo, err)
		return irs.DiskInfo{}, err
	}

	if strings.EqualFold(reqDiskSizeGbStr, "") || strings.EqualFold(reqDiskSizeGbStr, "default") {
		reqDiskSizeGbStr = DefaultDiskSize  // In case, Volume Size is not specified.
	}
	cblogger.Infof("==> reqDiskSizeGbStr : [%s]", reqDiskSizeGbStr)

	// Covert String to Int64
	reqDiskSizeGbInt64, err := strconv.ParseInt(reqDiskSizeGbStr, 10, 64)
	if err != nil {
		newErr := fmt.Errorf("String to Int64 Converting Error!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	// Convert to int32 (but only for 2TB or less)
	reqDiskSizeGbInt32 := int32(reqDiskSizeGbInt64)
	cblogger.Infof("==> reqDiskSizeGbInt32 : [%d]", reqDiskSizeGbInt32)

	// For Zone-based control!!
	var reqZoneId string
	if strings.EqualFold(diskReqInfo.Zone, "") {
		reqZoneId = diskHandler.RegionInfo.Zone
	} else {
		reqZoneId = diskReqInfo.Zone
	}

	// Ref) https://api.ncloud-docs.com/docs/compute-vserver-storage-createblockstorageinstance
    // KVM block storage must not have a serverInstanceNo because it is not supported to be assigned to a server at creation time.
    // ### Bloack storage size : In case of KVM Block Storage : Min : 100, Max : 16380 GB(in 10 GB increments)
	storageReq := vserver.CreateBlockStorageInstanceRequest{
		RegionCode: 					ncloud.String(diskHandler.RegionInfo.Region),
		ZoneCode: 						ncloud.String(reqZoneId), 				// *** Required for KVM block storage
		BlockStorageName: 				ncloud.String(diskReqInfo.IId.NameId),
		BlockStorageSize: 				&reqDiskSizeGbInt32,						// *** Required (Not Optional)
		// BlockStorageDiskDetailTypeCode: ncloud.String(reqDiskType),				// Only XEN block storage is valid. Options : SSD | HDD (Default : SSD)
		BlockStorageVolumeTypeCode:		ncloud.String(reqDiskTypeKVM),			// *** Required for KVM block storage. Options : FB1 | CB1 (Not SSD or HDD)
		// ServerInstanceNo: 				ncloud.String(instanceNo),				// *** Required for XEN block storage.
	}

	callLogStart := call.Start()
	result, err := diskHandler.VMClient.V2Api.CreateBlockStorageInstance(&storageReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Create New Disk Volume. : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if *result.TotalRows < 1 {
		newErr := fmt.Errorf("Failed to Find the Created New Disk Volume Info!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	} else {
		cblogger.Info("Succeeded in Creating the Block Storage Volume.")
	}

	newDiskIID := irs.IID{NameId: *result.BlockStorageInstanceList[0].BlockStorageName, SystemId: *result.BlockStorageInstanceList[0].BlockStorageInstanceNo}

	// Wait for Disk Creation Process finished
	curStatus, err := diskHandler.waitForDiskCreation(newDiskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Wait for the Disk Creation. [%v]", err.Error())
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	cblogger.Infof("==> New Disk Volume Status : [%s]", curStatus)

	newDiskInfo, err := diskHandler.GetDisk(newDiskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to the Get Disk Info!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	return newDiskInfo, nil
}

func (diskHandler *NcpVpcDiskHandler) ListDisk() ([]*irs.DiskInfo, error) {
	cblogger.Info("NCP VPC Driver: called ListDisk()")
	InitLog()
	callLogInfo := GetCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, "ListDisk()", "ListDisk()") // HisCall logging

	storageReq := vserver.GetBlockStorageInstanceListRequest{
		RegionCode: ncloud.String(diskHandler.RegionInfo.Region),   // $$$ Caution!!
	}

	callLogStart := call.Start()
	result, err := diskHandler.VMClient.V2Api.GetBlockStorageInstanceList(&storageReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Block Storage List : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	var diskInfoList []*irs.DiskInfo
	if len(result.BlockStorageInstanceList) < 1 {
		cblogger.Info("### Block Storage does Not Exist!!")
	} else {
		cblogger.Info("Succeeded in Getting Block Storage list from NCP VPC.")
		for _, storage := range result.BlockStorageInstanceList {
			if storage == nil {
				continue
			}
			storageInfo, err := diskHandler.mappingDiskInfo(*storage)
			if err != nil {
				// The disk is in the list response, so keep it with the fields read from that response.
				cblogger.Errorf("Failed to map the Block Storage [%s] : [%v]", ncloud.StringValue(storage.BlockStorageInstanceNo), err)
				storageInfo = irs.DiskInfo{
					IId:          irs.IID{NameId: ncloud.StringValue(storage.BlockStorageName), SystemId: ncloud.StringValue(storage.BlockStorageInstanceNo)},
					Zone:         ncloud.StringValue(storage.ZoneCode),
					Status:       ncpDiskStatusOf(storage),
					KeyValueList: []irs.KeyValue{{Key: diskLookupErrorKey, Value: "failed to read the disk details: " + err.Error()}},
				}
			}
			diskInfoList = append(diskInfoList, &storageInfo)
		}
	}
	return diskInfoList, nil
}

// diskLookupErrorKey is the KeyValueList key that ListDisk sets on a disk whose details could not be read.
const diskLookupErrorKey = "LookupError"

func (diskHandler *NcpVpcDiskHandler) GetDisk(diskIID irs.IID) (irs.DiskInfo, error) {
	cblogger.Info("NCP VPC Driver: called GetDisk()")
	InitLog()
	callLogInfo := GetCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, diskIID.SystemId, "GetDisk()") // HisCall logging

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	ncpDiskInfo, err := diskHandler.getNcpDiskInfo(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Disk Info : [%v] ", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	storageInfo, err := diskHandler.mappingDiskInfo(*ncpDiskInfo)
	if err != nil {
		newErr := fmt.Errorf("Failed to Map the Block Storage Info : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	return storageInfo, nil
}

func (diskHandler *NcpVpcDiskHandler) ChangeDiskSize(diskIID irs.IID, size string) (bool, error) {
	cblogger.Info("NCP VPC Driver: called ChangeDiskSize()")
	InitLog()
	callLogInfo := GetCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, diskIID.SystemId, "ChangeDiskSize()") // HisCall logging
	
	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	intSize, err := strconv.Atoi(size)
	if err != nil || intSize < 1 {
		newErr := fmt.Errorf("invalid disk size %q: it must be a positive number of GB", size)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	int32Size := int32(intSize)

	disk, err := diskHandler.getNcpDiskInfo(diskIID)
	if err != nil {
		newErr := fmt.Errorf("failed to change the block storage volume size: %v", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	// NCP has a resize API per hypervisor: changeBlockStorageVolumeSize rejects KVM block storage
	// ("Hypervisor not supported"), so KVM (3rd generation) disks use changeBlockStorageInstance.
	callLogStart := call.Start()
	var returnMessage string
	var resized []*vserver.BlockStorageInstance
	if isKvmBlockStorage(disk) {
		result, changeErr := diskHandler.VMClient.V2Api.ChangeBlockStorageInstance(&vserver.ChangeBlockStorageInstanceRequest{
			RegionCode:             ncloud.String(diskHandler.RegionInfo.Region),
			BlockStorageInstanceNo: ncloud.String(diskIID.SystemId),
			BlockStorageSize:       &int32Size,
		})
		err = changeErr
		if result != nil {
			returnMessage, resized = ncloud.StringValue(result.ReturnMessage), result.BlockStorageInstanceList
		}
	} else {
		result, changeErr := diskHandler.VMClient.V2Api.ChangeBlockStorageVolumeSize(&vserver.ChangeBlockStorageVolumeSizeRequest{
			RegionCode:             ncloud.String(diskHandler.RegionInfo.Region),
			BlockStorageInstanceNo: ncloud.String(diskIID.SystemId),
			BlockStorageSize:       &int32Size,
		})
		err = changeErr
		if result != nil {
			returnMessage, resized = ncloud.StringValue(result.ReturnMessage), result.BlockStorageInstanceList
		}
	}
	if err != nil {
		newErr := fmt.Errorf("Failed to Change the Block Storage Volume Size : %v", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if !strings.EqualFold(returnMessage, "success") {
		newErr := fmt.Errorf("Failed to Change the Block Storage Volume Size!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	} else {
		cblogger.Info("Succeeded in Changing the Block Storage Volume Size.")
	}
	if len(resized) > 0 && resized[0] != nil && resized[0].BlockStorageSize != nil {
		cblogger.Infof("Changed size: [%d](GB)", *resized[0].BlockStorageSize/(1024*1024*1024))
	}

	// NCP rejects the next change of the disk ("The previous attempt is still in progress") until
	// the resize is done, so return only after that.
	if err := diskHandler.waitForDiskResize(diskIID); err != nil {
		newErr := fmt.Errorf("the disk size was changed, but %v", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	return true, nil
}

const (
	diskResizeWaitTimeout  = 10 * time.Minute
	diskResizeWaitInterval = 2 * time.Second
)

// waitForDiskResize waits until the disk is Available or Attached again after a size change.
func (diskHandler *NcpVpcDiskHandler) waitForDiskResize(diskIID irs.IID) error {
	deadline := time.Now().Add(diskResizeWaitTimeout)
	for {
		disk, err := diskHandler.getNcpDiskInfo(diskIID)
		if err != nil {
			return fmt.Errorf("failed to get the disk status: %v", err)
		}
		rawStatus := ncloud.StringValue(disk.BlockStorageInstanceStatusName)
		status := convertDiskStatus(rawStatus)
		if status == irs.DiskAvailable || status == irs.DiskAttached {
			return nil
		}
		if status == irs.DiskError {
			return fmt.Errorf("the disk status is %s", rawStatus)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the disk is still %s after %v", rawStatus, diskResizeWaitTimeout)
		}
		cblogger.Infof("waiting for the resize of disk %s to finish (status: %s)", diskIID.SystemId, rawStatus)
		time.Sleep(diskResizeWaitInterval)
	}
}

// isKvmBlockStorage reports whether the block storage is KVM (3rd generation) storage. XEN storage
// has no volume type (FB1, CB1, ...), so that is used when the hypervisor type is not reported.
func isKvmBlockStorage(disk *vserver.BlockStorageInstance) bool {
	if disk == nil {
		return false
	}
	if disk.HypervisorType != nil && disk.HypervisorType.Code != nil {
		return strings.EqualFold(*disk.HypervisorType.Code, "KVM")
	}
	return disk.BlockStorageVolumeType != nil && disk.BlockStorageVolumeType.Code != nil
}

func (diskHandler *NcpVpcDiskHandler) DeleteDisk(diskIID irs.IID) (bool, error) {
	cblogger.Info("NCP VPC Driver: called DeleteDisk()")
	InitLog()
	callLogInfo := GetCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, diskIID.SystemId, "DeleteDisk()") // HisCall logging

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	curStatus, err := diskHandler.GetDiskStatus(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Disk Status : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	if strings.EqualFold(string(curStatus), string(irs.DiskAttached)) {
		newErr := fmt.Errorf("The Block Storage is Attached to a VM. First Detach it before Deleting!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	delReq := vserver.DeleteBlockStorageInstancesRequest	{
		RegionCode: 				ncloud.String(diskHandler.RegionInfo.Region),
		BlockStorageInstanceNoList: []*string{ncloud.String(diskIID.SystemId),},
	}
	callLogStart := call.Start()
	result, err := diskHandler.VMClient.V2Api.DeleteBlockStorageInstances(&delReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Delete the Block Storage : %v", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if !strings.EqualFold(*result.ReturnMessage, "success") {
		newErr := fmt.Errorf("Failed to Delete the Block Storage!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	// NCP deletes the block storage asynchronously: wait until it is no longer listed.
	if err := diskHandler.waitForDiskDeleted(diskIID.SystemId); err != nil {
		newErr := fmt.Errorf("failed to wait for the Block Storage deletion: %w", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	cblogger.Info("Succeeded in Deleting the Block Storage.")

	return true, nil
}

// waitForDiskDeleted waits until the block storage is no longer listed.
// A block storage in 'error' stops the wait at once.
func (diskHandler *NcpVpcDiskHandler) waitForDiskDeleted(diskNo string) error {
	return ncpWaitUntil("the deletion of Block Storage "+diskNo, ncpDeleteWaitTimeout, ncpWaitInterval, func() (ncpWaitState, error) {
		result, err := diskHandler.VMClient.V2Api.GetBlockStorageInstanceList(&vserver.GetBlockStorageInstanceListRequest{
			RegionCode:                 ncloud.String(diskHandler.RegionInfo.Region),
			BlockStorageInstanceNoList: []*string{ncloud.String(diskNo)},
		})
		if err != nil {
			return ncpWaitState{}, err
		}
		for _, storage := range result.BlockStorageInstanceList {
			if storage != nil && ncloud.StringValue(storage.BlockStorageInstanceNo) == diskNo {
				status := ncloud.StringValue(storage.BlockStorageInstanceStatusName)
				return ncpWaitState{status: status, failed: strings.EqualFold(status, "error")}, nil
			}
		}
		return ncpWaitState{done: true}, nil
	})
}

func (diskHandler *NcpVpcDiskHandler) AttachDisk(diskIID irs.IID, vmIID irs.IID) (irs.DiskInfo, error) {
	cblogger.Info("NCP VPC Driver: called AttachDisk()")
	InitLog()
	callLogInfo := GetCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, diskIID.SystemId, "AttachDisk()") // HisCall logging

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	} else if strings.EqualFold(vmIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr	}
	
	curStatus, err := diskHandler.GetDiskStatus(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Disk Status : [%v] ", err)
		cblogger.Error(newErr.Error())
		return irs.DiskInfo{}, newErr
	} else if strings.EqualFold(string(curStatus), string(irs.DiskAttached)) {
		newErr := fmt.Errorf("Failed to Attach the Disk Volume. The Disk is already 'Attached'.")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	// The root disk may still be 'optimizing' right after StartVM (which no longer waits for it);
	// NCP rejects storage operations on the VM until it is attached.
	vmHandler := NcpVpcVMHandler{RegionInfo: diskHandler.RegionInfo, VMClient: diskHandler.VMClient}
	if _, waitErr := vmHandler.waitForDiskAttach(vmIID); waitErr != nil {
		newErr := fmt.Errorf("Failed to Wait for the Root Disk of the VM to be attached : [%v]", waitErr)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}

	attachReq := vserver.AttachBlockStorageInstanceRequest{
		RegionCode: 				ncloud.String(diskHandler.RegionInfo.Region),
		ServerInstanceNo: 			ncloud.String(vmIID.SystemId),
		BlockStorageInstanceNo: 	ncloud.String(diskIID.SystemId),
	}
	callLogStart := call.Start()
	result, err := diskHandler.VMClient.V2Api.AttachBlockStorageInstance(&attachReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Attach the Block Storage : %v", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if !strings.EqualFold(*result.ReturnMessage, "success") {
		newErr := fmt.Errorf("Failed to Attach the Block Storage!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	} else {
		cblogger.Info("Succeeded in Attaching the Block Storage.")
	}

	// Wait for Disk Attachment finished
	curStatus, waitErr := diskHandler.waitForDiskAttachment(diskIID)
	if waitErr != nil {
		newErr := fmt.Errorf("Failed to Wait for the Disk Attachment. [%v]", waitErr.Error())
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	cblogger.Infof("==> Disk Status : [%s]", string(curStatus))

	diskInfo, err := diskHandler.GetDisk(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Disk Info!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.DiskInfo{}, newErr
	}
	return diskInfo, nil
}

func (diskHandler *NcpVpcDiskHandler) DetachDisk(diskIID irs.IID, ownerVM irs.IID) (bool, error) {
	cblogger.Info("NCP VPC Driver: called DetachDisk()")
	InitLog()
	callLogInfo := GetCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, diskIID.SystemId, "DetachDisk()") // HisCall logging

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	curStatus, err := diskHandler.GetDiskStatus(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Disk Status : [%v] ", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	} else if !strings.EqualFold(string(curStatus), string(irs.DiskAttached)) {
		newErr := fmt.Errorf("Failed to Detach the Disk Volume. The Disk Status is Not 'Attached'.")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	isBasicBlockStorage, err := diskHandler.isBasicBlockStorage(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Disk Info. : [%v] ", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	} else if isBasicBlockStorage {
		newErr := fmt.Errorf("Failed to Detach the Disk Volume. The Disk is Basic(Bootable) Disk Volume and Attached'.")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	detachReq := vserver.DetachBlockStorageInstancesRequest{
		RegionCode: 				ncloud.String(diskHandler.RegionInfo.Region),
		BlockStorageInstanceNoList: []*string{ncloud.String(diskIID.SystemId),},
	}
	callLogStart := call.Start()
	result, err := diskHandler.VMClient.V2Api.DetachBlockStorageInstances(&detachReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Detach the Block Storage : %v", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if !strings.EqualFold(*result.ReturnMessage, "success") {
		newErr := fmt.Errorf("Failed to Detach the Block Storage!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	} else {
		cblogger.Info("Succeeded in Detaching the Block Storage.")
	}

	// Wait for Disk Detachment finished
	curStatus, waitErr := diskHandler.waitForDiskDetachment(diskIID)
	if waitErr != nil {
		newErr := fmt.Errorf("Failed to Wait to Get Disk Info. [%v]", waitErr.Error())
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}
	cblogger.Infof("==> Disk Status : [%s]", string(curStatus))

	return true, nil
}

func (diskHandler *NcpVpcDiskHandler) getNcpDiskInfo(diskIID irs.IID) (*vserver.BlockStorageInstance, error) {
	cblogger.Info("NCP VPC Cloud Driver: called GetNCPDiskInfo()")

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	storageReq := vserver.GetBlockStorageInstanceDetailRequest{
		RegionCode: 			ncloud.String(diskHandler.RegionInfo.Region),
		BlockStorageInstanceNo: ncloud.String(diskIID.SystemId),
	}
	result, err := diskHandler.VMClient.V2Api.GetBlockStorageInstanceDetail(&storageReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Block Storage Info : [%v]", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	if len(result.BlockStorageInstanceList) < 1 {
		// Return an error, not (nil, nil): every caller dereferences the result
		// (e.g. a disk deleted while its metadb row still exists).
		return nil, fmt.Errorf("Block Storage Instance [%s] Not Found", diskIID.SystemId)
	}
	return result.BlockStorageInstanceList[0], nil
}

// Waiting for up to 500 seconds during Disk creation until Disk info. can be get
func (diskHandler *NcpVpcDiskHandler) waitForDiskCreation(diskIID irs.IID) (irs.DiskStatus, error) {
	cblogger.Info("===> Since Disk info. cannot be retrieved immediately after Disk creation, it waits until running.")

	curRetryCnt := 0
	maxRetryCnt := 500
	for {
		curStatus, err := diskHandler.GetDiskStatus(diskIID)
		if err != nil {
			newErr := fmt.Errorf("Failed to Get the Disk Status : [%v] ", err)
			cblogger.Error(newErr.Error())
			return "Failed. ", newErr
		} else {
			cblogger.Infof("Succeeded in Getting the Disk Status : [%s]", string(curStatus))
		}

		cblogger.Infof("==> Disk Status : [%s]", string(curStatus))

		switch string(curStatus) {
		case "Creating", "Unknown": // right after creation NCP may report an initial status that is not mapped yet ('Unknown')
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
func (diskHandler *NcpVpcDiskHandler) waitForDiskAttachment(diskIID irs.IID) (irs.DiskStatus, error) {
	curRetryCnt := 0
	maxRetryCnt := 500
	for {
		curStatus, err := diskHandler.GetDiskStatus(diskIID)
		if err != nil {
			newErr := fmt.Errorf("Failed to Get the Disk Status : [%v] ", err)
			cblogger.Error(newErr.Error())
			return "Failed. ", newErr
		} else {
			cblogger.Infof("Succeeded in Getting the Disk Status : [%s]", curStatus)
		}

		cblogger.Infof("==> Disk Status : [%s]", string(curStatus))

		switch string(curStatus) {
		case string(irs.DiskCreating), string(irs.DiskAvailable), string(irs.DiskDeleting), string(irs.DiskError), "Unknown" :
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

// waitForDiskDetachment waits until the disk is no longer attached (or being attached/detached).
// A disk in 'Error' stops the wait at once; a few lookup errors in a row are tolerated.
func (diskHandler *NcpVpcDiskHandler) waitForDiskDetachment(diskIID irs.IID) (irs.DiskStatus, error) {
	var curStatus irs.DiskStatus
	err := ncpWaitUntil("the detachment of disk "+diskIID.SystemId, ncpDeleteWaitTimeout, ncpWaitInterval, func() (ncpWaitState, error) {
		status, err := diskHandler.GetDiskStatus(diskIID)
		if err != nil {
			return ncpWaitState{}, err
		}
		curStatus = status
		switch status {
		case irs.DiskCreating, irs.DiskAttached, irs.DiskDeleting, "Unknown":
			return ncpWaitState{status: string(status)}, nil
		case irs.DiskError:
			return ncpWaitState{status: string(status), failed: true}, nil
		default:
			return ncpWaitState{status: string(status), done: true}, nil
		}
	})
	if err != nil {
		cblogger.Error(err.Error())
		return "Failed. ", err
	}
	cblogger.Infof("===> ### The Disk 'Detachment' is finished, stopping the waiting.")
	return curStatus, nil
}

func (diskHandler *NcpVpcDiskHandler) GetDiskStatus(diskIID irs.IID) (irs.DiskStatus, error) {
	cblogger.Info("NCP VPC Cloud Driver: called GetDiskStatus()")

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		return irs.DiskError, newErr
	}

	ncpDiskInfo, err := diskHandler.getNcpDiskInfo(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Disk Info : [%v] ", err)
		cblogger.Error(newErr.Error())
		return irs.DiskError, newErr
	}
	cblogger.Infof("# Disk Status of NCP VPC : [%s]", *ncpDiskInfo.BlockStorageInstanceStatusName)
	return ncpDiskStatusOf(ncpDiskInfo), nil
}

func (diskHandler *NcpVpcDiskHandler) mappingDiskInfo(storage vserver.BlockStorageInstance) (irs.DiskInfo, error) {
	cblogger.Info("NCP VPC Driver: called mappingDiskInfo()")

	if strings.EqualFold(ncloud.StringValue(storage.BlockStorageInstanceNo), "") {
		newErr := fmt.Errorf("Invalid Block Storage Info!!")
		cblogger.Error(newErr.Error())
		return irs.DiskInfo{}, newErr
	}

	convertedTime, err := convertTimeFormat(ncloud.StringValue(storage.CreateDate))
	if err != nil {
		newErr := fmt.Errorf("Failed to Convert the Time Format!!")
		cblogger.Error(newErr.Error())
		return irs.DiskInfo{}, newErr
	}

	if storage.BlockStorageSize == nil {
		return irs.DiskInfo{}, fmt.Errorf("no size in the Block Storage info")
	}

	diskType := ncpDiskType(storage.BlockStorageVolumeType, storage.BlockStorageDiskDetailType)

	diskInfo := irs.DiskInfo{
		IId: irs.IID{
			NameId: 	ncloud.StringValue(storage.BlockStorageName),
			SystemId: 	ncloud.StringValue(storage.BlockStorageInstanceNo),
		},
		Zone:		 	ncloud.StringValue(storage.ZoneCode),
		DiskSize:    	strconv.FormatInt((*storage.BlockStorageSize)/(1024*1024*1024), 10),
		Status:		 	convertDiskStatus(ncloud.StringValue(storage.BlockStorageInstanceStatusName)), // Not BlockStorageInstanceStatus.Code
		CreatedTime: 	convertedTime,
		DiskType: 	 	diskType,
		KeyValueList:   irs.StructToKeyValueList(storage),
	}

	// While the size changes ('changingSpec'), the disk keeps its previous status and owner VM.
	diskInfo.Status = ncpDiskStatusOf(&storage)

	if diskInfo.Status == irs.DiskAttached && ncloud.StringValue(storage.ServerInstanceNo) != "" {
		vmHandler := NcpVpcVMHandler{
			RegionInfo:  	diskHandler.RegionInfo,
			VMClient:    	diskHandler.VMClient,
		}

		serverInstanceNo := ncloud.StringValue(storage.ServerInstanceNo)
		diskInfo.OwnerVM = irs.IID{NameId: serverInstanceNo, SystemId: serverInstanceNo}
		vmInfo, err := vmHandler.getNcpVMInfo(serverInstanceNo)
		if err != nil {
			// The VM can be gone while the disk is still reported attached (e.g. during VM deletion).
			// Keep the server ID instead of failing the whole GetDisk (and so ListDisk).
			cblogger.Infof("Failed to Get the VM [%s] of the attached Disk, so use its ID : [%v]", serverInstanceNo, err)
		} else if vmInfo != nil {
			diskInfo.OwnerVM.NameId = ncloud.StringValue(vmInfo.ServerName)
		}
	}

	return diskInfo, nil
}

// ncpDiskStatusChangingSpec is the raw NCP status of a disk whose size is being changed (operation CHNG).
const ncpDiskStatusChangingSpec = "changingSpec"

// ncpDiskStatusOf returns the status of a disk for its info. During a size change NCP reports
// 'changingSpec', which convertDiskStatus leaves Unknown so that waitForDiskResize keeps waiting;
// the disk info reports its previous status instead: Attached when it has a server, else Available.
func ncpDiskStatusOf(storage *vserver.BlockStorageInstance) irs.DiskStatus {
	if storage == nil {
		return "Unknown"
	}
	rawStatus := ncloud.StringValue(storage.BlockStorageInstanceStatusName)
	if strings.EqualFold(rawStatus, ncpDiskStatusChangingSpec) {
		if ncloud.StringValue(storage.ServerInstanceNo) != "" {
			return irs.DiskAttached
		}
		return irs.DiskAvailable
	}
	return convertDiskStatus(rawStatus)
}

func convertDiskStatus(diskStatus string) irs.DiskStatus {
	cblogger.Info("NCP VPC Cloud Driver: called convertDiskStatus()")
	
	var resultStatus irs.DiskStatus
	switch strings.ToLower(diskStatus) {
	case "creating":
		resultStatus = irs.DiskCreating
	case "detached":
		resultStatus = irs.DiskAvailable
	case "attached":
		resultStatus = irs.DiskAttached
	case "deleting":
		resultStatus = irs.DiskDeleting
	case "error":
		resultStatus = irs.DiskError
	// Transitional statuses are reported with the 5 standard statuses: a disk keeps its previous status
	// until the attach/detach is done (raw NCP values: 'attaching' / 'detaching' with operation ATTAC / DETAC).
	case "attaching":
		resultStatus = irs.DiskAvailable
	case "detaching":
		resultStatus = irs.DiskAttached
	default:
		resultStatus = "Unknown"
	}

	return resultStatus
}

func (diskHandler *NcpVpcDiskHandler) getNcpVMList() ([]*vserver.ServerInstance, error) {
	cblogger.Info("NCP VPC Cloud Driver: called getNcpVMList()")

	callLogInfo := GetCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, "getNcpVMList()", "getNcpVMList()")

	instanceReq := vserver.GetServerInstanceListRequest{
		RegionCode: 		&diskHandler.RegionInfo.Region,
	}
	callLogStart := call.Start()
	instanceResult, err := diskHandler.VMClient.V2Api.GetServerInstanceList(&instanceReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Find the VM Instance list from NCP VPC : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	if len(instanceResult.ServerInstanceList) < 1 {
		cblogger.Info("### VM Instance does Not Exist!!")
		return nil, nil
	} else {
		cblogger.Info("Succeeded in Getting VM Instance list from NCP VPC")
	}
	return instanceResult.ServerInstanceList, nil
}

func (diskHandler *NcpVpcDiskHandler) isBasicBlockStorage(diskIID irs.IID) (bool, error) {
	cblogger.Info("NCP VPC Cloud Driver: called isBasicBlockStorage()")

	if strings.EqualFold(diskIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Disk SystemId!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	ncpDiskInfo, err := diskHandler.getNcpDiskInfo(diskIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the Disk Info : [%v] ", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	if ncpDiskInfo.BlockStorageType == nil {
		return false, fmt.Errorf("the disk %s has no block storage type", diskIID.SystemId)
	}
	if strings.EqualFold(ncloud.StringValue(ncpDiskInfo.BlockStorageType.Code), "BASIC") { // Ex) Basic, SVRBS, ...
		return true, nil
	}
	cblogger.Infof("# BlockStorageType : [%s]", ncloud.StringValue(ncpDiskInfo.BlockStorageType.CodeName)) // Ex) Basic BS, Server BS, ...
	return false, nil
}

func (diskHandler *NcpVpcDiskHandler) ListIID() ([]*irs.IID, error) {
	cblogger.Info("NCP VPC Driver: called diskHandler ListIID()")
	InitLog()
	callLogInfo := GetCallLogScheme(diskHandler.RegionInfo.Region, call.DISK, "ListIID()", "ListIID()")

	storageReq := vserver.GetBlockStorageInstanceListRequest{
		RegionCode: ncloud.String(diskHandler.RegionInfo.Region),   // $$$ Caution!!
	}

	callLogStart := call.Start()
	result, err := diskHandler.VMClient.V2Api.GetBlockStorageInstanceList(&storageReq)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Block Storage List : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}
	LoggingInfo(callLogInfo, callLogStart)

	var iidList []*irs.IID
	if len(result.BlockStorageInstanceList) < 1 {
		cblogger.Debug("### BlockStorageInstance does Not Exist!!")
		return nil, nil
	} else {
		for _, storage := range result.BlockStorageInstanceList {
			var iid irs.IID
			iid.NameId = ncloud.StringValue(storage.BlockStorageName)
			iid.SystemId = ncloud.StringValue(storage.BlockStorageInstanceNo)
	
			iidList = append(iidList, &iid)
		}
	}
	return iidList, nil
}

// NCP KVM block storage volume types (NCP server spec): FB1/FB2 (Fixed Block Storage) are HDD and
// CB1/CB2 (Common Block Storage) are SSD. FB1/FB2 cannot be a boot disk.
// The Spider types HDD and SSD are still accepted as aliases of FB1 and CB1.
const (
	ncpHddVolumeType = "FB1"
	ncpSsdVolumeType = "CB1"
)

var (
	ncpDataVolumeTypes = []string{"FB1", "FB2", "CB1", "CB2"}
	ncpRootVolumeTypes = []string{"CB1", "CB2"}
)

// ncpKvmVolumeType maps the requested disk type to the NCP KVM volume type. A data disk defaults
// to FB1 and a root disk to CB1; HDD and SSD map to FB1 and CB1. Any other type is an error.
func ncpKvmVolumeType(diskType string, rootDisk bool) (string, error) {
	reqType := strings.ToUpper(strings.TrimSpace(diskType))
	switch reqType {
	case "", "DEFAULT":
		if rootDisk {
			return KVMRootDiskType, nil
		}
		return ncpHddVolumeType, nil
	case "SSD":
		return ncpSsdVolumeType, nil
	case "HDD":
		reqType = ncpHddVolumeType
	}

	allowed, diskKind, aliases := ncpDataVolumeTypes, "disk", "HDD and SSD are accepted as FB1 and CB1"
	if rootDisk {
		allowed, diskKind, aliases = ncpRootVolumeTypes, "root disk", "SSD is accepted as CB1"
	}
	for _, t := range allowed {
		if reqType == t {
			return t, nil
		}
	}
	return "", fmt.Errorf("invalid NCP %s type [%s]: use one of %s (%s)", diskKind, diskType, strings.Join(allowed, ", "), aliases)
}

// myImageRootVolumeType returns the root volume type to request for a VM created from a MyImage.
// It is nil when no type is requested, so that the root disk keeps the volume type stored in the
// MyImage. A requested type is checked like a public image root type; whether NCP accepts it for
// the MyImage (for example CB1 on a MyImage taken from a CB2 VM) is left to NCP.
func myImageRootVolumeType(diskType string) (*string, error) {
	if t := strings.TrimSpace(diskType); t == "" || strings.EqualFold(t, "default") {
		return nil, nil
	}
	volumeType, err := ncpKvmVolumeType(diskType, true)
	if err != nil {
		return nil, err
	}
	return &volumeType, nil
}

// ncpDiskType returns the disk type to report: the NCP volume type (e.g. FB1, CB2) when the storage
// has one, otherwise its disk detail type (HDD or SSD).
func ncpDiskType(volumeType *vserver.CommonCode, detailType *vserver.CommonCode) string {
	if volumeType != nil {
		if code := strings.ToUpper(ncloud.StringValue(volumeType.Code)); code != "" {
			return code
		}
	}
	if detailType != nil {
		return strings.ToUpper(ncloud.StringValue(detailType.Code))
	}
	return ""
}

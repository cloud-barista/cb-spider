package resources

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	compute "google.golang.org/api/compute/v1"
)

type GCPDiskHandler struct {
	Region     idrv.RegionInfo
	Ctx        context.Context
	Client     *compute.Service
	Credential idrv.CredentialInfo
}

const (
	GCPDiskCreating string = "CREATING"
	GCPDiskReady    string = "READY"
	GCPDiskFailed   string = "FAILED"
	GCPDiskDeleting string = "DELETING"

	DefaultDiskType string = "pd-standard"
)

// CreateDisk creates a disk
func (DiskHandler *GCPDiskHandler) CreateDisk(diskReqInfo irs.DiskInfo) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskReqInfo.IId.NameId, "CreateDisk()")
	start := call.Start()

	projectID := DiskHandler.Credential.ProjectID
	region := DiskHandler.Region.Region
	zone := DiskHandler.Region.Zone
	diskName := diskReqInfo.IId.NameId

	if diskReqInfo.Zone != "" { // #1067 use the disk's zone if given
		cblogger.Info("SetDisk zone before ", DiskHandler.Region)
		zone = diskReqInfo.Zone
		DiskHandler.Region.Zone = zone // Region stays the same; only the zone is replaced
		cblogger.Info("SetDisk zone after ", DiskHandler.Region)
	}

	labels := make(map[string]string)

	for _, t := range diskReqInfo.TagList {
		labels[t.Key] = t.Value
	}
	disk := &compute.Disk{
		Name:   diskName,
		Labels: labels,
	}

	if diskReqInfo.DiskType != "" && diskReqInfo.DiskType != "default" {
		disk.Type = "projects/" + projectID + "/zones/" + zone + "/diskTypes/" + diskReqInfo.DiskType
	} else {
		diskReqInfo.DiskType = DefaultDiskType
	}

	if diskReqInfo.DiskSize != "" && diskReqInfo.DiskSize != "default" {
		diskSize, err := strconv.ParseInt(diskReqInfo.DiskSize, 10, 64)
		if err != nil {
			cblogger.Error(err)
			return irs.DiskInfo{}, err
		}

		//disk size validation check
		validateDiskSizeErr := validateDiskSize(diskReqInfo)
		if validateDiskSizeErr != nil {
			cblogger.Error(validateDiskSizeErr)
			return irs.DiskInfo{}, validateDiskSizeErr
		}

		disk.SizeGb = diskSize
	}

	op, err := DiskHandler.Client.Disks.Insert(projectID, zone, disk).Do()
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// Wait for the disk creation
	// use the wait result: it used to be ignored, so a timeout or a failed operation was reported as success
	if waitErr := WaitOperationComplete(DiskHandler.Client, projectID, region, zone, op.Name, 3); waitErr != nil {
		cblogger.Error(waitErr)
		return irs.DiskInfo{}, waitErr
	}
	cblogger.Info("GetDisk zone ", DiskHandler.Region)
	diskInfo, errDiskInfo := DiskHandler.GetDisk(irs.IID{NameId: diskName, SystemId: diskName})
	if errDiskInfo != nil {
		cblogger.Error(errDiskInfo)
		return irs.DiskInfo{}, errDiskInfo
	}

	return diskInfo, nil
}

func (DiskHandler *GCPDiskHandler) ListDisk() ([]*irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, "Disk", "ListDisk()")
	start := call.Start()

	diskInfoList := []*irs.DiskInfo{}

	projectID := DiskHandler.Credential.ProjectID
	regionID := DiskHandler.Region.Region

	cblogger.Debug("get ZoneInfo by region ")
	//GetRegionZone(regionName string) (irs.RegionZoneInfo, error)
	// #1067 look up disks within the region instead of the connection's zone
	regionZoneHandler := GCPRegionZoneHandler{
		Client:     DiskHandler.Client,
		Credential: DiskHandler.Credential,
		Region:     DiskHandler.Region,
		Ctx:        DiskHandler.Ctx,
	}
	regionZoneInfo, err := regionZoneHandler.GetRegionZone(regionID)
	if err != nil {
		cblogger.Error("failed to get ZoneInfo by region ", err)
		// failed to get ZoneInfo by region
		cblogger.Error(err)
		return nil, err
	} else {
		cblogger.Debug("get region zone Info ", regionZoneInfo)
		for _, zoneItem := range regionZoneInfo.ZoneList {
			// get Disks by Zone
			hiscallInfo.ElapsedTime = call.Elapsed(start)
			err := DiskHandler.Client.Disks.List(projectID, zoneItem.Name).Pages(DiskHandler.Ctx, func(diskList *compute.DiskList) error {
				for _, disk := range diskList.Items {
					diskInfo, err := convertDiskInfo(disk)
					if err != nil {
						cblogger.Error(err)
						return err
					}
					diskInfoList = append(diskInfoList, &diskInfo)
				}
				return nil
			})
			if err != nil {
				cblogger.Error(err)
				LoggingError(hiscallInfo, err)
				return nil, err
			}
			calllogger.Info(call.String(hiscallInfo))
		}

	}

	return diskInfoList, nil
}

func (DiskHandler *GCPDiskHandler) GetDisk(diskIID irs.IID) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "GetDisk()")
	start := call.Start()
	cblogger.Info("GetDisk zone ", DiskHandler.Region)
	diskResp, err := GetDiskInfo(DiskHandler.Client, DiskHandler.Credential, DiskHandler.Region, diskIID.SystemId)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	diskInfo, errDiskInfo := convertDiskInfo(diskResp)
	if errDiskInfo != nil {
		cblogger.Error(errDiskInfo)
		return irs.DiskInfo{}, errDiskInfo
	}

	return diskInfo, nil
}

func (DiskHandler *GCPDiskHandler) ChangeDiskSize(diskIID irs.IID, size string) (bool, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "ChangeDiskSize()")
	start := call.Start()

	projectID := DiskHandler.Credential.ProjectID
	region := DiskHandler.Region.Region
	zone := DiskHandler.Region.Zone
	disk := diskIID.SystemId

	diskInfo, err := DiskHandler.GetDisk(diskIID)
	if err != nil {
		return false, err
	}

	err = validateChangeDiskSize(diskInfo, size)
	if err != nil {
		return false, err
	}

	newSize, err := strconv.ParseInt(size, 10, 64)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	diskSize := &compute.DisksResizeRequest{
		SizeGb: newSize,
	}

	op, err := DiskHandler.Client.Disks.Resize(projectID, zone, disk, diskSize).Do()
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(op)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// use the wait result: it used to be ignored, so a timeout or a failed operation was reported as success
	if waitErr := WaitOperationComplete(DiskHandler.Client, projectID, region, zone, op.Name, 3); waitErr != nil {
		cblogger.Error(waitErr)
		return false, waitErr
	}

	return true, nil
}

func (DiskHandler *GCPDiskHandler) DeleteDisk(diskIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "DeleteDisk()")
	start := call.Start()

	projectID := DiskHandler.Credential.ProjectID
	region := DiskHandler.Region.Region
	zone := DiskHandler.Region.Zone
	targetZone := DiskHandler.Region.TargetZone
	disk := diskIID.SystemId

	// use targetZone if the target zone differs
	if targetZone != "" {
		zone = targetZone
	}

	op, err := DiskHandler.Client.Disks.Delete(projectID, zone, disk).Do()
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(op)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// use the wait result: it used to be ignored, so a timeout or a failed operation was reported as success
	if waitErr := WaitOperationComplete(DiskHandler.Client, projectID, region, zone, op.Name, 3); waitErr != nil {
		cblogger.Error(waitErr)
		return false, waitErr
	}

	return true, nil
}

func (DiskHandler *GCPDiskHandler) AttachDisk(diskIID irs.IID, ownerVM irs.IID) (irs.DiskInfo, error) {
	// Check that the disk and the VM are in the same zone
	attachDiskInfo, err := DiskHandler.GetDisk(diskIID)
	if err != nil {
		cblogger.Error(err)
		return irs.DiskInfo{}, err
	}

	// check disk status : "available" state only
	if attachDiskInfo.Status != irs.DiskStatus("Available") {
		return irs.DiskInfo{}, errors.New(string("The disk must be in the Available state : " + attachDiskInfo.Status))
	}

	vmHandler := GCPVMHandler{
		Client:     DiskHandler.Client,
		Region:     DiskHandler.Region,
		Ctx:        DiskHandler.Ctx,
		Credential: DiskHandler.Credential,
	}
	vmInfo, err := vmHandler.GetVmById(ownerVM)
	if err != nil {
		cblogger.Error(err.Error())
		return irs.DiskInfo{}, err
	}

	if vmInfo.Region.Zone != attachDiskInfo.Zone {
		cblogger.Error("The disk and the VM must be in the same zone."+vmInfo.Region.Zone, attachDiskInfo.Zone)
		return irs.DiskInfo{}, errors.New(string("The disk and the VM must be in the same zone."))
	}

	// Re-query the VM status; return an error if the VM is not in a state that allows attach
	// valid check end

	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "AttachDisk()")
	start := call.Start()

	projectID := DiskHandler.Credential.ProjectID
	region := DiskHandler.Region.Region
	zone := vmInfo.Region.Zone // Use the VM's zone
	instance := ownerVM.SystemId

	attachedDisk := &compute.AttachedDisk{
		Source: "/projects/" + projectID + "/zones/" + zone + "/disks/" + diskIID.SystemId,
	}

	op, err := DiskHandler.Client.Instances.AttachDisk(projectID, zone, instance, attachedDisk).Do()
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(op)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// use the wait result: it used to be ignored, so a timeout or a failed operation was reported as success
	if waitErr := WaitOperationComplete(DiskHandler.Client, projectID, region, zone, op.Name, 3); waitErr != nil {
		cblogger.Error(waitErr)
		return irs.DiskInfo{}, waitErr
	}

	// Return the disk info once the attach is done
	diskInfo, errDiskInfo := DiskHandler.GetDisk(diskIID)
	if errDiskInfo != nil {
		cblogger.Error(errDiskInfo)
		return irs.DiskInfo{}, errDiskInfo
	}

	return diskInfo, nil
}

func (DiskHandler *GCPDiskHandler) DetachDisk(diskIID irs.IID, ownerVM irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "DetachDisk()")
	start := call.Start()

	projectID := DiskHandler.Credential.ProjectID
	region := DiskHandler.Region.Region
	zone := DiskHandler.Region.Zone
	instance := ownerVM.SystemId
	deviceName := ""

	ownerVMInfo, err := DiskHandler.Client.Instances.Get(projectID, zone, instance).Do()
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	isExist := false
	for _, diskInfo := range ownerVMInfo.Disks {
		arrDiskName := strings.Split(diskInfo.Source, "/")
		diskName := arrDiskName[len(arrDiskName)-1]
		if strings.EqualFold(diskName, diskIID.SystemId) {
			deviceName = diskInfo.DeviceName
			isExist = true
			break
		}
	}

	if !isExist {
		return false, errors.New("Disk does not exist!")
	}

	op, err := DiskHandler.Client.Instances.DetachDisk(projectID, zone, instance, deviceName).Do()
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(op)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// use the wait result: it used to be ignored, so a timeout or a failed operation was reported as success
	if waitErr := WaitOperationComplete(DiskHandler.Client, projectID, region, zone, op.Name, 3); waitErr != nil {
		cblogger.Error(waitErr)
		return false, waitErr
	}

	return true, nil
}

func validateDiskSize(diskInfo irs.DiskInfo) error {
	if _, err := strconv.ParseInt(diskInfo.DiskSize, 10, 64); err != nil {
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

func convertGCPStatusToDiskStatus(status string, users []string) (irs.DiskStatus, error) {
	var returnStatus irs.DiskStatus

	if status == GCPDiskCreating {
		returnStatus = irs.DiskCreating
	} else if status == GCPDiskDeleting {
		returnStatus = irs.DiskDeleting
	} else if status == GCPDiskFailed {
		returnStatus = irs.DiskError
	} else if status == GCPDiskReady {
		if len(users) > 0 {
			returnStatus = irs.DiskAttached
		} else {
			returnStatus = irs.DiskAvailable
		}
	}

	return returnStatus, nil

}

func convertDiskInfo(diskResp *compute.Disk) (irs.DiskInfo, error) {
	diskInfo := irs.DiskInfo{}

	diskInfo.IId = irs.IID{NameId: diskResp.Name, SystemId: diskResp.Name}
	diskInfo.DiskSize = strconv.FormatInt(diskResp.SizeGb, 10)
	diskInfo.CreatedTime, _ = time.Parse(time.RFC3339, diskResp.CreationTimestamp)
	index := strings.Index(diskResp.Zone, "zones/")
	if index != -1 {
		diskInfo.Zone = diskResp.Zone[index+len("zones/"):]
	} else {
		diskInfo.Zone = diskResp.Zone
	}

	// Users : the users of the disk (attached instances)
	if len(diskResp.Users) > 0 {
		arrUsers := strings.Split(diskResp.Users[0], "/")
		ownerVM := arrUsers[len(arrUsers)-1]
		diskInfo.OwnerVM = irs.IID{NameId: ownerVM, SystemId: ownerVM}
	}

	arrDiskType := strings.Split(diskResp.Type, "/")
	diskInfo.DiskType = arrDiskType[len(arrDiskType)-1]

	diskStatus, errStatus := convertGCPStatusToDiskStatus(diskResp.Status, diskResp.Users)
	if errStatus != nil {
		return irs.DiskInfo{}, errStatus
	}

	diskInfo.Status = diskStatus

	tags := make([]irs.KeyValue, 0)
	if diskResp.Labels != nil {
		for k, v := range diskResp.Labels {
			tags = append(tags, irs.KeyValue{Key: k, Value: v})
		}
	}
	diskInfo.TagList = tags

	diskInfo.KeyValueList = irs.StructToKeyValueList(diskResp)

	return diskInfo, nil
}

func (DiskHandler *GCPDiskHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, string(call.DISK), "ListIID()")
	start := call.Start()

	projectID := DiskHandler.Credential.ProjectID
	regionID := DiskHandler.Region.Region

	regionZoneHandler := GCPRegionZoneHandler{
		Client:     DiskHandler.Client,
		Credential: DiskHandler.Credential,
		Region:     DiskHandler.Region,
		Ctx:        DiskHandler.Ctx,
	}

	regionZoneInfo, err := regionZoneHandler.GetRegionZone(regionID)

	if err != nil {
		cblogger.Error("failed to get ZoneInfo by region ", err)
		cblogger.Error(err)
		return nil, err
	}
	var iidList []*irs.IID

	for _, zoneItem := range regionZoneInfo.ZoneList {
		err := DiskHandler.Client.Disks.List(projectID, zoneItem.Name).Pages(DiskHandler.Ctx, func(diskList *compute.DiskList) error {
			for _, disk := range diskList.Items {
				iid := irs.IID{NameId: disk.Name, SystemId: disk.Name}
				iidList = append(iidList, &iid)
			}
			return nil
		})

		if err != nil {
			cblogger.Error(err)
			LoggingError(hiscallInfo, err)
			return nil, err
		}
	}

	calllogger.Info(call.String(hiscallInfo))
	hiscallInfo.ElapsedTime = call.Elapsed(start)

	return iidList, nil
}

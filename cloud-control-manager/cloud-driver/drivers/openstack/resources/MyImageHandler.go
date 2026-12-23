package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/gophercloud/gophercloud/v2"
	volumes2snapshots "github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v2/snapshots"
	volumes2 "github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v2/volumes"
	volumes3snapshots "github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/snapshots"
	volumes3 "github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	images "github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
)

type OpenStackMyImageHandler struct {
	CredentialInfo idrv.CredentialInfo
	Region         idrv.RegionInfo
	Ctx            context.Context
	ComputeClient  *gophercloud.ServiceClient
	ImageClient    *gophercloud.ServiceClient
	VolumeClient   *gophercloud.ServiceClient
}

func (myImageHandler *OpenStackMyImageHandler) SnapshotVM(snapshotReqInfo irs.MyImageInfo) (irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.CredentialInfo.IdentityEndpoint, "MyImage", "MyImage", "SnapshotVM()")
	start := call.Start()

	image, err := myImageHandler.snapshot(snapshotReqInfo)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to SnapshotVM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.MyImageInfo{}, getErr
	}
	info, err := setterMyImageInfo(image, myImageHandler.ComputeClient)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to SnapshotVM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.MyImageInfo{}, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

func (myImageHandler *OpenStackMyImageHandler) ListMyImage() ([]*irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.CredentialInfo.IdentityEndpoint, "MyImage", "MyImage", "ListMyImage()")
	start := call.Start()
	list, err := getRawSnapshotList(myImageHandler.ImageClient)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List MyImage. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}

	infolist := make([]*irs.MyImageInfo, len(list))
	for i, image := range list {
		info, err := setterMyImageInfo(image, myImageHandler.ComputeClient)
		if err != nil {
			if err != nil {
				getErr := errors.New(fmt.Sprintf("Failed to List MyImage. err = %s", err))
				cblogger.Error(getErr.Error())
				LoggingError(hiscallInfo, getErr)
				return nil, getErr
			}
		}
		infolist[i] = &info
	}
	LoggingInfo(hiscallInfo, start)
	return infolist, nil
}
func (myImageHandler *OpenStackMyImageHandler) GetMyImage(myImageIID irs.IID) (irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.CredentialInfo.IdentityEndpoint, "MyImage", myImageIID.NameId, "GetMyImage()")
	start := call.Start()
	image, err := getRawSnapshot(myImageIID, myImageHandler.ImageClient)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get MyImage. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.MyImageInfo{}, getErr
	}
	info, err := setterMyImageInfo(image, myImageHandler.ComputeClient)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get MyImage. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.MyImageInfo{}, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}

func (myImageHandler *OpenStackMyImageHandler) DeleteMyImage(myImageIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.CredentialInfo.IdentityEndpoint, "MyImage", myImageIID.NameId, "GetMyImage()")
	start := call.Start()
	_, err := deleteSnapshot(myImageIID, myImageHandler.ImageClient, myImageHandler.ComputeClient, myImageHandler.VolumeClient)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get MyImage. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return false, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return true, nil
}

type BlockDeviceMapping struct {
	SnapshotId string `json:"snapshot_id"`
	VolumeSize int    `json:"volume_size"`
	SourceType string `json:"source_type"`
	DeviceName string `json:"device_name"`
}

type ImageMetaData struct {
	BaseImageRef          string               `json:"base_image_ref"`
	RootDeviceName        string               `json:"root_device_name"`
	ImageType             string               `json:"image_type"`
	ImageLocation         string               `json:"image_location"`
	InstanceUuid          string               `json:"instance_uuid"`
	BlockDeviceMapping    []BlockDeviceMapping `json:"-"`
	BlockDeviceMappingRaw json.RawMessage      `json:"block_device_mapping"`
	DeviceType            string               `json:"device_type"`
	DestinationType       string               `json:"destination_type"`
	DeleteOnTermination   bool                 `json:"delete_on_termination"`
	SourceVMID            string               `json:"source_vm_id"`   // spider Tag
	SourceVMName          string               `json:"source_vm_name"` // spider Tag
	DataVolumesString     string               `json:"data_volumes_raw"`
}

func convertImageMetaData(image images.Image) (ImageMetaData, error) {
	if image.Properties != nil {
		var meta ImageMetaData
		bytes, err := json.Marshal(image.Properties)
		if err != nil {
			return ImageMetaData{}, errors.New(fmt.Sprintf("Failed convert Metadata err = %s", err.Error()))
		}
		err = json.Unmarshal(bytes, &meta)
		if err != nil {
			return ImageMetaData{}, errors.New(fmt.Sprintf("Failed convert Metadata err = %s", err.Error()))
		}

		// block_device_mapping can be either a JSON array or a JSON string containing an array
		if len(meta.BlockDeviceMappingRaw) > 0 {
			var bdm []BlockDeviceMapping
			if err := json.Unmarshal(meta.BlockDeviceMappingRaw, &bdm); err != nil {
				// Try unwrapping as a JSON string first
				var bdmStr string
				if err2 := json.Unmarshal(meta.BlockDeviceMappingRaw, &bdmStr); err2 == nil && bdmStr != "" {
					if err3 := json.Unmarshal([]byte(bdmStr), &bdm); err3 != nil {
						cblogger.Infof("Failed to parse block_device_mapping string: %s", err3.Error())
					}
				}
			}
			meta.BlockDeviceMapping = bdm
		}

		return meta, nil
	}
	return ImageMetaData{}, nil
}

func CheckSnapshot(image images.Image) (bool, error) {
	metadata, err := convertImageMetaData(image)
	if err != nil {
		// One image with an unexpected property value must not fail the image lists:
		// decide from the image_type property alone.
		cblogger.Infof("failed to decode the properties of image %s, checking image_type only: %s", image.ID, err.Error())
		imageType, _ := image.Properties["image_type"].(string)
		return imageType == "snapshot", nil
	}
	if metadata.ImageType == "snapshot" {
		return true, nil
	}
	if metadata.BlockDeviceMapping != nil {
		for _, blockDeviceMapping := range metadata.BlockDeviceMapping {
			if blockDeviceMapping.SourceType == "snapshot" {
				return true, nil
			}
		}
	}
	return false, nil
}

func getRawSnapshotList(imageClient *gophercloud.ServiceClient) ([]images.Image, error) {
	pager, err := images.List(imageClient, images.ListOpts{}).AllPages(context.TODO())
	if err != nil {
		return nil, err
	}
	list, err := images.ExtractImages(pager)
	if err != nil {
		return nil, err
	}
	var imageList []images.Image

	for _, image := range list {
		snapshotFlag, err := CheckSnapshot(image)
		if err != nil {
			return nil, err
		}
		if snapshotFlag {
			imageList = append(imageList, image)
		}
	}
	if imageList == nil {
		emptyList := make([]images.Image, 0)
		return emptyList, nil
	}
	return imageList, err
}

func getRawSnapshot(snapshotIID irs.IID, imageClient *gophercloud.ServiceClient) (images.Image, error) {
	if snapshotIID.NameId == "" && snapshotIID.SystemId == "" {
		return images.Image{}, errors.New("invalid IID")
	}
	if snapshotIID.SystemId != "" {
		image, err := images.Get(context.TODO(), imageClient, snapshotIID.SystemId).Extract()
		if err != nil {
			return images.Image{}, err
		}
		snapshotFlag, err := CheckSnapshot(*image)
		if !snapshotFlag {
			if err != nil {
				return images.Image{}, errors.New("not found MyImage")
			}
		}
		return *image, nil
	}
	imageList, err := getRawSnapshotList(imageClient)
	if err != nil {
		return images.Image{}, err
	}
	for _, image := range imageList {
		if image.Name == snapshotIID.NameId {
			return image, nil
		}
	}
	return images.Image{}, errors.New("not found MyImage")
}

func setterMyImageInfo(image images.Image, computeClient *gophercloud.ServiceClient) (irs.MyImageInfo, error) {
	snapshotFlag, err := CheckSnapshot(image)
	if err != nil {
		return irs.MyImageInfo{}, err
	}
	if !snapshotFlag {
		return irs.MyImageInfo{}, errors.New("not snapshot MyImage")
	}
	info := irs.MyImageInfo{
		IId: irs.IID{
			NameId:   image.Name,
			SystemId: image.ID,
		},
		Status: irs.MyImageUnavailable,
	}
	if strings.ToLower(string(image.Status)) == "active" {
		info.Status = irs.MyImageAvailable
	}
	meta, err := convertImageMetaData(image)
	if err == nil {
		if meta.SourceVMID == "" || meta.SourceVMName == "" {
			vmId := meta.InstanceUuid
			if meta.InstanceUuid != "" {
				vm, err := servers.Get(context.TODO(), computeClient, vmId).Extract()
				if err == nil {
					info.SourceVM = irs.IID{NameId: vm.Name, SystemId: vm.ID}
				}
			}
		} else {
			info.SourceVM = irs.IID{NameId: meta.SourceVMName, SystemId: meta.SourceVMID}
		}
	}
	info.CreatedTime = image.CreatedAt

	info.KeyValueList = irs.StructToKeyValueList(image)

	return info, nil
}

type DataDiskInfo struct {
	Volume       volumes3.Volume
	AttachDevice string
}

func deleteSnapshot(snapshotIID irs.IID, imageClient *gophercloud.ServiceClient, computeClient *gophercloud.ServiceClient, volumeClient *gophercloud.ServiceClient) (bool, error) {
	snapshot, err := getRawSnapshot(snapshotIID, imageClient)
	if err != nil {
		return false, err
	}
	snapshotmeta, err := convertImageMetaData(snapshot)
	if err != nil {
		return false, err
	}

	// source volumes of the volume snapshots, recorded before the snapshots are deleted
	var sourceVolumeIDs []string
	if len(snapshotmeta.BlockDeviceMapping) > 0 {
		if volumeClient == nil {
			return false, errors.New("the image has Metadata about the volume. However, this Openstack does not have a Cinder module installed. Please check the cinder module installation")
		}
		var delErrs []string
		var deletedSnapshotIDs []string
		for _, volumeSnapshot := range snapshotmeta.BlockDeviceMapping {
			if volumeSnapshot.SnapshotId == "" {
				continue
			}
			if volumeID, getErr := getVolumeSnapshotSourceVolumeID(volumeClient, volumeSnapshot.SnapshotId); getErr == nil && volumeID != "" {
				sourceVolumeIDs = append(sourceVolumeIDs, volumeID)
			}
			if delErr := deleteVolumeSnapshot(volumeClient, volumeSnapshot.SnapshotId); delErr != nil {
				if !isNotFoundError(delErr) {
					delErrs = append(delErrs, fmt.Sprintf("volume snapshot %s: %v", volumeSnapshot.SnapshotId, delErr))
				}
				continue
			}
			deletedSnapshotIDs = append(deletedSnapshotIDs, volumeSnapshot.SnapshotId)
		}
		// Cinder deletes snapshots asynchronously: wait until each one is really gone.
		for _, snapshotID := range deletedSnapshotIDs {
			if waitErr := waitForVolumeSnapshotDeleted(volumeClient, snapshotID); waitErr != nil {
				delErrs = append(delErrs, waitErr.Error())
			}
		}
		if len(delErrs) > 0 {
			return false, fmt.Errorf("failed to delete the volume snapshot(s) of MyImage '%s': %s", snapshot.Name, strings.Join(delErrs, "; "))
		}
	}
	err = images.Delete(context.TODO(), imageClient, snapshot.ID).ExtractErr()
	if err != nil {
		return false, err
	}

	// A volume-backed VM's boot volume cannot be deleted by Nova while a volume snapshot
	// (taken for a MyImage) depends on it, so deleting the VM before the MyImage leaves the
	// boot volume behind. Now that the snapshots are gone, clean up such leftover volumes.
	// This is best-effort: a failure is logged and does not fail the MyImage deletion.
	for _, volumeID := range sourceVolumeIDs {
		cleanupLeftoverSourceVolume(volumeClient, computeClient, volumeID, snapshotmeta)
	}
	return true, nil
}

// isNotFoundError reports whether err is an HTTP 404 from OpenStack.
func isNotFoundError(err error) bool {
	return gophercloud.ResponseCodeIs(err, http.StatusNotFound)
}

func getVolumeSnapshotSourceVolumeID(volumeClient *gophercloud.ServiceClient, snapshotID string) (string, error) {
	if volumeClient.Type == VolumeV2 {
		snap, err := volumes2snapshots.Get(context.TODO(), volumeClient, snapshotID).Extract()
		if err != nil {
			return "", err
		}
		return snap.VolumeID, nil
	}
	snap, err := volumes3snapshots.Get(context.TODO(), volumeClient, snapshotID).Extract()
	if err != nil {
		return "", err
	}
	return snap.VolumeID, nil
}

func deleteVolumeSnapshot(volumeClient *gophercloud.ServiceClient, snapshotID string) error {
	if volumeClient.Type == VolumeV2 {
		return volumes2snapshots.Delete(context.TODO(), volumeClient, snapshotID).ExtractErr()
	}
	return volumes3snapshots.Delete(context.TODO(), volumeClient, snapshotID).ExtractErr()
}

// Timeout and interval of the volume snapshot delete wait.
const (
	volumeSnapshotDeleteTimeout  = 5 * time.Minute
	volumeSnapshotDeleteInterval = 3 * time.Second
)

// waitForVolumeSnapshotDeleted waits until the Cinder volume snapshot is gone (404). It stops at
// once on status error_deleting or error, and tolerates other lookup errors up to 3 in a row.
func waitForVolumeSnapshotDeleted(volumeClient *gophercloud.ServiceClient, snapshotID string) error {
	err := pollUntil(volumeSnapshotDeleteTimeout, volumeSnapshotDeleteInterval, 3, func() (bool, error) {
		var status string
		var err error
		if volumeClient.Type == VolumeV2 {
			var snap *volumes2snapshots.Snapshot
			if snap, err = volumes2snapshots.Get(context.TODO(), volumeClient, snapshotID).Extract(); err == nil {
				status = snap.Status
			}
		} else {
			var snap *volumes3snapshots.Snapshot
			if snap, err = volumes3snapshots.Get(context.TODO(), volumeClient, snapshotID).Extract(); err == nil {
				status = snap.Status
			}
		}
		if err != nil {
			if isNotFoundError(err) {
				return true, nil
			}
			return false, err
		}
		switch strings.ToLower(status) {
		case "error_deleting", "error":
			return false, stopPolling(fmt.Errorf("volume snapshot status is %s", status))
		}
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("failed to wait for volume snapshot %s to be deleted: %w", snapshotID, err)
	}
	return nil
}

// countVolumeSnapshots returns the number of snapshots that still exist for the volume.
func countVolumeSnapshots(volumeClient *gophercloud.ServiceClient, volumeID string) (int, error) {
	if volumeClient.Type == VolumeV2 {
		pages, err := volumes2snapshots.List(volumeClient, volumes2snapshots.ListOpts{VolumeID: volumeID}).AllPages(context.TODO())
		if err != nil {
			return 0, err
		}
		list, err := volumes2snapshots.ExtractSnapshots(pages)
		return len(list), err
	}
	pages, err := volumes3snapshots.List(volumeClient, volumes3snapshots.ListOpts{VolumeID: volumeID}).AllPages(context.TODO())
	if err != nil {
		return 0, err
	}
	list, err := volumes3snapshots.ExtractSnapshots(pages)
	return len(list), err
}

const (
	leftoverVolumeWaitTimeout  = 2 * time.Minute
	leftoverVolumeWaitInterval = 3 * time.Second
)

// sourceVMState tells from a lookup of the MyImage source VM whether the VM is gone, and if not,
// whether to look again: a VM in DELETED state is still being removed by Nova. Any other state
// (e.g. SOFT_DELETED, which can be restored) or lookup error keeps the volume.
func sourceVMState(getErr error, status string) (gone, wait bool) {
	if getErr != nil {
		return isNotFoundError(getErr), false
	}
	return false, strings.EqualFold(status, "deleted")
}

// leftoverVolumeState tells whether the volume is a leftover boot volume to delete (no name,
// available, no attachments), and if not, whether to look again because it is still detaching.
// A named volume is a user or Spider disk and is never deleted.
func leftoverVolumeState(vol leftoverVolume) (deleteIt, wait bool) {
	if vol.Name != "" {
		return false, false
	}
	status := strings.ToLower(vol.Status)
	if status == "available" && vol.Attachments == 0 {
		return true, false
	}
	return false, status == "in-use" || status == "detaching" || (status == "available" && vol.Attachments > 0)
}

type leftoverVolume struct {
	Name        string
	Status      string
	Attachments int
}

func getLeftoverVolume(volumeClient *gophercloud.ServiceClient, volumeID string) (leftoverVolume, error) {
	if volumeClient.Type == VolumeV2 {
		vol, err := volumes2.Get(context.TODO(), volumeClient, volumeID).Extract()
		if err != nil {
			return leftoverVolume{}, err
		}
		return leftoverVolume{Name: vol.Name, Status: vol.Status, Attachments: len(vol.Attachments)}, nil
	}
	vol, err := volumes3.Get(context.TODO(), volumeClient, volumeID).Extract()
	if err != nil {
		return leftoverVolume{}, err
	}
	return leftoverVolume{Name: vol.Name, Status: vol.Status, Attachments: len(vol.Attachments)}, nil
}

// cleanupLeftoverSourceVolume deletes the source volume of a deleted MyImage snapshot only
// when it is clearly a boot volume left behind by an already-deleted VM:
//   - the source VM of the MyImage no longer exists,
//   - the volume has no name (auto-created by Nova, not a user/Spider disk),
//   - the volume is 'available' with no attachments,
//   - no other snapshot (e.g. of another MyImage) still depends on the volume.
func cleanupLeftoverSourceVolume(volumeClient, computeClient *gophercloud.ServiceClient, volumeID string, meta ImageMetaData) {
	vmID := meta.SourceVMID
	if vmID == "" {
		vmID = meta.InstanceUuid
	}
	if vmID == "" {
		cblogger.Infof("MyImage source volume %s: the source VM is unknown; keeping the volume", volumeID)
		return
	}
	// TerminateVM returns once Nova shows the VM as DELETED, but Nova still returns the VM for a
	// short while after that. So a VM in DELETED state is waited for until it is gone (404).
	vmDeadline := time.Now().Add(leftoverVolumeWaitTimeout)
	for {
		status := ""
		server, err := servers.Get(context.TODO(), computeClient, vmID).Extract()
		if err == nil {
			status = server.Status
		}
		gone, wait := sourceVMState(err, status)
		if gone {
			break
		}
		if !wait || time.Now().After(vmDeadline) {
			cblogger.Infof("MyImage source volume %s: the source VM %s still exists or cannot be checked (status=%q, err=%v); keeping the volume", volumeID, vmID, status, err)
			return
		}
		time.Sleep(leftoverVolumeWaitInterval)
	}

	// Snapshot deletion is asynchronous; wait until no snapshot depends on the volume.
	deadline := time.Now().Add(2 * time.Minute)
	for {
		n, err := countVolumeSnapshots(volumeClient, volumeID)
		if err != nil {
			cblogger.Warnf("MyImage source volume %s: failed to list its snapshots: %v; keeping the volume", volumeID, err)
			return
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			cblogger.Infof("MyImage source volume %s: %d snapshot(s) still depend on it; keeping the volume", volumeID, n)
			return
		}
		time.Sleep(3 * time.Second)
	}

	// Right after the VM is gone, Cinder may still be detaching its boot volume: wait for that.
	volDeadline := time.Now().Add(leftoverVolumeWaitTimeout)
	for {
		vol, err := getLeftoverVolume(volumeClient, volumeID)
		if err != nil {
			if !isNotFoundError(err) {
				cblogger.Warnf("MyImage source volume %s: failed to get it: %v; keeping the volume", volumeID, err)
			}
			return
		}
		deleteIt, wait := leftoverVolumeState(vol)
		if deleteIt {
			break
		}
		if !wait || time.Now().After(volDeadline) {
			cblogger.Infof("MyImage source volume %s: not a leftover boot volume (name=%q, status=%s, attachments=%d); keeping the volume",
				volumeID, vol.Name, vol.Status, vol.Attachments)
			return
		}
		time.Sleep(leftoverVolumeWaitInterval)
	}

	var err error
	if volumeClient.Type == VolumeV2 {
		err = volumes2.Delete(context.TODO(), volumeClient, volumeID, volumes2.DeleteOpts{}).ExtractErr()
	} else {
		err = volumes3.Delete(context.TODO(), volumeClient, volumeID, volumes3.DeleteOpts{}).ExtractErr()
	}
	if err != nil {
		cblogger.Warnf("MyImage source volume %s: failed to delete the leftover boot volume of the deleted VM %s: %v", volumeID, vmID, err)
		return
	}
	cblogger.Infof("MyImage source volume %s: deleted the leftover boot volume of the deleted VM %s", volumeID, vmID)
}

func (myImageHandler *OpenStackMyImageHandler) snapshot(snapshotReqInfo irs.MyImageInfo) (images.Image, error) {
	if snapshotReqInfo.SourceVM.NameId == "" && snapshotReqInfo.SourceVM.SystemId == "" {
		return images.Image{}, errors.New("invalid SourceVM IID")
	}
	var ownerRawVM servers.Server
	if snapshotReqInfo.SourceVM.SystemId == "" {
		pager, err := servers.List(myImageHandler.ComputeClient, nil).AllPages(context.TODO())
		if err != nil {
			return images.Image{}, err
		}
		rawServers, err := servers.ExtractServers(pager)
		if err != nil {
			return images.Image{}, err
		}
		vmCheck := false
		for _, vm := range rawServers {
			if vm.Name == snapshotReqInfo.SourceVM.NameId {
				ownerRawVM = vm
				vmCheck = true
				break
			}
		}
		if !vmCheck {
			return images.Image{}, errors.New("not found vm")
		}
	} else {
		server, err := servers.Get(context.TODO(), myImageHandler.ComputeClient, snapshotReqInfo.SourceVM.SystemId).Extract()
		if err != nil {
			return images.Image{}, err
		}
		ownerRawVM = *server
	}
	if ownerRawVM.ID == "" {
		return images.Image{}, errors.New("not found vm")
	}
	imagepOpt := servers.CreateImageOpts{
		Name: snapshotReqInfo.IId.NameId,
		Metadata: map[string]string{
			"source_vm_id":   ownerRawVM.ID,
			"source_vm_name": ownerRawVM.Name,
		},
	}
	imageId, err := servers.CreateImage(context.TODO(), myImageHandler.ComputeClient, ownerRawVM.ID, imagepOpt).ExtractImageID()
	if err != nil {
		return images.Image{}, err
	}
	image, err := images.Get(context.TODO(), myImageHandler.ImageClient, imageId).Extract()
	if err != nil {
		return images.Image{}, err
	}
	return *image, nil
}

func (myImageHandler *OpenStackMyImageHandler) CheckWindowsImage(myImageIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.CredentialInfo.IdentityEndpoint, call.MYIMAGE, myImageIID.NameId, "CheckWindowsImage()")
	start := call.Start()
	image, err := getRawSnapshot(myImageIID, myImageHandler.ImageClient)
	if err != nil {
		checkWindowsImageErr := errors.New(fmt.Sprintf("Failed to CheckWindowsImage By MyImage. err = %s", err.Error()))
		cblogger.Error(checkWindowsImageErr.Error())
		LoggingError(hiscallInfo, checkWindowsImageErr)
		return false, checkWindowsImageErr
	}
	value, exist := image.Properties["os_type"]
	if !exist {
		LoggingInfo(hiscallInfo, start)
		return false, nil
	}
	if value == "windows" {
		LoggingInfo(hiscallInfo, start)
		return true, nil
	}
	LoggingInfo(hiscallInfo, start)
	return false, nil
}

func (myImageHandler *OpenStackMyImageHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.CredentialInfo.IdentityEndpoint, "MyImage", "MyImage", "ListIID()")

	start := call.Start()

	var iidList []*irs.IID

	list, err := getRawSnapshotList(myImageHandler.ImageClient)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List MyImage. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return make([]*irs.IID, 0), getErr
	}

	for _, image := range list {
		var iid irs.IID
		iid.SystemId = image.ID
		iid.NameId = image.Name

		iidList = append(iidList, &iid)
	}

	LoggingInfo(hiscallInfo, start)

	return iidList, nil
}

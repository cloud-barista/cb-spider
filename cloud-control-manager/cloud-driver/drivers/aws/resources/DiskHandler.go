package resources

//https://docs.aws.amazon.com/sdk-for-go/api/service/elb

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/ec2"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	cim "github.com/cloud-barista/cb-spider/cloud-info-manager"
)

type AwsDiskHandler struct {
	Region     idrv.RegionInfo
	Client     *ec2.EC2
	TagHandler *AwsTagHandler
}

var VOLUME_TYPE = []string{"standard", "io1", "io2", "gp2", "gp3", "sc1", "st1"} // a slice cannot be const
const (
	AWS_VOLUME_STATE_CREATING  = "creating"
	AWS_VOLUME_STATE_AVAILABLE = "available"
	AWS_VOLUME_STATE_INUSE     = "in-use"
	AWS_VOLUME_STATE_DELETING  = "deleting"
	AWS_VOLUME_STATE_ERROR     = "error"

	AWS_VOLUME_ATTACH_STATE_ATTACHING = "attaching"
	AWS_VOLUME_ATTACH_STATE_ATTACHED  = "attached"
	AWS_VOLUME_ATTACH_STATE_DETACHING = "detaching"
	AWS_VOLUME_ATTACH_STATE_DETACHED  = "detached"
	AWS_VOLUME_ATTACH_STATE_BUSY      = "busy"

	RESOURCE_TYPE_VOLUME = "volume"
	VOLUME_TAG_DEFAULT   = "Name"
)

// CreateDisk creates an EBS volume (a Spider Disk is an AWS Volume).
func (DiskHandler *AwsDiskHandler) CreateDisk(diskReqInfo irs.DiskInfo) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskReqInfo.IId.NameId, "CreateDisk()")
	start := call.Start()

	zone := DiskHandler.Region.Zone

	if diskReqInfo.Zone != "" {
		zone = diskReqInfo.Zone
	}
	err := validateCreateDisk(&diskReqInfo)
	if err != nil {
		return irs.DiskInfo{}, err
	}

	volumeSize, _ := strconv.ParseInt(diskReqInfo.DiskSize, 10, 64)
	volumeType := diskReqInfo.DiskType

	// Convert TagList to TagSpecifications
	tagSpecifications, err := ConvertTagListToTagSpecifications(*aws.String(RESOURCE_TYPE_VOLUME), diskReqInfo.TagList, diskReqInfo.IId.NameId)
	if err != nil {
		return irs.DiskInfo{}, fmt.Errorf("failed to convert tag list: %w", err)
	}

	input := &ec2.CreateVolumeInput{
		AvailabilityZone:  aws.String(zone),
		Size:              aws.Int64(volumeSize),
		TagSpecifications: tagSpecifications,
	}

	switch diskReqInfo.DiskType {
	case "":
	}
	// empty disk
	input.VolumeType = aws.String(volumeType)
	result, err := DiskHandler.Client.CreateVolume(input)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	newVolume := irs.IID{}
	newVolume.NameId = diskReqInfo.IId.NameId
	newVolume.SystemId = *result.VolumeId
	err = WaitUntilVolumeAvailable(DiskHandler.Client, newVolume.SystemId)
	if err != nil {
		return irs.DiskInfo{}, err
	}

	returnDiskInfo, err := DiskHandler.GetDisk(newVolume)
	if err != nil {
		return irs.DiskInfo{}, err
	}
	return returnDiskInfo, nil
}

// ListDisk calls DescribeVolumes with a nil ID list (same logic as GetDisk).
func (DiskHandler *AwsDiskHandler) ListDisk() ([]*irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, "Disk", "ListDisk()")
	start := call.Start()

	result, err := DescribeVolumnes(DiskHandler.Client, nil)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	calllogger.Info(call.String(hiscallInfo))

	var returnDiskInfoList []*irs.DiskInfo
	for _, volumeInfo := range result.Volumes {
		diskInfo, err := DiskHandler.convertVolumeInfoToDiskInfo(volumeInfo)
		if err != nil {
			cblogger.Error(err.Error())
		}
		returnDiskInfoList = append(returnDiskInfoList, &diskInfo)
	}
	return returnDiskInfoList, nil
}

// GetDisk describes one volume by ID (same logic as ListDisk).
func (DiskHandler *AwsDiskHandler) GetDisk(diskIID irs.IID) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "GetDisk()")
	start := call.Start()

	var diskIds []*string
	diskIds = append(diskIds, &diskIID.SystemId)

	result, err := DescribeVolumnes(DiskHandler.Client, diskIds)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	if len(result.Volumes) == 0 {
		return irs.DiskInfo{}, fmt.Errorf("Disk(%s) Not Found", diskIID.SystemId)
	}
	return DiskHandler.convertVolumeInfoToDiskInfo(result.Volumes[0])
}

// ChangeDiskSize modifies the volume size (GiB). Valid ranges: gp2/gp3 1-16,384, io1/io2 4-16,384, st1/sc1 125-16,384, standard 1-1,024.
func (DiskHandler *AwsDiskHandler) ChangeDiskSize(diskIID irs.IID, size string) (bool, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "ChangeDiskSize()")
	start := call.Start()

	diskInfo, err := DiskHandler.GetDisk(diskIID)
	if err != nil {
		return false, err
	}

	err = validateModifyDisk(diskInfo, size)
	if err != nil {
		return false, err
	}

	diskSize, _ := strconv.ParseInt(size, 10, 64)
	input := &ec2.ModifyVolumeInput{
		VolumeId: aws.String(diskIID.SystemId),
		Size:     aws.Int64(diskSize),
	}

	result, err := DiskHandler.Client.ModifyVolume(input)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	cblogger.Debug("originalSize : " + strconv.Itoa(int(*result.VolumeModification.OriginalSize)))
	cblogger.Debug("targetSize : " + strconv.Itoa(int(*result.VolumeModification.TargetSize)))

	return true, nil
}
func (DiskHandler *AwsDiskHandler) DeleteDisk(diskIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "DeleteDisk()")
	start := call.Start()

	input := &ec2.DeleteVolumeInput{
		VolumeId: aws.String(diskIID.SystemId),
	}

	result, err := DiskHandler.Client.DeleteVolume(input)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	cblogger.Debug(result)

	err = WaitUntilVolumeDeleted(DiskHandler.Client, diskIID.SystemId)
	if err != nil {
		return false, err
	}

	return true, nil
}

// AttachDisk attaches a volume to a VM. EBS multi-attach does not support XFS, EXT2, EXT4 and NTFS, only cluster-aware file systems.
// Device names: Linux root /dev/sda1, data /dev/sd[f-p]; Windows data xvd[f-p]. Mac has no recommended name yet, so the Linux names are used.
func (DiskHandler *AwsDiskHandler) AttachDisk(diskIID irs.IID, ownerVM irs.IID) (irs.DiskInfo, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "AttachDisk()")
	start := call.Start()
	device := ""

	defaultVirtualizationType := "/dev/sd" // Linux default
	availableVolumeNames := []string{"f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p"}

	diskDeviceList, err := DescribeInstanceDiskDeviceList(DiskHandler.Client, ownerVM)
	if err != nil {
		return irs.DiskInfo{}, err
	}

	if diskDeviceList != nil {
		isAvailable := true
		for _, avn := range availableVolumeNames {
			device = defaultVirtualizationType + avn

			for _, diskDevice := range diskDeviceList {
				if *diskDevice.DeviceName == "/dev/sda1" { // skip the root disk
					continue
				}

				cblogger.Debug(device + " : " + *diskDevice.DeviceName)
				if device == *diskDevice.DeviceName {
					isAvailable = false
					continue
				} else {
					isAvailable = true
					break
				}
			}
			if isAvailable {
				break
			}
		}

		if !isAvailable {
			// every device name is in use
			return irs.DiskInfo{}, errors.New("There are no names available")
		}
	} else {
		device = defaultVirtualizationType + availableVolumeNames[0]
	}

	// Different device names per hvm/pv would need the instance virtualizationType (not handled)

	input := &ec2.AttachVolumeInput{
		Device:     aws.String(device),
		InstanceId: aws.String(ownerVM.SystemId),
		VolumeId:   aws.String(diskIID.SystemId),
	}

	result, err := DiskHandler.Client.AttachVolume(input)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.DiskInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	cblogger.Debug(result)

	err = WaitUntilVolumeInUse(DiskHandler.Client, diskIID.SystemId)
	if err != nil {
		return irs.DiskInfo{}, err
	}

	returnDiskInfo, err := DiskHandler.GetDisk(diskIID)
	if err != nil {
		return irs.DiskInfo{}, err
	}
	return returnDiskInfo, nil
}

func (DiskHandler *AwsDiskHandler) DetachDisk(diskIID irs.IID, ownerVM irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, diskIID.NameId, "DetachDisk()")
	start := call.Start()

	input := &ec2.DetachVolumeInput{
		InstanceId: aws.String(ownerVM.SystemId), // Required : No
		VolumeId:   aws.String(diskIID.SystemId), // Required : Yes
	}

	result, err := DiskHandler.Client.DetachVolume(input)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	cblogger.Debug(result)

	// DetachVolume is async ('detaching'). It used to wait for 'in-use', which returns at once, so the
	// disk still read as Attached right after the response (verified on AWS).
	// Wait until this VM's attachment is gone (not 'available', which a multi-attach volume may never reach).
	err = waitUntilVolumeDetachedFrom(DiskHandler.Client, diskIID.SystemId, ownerVM.SystemId)
	if err != nil {
		return false, err
	}

	return true, nil
}

// waitUntilVolumeDetachedFrom waits (up to 5 minutes) until the volume has no attachment to the instance.
// A volume that no longer exists counts as detached. Up to 3 lookup errors in a row are tolerated.
func waitUntilVolumeDetachedFrom(svc *ec2.EC2, volumeID string, instanceID string) error {
	const interval = 3 * time.Second
	const timeout = 5 * time.Minute
	input := &ec2.DescribeVolumesInput{VolumeIds: []*string{aws.String(volumeID)}}
	lastState := ""
	err := waitUntilGone(fmt.Sprintf("the volume %s to be detached from %s", volumeID, instanceID), timeout, interval, func() (bool, error) {
		out, err := svc.DescribeVolumes(input)
		if awsErrCode(err) == "InvalidVolume.NotFound" {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		detached, state := volumeDetachedFrom(out.Volumes, instanceID)
		if state != "" {
			lastState = state
		}
		return detached, nil
	})
	if err != nil {
		return fmt.Errorf("%w (last attachment state: %s)", err, lastState)
	}
	return nil
}

// volumeDetachedFrom reports whether the described volume has no attachment to the instance
// (any instance if instanceID is ""), and the state of a remaining attachment. An empty list
// (the volume no longer exists) counts as detached.
func volumeDetachedFrom(volumes []*ec2.Volume, instanceID string) (bool, string) {
	if len(volumes) == 0 {
		return true, ""
	}
	for _, a := range volumes[0].Attachments {
		if a.InstanceId != nil && (instanceID == "" || *a.InstanceId == instanceID) {
			return false, aws.StringValue(a.State)
		}
	}
	return true, ""
}

/*
VolumeType : https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ebs-volume-types.html

	The volume type. This parameter can be one of the following values:
	General Purpose SSD: gp2 | gp3
	Provisioned IOPS SSD: io1 | io2
	Throughput Optimized HDD: st1
	Cold HDD: sc1
	Magnetic: standard

Size :

	The size of the volume, in GiBs.
	You must specify either a snapshot ID or a volume size.
	If you specify a snapshot, the default is the snapshot size.
	You can specify a volume size that is equal to or larger than the snapshot size.

IOPS :

	gp3: 3,000-16,000 IOPS
	io1: 100-64,000 IOPS
	io2: 100-64,000 IOPS

MultiAttachEnabled : io1, io2 only

	If you enable Multi-Attach, you can attach the volume to up to 16 Instances built on the Nitro System in the same Availability Zone

Throughput

	The throughput to provision for a volume, with a maximum of 1,000 MiB/s.
	This parameter is valid only for gp3 volumes.
	Valid Range: Minimum value of 125. Maximum value of 1000.
*/
func validateCreateDisk(diskReqInfo *irs.DiskInfo) error {
	cloudOSMetaInfo, err := cim.GetCloudOSMetaInfo("AWS")
	if err != nil {
		cblogger.Error(err)
		return err
	}
	if diskReqInfo.DiskType == "" || diskReqInfo.DiskType == "default" {
		if len(cloudOSMetaInfo.RootDiskType) > 0 {
			diskReqInfo.DiskType = cloudOSMetaInfo.RootDiskType[0]
		}
	}
	if diskReqInfo.DiskSize == "" || diskReqInfo.DiskSize == "default" {
		diskReqInfo.DiskSize = "50"
		for _, diskSizeInfo := range cloudOSMetaInfo.DiskSize {
			diskSizeArr := strings.Split(diskSizeInfo, "|")
			if strings.EqualFold(diskReqInfo.DiskType, diskSizeArr[0]) {
				if diskMinSize, err := strconv.ParseInt(diskSizeArr[1], 10, 64); err == nil && diskMinSize > 50 {
					diskReqInfo.DiskSize = diskSizeArr[1]
				}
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
	orgVolumeSize, err := strconv.ParseInt(diskReqInfo.DiskSize, 10, 64)
	if err != nil {
		return err
	}
	targetVolumeSize, err := strconv.ParseInt(diskSize, 10, 64)
	if err != nil {
		return err
	}
	if orgVolumeSize >= targetVolumeSize {
		return errors.New("Target DiskSize : " + diskSize + " must be greater than Original DiskSize " + diskReqInfo.DiskSize)
	}
	return nil
}

func convertVolumeStatusToDiskStatus(volumeState string, attachmentList []*ec2.VolumeAttachment, instanceId string) (irs.DiskStatus, error) {
	var returnStatus irs.DiskStatus

	switch volumeState {
	case AWS_VOLUME_STATE_CREATING:
		returnStatus = irs.DiskCreating
	case AWS_VOLUME_STATE_AVAILABLE:
		returnStatus = irs.DiskAvailable
	case AWS_VOLUME_STATE_INUSE:
		returnStatus = irs.DiskAttached
	case AWS_VOLUME_STATE_DELETING:
		returnStatus = irs.DiskDeleting
	default:
		returnStatus = irs.DiskError
		for _, attachment := range attachmentList {
			if strings.EqualFold(instanceId, *attachment.InstanceId) {
				switch *attachment.State {
				case AWS_VOLUME_ATTACH_STATE_ATTACHING:
					returnStatus = irs.DiskAttached
				case AWS_VOLUME_ATTACH_STATE_ATTACHED:
					returnStatus = irs.DiskAttached
				case AWS_VOLUME_ATTACH_STATE_DETACHING:
					returnStatus = irs.DiskAttached
				case AWS_VOLUME_ATTACH_STATE_DETACHED:
					returnStatus = irs.DiskAttached
				case AWS_VOLUME_ATTACH_STATE_BUSY:
					returnStatus = irs.DiskAttached
				}
				break // a disk is attached to one VM only
			}
		}
	}

	return returnStatus, nil
}
func (DiskHandler *AwsDiskHandler) convertVolumeInfoToDiskInfo(volumeInfo *ec2.Volume) (irs.DiskInfo, error) {
	diskInfo := irs.DiskInfo{}
	var diskName string

	for _, t := range volumeInfo.Tags {
		if *t.Key == "Name" {
			diskName = *t.Value
			break
		}
	}

	diskInfo.IId = irs.IID{NameId: diskName, SystemId: *volumeInfo.VolumeId}
	diskInfo.Zone = *volumeInfo.AvailabilityZone
	diskInfo.DiskSize = strconv.Itoa(int(*volumeInfo.Size))
	diskInfo.DiskType = *volumeInfo.VolumeType

	attachments := volumeInfo.Attachments
	vmId := ""
	if attachments != nil {
		for _, attachment := range attachments {
			if attachment.InstanceId != nil {
				// a disk is attached to one VM only, so stop at the first instance found
				vmId = *attachment.InstanceId
				break
			}
		}
	}
	cblogger.Debug(vmId)
	diskStatus, errStatus := convertVolumeStatusToDiskStatus(*volumeInfo.State, attachments, vmId)
	if errStatus != nil {

		return irs.DiskInfo{}, errStatus
	}
	cblogger.Debug(diskStatus)
	diskInfo.Status = diskStatus

	if !strings.EqualFold(vmId, "") {
		diskInfo.OwnerVM = irs.IID{SystemId: vmId}
	}

	diskInfo.CreatedTime = *volumeInfo.CreateTime

	// Use irs.StructToKeyValueList to populate KeyValueList
	diskInfo.KeyValueList = irs.StructToKeyValueList(volumeInfo)

	diskInfo.TagList = itemTags(DiskHandler.TagHandler, irs.DISK, diskInfo.IId, &diskInfo.KeyValueList)
	cblogger.Debug(diskInfo)

	return diskInfo, nil
}

func (DiskHandler *AwsDiskHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID
	input := &ec2.DescribeVolumesInput{}

	callLogInfo := GetCallLogScheme(DiskHandler.Region, call.DISK, "ListIID", "DescribeVolumes()")
	start := call.Start()

	result, err := DiskHandler.Client.DescribeVolumes(input)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return nil, err
	}
	calllogger.Info(call.String(callLogInfo))

	for _, volumeInfo := range result.Volumes {
		iid := irs.IID{SystemId: *volumeInfo.VolumeId}
		iidList = append(iidList, &iid)
	}

	return iidList, nil
}

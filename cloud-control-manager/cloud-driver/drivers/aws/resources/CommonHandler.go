package resources

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/ec2"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// Thin wrappers around the AWS EC2 API (1:1)

// ---------------- Instance Area begin ---------------//
// DescribeInstances lists instances, or only the given ones when vmIIDs is set.
func DescribeInstances(svc *ec2.EC2, vmIIDs []irs.IID) (*ec2.DescribeInstancesOutput, error) {
	input := &ec2.DescribeInstancesInput{}
	var instanceIds []*string

	if vmIIDs != nil {
		for _, vmIID := range vmIIDs {
			instanceIds = append(instanceIds, aws.String(vmIID.SystemId))
		}
		input.InstanceIds = instanceIds
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		ResourceType: call.VM,
		CloudOSAPI:   "DescribeInstances",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	result, err := svc.DescribeInstances(input)

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	return result, err
}

// DescribeInstanceById returns one instance.
func DescribeInstanceById(svc *ec2.EC2, vmIID irs.IID) (*ec2.Instance, error) {
	var vmIIDs []irs.IID
	var iid irs.IID

	if vmIID == iid {
		return nil, errors.New("instanceID is empty")
	}

	vmIIDs = append(vmIIDs, vmIID)

	result, err := DescribeInstances(svc, vmIIDs)
	if err != nil {
		return nil, err
	}

	if len(result.Reservations) < 1 || len(result.Reservations[0].Instances) < 1 {

		return nil, errors.New(vmIID.SystemId + " instance not found")

	}
	instance := result.Reservations[0].Instances[0]
	return instance, err
}

// DescribeInstanceStatus returns the state name of one instance.
func DescribeInstanceStatus(svc *ec2.EC2, vmIID irs.IID) (string, error) {

	instance, err := DescribeInstanceById(svc, vmIID)
	if err != nil {
		return "", err
	}
	status := instance.State.Name

	return *status, err
}

// DescribeInstanceDiskDeviceList returns the disks and device names in use by one instance.
func DescribeInstanceDiskDeviceList(svc *ec2.EC2, vmIID irs.IID) ([]*ec2.InstanceBlockDeviceMapping, error) {

	instance, err := DescribeInstanceById(svc, vmIID)
	if err != nil {
		return nil, err
	}

	return instance.BlockDeviceMappings, err
}

// DescribeAvailableDiskDeviceList returns the device names still available on one instance (names in use are removed).
func DescribeAvailableDiskDeviceList(svc *ec2.EC2, vmIID irs.IID) ([]string, error) {
	defaultVirtualizationType := "/dev/sd" // Linux default
	availableVolumeNames := []string{"f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p"}

	diskDeviceList, err := DescribeInstanceDiskDeviceList(svc, vmIID)
	if err != nil {
		return nil, err
	}

	availableDevices := []string{}
	// exclude names already in use
	isAvailable := true
	for _, avn := range availableVolumeNames {
		device := defaultVirtualizationType + avn
		for _, diskDevice := range diskDeviceList {

			cblogger.Debug(device + " : " + *diskDevice.DeviceName)
			if device == *diskDevice.DeviceName {
				isAvailable = false
				break
			}
		}
		if isAvailable {
			availableDevices = append(availableDevices, device)
		}
	}

	return availableDevices, nil
}

func ModifyInstanceMetadataOptionsHttpPutResponseHopLimit(svc *ec2.EC2, instanceId string, httpPutResponseHopLimit int) error {
	modifyInstanceMetadataOptionsInput := &ec2.ModifyInstanceMetadataOptionsInput{
		InstanceId:              aws.String(instanceId),
		HttpPutResponseHopLimit: aws.Int64(int64(httpPutResponseHopLimit)),
	}

	modifyInstanceMetadataOptionsOutput, err := svc.ModifyInstanceMetadataOptions(modifyInstanceMetadataOptionsInput)
	if err != nil {
		return err
	}

	if aws.StringValue(modifyInstanceMetadataOptionsOutput.InstanceId) != instanceId {
		return fmt.Errorf("invalid InstanceId")
	}

	return nil
}

// ---------------- Instance Area end ---------------//

// ---------------- VOLUME Area begin -----------------//
// WaitUntilVolumeAvailable
func WaitUntilVolumeAvailable(svc *ec2.EC2, volumeID string) error {
	input := &ec2.DescribeVolumesInput{
		VolumeIds: []*string{
			aws.String(volumeID),
		},
	}
	err := svc.WaitUntilVolumeAvailable(input)
	if err != nil {
		cblogger.Errorf("failed to wait until volume available: %v", err)
		return err
	}
	cblogger.Info("=========WaitUntilVolumeAvailable() ended")
	return nil
}

// WaitUntilVolumeDeleted
func WaitUntilVolumeDeleted(svc *ec2.EC2, volumeID string) error {
	input := &ec2.DescribeVolumesInput{
		VolumeIds: []*string{
			aws.String(volumeID),
		},
	}
	err := svc.WaitUntilVolumeDeleted(input)
	if err != nil {
		cblogger.Errorf("failed to wait until volume deleted: %v", err)
		return err
	}
	cblogger.Info("=========WaitUntilVolumeDeleted() ended")
	return nil
}

// WaitUntilVolumeInUse : attached
func WaitUntilVolumeInUse(svc *ec2.EC2, volumeID string) error {
	input := &ec2.DescribeVolumesInput{
		VolumeIds: []*string{
			aws.String(volumeID),
		},
	}
	err := svc.WaitUntilVolumeInUse(input)
	if err != nil {
		cblogger.Errorf("failed to wait until volume in use: %v", err)
		return err
	}
	cblogger.Info("=========WaitUntilVolumeInUse() ended")
	return nil
}

// DescribeVolumnes describes volumes (all volumes when volumeIdList is empty).
// ListDisk and GetDisk share it; GetDisk passes one volume ID and uses Volumes[0].
func DescribeVolumnes(svc *ec2.EC2, volumeIdList []*string) (*ec2.DescribeVolumesOutput, error) {

	input := &ec2.DescribeVolumesInput{}

	if volumeIdList != nil {
		input.VolumeIds = volumeIdList
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		ResourceType: call.DISK,
		CloudOSAPI:   "DescribeVolumes",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	result, err := svc.DescribeVolumes(input)

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}

	cblogger.Debug(result)

	return result, nil
}

func DescribeVolumneById(svc *ec2.EC2, volumeId string) (*ec2.Volume, error) {
	volumeIdList := []*string{}

	volumeIdList = append(volumeIdList, aws.String(volumeId))
	result, err := DescribeVolumnes(svc, volumeIdList)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}
	cblogger.Debug(result)

	for _, volume := range result.Volumes {
		if strings.EqualFold(volumeId, *volume.VolumeId) {
			return volume, nil
		}
	}

	return nil, awserr.New("404", "["+volumeId+"] Volume Not Found", nil)
}

func DescribeVolumnesBySnapshot(svc *ec2.EC2, snapShotIIDs []string) (*ec2.DescribeVolumesOutput, error) {
	var ids []*string
	for _, snapShotIID := range snapShotIIDs {
		ids = append(ids, aws.String(snapShotIID))
	}
	input := &ec2.DescribeVolumesInput{
		Filters: []*ec2.Filter{
			{
				Name: aws.String("snapshot-id"),
				Values: []*string{
					aws.String(snapShotIIDs[0]),
				},
			},
		},
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		ResourceType: call.DISK,
		CloudOSAPI:   "DescribeVolumnesBySnapshot",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	result, err := svc.DescribeVolumes(input)
	cblogger.Info("DescribeVolumnesBySnapshot   IN PU T")
	cblogger.Debug(input)

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return nil, err
	}
	cblogger.Debug(result.Volumes)

	return result, nil
}
func AttachVolume(svc *ec2.EC2, deviceName string, instanceId string, volumeId string) error {
	input := &ec2.AttachVolumeInput{
		Device:     aws.String(deviceName),
		InstanceId: aws.String(instanceId),
		VolumeId:   aws.String(volumeId),
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		ResourceType: call.DISK,
		CloudOSAPI:   "AttachVolume",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	result, err := svc.AttachVolume(input)

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return err
	}

	cblogger.Debug(result)

	err = WaitUntilVolumeInUse(svc, volumeId)
	if err != nil {
		return err
	}
	return nil
}

func DeleteDisk(svc *ec2.EC2, disks []irs.IID) (bool, error) {
	returnResult := false
	if disks != nil && len(disks) > 0 {
		for _, diskIID := range disks {
			input := &ec2.DeleteVolumeInput{
				VolumeId: aws.String(diskIID.SystemId),
			}

			result, err := svc.DeleteVolume(input)
			if err != nil {
				if aerr, ok := err.(awserr.Error); ok {
					switch aerr.Code() {
					default:
						cblogger.Error(aerr.Error())
					}
				} else {
					cblogger.Error(err.Error())
				}
				return false, err
			}

			cblogger.Debug(result)

			err = WaitUntilVolumeDeleted(svc, diskIID.SystemId)
			if err != nil {
				return false, err
			}

			returnResult = true
		}
	}

	return returnResult, nil
}

// ---------------- VOLUME Area end -----------------//

// ---------------- MyImage Area begin ---------------//

func DescribeImages(svc *ec2.EC2, imageIIDs []*irs.IID, owners []*string) (*ec2.DescribeImagesOutput, error) {
	input := &ec2.DescribeImagesInput{}

	var imageIds []*string

	if imageIIDs != nil {
		for _, imageIID := range imageIIDs {
			imageIds = append(imageIds, aws.String(imageIID.SystemId))
		}
		input.ImageIds = imageIds
	}

	// Owners: "self" for own images, "amazon" for AWS-owned public images, or a 12-digit account ID

	input.Owners = owners

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		ResourceType: call.VMIMAGE,
		CloudOSAPI:   "DescribeImages",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	result, err := svc.DescribeImages(input)

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
	}

	callogger.Info(call.String(callLogInfo))

	return result, err
}

func DescribeImageById(svc *ec2.EC2, imageIID *irs.IID, owners []*string) (*ec2.Image, error) {
	var imageIIDs []*irs.IID
	var iid irs.IID

	if *imageIID == iid {
		return nil, errors.New("imageID is empty")
	}

	imageIIDs = append(imageIIDs, imageIID)

	result, err := DescribeImages(svc, imageIIDs, owners)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		// Do not turn an API error (e.g. throttling) into "Image Not Found": Spider treats
		// a not-found error on delete as "already gone" and would drop a live image.
		return nil, err
	}

	if result == nil || len(result.Images) == 0 {
		return nil, awserr.New("404", "["+imageIID.SystemId+"] Image Not Found", nil)
	}
	resultImage := result.Images[0]
	return resultImage, err
}

// GetSnapshotIdFromEc2Image returns the EBS snapshot IDs of the image block devices.
func GetSnapshotIdFromEc2Image(ec2Image *ec2.Image) ([]string, error) {
	var snapshotIds []string
	if !reflect.ValueOf(ec2Image.BlockDeviceMappings).IsNil() {
		for _, blockDevice := range ec2Image.BlockDeviceMappings {
			if !reflect.ValueOf(blockDevice.Ebs).IsNil() {
				if !reflect.ValueOf(blockDevice.Ebs.SnapshotId).IsNil() {
					snapshotId := *blockDevice.Ebs.SnapshotId
					snapshotIds = append(snapshotIds, snapshotId)
				} else {
					cblogger.Error("SnapshotId information not found.")
					return snapshotIds, errors.New("The SnapshotId information could not be found in the block device mapping(Ebs) information, please try again in a moment")
				}
			}
		}
	} else {
		cblogger.Error("BlockDeviceMappings information not found.")
		return snapshotIds, errors.New("BlockDeviceMappings information not found")
	}

	return snapshotIds, nil
}

// GetDisksFromEc2Image returns the non-root disk IIDs of the image (currently always empty).
func GetDisksFromEc2Image(ec2Image *ec2.Image) ([]irs.IID, error) {
	diskIIDs := []irs.IID{}
	if !reflect.ValueOf(ec2Image.BlockDeviceMappings).IsNil() {
		if !reflect.ValueOf(ec2Image.BlockDeviceMappings[0].Ebs).IsNil() {
			return diskIIDs, nil
		} else {
			cblogger.Error("Ebs information not found in BlockDeviceMappings.")
			return diskIIDs, errors.New("Ebs information not found in BlockDeviceMappings")
		}
	} else {
		cblogger.Error("BlockDeviceMappings information not found.")
		return diskIIDs, errors.New("BlockDeviceMappings information not found")
	}
}

// GetOsTypeFromEc2Image returns the OS type of the image.
func GetOsTypeFromEc2Image(ec2Image *ec2.Image) string {
	var guestOS string
	// Windows images usually have Platform; Linux images seem to have only PlatformDetails ("Linux/UNIX").
	// For Windows, PlatformDetails also names the SQL edition, e.g. "Windows with SQL Server Standard".
	if !reflect.ValueOf(ec2Image.Platform).IsNil() {
		cblogger.Info("guestOS =", *ec2Image.Platform)
		guestOS = *ec2Image.Platform

	} else {
		// without Platform, fall back to PlatformDetails
		if !reflect.ValueOf(ec2Image.PlatformDetails).IsNil() {
			guestOS = *ec2Image.PlatformDetails
		}
	}
	return guestOS
}

// ---------------- MyImage Area end ---------------//

// ---------------- RegionZone area begin ----------//
func DescribeRegions(client *ec2.EC2, AllRegionsBool bool, regionName string) (*ec2.DescribeRegionsOutput, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   "",
		ResourceType: call.REGIONZONE,
		ResourceName: "",
		CloudOSAPI:   "DescribeRegions()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	var RegionsInput *ec2.DescribeRegionsInput
	if regionName == "" {
		RegionsInput = &ec2.DescribeRegionsInput{
			// AllRegions: true lists opt-in-not-required, opted-in and not-opted-in regions; false (default) lists opted-in only
		}
	} else {
		RegionsInput = &ec2.DescribeRegionsInput{
			// AllRegions: true lists opt-in-not-required, opted-in and not-opted-in regions; false (default) lists opted-in only
			RegionNames: []*string{
				aws.String(regionName), // region to filter on
			},
		}
	}

	callLogStart := call.Start()
	resp, err := client.DescribeRegions(RegionsInput)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))
	cblogger.Info("########################")
	cblogger.Info(resp.Regions)

	if err != nil {
		cblogger.Error(err)
	}

	return resp, err
}

func DescribeAvailabilityZones(client *ec2.EC2, AllRegionsBool bool) (*ec2.DescribeAvailabilityZonesOutput, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   "",
		ResourceType: call.REGIONZONE,
		ResourceName: "",
		CloudOSAPI:   "DescribeAvailabilityZones()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	// A nil input is used: setting AllAvailabilityZones (opt-in) caused a credential error
	callLogStart := call.Start()
	respZones, err := client.DescribeAvailabilityZones(nil)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))
	cblogger.Info(respZones.AvailabilityZones)

	if err != nil {
		cblogger.Error(err)
	}

	return respZones, err
}

// ---------------- RegionZone area end ----------//

// ---------------- Tag area start ----------//
// This is a deprecated function, created as a reference for how to call it in various handlers.
//
// (exam) How to call from VMHandler
//
//	vmInfo.TagList, _ = GetResourceTag(vmHandler, vmInfo.IId)
func GetResourceTag(handler interface{}, resIID irs.IID) ([]irs.KeyValue, error) {
	var resType irs.RSType

	switch h := handler.(type) {
	case *AwsVMHandler:
		resType = irs.VM
		return h.TagHandler.ListTag(resType, resIID)
	case *AwsVPCHandler:
		resType = irs.VPC
		return h.TagHandler.ListTag(resType, resIID)
	default:
		return nil, fmt.Errorf("unsupported handler type")
	}
}

// ---------------- Tag area end ----------//

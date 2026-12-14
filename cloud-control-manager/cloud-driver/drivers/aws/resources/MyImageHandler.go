package resources

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/ec2"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// https://docs.aws.amazon.com/sdk-for-go/api/service/ec2/#EC2.CreateImage
// AwsMyImageHandler manages MyImage: an AMI created from a running VM, including its attached data disks.
type AwsMyImageHandler struct {
	Region     idrv.RegionInfo
	Client     *ec2.EC2
	TagHandler *AwsTagHandler
}

const (
	AWS_IMAGE_STATE_PENDING      = "pending"
	AWS_IMAGE_STATE_AVAILABLE    = "available"
	AWS_IMAGE_STATE_INVAILABLE   = "invalid"
	AWS_IMAGE_STATE_DEREGISTERED = "deregistered"
	AWS_IMAGE_STATE_TRANSIENT    = "transient"
	AWS_IMAGE_STATE_FAILED       = "failed"
	AWS_IMAGE_STATE_ERROR        = "error"

	RESOURCE_TYPE_MYIMAGE = "image"
	IMAGE_TAG_DEFAULT     = "Name"
	IMAGE_TAG_SOURCE_VM   = "CB-VMSNAPSHOT-SOURCEVM-ID"
)

func (ImageHandler *AwsMyImageHandler) SnapshotVM(snapshotReqInfo irs.MyImageInfo) (irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(ImageHandler.Region, call.MYIMAGE, snapshotReqInfo.IId.NameId, "SnapshotVM()")
	start := call.Start()

	instance, err := DescribeInstanceById(ImageHandler.Client, snapshotReqInfo.SourceVM)
	if err != nil {
		cblogger.Error(err)
		return irs.MyImageInfo{}, err
	}

	// Extract target block devices
	blockDeviceMappingList := []*ec2.BlockDeviceMapping{}
	for _, instanceBlockDevice := range instance.BlockDeviceMappings {
		blockDeviceMapping := ec2.BlockDeviceMapping{}
		ebs := ec2.EbsBlockDevice{}

		volume, err := DescribeVolumneById(ImageHandler.Client, *instanceBlockDevice.Ebs.VolumeId)
		if err != nil {
			cblogger.Error(err)
			return irs.MyImageInfo{}, err
		}

		ebs.VolumeSize = volume.Size
		blockDeviceMapping.DeviceName = instanceBlockDevice.DeviceName
		blockDeviceMapping.Ebs = &ebs

		blockDeviceMappingList = append(blockDeviceMappingList, &blockDeviceMapping)
	}

	// Convert TagList to TagSpecifications
	tagSpecifications, err := ConvertTagListToTagSpecifications(RESOURCE_TYPE_MYIMAGE, snapshotReqInfo.TagList, snapshotReqInfo.IId.NameId)
	if err != nil {
		return irs.MyImageInfo{}, fmt.Errorf("failed to convert tag list: %w", err)
	}

	// Add new tags to results
	sourceVMTag := &ec2.Tag{
		Key:   aws.String(IMAGE_TAG_SOURCE_VM),
		Value: aws.String(snapshotReqInfo.SourceVM.SystemId),
	}

	if len(tagSpecifications) > 0 {
		tagSpecifications[0].Tags = append(tagSpecifications[0].Tags, sourceVMTag)
	}

	// Image parameter set
	input := &ec2.CreateImageInput{
		Name:                aws.String(snapshotReqInfo.IId.NameId),
		InstanceId:          aws.String(snapshotReqInfo.SourceVM.SystemId),
		Description:         aws.String(snapshotReqInfo.IId.NameId),
		BlockDeviceMappings: blockDeviceMappingList,
		TagSpecifications:   tagSpecifications,
	}

	cblogger.Debug(input)

	result, err := ImageHandler.Client.CreateImage(input)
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
		return irs.MyImageInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	createdImageId := result.ImageId

	// CreateImage returns while the AMI is still 'pending' (it takes minutes). Wait until it is
	// 'available', so the returned MyImage is usable right away; otherwise e.g. deleting the source
	// VM right after the response made the AMI 'failed' (verified on AWS).
	waitErr := ImageHandler.Client.WaitUntilImageAvailable(&ec2.DescribeImagesInput{ImageIds: []*string{createdImageId}})
	if waitErr != nil {
		newErr := fmt.Errorf("the MyImage [%s] did not become available : %v", *createdImageId, waitErr)
		cblogger.Error(newErr.Error())
		LoggingError(hiscallInfo, newErr)
		// do not leave a failed AMI behind
		if _, delErr := ImageHandler.DeleteMyImage(irs.IID{SystemId: *createdImageId}); delErr != nil {
			newErr = fmt.Errorf("%v; cleanup of the MyImage also failed: %v", newErr, delErr)
		}
		return irs.MyImageInfo{}, newErr
	}

	myImage, err := ImageHandler.GetMyImage(irs.IID{SystemId: *createdImageId})
	if err != nil {
		cblogger.Error(err)
		return irs.MyImageInfo{}, err
	}

	return myImage, nil
}

//------ MyImage Management

func (ImageHandler *AwsMyImageHandler) ListMyImage() ([]*irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(ImageHandler.Region, call.MYIMAGE, "MyImage", "ListMyImage()")
	start := call.Start()

	var returnMyImageInfoList []*irs.MyImageInfo
	result, err := DescribeImages(ImageHandler.Client, nil, []*string{aws.String("self")})
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	calllogger.Info(call.String(hiscallInfo))

	cblogger.Debug(result)
	for _, awsImage := range result.Images {
		myImage, err := convertAWSImageToMyImageInfo(awsImage)
		if err != nil {
			// ignore the conversion error and continue
			cblogger.Error(err)
			continue
		}
		returnMyImageInfoList = append(returnMyImageInfoList, &myImage)
	}

	return returnMyImageInfoList, nil
}

func (ImageHandler *AwsMyImageHandler) GetMyImage(myImageIID irs.IID) (irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(ImageHandler.Region, call.MYIMAGE, myImageIID.NameId, "GetMyImage()")
	start := call.Start()

	resultImage, err := DescribeImageById(ImageHandler.Client, &myImageIID, []*string{aws.String("self")})
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.MyImageInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	returnMyImage, err := convertAWSImageToMyImageInfo(resultImage)
	if err != nil {
		cblogger.Error(err)
		return irs.MyImageInfo{}, err
	}

	returnMyImage.TagList, _ = ImageHandler.TagHandler.ListTag(irs.MYIMAGE, returnMyImage.IId)

	return returnMyImage, nil
}

func (ImageHandler *AwsMyImageHandler) DeleteMyImage(myImageIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(ImageHandler.Region, call.MYIMAGE, myImageIID.NameId, "DeleteMyImage()")
	start := call.Start()

	resultImage, err := DescribeImageById(ImageHandler.Client, &myImageIID, []*string{aws.String("self")})
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	// A 'failed' (or still 'pending') AMI has no EBS snapshot: deregister it anyway instead of
	// failing, otherwise it could never be deleted (verified on AWS).
	// Collect the snapshot IDs before deregistering: they cannot be looked up from the image afterwards.
	// Keep the IDs that were found even if some mapping has none, so they are not orphaned.
	snapshotIds, err := GetSnapshotIdFromEc2Image(resultImage)
	if err != nil {
		cblogger.Infof("The MyImage [%s] has no (or not all) EBS snapshot IDs, deleting the ones found %v : [%v]", myImageIID.SystemId, snapshotIds, err)
	}

	input := &ec2.DeregisterImageInput{}
	input.ImageId = aws.String(myImageIID.SystemId)

	result, err := ImageHandler.Client.DeregisterImage(input)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	cblogger.Debug(result)

	// The image is already deregistered, so a retry of DeleteMyImage could not find these
	// snapshots again: try every one of them and report all failures.
	var snapshotErrs []error
	for _, snapshotId := range snapshotIds {
		if err := ImageHandler.deleteSnapshotWhenFree(snapshotId); err != nil {
			cblogger.Error(err)
			snapshotErrs = append(snapshotErrs, err)
		}
	}
	if len(snapshotErrs) > 0 {
		return false, fmt.Errorf("the image %s was deregistered but some of its snapshots were not deleted: %w", myImageIID.SystemId, errors.Join(snapshotErrs...))
	}

	return true, nil
}

const (
	snapshotInUseTimeout  = 3 * time.Minute
	snapshotInUseInterval = 5 * time.Second
)

// deleteSnapshotWhenFree deletes the snapshot, retrying while AWS still reports it in use by the
// image that was just deregistered (InvalidSnapshot.InUse). A missing snapshot counts as deleted.
func (ImageHandler *AwsMyImageHandler) deleteSnapshotWhenFree(snapshotId string) error {
	return waitUntilGone("snapshot "+snapshotId+" to be deleted", snapshotInUseTimeout, snapshotInUseInterval, func() (bool, error) {
		_, err := ImageHandler.DeleteSnapshotById(snapshotId)
		if err == nil {
			return true, nil
		}
		switch awsErrCode(err) {
		case "InvalidSnapshot.InUse":
			return false, nil
		case "InvalidSnapshot.NotFound":
			return true, nil
		}
		return false, stopWaiting(err)
	})
}

// convertImageStateToMyImageStatus converts an AWS image state to a MyImage status
func convertImageStateToMyImageStatus(awsImageState *string) irs.MyImageStatus {
	var returnStatus irs.MyImageStatus

	switch *awsImageState {
	case AWS_IMAGE_STATE_PENDING:
		returnStatus = irs.MyImageUnavailable
	case AWS_IMAGE_STATE_AVAILABLE:
		returnStatus = irs.MyImageAvailable // only 'available' maps to MyImageAvailable
	case AWS_IMAGE_STATE_INVAILABLE:
		returnStatus = irs.MyImageUnavailable
	case AWS_IMAGE_STATE_DEREGISTERED:
		returnStatus = irs.MyImageUnavailable
	case AWS_IMAGE_STATE_TRANSIENT:
		returnStatus = irs.MyImageUnavailable
	case AWS_IMAGE_STATE_FAILED:
		returnStatus = irs.MyImageUnavailable
	case AWS_IMAGE_STATE_ERROR:
		returnStatus = irs.MyImageUnavailable
	}
	return returnStatus
}

func convertAWSImageToMyImageInfo(awsImage *ec2.Image) (irs.MyImageInfo, error) {
	returnMyImage := irs.MyImageInfo{}

	returnMyImage.IId = irs.IID{SystemId: *awsImage.ImageId}

	tags := awsImage.Tags

	sourceVMTag := ""
	for _, tag := range tags {
		if strings.EqualFold(*tag.Key, IMAGE_TAG_SOURCE_VM) {
			sourceVMTag = *tag.Value
		}
	}
	returnMyImage.SourceVM = irs.IID{SystemId: sourceVMTag}
	returnMyImage.Status = convertImageStateToMyImageStatus(awsImage.State)

	createdTime, _ := time.Parse(
		time.RFC3339,
		*awsImage.CreationDate)
	returnMyImage.CreatedTime = createdTime

	// Use irs.StructToKeyValueList to populate KeyValueList
	returnMyImage.KeyValueList = irs.StructToKeyValueList(awsImage)
	return returnMyImage, nil
}

// DeleteSnapshotById deletes a snapshot of an image
func (MyImageHandler *AwsMyImageHandler) DeleteSnapshotById(snapshotId string) (bool, error) {
	cblogger.Info("DeleteSnapshotBySnapshots -------------")

	input := &ec2.DeleteSnapshotInput{
		SnapshotId: aws.String(snapshotId),
	}

	result, err := MyImageHandler.Client.DeleteSnapshot(input)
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

	return true, nil
}

func (ImageHandler *AwsMyImageHandler) CheckWindowsImage(myImageIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(ImageHandler.Region, call.MYIMAGE, myImageIID.NameId, "CheckWindowsImage()")
	start := call.Start()

	isWindowsImage := false
	myImage := []*string{aws.String("self")}

	// look up the image: owner "self" for own images, "amazon" for public ones
	resultImage, err := DescribeImageById(ImageHandler.Client, &myImageIID, myImage)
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

		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// Extract OsType from the image
	guestOS := GetOsTypeFromEc2Image(resultImage)
	cblogger.Debugf("imgInfo.GuestOS : [%s]", guestOS)
	if strings.Contains(strings.ToUpper(guestOS), "WINDOWS") {
		isWindowsImage = true
	}

	return isWindowsImage, nil

}

func (ImageHandler *AwsMyImageHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID

	input := &ec2.DescribeImagesInput{}
	input.Owners = []*string{aws.String("self")}

	callLogInfo := GetCallLogScheme(ImageHandler.Region, call.MYIMAGE, "ListIID", "ListMyImage()")
	start := call.Start()

	result, err := ImageHandler.Client.DescribeImages(input)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return nil, err
	}
	calllogger.Info(call.String(callLogInfo))

	for _, awsImage := range result.Images {
		iid := irs.IID{SystemId: *awsImage.ImageId}
		iidList = append(iidList, &iid)
	}

	return iidList, nil
}

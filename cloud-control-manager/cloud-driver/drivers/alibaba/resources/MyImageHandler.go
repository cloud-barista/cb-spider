package resources

// https://www.alibabacloud.com/help/en/elastic-compute-service/latest/deleteimage

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AlibabaMyImageHandler struct {
	Region idrv.RegionInfo
	Client *ecs.Client
}

const (
	ALIBABA_IMAGE_STATE_CREATING     = "Creating"
	ALIBABA_IMAGE_STATE_WAITING      = "Waiting"
	ALIBABA_IMAGE_STATE_AVAILABLE    = "Available"
	ALIBABA_IMAGE_STATE_UNAVAILABLE  = "Unavailable"
	ALIBABA_IMAGE_STATE_CREATEFAILED = "Createfailed"
	ALIBABA_IMAGE_STATE_DEPRECATED   = "Deprecated"
	ALIBABA_IMAGE_STATE_ERROR        = "Error"

	RESOURCE_TYPE_MYIMAGE = "image"
	IMAGE_TAG_DEFAULT     = "Name"
	IMAGE_TAG_SOURCE_VM   = "CB-VMSNAPSHOT-SOURCEVM-ID"
)

func (myImageHandler AlibabaMyImageHandler) SnapshotVM(snapshotReqInfo irs.MyImageInfo) (irs.MyImageInfo, error) {

	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, snapshotReqInfo.IId.NameId, "SnapshotVM()")
	start := call.Start()

	request := ecs.CreateCreateImageRequest()
	request.Scheme = "https"
	request.RegionId = myImageHandler.Region.Region
	request.InstanceId = snapshotReqInfo.SourceVM.SystemId
	request.ImageName = snapshotReqInfo.IId.NameId
	// Add tags to the request
	myImageTags := []ecs.CreateImageTag{}
	if snapshotReqInfo.TagList != nil && len(snapshotReqInfo.TagList) > 0 {

		for _, myImageTag := range snapshotReqInfo.TagList {
			tag0 := ecs.CreateImageTag{
				Key:   myImageTag.Key,
				Value: myImageTag.Value,
			}
			myImageTags = append(myImageTags, tag0)
		}

	}

	// Add tags for the MyImage
	cbMetaTag := ecs.CreateImageTag{
		Key:   CBMetaDefaultTagName,  //  "cbCat",
		Value: CBMetaDefaultTagValue, // "cbAlibaba",
	}
	myImageTags = append(myImageTags, cbMetaTag)
	cbImageTag := ecs.CreateImageTag{
		Key:   IMAGE_TAG_DEFAULT, // "Name",
		Value: snapshotReqInfo.IId.NameId,
	}
	myImageTags = append(myImageTags, cbImageTag)
	cbSourceVmTag := ecs.CreateImageTag{
		Key:   IMAGE_TAG_SOURCE_VM,
		Value: snapshotReqInfo.SourceVM.SystemId,
	}
	myImageTags = append(myImageTags, cbSourceVmTag)

	request.Tag = &myImageTags

	result, err := myImageHandler.Client.CreateImage(request)

	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.MyImageInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	imageIID := irs.IID{SystemId: result.ImageId}
	// Get the status of the image by ImageId

	// requested status -> expected status, error status
	curStatus, errStatus := WaitForImageStatus(myImageHandler.Client, myImageHandler.Region, imageIID, ALIBABA_IMAGE_STATE_CREATING)
	if errStatus != nil {
		cblogger.Error(errStatus)
		// clean up the image (and its snapshots); if it cannot be deleted, report its ID with the error
		// so that it can be removed in the console (it is not managed by Spider)
		_, deleteErr := myImageHandler.DeleteMyImage(imageIID)
		if deleteErr != nil { // failed to delete the resource created midway
			return irs.MyImageInfo{}, fmt.Errorf("%v; the image %s could not be cleaned up (delete it in the console): %v", errStatus, imageIID.SystemId, deleteErr)
		}
		return irs.MyImageInfo{}, errStatus
	}
	cblogger.Info("==> Current status [%s] of the created image [%s]", imageIID, curStatus)

	myImageInfo, err := myImageHandler.GetMyImage(imageIID)
	return myImageInfo, err

}

/*
*
List images with owner=self
DescribeImages is shared, so isMyImage = true must be passed to tell them apart
*/
func (myImageHandler AlibabaMyImageHandler) ListMyImage() ([]*irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, "MyImage", "ListMyImage()")
	start := call.Start()

	result, err := DescribeImages(myImageHandler.Client, myImageHandler.Region, nil, true)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	calllogger.Info(call.String(hiscallInfo))

	var myImageInfoList []*irs.MyImageInfo
	for _, image := range result {
		myImageInfo, err := ExtractMyImageDescribeInfo(&image)
		if err != nil {
			cblogger.Error(err)
			LoggingError(hiscallInfo, err)
		} else {
			myImageInfoList = append(myImageInfoList, &myImageInfo)
		}
	}
	return myImageInfoList, err
}

func (myImageHandler AlibabaMyImageHandler) GetMyImage(myImageIID irs.IID) (irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, myImageIID.NameId, "GetMyImage()")
	start := call.Start()

	result, err := DescribeImageByImageId(myImageHandler.Client, myImageHandler.Region, myImageIID, true)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)

		return irs.MyImageInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	myImageInfo, err := ExtractMyImageDescribeInfo(&result)
	return myImageInfo, err
}

// MyImage deletion
// A snapshot can be deleted only after the image is deleted:
// - A snapshot that has been used to create custom images cannot be deleted. The snapshot can be deleted only after the created custom images are deleted
// An image cannot be deleted while an instance uses it or while it is being worked on
// A custom image cannot be deleted in the following scenarios:
//
//	The image is being imported. You can go to the Task Logs page in the Elastic Compute Service (ECS) console to cancel the image import task. After the image import task is canceled, you can delete the image. For more information, see Import custom images.
//	The image is being exported. You can go to the Task Logs page in the ECS console to cancel the image export task. After the image export task is canceled, you can delete the image. For more information, see Export a custom image.
//	The image is being used by ECS instances
func (myImageHandler AlibabaMyImageHandler) DeleteMyImage(myImageIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, myImageIID.NameId, "DeleteMyImage()")
	start := call.Start()
	// Delete when the status is available

	// any status: an image being created or whose creation failed is deleted too
	ecsImage, err := describeMyImageAnyStatus(myImageHandler.Client, myImageHandler.Region, myImageIID)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}

	imageStatus := GetImageStatus(ecsImage)

	if imageStatus == "" {

	}

	snapShotIdList := GetSnapShotIdList(ecsImage)

	request := ecs.CreateDeleteImageRequest()
	request.Scheme = "https"
	request.RegionId = myImageHandler.Region.Region
	request.ImageId = myImageIID.SystemId

	response, err := myImageHandler.Client.DeleteImage(request)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// wait until the image is gone: DescribeImages without a status lists only Available images, so
	// query every status, otherwise an image that is no longer Available looks deleted at once
	err = waitUntil("MyImage "+myImageIID.SystemId+" is deleted", myImageDeleteWaitTimeout, myImageDeleteWaitInterval, func() (bool, error) {
		images, err := listMyImagesAnyStatus(myImageHandler.Client, myImageHandler.Region, myImageIID)
		if err != nil {
			return false, err
		}
		return len(images) == 0, nil
	})
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	cblogger.Info("MyImage deleted. requestId =" + response.RequestId)

	// delete the snapshots of the image too; a snapshot used by a custom image can be deleted only after
	// the image is deleted, so retry a while
	var snapshotErrs []error
	for _, snapShotId := range snapShotIdList {
		if snapShotId == "" {
			continue
		}
		var err error
		for i := 1; i <= snapshotDeleteAttempts; i++ {
			if _, err = myImageHandler.DeleteSnapshotBySnapshotID(irs.IID{SystemId: snapShotId}); err == nil {
				break
			}
			if i < snapshotDeleteAttempts {
				cblogger.Warnf("DeleteSnapshot %s failed (attempt %d/%d), retrying: %v", snapShotId, i, snapshotDeleteAttempts, err)
				time.Sleep(snapshotDeleteInterval)
			}
		}
		if err != nil {
			cblogger.Errorf("failed to delete the snapshot [%s] of MyImage [%s]: %v", snapShotId, myImageIID.SystemId, err)
			snapshotErrs = append(snapshotErrs, fmt.Errorf("snapshot %s: %w", snapShotId, err))
			continue
		}
		cblogger.Infof("Snapshot [%s] of MyImage [%s] deleted", snapShotId, myImageIID.SystemId)
	}
	if len(snapshotErrs) > 0 {
		err := fmt.Errorf("the MyImage %s was deleted but its snapshots were not, delete them manually: %w", myImageIID.SystemId, errors.Join(snapshotErrs...))
		LoggingError(hiscallInfo, err)
		return false, err
	}

	return true, nil
}

func ExtractMyImageDescribeInfo(aliMyImage *ecs.Image) (irs.MyImageInfo, error) {
	returnMyImageInfo := irs.MyImageInfo{}

	tagList := []irs.KeyValue{}
	for _, aliTag := range aliMyImage.Tags.Tag {
		sTag := irs.KeyValue{}
		sTag.Key = aliTag.TagKey
		sTag.Value = aliTag.TagValue

		tagList = append(tagList, sTag)
	}
	returnMyImageInfo.TagList = tagList
	//IId	IID 	// {NameId, SystemId}
	//
	//SourceVM IID
	//
	//Status 		MyImageStatus  // Creating | Available | Deleting
	//
	//CreatedTime	time.Time
	//KeyValueList 	[]KeyValue

	returnMyImageInfo.IId.NameId = aliMyImage.ImageName
	returnMyImageInfo.IId.SystemId = aliMyImage.ImageId
	returnMyImageInfo.Status = convertImageStateToMyImageStatus(&aliMyImage.Status)

	sourceVMTag := ""
	for _, tag := range aliMyImage.Tags.Tag {

		//if strings.EqualFold(tag.Key, IMAGE_TAG_SOURCE_VM) {
		if strings.EqualFold(tag.TagKey, IMAGE_TAG_SOURCE_VM) {
			sourceVMTag = tag.TagValue
		}
	}

	returnMyImageInfo.SourceVM.SystemId = sourceVMTag

	createdTime, _ := time.Parse(
		time.RFC3339,
		aliMyImage.CreationTime) // RFC3339 format
	returnMyImageInfo.CreatedTime = createdTime

	keyValueList := []irs.KeyValue{}
	keyValueList = irs.StructToKeyValueList(aliMyImage)

	returnMyImageInfo.KeyValueList = keyValueList

	return returnMyImageInfo, nil
}

// Convert the Alibaba Image state to the CB-Spider MyImage status
func convertImageStateToMyImageStatus(aliImageState *string) irs.MyImageStatus {
	var returnStatus irs.MyImageStatus

	switch *aliImageState {
	case ALIBABA_IMAGE_STATE_CREATING:
		returnStatus = irs.MyImageUnavailable
	case ALIBABA_IMAGE_STATE_AVAILABLE:
		returnStatus = irs.MyImageAvailable // only this is available, the rest is unavailable
	case ALIBABA_IMAGE_STATE_WAITING:
		returnStatus = irs.MyImageUnavailable
	case ALIBABA_IMAGE_STATE_UNAVAILABLE:
		returnStatus = irs.MyImageUnavailable
	case ALIBABA_IMAGE_STATE_CREATEFAILED:
		returnStatus = irs.MyImageUnavailable
	case ALIBABA_IMAGE_STATE_DEPRECATED:
		returnStatus = irs.MyImageUnavailable
	case ALIBABA_IMAGE_STATE_ERROR:
		returnStatus = irs.MyImageUnavailable
	}
	return returnStatus
}

// Return whether the MyImage is Windows
func (myImageHandler AlibabaMyImageHandler) CheckWindowsImage(myImageIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, myImageIID.NameId, "CheckWindowsImage()")
	start := call.Start()

	isWindows := false
	isMyImage := true

	osType, err := DescribeImageOsType(myImageHandler.Client, myImageHandler.Region, myImageIID, isMyImage)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return isWindows, err
	}
	calllogger.Info(call.String(hiscallInfo))

	if osType == "windows" {
		isWindows = true
	}

	return isWindows, nil
}

// Delete the snapshot of the MyImage
// If the specified snapshot ID does not exist, the request is ignored.
// A snapshot that has been used to create custom images cannot be deleted. The snapshot can be deleted only after the created custom images are deleted
func (myImageHandler *AlibabaMyImageHandler) DeleteSnapshotBySnapshotID(snapshotIID irs.IID) (bool, error) {

	request := ecs.CreateDeleteSnapshotRequest()
	request.Scheme = "https"

	request.SnapshotId = snapshotIID.SystemId

	response, err := myImageHandler.Client.DeleteSnapshot(request)
	if err != nil {
		return false, err
	}

	// Wait for deletion (the statusCode of the requestID can be checked via API Gateway: https://www.alibabacloud.com/help/en/log-service/latest/api-gateway)
	cblogger.Info("Snapshot deleted. requestId =" + response.RequestId)

	return true, err
}

func (myImageHandler *AlibabaMyImageHandler) ListIID() ([]*irs.IID, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   myImageHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: "ListIID()",
		CloudOSAPI:   "DescribeImages()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	iidList, err := DescribeImagesIdOnly(myImageHandler.Client, myImageHandler.Region, true)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callogger.Error(call.String(callLogInfo))
		return iidList, err
	}

	return iidList, nil
}

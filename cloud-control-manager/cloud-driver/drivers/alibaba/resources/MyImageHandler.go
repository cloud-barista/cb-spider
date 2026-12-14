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
	// 필수 Req Name
	request.RegionId = myImageHandler.Region.Region
	request.InstanceId = snapshotReqInfo.SourceVM.SystemId
	request.ImageName = snapshotReqInfo.IId.NameId
	// 0717 tag 추가
	// request Tag 추가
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

	// MyImage를 위한 Tag추가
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

	// // TAG에 연관 instanceID set 할 것
	// request.Tag = &[]ecs.CreateImageTag{ // Default Hidden Tags Info
	// 	{
	// 		Key:   CBMetaDefaultTagName,  // "cbCat",
	// 		Value: CBMetaDefaultTagValue, // "cbAlibaba",
	// 	},
	// 	{
	// 		Key:   IMAGE_TAG_DEFAULT, // "Name",
	// 		Value: snapshotReqInfo.IId.NameId,
	// 	},
	// 	{
	// 		Key:   IMAGE_TAG_SOURCE_VM,
	// 		Value: snapshotReqInfo.SourceVM.SystemId,
	// 	},
	// }
	result, err := myImageHandler.Client.CreateImage(request)

	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.MyImageInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	imageIID := irs.IID{SystemId: result.ImageId}
	// ImageId 로 해당 Image의 Status 조회

	// 현재요청 -> 예상상태, 오류상태.
	curStatus, errStatus := WaitForImageStatus(myImageHandler.Client, myImageHandler.Region, imageIID, ALIBABA_IMAGE_STATE_CREATING)
	if errStatus != nil {
		cblogger.Error(errStatus)
		// clean up the image (and its snapshots); if it cannot be deleted, report its ID with the error
		// so that it can be removed in the console (it is not managed by Spider)
		_, deleteErr := myImageHandler.DeleteMyImage(imageIID)
		if deleteErr != nil { // 중간 생성 자원 삭제 실패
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
owner=self인 Image목록 조회
공통으로 DescribeImages를 사용하기 때문에 구분으로 isMyImage = true 로 전송 필요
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
	//cblogger.Debug(myImageInfoList)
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

// MyImage 삭제
// Image 삭제 후 Snapshot 삭제 가능 :
// - A snapshot that has been used to create custom images cannot be deleted. The snapshot can be deleted only after the created custom images are deleted
// Image를 Instance가 사용중이면 삭제 불가. image로 작업중이면 삭제 불가
// A custom image cannot be deleted in the following scenarios:
//
//	The image is being imported. You can go to the Task Logs page in the Elastic Compute Service (ECS) console to cancel the image import task. After the image import task is canceled, you can delete the image. For more information, see Import custom images.
//	The image is being exported. You can go to the Task Logs page in the ECS console to cancel the image export task. After the image export task is canceled, you can delete the image. For more information, see Export a custom image.
//	The image is being used by ECS instances
func (myImageHandler AlibabaMyImageHandler) DeleteMyImage(myImageIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, myImageIID.NameId, "DeleteMyImage()")
	start := call.Start()
	// 상태체크해서 available일 때 삭제
	// imageStatus, err := DescribeImageStatus(myImageHandler.Client, myImageHandler.Region, myImageIID, ALIBABA_IMAGE_STATE_AVAILABLE)
	// if err != nil {
	// 	cblogger.Info("DeleteMyImage : status " + imageStatus)
	// 	return false, err
	// }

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

	// cblogger.Info("DeleteMyImage : status " + imageStatus)
	request := ecs.CreateDeleteImageRequest()
	request.Scheme = "https"
	// 필수 Req Name
	request.RegionId = myImageHandler.Region.Region
	request.ImageId = myImageIID.SystemId

	//cblogger.Debug(request)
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
		//if strings.EqualFold(*tag.Key, IMAGE_TAG_DEFAULT) {
		//	nameTagValue = *tag.Value
		//}

		//if strings.EqualFold(tag.Key, IMAGE_TAG_SOURCE_VM) {
		if strings.EqualFold(tag.TagKey, IMAGE_TAG_SOURCE_VM) {
			//sourceVMTag = tag.Value
			sourceVMTag = tag.TagValue
		}
	}

	returnMyImageInfo.SourceVM.SystemId = sourceVMTag

	createdTime, _ := time.Parse(
		time.RFC3339,
		aliMyImage.CreationTime) // RFC3339형태이므로 해당 시간으로 다시 생성
	returnMyImageInfo.CreatedTime = createdTime

	// 2025-03-13 StructToKeyValueList 사용으로 변경
	keyValueList := []irs.KeyValue{}
	keyValueList = irs.StructToKeyValueList(aliMyImage)
	// keyValueList := []irs.KeyValue{}
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "ImageOwnerAlias", Value: aliMyImage.ImageOwnerAlias})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "IsSelfShared", Value: aliMyImage.IsSelfShared})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "Description", Value: aliMyImage.Description})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "Platform", Value: aliMyImage.Platform})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "ResourceGroupId", Value: aliMyImage.ResourceGroupId})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "Size", Value: strconv.Itoa(aliMyImage.Size)})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "IsSubscribed", Value: strconv.FormatBool(aliMyImage.IsSubscribed)})
	// //keyValueList = append(keyValueList, irs.KeyValue{Key: "architecture", Value: strconv.FormatBool(aliMyImage.)})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "OSName", Value: aliMyImage.OSName})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "OSNameEn", Value: aliMyImage.OSNameEn})

	// keyValueList = append(keyValueList, irs.KeyValue{Key: "Progress", Value: aliMyImage.Progress})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "Usage", Value: aliMyImage.Usage})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "Architecture", Value: aliMyImage.Architecture})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "IsCopied", Value: strconv.FormatBool(aliMyImage.IsCopied)})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "IsSupportCloudinit", Value: strconv.FormatBool(aliMyImage.IsSupportCloudinit)})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "ImageVersion", Value: aliMyImage.ImageVersion})
	// keyValueList = append(keyValueList, irs.KeyValue{Key: "OSType", Value: aliMyImage.OSType})

	returnMyImageInfo.KeyValueList = keyValueList

	return returnMyImageInfo, nil
}

// Alibaba Image state 를 CB-SPIDER MyImage 의 statuf 로 변환
func convertImageStateToMyImageStatus(aliImageState *string) irs.MyImageStatus {
	var returnStatus irs.MyImageStatus

	switch *aliImageState {
	case ALIBABA_IMAGE_STATE_CREATING:
		returnStatus = irs.MyImageUnavailable
	case ALIBABA_IMAGE_STATE_AVAILABLE:
		returnStatus = irs.MyImageAvailable // 이것만 available 나머지는 unavailable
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

// MyImage 의 window 여부 return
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

// MyImage에 대한 snap 삭제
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

	//requestId := response.RequestId

	// 삭제 대기 // API Gateway 이용 requestID에 대한 statusCode 확인 로직 : https://www.alibabacloud.com/help/en/log-service/latest/api-gateway
	cblogger.Info("Snapshot deleted. requestId =" + response.RequestId)

	// snapshot disk도 삭제

	//cblogger.Debug(response)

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

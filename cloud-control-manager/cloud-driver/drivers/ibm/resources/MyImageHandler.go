package resources

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/globalsearchv2"
	"github.com/IBM/platform-services-go-sdk/globaltaggingv1"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// getSnapshotNextHref extracts the "start" cursor from a snapshot list page's Next link.
func getSnapshotNextHref(next *vpcv1.PageLink) (string, error) {
	if next != nil {
		href := *next.Href
		u, err := url.Parse(href)
		if err != nil {
			return "", err
		}
		paramMap, _ := url.ParseQuery(u.RawQuery)
		if paramMap != nil {
			safe := paramMap["start"]
			if safe != nil && len(safe) > 0 {
				return safe[0], nil
			}
		}
	}
	return "", errors.New("NOT NEXT")
}

// getAllSnapshots fetches every snapshot in the account, following pagination.
func getAllSnapshots(vpcService *vpcv1.VpcV1, ctx context.Context) ([]vpcv1.Snapshot, error) {
	options := &vpcv1.ListSnapshotsOptions{}
	result, _, err := vpcService.ListSnapshotsWithContext(ctx, options)
	if err != nil {
		return nil, err
	}

	var allSnapshots []vpcv1.Snapshot
	for {
		allSnapshots = append(allSnapshots, result.Snapshots...)
		nextstr, _ := getSnapshotNextHref(result.Next)
		if nextstr == "" {
			break
		}
		options := &vpcv1.ListSnapshotsOptions{Start: core.StringPtr(nextstr)}
		result, _, err = vpcService.ListSnapshotsWithContext(ctx, options)
		if err != nil {
			return nil, fmt.Errorf("failed to list snapshots during pagination: %w", err)
		}
	}
	return allSnapshots, nil
}

type IbmMyImageHandler struct {
	CredentialInfo idrv.CredentialInfo
	Region         idrv.RegionInfo
	VpcService     *vpcv1.VpcV1
	Ctx            context.Context
	TaggingService *globaltaggingv1.GlobalTaggingV1
	SearchService  *globalsearchv2.GlobalSearchV2
}

const DEV = "-dev-"

// sourceVMUserTagPrefix is the user tag recording the source VM ID on each snapshot of a MyImage.
// IBM snapshots have no source-instance field, so without it the source VM could only be traced
// through the source volume, which is gone once the VM (and its boot volume) is deleted.
const sourceVMUserTagPrefix = "cb-source-vm-id:"

func (myImageHandler *IbmMyImageHandler) SnapshotVM(snapshotReqInfo irs.MyImageInfo) (irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, snapshotReqInfo.IId.NameId, "SnapshotVM()")

	if len(snapshotReqInfo.IId.NameId) > 55 {
		createErr := errors.New(fmt.Sprintf("Failed to SnapshotVM VM. err = MyImage Name ID cannot be longer than 55 characters"))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.MyImageInfo{}, createErr
	}
	if strings.Contains(snapshotReqInfo.IId.NameId, DEV) {
		createErr := errors.New(fmt.Sprintf("Failed to SnapshotVM VM. err = MyImage Name ID cannot include reserved string : %s", DEV))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.MyImageInfo{}, createErr
	}

	attachedDiskList, listAttachedDiskErr := listRawAttachedDiskByVmIID(myImageHandler.VpcService, myImageHandler.Ctx, snapshotReqInfo.SourceVM)
	if listAttachedDiskErr != nil {
		createErr := errors.New(fmt.Sprintf("Failed to SnapshotVM VM. err = %s", listAttachedDiskErr.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.MyImageInfo{}, createErr
	}

	start := call.Start()
	mountIndex := 0
	var createdSnapshotIDs []string
	for _, attachedDisk := range (*attachedDiskList).VolumeAttachments {
		mountIndex++
		snapshotName := fmt.Sprintf("%s%s%d", snapshotReqInfo.IId.NameId, DEV, mountIndex)
		snapshotPrototype := &vpcv1.SnapshotPrototype{
			Name: &snapshotName,
			SourceVolume: &vpcv1.VolumeIdentityByID{
				ID: attachedDisk.Volume.ID,
			},
		}
		if snapshotReqInfo.SourceVM.SystemId != "" {
			snapshotPrototype.UserTags = []string{sourceVMUserTagPrefix + snapshotReqInfo.SourceVM.SystemId}
		}
		createSnapshotOptions := myImageHandler.VpcService.NewCreateSnapshotOptions(snapshotPrototype)
		createdSnapshot, _, createSnapshotErr := myImageHandler.VpcService.CreateSnapshotWithContext(myImageHandler.Ctx, createSnapshotOptions)
		if createSnapshotErr != nil {
			createErr := errors.New(fmt.Sprintf("Failed to SnapshotVM VM. err = %s", createSnapshotErr.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			myImageHandler.deleteSnapshotsBestEffort(createdSnapshotIDs) // do not leave the snapshots of the other volumes
			return irs.MyImageInfo{}, createErr
		}
		if createdSnapshot != nil && createdSnapshot.ID != nil {
			createdSnapshotIDs = append(createdSnapshotIDs, *createdSnapshot.ID)
		}
	}
	LoggingInfo(hiscallInfo, start)

	// get myimage info
	converted, convertErr := myImageHandler.GetMyImage(irs.IID{NameId: snapshotReqInfo.IId.NameId})
	if convertErr != nil {
		createErr := errors.New(fmt.Sprintf("Failed to SnapshotVM VM. err = %s", convertErr.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.MyImageInfo{}, createErr
	}
	snapshot, _, err := myImageHandler.VpcService.GetSnapshotWithContext(myImageHandler.Ctx, &vpcv1.GetSnapshotOptions{ID: &converted.IId.SystemId})
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to get raw info of created SnapshotVM. err = %s", err.Error()))
		cblogger.Error(err.Error())
		LoggingError(hiscallInfo, err)
		return irs.MyImageInfo{}, createErr
	}

	// Attach Tag
	if snapshotReqInfo.TagList != nil && len(snapshotReqInfo.TagList) > 0 {
		if snapshot.CRN == nil {
			createErr := errors.New(fmt.Sprintf("Failed to get created SnapshotVM's CRN"))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.MyImageInfo{}, createErr
		}

		for _, tag := range snapshotReqInfo.TagList {
			err = addTag(myImageHandler.TaggingService, tag, *snapshot.CRN)
			if err != nil {
				createErr := errors.New(fmt.Sprintf("Failed to Attach Tag to SnapshotVM err = %s", err.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
			}
		}
	}

	converted.TagList = snapshotReqInfo.TagList

	return converted, nil
}

func (myImageHandler *IbmMyImageHandler) ListMyImage() ([]*irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, "MYIMAGE", "ListMyImage()")

	start := call.Start()
	snapshots, listSnapshotErr := getAllSnapshots(myImageHandler.VpcService, myImageHandler.Ctx)
	if listSnapshotErr != nil {
		createErr := errors.New(fmt.Sprintf("Failed to List MyImage. err = %s", listSnapshotErr.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return nil, createErr
	}

	groupByImageResult := make(map[string][]vpcv1.Snapshot)
	for _, snapshot := range snapshots {
		if strings.Contains(*snapshot.Name, DEV) {
			groupByKey := strings.Split(*snapshot.Name, DEV)[0]
			groupByImageResult[groupByKey] = append(groupByImageResult[groupByKey], snapshot)
		}
	}

	var myImageInfoList []*irs.MyImageInfo
	tagHandler := IbmTagHandler{
		Region:         myImageHandler.Region,
		CredentialInfo: myImageHandler.CredentialInfo,
		VpcService:     myImageHandler.VpcService,
		Ctx:            myImageHandler.Ctx,
		SearchService:  myImageHandler.SearchService,
	}

	for _, associatedSnapshots := range groupByImageResult {
		myImage, toMyImageErr := myImageHandler.ToISRMyImage(associatedSnapshots)
		if toMyImageErr != nil {
			createErr := errors.New(fmt.Sprintf("Failed to List MyImage. err = %s", toMyImageErr.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return nil, createErr
		}
		// A group without a bootable snapshot is not a MyImage (its boot snapshot is gone): leave it out.
		if myImage.IId.SystemId == "" {
			continue
		}

		// The MyImage CRN is the CRN of its bootable snapshot (SystemId), which is in this group.
		// Passing it skips getCRN(), which lists all snapshots again for every MyImage.
		tags, err := listTagWithKnownCRN(&tagHandler, irs.MYIMAGE, myImage.IId, snapshotCRN(associatedSnapshots, myImage.IId.SystemId))
		if err != nil {
			cblogger.Warn("Failed to get tags of the MyImage (" + myImage.IId.NameId + "). err = " + err.Error())
			myImage.KeyValueList = appendLookupError(myImage.KeyValueList, myImageLookupErrorKey, "failed to get the tags: "+err.Error())
		}

		myImage.TagList = tags

		myImageInfoList = append(myImageInfoList, &myImage)
	}
	LoggingInfo(hiscallInfo, start)

	return myImageInfoList, nil
}

func (myImageHandler *IbmMyImageHandler) GetRawMyImage(myImageIID irs.IID) (*vpcv1.Snapshot, error) {
	snapshots, err := getAllSnapshots(myImageHandler.VpcService, myImageHandler.Ctx)
	if err != nil {
		err = errors.New(fmt.Sprintf("Failed to List MyImage. err = %s", err.Error()))
		return nil, err
	}

	groupByImageResult := make(map[string][]vpcv1.Snapshot)
	for _, snapshot := range snapshots {
		if strings.Contains(*snapshot.Name, DEV) {
			groupByKey := strings.Split(*snapshot.Name, DEV)[0]
			groupByImageResult[groupByKey] = append(groupByImageResult[groupByKey], snapshot)
		}
	}

	var myImage irs.MyImageInfo
	for _, associatedSnapshots := range groupByImageResult {
		myImage, err = myImageHandler.ToISRMyImage(associatedSnapshots)
		if err != nil {
			err = errors.New(fmt.Sprintf("Failed to List MyImage. err = %s", err.Error()))
			return nil, err
		}

		if myImage.IId.NameId == myImageIID.NameId {
			break
		} else if myImage.IId.SystemId == myImageIID.SystemId {
			break
		}
	}

	snapshot, _, err := myImageHandler.VpcService.GetSnapshotWithContext(myImageHandler.Ctx, &vpcv1.GetSnapshotOptions{ID: &myImage.IId.SystemId})
	if err != nil {
		err = errors.New(fmt.Sprintf("Failed to Get MyImage. err = %s", err.Error()))
		return nil, err
	}

	return snapshot, nil
}

func (myImageHandler *IbmMyImageHandler) GetMyImage(myImageIID irs.IID) (irs.MyImageInfo, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, myImageIID.NameId, "GetMyImage()")
	start := call.Start()
	if myImageIID.NameId == "" && myImageIID.SystemId == "" {
		createErr := errors.New(fmt.Sprintf("Failed to get raw info of the MyImage. err = MyImage Name ID or System ID is required"))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.MyImageInfo{}, createErr
	}

	myImageList, err := myImageHandler.ListMyImage()
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to get raw info of the MyImage. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.MyImageInfo{}, createErr
	}

	var myImage *irs.MyImageInfo
	var myImageFound bool
	for _, myImage = range myImageList {
		if myImage.IId.SystemId == myImageIID.SystemId {
			myImageFound = true
			break
		} else if myImage.IId.NameId == myImageIID.NameId {
			myImageFound = true
			break
		}
	}

	if myImageFound {
		// TagList is already filled by ListMyImage() above, so the tags are not listed again.
		return *myImage, nil
	}

	LoggingInfo(hiscallInfo, start)

	return irs.MyImageInfo{}, errors.New(fmt.Sprintf("Failed to Get MyImage. err = MyImage not found"))
}

func (myImageHandler *IbmMyImageHandler) DeleteMyImage(myImageIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, myImageIID.NameId, "DeleteMyImage()")
	start := call.Start()
	if myImageIID.NameId == "" && myImageIID.SystemId == "" {
		delErr := errors.New(fmt.Sprintf("Failed to Delete MyImage. err = MyImage Name ID or System ID is required"))
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}
	if err := myImageHandler.cleanSnapshotByMyImage(myImageIID); err != nil {
		delErr := errors.New(fmt.Sprintf("Failed to Delete MyImage. err = %s", err))
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}
	LoggingInfo(hiscallInfo, start)

	deleteUnusedTags(myImageHandler.TaggingService)

	return true, nil
}

func (myImageHandler *IbmMyImageHandler) ToISRMyImage(snapshotList []vpcv1.Snapshot) (irs.MyImageInfo, error) {
	if len(snapshotList) == 0 {
		return irs.MyImageInfo{}, errors.New("Cannot find MyImage")
	}

	var myImageNameId string
	var myImageSystemId string
	var sourceVmNameId string
	var sourceVmSystemId string
	myImageStatus := irs.MyImageAvailable
	var myImageCreatedTime time.Time
	for _, snapshot := range snapshotList {
		if *snapshot.Bootable == true {
			myImageNameId = strings.Split(*snapshot.Name, DEV)[0]
			myImageSystemId = *snapshot.ID

			getVolumeOptions := vpcv1.GetVolumeOptions{
				ID: snapshot.SourceVolume.ID,
			}
			// The source VM ID recorded at creation (user tag) is kept after the VM is deleted.
			// Older MyImages without the tag fall back to tracing the source volume's current attachment.
			for _, userTag := range snapshot.UserTags {
				if strings.HasPrefix(userTag, sourceVMUserTagPrefix) {
					sourceVmSystemId = strings.TrimPrefix(userTag, sourceVMUserTagPrefix)
					sourceVmNameId = sourceVmSystemId
				}
			}
			if sourceVmSystemId == "" {
				rawSourceVolume, _, getSourceVolumeErr := myImageHandler.VpcService.GetVolumeWithContext(myImageHandler.Ctx, &getVolumeOptions)
				sourceVmNameId = "Deleted"
				sourceVmSystemId = "Deleted"
				if getSourceVolumeErr == nil && len((*rawSourceVolume).VolumeAttachments) != 0 {
					sourceVmNameId = *(*rawSourceVolume).VolumeAttachments[0].Instance.Name
					sourceVmSystemId = *(*rawSourceVolume).VolumeAttachments[0].Instance.ID
				}
			}

			myImageCreatedTime = time.Time(*snapshot.CreatedAt).Local()
		}

		if myImageStatus == irs.MyImageAvailable && getSnapshotStatus(*snapshot.LifecycleState) == irs.MyImageUnavailable {
			myImageStatus = irs.MyImageUnavailable
		}
	}

	return irs.MyImageInfo{
		IId:         irs.IID{NameId: myImageNameId, SystemId: myImageSystemId},
		SourceVM:    irs.IID{NameId: sourceVmNameId, SystemId: sourceVmSystemId},
		Status:      myImageStatus,
		CreatedTime: myImageCreatedTime,
	}, nil
}

func (myImageHandler *IbmMyImageHandler) getMyImageIID(snapshotList []vpcv1.Snapshot) (irs.IID, error) {
	if len(snapshotList) == 0 {
		return irs.IID{}, errors.New("Cannot find MyImage")
	}

	var myImageNameId string
	var myImageSystemId string
	for _, snapshot := range snapshotList {
		if *snapshot.Bootable == true {
			myImageNameId = strings.Split(*snapshot.Name, DEV)[0]
			myImageSystemId = *snapshot.ID
		}

	}

	return irs.IID{NameId: myImageNameId, SystemId: myImageSystemId}, nil
}

func (myImageHandler *IbmMyImageHandler) cleanSnapshotByMyImage(myImageIID irs.IID) error {
	snapshots, listSnapshotErr := getAllSnapshots(myImageHandler.VpcService, myImageHandler.Ctx)
	if listSnapshotErr != nil {
		return listSnapshotErr
	}

	// Resolve the snapshot group by SystemId first: for a registered MyImage the driver
	// NameId is the CSP ID, which never matches the snapshot name prefix, so matching by
	// NameId alone deleted nothing and still reported success.
	myImageNameId := ""
	if myImageIID.SystemId != "" {
		for _, snapshot := range snapshots {
			if *snapshot.ID == myImageIID.SystemId {
				myImageNameId = strings.Split(*snapshot.Name, DEV)[0]
			}
		}
	}
	if myImageNameId == "" {
		myImageNameId = myImageIID.NameId
	}

	if myImageNameId == "" {
		return nil
	}

	// Request the deletion of every snapshot of the MyImage first, then wait for all of them.
	var deleteErrs []error
	var requestedIDs []string
	for _, snapshot := range snapshots {
		parsed := strings.Split(*snapshot.Name, DEV)[0]
		if parsed == myImageNameId {
			deleteSnapshotOptions := vpcv1.DeleteSnapshotOptions{
				ID: snapshot.ID,
			}
			res, err := myImageHandler.VpcService.DeleteSnapshotWithContext(myImageHandler.Ctx, &deleteSnapshotOptions)
			if err != nil {
				if isIbmHTTPNotFound(res) {
					continue // already gone
				}
				deleteErrs = append(deleteErrs, fmt.Errorf("failed to delete snapshot %s: %w", *snapshot.ID, err))
				continue
			}
			requestedIDs = append(requestedIDs, *snapshot.ID)
		}
	}

	// Snapshots are deleted asynchronously ('deleting'); wait until each one is gone (404).
	for _, id := range requestedIDs {
		snapshotID := id
		err := waitUntilIbmResourceGone("snapshot", snapshotID, ibmDeleteWaitTimeout, ibmWaitInterval,
			func() (string, *core.DetailedResponse, error) {
				snapshot, res, err := myImageHandler.VpcService.GetSnapshotWithContext(myImageHandler.Ctx, &vpcv1.GetSnapshotOptions{ID: &snapshotID})
				if err != nil {
					return "", res, err
				}
				return core.StringNilMapper(snapshot.LifecycleState), res, nil
			})
		if err != nil {
			deleteErrs = append(deleteErrs, err)
		}
	}

	return errors.Join(deleteErrs...)
}

func getSnapshotStatus(status string) irs.MyImageStatus {
	switch status {
	case "deleting", "failed", "pending", "suspended", "updating", "waiting":
		return irs.MyImageUnavailable
	case "stable":
		return irs.MyImageAvailable
	default:
		return irs.MyImageUnavailable
	}
}

func (myImageHandler *IbmMyImageHandler) CheckWindowsImage(myImageIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, myImageIID.NameId, "CheckWindowsImage()")
	start := call.Start()
	var getMyImageErr error
	myImage, getMyImageErr := myImageHandler.GetMyImage(myImageIID)
	if getMyImageErr != nil {
		checkWindowsImageErr := errors.New(fmt.Sprintf("Failed to CheckWindowsImage By MyImage. err = %s", getMyImageErr.Error()))
		cblogger.Error(checkWindowsImageErr.Error())
		LoggingError(hiscallInfo, checkWindowsImageErr)
		return false, checkWindowsImageErr
	}
	if myImage.Status != irs.MyImageAvailable {
		checkWindowsImageErr := errors.New(fmt.Sprintf("Failed to CheckWindowsImage By MyImage. err = Source Image status is not Available"))
		cblogger.Error(checkWindowsImageErr.Error())
		LoggingError(hiscallInfo, checkWindowsImageErr)
		return false, checkWindowsImageErr
	}
	rawSnapshot, _, getRawSnapshotErr := myImageHandler.VpcService.GetSnapshotWithContext(myImageHandler.Ctx, &vpcv1.GetSnapshotOptions{ID: &myImage.IId.SystemId})
	if getRawSnapshotErr != nil {
		checkWindowsImageErr := errors.New(fmt.Sprintf("Failed to CheckWindowsImage By MyImage. err = %s", getRawSnapshotErr.Error()))
		cblogger.Error(checkWindowsImageErr.Error())
		LoggingError(hiscallInfo, checkWindowsImageErr)
		return false, checkWindowsImageErr
	}

	isWindows := strings.Contains(strings.ToLower(*rawSnapshot.OperatingSystem.Name), "windows")
	LoggingInfo(hiscallInfo, start)
	return isWindows, nil
}

func (myImageHandler *IbmMyImageHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(myImageHandler.Region, call.MYIMAGE, "MYIMAGE", "ListIID()")

	start := call.Start()
	snapshots, err := getAllSnapshots(myImageHandler.VpcService, myImageHandler.Ctx)
	if err != nil {
		err = errors.New(fmt.Sprintf("Failed to List MyImage. err = %s", err.Error()))
		cblogger.Error(err.Error())
		LoggingError(hiscallInfo, err)
		return make([]*irs.IID, 0), err
	}

	groupByImageResult := make(map[string][]vpcv1.Snapshot)
	for _, snapshot := range snapshots {
		if strings.Contains(*snapshot.Name, DEV) {
			groupByKey := strings.Split(*snapshot.Name, DEV)[0]
			groupByImageResult[groupByKey] = append(groupByImageResult[groupByKey], snapshot)
		}
	}

	var iidList []*irs.IID

	for _, associatedSnapshots := range groupByImageResult {
		myImageIID, err := myImageHandler.getMyImageIID(associatedSnapshots)
		if err != nil {
			err := errors.New(fmt.Sprintf("Failed to List MyImage. err = %s", err.Error()))
			cblogger.Error(err.Error())
			LoggingError(hiscallInfo, err)
			return make([]*irs.IID, 0), err
		}
		// A group without a bootable snapshot is not a MyImage (its boot snapshot is gone): leave it out.
		if myImageIID.SystemId == "" {
			continue
		}

		iidList = append(iidList, &myImageIID)
	}

	LoggingInfo(hiscallInfo, start)

	return iidList, nil
}

// snapshotCRN returns the CRN of the snapshot whose ID is snapshotID in the list, or nil.
func snapshotCRN(snapshots []vpcv1.Snapshot, snapshotID string) *string {
	for _, snapshot := range snapshots {
		if snapshot.ID != nil && *snapshot.ID == snapshotID {
			return snapshot.CRN
		}
	}
	return nil
}

// deleteSnapshotsBestEffort deletes the given snapshots, only logging failures (used for cleanup).
func (myImageHandler *IbmMyImageHandler) deleteSnapshotsBestEffort(snapshotIDs []string) {
	for _, id := range snapshotIDs {
		snapshotID := id
		if _, err := myImageHandler.VpcService.DeleteSnapshotWithContext(myImageHandler.Ctx, &vpcv1.DeleteSnapshotOptions{ID: &snapshotID}); err != nil {
			cblogger.Errorf("Failed to clean up the snapshot [%s] : %v", snapshotID, err)
		}
	}
}

// myImageLookupErrorKey is the KeyValueList key that reports the failed sub-resource lookups of a MyImage.
const myImageLookupErrorKey = "LookupError"

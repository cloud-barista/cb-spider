package resources

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	cbs "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cbs/v20170312"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	cvm "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cvm/v20170312"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"

	tencentError "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
)

func DescribeDisks(client *cbs.Client, diskIIDs []irs.IID) ([]*cbs.Disk, error) {
	var allDisks []*cbs.Disk
	var offset uint64 = 0
	limit := uint64(100)

	for {
		request := cbs.NewDescribeDisksRequest()
		if diskIIDs != nil {
			request.DiskIds = common.StringPtrs([]string{diskIIDs[0].SystemId})
		}
		request.Offset = &offset
		request.Limit = &limit

		response, err := client.DescribeDisks(request)
		if err != nil {
			cblogger.Error(err)
			return nil, err
		}

		allDisks = append(allDisks, response.Response.DiskSet...)
		if response.Response.TotalCount == nil || uint64(len(allDisks)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}

	return allDisks, nil
}

func DescribeDisksByDiskID(client *cbs.Client, diskIID irs.IID) (cbs.Disk, error) {
	var diskIIDList []irs.IID
	diskIIDList = append(diskIIDList, diskIID)

	diskList, err := DescribeDisks(client, diskIIDList)
	if err != nil {
		return cbs.Disk{}, err
	}

	if len(diskList) == 0 {
		return cbs.Disk{}, fmt.Errorf("disk %s not found", diskIID.SystemId)
	}
	if len(diskList) != 1 {
		return cbs.Disk{}, errors.New("search failed")
	}

	return *diskList[0], nil
}

// WaitForDelete waits until the image is no longer listed. It succeeds only when the image is gone.
func WaitForDelete(client *cvm.Client, imageIID irs.IID) (bool, error) {
	err := waitUntil("the deletion of the image "+imageIID.SystemId, deleteWaitTimeout, deleteWaitInterval, func() (bool, error) {
		imageList, err := DescribeImages(client, []irs.IID{imageIID}, nil)
		if err != nil {
			if isTencentNotFoundError(err) {
				return true, nil
			}
			return false, err
		}
		for _, image := range imageList {
			if image != nil && image.ImageId != nil && *image.ImageId == imageIID.SystemId {
				return false, nil
			}
		}
		return true, nil
	})
	if err != nil {
		cblogger.Error(err)
		return false, err
	}
	cblogger.Info("Image deletion is complete and stops waiting.")
	return true, nil
}

func WaitForDone(client *cbs.Client, diskIID irs.IID, status string) (string, error) {

	waitStatus := status

	curRetryCnt := 0
	maxRetryCnt := 120
	for {
		request := cbs.NewDescribeDisksRequest()

		request.DiskIds = common.StringPtrs([]string{diskIID.SystemId})

		response, errStatus := client.DescribeDisks(request)
		if errStatus != nil || len(response.Response.DiskSet) == 0 {
			cblogger.Errorf("DescribeDisks failed or returned no disk for %s: %v", diskIID.SystemId, errStatus)
			curRetryCnt++
			if curRetryCnt > maxRetryCnt {
				return "Failed", errors.New("DescribeDisks for [" + diskIID.SystemId + "] kept failing; giving up after " + strconv.Itoa(maxRetryCnt) + " retries")
			}
			time.Sleep(time.Second * 1)
			continue
		}

		curStatus := *response.Response.DiskSet[0].DiskState

		cblogger.Info("===>Disk Status : ", curStatus)

		if curStatus == waitStatus {
			cblogger.Infof("===>Suspends standby because disk state is [%s].", curStatus)
			break
		}

		curRetryCnt++
		cblogger.Infof("Disk status is not [%s] and climate lookup is performed in 1 second.", waitStatus)
		time.Sleep(time.Second * 1)
		if curRetryCnt > maxRetryCnt {
			cblogger.Errorf("Waiting for a long time (%d seconds) does not change the disk status value to [%s] and forces it to stop.", maxRetryCnt, waitStatus)
			return "Failed", errors.New("After waiting a long time, the status of the created disk does not change to [" + waitStatus + "] and it is interrupted.")
		}
	}

	return waitStatus, nil
}

func AttachDisk(client *cbs.Client, diskIID irs.IID, ownerVM irs.IID) (irs.DiskInfo, error) {
	request := cbs.NewAttachDisksRequest()

	request.InstanceId = common.StringPtr(ownerVM.SystemId)
	request.DiskIds = common.StringPtrs([]string{diskIID.SystemId})

	_, err := client.AttachDisks(request)
	if err != nil {
		cblogger.Error(err)
		return irs.DiskInfo{}, err
	}

	return irs.DiskInfo{}, nil
}

func DescribeImages(client *cvm.Client, myImageIIDs []irs.IID, imageTypes []string) ([]*cvm.Image, error) {
	request := cvm.NewDescribeImagesRequest()

	if myImageIIDs != nil {
		request.ImageIds = common.StringPtrs([]string{myImageIIDs[0].SystemId})
	} else {
		if imageTypes != nil && len(imageTypes) > 0 {
			request.Filters = []*cvm.Filter{
				{
					Name:   common.StringPtr("image-type"),
					Values: common.StringPtrs(imageTypes),
				},
			}
		}
	}

	// DescribeImages returns 20 images by default: read every page (at most 100 per page),
	// so a list with more images is not cut short.
	var offset uint64 = 0
	limit := uint64(100)
	var imageSet []*cvm.Image
	for {
		request.Offset = &offset
		request.Limit = &limit
		response, err := client.DescribeImages(request)
		if err != nil {
			cblogger.Error(err)
			return nil, err
		}
		imageSet = append(imageSet, response.Response.ImageSet...)
		if len(response.Response.ImageSet) == 0 || response.Response.TotalCount == nil ||
			int64(len(imageSet)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}

	return imageSet, nil
}

// imageTypes : PUBLIC_IMAGE, SHARED_IMAGE, PRIVATE_IMAGE
func DescribeImagesByID(client *cvm.Client, myImageIID irs.IID, imageTypes []string) (cvm.Image, error) {
	var myImageIIDList []irs.IID
	myImageIIDList = append(myImageIIDList, myImageIID)

	myImageList, err := DescribeImages(client, myImageIIDList, imageTypes)
	if err != nil {
		return cvm.Image{}, err
	}

	if len(myImageList) == 0 {
		return cvm.Image{}, fmt.Errorf("image %s not found", myImageIID.SystemId)
	}
	if len(myImageList) != 1 {
		return cvm.Image{}, errors.New("search failed")
	}

	return *myImageList[0], nil
}

func DescribeImageStatus(client *cvm.Client, imageIID irs.IID, imageTypes []string) (string, error) {
	cvmImage, err := DescribeImagesByID(client, imageIID, imageTypes)
	if err != nil {
		return "", err
	}

	status := *cvmImage.ImageState

	return status, nil
}

func GetSnapshotIdsFromImage(myImage cvm.Image) []string {
	var snapshotIds []string

	for _, snapshot := range myImage.SnapshotSet {
		snapshotId := *snapshot.SnapshotId
		snapshotIds = append(snapshotIds, snapshotId)
	}
	return snapshotIds
}

func DescribeSnapshotByID(client *cbs.Client, snapshotIID irs.IID) (cbs.Snapshot, error) {
	request := cbs.NewDescribeSnapshotsRequest()
	request.SnapshotIds = common.StringPtrs([]string{snapshotIID.SystemId})

	response, err := client.DescribeSnapshots(request)
	if err != nil {
		return cbs.Snapshot{}, err
	}

	if len(response.Response.SnapshotSet) == 0 {
		return cbs.Snapshot{}, fmt.Errorf("snapshot %s not found", snapshotIID.SystemId)
	}
	if len(response.Response.SnapshotSet) != 1 {
		return cbs.Snapshot{}, errors.New("search failed")
	}

	return *response.Response.SnapshotSet[0], nil
}

func DescribeSnapshotStatus(client *cbs.Client, snapshotIID irs.IID) (string, error) {
	snapshot, err := DescribeSnapshotByID(client, snapshotIID)
	if err != nil {
		return "", err
	}

	status := *snapshot.SnapshotState

	return status, nil
}

// Extract the OS type from the image
// "OsName": "TencentOS Server 3.1 (TK4)",
// "Platform": "TencentOS",
func GetOsType(cvmImage cvm.Image) string {
	cblogger.Info("OsName,", *cvmImage.Platform)
	return *cvmImage.Platform
}

// ListOrgRegion
func DescribeRegions(client *cvm.Client) (*cvm.DescribeRegionsResponse, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   client.GetRegion(),
		ResourceType: call.REGIONZONE,
		ResourceName: "",
		CloudOSAPI:   "DescribeRegions()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	inputRegions := cvm.NewDescribeRegionsRequest()

	callLogStart := call.Start()
	responseRegions, err := client.DescribeRegions(inputRegions)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	if _, ok := err.(*tencentError.TencentCloudSDKError); ok {
		cblogger.Error(err)
		return nil, err
	}

	return responseRegions, nil
}

// ListOrgZone: the client already holds the region
func DescribeZones(client *cvm.Client) (*cvm.DescribeZonesResponse, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   client.GetRegion(),
		ResourceType: call.REGIONZONE,
		ResourceName: "",
		CloudOSAPI:   "DescribeZones()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	inputZones := cvm.NewDescribeZonesRequest()

	callLogStart := call.Start()
	responseZones, err := client.DescribeZones(inputZones)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	if _, ok := err.(*tencentError.TencentCloudSDKError); ok {
		cblogger.Error(err)
		return nil, err
	}

	return responseZones, nil
}

// List subnets by VPC
func ListSubnet(client *vpc.Client, reqVpcId string) ([]irs.SubnetInfo, error) {
	cblogger.Infof("reqVpcId : [%s]", reqVpcId)
	var arrSubnetInfoList []irs.SubnetInfo

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   client.GetRegion(),
		ResourceType: call.VPCSUBNET,
		ResourceName: "ListSubnet - VpcId:" + reqVpcId,
		CloudOSAPI:   "DescribeSubnets()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	var subnetSet []*vpc.Subnet
	var offset uint64 = 0
	limit := uint64(100)

	callLogStart := call.Start()
	for {
		request := vpc.NewDescribeSubnetsRequest()
		request.Filters = []*vpc.Filter{
			&vpc.Filter{
				Name:   common.StringPtr("vpc-id"),
				Values: common.StringPtrs([]string{reqVpcId}),
			},
		}
		request.Offset = common.StringPtr(strconv.FormatUint(offset, 10))
		request.Limit = common.StringPtr(strconv.FormatUint(limit, 10))

		response, err := client.DescribeSubnets(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callogger.Info(call.String(callLogInfo))
			cblogger.Error(err)
			return nil, err
		}

		subnetSet = append(subnetSet, response.Response.SubnetSet...)
		if response.Response.TotalCount == nil || uint64(len(subnetSet)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	for _, curSubnet := range subnetSet {
		cblogger.Infof("[%s] Check Subnet Information", *curSubnet.SubnetId)
		resSubnetInfo := irs.SubnetInfo{
			IId:       irs.IID{SystemId: *curSubnet.SubnetId, NameId: *curSubnet.SubnetName},
			IPv4_CIDR: *curSubnet.CidrBlock,
			Zone:      *curSubnet.Zone,
			//Status:    *subnetInfo.State,
		}

		keyValueList := []irs.KeyValue{
			{Key: "VpcId", Value: *curSubnet.VpcId},
			{Key: "IsDefault", Value: strconv.FormatBool(*curSubnet.IsDefault)},
			{Key: "AvailabilityZone", Value: *curSubnet.Zone},
		}
		resSubnetInfo.KeyValueList = keyValueList
		arrSubnetInfoList = append(arrSubnetInfoList, resSubnetInfo)
	}

	return arrSubnetInfoList, nil
}

// Get a single subnet
func GetSubnet(client *vpc.Client, reqVpcId string, reqSubnetId string) (irs.SubnetInfo, error) {
	resultSubnetInfo := irs.SubnetInfo{}
	subnetList, err := ListSubnet(client, reqVpcId)
	if err != nil {
		return resultSubnetInfo, err
	}

	for _, curSubnet := range subnetList {
		if curSubnet.IId.SystemId == reqSubnetId {
			return curSubnet, nil
		}
	}

	// return a not-found error if missing
	return resultSubnetInfo, errors.New("cannot find the subnet")
}

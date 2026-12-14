// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by zephy@mz.co.kr, 2019.09.

package resources

import (
	"strconv"
	"strings"

	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AlibabaImageHandler struct {
	Region idrv.RegionInfo
	Client *ecs.Client
}

func (imageHandler *AlibabaImageHandler) CreateImage(imageReqInfo irs.ImageReqInfo) (irs.ImageInfo, error) {
	cblogger.Info("Start CreateImage : ", imageReqInfo)

	request := ecs.CreateCreateImageRequest()
	request.Scheme = "https"

	request.ImageName = imageReqInfo.IId.NameId // ImageName
	request.Tag = &[]ecs.CreateImageTag{        // Default Hidden Tags Info
		{
			Key:   CBMetaDefaultTagName,  // "cbCat",
			Value: CBMetaDefaultTagValue, // "cbAlibaba",
		},
	}

	// Request parameter priority: InstanceId, DiskDeviceMapping, SnapshotId

	// Check Image Exists

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: imageReqInfo.IId.SystemId,
		CloudOSAPI:   "CreateImage()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	// Creates a new custom Image with the given name
	result, err := imageHandler.Client.CreateImage(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Errorf("Unable to create Image: %s, %v.", imageReqInfo.IId.NameId, err)
		return irs.ImageInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("Created Image %q %s\n %s\n", result.ImageId, imageReqInfo.IId.NameId, result.RequestId)
	cblogger.Debug(result)

	/*
		ImageInfo := irs.ImageInfo{
			Id:          result.ImageId,
			Name:        *imageReqInfo.ImageName,
		}
	*/

	// Return the Image info after getting it
	imageInfo, err := imageHandler.GetImage(imageReqInfo.IId)
	if err != nil {
		return irs.ImageInfo{}, err
	}

	return imageInfo, nil
}

func (imageHandler *AlibabaImageHandler) ListImage() ([]*irs.ImageInfo, error) {
	cblogger.Debug("Start")
	var imageInfoList []*irs.ImageInfo

	request := ecs.CreateDescribeImagesRequest()
	request.Scheme = "https"

	request.Status = "Available"
	request.ActionType = "*"
	if CBPageOn {
		request.PageNumber = requests.NewInteger(CBPageNumber)
		request.PageSize = requests.NewInteger(CBPageSize)
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: "ListImage()",
		CloudOSAPI:   "DescribeImages()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	var totalCount = 0
	curPage := CBPageNumber
	for {
		result, err := imageHandler.Client.DescribeImages(request)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Errorf("Unable to get Images, %v", err)
			return nil, err
		}
		callogger.Info(call.String(callLogInfo))

		for _, cur := range result.Images.Image {
			cblogger.Debugf("[%s] Processing image information", cur.ImageId)
			imageInfo := ExtractImageDescribeInfo(&cur)
			imageInfoList = append(imageInfoList, &imageInfo)
		}

		if CBPageOn {
			totalCount = len(imageInfoList)
			cblogger.Infof("Total number of images across CSP: [%d] - Current page: [%d] - Accumulated result count: [%d]", result.TotalCount, curPage, totalCount)
			if totalCount >= result.TotalCount {
				break
			}
			curPage++
			request.PageNumber = requests.NewInteger(curPage)
		} else {
			break
		}
	}
	return imageInfoList, nil
}

func extractOsPlatform(image *ecs.Image) irs.OSPlatform {
	// Ubuntu
	// Rocky Linux
	// Debian
	// Aliyun
	// AlmaLinux
	// CentOS Stream
	// Windows Server 2025
	// Freebsd
	// Anolis
	// openSUSE
	// Gentoo
	platformInfo := image.Platform
	osPlatform := irs.PlatformNA

	lowerCasePlatformInfo := strings.ToLower(platformInfo)

	if strings.Contains(lowerCasePlatformInfo, "windows") {
		osPlatform = irs.Windows
	} else if strings.Contains(lowerCasePlatformInfo, "ubuntu") ||
		strings.Contains(lowerCasePlatformInfo, "rocky") ||
		strings.Contains(lowerCasePlatformInfo, "debian") ||
		strings.Contains(lowerCasePlatformInfo, "aliyun") ||
		strings.Contains(lowerCasePlatformInfo, "almalinux") ||
		strings.Contains(lowerCasePlatformInfo, "centos") ||
		strings.Contains(lowerCasePlatformInfo, "freebsd") ||
		strings.Contains(lowerCasePlatformInfo, "anolis") ||
		strings.Contains(lowerCasePlatformInfo, "opensuse") ||
		strings.Contains(lowerCasePlatformInfo, "gentoo") {
		osPlatform = irs.Linux_UNIX
	}
	return osPlatform
}

func extractOsArchitecture(image *ecs.Image) irs.OSArchitecture {

	architectureInfo := image.Architecture
	osArchitecture := irs.ArchitectureNA

	lowerCaseArchitectureInfo := strings.ToLower(architectureInfo)

	if strings.Contains(lowerCaseArchitectureInfo, "x86_64") {
		osArchitecture = irs.X86_64
	} else if strings.Contains(lowerCaseArchitectureInfo, "arm64") {
		osArchitecture = irs.ARM64
	} else if strings.Contains(lowerCaseArchitectureInfo, "arm64_mac") {
		osArchitecture = irs.ARM64_MAC
	} else if strings.Contains(lowerCaseArchitectureInfo, "x86_32") || strings.Contains(lowerCaseArchitectureInfo, "i386") {
		osArchitecture = irs.X86_32
	} else if strings.Contains(lowerCaseArchitectureInfo, "x86_32_mac") {
		osArchitecture = irs.X86_32_MAC
	} else if strings.Contains(lowerCaseArchitectureInfo, "x86_64_mac") {
		osArchitecture = irs.X86_64_MAC
	}

	return osArchitecture
}

// https://pkg.go.dev/github.com/aliyun/alibaba-cloud-sdk-go/services/ecs?tab=doc#Image
// package ecs v1.61.170 Latest Published: Apr 30, 2020
// Extract the Image info
func ExtractImageDescribeInfo(image *ecs.Image) irs.ImageInfo {
	cblogger.Debug(image)

	imageInfo := irs.ImageInfo{
		// 2025-01-18: Postpone the deprecation of IID, so revoke IID changes.
		IId: irs.IID{NameId: image.ImageId, SystemId: image.ImageId},
		// //Name:    image.ImageName,
		// Status:  image.Status,
		// GuestOS: image.OSNameEn,
		Name:           image.ImageName,
		OSArchitecture: extractOsArchitecture(image),
		OSPlatform:     extractOsPlatform(image),
		OSDistribution: image.OSNameEn,
		OSDiskType:     "NA",
		OSDiskSizeGB:   strconv.Itoa(image.Size),
		ImageStatus:    irs.ImageStatus(image.Status),
		KeyValueList:   irs.StructToKeyValueList(image),
	}

	return imageInfo
}

func (imageHandler *AlibabaImageHandler) GetImage(imageIID irs.IID) (irs.ImageInfo, error) {
	cblogger.Infof("imageID : ", imageIID.SystemId)

	// request.ImageId = imageIID.SystemId

	// // logger for HisCall
	// callogger := call.GetLogger("HISCALL")
	// callLogInfo := call.CLOUDLOGSCHEMA{
	// 	CloudOS:      call.ALIBABA,
	// 	RegionZone:   imageHandler.Region.Zone,
	// 	ResourceType: call.VMIMAGE,
	// 	ResourceName: imageIID.SystemId,
	// 	CloudOSAPI:   "DescribeImages()",
	// 	ElapsedTime:  "",
	// 	ErrorMSG:     "",
	// }

	result, err := DescribeImageByImageId(imageHandler.Client, imageHandler.Region, imageIID, false)

	if err != nil {
		return irs.ImageInfo{}, err
	}

	imageInfo := ExtractImageDescribeInfo(&result)

	return imageInfo, nil
}

func (imageHandler *AlibabaImageHandler) GetImageN(Name string) (irs.ImageInfo, error) {
	cblogger.Infof("imageId : ", Name)

	result, err := DescribeImageByImageName(imageHandler.Client, imageHandler.Region, Name, false)

	if err != nil {
		return irs.ImageInfo{}, err
	}

	imageInfo := ExtractImageDescribeInfo(&result)

	return imageInfo, nil
}

func (imageHandler *AlibabaImageHandler) DeleteImage(imageIID irs.IID) (bool, error) {
	cblogger.Infof("DeleteImage : [%s]", imageIID.SystemId)
	// Delete the Image by Id

	request := ecs.CreateDeleteImageRequest()
	request.Scheme = "https"

	//request.ImageId = to.StringPtr(imageID)
	request.ImageId = imageIID.SystemId
	// request.Force = requests.NewBoolean(true)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: imageIID.SystemId,
		CloudOSAPI:   "DeleteImage()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	result, err := imageHandler.Client.DeleteImage(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(result)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Errorf("Unable to delete Image: %s, %v.", imageIID.SystemId, err)
		return false, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("Successfully deleted %q Image\n", imageIID.SystemId)

	return true, nil
}

// Whether it is a Windows OS
func (imageHandler *AlibabaImageHandler) CheckWindowsImage(imageIID irs.IID) (bool, error) {
	isWindows := false
	isMyImage := false

	osType, err := DescribeImageOsType(imageHandler.Client, imageHandler.Region, imageIID, isMyImage)

	if err != nil {
		return isWindows, err
	}

	if osType == "windows" {
		isWindows = true
	}
	cblogger.Info("isWindows = ", isWindows)
	return isWindows, nil
}

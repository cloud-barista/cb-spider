// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// program by ysjeon@mz.co.kr, 2019.07.
// modify by devunet@mz.co.kr, 2019.11.

package resources

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
	compute "google.golang.org/api/compute/v1"
)

type GCPImageHandler struct {
	Region     idrv.RegionInfo
	Ctx        context.Context
	Client     *compute.Service
	Credential idrv.CredentialInfo
}

var arrImageProjectList = []string{
	"gce-uefi-images", // Images that support Shielded VM

	// General OS images
	"almalinux-cloud",
	"centos-cloud",
	"cos-cloud",
	"coreos-cloud",
	"debian-cloud",
	"fedora-coreos-cloud",
	"oracle-linux-cloud",
	"rhel-cloud",
	"rhel-sap-cloud",
	"rocky-linux-cloud",
	"suse-cloud",
	"suse-sap-cloud",
	"ubuntu-os-cloud",
	"ubuntu-os-pro-cloud",
	"windows-cloud",
	"windows-sql-cloud",

	// GPU / HPC / ML images
	"cloud-hpc-image-public",
	"deeplearning-platform-release",
	"ml-images",
	"rocky-linux-accelerator-cloud",
	"ubuntu-os-accelerator-images",
}

// CreateImage is not implemented: GCP can list only images created by the user (no public images),
// and an image insert needs name, sourceDisk or sourceImage, and storageLocations.
func (imageHandler *GCPImageHandler) CreateImage(imageReqInfo irs.ImageReqInfo) (irs.ImageInfo, error) {
	return irs.ImageInfo{}, errors.New("Feature not implemented.")
}

// ListImage converts the listed images to CB form directly, since a per-name lookup is too slow.
// Filter "NOT deprecated:*": an image with deprecated set has been replaced by another image, e.g.
//
//	      "deprecated": {
//				"state": "DEPRECATED",
//				"replacement": "https://www.googleapis.com/compute/v1/projects/ubuntu-os-cloud/global/images/ubuntu-2204-jammy-v20241218"
//			 },
func (imageHandler *GCPImageHandler) ListImage() ([]*irs.ImageInfo, error) {
	cblogger.Debug("Retrieve All VM Images")

	//https://cloud.google.com/compute/docs/images

	var imageList []*irs.ImageInfo

	cnt := 0
	nextPageToken := ""
	var req *compute.ImagesListCall
	var res *compute.ImageList
	var err error
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: "",
		CloudOSAPI:   "List()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	for _, projectId := range arrImageProjectList {
		cblogger.Infof("Processing image list owned by [%s] project", projectId)

		filter := "NOT deprecated:*" // an item with deprecated set has been replaced by another image
		// First call
		req = imageHandler.Client.Images.List(projectId).Filter(filter)
		res, err = req.Do()
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			cblogger.Errorf("Failed to retrieve image list owned by [%s] project!", projectId)
			cblogger.Error(err)
			return nil, err
		}

		nextPageToken = res.NextPageToken
		cblogger.Debug("NextPageToken : ", nextPageToken)

		// Iterate from the current page to the last page
		for {
			for _, item := range res.Items {
				cnt++
				if cblogger.Level.String() == "debug" {
					cblogger.Debug(item)
				}
				info := mappingImageInfo(item)
				imageList = append(imageList, &info)
			}

			// Call the next page if there is one
			if nextPageToken != "" {
				res, err = req.PageToken(nextPageToken).Do()
				if err != nil {
					// res is nil on an error: stop instead of dereferencing it.
					cblogger.Error(err)
					callLogInfo.ErrorMSG = err.Error()
					callogger.Info(call.String(callLogInfo))
					return nil, err
				}
				nextPageToken = res.NextPageToken
				cblogger.Debug("NextPageToken : ", nextPageToken)
			} else {
				break
			}
		}
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	return imageList, nil
}

// GcpImageInfo holds what is needed to create a VM from an image and to build the CB result
type GcpImageInfo struct {
	ImageUrl string //for CB(VM Start)
	Name     string //for CB
	GuestOS  string //for CB (Item.Family)
	Status   string //for CB

	ProjectId string //for image api call
	//Id        uint64 //for image api call
	Id string

	SourceType  string //for keyValue
	SourceImage string //for keyValue
	SelfLink    string //for keyValue
	Family      string //for keyValue
}

// ConvertGcpImageInfoToCbImageInfo converts the fetched info to CB form directly to avoid extra GCP calls.
func (imageHandler *GCPImageHandler) ConvertGcpImageInfoToCbImageInfo(imageInfo GcpImageInfo) irs.ImageInfo {
	cblogger.Debug(imageInfo)
	if cblogger.Level.String() == "debug" {
		cblogger.Debug(imageInfo)
	}

	cbImageInfo := irs.ImageInfo{
		IId: irs.IID{
			NameId:   imageInfo.Name,
			SystemId: imageInfo.Name,
		},

		KeyValueList: []irs.KeyValue{
			{"Name", imageInfo.Name},
			{"Id", imageInfo.Id},
			{"ImageUrl", imageInfo.ImageUrl},
			{"SourceImage", imageInfo.SourceImage}, // Use SourceImage or SelfLink when creating a VM
			{"SourceType", imageInfo.SourceType},
			{"SelfLink", imageInfo.SelfLink},
			{"Family", imageInfo.Family},
			{"ProjectId", imageInfo.ProjectId},
		},
	}

	return cbImageInfo
}

// GetImage looks up an image by URL (#239).
// projectId and name are extracted from the given URL.
func (imageHandler *GCPImageHandler) GetImage(imageIID irs.IID) (irs.ImageInfo, error) {
	cblogger.Debug(imageIID)

	//"https://www.googleapis.com/compute/v1/projects/ubuntu-os-cloud/global/images/ubuntu-minimal-1804-bionic-v20200415"
	projectId := ""
	imageName := ""

	arrLink := strings.Split(imageIID.SystemId, "/")
	if len(arrLink) > 0 {
		imageName = arrLink[len(arrLink)-1]
		for pos, item := range arrLink {
			if strings.EqualFold(item, "projects") {
				projectId = arrLink[pos+1]
				break
			}
		}
	}
	cblogger.Infof("projectId : [%s] / imageName : [%s]", projectId, imageName)
	if projectId == "" {
		return irs.ImageInfo{}, errors.New("ProjectId information not found in URL.")
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: imageIID.SystemId,
		CloudOSAPI:   "Images.Get()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	image, err := imageHandler.Client.Images.Get(projectId, imageName).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.ImageInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))
	imageInfo := mappingImageInfo(image)
	return imageInfo, nil
}

// getImage by name
//
// ubuntu-1204-precise-v20141031 // OBSOLETE  -> rejected, error
// ubuntu-1804-bionic-v20220505 //DEPRECATED -> create but worning
// ubuntu-2204-jammy-v20241218 // ACTIVE
func (imageHandler *GCPImageHandler) GetImageN(imageName string) (irs.ImageInfo, error) {
	projectId := ""
	imageInfo := irs.ImageInfo{}

	cblogger.SetLevel(logrus.InfoLevel)

	targetOs := strings.Split(imageName, "-")[0]
	cblogger.Debug("targetOs = ", targetOs)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: imageName,
		CloudOSAPI:   "Images.Get()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	// ubuntu, window ....
	for _, imgageProjectId := range arrImageProjectList {
		if strings.Contains(imgageProjectId, targetOs) {
			projectId = imgageProjectId
			break
		}
	}
	cblogger.Debug("projectId = ", projectId)
	// if found
	if projectId != "" {
		gcpImage, err := imageHandler.Client.Images.Get(projectId, imageName).Do()
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			cblogger.Info("try to get image by projectId ", projectId)
		}

		if gcpImage != nil {
			imageInfo = mappingImageInfo(gcpImage)
			return imageInfo, nil
		}
	}

	cblogger.Info("image not found at specific project url. try all project.")
	// if not. query all
	for _, imgageProjectId := range arrImageProjectList {
		gcpImage, err := imageHandler.Client.Images.Get(imgageProjectId, imageName).Do()
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			cblogger.Info("try to get image by all projectId ", projectId)
			continue
		}
		imageInfo = mappingImageInfo(gcpImage)
		return imageInfo, nil
	}

	// not found Image
	return imageInfo, errors.New("Image not found." + imageName)

}

// GetImageByUrl looks up an image in the full list (#239).
// Use it when GetImage cannot find the image.
func (imageHandler *GCPImageHandler) GetImageByUrl(imageIID irs.IID) (irs.ImageInfo, error) {
	cblogger.Debug(imageIID)

	// Look up the image info
	gcpImageInfo, err := imageHandler.FindImageInfo(imageIID.SystemId)
	if err != nil {
		cblogger.Error(err)
		return irs.ImageInfo{}, err
	}
	cblogger.Debug(gcpImageInfo)
	return imageHandler.ConvertGcpImageInfoToCbImageInfo(gcpImageInfo), nil
}

// TODO: public images cannot be deleted; decide how to handle them
func (imageHandler *GCPImageHandler) DeleteImage(imageIID irs.IID) (bool, error) {

	// Look up the image info
	gcpImageInfo, err := imageHandler.FindImageInfo(imageIID.SystemId)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	projectId := gcpImageInfo.ProjectId
	imageId := gcpImageInfo.Id

	//res, err := imageHandler.Client.Images.Delete(projectId, imageIID.SystemId).Do()
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: imageIID.SystemId,
		CloudOSAPI:   "CreateVpc()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	res, err := imageHandler.Client.Images.Delete(projectId, imageId).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return false, err
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Debug(res)
	return true, err
}

// FindImageInfo returns the image info for the given image URL (#239).
// https://cloud.google.com/compute/docs/images
// TODO: ProjectId should be passed for efficiency, but only the image URL is given, so all projects are searched.
func (imageHandler *GCPImageHandler) FindImageInfo(reqImageName string) (GcpImageInfo, error) {
	cblogger.Infof("Finding information for [%s] image", reqImageName)

	//https://cloud.google.com/compute/docs/images
	arrImageProjectList := []string{

		"gce-uefi-images", // Images that support Shielded VM

		// Images that do not support Shielded VM
		"centos-cloud",
		"cos-cloud",
		"coreos-cloud",
		"debian-cloud",
		"rhel-cloud",
		"rhel-sap-cloud",
		"suse-cloud",
		"suse-sap-cloud",
		"ubuntu-os-cloud",
		"windows-cloud",
		"windows-sql-cloud",
	}

	cnt := 0
	imageInfo := GcpImageInfo{}
	nextPageToken := ""
	var req *compute.ImagesListCall
	var res *compute.ImageList
	var err error
	for _, projectId := range arrImageProjectList {
		cblogger.Infof("Processing retrieval of image list owned by [%s] project", projectId)

		// First call
		req = imageHandler.Client.Images.List(projectId)

		res, err = req.Do()
		if err != nil {
			cblogger.Errorf("Failed to retrieve image list owned by [%s] project!", projectId)
			cblogger.Error(err)
			return GcpImageInfo{}, err
		}

		nextPageToken = res.NextPageToken
		cblogger.Info("NestPageToken : ", nextPageToken)

		// Iterate from the current page to the last page
		for {
			// Find the data
			for _, item := range res.Items {
				cnt++

				// Compare SelfLink only, since lookup is URL based
				if strings.EqualFold(reqImageName, item.SelfLink) {

					if item.SelfLink == "" {
						cblogger.Errorf("Found information for the requested [%s] image, but Image URL [SelfLink] information is missing.", reqImageName)
						return GcpImageInfo{}, errors.New("Not Found : [" + reqImageName + "] Image information does not contain URL information.")
					}
					imageInfo.Id = strconv.FormatUint(item.Id, 10)
					imageInfo.ImageUrl = item.SelfLink // item.SourceImage holds the name, not the URL, so use SelfLink only

					imageInfo.GuestOS = item.Family
					imageInfo.Status = item.Status

					imageInfo.Name = item.SelfLink // Name is the URL (#239)
					imageInfo.SourceImage = item.SourceImage
					imageInfo.SourceType = item.SourceType
					imageInfo.SelfLink = item.SelfLink
					imageInfo.Family = item.Family
					imageInfo.ProjectId = projectId

					return imageInfo, nil
				}
			}

			// Call the next page if there is one
			if nextPageToken != "" {
				res, err = req.PageToken(nextPageToken).Do()
				if err != nil {
					// res is nil on an error: stop instead of dereferencing it.
					cblogger.Error(err)
					return GcpImageInfo{}, err
				}
				nextPageToken = res.NextPageToken
				cblogger.Info("NestPageToken : ", nextPageToken)
			} else {
				break
			}
		}
	}

	cblogger.Errorf("Could not find information for the requested [%s] image. - Total image check count: [%d]", reqImageName, cnt)
	return GcpImageInfo{}, errors.New("Not Found : [" + reqImageName + "] Image information not found")
}

// FindImageInfoByName finds an image by name in the list. Unused since lookup became URL based.
// TODO: ProjectId should be passed for efficiency, but only the name is given, so all projects are searched.
func (imageHandler *GCPImageHandler) FindImageInfoByName(reqImageName string) (GcpImageInfo, error) {
	cblogger.Infof("Finding information for [%s] image", reqImageName)

	//https://cloud.google.com/compute/docs/images
	arrImageProjectList := []string{

		"gce-uefi-images", // Images that support Shielded VM

		// Images that do not support Shielded VM
		"centos-cloud",
		"cos-cloud",
		"coreos-cloud",
		"debian-cloud",
		"rhel-cloud",
		"rhel-sap-cloud",
		"suse-cloud",
		"suse-sap-cloud",
		"ubuntu-os-cloud",
		"windows-cloud",
		"windows-sql-cloud",
	}

	cnt := 0
	curImageLink := ""
	imageInfo := GcpImageInfo{}
	nextPageToken := ""
	var req *compute.ImagesListCall
	var res *compute.ImageList
	var err error
	for _, projectId := range arrImageProjectList {
		cblogger.Infof("[%s] Project Ownership Image List Retrieval Process", projectId)

		// First call
		req = imageHandler.Client.Images.List(projectId)
		req.Filter("name=" + reqImageName)

		res, err = req.Do()
		if err != nil {
			cblogger.Errorf("[%s] Failed to Retrieve Image List Owned by the Project!", projectId)
			cblogger.Error(err)
			return GcpImageInfo{}, err
		}

		nextPageToken = res.NextPageToken
		cblogger.Info("NestPageToken : ", nextPageToken)

		// Iterate from the current page to the last page
		for {
			// Find the data
			for _, item := range res.Items {
				cnt++

				cblogger.Debugf(" SourceImage : [%s]", curImageLink)

				arrLink := strings.Split(item.SelfLink, "/")
				if len(arrLink) > 0 {
					curImageLink = arrLink[len(arrLink)-1]
				}
				cblogger.Debugf("  [%d] : [%s] : [%s]", item.Id, item.SelfLink, curImageLink)
				cblogger.Debug("")

				if strings.EqualFold(reqImageName, item.Name) || strings.EqualFold(reqImageName, curImageLink) {
					if item.SelfLink == "" {
						cblogger.Errorf("We found information for the requested [%s] image, but there is no Image URL [SelfLink] available.", reqImageName)
						return GcpImageInfo{}, errors.New("Not Found : [" + reqImageName + "] Image information does not contain URL information.")
					}
					//imageInfo.Id = item.Id
					imageInfo.Id = strconv.FormatUint(item.Id, 10)
					imageInfo.ImageUrl = item.SelfLink // item.SourceImage holds the name, not the URL, so use SelfLink only

					imageInfo.GuestOS = item.Family
					imageInfo.Status = item.Status

					imageInfo.Name = item.Name
					imageInfo.SourceImage = item.SourceImage
					imageInfo.SourceType = item.SourceType
					imageInfo.SelfLink = item.SelfLink
					imageInfo.Family = item.Family
					imageInfo.ProjectId = projectId

					if cblogger.Level.String() == "debug" {
						cblogger.Debug(imageInfo)
					}
					return imageInfo, nil
				}
			}

			// Call the next page if there is one
			if nextPageToken != "" {
				res, err = req.PageToken(nextPageToken).Do()
				if err != nil {
					// res is nil on an error: stop instead of dereferencing it.
					cblogger.Error(err)
					return GcpImageInfo{}, err
				}
				nextPageToken = res.NextPageToken
				cblogger.Info("NestPageToken : ", nextPageToken)
			} else {
				break
			}
		}
	}

	cblogger.Errorf("We couldn't find information for the requested [%s] image. - Total Image Check Count: [%d]", reqImageName, cnt)
	return GcpImageInfo{}, errors.New("Not Found : [" + reqImageName + "] Image information not found")
}

func mappingImageInfo(imageInfo *compute.Image) irs.ImageInfo {
	distribution := extractOsDistribution(imageInfo)
	imageStatus := extractImageAvailability(imageInfo)

	if imageInfo.Deprecated != nil {
		gcpImageState := imageInfo.Deprecated.State
		distribution = distribution + ". ImageState : " + gcpImageState
		if imageInfo.Deprecated.Replacement != "" {
			gcpImageReplacement := imageInfo.Deprecated.Replacement
			distribution = distribution + ", Replacement : " + gcpImageReplacement
		}
	}

	// IID, GuestOS and Status are deprecated in ImageInfo, but the IID deprecation is postponed, so IID is kept.
	imageInfo.ShieldedInstanceInitialState = nil // Drop the long shielded-instance state
	returnImageInfo := irs.ImageInfo{
		IId: irs.IID{
			NameId:   imageInfo.SelfLink,
			SystemId: imageInfo.SelfLink,
		},
		// GuestOS: imageInfo.Family,
		// Status:  imageInfo.Status,

		Name:           imageInfo.Name,
		OSArchitecture: extractOsArchitecture(imageInfo),
		OSPlatform:     extractOsPlatform(imageInfo), // imageInfo.Description
		OSDistribution: distribution,
		OSDiskType:     "NA",
		OSDiskSizeGB:   strconv.FormatInt(imageInfo.DiskSizeGb, 10),
		ImageStatus:    imageStatus,
		KeyValueList:   irs.StructToKeyValueList(imageInfo),
	}

	return returnImageInfo
}

// OS Platform (contains description or family, name)
// "name": "ubuntu-1804-bionic-arm64-v20220712",
func extractOsPlatform(orgImage *compute.Image) irs.OSPlatform {
	platformInfo := orgImage.Name

	osPlatform := irs.PlatformNA

	lowerCasePlatformInfo := strings.ToLower(platformInfo)

	if strings.Contains(lowerCasePlatformInfo, "windows") {
		osPlatform = irs.Windows
	} else if strings.Contains(lowerCasePlatformInfo, "ubuntu") ||
		strings.Contains(lowerCasePlatformInfo, "linux") ||
		strings.Contains(lowerCasePlatformInfo, "centos") ||
		strings.Contains(lowerCasePlatformInfo, "debian") ||
		strings.Contains(lowerCasePlatformInfo, "fedora") ||
		strings.Contains(lowerCasePlatformInfo, "rhel") ||
		strings.Contains(lowerCasePlatformInfo, "rocky") ||
		strings.Contains(lowerCasePlatformInfo, "unix") {
		osPlatform = irs.Linux_UNIX
	}

	return osPlatform
}

// OS Architecture
// 2024-12 MAC OS not supported(ARM64, X86_64 from compute.Image)
func extractOsArchitecture(orgImage *compute.Image) irs.OSArchitecture {
	// if Architecture exists
	if orgImage.Architecture != "" {
		arch := strings.ToLower(orgImage.Architecture)
		switch arch {
		case "arm64":
			return irs.OSArchitecture(orgImage.Architecture)
		case "x86_64", "amd64":
			return irs.OSArchitecture(orgImage.Architecture)
		}
	}

	//
	description := orgImage.Description
	archRegex := regexp.MustCompile(`(?i)\b(mac|x64|amd64|x86|arm64|arm)\b`)

	archMatch := archRegex.FindString(description)

	osArchitecture := irs.ArchitectureNA
	switch archMatch {
	case "arm64":
		if strings.Contains(strings.ToLower(description), "mac") {
			osArchitecture = irs.ARM64_MAC
		} else {
			osArchitecture = irs.ARM64
		}
	case "x64", "amd64":
		if strings.Contains(strings.ToLower(description), "mac") {
			osArchitecture = irs.X86_64_MAC
		} else {
			osArchitecture = irs.X86_64
		}
	default:
		osArchitecture = irs.ArchitectureNA
	}

	return osArchitecture
}

func extractOsDistribution(orgImage *compute.Image) string {
	if orgImage.Description != "" {
		return orgImage.Description
	} else {
		return orgImage.Name
	}
}

// extractImageAvailability extracts the image status
func extractImageAvailability(orgImage *compute.Image) irs.ImageStatus {
	imageStatus := irs.ImageAvailable

	// With deprecated set, deprecated.state is ACTIVE, DEPRECATED, OBSOLETE or DELETED.
	// ACTIVE has no deprecated field.
	// DEPRECATED images can still be created, with a warning.
	// OBSOLETE and DELETED images cannot be created and return an error.
	if orgImage.Deprecated != nil {
		if orgImage.Deprecated.State == "OBSOLETE" || orgImage.Deprecated.State == "DELETED" {
			imageStatus = irs.ImageUnavailable
		}
	}
	return imageStatus
}

// CheckWindowsImage reports whether the image is a Windows OS
func (imageHandler *GCPImageHandler) CheckWindowsImage(imageIID irs.IID) (bool, error) {
	isWindows := false
	resultImage, err := GetPublicImageInfo(imageHandler.Client, imageIID)
	if err != nil {
		return isWindows, err
	}
	osFeatures := resultImage.GuestOsFeatures

	for _, feature := range osFeatures {
		if feature.Type == "WINDOWS" {
			isWindows = true
		}
	}
	return isWindows, nil
}

// Cloud Driver Interface of CB-Spider.  // The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by CB-Spider Team, 2019.06.

package resources

import (
	"errors"
	"reflect"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/ec2"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
)

type AwsImageHandler struct {
	Region idrv.RegionInfo
	Client *ec2.EC2
}

// TODO: CreateImage is not implemented yet
func (imageHandler *AwsImageHandler) CreateImage(imageReqInfo irs.ImageReqInfo) (irs.ImageInfo, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: imageReqInfo.IId.NameId,
		CloudOSAPI:   "-",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	imageReqInfo.IId.SystemId = imageReqInfo.IId.NameId

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	return irs.ImageInfo{
		IId:            imageReqInfo.IId,
		Name:           "default-image-name",
		OSArchitecture: "x86_64",
		OSPlatform:     "Linux/UNIX",
		OSDistribution: "Ubuntu 18.04",
		OSDiskType:     "gp3",
		OSDiskSizeGiB:  "35",
		ImageStatus:    "Available",
		KeyValueList:   nil,
	}, nil

}

// Only AMIs owned by AWS ("amazon") are listed because there are too many public images.
// The state is not filtered here so that Tumblebug can filter it.
func (imageHandler *AwsImageHandler) ListImage() ([]*irs.ImageInfo, error) {
	cblogger.Debug("Start")
	var imageInfoList []*irs.ImageInfo
	input := &ec2.DescribeImagesInput{
		Owners: []*string{
			aws.String("amazon"), // an account ID lists that user's images
		},
		Filters: []*ec2.Filter{
			{
				Name:   aws.String("image-type"),
				Values: aws.StringSlice([]string{"machine"}),
			},
			{
				Name:   aws.String("is-public"),
				Values: aws.StringSlice([]string{"true"}),
			},
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: "ListImage()",
		CloudOSAPI:   "DescribeImages",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := imageHandler.Client.DescribeImages(input)

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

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
	callogger.Info(call.String(callLogInfo))

	cnt := 0
	for _, cur := range result.Images {
		if reflect.ValueOf(cur.State).IsNil() {
			cblogger.Errorf("===>[%s] AMI is skipped because it lacks State information.", *cur.ImageId)
			continue
		}

		if reflect.ValueOf(cur.Name).IsNil() {
			cblogger.Infof("===>[%s] AMI is skipped because it lacks Name information.", *cur.ImageId)
			continue
		}

		cblogger.Debugf("[%s] - [%s] - [%s] AMI State name", *cur.ImageId, *cur.State, *cur.Name)

		imageInfo := ExtractImageDescribeInfo(cur)
		imageInfoList = append(imageInfoList, &imageInfo)
		cnt++
	}

	cblogger.Info("%d images retrieved.", cnt)

	return imageInfoList, nil
}

// ExtractImageDescribeInfo converts an EC2 image into an ImageInfo.
func ExtractImageDescribeInfo(image *ec2.Image) irs.ImageInfo {

	imageInfo := irs.ImageInfo{
		IId:  irs.IID{NameId: *image.ImageId, SystemId: *image.ImageId},
		Name: *image.ImageId, // the image ID, like the other drivers
	}

	osPlatform := extractOsPlatform(image)
	osArchitecture := extractOsArchitecture(image)
	distribution := extractOsDistribution(image)
	imageStatus := extractImageAvailability(image)

	imageDiskType := "NA"

	// root device type of the VM to be created
	if image.RootDeviceType != nil {
		imageDiskType = *image.RootDeviceType
	}

	imageInfo.OSPlatform = osPlatform
	imageInfo.OSArchitecture = osArchitecture
	imageInfo.OSDistribution = distribution
	imageInfo.ImageStatus = imageStatus
	imageInfo.OSDiskSizeGiB = extractRootDiskSizeGiB(image)
	imageInfo.OSDiskType = imageDiskType
	imageInfo.KeyValueList = irs.StructToKeyValueList(image)
	return imageInfo
}

func (imageHandler *AwsImageHandler) GetAmiImage(imageIID irs.IID) (*ec2.Image, error) {

	cblogger.Infof("imageID : [%s]", imageIID.SystemId)

	input := &ec2.DescribeImagesInput{
		ImageIds: []*string{
			aws.String(imageIID.SystemId),
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: imageIID.SystemId,
		CloudOSAPI:   "DescribeImages",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := imageHandler.Client.DescribeImages(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	cblogger.Debug(result)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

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
	callogger.Info(call.String(callLogInfo))

	if len(result.Images) > 0 {
		return result.Images[0], nil
	} else {
		return nil, errors.New("Image Not Found.")
	}

}

func (imageHandler *AwsImageHandler) GetImage(imageIID irs.IID) (irs.ImageInfo, error) {

	cblogger.Infof("imageID : [%s]", imageIID.SystemId)
	resultImage, err := DescribeImageById(imageHandler.Client, &imageIID, nil)

	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return irs.ImageInfo{}, err
	}

	if resultImage != nil {
		imageInfo := ExtractImageDescribeInfo(resultImage)
		return imageInfo, nil
	} else {
		return irs.ImageInfo{}, errors.New("Image Not Found.")
	}

}

// TODO: find the API to delete an image
func (imageHandler *AwsImageHandler) DeleteImage(imageIID irs.IID) (bool, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   imageHandler.Region.Zone,
		ResourceType: call.VMIMAGE,
		ResourceName: imageIID.SystemId,
		CloudOSAPI:   "-",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	return false, nil
}

// CheckWindowsImage reports whether the image is a Windows image.
func (imageHandler *AwsImageHandler) CheckWindowsImage(imageIID irs.IID) (bool, error) {
	isWindowsImage := false

	// look up the image: owner "self" for own images, "amazon" for public ones
	resultImage, err := DescribeImageById(imageHandler.Client, &imageIID, nil)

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

	// Extract OsType from the image
	guestOS := GetOsTypeFromEc2Image(resultImage)
	cblogger.Debugf("imgInfo.GuestOS : [%s]", guestOS)
	if strings.Contains(strings.ToUpper(guestOS), "WINDOWS") {
		isWindowsImage = true
	}

	return isWindowsImage, nil
}

// extractRootDiskSizeGiB returns the minimum root disk size (GiB) of the AMI: the EBS volume size
// of the root device mapping, which is the root snapshot size. "0" when the AMI has no EBS root
// device mapping with a volume size (e.g. an instance store-backed AMI).
func extractRootDiskSizeGiB(image *ec2.Image) string {
	if image == nil || image.RootDeviceName == nil {
		return "0"
	}
	for _, mapping := range image.BlockDeviceMappings {
		if mapping == nil || mapping.DeviceName == nil || *mapping.DeviceName != *image.RootDeviceName {
			continue
		}
		if mapping.Ebs == nil || mapping.Ebs.VolumeSize == nil {
			return "0"
		}
		return strconv.FormatInt(*mapping.Ebs.VolumeSize, 10)
	}
	return "0"
}

func extractOsPlatform(image *ec2.Image) irs.OSPlatform {
	var platform string

	if !reflect.ValueOf(image.Platform).IsNil() {
		platform = *image.Platform //Linux/UNIX
	} else {
		if !reflect.ValueOf(image.PlatformDetails).IsNil() {
			platform = *image.PlatformDetails //Linux/UNIX
		}
	}

	if platform == "" {
		return irs.PlatformNA
	}

	switch {
	case strings.Contains(platform, "Linux"), strings.Contains(platform, "Ubuntu"), strings.Contains(platform, "Red Hat"):
		return irs.Linux_UNIX
	case strings.Contains(platform, "Windows"), strings.Contains(platform, "windows"):
		return irs.Windows
	default:
		return irs.PlatformNA
	}
}

func extractOsArchitecture(image *ec2.Image) irs.OSArchitecture {
	arch := image.Architecture
	if arch == nil {
		return irs.ArchitectureNA
	}

	switch *arch {
	case "arm64":
		return irs.ARM64
	case "arm64_mac":
		return irs.ARM64_MAC
	case "x86_64":
		return irs.X86_64
	case "x86_64_mac":
		return irs.X86_64_MAC
	default:
		return irs.ArchitectureNA
	}
}

func extractImageAvailability(image *ec2.Image) irs.ImageStatus {
	state := image.State

	if state == nil {
		return irs.ImageNA
	}
	switch *state {
	case "available":
		return irs.ImageAvailable
	default:
		return irs.ImageUnavailable
	}
}

func extractOsDistribution(image *ec2.Image) string {
	return *image.Name
}

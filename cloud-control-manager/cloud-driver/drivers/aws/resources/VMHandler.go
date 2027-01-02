// Proof of Concepts for the Cloud-Barista Multi-Cloud Project.
//   - Cloud-Barista: https://github.com/cloud-barista
//
// EC2 Hander (AWS SDK GO Version 1.16.26, Thanks AWS.)
//
// by CB-Spider Team, 2019.03.
package resources

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/ioutil"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/ec2"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	cdcom "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AwsVMHandler struct {
	Region     idrv.RegionInfo
	Client     *ec2.EC2
	TagHandler *AwsTagHandler
}

func Connect(region string) *ec2.EC2 {
	// setup Region
	sess, err := session.NewSession(&aws.Config{
		Region: aws.String(region)},
	)

	if err != nil {
		cblogger.Error("Could not create instance", err)
		return nil
	}

	// Create EC2 service client
	svc := ec2.New(sess)

	return svc
}

// GetAmiDiskInfo returns the minimum root volume size (GiB) of the image for VM creation, or -1 if the lookup fails.
func (vmHandler *AwsVMHandler) GetAmiDiskInfo(ImageSystemId string) (int64, error) {
	cblogger.Debugf("ImageID : [%s]", ImageSystemId)

	input := &ec2.DescribeImagesInput{
		ImageIds: []*string{
			aws.String(ImageSystemId),
		},
	}

	result, err := vmHandler.Client.DescribeImages(input)
	cblogger.Debug(result)

	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return -1, err
	}

	if len(result.Images) > 0 {
		if !reflect.ValueOf(result.Images[0].BlockDeviceMappings).IsNil() {
			if !reflect.ValueOf(result.Images[0].BlockDeviceMappings[0].Ebs).IsNil() {
				isize := aws.Int64(*result.Images[0].BlockDeviceMappings[0].Ebs.VolumeSize)
				return *isize, nil
			} else {
				cblogger.Error("Ebs information not found in BlockDeviceMappings.")
				return -1, errors.New("Ebs information not found in BlockDeviceMappings.")
			}
		} else {
			cblogger.Error("BlockDeviceMappings information not found.")
			return -1, errors.New("BlockDeviceMappings information not found.")
		}
	} else {
		cblogger.Error("The requested Image[" + ImageSystemId + "]could not be found.")
		return -1, errors.New("The requested Image[" + ImageSystemId + "]could not be found.")
	}
}

// getImageRootDeviceName returns the root device name of the image.
func (vmHandler *AwsVMHandler) getImageRootDeviceName(imageID string) (string, error) {
	result, err := vmHandler.Client.DescribeImages(&ec2.DescribeImagesInput{
		ImageIds: []*string{aws.String(imageID)},
	})
	if err != nil {
		return "", fmt.Errorf("failed to get the root device name of image %s: %w", imageID, err)
	}
	return imageRootDeviceName(imageID, result.Images)
}

// imageRootDeviceName returns the RootDeviceName of the first image, or an error if it is missing.
func imageRootDeviceName(imageID string, images []*ec2.Image) (string, error) {
	if len(images) == 0 {
		return "", fmt.Errorf("image %s was not found", imageID)
	}
	name := aws.StringValue(images[0].RootDeviceName)
	if name == "" {
		return "", fmt.Errorf("image %s has no root device name", imageID)
	}
	return name, nil
}

// StartVM creates exactly one VM (MinCount / MaxCount are not used).
func (vmHandler *AwsVMHandler) StartVM(vmReqInfo irs.VMReqInfo) (irs.VMInfo, error) {
	cblogger.Debug(vmReqInfo)

	// "default" root disk size means no override: the volume keeps the AMI's root snapshot size
	if strings.EqualFold(vmReqInfo.RootDiskSizeGiB, "default") {
		vmReqInfo.RootDiskSizeGiB = ""
	}
	if vmReqInfo.RootDiskSizeGiB != "" {
		iChkDiskSize, err := strconv.ParseInt(vmReqInfo.RootDiskSizeGiB, 10, 64)
		if err != nil {
			cblogger.Error(err)
			return irs.VMInfo{}, err
		}

		cblogger.Infof("Requested root disk size %dGiB; size validation is delegated to AWS.", iChkDiskSize)
	}

	imageID := vmReqInfo.ImageIID.SystemId
	instanceType := vmReqInfo.VMSpecName
	minCount := aws.Int64(1)
	maxCount := aws.Int64(1)
	keyName := vmReqInfo.KeyPairIID.SystemId
	subnetID := vmReqInfo.SubnetIID.SystemId

	cblogger.Debug("To process based on SystemId, the security group array based on IID is retrieved and converted into a security group array based on SystemId.")
	var newSecurityGroupIds []string

	for _, sgName := range vmReqInfo.SecurityGroupIIDs {
		cblogger.Debugf("Security group conversion: [%s]", sgName)
		newSecurityGroupIds = append(newSecurityGroupIds, sgName.SystemId)
	}

	cblogger.Debug("Security group conversion completed")
	cblogger.Debug(newSecurityGroupIds)

	// build the UserData from a cloud-init template file, so it can be changed without code changes
	rootPath := os.Getenv("CBSPIDER_ROOT")
	initFilePath := rootPath + CBCloudInitFilePath // Cloud-init template for Linux
	userData := ""
	isWindowsImage := false

	if vmReqInfo.WindowsType {

		// with SkipDefaultUserSetup no password script is injected (AWS generates the
		// Administrator password; retrieve it with GetPasswordData and the KeyPair private key)
		if !vmReqInfo.SkipDefaultUserSetup {
			err := cdcom.ValidateWindowsPassword(vmReqInfo.VMUserPasswd)
			if err != nil {
				return irs.VMInfo{}, err
			}
		}
		isWindowsImage = true
		initFilePath = rootPath + CBCloudInitWindowsFilePath // switch to the Windows cloud-init template
	} else {
		isWindowsImage = false
	}

	if vmReqInfo.SkipDefaultUserSetup {
		// No CB-Spider script: the VM keeps the AMI's native account; the KeyPair is injected
		// natively through KeyName. UserData is passed as-is (may be empty).
		userData = vmReqInfo.UserData
	} else if !isWindowsImage && vmReqInfo.UserData != "" {
		// the user's script replaces the cb-user template (the template is not needed)
		userData = vmReqInfo.UserData
	} else {
		fileDataCloudInit, err := ioutil.ReadFile(initFilePath)
		if err != nil {
			cblogger.Error(err)
			return irs.VMInfo{}, err
		}

		// cloud-init data per OS type
		if isWindowsImage {
			userData = strings.Replace(string(fileDataCloudInit), "*PASSWORD*", vmReqInfo.VMUserPasswd, 1)
			cblogger.Debugf("Windows Cloud-Init : [%s]", userData)
		} else {
			userData = string(fileDataCloudInit)
		}
	}

	var userDataBase64 *string
	if userData != "" {
		userDataBase64 = aws.String(base64.StdEncoding.EncodeToString([]byte(userData)))
	}
	cblogger.Debugf("cloud-init data : [%v]", aws.StringValue(userDataBase64))

	// Convert TagList to TagSpecifications
	tagSpecifications, err := ConvertTagListToTagSpecifications("instance", vmReqInfo.TagList, vmReqInfo.IId.NameId)
	if err != nil {
		return irs.VMInfo{}, fmt.Errorf("failed to convert tag list: %w", err)
	}

	cblogger.Debug("Create EC2 Instance")
	input := &ec2.RunInstancesInput{
		ImageId:      aws.String(imageID),
		InstanceType: aws.String(instanceType),
		MinCount:     minCount,
		MaxCount:     maxCount,
		KeyName:      aws.String(keyName),

		// A public IP on a private subnet needs AssociatePublicIpAddress or a subnet that auto-assigns public IPs.
		// Subnets with auto-assign off are supported by defining the security groups and subnet in NetworkInterfaces below.

		NetworkInterfaces: []*ec2.InstanceNetworkInterfaceSpecification{ // SubnetId and security groups are defined here to assign a public IP
			{AssociatePublicIpAddress: aws.Bool(vmReqInfo.AssignPublicIP == nil || *vmReqInfo.AssignPublicIP),
				DeviceIndex: aws.Int64(0),
				Groups:      aws.StringSlice(newSecurityGroupIds),
				SubnetId:    aws.String(subnetID),
			},
		},

		UserData:          userDataBase64,
		TagSpecifications: tagSpecifications,
	}

	// root disk (issue #348)

	// issue #660: the "default" root disk type means no override
	if strings.EqualFold(vmReqInfo.RootDiskType, "default") {
		vmReqInfo.RootDiskType = ""
	}
	if vmReqInfo.RootDiskType != "" || vmReqInfo.RootDiskSizeGiB != "" {
		// the mapping must use the image's root device name (e.g. /dev/xvda or /dev/sda1);
		// any other name leaves the root volume unchanged and attaches an extra volume
		rootDeviceName, err := vmHandler.getImageRootDeviceName(imageID)
		if err != nil {
			cblogger.Error(err)
			return irs.VMInfo{}, err
		}
		blockDeviceMappings := []*ec2.BlockDeviceMapping{
			{
				DeviceName: aws.String(rootDeviceName),
				Ebs: &ec2.EbsBlockDevice{
				},
			},
		}
		input.SetBlockDeviceMappings(blockDeviceMappings)

		// root disk type
		if vmReqInfo.RootDiskType != "" {
			input.BlockDeviceMappings[0].Ebs.VolumeType = aws.String(vmReqInfo.RootDiskType)
		}

		// root disk size in GiB (EBS VolumeSize unit)
		if vmReqInfo.RootDiskSizeGiB != "" {
			iDiskSize, err := strconv.ParseInt(vmReqInfo.RootDiskSizeGiB, 10, 64)
			if err != nil {
				cblogger.Error(err)
				return irs.VMInfo{}, err
			}
			input.BlockDeviceMappings[0].Ebs.VolumeSize = aws.Int64(iDiskSize)
		}
	}

	cblogger.Debug(input)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmReqInfo.IId.NameId,
		CloudOSAPI:   "RunInstances()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	// Specify the details of the instance that you want to create.
	runResult, err := vmHandler.Client.RunInstances(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(runResult)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Errorf("EC2 instance creation failed: ", err)
		return irs.VMInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	if len(runResult.Instances) < 1 {
		return irs.VMInfo{}, errors.New("No VM information received from AWS.")
	}

	newVmId := *runResult.Instances[0].InstanceId
	cblogger.Infof("[%s] VM has been created.", newVmId)

	// Wait until the VM is running so that the returned info is up to date (e.g. the public IP).
	cblogger.Debug("Waiting for EC2 to be in the Running state to obtain the latest information about the VM")
	WaitForRun(vmHandler.Client, newVmId)
	cblogger.Debug("EC2 Running state completed: ", runResult.Instances[0].State.Name)

	// attach the existing volumes after creation (they cannot be attached at creation time)
	availableVolumeNames := []string{"f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p"}
	if len(vmReqInfo.DataDiskIIDs) > len(availableVolumeNames) {
		return irs.VMInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "Too many Disks.", nil)
	}
	var availableDeviceList []string
	if len(vmReqInfo.DataDiskIIDs) > 0 {
		availableDeviceList, err = DescribeAvailableDiskDeviceList(vmHandler.Client, irs.IID{SystemId: newVmId})
		if err != nil {
			return irs.VMInfo{}, err
		}
	}
	for diskIndex, dataDiskIID := range vmReqInfo.DataDiskIIDs {
		deviceName := availableDeviceList[diskIndex]

		err := AttachVolume(vmHandler.Client, deviceName, newVmId, dataDiskIID.SystemId)
		if err != nil {
			return irs.VMInfo{}, awserr.New(CUSTOM_ERR_CODE_BAD_REQUEST, "The instance was created but disk attaching failed", err)
		}
	}

	// get the latest info
	newVmInfo, _ := vmHandler.GetVM(irs.IID{SystemId: newVmId})
	newVmInfo.IId.NameId = vmReqInfo.IId.NameId // the Name tag may be missing, so return the requested NameId

	return newVmInfo, nil
}

// WaitForRun waits until the VM is running.
func WaitForRun(svc *ec2.EC2, instanceID string) {
	cblogger.Infof("EC2 ID : [%s]", instanceID)

	input := &ec2.DescribeInstancesInput{
		InstanceIds: []*string{
			aws.String(instanceID),
		},
	}
	err := svc.WaitUntilInstanceRunning(input)
	if err != nil {
		cblogger.Errorf("failed to wait until instances exist: %v", err)
	}
	cblogger.Info("=========WaitForRun() ended")
}

func (vmHandler *AwsVMHandler) ResumeVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Infof("vmNameId : [%s]", vmIID.SystemId)

	vmID := vmIID.SystemId
	cblogger.Infof("vmID : [%s]", vmID)

	input := &ec2.StartInstancesInput{
		InstanceIds: []*string{
			aws.String(vmID),
		},
		DryRun: aws.Bool(true),
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "StartInstances()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := vmHandler.Client.StartInstances(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(result)
	awsErr, ok := err.(awserr.Error)

	if ok && awsErr.Code() == "DryRunOperation" {
		// Let's now set dry run to be false. This will allow us to start the instances
		input.DryRun = aws.Bool(false)
		result, err = vmHandler.Client.StartInstances(input)
		cblogger.Debug(result)
		if err != nil {
			cblogger.Error(err)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			return irs.VMStatus("Failed"), err
		} else {
			cblogger.Info("Success", result.StartingInstances)
		}
	} else { // This could be due to a lack of permissions
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return irs.VMStatus("Failed"), err
	}
	callogger.Info(call.String(callLogInfo))

	return irs.VMStatus("Resuming"), nil
}

func (vmHandler *AwsVMHandler) SuspendVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Infof("vmNameId : [%s]", vmIID.SystemId)

	vmID := vmIID.SystemId
	cblogger.Infof("vmID : [%s]", vmID)

	input := &ec2.StopInstancesInput{
		InstanceIds: []*string{
			aws.String(vmID),
		},
		DryRun: aws.Bool(true),
	}
	cblogger.Info(input)
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "StopInstances()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	result, err := vmHandler.Client.StopInstances(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(result)
	awsErr, ok := err.(awserr.Error)
	if ok && awsErr.Code() == "DryRunOperation" {
		input.DryRun = aws.Bool(false)
		result, err = vmHandler.Client.StopInstances(input)
		cblogger.Debug(result)
		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			cblogger.Error(err)
			return irs.VMStatus("Failed"), err
		} else {
			cblogger.Info("Success", result.StoppingInstances)
		}
	} else {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error("Error", err)
		return irs.VMStatus("Failed"), err
	}
	callogger.Info(call.String(callLogInfo))

	return irs.VMStatus("Suspending"), nil
}

func (vmHandler *AwsVMHandler) RebootVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Infof("vmNameId : [%s]", vmIID.NameId)

	vmID := vmIID.SystemId
	cblogger.Infof("vmID : [%s]", vmID)

	input := &ec2.RebootInstancesInput{
		InstanceIds: []*string{
			aws.String(vmID),
		},
		DryRun: aws.Bool(true),
	}
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "RebootInstances()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	result, err := vmHandler.Client.RebootInstances(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Info("result value : ", result)
	cblogger.Info("err value : ", err)

	awsErr, ok := err.(awserr.Error)
	cblogger.Info("ok value : ", ok)
	cblogger.Info("awsErr value : ", awsErr)
	if ok && awsErr.Code() == "DryRunOperation" {
		cblogger.Info("Reboot permission granted - awsErr.Code(): ", awsErr.Code())

		cblogger.Info("Requested reboot after releasing DryRun permission.")
		input.DryRun = aws.Bool(false)
		result, err = vmHandler.Client.RebootInstances(input)
		cblogger.Debug(result)
		cblogger.Info("result value : ", result)
		cblogger.Info("err value : ", err)
		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			cblogger.Error("Error", err)
			return irs.VMStatus("Failed"), err
		} else {
			cblogger.Info("Success", result)
		}
	} else { // This could be due to a lack of permissions
		cblogger.Info("no permission to reboot.")
		cblogger.Error("Error", err)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return irs.VMStatus("Failed"), err
	}
	callogger.Info(call.String(callLogInfo))
	return irs.VMStatus("Rebooting"), nil
}

func (vmHandler *AwsVMHandler) TerminateVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Infof("vmNameId : [%s]", vmIID.NameId)

	vmID := vmIID.SystemId
	cblogger.Infof("vmID : [%s]", vmID)

	input := &ec2.TerminateInstancesInput{
		InstanceIds: []*string{
			aws.String(vmID),
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "TerminateInstances()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := vmHandler.Client.TerminateInstances(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(result)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error("Could not termiate instances", err)
		return irs.VMStatus("Failed"), err
	} else {
		cblogger.Info("Success")
	}
	callogger.Info(call.String(callLogInfo))
	return irs.VMStatus("Terminating"), nil
}

// https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_GetPasswordData.html
// https://awscli.amazonaws.com/v2/documentation/api/latest/reference/ec2/get-password-data.html
// TODO: decrypt the returned password with the SSH key (the private key of the key pair).
func (vmHandler *AwsVMHandler) GetPasswordData(vmIID irs.IID) (string, error) {
	vmID := vmIID.SystemId
	cblogger.Infof("VM ID : [%s]", vmID)

	input := &ec2.GetPasswordDataInput{
		InstanceId: aws.String(vmID),
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "GetPasswordData()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := vmHandler.Client.GetPasswordData(input)

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(result)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return "", err
	}
	callogger.Info(call.String(callLogInfo))

	return *result.PasswordData, nil
}

func (vmHandler *AwsVMHandler) GetVM(vmIID irs.IID) (irs.VMInfo, error) {

	resultInstance, err := DescribeInstanceById(vmHandler.Client, vmIID)
	if err != nil {
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
			}
		} else {
			cblogger.Error(err.Error())
		}
		return irs.VMInfo{}, err
	}

	vmInfo := irs.VMInfo{}
	vmInfo = vmHandler.ExtractDescribeInstanceToVmInfo(resultInstance)

	cblogger.Debug("vmInfo", vmInfo)
	return vmInfo, nil
}

// vmLookupErrorKey is the KeyValueList key set on a VM when a per-VM lookup (e.g. the root
// disk) failed and the related fields are left empty. Its value is the error message.
const vmLookupErrorKey = "LookupError"

// isAwsVolumeNotFound reports whether err from DescribeVolumneById says that the volume does not exist.
func isAwsVolumeNotFound(err error) bool {
	var aerr awserr.Error
	return errors.As(err, &aerr) && (aerr.Code() == "404" || aerr.Code() == "InvalidVolume.NotFound")
}

func (vmHandler *AwsVMHandler) ExtractDescribeInstanceToVmInfo(instance *ec2.Instance) irs.VMInfo {
	cblogger.Debug("Instance", instance)

	// state: stopped / terminated / running ...
	var state string
	state = *instance.State.Name
	cblogger.Infof("EC2 state : [%s]", state)

	// initialize only the fields that exist regardless of the VM state
	vmInfo := irs.VMInfo{
		IId:        irs.IID{NameId: "", SystemId: *instance.InstanceId},
		ImageIId:   irs.IID{NameId: *instance.ImageId, SystemId: *instance.ImageId},
		VMSpecName: *instance.InstanceType,
	}

	vmInfo.StartTime = *instance.LaunchTime

	// errors of the per-VM lookups below; reported in KeyValueList (key vmLookupErrorKey)
	var lookupErrs []string

	// a VM can be created without a key pair (issue #573)
	if !reflect.ValueOf(instance.KeyName).IsNil() {
		vmInfo.KeyPairIId = irs.IID{*instance.KeyName, *instance.KeyName}
	}

	// some items (e.g. EIP) exist regardless of the VM state, so every field is nil-checked
	if !reflect.ValueOf(instance.PublicIpAddress).IsNil() {
		vmInfo.PublicIP = *instance.PublicIpAddress
	}

	// Collect all network interfaces (ENIs) with device context.
	var allPublicIPs []string
	var vmNICs []irs.VMNICInfo
	for _, ni := range instance.NetworkInterfaces {
		if ni.NetworkInterfaceId == nil {
			continue
		}
		nicInfo := irs.VMNICInfo{
			IId:        irs.IID{NameId: aws.StringValue(ni.NetworkInterfaceId), SystemId: aws.StringValue(ni.NetworkInterfaceId)},
			MACAddress: aws.StringValue(ni.MacAddress),
			SubnetIID:  irs.IID{SystemId: aws.StringValue(ni.SubnetId)},
		}
		if ni.Attachment != nil && ni.Attachment.DeviceIndex != nil {
			nicInfo.DeviceIndex = int(aws.Int64Value(ni.Attachment.DeviceIndex))
		}
		// Collect all private IPs and their associated public IPs (1:1 NAT per private IP)
		var privateIPs, publicIPs []string
		for _, pip := range ni.PrivateIpAddresses {
			if pip.PrivateIpAddress != nil {
				privateIPs = append(privateIPs, aws.StringValue(pip.PrivateIpAddress))
				pubIP := ""
				if pip.Association != nil && pip.Association.PublicIp != nil {
					pubIP = aws.StringValue(pip.Association.PublicIp)
				}
				publicIPs = append(publicIPs, pubIP)
			}
		}
		// Fallback: if the primary private IP has no associated public IP at the per-IP level,
		// check the NIC-level association (e.g. EIP attached to the NIC as a whole).
		if len(privateIPs) > 0 && publicIPs[0] == "" && ni.Association != nil && ni.Association.PublicIp != nil {
			publicIPs[0] = aws.StringValue(ni.Association.PublicIp)
		}
		nicInfo.PrivateIPs = privateIPs
		nicInfo.PublicIPs = publicIPs

		// VM-level flat IP lists + primary IPs from eth0
		allPublicIPs = append(allPublicIPs, publicIPs...)
		if nicInfo.DeviceIndex == 0 {
			if len(privateIPs) > 0 {
				vmInfo.PrivateIP = privateIPs[0]
			}
			if len(publicIPs) > 0 {
				vmInfo.PublicIP = publicIPs[0]
			}
			vmInfo.NetworkInterface = aws.StringValue(ni.NetworkInterfaceId)
		}
		vmNICs = append(vmNICs, nicInfo)
	}
	if len(allPublicIPs) > 0 {
		vmInfo.PublicIPs = allPublicIPs
	}
	// Collect all private IPs across all NICs for PrivateIPs (flat list)
	var allPrivateIPs []string
	for _, nic := range vmNICs {
		allPrivateIPs = append(allPrivateIPs, nic.PrivateIPs...)
	}
	if len(allPrivateIPs) > 0 {
		vmInfo.PrivateIPs = allPrivateIPs
	}
	if len(vmNICs) > 0 {
		vmInfo.NICs = vmNICs
	}

	if !reflect.ValueOf(instance.PublicDnsName).IsNil() {
		vmInfo.PublicDNS = *instance.PublicDnsName
	}

	cblogger.Debug("===> BlockDeviceMappings ValueOf : ", reflect.ValueOf(instance.BlockDeviceMappings))
	if !reflect.ValueOf(instance.BlockDeviceMappings).IsNil() {
		// attached disks; the root disk is the one on the instance's root device
		diskDeviceList := instance.BlockDeviceMappings
		if diskDeviceList != nil {
			dataDiskIIDList := []irs.IID{}
			rootIndex := findAwsRootDiskIndex(diskDeviceList, aws.StringValue(instance.RootDeviceName))
			for diskIndex, diskDevice := range diskDeviceList {
				if diskDevice.Ebs == nil || diskDevice.Ebs.VolumeId == nil || diskDevice.DeviceName == nil {
					continue
				}
				diskName := diskDevice.DeviceName
				volumeId := diskDevice.Ebs.VolumeId
				if diskIndex == rootIndex {
					vmInfo.VMBlockDisk = *diskName
					volumeInfo, err := DescribeVolumneById(vmHandler.Client, *volumeId)
					if err != nil && isAwsVolumeNotFound(err) {
						// The root volume is gone (e.g. the VM is shutting down): leave the root disk fields empty.
						cblogger.Infof("the root disk [%s] of VM [%s] is gone, so the root disk info is left empty: %v", *volumeId, aws.StringValue(instance.InstanceId), err)
					} else if err != nil {
						cblogger.Warnf("failed to get the root disk [%s] of VM [%s]: %v", *volumeId, aws.StringValue(instance.InstanceId), err)
						lookupErrs = append(lookupErrs, fmt.Sprintf("failed to get the root disk %s: %v", *volumeId, err))
					} else {
						vmInfo.RootDiskSizeGiB = strconv.FormatInt(*volumeInfo.Size, 10)
						vmInfo.RootDiskType = *volumeInfo.VolumeType
					}
				} else {
					dataDiskIIDList = append(dataDiskIIDList, irs.IID{SystemId: *volumeId})
				}
			}
			vmInfo.DataDiskIIDs = dataDiskIIDList
		}
	}

	if !reflect.ValueOf(instance.Placement.AvailabilityZone).IsNil() {
		vmInfo.Region = irs.RegionInfo{
			Region: vmHandler.Region.Region,
			Zone:   *instance.Placement.AvailabilityZone,
		}
	}

	// values from the NetworkInterfaces array
	if !reflect.ValueOf(instance.NetworkInterfaces).IsNil() {
		if !reflect.ValueOf(instance.NetworkInterfaces[0].VpcId).IsNil() {
			vmInfo.VpcIID = irs.IID{NameId: "", SystemId: *instance.NetworkInterfaces[0].VpcId}
		}

		if !reflect.ValueOf(instance.NetworkInterfaces[0].SubnetId).IsNil() {
			vmInfo.SubnetIID = irs.IID{SystemId: *instance.NetworkInterfaces[0].SubnetId}
		}

		if !reflect.ValueOf(instance.NetworkInterfaces[0].Attachment).IsNil() {
		}

		for _, security := range instance.NetworkInterfaces[0].Groups {
			vmInfo.SecurityGroupIIds = append(vmInfo.SecurityGroupIIds, irs.IID{*security.GroupName, *security.GroupId})
		}

	}

	// NetworkInterfaces may be empty, so the instance-level private IP is used
	if !reflect.ValueOf(instance.PrivateIpAddress).IsNil() {
		vmInfo.PrivateIP = *instance.PrivateIpAddress
	}

	// NetworkInterfaces may be empty, so the instance-level private DNS name is used
	if !reflect.ValueOf(instance.PrivateDnsName).IsNil() {
		vmInfo.PrivateDNS = *instance.PrivateDnsName
	}

	if !reflect.ValueOf(instance.RootDeviceName).IsNil() {
		vmInfo.RootDeviceName = *instance.RootDeviceName
	}

	if !reflect.ValueOf(instance.Platform).IsNil() {
		if strings.ToLower(*instance.Platform) == "windows" {
			vmInfo.Platform = irs.WINDOWS
		}
	} else {
		vmInfo.Platform = irs.LINUX_UNIX
	}

	// the Name is stored only in the "Name" tag
	cblogger.Debug("Name Tag 찾기")
	for _, t := range instance.Tags {
		if *t.Key == "Name" {
			vmInfo.IId.NameId = *t.Value
			cblogger.Debug("EC2 Name : ", vmInfo.IId.NameId)
			break
		}
	}

	vmInfo.KeyValueList = irs.StructToKeyValueList(instance)
	if len(lookupErrs) > 0 {
		vmInfo.KeyValueList = append(vmInfo.KeyValueList, irs.KeyValue{Key: vmLookupErrorKey, Value: strings.Join(lookupErrs, "; ")})
	}
	for _, t := range instance.Tags {
		vmInfo.TagList = append(vmInfo.TagList, irs.KeyValue{Key: aws.StringValue(t.Key), Value: aws.StringValue(t.Value)})
	}
	return vmInfo
}

// ExtractDescribeInstances converts a DescribeInstances reservation into a VMInfo.
func (vmHandler *AwsVMHandler) ExtractDescribeInstances(reservation *ec2.Reservation) irs.VMInfo {
	cblogger.Info("Instances[0]", reservation.Instances[0])

	// state: stopped / terminated / running ...
	var state string
	state = *reservation.Instances[0].State.Name
	cblogger.Infof("EC2 State : [%s]", state)

	// initialize only the fields that exist regardless of the VM state
	vmInfo := irs.VMInfo{
		IId:        irs.IID{"", *reservation.Instances[0].InstanceId},
		ImageIId:   irs.IID{*reservation.Instances[0].ImageId, *reservation.Instances[0].ImageId},
		VMSpecName: *reservation.Instances[0].InstanceType,
	}

	vmInfo.StartTime = *reservation.Instances[0].LaunchTime

	// a VM can be created without a key pair (issue #573)
	if !reflect.ValueOf(reservation.Instances[0].KeyName).IsNil() {
		vmInfo.KeyPairIId = irs.IID{*reservation.Instances[0].KeyName, *reservation.Instances[0].KeyName}
	}

	// some items (e.g. EIP) exist regardless of the VM state, so every field is nil-checked
	if !reflect.ValueOf(reservation.Instances[0].PublicIpAddress).IsNil() {
		vmInfo.PublicIP = *reservation.Instances[0].PublicIpAddress
	}

	if !reflect.ValueOf(reservation.Instances[0].PublicDnsName).IsNil() {
		vmInfo.PublicDNS = *reservation.Instances[0].PublicDnsName
	}

	cblogger.Info("===> BlockDeviceMappings ValueOf : ", reflect.ValueOf(reservation.Instances[0].BlockDeviceMappings))
	if !reflect.ValueOf(reservation.Instances[0].BlockDeviceMappings).IsNil() {
		if !reflect.ValueOf(reservation.Instances[0].BlockDeviceMappings[0].DeviceName).IsNil() {
			vmInfo.VMBlockDisk = *reservation.Instances[0].BlockDeviceMappings[0].DeviceName
		}

		if !reflect.ValueOf(reservation.Instances[0].BlockDeviceMappings[0].Ebs).IsNil() {

			volumeInfo, err := vmHandler.GetVolumInfo(*reservation.Instances[0].BlockDeviceMappings[0].Ebs.VolumeId)
			if err != nil {
			} else {
				vmInfo.RootDiskSizeGiB = strconv.FormatInt(*volumeInfo.Size, 10)
				vmInfo.RootDiskType = *volumeInfo.VolumeType
			}
		}

	}

	if !reflect.ValueOf(reservation.Instances[0].Placement.AvailabilityZone).IsNil() {
		vmInfo.Region = irs.RegionInfo{
			Region: vmHandler.Region.Region,
			Zone:   *reservation.Instances[0].Placement.AvailabilityZone,
		}
	}

	// values from the NetworkInterfaces array
	if !reflect.ValueOf(reservation.Instances[0].NetworkInterfaces).IsNil() {
		if !reflect.ValueOf(reservation.Instances[0].NetworkInterfaces[0].VpcId).IsNil() {
			vmInfo.VpcIID = irs.IID{"", *reservation.Instances[0].NetworkInterfaces[0].VpcId}
		}

		if !reflect.ValueOf(reservation.Instances[0].NetworkInterfaces[0].SubnetId).IsNil() {
			vmInfo.SubnetIID = irs.IID{SystemId: *reservation.Instances[0].NetworkInterfaces[0].SubnetId}
		}

		if !reflect.ValueOf(reservation.Instances[0].NetworkInterfaces[0].Attachment).IsNil() {
		}

		for _, security := range reservation.Instances[0].NetworkInterfaces[0].Groups {
			vmInfo.SecurityGroupIIds = append(vmInfo.SecurityGroupIIds, irs.IID{*security.GroupName, *security.GroupId})
		}
	}

	// NetworkInterfaces may be empty, so the instance-level private IP is used
	if !reflect.ValueOf(reservation.Instances[0].PrivateIpAddress).IsNil() {
		vmInfo.PrivateIP = *reservation.Instances[0].PrivateIpAddress
	}

	// NetworkInterfaces may be empty, so the instance-level private DNS name is used
	if !reflect.ValueOf(reservation.Instances[0].PrivateDnsName).IsNil() {
		vmInfo.PrivateDNS = *reservation.Instances[0].PrivateDnsName
	}

	if !reflect.ValueOf(reservation.Instances[0].RootDeviceName).IsNil() {
		vmInfo.RootDeviceName = *reservation.Instances[0].RootDeviceName
	}

	// the Name is stored only in the "Name" tag
	cblogger.Debug("Name Tag Search")
	for _, t := range reservation.Instances[0].Tags {
		if *t.Key == "Name" {
			vmInfo.IId.NameId = *t.Value
			cblogger.Debug("EC2 Name : ", vmInfo.IId.NameId)
			break
		}
	}

	vmInfo.KeyValueList = irs.StructToKeyValueList(reservation.Instances[0])
	return vmInfo
}

// GetVolumInfo returns the volume with the given ID.
func (vmHandler *AwsVMHandler) GetVolumInfo(volumeId string) (*ec2.Volume, error) {
	cblogger.Infof("volumeId : [%s]", volumeId)

	input := &ec2.DescribeVolumesInput{
		VolumeIds: []*string{
			aws.String(volumeId),
		},
	}
	cblogger.Info(input)

	result, err := vmHandler.Client.DescribeVolumes(input)
	cblogger.Info(result)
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

	cblogger.Infof("Number of retrieved volumes: [%d]", len(result.Volumes))
	if len(result.Volumes) > 1 {
		return nil, awserr.New("700", "One or more volumes exist.", nil)
	} else if len(result.Volumes) == 0 {
		cblogger.Errorf("No volume information matching [%s] exists.", volumeId)
		return nil, awserr.New("404", "["+volumeId+"] Volume Not Found", nil)
	}

	cblogger.Info("VolumeInfo", result.Volumes)
	return result.Volumes[0], nil
}

func ExtractVmName(Tags []*ec2.Tag) string {
	for _, t := range Tags {
		if *t.Key == "Name" {
			cblogger.Info("  --> EC2 Name : ", *t.Key)
			return *t.Value
		}
	}
	return ""
}

func (vmHandler *AwsVMHandler) ListVM() ([]*irs.VMInfo, error) {
	cblogger.Debug("Start")
	var vmInfoList []*irs.VMInfo

	input := &ec2.DescribeInstancesInput{
		InstanceIds: []*string{
			nil,
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: "",
		CloudOSAPI:   "ListVM()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := vmHandler.Client.DescribeInstances(input)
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
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return nil, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("Success")

	for _, i := range result.Reservations {
		for _, vm := range i.Instances {
			if isTerminatedInstance(vm) { // AWS keeps terminated instances listed for about an hour
				continue
			}
			// Build the VM from the instance already in the list response. Calling GetVM per VM
			// cost one more DescribeInstances each and, when that call failed, its error was
			// ignored and a blank VMInfo was listed.
			vmInfo := vmHandler.ExtractDescribeInstanceToVmInfo(vm)
			vmInfoList = append(vmInfoList, &vmInfo)
		}
	}

	return vmInfoList, nil
}

func ConvertVMStatusString(vmStatus string) (irs.VMStatus, error) {
	var resultStatus string
	cblogger.Infof("vmStatus : [%s]", vmStatus)

	if strings.EqualFold(vmStatus, "pending") {
		resultStatus = "Resuming" // pending also occurs while restarting after a Resume request, so it maps to Resuming
	} else if strings.EqualFold(vmStatus, "running") {
		resultStatus = "Running"
	} else if strings.EqualFold(vmStatus, "stopping") {
		resultStatus = "Suspending"
	} else if strings.EqualFold(vmStatus, "stopped") {
		resultStatus = "Suspended"
	} else if strings.EqualFold(vmStatus, "Rebooting") {
		resultStatus = "Rebooting"
	} else if strings.EqualFold(vmStatus, "shutting-down") {
		resultStatus = "Terminating"
	} else if strings.EqualFold(vmStatus, "Terminated") {
		resultStatus = "Terminated"
	} else {
		cblogger.Errorf("No mapping information found matching vmStatus [%s", vmStatus)
		return irs.VMStatus("Failed"), errors.New("Cannot find status information that matches " + vmStatus)
	}
	cblogger.Infof("VReplace VMStatus : [%s] ==> [%s]", vmStatus, resultStatus)
	return irs.VMStatus(resultStatus), nil
}

func (vmHandler *AwsVMHandler) GetVMStatus(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Infof("vmNameId : [%s]", vmIID.SystemId)

	vmID := vmIID.SystemId
	cblogger.Infof("vmID : [%s]", vmID)

	input := &ec2.DescribeInstancesInput{
		InstanceIds: []*string{
			aws.String(vmID),
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "DescribeInstances()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := vmHandler.Client.DescribeInstances(input)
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
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return irs.VMStatus("Failed"), err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug("Success", result)
	for _, i := range result.Reservations {
		for _, vm := range i.Instances {
			cblogger.Info(vmID, " EC2 Status : ", *vm.State.Name)
			vmStatus, errStatus := ConvertVMStatusString(*vm.State.Name)
			return vmStatus, errStatus
		}
	}

	return irs.VMStatus("Failed"), errors.New("Status information not found.")
}

func (vmHandler *AwsVMHandler) ListVMStatus() ([]*irs.VMStatusInfo, error) {
	cblogger.Infof("Start")
	var vmStatusList []*irs.VMStatusInfo

	input := &ec2.DescribeInstancesInput{
		InstanceIds: []*string{
			nil,
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: "ListVMStatus()",
		CloudOSAPI:   "DescribeInstances()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	result, err := vmHandler.Client.DescribeInstances(input)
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
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return nil, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("Success")

	tmpVmName := ""
	for _, i := range result.Reservations {
		for _, vm := range i.Instances {
			if isTerminatedInstance(vm) { // AWS keeps terminated instances listed for about an hour
				continue
			}
			vmStatus, _ := ConvertVMStatusString(*vm.State.Name)
			tmpVmName = ExtractVmName(vm.Tags)
			vmStatusInfo := irs.VMStatusInfo{
				IId: irs.IID{tmpVmName, *vm.InstanceId},
				VmStatus: vmStatus,
			}
			cblogger.Info(vmStatusInfo.IId.SystemId, " EC2 Status : ", vmStatusInfo.VmStatus)
			vmStatusList = append(vmStatusList, &vmStatusInfo)
		}
	}

	return vmStatusList, nil
}

// AssociatePublicIP associates an Elastic IP with an EC2 instance (a PublicIP can be used instead of the allocation ID).
func (vmHandler *AwsVMHandler) AssociatePublicIP(allocationId string, instanceId string) (bool, error) {
	cblogger.Infof("Assigning a public IP to EC2 - AllocationId: [%s], InstanceId: [%s]", allocationId, instanceId)

	// associate the Elastic IP address with the existing EC2 instance
	assocRes, err := vmHandler.Client.AssociateAddress(&ec2.AssociateAddressInput{
		AllocationId: aws.String(allocationId),
		InstanceId:   aws.String(instanceId),
	})

	cblogger.Debug(assocRes)

	if err != nil {
		cblogger.Errorf("Unable to associate IP address with %s, %v", instanceId, err)
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Errorf(aerr.Error())
			}
		} else {
			cblogger.Errorf(err.Error())
		}
		return false, err
	}

	cblogger.Info(assocRes)
	return true, nil
}

// AttachNetworkInterface attaches the given vNic to the VM.
func (vmHandler *AwsVMHandler) AttachNetworkInterface(vNicId string, instanceId string) (bool, error) {
	cblogger.Infof("Adding vNic [%s] to EC2 [%s] VM started", vNicId, instanceId)

	input := &ec2.AttachNetworkInterfaceInput{
		DeviceIndex:        aws.Int64(1),
		InstanceId:         aws.String(instanceId),
		NetworkInterfaceId: aws.String(vNicId),
	}

	result, err := vmHandler.Client.AttachNetworkInterface(input)
	cblogger.Info(result)

	if err != nil {
		cblogger.Errorf("Failed to add vNic [%s] to EC2 [%s] VM", vNicId, instanceId)
		if aerr, ok := err.(awserr.Error); ok {
			switch aerr.Code() {
			default:
				cblogger.Errorf(aerr.Error())
			}
		} else {
			cblogger.Errorf(err.Error())
		}
		return false, err
	}

	return true, nil
}

func (vmHandler *AwsVMHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID
	input := &ec2.DescribeInstancesInput{
		InstanceIds: []*string{
			nil,
		},
	}

	callLogInfo := GetCallLogScheme(vmHandler.Region, call.VM, "ListIID", "DescribeInstances()")
	start := call.Start()

	result, err := vmHandler.Client.DescribeInstances(input)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return nil, err
	}
	calllogger.Info(call.String(callLogInfo))

	for _, i := range result.Reservations {
		for _, vm := range i.Instances {
			if isTerminatedInstance(vm) { // AWS keeps terminated instances listed for about an hour
				continue
			}
			cblogger.Debugf("[%s] EC2 information retrieve", *vm.InstanceId)
			iid := irs.IID{SystemId: *vm.InstanceId}
			iidList = append(iidList, &iid)
		}
	}

	return iidList, nil
}

// isTerminatedInstance reports whether an instance is already terminated. AWS keeps terminated
// instances in DescribeInstances results for about an hour; listing them made deleted VMs show up
// as CSP-only resources (OnlyCSPList) and in ListVM/ListVMStatus.
func isTerminatedInstance(vm *ec2.Instance) bool {
	return vm != nil && vm.State != nil && aws.StringValue(vm.State.Name) == ec2.InstanceStateNameTerminated
}

// findAwsRootDiskIndex returns the index of the EBS mapping on rootDeviceName.
// AWS does not guarantee that the root volume is listed first, so the first
// usable EBS mapping is used only when no mapping matches (or the name is unknown).
// It returns -1 when no usable EBS mapping exists.
func findAwsRootDiskIndex(mappings []*ec2.InstanceBlockDeviceMapping, rootDeviceName string) int {
	first := -1
	for i, m := range mappings {
		if m == nil || m.Ebs == nil || m.Ebs.VolumeId == nil || m.DeviceName == nil {
			continue
		}
		if first < 0 {
			first = i
		}
		if rootDeviceName != "" && *m.DeviceName == rootDeviceName {
			return i
		}
	}
	return first
}

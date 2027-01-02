// Proof of Concepts for the Cloud-Barista Multi-Cloud Project.
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by zephy@mz.co.kr, 2019.09.

package resources

import (
	"encoding/base64"
	"errors"
	"io/ioutil"
	"os"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/vpc"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	cdcom "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	cim "github.com/cloud-barista/cb-spider/cloud-info-manager"
	/*
		"github.com/davecgh/go-spew/spew"
	*/)

type AlibabaVMHandler struct {
	Region    idrv.RegionInfo
	Client    *ecs.Client
	VpcClient *vpc.Client
}

// Get the size of the given image
// -1 if the lookup fails
// deprecated
func (vmHandler *AlibabaVMHandler) GetImageSize(ImageSystemId string) (int64, error) {
	cblogger.Debugf("ImageID : [%s]", ImageSystemId)

	imageRequest := ecs.CreateDescribeImagesRequest()
	imageRequest.Scheme = "https"

	imageRequest.ImageId = ImageSystemId
	imageRequest.ShowExpired = requests.NewBoolean(true) // default false returns only the latest images; true includes expired ones

	response, err := vmHandler.Client.DescribeImages(imageRequest)
	if err != nil {
		cblogger.Error(err)
		return -1, err
	}

	if len(response.Images.Image) > 0 {
		cblogger.Info(response.Images.Image[0].Size)
		imageSize := int64(response.Images.Image[0].Size)
		return imageSize, nil

	} else {
		cblogger.Error("The requested Image information [" + ImageSystemId + "] could not be found.")
		return -1, errors.New("The requested Image information [" + ImageSystemId + "] could not be found.")
	}
}

// Note: VM creation supports KeyPair or ID&PWD authentication, always with the root account; the password cannot be retrieved
//
//	The password must be 8-30 characters and include upper case, lower case, digits and/or special characters.
//
// @TODO : only the root password can be set; decide whether to reject other accounts or set the password anyway
// @TODO : decide the PublicIp charging method and bandwidth setting
func (vmHandler *AlibabaVMHandler) StartVM(vmReqInfo irs.VMReqInfo) (irs.VMInfo, error) {
	cblogger.Debug(vmReqInfo)
	zoneId := vmHandler.Region.Zone

	vpcHandler := AlibabaVPCHandler{
		Region: vmHandler.Region,
		Client: vmHandler.VpcClient,
	}

	if vmHandler.Region.TargetZone != "" { // zone resolved by the common-runtime from the subnet's metadb record
		zoneId = vmHandler.Region.TargetZone
	} else {
		subnetInfo, err := GetSubnet(vpcHandler.Client, vmReqInfo.SubnetIID.SystemId, zoneId)
		if err != nil {
			return irs.VMInfo{}, errors.New("there is no available subnet")
		}
		if subnetInfo.Zone != "" {
			zoneId = subnetInfo.Zone
		}
	}
	cblogger.Debugf("Zone : %s", zoneId)
	if zoneId == "" {
		cblogger.Error("Connection information does not contain Zone information.")
		return irs.VMInfo{}, errors.New("Connection Connection information does not contain Zone information.")
	}


	isWindows := vmReqInfo.WindowsType
	if isWindows {
		err := cdcom.ValidateWindowsPassword(vmReqInfo.VMUserPasswd)
		if err != nil {
			return irs.VMInfo{}, err
		}
	}

	// UserData from a cloud-init script file
	// A script file lets common or external changes apply without code changes
	var userData string
	if vmReqInfo.SkipDefaultUserSetup {
		// No CB-Spider script: the VM keeps the image's native account; the KeyPair (and the
		// Windows password) are set natively. UserData is passed as-is (may be empty).
		userData = vmReqInfo.UserData
	} else if vmReqInfo.UserData != "" && !isWindows {
		// the user's script replaces the cb-user template (the template is not needed)
		userData = vmReqInfo.UserData
	} else {
		rootPath := os.Getenv("CBSPIDER_ROOT")
		fileDataCloudInit, err := ioutil.ReadFile(rootPath + CBCloudInitFilePath)
		if err != nil {
			cblogger.Error(err)
			return irs.VMInfo{}, err
		}
		userData = string(fileDataCloudInit)
	}
	userDataBase64 := ""
	if userData != "" {
		userDataBase64 = base64.StdEncoding.EncodeToString([]byte(userData))
	}
	cblogger.Debugf("cloud-init data : [%s]", userDataBase64)

	//=============================
	// Security groups by SystemId
	//=============================
	cblogger.Debug("To process based on SystemId, the security group array based on IID is retrieved and converted into a security group array based on SystemId.")
	var newSecurityGroupIds []string
	//var firstSecurityGroupId string

	for _, sgId := range vmReqInfo.SecurityGroupIIDs {
		cblogger.Debugf("Security group transformation: [%s]", sgId)
		newSecurityGroupIds = append(newSecurityGroupIds, sgId.SystemId)
		//firstSecurityGroupId = sgId.SystemId
		//break
	}

	cblogger.Debug("Security group transformation complete.")
	cblogger.Debug(newSecurityGroupIds)

	// RunInstances is used because CreateInstance does not assign a PublicIp automatically
	request := ecs.CreateRunInstancesRequest()
	request.Scheme = "https"

	request.InstanceChargeType = "PostPaid" // PrePaid: subscription; PostPaid: pay-as-you-go (default)
	request.ImageId = vmReqInfo.ImageIID.SystemId
	//request.SecurityGroupIds *[]string
	request.SecurityGroupIds = &newSecurityGroupIds

	request.InstanceName = vmReqInfo.IId.NameId
	request.InstanceType = vmReqInfo.VMSpecName

	// The zone must be set because disks are zone-dependent (ignorable without disks)
	request.ZoneId = zoneId

	// Windows: set only the password and leave keypairName empty
	// Other OS: the password is used as the cb-user password
	if isWindows {
		request.Password = vmReqInfo.VMUserPasswd
	} else {
		request.KeyPairName = vmReqInfo.KeyPairIID.SystemId

		// add cb-user
		request.Password = vmReqInfo.VMUserPasswd // 8-30 characters with upper case, lower case, digits and/or special characters
		request.UserData = userDataBase64         // adds cb-user
	}

	request.VSwitchId = vmReqInfo.SubnetIID.SystemId

	// PublicIp settings
	// A public IP needs a charge type and bandwidth (1 Mbit/s or more)
	// PayByTraffic (default): billed by outbound traffic (per GB); the bandwidth is only a cap
	// PayByBandwidth: billed by the bandwidth for every hour the instance runs, used or not
	// Alibaba sets the inbound bandwidth to 10 Mbit/s when the outbound one is 10 Mbit/s or less,
	// so a low outbound value also throttles everything sent to the VM (agent uploads, package downloads).
	// PayByTraffic with the pay-as-you-go maximum keeps an idle VM free of bandwidth fees and does not throttle it.
	if vmReqInfo.AssignPublicIP == nil || *vmReqInfo.AssignPublicIP {
		request.InternetChargeType = "PayByTraffic"               // billed by outbound traffic
		request.InternetMaxBandwidthOut = requests.Integer("100") // > 0 assigns a public IP; max outbound public bandwidth in Mbit/s (0-100)
	}

	/// 0717 ///

	if vmReqInfo.TagList != nil && len(vmReqInfo.TagList) > 0 {
		vmTags := []ecs.RunInstancesTag{}
		for _, vmTag := range vmReqInfo.TagList {
			tag0 := ecs.RunInstancesTag{
				Key:   vmTag.Key,
				Value: vmTag.Value,
			}
			vmTags = append(vmTags, tag0)

		}
		request.Tag = &vmTags
	}

	// InstanceType availability is validated by RunInstances itself (no pre-check call).

	// Set the root disk type

	// Get the list available for the instance type
	if vmReqInfo.RootDiskType == "" || strings.EqualFold(vmReqInfo.RootDiskType, "default") {
		availableSystemDisksResp, err := DescribeAvailableSystemDisksByInstanceType(vmHandler.Client, vmHandler.Region.Region, zoneId, "PostPaid", "SystemDisk", vmReqInfo.VMSpecName)
		if err != nil {
			cblogger.Error(err)
			return irs.VMInfo{}, err
		}
		if len(availableSystemDisksResp.AvailableZone) == 0 {
			reason := explainNoAvailableSystemDisk(vmHandler.Client, vmHandler.Region.Region, zoneId, vmReqInfo.VMSpecName)
			newErr := fmt.Errorf("No AvailableSystemDisk for instance type '%s' in zone '%s': %s", vmReqInfo.VMSpecName, zoneId, reason)
			cblogger.Error(newErr)
			return irs.VMInfo{}, newErr
		}
		var supportedDiskTypes []string
		for _, zone := range availableSystemDisksResp.AvailableZone {
			for _, resource := range zone.AvailableResources.AvailableResource {
				for _, supportedResource := range resource.SupportedResources.SupportedResource {
					supportedDiskTypes = append(supportedDiskTypes, supportedResource.Value)
				}
			}
		}
		// get Alibaba's Meta Info
		cloudOSMetaInfo, err := cim.GetCloudOSMetaInfo("ALIBABA")
		if err != nil {
			cblogger.Error(err)
		}

		found := false
		useDiskType := ""

		// Find the DiskType in the meta list order that is also in the fetched list
		for _, metaDisk := range cloudOSMetaInfo.RootDiskType {
			if found {
				break
			}
			for _, availableDiskType := range supportedDiskTypes {
				if metaDisk == availableDiskType {
					found = true
					useDiskType = metaDisk
					break
				}
			}
		}

		if found {
			request.SystemDiskCategory = useDiskType
		} else {
			// TODO: apply the availableDisk priority if Alibaba provides one; until then use the first
			request.SystemDiskCategory = supportedDiskTypes[0]
		}
	} else {
		// Explicit RootDiskType is passed through; Alibaba validates it on RunInstances.
		useDiskType := vmReqInfo.RootDiskType
		request.SystemDiskCategory = useDiskType
	}
	//=============================
	// Change the root disk size
	//=============================
	if vmReqInfo.RootDiskSizeGiB == "" || strings.EqualFold(vmReqInfo.RootDiskSizeGiB, "default") {
		// leave untouched when no disk info is given
	} else {

		request.SystemDiskSize = vmReqInfo.RootDiskSizeGiB

	}

	// Windows OS
	if isWindows {
		//The password must be 8 to 30 characters in length
		//and contain at least three of the following character types: uppercase letters, lowercase letters, digits, and special characters.
		//Special characters include: // ( ) ` ~ ! @ # $ % ^ & * - _ + = | { } [ ] : ; ' < > , . ? /

	}

	// Create the VM
	cblogger.Debug("Create EC2 Instance")
	cblogger.Debug(request)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   zoneId,
		ResourceType: call.VM,
		ResourceName: vmReqInfo.IId.NameId,
		CloudOSAPI:   "RunInstances()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	response, err := vmHandler.Client.RunInstances(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err.Error())
		return irs.VMInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	if len(response.InstanceIdSets.InstanceIdSet) < 1 {
		return irs.VMInfo{}, errors.New("No errors have occurred, but no VMs have been created.")
	}

	//=========================================
	// Wait until the VM can be queried
	//=========================================
	newVmIID := irs.IID{SystemId: response.InstanceIdSets.InstanceIdSet[0]}

	// The VM cannot be queried right after the create request, so wait until it is Running
	// (waiting only until the status leaves NotExist with WaitForExist also worked; WaitForRun is kept until the policy is final)
	curStatus, errStatus := vmHandler.WaitForRun(newVmIID)
        if errStatus != nil {
                cblogger.Error(errStatus.Error())

               _, cleanupErr := vmHandler.TerminateVM(newVmIID)
               if cleanupErr != nil {
                       combinedErr := fmt.Errorf("VM creation failed: %v, and cleanup also failed: %v. VM may remain in cloud",
                               errStatus, cleanupErr)
                       return irs.VMInfo{}, combinedErr
               }
               return irs.VMInfo{}, errStatus
        }
	cblogger.Debug("==> Current status [%s] of the created VM [%s]", newVmIID, curStatus)

	// dataDisk attach
	for _, dataDiskIID := range vmReqInfo.DataDiskIIDs {
		err = AttachDisk(vmHandler.Client, vmHandler.Region, newVmIID, dataDiskIID)
		if err != nil {
			return irs.VMInfo{}, errors.New("Instance created but attach disk failed " + err.Error())
		}
	}

	//vmInfo, errVmInfo := vmHandler.GetVM(irs.IID{SystemId: response.InstanceId})
	vmInfo, errVmInfo := vmHandler.GetVM(newVmIID)
	if errVmInfo != nil {
		cblogger.Error(errVmInfo.Error())
		return irs.VMInfo{}, errVmInfo
	}

	// Keep DataDisks when the VM is deleted
	if len(vmInfo.DataDiskIIDs) > 0 {
		diskRequest := ecs.CreateModifyDiskAttributeRequest()
		diskRequest.Scheme = "https"
		diskRequest.DeleteWithInstance = requests.NewBoolean(false)
		diskIds := []string{}
		for _, dataDiskId := range vmInfo.DataDiskIIDs {
			diskIds = append(diskIds, dataDiskId.SystemId)
		}
		diskRequest.DiskIds = &diskIds
		if _, diskErr := vmHandler.Client.ModifyDiskAttribute(diskRequest); diskErr != nil {
			if _, cleanupErr := vmHandler.TerminateVM(newVmIID); cleanupErr != nil {
				return irs.VMInfo{}, fmt.Errorf("modifying disk attributes failed: %v, and cleanup also failed: %v. VM may remain in cloud", diskErr, cleanupErr)
			}
			return irs.VMInfo{}, errors.New("Instance creation rolled back: modifying disk attributes failed " + diskErr.Error())
		}
	}

	vmInfo.IId.NameId = vmReqInfo.IId.NameId

	// Return the account info used when the request carried it
	if vmReqInfo.VMUserPasswd != "" {
		vmInfo.VMUserPasswd = vmReqInfo.VMUserPasswd
		vmInfo.VMUserId = "root"
	}
	return vmInfo, nil
}

// WaitForExist waits until the VM can be queried (up to 30 seconds)
func (vmHandler *AlibabaVMHandler) WaitForExist(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Debug("======> After creating a VM, it's not possible to retrieve VM information immediately, so it waits until the status is not \"NotExist\" before proceeding.")

	waitStatus := "NotExist" // VM info cannot be retrieved yet

	// Poll until the VM status changes
	curRetryCnt := 0
	maxRetryCnt := 30
	for {
		curStatus, errStatus := vmHandler.GetVMStatus(vmIID)
		if errStatus != nil {
			cblogger.Error(errStatus.Error())
		}

		cblogger.Info("===>VM Status : ", curStatus)

		if curStatus != irs.VMStatus(waitStatus) { //|| curStatus == irs.VMStatus("Running") {
			cblogger.Infof("===> Suspended waiting because the VM status [%s] is not [%s].", curStatus, waitStatus)
			break
		}

		//if curStatus != irs.VMStatus(waitStatus) {
		curRetryCnt++
		cblogger.Errorf("Waiting for 1 second and then querying because the VM status is [%s].", curStatus)
		time.Sleep(time.Second * 1)
		if curRetryCnt > maxRetryCnt {
			cblogger.Errorf("Forcing termination as the VM status remains [%s] even after a long wait (%d seconds).", maxRetryCnt, waitStatus)
			return irs.VMStatus("Failed"), errors.New("After waiting for a long time, the status of the created VM did not change to [" + waitStatus + "], so the process is being terminated.")
		}
	}

	return irs.VMStatus(waitStatus), nil
}

// WaitForRun waits until the VM is Running (up to 120 seconds)
func (vmHandler *AlibabaVMHandler) WaitForRun(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Debug("======> Waiting until information retrieval is not possible immediately after VM creation because it is not running yet.")

	waitStatus := "Running"

	// Poll until the VM status changes
	curRetryCnt := 0
	maxRetryCnt := 120
	for {
		curStatus, errStatus := vmHandler.GetVMStatus(vmIID)
		if errStatus != nil {
			cblogger.Error(errStatus.Error())
		}

		cblogger.Info("===>VM Status : ", curStatus)

		if curStatus == irs.VMStatus(waitStatus) { //|| curStatus == irs.VMStatus("Running") {
			cblogger.Infof("===> Stopping the wait because the VM status is [%s].", curStatus)
			break
		}

		//if curStatus != irs.VMStatus(waitStatus) {
		curRetryCnt++
		cblogger.Debugf("The VM status is not [%s], so waiting for 1 second before querying.", waitStatus)
		time.Sleep(time.Second * 1)
		if curRetryCnt > maxRetryCnt {
			cblogger.Errorf("Forcing termination as the VM status remains unchanged as [%s] even after waiting for a long time (%d seconds).", maxRetryCnt, waitStatus)
			return irs.VMStatus("Failed"), errors.New("After waiting for a long time, the status of the created VM did not change to [" + waitStatus + "], so the process is being terminated.")
		}
	}

	return irs.VMStatus(waitStatus), nil
}

func (vmHandler *AlibabaVMHandler) ResumeVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Infof("vmID : [%s]", vmIID.SystemId)

	request := ecs.CreateStartInstanceRequest()
	request.Scheme = "https"
	request.InstanceId = vmIID.SystemId

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "StartInstance()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	curStatus, errStatus := vmHandler.GetVMStatus(vmIID)
	if errStatus != nil {
		cblogger.Error(errStatus.Error())
	}

	if curStatus != "Suspended" {
		return irs.VMStatus("Failed"), errors.New(string("The VM status is not Suspended." + curStatus))
	}
	response, err := vmHandler.Client.StartInstance(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err.Error())
		return irs.VMStatus("Failed"), err
	}
	callogger.Debug(call.String(callLogInfo))

	cblogger.Debug(response)
	return irs.VMStatus("Resuming"), nil

}

// @TODO : decide the billing policy when an instance is suspended (StopCharging / KeepCharging)
func (vmHandler *AlibabaVMHandler) SuspendVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Infof("vmID : [%s]", vmIID.SystemId)

	request := ecs.CreateStopInstanceRequest()
	request.Scheme = "https"
	request.InstanceId = vmIID.SystemId
	request.StoppedMode = "StopCharging"

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "StopInstance()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	response, err := vmHandler.Client.StopInstance(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err.Error())
		return irs.VMStatus("Failed"), err
	}
	callogger.Debug(call.String(callLogInfo))
	cblogger.Debug(response)
	return irs.VMStatus("Suspending"), nil
}

func (vmHandler *AlibabaVMHandler) RebootVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Infof("vmID : [%s]", vmIID.SystemId)

	request := ecs.CreateRebootInstanceRequest()
	request.Scheme = "https"
	request.InstanceId = vmIID.SystemId

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "RebootInstance()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	response, err := vmHandler.Client.RebootInstance(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err.Error())
		return irs.VMStatus("Failed"), err
	}
	callogger.Debug(call.String(callLogInfo))
	cblogger.Debug(response)
	return irs.VMStatus("Rebooting"), nil
}

func (vmHandler *AlibabaVMHandler) TerminateVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Infof("vmID : [%s]", vmIID.SystemId)
	request := ecs.CreateDeleteInstanceRequest()
	request.Scheme = "https"
	request.InstanceId = vmIID.SystemId
	request.Force = requests.Boolean("true")

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "DeleteInstance()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	err := retryWhileIncorrectInstanceStatus(terminateVMMaxAttempts, terminateVMRetryInterval, func() error {
		callLogStart := call.Start()
		response, err := vmHandler.Client.DeleteInstance(request)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))
			cblogger.Error(err.Error())
			return err
		}
		callogger.Debug(call.String(callLogInfo))
		cblogger.Debug(response)
		return nil
	})
	if err != nil {
		return irs.Failed, err
	}
	return irs.Terminating, nil
}

const (
	terminateVMMaxAttempts   = 40 // about 120s with terminateVMRetryInterval
	terminateVMRetryInterval = 3 * time.Second
)

// retryWhileIncorrectInstanceStatus calls fn until it succeeds, fails with an error other than
// IncorrectInstanceStatus (the instance is in a transition state), or maxAttempts is reached.
// It returns the last error, so a delete that never got accepted is reported as a failure.
func retryWhileIncorrectInstanceStatus(maxAttempts int, interval time.Duration, fn func() error) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = fn()
		if err == nil || !strings.Contains(err.Error(), "IncorrectInstanceStatus") {
			return err
		}
		if attempt < maxAttempts {
			time.Sleep(interval)
		}
	}
	return err
}

func (vmHandler *AlibabaVMHandler) GetVM(vmIID irs.IID) (irs.VMInfo, error) {
	cblogger.Infof("vmID : [%s]", vmIID.SystemId)




	instanceInfo, err := DescribeInstanceById(vmHandler.Client, vmHandler.Region, vmIID)
	if err != nil {
		// do not map an empty instance: its empty InstanceId would list every disk in the region
		cblogger.Error(err)
		return irs.VMInfo{}, err
	}
	vmInfo, err := vmHandler.ExtractDescribeInstances(&instanceInfo)
	cblogger.Debug("vmInfo", vmInfo)
	return vmInfo, err
}

func (vmHandler *AlibabaVMHandler) ExtractDescribeInstances(instanceInfo *ecs.Instance) (irs.VMInfo, error) {
	cblogger.Debug(instanceInfo)
	// Sub-lookups that fail (other than a missing sub-resource) are reported in the LookupError entry.
	var lookupErrs []string
	diskInfoList, err := DescribeDisksByInstanceId(vmHandler.Client, vmHandler.Region, irs.IID{SystemId: instanceInfo.InstanceId})
	if err != nil {
		cblogger.Errorf("failed to get the disks of VM %s: %v", instanceInfo.InstanceId, err)
		if !isAlibabaNotFoundError(err) {
			lookupErrs = append(lookupErrs, "failed to get the disks: "+err.Error())
		}
	}

	vmInfo := irs.VMInfo{
		IId:        irs.IID{NameId: instanceInfo.InstanceName, SystemId: instanceInfo.InstanceId},
		ImageIId:   irs.IID{SystemId: instanceInfo.ImageId},
		VMSpecName: instanceInfo.InstanceType,
		KeyPairIId: irs.IID{SystemId: instanceInfo.KeyPairName},
		//StartTime:  instancInfo.StartTime,

		Region:    irs.RegionInfo{Region: instanceInfo.RegionId, Zone: instanceInfo.ZoneId}, //  ex) {us-east1, us-east1-c} or {ap-northeast-2}
		VpcIID:    irs.IID{SystemId: instanceInfo.VpcAttributes.VpcId},
		SubnetIID: irs.IID{SystemId: instanceInfo.VpcAttributes.VSwitchId},
		//SecurityGroupIIds []IID // AWS, ex) sg-0b7452563e1121bb6
		//NetworkInterface string // ex) eth0
		//PublicDNS
		//PrivateIP
		//PrivateIP: instancInfo.VpcAttributes.PrivateIpAddress.IpAddress[0],
		//PrivateDNS

		//VMBootDisk  string // ex) /dev/sda1
		//VMBlockDisk string // ex)

		KeyValueList: []irs.KeyValue{{Key: "", Value: ""}},
	}
	tagList := []irs.KeyValue{}

	for _, aliTag := range instanceInfo.Tags.Tag {
		sTag := irs.KeyValue{}
		sTag.Key = aliTag.TagKey
		sTag.Value = aliTag.TagValue

		tagList = append(tagList, sTag)
	}
	vmInfo.TagList = tagList

	// Add platform info
	if instanceInfo.OSType == "windows" {
		vmInfo.Platform = irs.WINDOWS
	} else {
		vmInfo.Platform = irs.LINUX_UNIX
	}

	var dataDiskList []irs.IID
	for _, diskInfo := range diskInfoList {
		if diskInfo.Type == "system" {
			vmInfo.RootDiskType = diskInfo.Category
			vmInfo.RootDiskSizeGiB = strconv.Itoa(diskInfo.Size)
			vmInfo.RootDeviceName = diskInfo.Device
		} else {
			dataDiskList = append(dataDiskList, irs.IID{NameId: diskInfo.DiskName, SystemId: diskInfo.DiskId})
		}
	}
	if len(dataDiskList) > 0 {
		vmInfo.DataDiskIIDs = dataDiskList
	}

	// Collect all NICs with DeviceIndex, PrivateIPs, and PublicIPs (AWS-compatible pattern).
	// Alibaba ECS returns NICs ordered: index 0 is the primary (eth0) NIC.
	var allPublicIPs []string
	var vmNICs []irs.VMNICInfo
	for deviceIndex, ni := range instanceInfo.NetworkInterfaces.NetworkInterface {
		nicInfo := irs.VMNICInfo{
			IId:        irs.IID{NameId: ni.NetworkInterfaceId, SystemId: ni.NetworkInterfaceId},
			MACAddress: ni.MacAddress,
			DeviceIndex: deviceIndex,
		}
		if ni.VSwitchId != "" {
			nicInfo.SubnetIID = irs.IID{SystemId: ni.VSwitchId}
		}
		var privateIPs, publicIPs []string
		for _, pip := range ni.PrivateIpSets.PrivateIpSet {
			if pip.PrivateIpAddress != "" {
				privateIPs = append(privateIPs, pip.PrivateIpAddress)
				pubIP := ""
				if pip.AssociatedPublicIp.PublicIpAddress != "" {
					pubIP = pip.AssociatedPublicIp.PublicIpAddress
				}
				publicIPs = append(publicIPs, pubIP)
			}
		}
		// Fallback: use PrimaryIpAddress if PrivateIpSets is empty
		if len(privateIPs) == 0 && ni.PrimaryIpAddress != "" {
			privateIPs = []string{ni.PrimaryIpAddress}
			publicIPs = []string{""}
		}

		// DescribeInstances does NOT return EIP info for ENI-level EIP associations
		// (InstanceType=NetworkInterface). Fetch EIPs per NIC via DescribeEipAddresses.
		if ni.NetworkInterfaceId != "" {
			eipReq := vpc.CreateDescribeEipAddressesRequest()
			eipReq.RegionId = vmHandler.Region.Region
			eipReq.AssociatedInstanceType = "NetworkInterface"
			eipReq.AssociatedInstanceId = ni.NetworkInterfaceId
			eipReq.PageSize = "50"
			eipResp, eipErr := vmHandler.VpcClient.DescribeEipAddresses(eipReq)
			if eipErr != nil && !isAlibabaNotFoundError(eipErr) {
				cblogger.Errorf("failed to get the EIPs of NIC %s: %v", ni.NetworkInterfaceId, eipErr)
				lookupErrs = append(lookupErrs, fmt.Sprintf("failed to get the EIPs of NIC %s: %v", ni.NetworkInterfaceId, eipErr))
			}
			if eipErr == nil && eipResp != nil {
				// Build a privateIP→EIP map for this NIC
				eipMap := make(map[string]string) // privateIP → publicIP
				for _, eip := range eipResp.EipAddresses.EipAddress {
					if eip.PrivateIpAddress != "" && eip.IpAddress != "" {
						eipMap[eip.PrivateIpAddress] = eip.IpAddress
					} else if eip.IpAddress != "" && len(privateIPs) > 0 {
						// No PrivateIpAddress field: map to primary IP of this NIC
						eipMap[privateIPs[0]] = eip.IpAddress
					}
				}
				// Overlay EIP info onto publicIPs (index-aligned with privateIPs)
				for i, privIP := range privateIPs {
					if pub, ok := eipMap[privIP]; ok && pub != "" {
						if i < len(publicIPs) {
							publicIPs[i] = pub
						} else {
							publicIPs = append(publicIPs, pub)
						}
					}
				}
			}
		}

		// For the primary NIC (index 0), also check instance-level EIP/PublicIP.
		// Instance-level EIPs (InstanceType=EcsInstance) are NOT returned by ENI-level DescribeEipAddresses.
		// They appear in instanceInfo.EipAddress or instanceInfo.PublicIpAddress instead.
		if deviceIndex == 0 && len(publicIPs) > 0 && publicIPs[0] == "" {
			instancePubIP := ""
			if instanceInfo.EipAddress.IpAddress != "" {
				instancePubIP = instanceInfo.EipAddress.IpAddress
			} else if len(instanceInfo.PublicIpAddress.IpAddress) > 0 {
				instancePubIP = instanceInfo.PublicIpAddress.IpAddress[0]
			}
			if instancePubIP != "" {
				publicIPs[0] = instancePubIP
			}
		}

		nicInfo.PrivateIPs = privateIPs
		nicInfo.PublicIPs = publicIPs
		allPublicIPs = append(allPublicIPs, publicIPs...)
		// Primary NIC (index 0) sets VM-level IPs
		if deviceIndex == 0 {
			if len(privateIPs) > 0 {
				vmInfo.PrivateIP = privateIPs[0]
			}
			if len(publicIPs) > 0 && publicIPs[0] != "" {
				vmInfo.PublicIP = publicIPs[0]
			}
			vmInfo.NetworkInterface = ni.NetworkInterfaceId
		}
		vmNICs = append(vmNICs, nicInfo)
	}
	if len(allPublicIPs) > 0 {
		vmInfo.PublicIPs = allPublicIPs
	}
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

	vmInfo.VMUserId = CBDefaultVmUserName // always return cb-user as VMUserId

	// PrivateIpAddress is missing when the VM is queried right after creation
	// Fallback: if no NICs returned yet, use VpcAttributes
	if vmInfo.PrivateIP == "" {
		if len(instanceInfo.VpcAttributes.PrivateIpAddress.IpAddress) > 0 {
			vmInfo.PrivateIP = instanceInfo.VpcAttributes.PrivateIpAddress.IpAddress[0]
		}
	}

	/*
		if !reflect.ValueOf(reservation.Instances[0].PublicDnsName).IsNil() {
			vmInfo.PublicDNS = *reservation.Instances[0].PublicDnsName
		}
	*/

	//VMUserId
	//VMUserPasswd
	//NetworkInterfaceId

	// Fallback: if no public IP from NICs, use instance-level PublicIpAddress
	if vmInfo.PublicIP == "" {
		if len(instanceInfo.PublicIpAddress.IpAddress) > 0 {
			vmInfo.PublicIP = instanceInfo.PublicIpAddress.IpAddress[0]
		}
	}

	for _, security := range instanceInfo.SecurityGroupIds.SecurityGroupId {
		//vmInfo.SecurityGroupIds = append(vmInfo.SecurityGroupIds, *security.GroupId)
		vmInfo.SecurityGroupIIds = append(vmInfo.SecurityGroupIIds, irs.IID{SystemId: security})
	}

	timeLen := len(instanceInfo.CreationTime)
	cblogger.Infof("Server startup time format conversion processing")
	cblogger.Infof("======> Length of creation time [%s]", timeLen)
	if timeLen > 7 {
		cblogger.Infof("======> Last character of creation time [%s]", instanceInfo.CreationTime[timeLen-1:])
		var NewStartTime string
		if instanceInfo.CreationTime[timeLen-1:] == "Z" && timeLen == 17 {
			NewStartTime = instanceInfo.CreationTime[:timeLen-1] + ":00Z"
			cblogger.Infof("======> Final string conversion: [%s]", NewStartTime)
		} else {
			NewStartTime = instanceInfo.CreationTime
		}

		cblogger.Infof("Convert StartTime string [%s] to time.time", NewStartTime)

		t, err := time.Parse(time.RFC3339, NewStartTime)
		if err != nil {
			cblogger.Error(err)
			return irs.VMInfo{}, err
		} else {
			cblogger.Debug("======> [%v]", t)
			vmInfo.StartTime = t
		}
	}
	vmInfo.KeyValueList = irs.StructToKeyValueList(instanceInfo)
	for _, msg := range lookupErrs {
		vmInfo.KeyValueList = addLookupError(vmInfo.KeyValueList, msg)
	}
	return vmInfo, nil
}

// vmLookupErrorKey is the KeyValueList key that ListVM sets on a VM it could not convert.
const vmLookupErrorKey = "LookupError"

func (vmHandler *AlibabaVMHandler) ListVM() ([]*irs.VMInfo, error) {
	cblogger.Infof("Start")

	//request := ecs.CreateDescribeInstancesRequest()
	//request.Scheme = "https"
	//
	//// logger for HisCall
	//callogger := call.GetLogger("HISCALL")
	//callLogInfo := call.CLOUDLOGSCHEMA{
	//	CloudOS:      call.ALIBABA,
	//	RegionZone:   vmHandler.Region.Zone,
	//	ResourceType: call.VM,
	//	ResourceName: "ListVM()",
	//	CloudOSAPI:   "DescribeInstances()",
	//	ElapsedTime:  "",
	//	ErrorMSG:     "",
	//}
	//
	//callLogStart := call.Start()
	//response, err := vmHandler.Client.DescribeInstances(request)
	//callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	//
	//if err != nil {
	//	callLogInfo.ErrorMSG = err.Error()
	//	callogger.Error(call.String(callLogInfo))
	//	cblogger.Error(err.Error())
	//	return nil, err
	//}
	//callogger.Info(call.String(callLogInfo))
	//cblogger.Info(response)

	resultInstanceList, err := DescribeInstances(vmHandler.Client, vmHandler.Region, nil)
	if err != nil {
		return nil, err
	}
	// Build each item from the DescribeInstances result instead of a GetVM call per VM: a VM
	// deleted after the list call failed the whole list. A VM that cannot be converted is kept
	// with its IID and the error in its KeyValueList.
	vmInfoList := []*irs.VMInfo{}
	for i := range resultInstanceList {
		curInstance := &resultInstanceList[i]
		vmInfo, errVmInfo := vmHandler.ExtractDescribeInstances(curInstance)
		if errVmInfo != nil {
			cblogger.Error(errVmInfo.Error())
			vmInfo = irs.VMInfo{
				IId: irs.IID{NameId: curInstance.InstanceName, SystemId: curInstance.InstanceId},
				KeyValueList: []irs.KeyValue{{Key: vmLookupErrorKey,
					Value: fmt.Sprintf("failed to read the VM %s: %v", curInstance.InstanceId, errVmInfo)}},
			}
		}
		vmInfoList = append(vmInfoList, &vmInfo)
	}
	cblogger.Debug(vmInfoList)
	return vmInfoList, nil
}

// SHUTTING-DOWN / TERMINATED
func (vmHandler *AlibabaVMHandler) GetVMStatus(vmIID irs.IID) (irs.VMStatus, error) {
	vmID := vmIID.SystemId
	cblogger.Infof("vmID : [%s]", vmID)

	request := ecs.CreateDescribeInstanceStatusRequest()
	request.Scheme = "https"
	request.InstanceId = &[]string{vmIID.SystemId}
	cblogger.Infof("request : [%v]", request)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmIID.SystemId,
		CloudOSAPI:   "DescribeInstanceStatus()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	response, err := vmHandler.Client.DescribeInstanceStatus(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err.Error())
		return irs.VMStatus("Failed"), err
	}
	callogger.Debug(call.String(callLogInfo))

	cblogger.Debug("Success", response)
	if response.TotalCount < 1 {
		//return irs.VMStatus("Failed"), errors.New("Notfound: '" + vmIID.SystemId + "' VM Not found")
		return irs.VMStatus("NotExist"), nil
	}

	for _, vm := range response.InstanceStatuses.InstanceStatus {
		cblogger.Infof("Req VM:[%s] / Cur VM:[%s] / ECS Status : [%s]", vmID, vm.InstanceId, vm.Status)
		vmStatus, errStatus := vmHandler.ConvertVMStatusString(vm.Status)
		if errStatus != nil {
			cblogger.Error(errStatus.Error())
			return irs.VMStatus("Failed"), errStatus
		}
		return vmStatus, errStatus
	}

	return irs.VMStatus("Failed"), errors.New("No status information found.")
}

// Alibaba VM life cycle: https://www.alibabacloud.com/help/doc-detail/25380.htm
/*
const (
        Creating VMStatus = “Creating" // from launch to running
        Running VMStatus = “Running"
        Suspending VMStatus = “Suspending" // from running to suspended
        Suspended  VMStatus = “Suspended"
        Resuming VMStatus = “Resuming" // from suspended to running
        Rebooting VMStatus = “Rebooting" // from running to running
        Terminating VMStatus = “Terminating" // from running, suspended to terminated
        Terminated  VMStatus = “Terminated“
        NotExist  VMStatus = “NotExist“  // VM does not exist
        Failed  VMStatus = “Failed“
)
<Final states>
Running: the VM is running
Suspended: the VM is suspended
Failed: the VM stopped because of an error
Terminated: the VM is terminated
<Transition states>
Creating: the VM is being created
Suspending: the VM is being suspended
Resuming: the VM is being resumed
Rebooting: the VM is being rebooted
Terminating: the VM is being terminated
*/
// ECS has no deleting/releasing status: an instance released with DeleteInstance (Force=true) stays
// Running until it disappears. The ECS status is reported as is (no Terminating is made up while
// TerminateVM waits), so GetVMStatus/ListVMStatus show Running during the release.
func (vmHandler *AlibabaVMHandler) ConvertVMStatusString(vmStatus string) (irs.VMStatus, error) {
	var resultStatus string
	cblogger.Infof("vmStatus : [%s]", vmStatus)

	if strings.EqualFold(vmStatus, "Pending") {
		resultStatus = "Creating"
	} else if strings.EqualFold(vmStatus, "Starting") {
		resultStatus = "Resuming" // restarting after a Resume request is mapped to Resuming
	} else if strings.EqualFold(vmStatus, "Running") {
		resultStatus = "Running"
	} else if strings.EqualFold(vmStatus, "Stopping") {
		resultStatus = "Suspending"
	} else if strings.EqualFold(vmStatus, "Stopped") {
		resultStatus = "Suspended"
	} else {
		cblogger.Errorf("Cannot find mapping information matching vmStatus [%s].", vmStatus)
		return irs.VMStatus("Failed"), errors.New("Cannot find CB VM status information matching " + vmStatus)
	}
	cblogger.Infof("Replace VMStatus : [%s] ==> [%s]", vmStatus, resultStatus)
	return irs.VMStatus(resultStatus), nil
}

func (vmHandler *AlibabaVMHandler) ListVMStatus() ([]*irs.VMStatusInfo, error) {
	cblogger.Infof("Start")

	request := ecs.CreateDescribeInstanceStatusRequest()
	request.Scheme = "https"
	request.PageNumber = requests.NewInteger(1)
	request.PageSize = requests.NewInteger(100)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: "ListVMStatus()",
		CloudOSAPI:   "DescribeInstanceStatus()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	var vmInfoList []*irs.VMStatusInfo
	curPage := 1
	callLogStart := call.Start()
	for {
		response, err := vmHandler.Client.DescribeInstanceStatus(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))
			cblogger.Error(err.Error())
			return nil, err
		}

		cblogger.Info("Success", response)
		for _, vm := range response.InstanceStatuses.InstanceStatus {
			cblogger.Infof("Cur VM:[%s] / ECS Status : [%s]", vm.InstanceId, vm.Status)
			vmStatus, errStatus := vmHandler.ConvertVMStatusString(vm.Status)
			if errStatus != nil {
				// An unknown status must not fail the status list of every VM.
				cblogger.Error(errStatus.Error())
				vmStatus = irs.Failed
			}
			curVmStatusInfo := irs.VMStatusInfo{IId: irs.IID{SystemId: vm.InstanceId}, VmStatus: vmStatus}
			vmInfoList = append(vmInfoList, &curVmStatusInfo)
		}

		if len(vmInfoList) >= response.TotalCount {
			break
		}
		curPage++
		request.PageNumber = requests.NewInteger(curPage)
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	return vmInfoList, nil
}

// deprecated
func (vmHandler *AlibabaVMHandler) getDiskInfo(instanceId string) ecs.Disk {

	diskRequest := ecs.CreateDescribeDisksRequest()
	diskRequest.Scheme = "https"

	diskRequest.InstanceId = instanceId

	response, err := vmHandler.Client.DescribeDisks(diskRequest)
	if err != nil {
		cblogger.Error(err.Error())
	}
	cblogger.Info("response: ", response)

	return response.Disks.Disk[0]
}

func (vmHandler *AlibabaVMHandler) ListIID() ([]*irs.IID, error) {
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: "ListIID()",
		CloudOSAPI:   "DescribeInstances()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	iidList, err := DescribeInstancesIdOnly(vmHandler.Client, vmHandler.Region)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callogger.Error(call.String(callLogInfo))
		return iidList, err
	}

	return iidList, nil
}

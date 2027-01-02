// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by ETRI, 2021.12.
// Updated by ETRI, 2024.01.
// Updated by ETRI, 2024.04.

package resources

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // To prevent 'unknown time zone Asia/Seoul' error

	"github.com/cloud-barista/nhncloud-sdk-go/openstack/compute/v2/extensions/bootfromvolume"

	// "github.com/davecgh/go-spew/spew"

	nhnsdk "github.com/cloud-barista/nhncloud-sdk-go"
	"github.com/cloud-barista/nhncloud-sdk-go/openstack/blockstorage/v2/volumes"
	"github.com/cloud-barista/nhncloud-sdk-go/openstack/compute/v2/extensions/attachinterfaces"
	"github.com/cloud-barista/nhncloud-sdk-go/openstack/compute/v2/extensions/floatingips"
	"github.com/cloud-barista/nhncloud-sdk-go/openstack/compute/v2/extensions/keypairs"
	secgroups "github.com/cloud-barista/nhncloud-sdk-go/openstack/compute/v2/extensions/secgroups"
	"github.com/cloud-barista/nhncloud-sdk-go/openstack/compute/v2/extensions/startstop"
	"github.com/cloud-barista/nhncloud-sdk-go/openstack/compute/v2/flavors"
	comimages "github.com/cloud-barista/nhncloud-sdk-go/openstack/compute/v2/images" // compute/v2/images
	"github.com/cloud-barista/nhncloud-sdk-go/openstack/compute/v2/servers"
	nhnl3fips "github.com/cloud-barista/nhncloud-sdk-go/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/cloud-barista/nhncloud-sdk-go/openstack/networking/v2/ports"

	//	images "github.com/cloud-barista/nhncloud-sdk-go/openstack/imageservice/v2/images" // imageservice/v2/images : For Visibility parameter

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const (
	DefaultVMUserName       string = "cb-user"
	DefaultWindowsUserName  string = "cb-user"
	UbuntuCloudInitFilePath string = "/cloud-driver-libs/.cloud-init-nhn/cloud-init-ubuntu"
	WinCloudInitFilePath    string = "/cloud-driver-libs/.cloud-init-nhn/cloud-init-windows"
	DefaultDiskSize         string = "20"
	DefaultWinRootDiskSize  string = "50"
	DefaultNodeRootDiskSize string = "30"
)

type NhnCloudVMHandler struct {
	RegionInfo    idrv.RegionInfo
	VMClient      *nhnsdk.ServiceClient
	ImageClient   *nhnsdk.ServiceClient
	NetworkClient *nhnsdk.ServiceClient
	VolumeClient  *nhnsdk.ServiceClient
}

func (vmHandler *NhnCloudVMHandler) getRawVM(vmIId irs.IID) (servers.Server, error) {
	if vmIId.SystemId == "" && vmIId.NameId == "" {
		return servers.Server{}, errors.New("invalid IID")
	}
	if vmIId.SystemId == "" {
		pager, err := servers.List(vmHandler.VMClient, nil).AllPages()
		if err != nil {
			return servers.Server{}, err
		}
		rawServers, err := servers.ExtractServers(pager)
		if err != nil {
			return servers.Server{}, err
		}
		for _, vm := range rawServers {
			if vm.Name == vmIId.NameId {
				return vm, nil
			}
		}
		return servers.Server{}, errors.New("VM not found")
	} else {
		vm, err := servers.Get(vmHandler.VMClient, vmIId.SystemId).Extract()
		if err != nil {
			return servers.Server{}, err
		}

		return *vm, nil
	}
}

// rootDiskSizeForImage returns the root volume size (GB) for the image: the image's MinDisk
// raises the default size, but a requested size smaller than MinDisk is an error.
func rootDiskSizeForImage(size, minDisk int, sizeRequested bool) (int, error) {
	if size >= minDisk {
		return size, nil
	}
	if sizeRequested {
		return 0, fmt.Errorf("RootDiskSizeGiB %dGiB is smaller than the image minimum disk size %dGiB", size, minDisk)
	}
	return minDisk, nil
}

func (vmHandler *NhnCloudVMHandler) StartVM(vmReqInfo irs.VMReqInfo) (irs.VMInfo, error) {
	cblogger.Info("NHN Cloud Driver: called StartVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Region, call.VM, vmReqInfo.IId.NameId, "StartVM()")

	if strings.EqualFold(vmReqInfo.IId.NameId, "") {
		newErr := fmt.Errorf("Invalid VM NameId!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}

	// # Check whether the Routing Table (of the VPC) is connected to an Internet Gateway
	vpcHandler := NhnCloudVPCHandler{
		NetworkClient: vmHandler.NetworkClient,
	}
	if vmReqInfo.AssignPublicIP == nil || *vmReqInfo.AssignPublicIP {
		isConnectedToGateway, err := vpcHandler.isConnectedToGateway(vmReqInfo.VpcIID.SystemId)
		if err != nil {
			newErr := fmt.Errorf("Failed to Check whether the VPC connected to an Internet Gateway : [%v]", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}

		if !isConnectedToGateway {
			newErr := fmt.Errorf("Routing Table of the VPC need to be connected to an Internet Gateway to use Public IP!!")
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}
	}

	// Get VM SpecId with the name
	vmSpecId, err := getVMSpecIdWithName(vmHandler.VMClient, vmReqInfo.VMSpecName)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get VMSpec ID with the name : %v", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}
	cblogger.Infof("# vmSpecId : [%s]", vmSpecId)

	// Get SecurityGroupId list (SystemIds are resolved by the common-runtime)
	var sgIdList []string
	for _, sgIID := range vmReqInfo.SecurityGroupIIDs {
		sgIdList = append(sgIdList, sgIID.SystemId)
	}

	// # Preparing for UserData String for Linux and Windows Platform
	var initUserData *string
	var keyPairId string
	if !strings.EqualFold(vmReqInfo.KeyPairIID.SystemId, "") {
		keyPairId = vmReqInfo.KeyPairIID.SystemId
	} else {
		keyPairId = vmReqInfo.KeyPairIID.NameId
	}
	// Windows/Linux is resolved by the common-runtime (WindowsType); Public/MyImage both use the same userdata path.
	if vmReqInfo.SkipDefaultUserSetup {
		// No CB-Spider script (no cb-user template, no Windows password script): the VM keeps the
		// image's native account; the KeyPair is injected natively through KeyName. UserData as-is.
		userData := vmReqInfo.UserData
		initUserData = &userData
	} else if vmReqInfo.WindowsType {
		var createErr error
		initUserData, createErr = vmHandler.createWinInitUserData(vmReqInfo.VMUserPasswd)
		if createErr != nil {
			newErr := fmt.Errorf("Failed to Create Cloud-Init Script with the Password : [%v]", createErr)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}
	} else {
		var createErr error
		initUserData, createErr = vmHandler.createLinuxInitUserData(vmReqInfo.ImageIID, keyPairId)
		if createErr != nil {
			newErr := fmt.Errorf("Failed to Create Cloud-Init Script with the KeyPairId : [%v]", createErr)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}
	}
	if vmReqInfo.UserData != "" && !vmReqInfo.WindowsType {
		userData := vmReqInfo.UserData
		initUserData = &userData
	}

	// Preparing VM Creation Options
	serverCreateOpts := servers.CreateOpts{
		Name:           vmReqInfo.IId.NameId,
		SecurityGroups: sgIdList,
		ImageRef:       vmReqInfo.ImageIID.SystemId,
		FlavorRef:      vmSpecId,
		Networks: []servers.Network{
			{UUID: vmReqInfo.VpcIID.SystemId},
		},
		UserData: []byte(*initUserData), // Apply cloud-init script
	}
	if vmReqInfo.SkipDefaultUserSetup && vmReqInfo.UserData == "" {
		serverCreateOpts.UserData = nil // no user data at all
	}
	if vmHandler.RegionInfo.TargetZone != "" {
		serverCreateOpts.AvailabilityZone = vmHandler.RegionInfo.TargetZone
	} else if vmHandler.RegionInfo.Zone != "" {
		serverCreateOpts.AvailabilityZone = vmHandler.RegionInfo.Zone
	}

	// Add KeyPair Name
	createOpts := keypairs.CreateOptsExt{
		KeyName: vmReqInfo.KeyPairIID.NameId,
	}

	nhnVMSpecType := vmReqInfo.VMSpecName[:2] // Ex) u2 or m2 or c2 ...
	cblogger.Infof("# nhnVMSpecType : [%s]", nhnVMSpecType)

	reqDiskType := vmReqInfo.RootDiskType // 'default', 'General_HDD' or 'General_SSD'
	reqDiskSize := vmReqInfo.RootDiskSizeGiB

	// Set VM RootDiskType
	if strings.EqualFold(reqDiskType, "General_HDD") {
		reqDiskType = HDD // "General HDD"
	} else if strings.EqualFold(reqDiskType, "General_SSD") {
		reqDiskType = SSD // "General SSD"
	}

	// In case, Volume Type is not specified.
	if strings.EqualFold(reqDiskType, "") || strings.EqualFold(reqDiskType, "default") {
		reqDiskType = HDD
	}

	// When Volume Type is Incorrect

	var reqDiskSizeInt int
	// Set VM RootDiskSize
	// When Volume Size is not specified.
	if vmReqInfo.WindowsType {
		if strings.EqualFold(reqDiskSize, "") || strings.EqualFold(reqDiskSize, "default") {
			reqDiskSize = DefaultWinRootDiskSize
		}
		reqDiskSizeInt, err = strconv.Atoi(reqDiskSize)
		if err != nil {
			newErr := fmt.Errorf("Failed to Convert diskSize to int type. [%v]", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}

		// Volume Size must be more than 50GB and less than 1000GB (for Windows OS)
	} else {
		sizeRequested := !strings.EqualFold(reqDiskSize, "") && !strings.EqualFold(reqDiskSize, "default")
		if !sizeRequested {
			reqDiskSize = DefaultDiskSize
		}
		reqDiskSizeInt, err = strconv.Atoi(reqDiskSize)
		if err != nil {
			newErr := fmt.Errorf("Failed to Convert diskSize to int type. [%v]", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}

		// Volume Size must be more than 20GB and less than 1000GB (for Linux OS)
		// u2 specs boot from the local disk and do not use the requested size
		if !strings.EqualFold(nhnVMSpecType, "u2") {
			if nhnImage, getErr := comimages.Get(vmHandler.VMClient, vmReqInfo.ImageIID.SystemId).Extract(); getErr == nil {
				reqDiskSizeInt, err = rootDiskSizeForImage(reqDiskSizeInt, nhnImage.MinDisk, sizeRequested)
				if err != nil {
					cblogger.Error(err.Error())
					LoggingError(callLogInfo, err)
					return irs.VMInfo{}, err
				}
			}
		}
	}

	start := call.Start()
	createOpts.CreateOptsBuilder = serverCreateOpts

	var newNhnVM *servers.Server
	if strings.EqualFold(nhnVMSpecType, "u2") { // Only HDD and Default RootDiskSize according to the VMSpec
		// u2 specs boot from a local disk whose size is fixed by the spec, so a requested root disk type
		// or size is not applied (NHN ignores the size too). It is ignored rather than rejected because
		// CB-Tumblebug resends the root disk settings when it adds nodes.
		isSet := func(v string) bool { return v != "" && !strings.EqualFold(v, "default") }
		if isSet(vmReqInfo.RootDiskType) || isSet(vmReqInfo.RootDiskSizeGiB) {
			cblogger.Warnf("RootDiskType %q and RootDiskSizeGiB %q are ignored for VM %s: a %s spec uses a local root disk of a fixed size", vmReqInfo.RootDiskType, vmReqInfo.RootDiskSizeGiB, vmReqInfo.IId.NameId, vmReqInfo.VMSpecName)
		}
		newNhnVM, err = servers.Create(vmHandler.VMClient, createOpts).Extract()
		if err != nil {
			newErr := fmt.Errorf("Failed to Create a VM with the Local Disk!! [%v]", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}
	} else {
		blockDeviceSet := []bootfromvolume.BlockDevice{
			{
				UUID:       vmReqInfo.ImageIID.SystemId,
				SourceType: bootfromvolume.SourceImage,
				// Note) In case of 'MyImage', SourceType is 'SourceImage', too.  Not 'bootfromvolume.SourceSnapshot'
				VolumeType:          reqDiskType,
				VolumeSize:          reqDiskSizeInt,
				DestinationType:     bootfromvolume.DestinationVolume, // Destination_type must be 'Volume'. Not 'bootfromvolume.DestinationLocal' when Not u2 type.
				DeleteOnTermination: true,
			},
		}

		bootOpts := bootfromvolume.CreateOptsExt{
			CreateOptsBuilder: createOpts,
			BlockDevice:       blockDeviceSet,
		}
		newNhnVM, err = bootfromvolume.Create(vmHandler.VMClient, bootOpts).Extract()
		if err != nil {
			newErr := fmt.Errorf("Failed to Create a VM with the Block Storage Volume!! [%v]", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}
	}
	LoggingInfo(callLogInfo, start)

	// Because there are functions that use NameID, input NameId too
	newVMIID := irs.IID{NameId: vmReqInfo.IId.NameId, SystemId: newNhnVM.ID}

	// Wait for created VM info to be inquired
	curStatus, errStatus := vmHandler.waitToGetVMInfo(newVMIID)
	if errStatus != nil {
		newErr := fmt.Errorf("Failed to Wait to Get VM Info!! [%v]", errStatus)
		if errors.Is(errStatus, errNhnVMErrorState) {
			// Delete the failed VM, so that it is not left on NHN Cloud without a Spider record.
			if _, termErr := vmHandler.TerminateVM(newVMIID); termErr != nil {
				newErr = fmt.Errorf("%v, and failed to delete the failed VM [%s]: %v", newErr, newNhnVM.ID, termErr)
			} else {
				newErr = fmt.Errorf("%v (the failed VM [%s] is being deleted)", newErr, newNhnVM.ID)
			}
		}
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}
	cblogger.Infof("==> VM status of [%s] : [%s]", newVMIID.NameId, curStatus)

	// Set Disk Attachment Info
	diskHandler := NhnCloudDiskHandler{
		RegionInfo:   vmHandler.RegionInfo,
		VMClient:     vmHandler.VMClient,
		VolumeClient: vmHandler.VolumeClient,
	}
	if len(vmReqInfo.DataDiskIIDs) != 0 {
		for _, DataDiskIID := range vmReqInfo.DataDiskIIDs {
			_, err := diskHandler.AttachDisk(DataDiskIID, newVMIID)
			if err != nil {
				newErr := fmt.Errorf("Failed to Attach the Disk Volume to the VM!! [%v]", err)
				cblogger.Error(newErr.Error())
				LoggingError(callLogInfo, newErr)
				return irs.VMInfo{}, newErr
			}
			cblogger.Infof("# Disk [%s] Attached Successfully!!", DataDiskIID.SystemId)
		}
	}

	// To Check VM Deployment Status
	nhnVM, err := servers.Get(vmHandler.VMClient, newNhnVM.ID).Extract()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get VMInfo : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}

	if !strings.EqualFold(nhnVM.Status, "active") {
		// Return the VM info anyway: an empty VMInfo would be registered in Spider without the VM's ID.
		cblogger.Warnf("The new VM [%s] is in status [%s], not active; no public IP is associated", newNhnVM.ID, nhnVM.Status)
	}
	if strings.EqualFold(nhnVM.Status, "active") {
		if vmReqInfo.AssignPublicIP == nil || *vmReqInfo.AssignPublicIP {
			// Associate Public IP to the VM
			if ok, err := vmHandler.associatePublicIP(nhnVM.ID); !ok {
				newErr := fmt.Errorf("Failed to Start VM. Failed to Associate PublicIP : %v", err)
				cblogger.Error(newErr.Error())
				LoggingError(callLogInfo, newErr)
				return irs.VMInfo{}, newErr
			}
			// Get Final VM info
			var getErr error
			nhnVM, getErr = servers.Get(vmHandler.VMClient, nhnVM.ID).Extract()
			if getErr != nil {
				newErr := fmt.Errorf("Failed to Get New VM Info. %s", getErr)
				cblogger.Error(newErr.Error())
				LoggingError(callLogInfo, newErr)
				return irs.VMInfo{}, newErr
			}
		}
	}

	vmInfo, mappingErr := vmHandler.mappingVMInfo(*nhnVM)
	if mappingErr != nil {
		newErr := fmt.Errorf("failed to map the new VM info: %v", mappingErr)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}
	return vmInfo, nil
}

func (vmHandler *NhnCloudVMHandler) SuspendVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("NHN Cloud Driver: called SuspendVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Region, call.VM, vmIID.SystemId, "SuspendVM()")

	var resultStatus string

	cblogger.Info("Start Get VM Status...")
	vm, vmStatus, err := vmHandler.getVMStatus(vmIID)
	if err != nil {
		cblogger.Errorf("[%s] Failed to Get the VM Status of VM : ", vm.ID)
		cblogger.Error(err)
		LoggingError(callLogInfo, err)
		return irs.VMStatus("Failed to Get the VM Status of VM. "), err
	} else {
		cblogger.Infof("Succeeded in Getting the VM Status of [%s] : [%s]", vm.ID, vmStatus)
	}

	if strings.EqualFold(string(vmStatus), "Suspended") {
		resultStatus = "The VM has already been Suspended."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Rebooting") {
		resultStatus = "The VM is in the process of Rebooting."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Deleted") {
		resultStatus = "The VM has been Deleted."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Creating") {
		resultStatus = "The VM is in the process of Creating."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Terminating") {
		resultStatus = "The VM is in the process of Terminating."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else {
		start := call.Start()
		err := startstop.Stop(vmHandler.VMClient, vm.ID).Err
		if err != nil {
			newErr := fmt.Errorf("Failed to Suspend the VM!! : [%v] ", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.Failed, newErr
		}
		LoggingInfo(callLogInfo, start)
	}

	return irs.Suspending, nil
}

func (vmHandler *NhnCloudVMHandler) ResumeVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("NHN Cloud Driver: called ResumeVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Region, call.VM, vmIID.NameId, "ResumeVM()")

	var resultStatus string

	cblogger.Info("Start Get VM Status...")
	vm, vmStatus, err := vmHandler.getVMStatus(vmIID)
	if err != nil {
		cblogger.Errorf("Failed to Get the VM Status of : [%s]", vm.ID)
		cblogger.Error(err)
		LoggingError(callLogInfo, err)
		return irs.VMStatus("Failed. "), err
	} else {
		cblogger.Infof("Succeeded in Getting the VM Status of [%s] : [%s]", vm.ID, vmStatus)
	}

	if strings.EqualFold(string(vmStatus), "Running") {
		resultStatus = "The VM is Running. Cannot be Resumed!!"
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Rebooting") {
		resultStatus = "The VM is in the process of Rebooting. Cannot be Resumed"
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Terminating") {
		resultStatus = "The VM is already in the process of Terminating. Cannot be Resumed"
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Deleted") {
		resultStatus = "The VM has been Deleted. Cannot be Resumed"
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Creating") {
		resultStatus = "The VM is in the process of Creating. Cannot be Resumed"
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else {
		start := call.Start()
		err := startstop.Start(vmHandler.VMClient, vm.ID).Err
		if err != nil {
			newErr := fmt.Errorf("Failed to Start the VM!! : [%v] ", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.Failed, newErr
		}
		LoggingInfo(callLogInfo, start)

		return irs.Resuming, nil
	}
}

func (vmHandler *NhnCloudVMHandler) RebootVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("NHN Cloud Driver: called RebootVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Region, call.VM, vmIID.SystemId, "RebootVM()")

	cblogger.Info("Start Get VM Status...")
	vm, vmStatus, err := vmHandler.getVMStatus(vmIID)
	if err != nil {
		cblogger.Errorf("[%s] Failed to Get the VM Status.", vmIID)
		cblogger.Error(err)
		LoggingError(callLogInfo, err)
		return irs.VMStatus("Failed to Get the VM Status."), err
	} else {
		cblogger.Infof("Succeeded in Getting the VM Status of [%s] : [%s]", vmIID, vmStatus)
	}

	var resultStatus string

	if strings.EqualFold(string(vmStatus), "Suspended") {
		resultStatus = "The VM had been Suspended."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Rebooting") {
		resultStatus = "The VM is already in the process of Rebooting."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Deleted") {
		resultStatus = "The VM has been Deleted."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Booting") {
		resultStatus = "The VM is in the process of Booting."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Creating") {
		resultStatus = "The VM is in the process of Creating."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else if strings.EqualFold(string(vmStatus), "Terminating") {
		resultStatus = "The VM is in the process of Terminating."
		cblogger.Error(resultStatus)
		return irs.VMStatus("Failed. " + resultStatus), err
	} else {
		start := call.Start()
		rebootOpts := servers.RebootOpts{
			Type: servers.SoftReboot,
		}

		err := servers.Reboot(vmHandler.VMClient, vm.ID, rebootOpts).ExtractErr()
		if err != nil {
			newErr := fmt.Errorf("Failed to Reboot the VM!! : [%v] ", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.Failed, newErr
		}
		LoggingInfo(callLogInfo, start)

		return irs.Rebooting, nil
	}
}

func (vmHandler *NhnCloudVMHandler) TerminateVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("NHN Cloud Driver: called TerminateVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Region, call.VM, vmIID.SystemId, "TerminateVM()")

	// Only the server ID and its public IP are needed here: a full GetVM also looks up the image,
	// flavor, volumes, VPC, ports and security groups, and fails if e.g. the source image is gone.
	server, err := vmHandler.getRawVM(vmIID)
	if err != nil {
		newErr := fmt.Errorf("failed to get the VM info : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.Failed, newErr
	}
	serverPublicIP := vmHandler.getVMPrimaryPublicIP(server)

	allPages, err := floatingips.List(vmHandler.VMClient).AllPages()
	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(callLogInfo, err)
		return irs.Failed, err
	}
	publicIPList, err := floatingips.ExtractFloatingIPs(allPages)
	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(callLogInfo, err)
		return irs.Failed, err
	}

	var publicIPId string
	for _, p := range publicIPList {
		if serverPublicIP != "" && strings.EqualFold(serverPublicIP, p.IP) {
			publicIPId = p.ID
			break
		}
	}

	if publicIPId != "" {
		err := floatingips.Delete(vmHandler.VMClient, publicIPId).ExtractErr()
		if err != nil {
			newErr := fmt.Errorf("Failed to Delete the Floating IP!! : [%v] ", err)
			cblogger.Error(newErr.Error())
			LoggingError(callLogInfo, newErr)
			return irs.Failed, newErr
		}
	}

	start := call.Start()
	err = servers.Delete(vmHandler.VMClient, server.ID).ExtractErr()
	if err != nil {
		newErr := fmt.Errorf("Failed to Terminate the VM!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.Failed, newErr
	}
	LoggingInfo(callLogInfo, start)

	return irs.Terminating, nil
}

// getVMPrimaryPublicIP returns the VM's public IP the same way mappingVMInfo sets VMInfo.PublicIP:
// the first floating IP of the first network interface, falling back to Nova's server.Addresses
// when the live lookup is not available. It returns "" when the VM has no public IP.
func (vmHandler *NhnCloudVMHandler) getVMPrimaryPublicIP(server servers.Server) string {
	if allPages, err := attachinterfaces.List(vmHandler.VMClient, server.ID).AllPages(); err == nil {
		if ifaces, err := attachinterfaces.ExtractInterfaces(allPages); err == nil && len(ifaces) > 0 {
			fipPages, err := nhnl3fips.List(vmHandler.NetworkClient, nhnl3fips.ListOpts{PortID: ifaces[0].PortID}).AllPages()
			if err == nil {
				if fips, err := nhnl3fips.ExtractFloatingIPs(fipPages); err == nil {
					for _, fip := range fips {
						if fip.FloatingIP != "" {
							return fip.FloatingIP
						}
					}
					return ""
				}
			}
		}
	}

	var publicIP string
	for _, subnet := range server.Addresses {
		addrs, ok := subnet.([]interface{})
		if !ok {
			continue
		}
		for _, addr := range addrs {
			addrMap, ok := addr.(map[string]interface{})
			if !ok {
				continue
			}
			if addrMap["OS-EXT-IPS:type"] == "floating" {
				if ip, ok := addrMap["addr"].(string); ok {
					publicIP = ip
				}
			}
		}
	}
	return publicIP
}

func (vmHandler *NhnCloudVMHandler) ListVMStatus() ([]*irs.VMStatusInfo, error) {
	cblogger.Info("NHN Cloud Driver: called ListVMStatus()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Region, call.VM, "ListVMStatus()", "ListVMStatus()")

	start := call.Start()
	allPages, err := servers.List(vmHandler.VMClient, nil).AllPages()
	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(callLogInfo, err)
		return nil, err
	}
	LoggingInfo(callLogInfo, start)

	ss, err := servers.ExtractServers(allPages)
	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(callLogInfo, err)
		return nil, err
	}

	// Add to List
	vmStatusList := make([]*irs.VMStatusInfo, len(ss))
	for idx, s := range ss {
		vmStatus := getVmStatus(s.Status)
		vmStatusInfo := irs.VMStatusInfo{
			IId: irs.IID{
				NameId:   s.Name,
				SystemId: s.ID,
			},
			VmStatus: vmStatus,
		}
		vmStatusList[idx] = &vmStatusInfo
	}

	return vmStatusList, nil
}

func (vmHandler *NhnCloudVMHandler) getVMStatus(vmIID irs.IID) (servers.Server, irs.VMStatus, error) {
	cblogger.Info("NHN Cloud Driver: called GetVMStatus()")

	nhnVM, err := vmHandler.getRawVM(vmIID)
	if err != nil {
		if strings.Contains(err.Error(), "Resource not found") { // Cases where VM termination has been completed
			return servers.Server{}, irs.Terminated, nil
		}
		newErr := fmt.Errorf("Failed to Get the VM info.!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		return servers.Server{}, irs.Failed, newErr
	}

	cblogger.Infof("# serverResult.Status of NHN Cloud : [%s]", nhnVM.Status)
	vmStatus := getVmStatus(nhnVM.Status)
	return nhnVM, vmStatus, nil
}

func (vmHandler *NhnCloudVMHandler) GetVMStatus(vmIID irs.IID) (irs.VMStatus, error) {
	_, vmStatus, err := vmHandler.getVMStatus(vmIID)
	return vmStatus, err
}

func (vmHandler *NhnCloudVMHandler) ListVM() ([]*irs.VMInfo, error) {
	cblogger.Info("NHN Cloud Driver: called ListVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Region, call.VM, "ListVM()", "ListVM()")

	start := call.Start()
	listOpts := servers.ListOpts{
		Limit: 1000, // Note) Per-page limit for AllPages() pagination; NHN Cloud default is 1000
	}
	allPages, err := servers.List(vmHandler.VMClient, listOpts).AllPages()
	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(callLogInfo, err)
		return nil, err
	}
	serverList, err := servers.ExtractServers(allPages)
	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(callLogInfo, err)
		return nil, err
	}
	LoggingInfo(callLogInfo, start)

	// Mapping VM info list
	var vmInfoList []*irs.VMInfo
	for _, server := range serverList {
		vmInfo, err := vmHandler.mappingVMInfo(server)
		if err != nil {
			// One VM whose details fail must not fail the whole list.
			// Leave it out only if the VM itself is gone; otherwise keep it with the list fields.
			if _, getErr := servers.Get(vmHandler.VMClient, server.ID).Extract(); nhnIsNotFound(getErr) {
				cblogger.Infof("VM %s is gone, so it is left out of the list: %v", server.ID, err)
				continue
			}
			cblogger.Errorf("failed to get the details of VM %s: %v", server.ID, err)
			vmInfo = irs.VMInfo{
				IId:          irs.IID{NameId: server.Name, SystemId: server.ID},
				Region:       irs.RegionInfo{Region: vmHandler.RegionInfo.Region},
				KeyPairIId:   irs.IID{NameId: server.KeyName, SystemId: server.KeyName},
				KeyValueList: []irs.KeyValue{{Key: vmLookupErrorKey, Value: err.Error()}},
			}
		}
		vmInfoList = append(vmInfoList, &vmInfo)
	}
	return vmInfoList, nil
}

// vmLookupErrorKey is the KeyValueList key that ListVM sets on a VM whose details could not be read.
const vmLookupErrorKey = "LookupError"

func (vmHandler *NhnCloudVMHandler) GetVM(vmIID irs.IID) (irs.VMInfo, error) {
	cblogger.Info("NHN Cloud Driver: called GetVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Region, call.VM, vmIID.SystemId, "GetVM()")

	start := call.Start()
	nhnVM, err := vmHandler.getRawVM(vmIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the VM info.!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}
	LoggingInfo(callLogInfo, start)

	vmInfo, err := vmHandler.mappingVMInfo(nhnVM)
	if err != nil {
		newErr := fmt.Errorf("Failed to Map New VM Info. %s", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}

	return vmInfo, nil
}

func (vmHandler *NhnCloudVMHandler) associatePublicIP(serverID string) (bool, error) {
	cblogger.Info("NHN Cloud Driver: called associatePublicIP()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Region, call.VM, "associatePublicIP()", "associatePublicIP()")

	if strings.EqualFold(serverID, "") {
		newErr := fmt.Errorf("Invalid serverID!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	// Create PublicIP
	extVPCName, _ := getPublicVPCInfo(vmHandler.NetworkClient, "NAME")
	createOpts := floatingips.CreateOpts{
		Pool: extVPCName,
	}
	publicIP, err := floatingips.Create(vmHandler.VMClient, createOpts).Extract()
	if err != nil {
		newErr := fmt.Errorf("Failed to Create Public IP!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return false, newErr
	}

	// Associate Floating IP to the VM
	curRetryCnt := 0
	maxRetryCnt := 120
	for {
		associateOpts := floatingips.AssociateOpts{
			FloatingIP: publicIP.IP,
		}
		err = floatingips.AssociateInstance(vmHandler.VMClient, serverID, associateOpts).ExtractErr()
		if err == nil {
			break
		} else {
			newErr := fmt.Errorf("Failed to AssociateInstance the Public IP!! : [%v] ", err)
			cblogger.Error(newErr.Error())
		}

		time.Sleep(1 * time.Second)
		curRetryCnt++
		if curRetryCnt > maxRetryCnt {
			newErr := fmt.Errorf("Failed to Associate Floating IP to VM, Exceeded Maximum Retry Count %d", maxRetryCnt)
			cblogger.Error(newErr.Error())
			return false, newErr
		}
	}

	return true, nil
}

func getVmStatus(vmStatus string) irs.VMStatus {
	cblogger.Info("NHN Cloud Driver: called getVmStatus()")

	var resultStatus string
	switch strings.ToLower(vmStatus) {
	case "build":
		resultStatus = "Creating"
	case "active":
		resultStatus = "Running"
	case "shutoff":
		resultStatus = "Suspended"
	case "paused":
		resultStatus = "Suspended"
	case "reboot":
		resultStatus = "Rebooting"
	case "hard_reboot":
		resultStatus = "Rebooting"
	case "deleted":
		resultStatus = "Deleted"
	case "error":
		resultStatus = "Error"
	default:
		resultStatus = "Unknown"
	}

	return irs.VMStatus(resultStatus)
}

func getAvailabilityZoneFromAPI(computeClient *nhnsdk.ServiceClient, serverID string) (string, error) {
	var r struct {
		Server struct {
			Zone string `json:"OS-EXT-AZ:availability_zone"`
		} `json:"server"`
	}
	if _, err := computeClient.Get(computeClient.ServiceURL("servers", serverID), &r, nil); err != nil {
		return "", err
	}
	if r.Server.Zone == "" {
		return "", fmt.Errorf("availability zone not found")
	}
	return r.Server.Zone, nil
}

func (vmHandler *NhnCloudVMHandler) mappingVMInfo(server servers.Server) (irs.VMInfo, error) {
	cblogger.Info("NHN Cloud Driver: called mappingVMInfo()")

	convertedTime, err := convertTimeToKTC(server.Created)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Converted Time. [%v]", err)
		return irs.VMInfo{}, newErr
	}

	vmInfo := irs.VMInfo{
		IId: irs.IID{
			NameId:   server.Name,
			SystemId: server.ID,
		},
		Region: irs.RegionInfo{
			Region: vmHandler.RegionInfo.Region,
		},
		KeyPairIId: irs.IID{
			NameId:   server.KeyName,
			SystemId: server.KeyName,
		},
	}
	vmInfo.StartTime = convertedTime

	zone, err := getAvailabilityZoneFromAPI(vmHandler.VMClient, server.ID)
	if err != nil {
		cblogger.Warn(err)
	}
	if zone != "" {
		vmInfo.Region.Zone = zone
	} else if vmHandler.RegionInfo.TargetZone != "" {
		vmInfo.Region.Zone = vmHandler.RegionInfo.TargetZone
	} else {
		vmInfo.Region.Zone = vmHandler.RegionInfo.Zone
	}

	// Image Info
	imageId, _ := server.Image["id"].(string) // Image is nil for a boot-from-volume VM without ImageRef
	var nhnImage *comimages.Image
	if imageId != "" {
		var err error
		nhnImage, err = comimages.Get(vmHandler.VMClient, imageId).Extract() // Caution!!) Wtih VMClient (Not Like ImageHandler)
		if err != nil {
			if !nhnIsNotFound(err) {
				newErr := fmt.Errorf("failed to get the image %s from NHN Cloud: %v", imageId, err)
				cblogger.Error(newErr.Error())
				return irs.VMInfo{}, newErr
			}
			// The image was deleted after the VM was created: leave the image empty.
			cblogger.Infof("the image %s of VM %s is gone, so it is left empty", imageId, server.ID)
		} else if nhnImage != nil {
			vmInfo.ImageIId.NameId = nhnImage.ID
			vmInfo.ImageIId.SystemId = nhnImage.ID
		}
	}

	// Flavor Info
	var vRam string
	var vCPU string
	flavorId, ok := server.Flavor["id"].(string)
	if ok {
		nhnFlavor, err := flavors.Get(vmHandler.VMClient, flavorId).Extract()
		if err != nil {
			newErr := fmt.Errorf("Failed to Get the Flavor info from NHN Cloud!! : [%v] ", err)
			cblogger.Error(newErr.Error())
			return irs.VMInfo{}, newErr
		} else if nhnFlavor != nil {
			vmInfo.VMSpecName = nhnFlavor.Name
			vCPU = strconv.Itoa(nhnFlavor.VCPUs)
			vRam = strconv.Itoa(nhnFlavor.RAM)
		}
	}

	// Get Disk Type, Size Info and DataDiskIIDs
	var diskIIDs []irs.IID
	var volumeErrs []string
	cblogger.Infof("# AttachedVolumes count: %d", len(server.AttachedVolumes))
	if len(server.AttachedVolumes) != 0 {
		for _, volume := range server.AttachedVolumes {
			cblogger.Infof("\n# Volume ID : %s", volume.ID)

			nhnVolume, err := volumes.Get(vmHandler.VolumeClient, volume.ID).Extract()
			if err != nil {
				// A volume can be gone while the VM still lists it (e.g. during VM deletion):
				// skip it instead of failing the whole GetVM (and so the VM entry in ListVM).
				// Any other failure is reported in the KeyValueList.
				cblogger.Infof("Failed to Get the Volume [%s] from NHN Cloud, so skip it : [%v]", volume.ID, err)
				if !nhnIsNotFound(err) {
					volumeErrs = append(volumeErrs, fmt.Sprintf("failed to get the volume %s: %v", volume.ID, err))
				}
				continue
			}
			cblogger.Infof("# Volume Bootable: %s, VolumeType: %s, Size: %d, Name: %s", nhnVolume.Bootable, nhnVolume.VolumeType, nhnVolume.Size, nhnVolume.Name)
			if nhnVolume.Bootable == "true" { // Only For 'Root' disk
				cblogger.Infof("# Root disk found - VolumeType: %s, Size: %d", nhnVolume.VolumeType, nhnVolume.Size)
				switch nhnVolume.VolumeType {
				case HDD:
					vmInfo.RootDiskType = "General_HDD"
				case SSD:
					vmInfo.RootDiskType = "General_SSD"
				case "":
					vmInfo.RootDiskType = "N/A"
				}

				vmInfo.RootDiskSizeGiB = strconv.Itoa(nhnVolume.Size)
				if len(nhnVolume.Attachments) > 0 {
					vmInfo.RootDeviceName = nhnVolume.Attachments[0].Device
					cblogger.Infof("# Root device name: %s", vmInfo.RootDeviceName)
				} else {
					cblogger.Warn("# No attachments found for root volume")
				}
			} else {
				cblogger.Infof("# Data disk found - Name: %s, ID: %s", nhnVolume.Name, nhnVolume.ID)
				diskIIDs = append(diskIIDs, irs.IID{NameId: nhnVolume.Name, SystemId: nhnVolume.ID})
			}
		}
	} else {
		cblogger.Warn("# No attached volumes found for this VM")
	}
	vmInfo.DataDiskIIDs = diskIIDs

	for key, subnet := range server.Addresses {
		// VPC Info
		vmInfo.VpcIID.NameId = key
		nhnVPC, err := getVPCWithName(vmHandler.NetworkClient, vmInfo.VpcIID.NameId)
		if err != nil {
			newErr := fmt.Errorf("Failed to Get the NHN Cloud VPC Info!! : [%v] ", err)
			cblogger.Error(newErr.Error())
			return irs.VMInfo{}, newErr
		} else if nhnVPC != nil {
			vmInfo.VpcIID.SystemId = nhnVPC.ID
		}
		// PrivateIP, PublicIp Info
		addrs, _ := subnet.([]interface{})
		for _, addr := range addrs {
			addrMap, ok := addr.(map[string]interface{})
			if !ok {
				continue
			}
			ip, _ := addrMap["addr"].(string)
			if addrMap["OS-EXT-IPS:type"] == "floating" {
				vmInfo.PublicIP = ip
			} else if addrMap["OS-EXT-IPS:type"] == "fixed" {
				vmInfo.PrivateIP = ip
			}
		}
	}

	// # Get Subnet and NetworkInterface Info via attachinterfaces
	{
		pager := attachinterfaces.List(vmHandler.VMClient, server.ID)
		allPages, aiErr := pager.AllPages()
		if aiErr == nil {
			ifaces, aiErr2 := attachinterfaces.ExtractInterfaces(allPages)
			if aiErr2 == nil {
				var vmNICs []irs.VMNICInfo
				var allPrivateIPs []string
				var allPublicIPs []string
				for idx, iface := range ifaces {
					nicNameId := iface.PortID
					if p, pErr := ports.Get(vmHandler.NetworkClient, iface.PortID).Extract(); pErr == nil {
						if p.Name != "" {
							nicNameId = p.Name
						} else if p.Description != "" {
							nicNameId = p.Description
						}
					}
					nicInfo := irs.VMNICInfo{
						DeviceIndex: idx,
						IId:         irs.IID{NameId: nicNameId, SystemId: iface.PortID},
						MACAddress:  iface.MACAddr,
					}
					// SubnetIID from first FixedIP
					if len(iface.FixedIPs) > 0 {
						subnetID := iface.FixedIPs[0].SubnetID
						nicInfo.SubnetIID = irs.IID{SystemId: subnetID}
						nhnVpcsubnet, _ := getVpcsubnetWithId(vmHandler.NetworkClient, subnetID)
						if nhnVpcsubnet != nil {
							nicInfo.SubnetIID.NameId = nhnVpcsubnet.Name
						}
						if idx == 0 {
							vmInfo.SubnetIID = nicInfo.SubnetIID
						}
					}
					// PrivateIPs from FixedIPs
					var privateIPs []string
					for _, fip := range iface.FixedIPs {
						if fip.IPAddress != "" {
							privateIPs = append(privateIPs, fip.IPAddress)
						}
					}
					nicInfo.PrivateIPs = privateIPs
					allPrivateIPs = append(allPrivateIPs, privateIPs...)
					if idx == 0 {
						vmInfo.NetworkInterface = nicNameId
						if len(privateIPs) > 0 {
							vmInfo.PrivateIP = privateIPs[0]
						}
					}
					// PublicIPs via layer3 floating IPs filtered by PortID
					floatingPager := nhnl3fips.List(vmHandler.NetworkClient, nhnl3fips.ListOpts{PortID: iface.PortID})
					floatingPages, ferr := floatingPager.AllPages()
					if ferr == nil {
						fips, ferr2 := nhnl3fips.ExtractFloatingIPs(floatingPages)
						if ferr2 == nil {
							var publicIPs []string
							for _, fip := range fips {
								if fip.FloatingIP != "" {
									publicIPs = append(publicIPs, fip.FloatingIP)
								}
							}
							nicInfo.PublicIPs = publicIPs
							allPublicIPs = append(allPublicIPs, publicIPs...)
							if idx == 0 {
								// Overwrite (including clearing to "") with this live, per-NIC
								// floating IP lookup - it supersedes the possibly-stale value
								// read from Nova's server.Addresses above (e.g. right after
								// UnassignVMDefaultPublicIP, Nova may still report the old IP).
								if len(publicIPs) > 0 {
									vmInfo.PublicIP = publicIPs[0]
								} else {
									vmInfo.PublicIP = ""
								}
							}
						}
					}
					vmNICs = append(vmNICs, nicInfo)
				}
				if len(vmNICs) > 0 {
					vmInfo.NICs = vmNICs
				}
				if len(allPrivateIPs) > 0 {
					vmInfo.PrivateIPs = allPrivateIPs
				}
				if len(allPublicIPs) > 0 {
					vmInfo.PublicIPs = allPublicIPs
				}
			}
		}
	}

	// Fallback: if attachinterfaces failed or returned no NIC name, list ports by device_id
	if vmInfo.NetworkInterface == "" {
		portPages, portErr := ports.List(vmHandler.NetworkClient, ports.ListOpts{DeviceID: server.ID}).AllPages()
		if portErr == nil {
			portList, portErr2 := ports.ExtractPorts(portPages)
			if portErr2 == nil {
				for idx, p := range portList {
					nicNameId := p.Name
					if nicNameId == "" {
						nicNameId = p.ID
					}
					if idx == 0 {
						vmInfo.NetworkInterface = nicNameId
					}
					if vmInfo.NICs == nil {
						nicInfo := irs.VMNICInfo{
							DeviceIndex: idx,
							IId:         irs.IID{NameId: nicNameId, SystemId: p.ID},
							MACAddress:  p.MACAddress,
						}
						if len(p.FixedIPs) > 0 {
							subnetID := p.FixedIPs[0].SubnetID
							nicInfo.SubnetIID = irs.IID{SystemId: subnetID}
							nhnVpcsubnet, _ := getVpcsubnetWithId(vmHandler.NetworkClient, subnetID)
							if nhnVpcsubnet != nil {
								nicInfo.SubnetIID.NameId = nhnVpcsubnet.Name
							}
							if idx == 0 {
								vmInfo.SubnetIID = nicInfo.SubnetIID
							}
							var privateIPs []string
							for _, fip := range p.FixedIPs {
								if fip.IPAddress != "" {
									privateIPs = append(privateIPs, fip.IPAddress)
								}
							}
							nicInfo.PrivateIPs = privateIPs
						}
						vmInfo.NICs = append(vmInfo.NICs, nicInfo)
					}
				}
			}
		}
	}

	// # Get SecurityGroup Info (one list call for all groups)
	if len(server.SecurityGroups) != 0 {
		// A failed listing must surface as an error: an empty SystemId is resolved by the
		// runtime as "matches anything" and reports the wrong security group.
		allPages, err := secgroups.List(vmHandler.VMClient).AllPages()
		if err != nil {
			return irs.VMInfo{}, fmt.Errorf("failed to list security groups for VM [%s]: %w", server.ID, err)
		}
		sgList, err := secgroups.ExtractSecurityGroups(allPages)
		if err != nil {
			return irs.VMInfo{}, fmt.Errorf("failed to parse security groups for VM [%s]: %w", server.ID, err)
		}
		sgIdByName := map[string]string{}
		for _, sg := range sgList {
			sgIdByName[sg.Name] = sg.ID
		}
		sgIIds := make([]irs.IID, len(server.SecurityGroups))
		for i, secGroupMap := range server.SecurityGroups {
			secGroupName, _ := secGroupMap["name"].(string)
			sgId, ok := sgIdByName[secGroupName]
			if !ok {
				return irs.VMInfo{}, fmt.Errorf("security group [%s] of VM [%s] was not found", secGroupName, server.ID)
			}
			sgIIds[i] = irs.IID{NameId: secGroupName, SystemId: sgId}
		}
		vmInfo.SecurityGroupIIds = sgIIds
	}

	vmInfo.Platform = irs.LINUX_UNIX
	// An unknown image (boot from volume, or deleted) keeps the Linux default.
	if nhnImage != nil {
		if osType, ok := nhnImage.Metadata["os_type"].(string); ok && strings.EqualFold(osType, "windows") {
			vmInfo.Platform = irs.WINDOWS
		}
	}

	if (vmInfo.PublicIP != "") && (vmInfo.Platform == irs.WINDOWS) {
		vmInfo.VMUserId = DefaultWindowsUserName
		vmInfo.SSHAccessPoint = vmInfo.PublicIP + ":3389"
	} else if (vmInfo.PublicIP != "") && (vmInfo.Platform == irs.LINUX_UNIX) {
		vmInfo.VMUserId = DefaultVMUserName
		vmInfo.SSHAccessPoint = vmInfo.PublicIP + ":22"
	}

	vmInfo.KeyValueList = irs.StructToKeyValueList(server)

	vmInfo.KeyValueList = append(vmInfo.KeyValueList,
		irs.KeyValue{Key: "vCPU", Value: vCPU},
		irs.KeyValue{Key: "vRAM(MiB)", Value: vRam}, // flavor RAM is in MiB
	)
	if len(volumeErrs) > 0 {
		vmInfo.KeyValueList = append(vmInfo.KeyValueList, irs.KeyValue{Key: vmLookupErrorKey, Value: strings.Join(volumeErrs, "; ")})
	}

	return vmInfo, nil
}

// errNhnVMErrorState means that NHN Cloud set the new VM to ERROR status.
var errNhnVMErrorState = errors.New("the VM status is Error after creation")

// Waiting for up to 500 seconds during VM creation until VM info. can be get
func (vmHandler *NhnCloudVMHandler) waitToGetVMInfo(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("===> Since VM info. cannot be retrieved immediately after VM creation, it waits until running.")

	curRetryCnt := 0
	maxRetryCnt := 500
	for {
		_, curStatus, err := vmHandler.getVMStatus(vmIID)
		if err != nil {
			newErr := fmt.Errorf("Failed to Get the VM Status of [%s] : [%v] ", vmIID.NameId, err)
			cblogger.Error(newErr.Error())
			return irs.VMStatus("Failed. "), newErr
		} else {
			cblogger.Infof("Succeeded in Getting the VM Status of [%s] : [%s]", vmIID.NameId, curStatus)
		}

		cblogger.Info("===> VM Status : ", curStatus)

		switch string(curStatus) {
		case "Creating", "Booting":
			curRetryCnt++
			cblogger.Infof("The VM is still 'Creating', so wait for a second more before inquiring the VM info.")
			time.Sleep(time.Second * 5)
			if curRetryCnt > maxRetryCnt {
				newErr := fmt.Errorf("Despite waiting for a long time(%d sec), the VM status is %s, so it is forcibly finished.", maxRetryCnt, curStatus)
				cblogger.Error(newErr.Error())
				return irs.VMStatus("Failed. "), newErr
			}
		case "Error":
			// The VM failed to be created (NHN status ERROR): it must not be reported as created.
			newErr := fmt.Errorf("%w: VM [%s]", errNhnVMErrorState, vmIID.NameId)
			cblogger.Error(newErr.Error())
			return irs.Failed, newErr
		default:
			cblogger.Infof("===> ### The VM Creation is finished, stopping the waiting.")
			return irs.VMStatus(curStatus), nil
		}
	}
}

func (vmHandler *NhnCloudVMHandler) createLinuxInitUserData(imageIID irs.IID, keyPairId string) (*string, error) {
	cblogger.Info("NHN Cloud driver: called createLinuxInitUserData()!!")

	// Get KeyPair Info from NHN Cloud (to Get PublicKey info for cloud-init)
	var getOptsBuilder keypairs.GetOptsBuilder
	keyPair, err := keypairs.Get(vmHandler.VMClient, keyPairId, getOptsBuilder).Extract()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get KeyPair Info. with the name : %v", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	// Set cloud-init script
	rootPath := os.Getenv("CBSPIDER_ROOT")
	fileData, err := os.ReadFile(rootPath + UbuntuCloudInitFilePath)
	if err != nil {
		newErr := fmt.Errorf("Failed to Find and Open the Cloud-Init File : [%v]", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	} else {
		cblogger.Infof("Succeeded in Finding and Opening the S/G file: ")
	}
	fileStr := string(fileData)
	fileStr = strings.ReplaceAll(fileStr, "{{username}}", DefaultVMUserName)
	fileStr = strings.ReplaceAll(fileStr, "{{public_key}}", keyPair.PublicKey)

	return &fileStr, nil
}

func (vmHandler *NhnCloudVMHandler) createWinInitUserData(passWord string) (*string, error) {
	cblogger.Info("NHN Cloud driver: called createWinInitUserData()!!")

	// Set cloud-init script
	rootPath := os.Getenv("CBSPIDER_ROOT")
	fileData, err := os.ReadFile(rootPath + WinCloudInitFilePath)
	if err != nil {
		newErr := fmt.Errorf("Failed to Find and Open the Cloud-Init File : [%v]", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	} else {
		cblogger.Infof("Succeeded in Finding and Opening the S/G file: ")
	}
	fileStr := string(fileData)
	fileStr = strings.ReplaceAll(fileStr, "{{username}}", DefaultWindowsUserName)
	fileStr = strings.ReplaceAll(fileStr, "{{PASSWORD}}", passWord) // For Windows VM
	return &fileStr, nil
}

func (vmHandler *NhnCloudVMHandler) ListIID() ([]*irs.IID, error) {
	cblogger.Info("NHN Cloud Driver: called ListIID()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Region, call.VM, "ListIID()", "ListIID()")

	start := call.Start()

	var iidList []*irs.IID

	listOpts := servers.ListOpts{
		Limit: 1000, // Note) Per-page limit for AllPages() pagination; NHN Cloud default is 1000
	}
	allPages, err := servers.List(vmHandler.VMClient, listOpts).AllPages()
	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(callLogInfo, err)
		return nil, err
	}
	serverList, err := servers.ExtractServers(allPages)
	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(callLogInfo, err)
		return nil, err
	}

	for _, server := range serverList {
		var iid irs.IID
		iid.SystemId = server.ID
		iid.NameId = server.Name

		iidList = append(iidList, &iid)
	}

	LoggingInfo(callLogInfo, start)

	return iidList, nil
}

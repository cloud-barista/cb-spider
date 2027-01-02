// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by hyokyung.kim@innogrid.co.kr, 2019.07.

package resources

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v8"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork/v9"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"

	cdcom "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const (
	ProvisioningStateCode string = "ProvisioningState/succeeded"
	VM                           = "VM"
	PremiumSSD                   = "PremiumSSD"
	StandardSSD                  = "StandardSSD"
	StandardHDD                  = "StandardHDD"
	WindowBaseUser               = "Administrator"
	WindowBaseGroup              = "Administrators"
	WindowBuitinUser             = CBVMUser
)

type AzureVMHandler struct {
	CredentialInfo                  idrv.CredentialInfo
	Region                          idrv.RegionInfo
	Ctx                             context.Context
	Client                          *armcompute.VirtualMachinesClient
	ScaleSetVMsClient               *armcompute.VirtualMachineScaleSetVMsClient
	SubnetClient                    *armnetwork.SubnetsClient
	NicClient                       *armnetwork.InterfacesClient
	PublicIPClient                  *armnetwork.PublicIPAddressesClient
	DiskClient                      *armcompute.DisksClient
	SshKeyClient                    *armcompute.SSHPublicKeysClient
	ImageClient                     *armcompute.ImagesClient
	VirtualMachineRunCommandsClient *armcompute.VirtualMachineRunCommandsClient
}

func (vmHandler *AzureVMHandler) StartVM(vmReqInfo irs.VMReqInfo) (irs.VMInfo, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmReqInfo.IId.NameId, "StartVM()")
	// 0. Check vmReqInfo
	err := checkVMReqInfo(vmReqInfo)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = Invalid VM Crate Require Infomation"))
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}
	// 1. pre Check (VM name uniqueness is guaranteed by the Spider metadb)
	// 1-2. Check VMImageIID Image format, Exist Image, AuthInfo (Linux : SSHKey, Window: Password)
	imageOsType, err := CheckVMReqInfoOSType(vmReqInfo, vmHandler.ImageClient, vmHandler.CredentialInfo, vmHandler.Region, vmHandler.Ctx)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}

	err = checkAuthInfoOSType(vmReqInfo, imageOsType)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}
	vmImage := vmReqInfo.ImageIID.SystemId
	if vmImage == "" {
		vmImage = vmReqInfo.ImageIID.NameId
	}
	if vmReqInfo.ImageType == "" || vmReqInfo.ImageType == irs.PublicImage {
		//PublicImage
		if strings.Contains(vmImage, ":") {
			imageArr := strings.Split(vmImage, ":")
			if len(imageArr) < 4 {
				createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = Invalid Public Image IID"))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
		} else {
			createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = Invalid Public Image IID"))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
	} else {
		_, err = ConvertMyImageIID(vmReqInfo.ImageIID, vmHandler.CredentialInfo, vmHandler.Region)
		if err != nil {
			createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s", err.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
	}
	// 1-3. DataDisk existence/status is validated by AttachList after the VM is created.

	cleanVMClientSet := CleanVMClientSet{
		VPCName:    vmReqInfo.VpcIID.NameId,
		SubnetName: vmReqInfo.SubnetIID.NameId,
	}
	cleanResources := CleanVMClientRequestResource{}

	// 2. related Resource Create // publicip, vnic
	// 2-1. related Resource Create - PublicIP
	var publicIPIId irs.IID
	if vmReqInfo.AssignPublicIP == nil || *vmReqInfo.AssignPublicIP {
		publicIPIId, err = CreatePublicIP(vmHandler, vmReqInfo)
		if err != nil {
			createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s", err.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		cleanResources.PublicIPName = publicIPIId.NameId
	}

	// 2-1. related Resource Create - VNIC
	vNicIId, err := CreateVNic(vmHandler, vmReqInfo, publicIPIId)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s", err.Error()))
		clean, deperr := vmHandler.cleanVMRelatedResource(VMCleanRelatedResource{
			RequiredSet:         cleanVMClientSet,
			CleanTargetResource: cleanResources,
		})
		if deperr != nil {
			createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback err = %s", err.Error(), deperr.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		if !clean {
			createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback deleting", err.Error()))
		}
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}

	vmSize := armcompute.VirtualMachineSizeTypes(vmReqInfo.VMSpecName)
	cleanResources.NetworkInterfaceName = vNicIId.NameId
	// 3. Set VmReqInfo
	// 3-1. Set VmReqInfo & Vnic
	vmOpts := armcompute.VirtualMachine{
		Location: toStrPtr(vmHandler.Region.Region),
		Properties: &armcompute.VirtualMachineProperties{
			HardwareProfile: &armcompute.HardwareProfile{
				VMSize: &vmSize,
			},
			OSProfile: &armcompute.OSProfile{
				ComputerName:  &vmReqInfo.IId.NameId,
				AdminUsername: toStrPtr(CBVMUser),
			},
			NetworkProfile: &armcompute.NetworkProfile{
				NetworkInterfaces: []*armcompute.NetworkInterfaceReference{
					{
						//ID: &vmReqInfo.NetworkInterfaceId,
						ID: &vNicIId.SystemId,
						Properties: &armcompute.NetworkInterfaceReferenceProperties{
							Primary: toBoolPtr(true),
						},
					},
				},
			},
		},
	}

	// Setting zone if available
	if vmHandler.Region.TargetZone != "" {
		vmOpts.Zones = []*string{
			&vmHandler.Region.TargetZone,
		}
	} else if vmHandler.Region.Zone != "" {
		vmOpts.Zones = []*string{
			&vmHandler.Region.Zone,
		}
	}

	// 3-2. Set VmReqInfo - vmImage & storageType
	var managedDisk = new(armcompute.ManagedDiskParameters)
	if vmReqInfo.RootDiskType != "" && strings.ToLower(vmReqInfo.RootDiskType) != "default" {
		storageType := GetVMDiskTypeInitType(vmReqInfo.RootDiskType)
		managedDisk.StorageAccountType = &storageType
	}
	// snapshotPoint Start

	createOption := armcompute.DiskCreateOptionTypesFromImage
	deleteOption := armcompute.DiskDeleteOptionTypesDelete

	//storageType := getVMDiskTypeInitType(vmReqInfo.RootDiskType)
	vmOpts.Properties.StorageProfile = &armcompute.StorageProfile{
		OSDisk: &armcompute.OSDisk{
			CreateOption: &createOption,
			//ManagedDisk: &compute.ManagedDiskParameters{
			//	StorageAccountType: storageType,
			//},
			ManagedDisk:  managedDisk,
			DiskSizeGB:   getRootDiskSizePtr(vmReqInfo.RootDiskSizeGiB),
			DeleteOption: &deleteOption,
		},
	}

	if vmReqInfo.ImageType == "" || vmReqInfo.ImageType == irs.PublicImage {
		//PublicImage
		imageArr := strings.Split(vmImage, ":")

		if len(imageArr) != 4 {
			return irs.VMInfo{}, errors.New("Failed to Start VM. err = Invalid image")
		}

		// set public image from URN
		vmOpts.Properties.StorageProfile.ImageReference = &armcompute.ImageReference{
			Publisher: toStrPtr(imageArr[0]),
			Offer:     toStrPtr(imageArr[1]),
			SKU:       toStrPtr(imageArr[2]),
			Version:   toStrPtr(imageArr[3]),
		}
	} else {
		//MyImage
		convertMyImageIId, convertedErr := ConvertMyImageIID(vmReqInfo.ImageIID, vmHandler.CredentialInfo, vmHandler.Region)
		if convertedErr != nil {
			createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s", convertedErr.Error()))
			cleanResource := CleanVMClientRequestResource{
				publicIPIId.NameId, vNicIId.NameId, "",
			}
			clean, deperr := vmHandler.cleanVMRelatedResource(VMCleanRelatedResource{
				RequiredSet:         cleanVMClientSet,
				CleanTargetResource: cleanResource,
			})
			if deperr != nil {
				createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback err = %s", convertedErr.Error(), deperr.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
			if !clean {
				createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback deleting", convertedErr.Error()))
			}
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		vmOpts.Properties.StorageProfile.ImageReference = &armcompute.ImageReference{
			ID: &convertMyImageIId.SystemId,
		}
	}

	if imageOsType == irs.LINUX_UNIX {
		// 3-2. Set VmReqInfo - KeyPair & tagging
		if vmReqInfo.KeyPairIID.NameId != "" {
			key, keyErr := GetRawKey(vmReqInfo.KeyPairIID, vmHandler.Region.Region, vmHandler.SshKeyClient, vmHandler.Ctx)
			if keyErr != nil {
				createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s", keyErr.Error()))
				cleanResource := CleanVMClientRequestResource{
					publicIPIId.NameId, vNicIId.NameId, "",
				}
				clean, deperr := vmHandler.cleanVMRelatedResource(VMCleanRelatedResource{
					RequiredSet:         cleanVMClientSet,
					CleanTargetResource: cleanResource,
				})
				if deperr != nil {
					createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback err = %s", keyErr.Error(), deperr.Error()))
					cblogger.Error(createErr.Error())
					LoggingError(hiscallInfo, createErr)
					return irs.VMInfo{}, createErr
				}
				if !clean {
					createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback deleting", keyErr.Error()))
				}
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
			publicKey := *key.Properties.PublicKey
			keyData := fmt.Sprintf("/home/%s/.ssh/authorized_keys", CBVMUser)
			vmOpts.Properties.OSProfile.LinuxConfiguration = &armcompute.LinuxConfiguration{
				SSH: &armcompute.SSHConfiguration{
					PublicKeys: []*armcompute.SSHPublicKey{
						{
							Path:    &keyData,
							KeyData: &publicKey,
						},
					},
				},
			}
			if vmReqInfo.UserData != "" {
				customData := base64.StdEncoding.EncodeToString([]byte(vmReqInfo.UserData))
				vmOpts.Properties.OSProfile.CustomData = &customData
			}
			vmOpts.Tags = map[string]*string{
				"keypair":   &vmReqInfo.KeyPairIID.NameId,
				"createdBy": &vmReqInfo.IId.NameId,
			}
		} else {
			vmOpts.Properties.OSProfile.AdminPassword = &vmReqInfo.VMUserPasswd
			vmOpts.Tags = map[string]*string{
				"createdBy": &vmReqInfo.IId.NameId,
			}
		}
	} else {
		if len(vmReqInfo.IId.NameId) > 15 {
			computerName := vmReqInfo.IId.NameId[:15]
			vmOpts.Properties.OSProfile.ComputerName = &computerName
		}
		vmOpts.Properties.OSProfile.AdminPassword = &vmReqInfo.VMUserPasswd
		adminUserName := WindowBuitinUser
		vmOpts.Properties.OSProfile.AdminUsername = &adminUserName
		vmOpts.Tags = map[string]*string{
			"createdBy": &vmReqInfo.IId.NameId,
		}
	}
	if publicIPIId.NameId != "" {
		vmOpts.Tags["publicip"] = &publicIPIId.NameId
	}
	// tags := setTags(vmReqInfo.TagList)
	if vmReqInfo.TagList != nil {
		for _, tag := range vmReqInfo.TagList {
			vmOpts.Tags[tag.Key] = &tag.Value
		}
	}

	// 4. CreateVM
	start := call.Start()
	poller, err := vmHandler.Client.BeginCreateOrUpdate(vmHandler.Ctx, vmHandler.Region.Region, vmReqInfo.IId.NameId, vmOpts, nil)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s", err.Error()))
		clean, deperr := vmHandler.cleanVMRelatedResource(VMCleanRelatedResource{
			RequiredSet:         cleanVMClientSet,
			CleanTargetResource: cleanResources,
		})
		if deperr != nil {
			createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback err = %s", err.Error(), deperr.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		if !clean {
			createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback deleting", err.Error()))
		}
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}
	_, err = poller.PollUntilDone(vmHandler.Ctx, nil)
	if err != nil {
		// Exist VM? exist => vm delete, ResourceClean, not exist => ResourceClean
		createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s", err.Error()))
		exist, err := CheckExistVM(vmReqInfo.IId, vmHandler.Region.Region, vmHandler.Client, vmHandler.Ctx)
		errMsg := ""
		if err != nil {
			errMsg = err.Error()
		}
		if exist {
			cleanErr := vmHandler.cleanDeleteVm(vmReqInfo.IId)
			if cleanErr != nil {
				createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback err = %s", errMsg, cleanErr.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
		}
		clean, deperr := vmHandler.cleanVMRelatedResource(VMCleanRelatedResource{
			RequiredSet:         cleanVMClientSet,
			CleanTargetResource: cleanResources,
		})
		if deperr != nil {
			createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback err = %s", errMsg, deperr.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		if !clean {
			createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback deleting", errMsg))
		}
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}
	// 4-1. ResizeVMDisk - Removed: VM is already created with desired disk size via DiskSizeGB parameter
	// 5. Wait Running
	curRetryCnt := 0
	maxRetryCnt := 40 // 15sec * 40 = 10min
	// 5. Wait Running
	for {
		resp, _ := vmHandler.Client.InstanceView(vmHandler.Ctx, vmHandler.Region.Region, vmReqInfo.IId.NameId, nil)
		// Get powerState, provisioningState
		vmStatus := getVmStatus(resp.VirtualMachineInstanceView)
		if vmStatus == irs.Running {
			break
		}
		curRetryCnt++
		time.Sleep(15 * time.Second)
		if curRetryCnt > maxRetryCnt {
			createErr := errors.New(fmt.Sprintf("Failed to Start VM. exceeded maximum retry count %d", maxRetryCnt))
			cleanErr := vmHandler.cleanDeleteVm(vmReqInfo.IId)
			if cleanErr != nil {
				createErr = errors.New(fmt.Sprintf("Failed to Start VM. exceeded maximum retry count %d and Failed to rollback err = %s", maxRetryCnt, cleanErr.Error()))
			}
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
	}
	// 6. Window user Change
	if imageOsType == irs.WINDOWS {
		if vmReqInfo.ImageType == "" || vmReqInfo.ImageType == irs.PublicImage {
			err = createAdministratorUser(vmReqInfo.IId, WindowBaseUser, vmReqInfo.VMUserPasswd, vmHandler.Client, vmHandler.VirtualMachineRunCommandsClient, vmHandler.Ctx, vmHandler.Region)
			if err != nil {
				createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s", err.Error()))
				cleanErr := vmHandler.cleanDeleteVm(vmReqInfo.IId)
				if cleanErr != nil {
					createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback err = %s", err.Error(), cleanErr.Error()))
				}
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
		} else {
			err = changeUserPassword(vmReqInfo.IId, WindowBaseUser, vmReqInfo.VMUserPasswd, vmHandler.Client, vmHandler.VirtualMachineRunCommandsClient, vmHandler.Ctx, vmHandler.Region)
			if err != nil {
				createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s", err.Error()))
				cleanErr := vmHandler.cleanDeleteVm(vmReqInfo.IId)
				if cleanErr != nil {
					createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback err = %s", err.Error(), cleanErr.Error()))
				}
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
		}

	}
	// 7. If DataDisk Exist
	if len(vmReqInfo.DataDiskIIDs) > 0 {
		vm, err := AttachList(vmReqInfo.DataDiskIIDs, vmReqInfo.IId, vmHandler.CredentialInfo, vmHandler.Region, vmHandler.Ctx, vmHandler.Client, vmHandler.DiskClient)
		if err != nil {
			createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s, attempting to delete VM", err.Error()))
			cleanErr := vmHandler.cleanDeleteVm(vmReqInfo.IId)
			if cleanErr != nil {
				createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback err = %s", err.Error(), cleanErr.Error()))
			}
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		vmInfo := vmHandler.mappingServerInfo(vm)
		LoggingInfo(hiscallInfo, start)
		return vmInfo, nil
	} else {
		resp, err := vmHandler.Client.Get(vmHandler.Ctx, vmHandler.Region.Region, vmReqInfo.IId.NameId, nil)
		if err != nil {
			createErr := errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback deleting", err.Error()))
			cleanErr := vmHandler.cleanDeleteVm(vmReqInfo.IId)
			if cleanErr != nil {
				createErr = errors.New(fmt.Sprintf("Failed to Start VM. err = %s, and Failed to rollback err = %s", err.Error(), cleanErr.Error()))
			}
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		vmInfo := vmHandler.mappingServerInfo(resp.VirtualMachine)
		if imageOsType == irs.WINDOWS {
			vmInfo.VMUserPasswd = vmReqInfo.VMUserPasswd
		}
		LoggingInfo(hiscallInfo, start)
		return vmInfo, nil
	}
}

// getRootDiskSizePtr returns a pointer to int32 if rootDiskSize is set and valid, otherwise nil.
func getRootDiskSizePtr(rootDiskSize string) *int32 {
	if rootDiskSize == "" || strings.ToLower(rootDiskSize) == "default" {
		return nil
	}
	size, err := strconv.Atoi(rootDiskSize)
	if err != nil {
		return nil
	}
	s := int32(size)
	return &s
}

func (vmHandler *AzureVMHandler) SuspendVM(vmIID irs.IID) (irs.VMStatus, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "SuspendVM()")
	// running => suspend

	convertedIID, err := ConvertVMIID(vmIID, vmHandler.CredentialInfo, vmHandler.Region)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Suspend VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}

	// Check VM Exist
	exist, err := CheckExistVM(convertedIID, vmHandler.Region.Region, vmHandler.Client, vmHandler.Ctx)

	if err != nil {
		suspendErr := errors.New(fmt.Sprintf("Failed to Suspend VM. err = %s", err))
		cblogger.Error(suspendErr.Error())
		LoggingError(hiscallInfo, suspendErr)
		return irs.Failed, suspendErr
	}
	if !exist {
		suspendErr := errors.New(fmt.Sprintf("Failed to Suspend VM. err = not exist vm"))
		cblogger.Error(suspendErr.Error())
		LoggingError(hiscallInfo, suspendErr)
		return irs.Failed, suspendErr
	}
	resp, err := vmHandler.Client.InstanceView(vmHandler.Ctx, vmHandler.Region.Region, convertedIID.NameId, nil)
	if err != nil {
		suspendErr := errors.New(fmt.Sprintf("Failed to Suspend VM. err = %s", err))
		cblogger.Error(suspendErr.Error())
		LoggingError(hiscallInfo, suspendErr)
		return irs.Failed, suspendErr
	}
	vmStatus := getVmStatus(resp.VirtualMachineInstanceView)
	if vmStatus == irs.Running {
		start := call.Start()
		poller, err := vmHandler.Client.BeginPowerOff(vmHandler.Ctx, vmHandler.Region.Region, convertedIID.NameId, nil)
		if err != nil {
			suspendErr := errors.New(fmt.Sprintf("Failed to Suspend VM. err = %s", err))
			cblogger.Error(suspendErr.Error())
			LoggingError(hiscallInfo, suspendErr)
			return irs.Failed, suspendErr
		}
		_, err = poller.PollUntilDone(vmHandler.Ctx, nil)
		if err != nil {
			suspendErr := errors.New(fmt.Sprintf("Failed to Suspend VM. err = %s", err))
			cblogger.Error(suspendErr.Error())
			LoggingError(hiscallInfo, suspendErr)
			return irs.Failed, suspendErr
		}
		resp, err := vmHandler.Client.InstanceView(vmHandler.Ctx, vmHandler.Region.Region, convertedIID.NameId, nil)
		if err != nil {
			suspendErr := errors.New(fmt.Sprintf("Failed to Suspend VM. but Failed Get Status err = %s", err))
			cblogger.Error(suspendErr.Error())
			LoggingError(hiscallInfo, suspendErr)
			return irs.Failed, suspendErr
		}
		vmStatus = getVmStatus(resp.VirtualMachineInstanceView)
		LoggingInfo(hiscallInfo, start)
		return vmStatus, nil
	}
	suspendErr := errors.New(fmt.Sprintf("Failed to Suspend VM. err = Cannot Suspend VM Status is %s ", vmStatus))
	cblogger.Error(suspendErr.Error())
	LoggingError(hiscallInfo, suspendErr)
	return irs.Failed, suspendErr
}

func (vmHandler *AzureVMHandler) ResumeVM(vmIID irs.IID) (irs.VMStatus, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "ResumeVM()")

	convertedIID, err := ConvertVMIID(vmIID, vmHandler.CredentialInfo, vmHandler.Region)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Resume VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	// Suspend => running

	// Check VM Exist
	exist, err := CheckExistVM(convertedIID, vmHandler.Region.Region, vmHandler.Client, vmHandler.Ctx)

	if err != nil {
		resumeErr := errors.New(fmt.Sprintf("Failed to Resume VM. err = %s", err))
		cblogger.Error(resumeErr.Error())
		LoggingError(hiscallInfo, resumeErr)
		return irs.Failed, resumeErr
	}
	if !exist {
		resumeErr := errors.New(fmt.Sprintf("Failed to Resume VM. err = not exist vm"))
		cblogger.Error(resumeErr.Error())
		LoggingError(hiscallInfo, resumeErr)
		return irs.Failed, resumeErr
	}
	resp, err := vmHandler.Client.InstanceView(vmHandler.Ctx, vmHandler.Region.Region, convertedIID.NameId, nil)
	if err != nil {
		resumeErr := errors.New(fmt.Sprintf("Failed to Resume VM. err = %s", err))
		cblogger.Error(resumeErr.Error())
		LoggingError(hiscallInfo, resumeErr)
		return irs.Failed, resumeErr
	}
	vmStatus := getVmStatus(resp.VirtualMachineInstanceView)
	if vmStatus == irs.Suspended {
		start := call.Start()
		poller, err := vmHandler.Client.BeginStart(vmHandler.Ctx, vmHandler.Region.Region, convertedIID.NameId, nil)
		if err != nil {
			resumeErr := errors.New(fmt.Sprintf("Failed to Resume VM. err = %s", err))
			cblogger.Error(resumeErr.Error())
			LoggingError(hiscallInfo, resumeErr)
			return irs.Failed, resumeErr
		}
		_, err = poller.PollUntilDone(vmHandler.Ctx, nil)
		if err != nil {
			resumeErr := errors.New(fmt.Sprintf("Failed to Resume VM. err = %s", err))
			cblogger.Error(resumeErr.Error())
			LoggingError(hiscallInfo, resumeErr)
			return irs.Failed, resumeErr
		}
		resp, err := vmHandler.Client.InstanceView(vmHandler.Ctx, vmHandler.Region.Region, convertedIID.NameId, nil)
		if err != nil {
			suspendErr := errors.New(fmt.Sprintf("Finish to Suspend VM. but Failed Get Status err = %s", err))
			cblogger.Error(suspendErr.Error())
			LoggingError(hiscallInfo, suspendErr)
			return irs.Failed, suspendErr
		}
		vmStatus = getVmStatus(resp.VirtualMachineInstanceView)
		LoggingInfo(hiscallInfo, start)
		return vmStatus, nil
	}
	resumeErr := errors.New(fmt.Sprintf("Failed to Resume VM. err = Cannot Resume VM Status is %s ", vmStatus))
	cblogger.Error(resumeErr.Error())
	LoggingError(hiscallInfo, resumeErr)
	return irs.Failed, resumeErr
}

func (vmHandler *AzureVMHandler) RebootVM(vmIID irs.IID) (irs.VMStatus, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "RebootVM()")

	convertedIID, err := ConvertVMIID(vmIID, vmHandler.CredentialInfo, vmHandler.Region)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Reboot VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}

	// Check VM Exist
	exist, err := CheckExistVM(convertedIID, vmHandler.Region.Region, vmHandler.Client, vmHandler.Ctx)

	if err != nil {
		rebootErr := errors.New(fmt.Sprintf("Failed to Reboot VM. err = %s", err))
		cblogger.Error(rebootErr.Error())
		LoggingError(hiscallInfo, rebootErr)
		return irs.Failed, rebootErr
	}
	if !exist {
		rebootErr := errors.New(fmt.Sprintf("Failed to Reboot VM. err = not exist vm"))
		cblogger.Error(rebootErr.Error())
		LoggingError(hiscallInfo, rebootErr)
		return irs.Failed, rebootErr
	}
	resp, err := vmHandler.Client.InstanceView(vmHandler.Ctx, vmHandler.Region.Region, convertedIID.NameId, nil)
	if err != nil {
		rebootErr := errors.New(fmt.Sprintf("Failed to Reboot VM. err = %s", err))
		cblogger.Error(rebootErr.Error())
		LoggingError(hiscallInfo, rebootErr)
		return irs.Failed, rebootErr
	}
	vmStatus := getVmStatus(resp.VirtualMachineInstanceView)
	if vmStatus == irs.Running {
		start := call.Start()
		poller, err := vmHandler.Client.BeginRestart(vmHandler.Ctx, vmHandler.Region.Region, convertedIID.NameId, nil)
		if err != nil {
			rebootErr := errors.New(fmt.Sprintf("Failed to Reboot VM. err = %s", err))
			cblogger.Error(rebootErr.Error())
			LoggingError(hiscallInfo, rebootErr)
			return irs.Failed, rebootErr
		}
		_, err = poller.PollUntilDone(vmHandler.Ctx, nil)
		if err != nil {
			rebootErr := errors.New(fmt.Sprintf("Failed to Reboot VM. err = %s", err))
			cblogger.Error(rebootErr.Error())
			LoggingError(hiscallInfo, rebootErr)
			return irs.Failed, rebootErr
		}
		resp, err := vmHandler.Client.InstanceView(vmHandler.Ctx, vmHandler.Region.Region, convertedIID.NameId, nil)
		if err != nil {
			suspendErr := errors.New(fmt.Sprintf("Failed to Suspend VM. but Failed Get Status err = %s", err))
			cblogger.Error(suspendErr.Error())
			LoggingError(hiscallInfo, suspendErr)
			return irs.Failed, suspendErr
		}
		vmStatus = getVmStatus(resp.VirtualMachineInstanceView)
		LoggingInfo(hiscallInfo, start)
		return vmStatus, nil
	}
	rebootErr := errors.New(fmt.Sprintf("Failed to Reboot VM. err = Cannot Reboot VM Status is %s ", vmStatus))
	cblogger.Error(rebootErr.Error())
	LoggingError(hiscallInfo, rebootErr)
	return irs.Failed, rebootErr
}

func (vmHandler *AzureVMHandler) TerminateVM(vmIID irs.IID) (irs.VMStatus, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "TerminateVM()")
	start := call.Start()
	err := vmHandler.cleanDeleteVm(vmIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Terminate VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	LoggingInfo(hiscallInfo, start)

	return irs.NotExist, nil
}

func (vmHandler *AzureVMHandler) ListVMStatus() ([]*irs.VMStatusInfo, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, VM, "ListVMStatus()")

	start := call.Start()

	var vmList []*armcompute.VirtualMachine

	pager := vmHandler.Client.NewListPager(vmHandler.Region.Region, nil)

	for pager.More() {
		page, err := pager.NextPage(vmHandler.Ctx)
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to List VMStatus. err = %s", err))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return []*irs.VMStatusInfo{}, getErr
		}

		for _, vm := range page.Value {
			vmList = append(vmList, vm)
		}
	}

	LoggingInfo(hiscallInfo, start)

	vmStatusList := []*irs.VMStatusInfo{}

	for _, vm := range vmList {
		if vm == nil || vm.Name == nil || vm.ID == nil {
			continue
		}
		var status irs.VMStatus
		if vm.Properties != nil && vm.Properties.InstanceView != nil {
			status = getVmStatus(*vm.Properties.InstanceView)
		} else {
			resp, err := vmHandler.Client.InstanceView(vmHandler.Ctx, vmHandler.Region.Region, *vm.Name, nil)
			if err != nil {
				// A VM deleted after the list call is left out instead of being listed as Failed.
				if isAzureNotFound(err) {
					continue
				}
				cblogger.Error(fmt.Errorf("failed to get the status of VM %s: %w", *vm.Name, err))
				status = irs.Failed
			} else {
				status = getVmStatus(resp.VirtualMachineInstanceView)
			}
		}
		vmStatusList = append(vmStatusList, &irs.VMStatusInfo{
			IId:      irs.IID{NameId: *vm.Name, SystemId: *vm.ID},
			VmStatus: status,
		})
	}
	return vmStatusList, nil
}

func (vmHandler *AzureVMHandler) GetVMStatus(vmIID irs.IID) (irs.VMStatus, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "GetVMStatus()")

	convertedIID, err := ConvertVMIID(vmIID, vmHandler.CredentialInfo, vmHandler.Region)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	start := call.Start()
	resp, err := vmHandler.Client.InstanceView(vmHandler.Ctx, vmHandler.Region.Region, convertedIID.NameId, nil)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	LoggingInfo(hiscallInfo, start)

	// Get powerState, provisioningState
	vmStatus := getVmStatus(resp.VirtualMachineInstanceView)
	return vmStatus, nil
}

func (vmHandler *AzureVMHandler) ListVM() ([]*irs.VMInfo, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, VM, "ListVM()")

	start := call.Start()

	var vmList []*armcompute.VirtualMachine

	pager := vmHandler.Client.NewListPager(vmHandler.Region.Region, nil)

	for pager.More() {
		page, err := pager.NextPage(vmHandler.Ctx)
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to List VMStatus. err = %s", err))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return []*irs.VMInfo{}, getErr
		}

		for _, vm := range page.Value {
			vmList = append(vmList, vm)
		}
	}

	LoggingInfo(hiscallInfo, start)

	var vmInfoList []*irs.VMInfo
	for _, vm := range vmList {
		vmInfo := vmHandler.mappingServerInfo(*vm)
		vmInfoList = append(vmInfoList, &vmInfo)
	}

	return vmInfoList, nil
}

func (vmHandler *AzureVMHandler) GetVM(vmIID irs.IID) (vmInfo irs.VMInfo, err error) {
	vmInfo = irs.VMInfo{}

	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "GetVM()")
	start := call.Start()
	convertedIID, err := ConvertVMIID(vmIID, vmHandler.CredentialInfo, vmHandler.Region)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return vmInfo, getErr
	}

	if strings.Contains(convertedIID.SystemId, "/virtualMachineScaleSets/") {
		scaleSetVM, scaleSetVMResourceGroup, err := GetRawScaleSetVM(convertedIID.SystemId, vmHandler.CredentialInfo.SubscriptionId, vmHandler.ScaleSetVMsClient, vmHandler.Ctx)
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to Get VM. err = %s", err))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return vmInfo, getErr
		}

		vmInfo = vmHandler.mappingScaleSetServerInfo(scaleSetVM, scaleSetVMResourceGroup)
	} else {
		vm, err := GetRawVM(convertedIID, vmHandler.Region.Region, vmHandler.Client, vmHandler.Ctx)
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to Get VM. err = %s", err))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return irs.VMInfo{}, getErr
		}

		vmInfo = vmHandler.mappingServerInfo(vm)
	}
	// addAdministratorUser(convertedIID, vmHandler.Client, vmHandler.VirtualMachineRunCommandsClient, vmHandler.Ctx, vmHandler.Region)

	LoggingInfo(hiscallInfo, start)

	return vmInfo, nil
}

func getVmStatus(instanceView armcompute.VirtualMachineInstanceView) irs.VMStatus {
	var powerState, provisioningState string

	for _, stat := range instanceView.Statuses {
		if stat.Code == nil {
			continue
		}
		statArr := strings.Split(*stat.Code, "/")
		if len(statArr) < 2 {
			continue
		}

		if statArr[0] == "PowerState" {
			powerState = strings.ToLower(statArr[1])
		} else if statArr[0] == "ProvisioningState" {
			provisioningState = strings.ToLower(statArr[1])
		}
	}

	if strings.EqualFold(provisioningState, "failed") {
		return irs.Failed
	}

	// Set VM Status Info
	resultStatus := irs.Failed

	if provisioningState == "creating" {
		resultStatus = irs.Creating
	}
	if provisioningState == "succeeded" && powerState == "running" {
		resultStatus = irs.Running
	}
	if provisioningState == "updating" && powerState == "stopping" {
		resultStatus = irs.Suspending
	}
	if provisioningState == "succeeded" && powerState == "stopped" {
		resultStatus = irs.Suspended
	}
	// deallocating/deallocated: stopped and its compute resources released
	if powerState == "deallocating" && provisioningState != "deleting" {
		resultStatus = irs.Suspending
	}
	if provisioningState == "succeeded" && powerState == "deallocated" {
		resultStatus = irs.Suspended
	}
	if provisioningState == "updating" && powerState == "starting" {
		resultStatus = irs.Resuming
	}
	if provisioningState == "succeeded" && powerState == "starting" {
		resultStatus = irs.Rebooting
	}
	if provisioningState == "deleting" {
		resultStatus = irs.Terminating
	}
	return resultStatus
}

func (vmHandler *AzureVMHandler) cleanDeleteVm(vmIId irs.IID) error {
	convertedIID, err := ConvertVMIID(vmIId, vmHandler.CredentialInfo, vmHandler.Region)
	if err != nil {
		return err
	}
	exist, err := CheckExistVM(convertedIID, vmHandler.Region.Region, vmHandler.Client, vmHandler.Ctx)
	if err != nil {
		return err
	}
	if exist {
		vm, err := GetRawVM(convertedIID, vmHandler.Region.Region, vmHandler.Client, vmHandler.Ctx)
		if err != nil {
			return err
		}
		vmInfo := vmHandler.mappingServerInfo(vm)
		cleanVMClientSet := CleanVMClientSet{
			VPCName:    vmInfo.VpcIID.NameId,
			SubnetName: vmInfo.SubnetIID.NameId,
		}
		// Use NameId (short name) — SystemId is the full ARM resource path, not a name.
		primaryNicName := ""
		if len(vmInfo.NICs) > 0 {
			primaryNicName = vmInfo.NICs[0].IId.NameId
		}
		cleanResources := CleanVMClientRequestResource{
			NetworkInterfaceName: primaryNicName,
		}
		if vm.Properties.StorageProfile.OSDisk.Name != nil {
			cleanResources.VmDiskName = *vm.Properties.StorageProfile.OSDisk.Name
		}
		// Fetch NIC to discover the associated Public IP name.
		// If the NIC is already gone (e.g. deleted via AdminWeb before VM deletion),
		// skip PublicIP lookup and continue — cleanVMRelatedResource handles absent resources.
		if primaryNicName != "" {
			vNic, vNicErr := vmHandler.NicClient.Get(vmHandler.Ctx, vmHandler.Region.Region, primaryNicName, nil)
			if vNicErr != nil {
				cblogger.Warnf("cleanDeleteVm: NIC %s not found or inaccessible (%v); skipping PublicIP cleanup", primaryNicName, vNicErr)
			} else {
				for _, ip := range vNic.Properties.IPConfigurations {
					if ip.Properties.Primary != nil && *ip.Properties.Primary {
						if ip.Properties.PublicIPAddress != nil && ip.Properties.PublicIPAddress.ID != nil {
							publicipIdAddr := strings.Split(*ip.Properties.PublicIPAddress.ID, "/")
							cleanResources.PublicIPName = publicipIdAddr[len(publicipIdAddr)-1]
						}
					}
				}
			}
		}
		forceDelete := true
		poller, vmDeleteErr := vmHandler.Client.BeginDelete(vmHandler.Ctx, vmHandler.Region.Region, *vm.Name, &armcompute.VirtualMachinesClientBeginDeleteOptions{
			ForceDeletion: &forceDelete,
		})
		if vmDeleteErr != nil {
			return vmDeleteErr
		}
		_, err = poller.PollUntilDone(vmHandler.Ctx, nil)
		if err != nil {
			return err
		}
		_, deperr := vmHandler.cleanVMRelatedResource(VMCleanRelatedResource{
			RequiredSet:         cleanVMClientSet,
			CleanTargetResource: cleanResources,
		})
		if deperr != nil {
			// The VM itself is deleted; report the related resources that remain.
			return fmt.Errorf("the VM %s is deleted, but failed to clean its related resources (NIC: %q, PublicIP: %q, Disk: %q): %w",
				*vm.Name, cleanResources.NetworkInterfaceName, cleanResources.PublicIPName, cleanResources.VmDiskName, deperr)
		}
	}
	return nil
}

func (vmHandler *AzureVMHandler) mappingServerInfo(server armcompute.VirtualMachine) irs.VMInfo {
	// Optional fields can be nil (e.g. a VM created from an attached OS disk has no image
	// reference): a nil dereference here would fail the whole VM list.
	if server.Properties == nil {
		server.Properties = &armcompute.VirtualMachineProperties{}
	}
	// Failed sub-lookups (NIC, public IP, boot disk). A sub-resource that is gone (404) only
	// leaves its fields empty; other failures are reported in KeyValueList (key LookupError).
	var lookupErrs []string

	// Get Default VM Info
	vmInfo := irs.VMInfo{
		IId: irs.IID{
			NameId:   toStrValue(server.Name),
			SystemId: toStrValue(server.ID),
		},
		Region: irs.RegionInfo{
			Region: toStrValue(server.Location),
		},
		RootDeviceName: "Not visible in Azure",
		VMBlockDisk:    "Not visible in Azure",
	}
	if server.Properties.HardwareProfile != nil && server.Properties.HardwareProfile.VMSize != nil {
		vmInfo.VMSpecName = string(*server.Properties.HardwareProfile.VMSize)
	}

	// Set VM Zone
	if server.Zones != nil && len(server.Zones) > 0 {
		vmInfo.Region.Zone = *server.Zones[0]
	}

	// Set VM Image Info
	if server.Properties.StorageProfile != nil && server.Properties.StorageProfile.ImageReference != nil {
		imageRef := server.Properties.StorageProfile.ImageReference
		if imageRef.ID == nil {
			imageName := toStrValue(imageRef.Publisher) + ":" + toStrValue(imageRef.Offer) + ":" + toStrValue(imageRef.SKU) + ":" + toStrValue(imageRef.Version)
			vmInfo.ImageIId.SystemId = imageName
			vmInfo.ImageIId.NameId = imageName
		} else {
			vmInfo.ImageIId.SystemId = *imageRef.ID
			vmInfo.ImageIId.NameId = *imageRef.ID
		}
	}

	// Get VNic IDs — iterate all NICs on the VM and build VMNICInfo for each.
	var niList []*armcompute.NetworkInterfaceReference
	if server.Properties.NetworkProfile != nil {
		niList = server.Properties.NetworkProfile.NetworkInterfaces
	}
	sgSet := false
	for nicIdx, niRef := range niList {
		if niRef == nil || niRef.ID == nil {
			continue
		}
		nicIdArr := strings.Split(*niRef.ID, "/")
		nicName := nicIdArr[len(nicIdArr)-1]
		if nicIdx == 0 {
			vmInfo.NetworkInterface = nicName
		}

		vNicResp, err := vmHandler.NicClient.Get(vmHandler.Ctx, vmHandler.Region.Region, nicName, nil)
		if err != nil {
			cblogger.Warnf("mappingServerInfo: failed to get NIC %s: %v", nicName, err)
			if !isAzureNotFound(err) {
				lookupErrs = append(lookupErrs, fmt.Sprintf("failed to get the NIC %s: %v", nicName, err))
			}
			vmInfo.NICs = append(vmInfo.NICs, irs.VMNICInfo{
				IId:         irs.IID{NameId: nicName, SystemId: *niRef.ID},
				DeviceIndex: nicIdx,
			})
			continue
		}
		vNic := vNicResp.Interface

		nicInfo := irs.VMNICInfo{
			IId:         irs.IID{NameId: nicName, SystemId: *niRef.ID},
			DeviceIndex: nicIdx,
		}

		// MAC address
		if vNic.Properties != nil && vNic.Properties.MacAddress != nil {
			nicInfo.MACAddress = *vNic.Properties.MacAddress
		}

		if vNic.Properties != nil {
			// Security group (use first NIC's NSG for vmInfo.SecurityGroupIIds)
			if !sgSet && vNic.Properties.NetworkSecurityGroup != nil && vNic.Properties.NetworkSecurityGroup.ID != nil {
				sgGroupIdArr := strings.Split(*vNic.Properties.NetworkSecurityGroup.ID, "/")
				sgGroupName := sgGroupIdArr[len(sgGroupIdArr)-1]
				vmInfo.SecurityGroupIIds = []irs.IID{{NameId: sgGroupName, SystemId: *vNic.Properties.NetworkSecurityGroup.ID}}
				sgSet = true
			}

			// Collect private and public IPs from all IP configurations
			for _, ip := range vNic.Properties.IPConfigurations {
				if ip == nil || ip.Properties == nil {
					continue
				}

				privateAddr := ""
				if ip.Properties.PrivateIPAddress != nil {
					privateAddr = *ip.Properties.PrivateIPAddress
					nicInfo.PrivateIPs = append(nicInfo.PrivateIPs, privateAddr)
					vmInfo.PrivateIPs = append(vmInfo.PrivateIPs, privateAddr)
				}

				publicAddr := ""
				if ip.Properties.PublicIPAddress != nil && ip.Properties.PublicIPAddress.ID != nil {
					publicIPIdArr := strings.Split(*ip.Properties.PublicIPAddress.ID, "/")
					publicIPName := publicIPIdArr[len(publicIPIdArr)-1]
					publicIPResp, pubErr := vmHandler.PublicIPClient.Get(vmHandler.Ctx, vmHandler.Region.Region, publicIPName, nil)
					if pubErr != nil && !isAzureNotFound(pubErr) {
						lookupErrs = append(lookupErrs, fmt.Sprintf("failed to get the public IP %s: %v", publicIPName, pubErr))
					}
					if pubErr == nil && publicIPResp.Properties != nil && publicIPResp.Properties.IPAddress != nil {
						publicAddr = *publicIPResp.Properties.IPAddress
					}
				}
				nicInfo.PublicIPs = append(nicInfo.PublicIPs, publicAddr)
				if publicAddr != "" {
					vmInfo.PublicIPs = append(vmInfo.PublicIPs, publicAddr)
				}

				// Primary IP configuration: fill vmInfo convenience fields and Subnet/VPC
				if ip.Properties.Primary != nil && *ip.Properties.Primary {
					if privateAddr != "" && vmInfo.PrivateIP == "" {
						vmInfo.PrivateIP = privateAddr
					}
					if publicAddr != "" && vmInfo.PublicIP == "" {
						vmInfo.PublicIP = publicAddr
					}
					if ip.Properties.Subnet != nil && ip.Properties.Subnet.ID != nil {
						subnetIdArr := strings.Split(*ip.Properties.Subnet.ID, "/")
						subnetName := subnetIdArr[len(subnetIdArr)-1]
						nicInfo.SubnetIID = irs.IID{NameId: subnetName, SystemId: *ip.Properties.Subnet.ID}
						if nicIdx == 0 {
							vmInfo.SubnetIID = nicInfo.SubnetIID
							vpcIdArr := subnetIdArr[:len(subnetIdArr)-2]
							vpcName := vpcIdArr[len(vpcIdArr)-1]
							vmInfo.VpcIID = irs.IID{NameId: vpcName, SystemId: strings.Join(vpcIdArr, "/")}
						}
					}
				}
			}
		}

		vmInfo.NICs = append(vmInfo.NICs, nicInfo)
	}
	osType := getOSTypeByVM(server)
	if osType == irs.WINDOWS {
		vmInfo.VMUserId = WindowBaseUser
	}
	if osType == irs.LINUX_UNIX {
		vmInfo.VMUserId = CBVMUser
	}
	// Set GuestUser Id/Pwd
	//if server.VirtualMachineProperties.OsProfile.AdminUsername != nil {
	//	vmInfo.VMUserId = *server.VirtualMachineProperties.OsProfile.AdminUsername
	//}
	if server.Properties.OSProfile != nil && server.Properties.OSProfile.AdminPassword != nil {
		vmInfo.VMUserPasswd = *server.Properties.OSProfile.AdminPassword
	}

	// Set BootDisk
	// OSDisk (or its Name) is absent while the VM is being deleted: skip the boot disk info then
	if server.Properties.StorageProfile != nil && server.Properties.StorageProfile.OSDisk != nil && server.Properties.StorageProfile.OSDisk.Name != nil {
		osDiskName := *server.Properties.StorageProfile.OSDisk.Name
		disk, diskErr := GetRawDisk(irs.IID{NameId: osDiskName}, vmHandler.Region.Region, vmHandler.DiskClient, vmHandler.Ctx)
		if diskErr == nil {
			diskInfo, convErr := setterDiskInfo(&disk)
			if convErr != nil {
				lookupErrs = append(lookupErrs, fmt.Sprintf("failed to read the boot disk %s: %v", osDiskName, convErr))
			} else {
				vmInfo.VMBootDisk = diskInfo.IId.NameId
				vmInfo.RootDiskSizeGiB = diskInfo.DiskSize
				vmInfo.RootDiskType = diskInfo.DiskType
			}
		} else if !isAzureNotFound(diskErr) {
			lookupErrs = append(lookupErrs, fmt.Sprintf("failed to get the boot disk %s: %v", osDiskName, diskErr))
		}
	}

	// Get StartTime
	if server.Properties.InstanceView != nil {
		for _, status := range server.Properties.InstanceView.Statuses {
			if status.Code != nil && status.Time != nil && strings.EqualFold(*status.Code, ProvisioningStateCode) {
				vmInfo.StartTime = status.Time.UTC()
				break
			}
		}
	}

	// Get Keypair
	tagList := server.Tags
	for key, val := range tagList {
		if key == "keypair" && val != nil {
			vmInfo.KeyPairIId = irs.IID{NameId: *val, SystemId: GetSshKeyIdByName(vmHandler.CredentialInfo, vmHandler.Region, *val)}
		}
		//if key == "publicip" && val != nil {
		//	vmInfo.KeyValueList = []irs.KeyValue{
		//		{Key: "publicip", Value: *val},
		//	}
		//}
	}

	if server.Properties.StorageProfile != nil && server.Properties.StorageProfile.DataDisks != nil && len(server.Properties.StorageProfile.DataDisks) > 0 {
		dataDisks := server.Properties.StorageProfile.DataDisks
		dataDiskIIDList := make([]irs.IID, 0, len(dataDisks))
		for _, dataDisk := range dataDisks {
			if dataDisk.ManagedDisk == nil || dataDisk.ManagedDisk.ID == nil { // unmanaged (VHD) disk
				continue
			}
			diskId := *dataDisk.ManagedDisk.ID
			dataDiskIIDList = append(dataDiskIIDList, irs.IID{
				NameId:   GetResourceNameById(diskId),
				SystemId: diskId,
			})
		}
		vmInfo.DataDiskIIDs = dataDiskIIDList
	}
	osPlatform := getOSTypeByVM(server)
	vmInfo.Platform = osPlatform
	if vmInfo.PublicIP != "" {
		if osPlatform == irs.WINDOWS {
			vmInfo.AccessPoint = fmt.Sprintf("%s:%s", vmInfo.PublicIP, "3389")
		} else {
			vmInfo.AccessPoint = fmt.Sprintf("%s:%s", vmInfo.PublicIP, "22")
		}
	}
	if server.Tags != nil {
		vmInfo.TagList = setTagList(server.Tags)
	}

	vmInfo.KeyValueList = irs.StructToKeyValueList(server)
	if len(lookupErrs) > 0 {
		vmInfo.KeyValueList = append(vmInfo.KeyValueList, irs.KeyValue{Key: "LookupError", Value: strings.Join(lookupErrs, "; ")})
	}

	return vmInfo
}

func (vmHandler *AzureVMHandler) mappingScaleSetServerInfo(server armcompute.VirtualMachineScaleSetVM, resourceGroup string) irs.VMInfo {
	// Get Default VM Info
	vmInfo := irs.VMInfo{
		IId: irs.IID{
			NameId:   *server.Name,
			SystemId: *server.ID,
		},
		Region: irs.RegionInfo{
			Region: *server.Location,
		},
		VMSpecName:     string(*server.Properties.HardwareProfile.VMSize),
		RootDeviceName: "Not visible in Azure",
		VMBlockDisk:    "Not visible in Azure",
	}

	// Set VM Zone
	if server.Zones != nil && len(server.Zones) > 0 {
		vmInfo.Region.Zone = *server.Zones[0]
	}

	// Set VM Image Info
	if reflect.ValueOf(server.Properties.StorageProfile.ImageReference.ID).IsNil() {
		imageRef := server.Properties.StorageProfile.ImageReference
		vmInfo.ImageIId.SystemId = *imageRef.Publisher + ":" + *imageRef.Offer + ":" + *imageRef.SKU + ":" + *imageRef.Version
		vmInfo.ImageIId.NameId = *imageRef.Publisher + ":" + *imageRef.Offer + ":" + *imageRef.SKU + ":" + *imageRef.Version
		//vmInfo.ImageIId.SystemId = vmInfo.ImageIId.NameId
	} else {
		vmInfo.ImageIId.SystemId = *server.Properties.StorageProfile.ImageReference.ID
		vmInfo.ImageIId.NameId = *server.Properties.StorageProfile.ImageReference.ID
		//vmInfo.ImageIId.SystemId = vmInfo.ImageIId.NameId
	}

	// Get VNic ID
	niList := server.Properties.NetworkProfile.NetworkInterfaces
	var VNicId string
	for _, ni := range niList {
		if ni.ID != nil {
			VNicId = *ni.ID
		}
	}

	// Get VNic
	nicIdArr := strings.Split(VNicId, "/")
	nicName := nicIdArr[len(nicIdArr)-1]
	vmInfo.NICs = append(vmInfo.NICs, irs.VMNICInfo{IId: irs.IID{NameId: nicName, SystemId: nicName}})

	for _, config := range server.Properties.NetworkProfileConfiguration.NetworkInterfaceConfigurations {
		if *config.Name == nicName {
			// Get SecurityGroup
			sgGroupIdArr := strings.Split(*config.Properties.NetworkSecurityGroup.ID, "/")
			sgGroupName := sgGroupIdArr[len(sgGroupIdArr)-1]
			vmInfo.SecurityGroupIIds = []irs.IID{
				{
					NameId:   sgGroupName,
					SystemId: *config.Properties.NetworkSecurityGroup.ID,
				},
			}

			for _, ip := range config.Properties.IPConfigurations {
				if ip.Properties.Primary != nil && *ip.Properties.Primary {
					// Get Subnet
					subnetIdArr := strings.Split(*ip.Properties.Subnet.ID, "/")
					subnetName := subnetIdArr[len(subnetIdArr)-1]
					vmInfo.SubnetIID = irs.IID{NameId: subnetName, SystemId: *ip.Properties.Subnet.ID}

					// Get VPC
					vpcIdArr := subnetIdArr[:len(subnetIdArr)-2]
					vpcName := vpcIdArr[len(vpcIdArr)-1]
					vmInfo.VpcIID = irs.IID{NameId: vpcName, SystemId: strings.Join(vpcIdArr, "/")}
				}
			}
		}
	}

	osType := getOSTypeByScaleSetVM(server)
	if osType == irs.WINDOWS {
		vmInfo.VMUserId = WindowBaseUser
	}
	if osType == irs.LINUX_UNIX {
		vmInfo.VMUserId = CBVMUser
	}
	// Set GuestUser Id/Pwd
	//if server.VirtualMachineProperties.OsProfile.AdminUsername != nil {
	//	vmInfo.VMUserId = *server.VirtualMachineProperties.OsProfile.AdminUsername
	//}
	if server.Properties.OSProfile != nil && server.Properties.OSProfile.AdminPassword != nil {
		vmInfo.VMUserPasswd = *server.Properties.OSProfile.AdminPassword
	}

	// Set BootDisk
	vmInfo.VMBootDisk = *server.Properties.StorageProfile.OSDisk.Name
	vmInfo.RootDiskSizeGiB = strconv.Itoa(int(*server.Properties.StorageProfile.OSDisk.DiskSizeGB))
	vmInfo.RootDiskType = GetScaleSetVMDiskInfoType(*server.Properties.StorageProfile.OSDisk.ManagedDisk.StorageAccountType)

	// Get Keypair
	keypairHandler := AzureKeyPairHandler{
		CredentialInfo: vmHandler.CredentialInfo,
		Region:         vmHandler.Region,
		Ctx:            vmHandler.Ctx,
		Client:         vmHandler.SshKeyClient,
	}
	keys, _ := keypairHandler.ListKey()
	for _, key := range keys {
		if server.Properties.OSProfile.LinuxConfiguration != nil {
			for _, pubKey := range server.Properties.OSProfile.LinuxConfiguration.SSH.PublicKeys {
				if key.PublicKey == *pubKey.KeyData {
					vmInfo.KeyPairIId = key.IId
				}
			}
		}
	}

	if server.Properties.StorageProfile != nil && server.Properties.StorageProfile.DataDisks != nil && len(server.Properties.StorageProfile.DataDisks) > 0 {
		dataDisks := server.Properties.StorageProfile.DataDisks
		dataDiskIIDList := make([]irs.IID, 0, len(dataDisks))
		for _, dataDisk := range dataDisks {
			if dataDisk.ManagedDisk == nil || dataDisk.ManagedDisk.ID == nil { // unmanaged (VHD) disk
				continue
			}
			diskId := *dataDisk.ManagedDisk.ID
			dataDiskIIDList = append(dataDiskIIDList, irs.IID{
				NameId:   GetResourceNameById(diskId),
				SystemId: diskId,
			})
		}
		vmInfo.DataDiskIIDs = dataDiskIIDList
	}
	osPlatform := getOSTypeByScaleSetVM(server)
	vmInfo.Platform = osPlatform
	if vmInfo.PublicIP != "" {
		if osPlatform == irs.WINDOWS {
			vmInfo.AccessPoint = fmt.Sprintf("%s:%s", vmInfo.PublicIP, "3389")
		} else {
			vmInfo.AccessPoint = fmt.Sprintf("%s:%s", vmInfo.PublicIP, "22")
		}
	}
	if server.Tags != nil {
		vmInfo.TagList = setTagList(server.Tags)
	}

	return vmInfo
}

// VMHandler auto-creates a Public IP on VM creation (nested flow)
func CreatePublicIP(vmHandler *AzureVMHandler, vmReqInfo irs.VMReqInfo) (irs.IID, error) {
	publicIPName := generatePublicIPName(vmReqInfo.IId.NameId)

	// Use Standard SKU by default.
	// Azure retired Basic SKU Public IP on Sep 30, 2025, and newer regions
	// (e.g., Austria East) do not allow Basic Public IP creation at all.
	// Ref: https://learn.microsoft.com/en-us/azure/virtual-network/ip-services/public-ip-basic-upgrade-guidance
	publicIPAddressSKUNameStandard := armnetwork.PublicIPAddressSKUNameStandard
	publicIPAddressVersion := armnetwork.IPVersionIPv4
	publicIPAllocationMethod := armnetwork.IPAllocationMethodStatic
	createOpts := armnetwork.PublicIPAddress{
		Name: &publicIPName,
		SKU: &armnetwork.PublicIPAddressSKU{
			Name: &publicIPAddressSKUNameStandard,
		},
		Properties: &armnetwork.PublicIPAddressPropertiesFormat{
			PublicIPAddressVersion:   &publicIPAddressVersion,
			PublicIPAllocationMethod: &publicIPAllocationMethod,
			IdleTimeoutInMinutes:     toInt32Ptr(4),
		},
		Location: &vmHandler.Region.Region,
		Tags: map[string]*string{
			"createdBy": &vmReqInfo.IId.NameId,
		},
	}

	// Attach zone if available (Standard SKU supports Availability Zones)
	if vmHandler.Region.TargetZone != "" {
		createOpts.Zones = []*string{toStrPtr(vmHandler.Region.TargetZone)}
	} else if vmHandler.Region.Zone != "" {
		createOpts.Zones = []*string{toStrPtr(vmHandler.Region.Zone)}
	}

	poller, err := vmHandler.PublicIPClient.BeginCreateOrUpdate(vmHandler.Ctx, vmHandler.Region.Region, publicIPName, createOpts, nil)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to create PublicIP, error=%s", err))
		return irs.IID{}, createErr
	}
	publicIPInfo, err := poller.PollUntilDone(vmHandler.Ctx, nil)
	if err != nil {
		return irs.IID{}, err
	}
	publicIPIId := irs.IID{NameId: *publicIPInfo.Name, SystemId: *publicIPInfo.ID}
	return publicIPIId, nil
}

type VMCleanRelatedResource struct {
	CleanTargetResource CleanVMClientRequestResource
	RequiredSet         CleanVMClientSet
}

type CleanVMClientRequestResource struct {
	PublicIPName         string
	NetworkInterfaceName string
	VmDiskName           string
}

type CleanVMClientSet struct {
	VPCName    string
	SubnetName string
}

// VMCleanRelatedResource
func (vmHandler *AzureVMHandler) cleanVMRelatedResource(cleanRelatedResource VMCleanRelatedResource) (bool, error) {
	// Total waiting time for the deletion of the related resources
	deadline := time.Now().Add(10 * time.Minute)

	networkInterfaceName := cleanRelatedResource.CleanTargetResource.NetworkInterfaceName
	publicIPId := cleanRelatedResource.CleanTargetResource.PublicIPName
	vmDiskId := cleanRelatedResource.CleanTargetResource.VmDiskName
	resourceGroup := vmHandler.Region.Region

	// VNic Delete
	if networkInterfaceName != "" {
		vnicExist, _ := CheckExistVNic(networkInterfaceName, resourceGroup, vmHandler.NicClient, vmHandler.Ctx)
		resp, subnetgetErr := vmHandler.SubnetClient.Get(vmHandler.Ctx, resourceGroup, cleanRelatedResource.RequiredSet.VPCName, cleanRelatedResource.RequiredSet.SubnetName, nil)
		if subnetgetErr != nil {
			return false, subnetgetErr
		}
		var ipConfigArr []*armnetwork.InterfaceIPConfiguration
		privateIPAllocationMethod := armnetwork.IPAllocationMethodDynamic
		ipConfig := &armnetwork.InterfaceIPConfiguration{
			Name: toStrPtr("ipConfig1"),
			Properties: &armnetwork.InterfaceIPConfigurationPropertiesFormat{
				Subnet:                    &resp.Subnet,
				PrivateIPAllocationMethod: &privateIPAllocationMethod,
				PublicIPAddress:           nil,
			},
		}
		ipConfigArr = append(ipConfigArr, ipConfig)

		detachOpts := armnetwork.Interface{
			Properties: &armnetwork.InterfacePropertiesFormat{
				IPConfigurations: ipConfigArr,
			},
			Location: toStrPtr(vmHandler.Region.Region),
		}
		if vnicExist {
			err := deleteUntilGone("vnic ("+networkInterfaceName+")", deadline,
				func() (bool, error) {
					return CheckExistVNic(networkInterfaceName, resourceGroup, vmHandler.NicClient, vmHandler.Ctx)
				},
				func() error {
					// detach the public IP first, then delete the vnic
					if poller, err := vmHandler.NicClient.BeginCreateOrUpdate(vmHandler.Ctx, resourceGroup, networkInterfaceName, detachOpts, nil); err == nil {
						_, _ = poller.PollUntilDone(vmHandler.Ctx, nil)
					}
					poller, err := vmHandler.NicClient.BeginDelete(vmHandler.Ctx, resourceGroup, networkInterfaceName, nil)
					if err != nil {
						return err
					}
					_, err = poller.PollUntilDone(vmHandler.Ctx, nil)
					return err
				})
			if err != nil {
				return false, err
			}
		}
	}

	// publicIPId Delete
	if publicIPId != "" {
		publicIPExist, err := CheckExistPublicIp(publicIPId, resourceGroup, vmHandler.PublicIPClient, vmHandler.Ctx)
		if err != nil {
			return false, err
		}
		if publicIPExist {
			err := deleteUntilGone("public IP ("+publicIPId+")", deadline,
				func() (bool, error) {
					return CheckExistPublicIp(publicIPId, resourceGroup, vmHandler.PublicIPClient, vmHandler.Ctx)
				},
				func() error {
					poller, err := vmHandler.PublicIPClient.BeginDelete(vmHandler.Ctx, resourceGroup, publicIPId, nil)
					if err != nil {
						return err
					}
					_, err = poller.PollUntilDone(vmHandler.Ctx, nil)
					return err
				})
			if err != nil {
				return false, err
			}
		}
	}

	// Disk Delete
	if vmDiskId != "" {
		vmDiskExist, err := CheckExistVMDisk(vmDiskId, vmHandler.DiskClient, vmHandler.Ctx)
		if err != nil {
			return false, err
		}
		if vmDiskExist {
			err := deleteUntilGone("disk ("+vmDiskId+")", deadline,
				func() (bool, error) {
					return CheckExistVMDisk(vmDiskId, vmHandler.DiskClient, vmHandler.Ctx)
				},
				func() error {
					poller, err := vmHandler.DiskClient.BeginDelete(vmHandler.Ctx, resourceGroup, vmDiskId, nil)
					if err != nil {
						return err
					}
					_, err = poller.PollUntilDone(vmHandler.Ctx, nil)
					return err
				})
			if err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

// deleteUntilGone deletes a resource and checks again until it no longer exists or the deadline
// passes. It waits between attempts only while the resource still exists, and returns an error
// with the last delete or check error when the deadline passes.
func deleteUntilGone(what string, deadline time.Time, exists func() (bool, error), del func() error) error {
	const retryInterval = 15 * time.Second
	var lastErr error
	for {
		if err := del(); err != nil {
			lastErr = err
		}
		exist, err := exists()
		if err == nil && !exist {
			return nil
		}
		if err != nil {
			lastErr = err
		}
		if time.Now().Add(retryInterval).After(deadline) {
			err := fmt.Errorf("failed to clean remained %s before the deadline", what)
			if lastErr != nil {
				err = fmt.Errorf("%v: %w", err, lastErr)
			}
			cblogger.Warn(err.Error())
			return err
		}
		time.Sleep(retryInterval)
	}
}

func CheckExistPublicIp(publicIPId string, resourceGroup string, client *armnetwork.PublicIPAddressesClient, ctx context.Context) (bool, error) {
	var publicIPList []*armnetwork.PublicIPAddress

	pager := client.NewListPager(resourceGroup, nil)

	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return false, err
		}

		for _, publicIP := range page.Value {
			publicIPList = append(publicIPList, publicIP)
		}
	}

	for _, publicIp := range publicIPList {
		if *publicIp.Name == publicIPId {
			return true, nil
		}
	}
	return false, nil
}

// VMHandler auto-creates a VNic on VM creation (nested flow)
func CreateVNic(vmHandler *AzureVMHandler, vmReqInfo irs.VMReqInfo, publicIPIId irs.IID) (irs.IID, error) {
	VNicName := generateVNicName(vmReqInfo.IId.NameId)
	// map resource Id info
	// Azure allows only one security group per VNic
	secGroupId := GetSecGroupIdByName(vmHandler.CredentialInfo, vmHandler.Region, vmReqInfo.SecurityGroupIIDs[0].NameId)
	resp, err := vmHandler.SubnetClient.Get(vmHandler.Ctx, vmHandler.Region.Region, vmReqInfo.VpcIID.NameId, vmReqInfo.SubnetIID.NameId, nil)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to create NetworkInterface, error=%s", err))
		return irs.IID{}, createErr
	}

	var ipConfigArr []*armnetwork.InterfaceIPConfiguration
	privateIPAllocationMethod := armnetwork.IPAllocationMethodDynamic
	ipConfig := &armnetwork.InterfaceIPConfiguration{
		Name: toStrPtr("ipConfig1"),
		Properties: &armnetwork.InterfaceIPConfigurationPropertiesFormat{
			Subnet:                    &resp.Subnet,
			PrivateIPAllocationMethod: &privateIPAllocationMethod,
		},
	}
	if publicIPIId.SystemId != "" {
		ipConfig.Properties.PublicIPAddress = &armnetwork.PublicIPAddress{
			ID: &publicIPIId.SystemId,
		}
	}
	ipConfigArr = append(ipConfigArr, ipConfig)

	createOpts := armnetwork.Interface{
		Properties: &armnetwork.InterfacePropertiesFormat{
			IPConfigurations: ipConfigArr,
			NetworkSecurityGroup: &armnetwork.SecurityGroup{
				ID: &secGroupId,
			},
		},
		Location: &vmHandler.Region.Region,
		Tags: map[string]*string{
			"createdBy": &vmReqInfo.IId.NameId,
		},
	}
	poller, err := vmHandler.NicClient.BeginCreateOrUpdate(vmHandler.Ctx, vmHandler.Region.Region, VNicName, createOpts, nil)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to create NetworkInterface, error=%s", err))
		return irs.IID{}, createErr
	}
	resp2, err := poller.PollUntilDone(vmHandler.Ctx, nil)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to create NetworkInterface, error=%s", err))
		return irs.IID{}, createErr
	}
	VNicIId := irs.IID{NameId: *resp2.Interface.Name, SystemId: *resp2.Interface.ID}
	return VNicIId, nil
}

func CheckExistVNic(networkInterfaceName string, resourceGroup string, client *armnetwork.InterfacesClient, ctx context.Context) (bool, error) {
	var interfaceList []*armnetwork.Interface

	pager := client.NewListPager(resourceGroup, nil)

	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return false, err
		}

		for _, iface := range page.Value {
			interfaceList = append(interfaceList, iface)
		}
	}

	for _, iface := range interfaceList {
		if *iface.Name == networkInterfaceName {
			return true, nil
		}
	}
	return false, nil
}

func CheckExistVMDisk(osDiskName string, client *armcompute.DisksClient, ctx context.Context) (bool, error) {
	var diskList []*armcompute.Disk

	pager := client.NewListPager(nil)

	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return false, err
		}

		for _, disk := range page.Value {
			diskList = append(diskList, disk)
		}
	}

	for _, vmDisk := range diskList {
		if *vmDisk.Name == osDiskName {
			return true, nil
		}
	}
	return false, nil
}

func CheckExistVM(vmIID irs.IID, resourceGroup string, client *armcompute.VirtualMachinesClient, ctx context.Context) (bool, error) {
	var vmList []*armcompute.VirtualMachine

	pager := client.NewListPager(resourceGroup, nil)

	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return false, err
		}

		for _, vm := range page.Value {
			vmList = append(vmList, vm)
		}
	}

	for _, vm := range vmList {
		if vmIID.SystemId != "" && vmIID.SystemId == *vm.ID {
			return true, nil
		}
		if vmIID.NameId != "" && vmIID.NameId == *vm.Name {
			return true, nil
		}
	}
	return false, nil
}

func GetRawVM(vmIID irs.IID, resourceGroup string, client *armcompute.VirtualMachinesClient, ctx context.Context) (armcompute.VirtualMachine, error) {
	if vmIID.NameId == "" {
		var vmList []*armcompute.VirtualMachine

		pager := client.NewListPager(resourceGroup, nil)

		for pager.More() {
			page, err := pager.NextPage(ctx)
			if err != nil {
				return armcompute.VirtualMachine{}, err
			}

			for _, vm := range page.Value {
				vmList = append(vmList, vm)
			}
		}

		for _, vm := range vmList {
			if *vm.ID == vmIID.SystemId {
				return *vm, nil
			}
		}
		notExistVpcErr := errors.New(fmt.Sprintf("The VM id %s not found", vmIID.SystemId))
		return armcompute.VirtualMachine{}, notExistVpcErr
	} else {
		resp, err := client.Get(ctx, resourceGroup, vmIID.NameId, &armcompute.VirtualMachinesClientGetOptions{
			Expand: (*armcompute.InstanceViewTypes)(toStrPtr(string(armcompute.InstanceViewTypesInstanceView))),
		})
		if err != nil {
			return armcompute.VirtualMachine{}, err
		}

		return resp.VirtualMachine, nil
	}
}

func GetRawScaleSetVM(systemID string, subscriptionID string, client *armcompute.VirtualMachineScaleSetVMsClient, ctx context.Context) (vm armcompute.VirtualMachineScaleSetVM, resourceGroup string, err error) {
	// systemID example
	// /subscriptions/XXXXXXXX/resourceGroups/CB_XXXXXXXX/providers/Microsoft.Compute/virtualMachineScaleSets/aks-nodegroup0-XXXX-vmss/virtualMachines/0

	vm = armcompute.VirtualMachineScaleSetVM{}

	var vmList []*armcompute.VirtualMachineScaleSetVM

	slist := strings.Split(systemID, "/")
	if len(slist) < 3 {
		return vm, resourceGroup, errors.New(fmt.Sprintf("Invalid systemID"))
	}
	vmScaleSetName := slist[len(slist)-3]

	cut := strings.ReplaceAll(systemID, "/subscriptions/"+subscriptionID+"/resourceGroups/", "")
	slist = strings.Split(cut, "/")
	if len(slist) < 1 {
		return vm, resourceGroup, errors.New(fmt.Sprintf("Invalid systemID"))
	}
	resourceGroup = slist[0]
	pager := client.NewListPager(resourceGroup, vmScaleSetName, nil)

	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			// return the error: an empty VM with a nil error is dereferenced by the caller
			// (e.g. the scale set is being deleted)
			return vm, resourceGroup, err
		}

		for _, vm := range page.Value {
			vmList = append(vmList, vm)
		}
	}

	for _, v := range vmList {
		if *v.ID == systemID {
			vm = *v
			return vm, resourceGroup, nil
		}
	}
	notExistVpcErr := errors.New(fmt.Sprintf("The ScaleSetVM id %s not found", systemID))
	return vm, resourceGroup, notExistVpcErr
}

func generatePublicIPName(vmName string) string {
	rand.Seed(time.Now().UnixNano())
	return fmt.Sprintf("%s-%s-PublicIP", vmName, strconv.FormatInt(rand.Int63n(100000), 10))
}

func generateVNicName(vmName string) string {
	rand.Seed(time.Now().UnixNano())
	return fmt.Sprintf("%s-%s-VNic", vmName, strconv.FormatInt(rand.Int63n(100000), 10))
}

// resizeVMOsDisk - DEPRECATED: No longer needed as VM is created with desired disk size via DiskSizeGB parameter
// This function was used to resize VM OS disk after creation, but it's more efficient to set the correct size during creation
func resizeVMOsDisk(RootDiskSize string, vmReqIId irs.IID, resourceGroup string,
	client *armcompute.VirtualMachinesClient, diskClient *armcompute.DisksClient, ctx context.Context) (bool, error) {
	var desiredVmSize int32
	// Check desiredVmSize
	if RootDiskSize == "" || RootDiskSize == "default" {
		//
		return true, nil
	} else {
		size, err := strconv.Atoi(RootDiskSize)
		desiredVmSize = int32(size)
		if err != nil {
			return false, err
		}
	}

	// check curDisk
	startVM, err := GetRawVM(vmReqIId, resourceGroup, client, ctx)
	if err != nil {
		return false, err
	}

	var rootOSDisk armcompute.OSDisk
	if startVM.Properties.StorageProfile.OSDisk != nil {
		rootOSDisk = *startVM.Properties.StorageProfile.OSDisk
	}

	var curVmSize int32
	if rootOSDisk.DiskSizeGB != nil {
		curVmSize = *rootOSDisk.DiskSizeGB
	}
	// Check available expand
	if curVmSize > desiredVmSize {
		return false, errors.New(fmt.Sprintf("The vmSize can only be expanded."))
	} else if curVmSize == desiredVmSize {
		return true, nil
	}
	// curVmSize < desiredVmSize

	// Deallocate Vm to expand Size
	poller, err := client.BeginDeallocate(ctx, resourceGroup, vmReqIId.NameId, nil)
	if err != nil {
		return false, err
	}
	_, err = poller.PollUntilDone(ctx, nil)
	if err != nil {
		return false, err
	}
	// Get deallocated vm
	deallocateVm, err := GetRawVM(vmReqIId, resourceGroup, client, ctx)
	if err != nil {
		return false, err
	}
	// set disk updateOpt
	rootdiskname := ""

	if deallocateVm.Properties.StorageProfile.OSDisk.Name != nil {
		rootdiskname = *deallocateVm.Properties.StorageProfile.OSDisk.Name
	}
	upd := armcompute.DiskUpdate{
		Properties: &armcompute.DiskUpdateProperties{
			DiskSizeGB: &desiredVmSize,
		},
	}
	// Update disk
	poller2, err := diskClient.BeginUpdate(ctx, resourceGroup, rootdiskname, upd, nil)
	if err != nil {
		return false, err
	}
	_, err = poller2.PollUntilDone(ctx, nil)
	if err != nil {
		return false, err
	}
	// restart vm
	poller3, err := client.BeginStart(ctx, resourceGroup, vmReqIId.NameId, nil)
	if err != nil {
		return false, err
	}
	_, err = poller3.PollUntilDone(ctx, nil)
	if err != nil {
		return false, err
	}
	return true, nil
}

func ConvertVMIID(vmIID irs.IID, credentialInfo idrv.CredentialInfo, regionInfo idrv.RegionInfo) (irs.IID, error) {
	if vmIID.NameId == "" && vmIID.SystemId == "" {
		return vmIID, errors.New(fmt.Sprintf("Invalid IID"))
	}
	if vmIID.SystemId == "" {
		sysID := fmt.Sprintf("/subscriptions/%s/resourceGroups/%s/providers/Microsoft.Compute/virtualMachines/%s", credentialInfo.SubscriptionId, regionInfo.Region, vmIID.NameId)
		return irs.IID{NameId: vmIID.NameId, SystemId: sysID}, nil
	} else if strings.Contains(vmIID.SystemId, "/virtualMachineScaleSets/") {
		slist := strings.Split(vmIID.SystemId, "/")
		if len(slist) < 3 {
			return vmIID, errors.New(fmt.Sprintf("Invalid IID"))
		}
		s := slist[len(slist)-3] + "_" + slist[len(slist)-1]
		return irs.IID{NameId: s, SystemId: vmIID.SystemId}, nil
	} else {
		slist := strings.Split(vmIID.SystemId, "/")
		if len(slist) == 0 {
			return vmIID, errors.New(fmt.Sprintf("Invalid IID"))
		}
		s := slist[len(slist)-1]
		return irs.IID{NameId: s, SystemId: vmIID.SystemId}, nil
	}
}

func checkAuthInfoOSType(vmReqInfo irs.VMReqInfo, OSType irs.Platform) error {
	if OSType == irs.WINDOWS {
		_, idErr := windowUserIdCheck(vmReqInfo.VMUserId)
		if idErr != nil {
			return idErr
		}
		pwErr := cdcom.ValidateWindowsPassword(vmReqInfo.VMUserPasswd)
		if pwErr != nil {
			return pwErr
		}
		//if vmReqInfo.KeyPairIID.NameId != "" || vmReqInfo.KeyPairIID.SystemId != "" {
		//	return errors.New("for Windows, SSH key login method is not supported")
		//}
		computeErr := checkComputerNameWindow(vmReqInfo)
		if computeErr != nil {
			return computeErr
		}
	}
	if OSType == irs.LINUX_UNIX {
		if vmReqInfo.KeyPairIID.NameId == "" && vmReqInfo.KeyPairIID.SystemId == "" {
			return errors.New("for Linux, KeyPairIID is required")
		}
	}
	return nil
}

func checkComputerNameWindow(vmReqInfo irs.VMReqInfo) error {
	//if len(vmReqInfo.IId.NameId) > 15 {
	//	return errors.New("for Windows, VM's computeName cannot exceed 15 characters")
	//}
	// https://learn.microsoft.com/ko-KR/troubleshoot/windows-server/identity/naming-conventions-for-computer-domain-site-ou
	matchCase, _ := regexp.MatchString(`[\/?:|*<>\\\"]+`, vmReqInfo.IId.NameId)
	if matchCase {
		return errors.New("for Windows, VM's computeName contains unacceptable special characters")
	}
	return nil
}

func checkVMReqInfo(vmReqInfo irs.VMReqInfo) error {
	if vmReqInfo.IId.NameId == "" {
		return errors.New("invalid VM IID")
	}
	if vmReqInfo.ImageIID.NameId == "" && vmReqInfo.ImageIID.SystemId == "" {
		return errors.New("invalid VM ImageIID")
	}
	if vmReqInfo.VpcIID.NameId == "" && vmReqInfo.VpcIID.SystemId == "" {
		return errors.New("invalid VM VpcIID")
	}
	if vmReqInfo.SubnetIID.NameId == "" && vmReqInfo.SubnetIID.SystemId == "" {
		return errors.New("invalid VM SubnetIID")
	}
	//if vmReqInfo.KeyPairIID.NameId == "" && vmReqInfo.KeyPairIID.SystemId == "" && vmReqInfo.VMUserPasswd == "" {
	//	return errors.New("specify one login method, Password or Keypair")
	//}
	if vmReqInfo.VMSpecName == "" {
		return errors.New("invalid VM VMSpecName")
	}

	return nil
}

func createAdministratorUser(vmIID irs.IID, newusername string, newpassword string,
	virtualMachinesClient *armcompute.VirtualMachinesClient,
	virtualMachineRunCommandsClient *armcompute.VirtualMachineRunCommandsClient, ctx context.Context, region idrv.RegionInfo) error {
	rawVm, err := GetRawVM(vmIID, region.Region, virtualMachinesClient, ctx)
	if err != nil {
		return errors.New(fmt.Sprintf("failed window User Add %s", err.Error()))
	}

	script := fmt.Sprintf("net user /add %s %s /Y; net localgroup %s %s /add;", newusername, newpassword, WindowBaseGroup, newusername)

	runOpt := armcompute.VirtualMachineRunCommand{
		Properties: &armcompute.VirtualMachineRunCommandProperties{
			Source: &armcompute.VirtualMachineRunCommandScriptSource{
				// Script: to.StringPtr(fmt.Sprintf("net user /add administrator qwe1212!Q; net localgroup administrators cb-user /add; net user /delete administrator;")),
				Script: &script,
			},
		},
		Location: toStrPtr(region.Region),
	}
	poller, err := virtualMachineRunCommandsClient.BeginCreateOrUpdate(ctx, region.Region, *rawVm.Name, "RunPowerShellScript", runOpt, nil)
	if err != nil {
		return errors.New(fmt.Sprintf("failed window User Add %s", err.Error()))
	}
	_, err = poller.PollUntilDone(ctx, nil)
	if err != nil {
		return errors.New(fmt.Sprintf("failed window User Add %s", err.Error()))
	}
	return nil
}

func changeUserPassword(vmIID irs.IID, username string, newpassword string, virtualMachinesClient *armcompute.VirtualMachinesClient, virtualMachineRunCommandsClient *armcompute.VirtualMachineRunCommandsClient, ctx context.Context, region idrv.RegionInfo) error {
	rawVm, err := GetRawVM(vmIID, region.Region, virtualMachinesClient, ctx)
	if err != nil {
		return errors.New(fmt.Sprintf("failed window User Add %s", err.Error()))
	}

	script := fmt.Sprintf("net user %s %s; net user %s %s;", username, newpassword, WindowBuitinUser, newpassword)

	runOpt := armcompute.VirtualMachineRunCommand{
		Properties: &armcompute.VirtualMachineRunCommandProperties{
			Source: &armcompute.VirtualMachineRunCommandScriptSource{
				Script: &script,
			},
		},
		Location: toStrPtr(region.Region),
	}
	pager, err := virtualMachineRunCommandsClient.BeginCreateOrUpdate(ctx, region.Region, *rawVm.Name, "RunPowerShellScript", runOpt, nil)
	if err != nil {
		return errors.New(fmt.Sprintf("failed window User Add %s", err.Error()))
	}
	_, err = pager.PollUntilDone(ctx, nil)
	if err != nil {
		return errors.New(fmt.Sprintf("failed window User Add %s", err.Error()))
	}
	return nil
}

func CheckVMReqInfoOSType(vmReqInfo irs.VMReqInfo, imageClient *armcompute.ImagesClient, credentialInfo idrv.CredentialInfo, region idrv.RegionInfo, ctx context.Context) (irs.Platform, error) {
	if vmReqInfo.ImageType == "" || vmReqInfo.ImageType == irs.PublicImage {
		return getOSTypeByPublicImage(vmReqInfo.ImageIID)
	} else {
		if vmReqInfo.WindowsType {
			return irs.WINDOWS, nil
		}
		return irs.LINUX_UNIX, nil
	}
}

func getOSTypeByVM(server armcompute.VirtualMachine) irs.Platform {
	if server.Properties == nil {
		return irs.LINUX_UNIX
	}
	if server.Properties.OSProfile != nil {
		if server.Properties.OSProfile.LinuxConfiguration != nil {
			return irs.LINUX_UNIX
		}
		return irs.WINDOWS
	}
	// A VM created from an attached OS disk has no OS profile: use the OS disk type.
	if server.Properties.StorageProfile != nil && server.Properties.StorageProfile.OSDisk != nil &&
		server.Properties.StorageProfile.OSDisk.OSType != nil && *server.Properties.StorageProfile.OSDisk.OSType == armcompute.OperatingSystemTypesWindows {
		return irs.WINDOWS
	}
	return irs.LINUX_UNIX
}

func getOSTypeByScaleSetVM(server armcompute.VirtualMachineScaleSetVM) irs.Platform {
	if server.Properties == nil || server.Properties.OSProfile == nil {
		if server.Properties != nil && server.Properties.StorageProfile != nil && server.Properties.StorageProfile.OSDisk != nil &&
			server.Properties.StorageProfile.OSDisk.OSType != nil && *server.Properties.StorageProfile.OSDisk.OSType == armcompute.OperatingSystemTypesWindows {
			return irs.WINDOWS
		}
		return irs.LINUX_UNIX
	}
	if server.Properties.OSProfile.LinuxConfiguration != nil {
		return irs.LINUX_UNIX
	}
	return irs.WINDOWS
}

func getOSTypeByPublicImage(imageIID irs.IID) (irs.Platform, error) {
	if imageIID.NameId == "" && imageIID.SystemId == "" {
		return "", errors.New("failed get OSType By ImageIID err = empty ImageIID")
	}
	imageName := imageIID.NameId
	if imageIID.NameId == "" {
		imageName = imageIID.SystemId
	}
	imageNameSplits := strings.Split(imageName, ":")
	if len(imageNameSplits) != 4 {
		return "", errors.New("failed get OSType By ImageIID err = invalid ImageIID, Image Name must be in the form of 'Publisher:Offer:Sku:Version'. ")
	}
	offer := imageNameSplits[1]
	if strings.Contains(strings.ToLower(offer), "window") {
		return irs.WINDOWS, nil
	}
	return irs.LINUX_UNIX, nil
}

func getOSTypeByMyImage(myImageIID irs.IID, imageClient *armcompute.ImagesClient, credentialInfo idrv.CredentialInfo, region idrv.RegionInfo, ctx context.Context) (irs.Platform, error) {
	convertedMyImageIID, err := ConvertMyImageIID(myImageIID, credentialInfo, region)
	if err != nil {
		return "", errors.New(fmt.Sprintf("failed get OSType By MyImageIID err = %s", err.Error()))
	}
	myImage, err := imageClient.Get(ctx, region.Region, convertedMyImageIID.NameId, nil)
	if err != nil {
		return "", errors.New(fmt.Sprintf("failed get OSType By MyImageIID err = failed get MyImage err = %s", err.Error()))
	}
	if reflect.ValueOf(myImage.Properties.StorageProfile.OSDisk).IsNil() {
		return "", errors.New(fmt.Sprintf("failed get OSType By MyImageIID err = empty MyImage OSType"))
	}
	if *myImage.Properties.StorageProfile.OSDisk.OSType == armcompute.OperatingSystemTypesLinux {
		return irs.LINUX_UNIX, nil
	}
	if *myImage.Properties.StorageProfile.OSDisk.OSType == armcompute.OperatingSystemTypesWindows {
		return irs.WINDOWS, nil
	}
	return "", errors.New(fmt.Sprintf("failed get OSType By MyImageIID err = empty MyImage OSType"))
}
func windowUserIdCheck(userId string) (bool, error) {
	if userId == "Administrator" {
		return true, nil
	}
	return false, errors.New("for Windows, the userId only provides Administrator")
}

func (vmHandler *AzureVMHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, VM, "ListIID()")

	start := call.Start()

	var iidList []*irs.IID

	pager := vmHandler.Client.NewListPager(vmHandler.Region.Region, nil)

	for pager.More() {
		page, err := pager.NextPage(vmHandler.Ctx)
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to List VM. err = %s", err))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return make([]*irs.IID, 0), err
		}

		for _, vm := range page.Value {
			var iid irs.IID

			if vm.ID != nil {
				iid.SystemId = *vm.ID
			}
			if vm.Name != nil {
				iid.NameId = *vm.Name
			}

			iidList = append(iidList, &iid)
		}
	}

	LoggingInfo(hiscallInfo, start)

	return iidList, nil
}

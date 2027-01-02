package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/ioutil"
	"math/rand"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/globalsearchv2"
	"github.com/IBM/platform-services-go-sdk/globaltaggingv1"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	cdcom "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type IbmVMHandler struct {
	CredentialInfo idrv.CredentialInfo
	Region         idrv.RegionInfo
	VpcService     *vpcv1.VpcV1
	Ctx            context.Context
	TaggingService *globaltaggingv1.GlobalTaggingV1
	SearchService  *globalsearchv2.GlobalSearchV2
}

// myImageBootCapacity returns the boot volume capacity (GB) for a VM from a MyImage snapshot:
// the snapshot's minimum capacity when no size is requested, otherwise the requested size,
// which must not be smaller than the minimum capacity.
func myImageBootCapacity(reqSize string, minCapacity *int64) (*int64, error) {
	if reqSize == "" || strings.EqualFold(reqSize, "default") {
		return minCapacity, nil
	}
	size, err := strconv.ParseInt(reqSize, 10, 64)
	if err != nil || size <= 0 {
		return nil, fmt.Errorf("invalid RootDiskSize %q: it must be a positive integer (GB)", reqSize)
	}
	if minCapacity != nil && size < *minCapacity {
		return nil, fmt.Errorf("RootDiskSizeGiB %dGiB is smaller than the MyImage minimum capacity %dGiB", size, *minCapacity)
	}
	return core.Int64Ptr(size), nil
}

func (vmHandler *IbmVMHandler) StartVM(vmReqInfo irs.VMReqInfo) (irs.VMInfo, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmReqInfo.IId.NameId, "StartVM()")
	start := call.Start()

	// 1.Check VMReqInfo
	err := checkVMReqInfo(vmReqInfo)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}

	// 1-1 VM name uniqueness is guaranteed by the Spider metadb.
	// 1-2. Setup Req Resource IID
	var myImage irs.MyImageInfo
	var isWindows bool
	if vmReqInfo.ImageType == irs.MyImage {
		myImageHandler := IbmMyImageHandler{
			CredentialInfo: vmHandler.CredentialInfo,
			Region:         vmHandler.Region,
			VpcService:     vmHandler.VpcService,
			Ctx:            vmHandler.Ctx,
			SearchService:  vmHandler.SearchService,
		}
		var getMyImageErr error
		myImage, getMyImageErr = myImageHandler.GetMyImage(vmReqInfo.ImageIID)
		if getMyImageErr != nil {
			createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", getMyImageErr.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		if myImage.Status != irs.MyImageAvailable {
			createErr := errors.New("Failed to Create VM. err = Source Image status is not Available")
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		isWindows = vmReqInfo.WindowsType
	} else {
		isWindows = vmReqInfo.WindowsType
	}
	vpcID := vmReqInfo.VpcIID.SystemId
	var vpcSubnet vpcv1.Subnet
	if vmReqInfo.SubnetIID.SystemId != "" {
		rawSubnet, _, getSubnetErr := vmHandler.VpcService.GetSubnetWithContext(vmHandler.Ctx, &vpcv1.GetSubnetOptions{ID: &vmReqInfo.SubnetIID.SystemId})
		if rawSubnet != nil {
			vpcSubnet = *rawSubnet
		}
		err = getSubnetErr
	} else {
		vpc, getVpcErr := GetRawVPC(vmReqInfo.VpcIID, vmHandler.VpcService, vmHandler.Ctx)
		if getVpcErr != nil {
			createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", getVpcErr.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		vpcID = *vpc.ID
		vpcSubnet, err = getVPCRawSubnet(vpc, vmReqInfo.SubnetIID, vmHandler.VpcService, vmHandler.Ctx)
	}
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}
	key, err := getRawKey(vmReqInfo.KeyPairIID, vmHandler.VpcService, vmHandler.Ctx)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}
	// 1-3. cloud-init data set
	var userData string
	if vmReqInfo.SkipDefaultUserSetup {
		// No CB-Spider script (no cb-user template, no Windows password script): the VM keeps
		// the image's native account; the KeyPair is injected natively. UserData as-is (may be empty).
		userData = vmReqInfo.UserData
	} else if isWindows {
		userId := vmReqInfo.VMUserId
		if userId == "" {
			userId = "Administrator"
		}

		pwValidErr := cdcom.ValidateWindowsPassword(vmReqInfo.VMUserPasswd)
		if pwValidErr != nil {
			return irs.VMInfo{}, pwValidErr
		}

		userData = fmt.Sprintf("#ps1_sysnative\nnet user \"%s\" \"%s\"", userId, vmReqInfo.VMUserPasswd)
	} else if vmReqInfo.UserData != "" {
		// the user's script replaces the cb-user template (the template is not needed)
		userData = vmReqInfo.UserData
	} else {
		rootPath := os.Getenv("CBSPIDER_ROOT")
		fileDataCloudInit, err := ioutil.ReadFile(rootPath + CBCloudInitFilePath)
		if err != nil {
			createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		userData = string(fileDataCloudInit)
		userData = strings.ReplaceAll(userData, "{{username}}", CBDefaultVmUserName)
		userData = strings.ReplaceAll(userData, "{{public_key}}", *key.PublicKey)
	}
	var userDataPtr *string // nil: no user data (only possible with SkipDefaultUserSetup)
	if userData != "" {
		userDataPtr = &userData
	}

	// 2.Create VM
	// TODO : UserData cloudInit
	createInstanceOptions := &vpcv1.CreateInstanceOptions{}

	var sgIdentities []vpcv1.SecurityGroupIdentityIntf
	for _, sg := range vmReqInfo.SecurityGroupIIDs {
		sgID := sg.SystemId
		sgIdentities = append(sgIdentities, &vpcv1.SecurityGroupIdentityByID{ID: &sgID})
	}

	var existingDataVolumeAttachments []vpcv1.VolumeAttachmentPrototype
	for _, dataVolumeIID := range vmReqInfo.DataDiskIIDs {
		volID := dataVolumeIID.SystemId
		existingDataVolumeAttachments = append(existingDataVolumeAttachments, vpcv1.VolumeAttachmentPrototype{
			Volume: &vpcv1.VolumeAttachmentPrototypeVolume{ID: &volID},
		})
	}

	if vmReqInfo.ImageType == irs.MyImage {
		snapshots, listSnapshotErr := getAllSnapshots(vmHandler.VpcService, vmHandler.Ctx)
		if listSnapshotErr != nil {
			return irs.VMInfo{}, errors.New(fmt.Sprintf("Failed to Get MyImage. err = %s", listSnapshotErr.Error()))
		}

		var associatedSnapshots []vpcv1.Snapshot
		for _, snapshot := range snapshots {
			if strings.Split(*snapshot.Name, DEV)[0] == myImage.IId.NameId {
				associatedSnapshots = append(associatedSnapshots, snapshot)
			}
		}

		sort.Slice(associatedSnapshots, func(i, j int) bool {
			return *associatedSnapshots[i].Name < *associatedSnapshots[j].Name
		})

		var dataVolumeAttachments []vpcv1.VolumeAttachmentPrototype
		var bootVolumeAttachment vpcv1.VolumeAttachmentPrototypeInstanceBySourceSnapshotContext
		for _, snapshot := range associatedSnapshots {
			devIndex := "0"
			parts := strings.Split(*snapshot.Name, DEV)
			if len(parts) > 1 {
				devIndex = parts[1]
			}
			volumeName := fmt.Sprintf("%s%s%s", vmReqInfo.IId.NameId, DEV, devIndex)

			isBootable := snapshot.Bootable != nil && *snapshot.Bootable
			if isBootable {
				profileName := "general-purpose"
				if vmReqInfo.RootDiskType != "" && strings.ToLower(vmReqInfo.RootDiskType) != "default" {
					profileName = strings.ToLower(vmReqInfo.RootDiskType)
				}

				capacity, capErr := myImageBootCapacity(vmReqInfo.RootDiskSizeGiB, snapshot.MinimumCapacity)
				if capErr != nil {
					return irs.VMInfo{}, capErr
				}

				bootVolumeAttachment = vpcv1.VolumeAttachmentPrototypeInstanceBySourceSnapshotContext{
					Volume: &vpcv1.VolumePrototypeInstanceBySourceSnapshotContext{
						Name:           core.StringPtr(volumeName),
						Profile:        &vpcv1.VolumeProfileIdentityByName{Name: core.StringPtr(profileName)},
						Capacity:       capacity,
						SourceSnapshot: &vpcv1.SnapshotIdentityByID{ID: snapshot.ID},
					},
				}
			} else {
				model := vpcv1.VolumeAttachmentPrototype{
					Volume: &vpcv1.VolumeAttachmentPrototypeVolume{
						Name:           core.StringPtr(volumeName),
						Profile:        &vpcv1.VolumeProfileIdentityByName{Name: core.StringPtr("general-purpose")},
						Capacity:       snapshot.MinimumCapacity,
						SourceSnapshot: &vpcv1.SnapshotIdentityByID{ID: snapshot.ID},
					},
				}

				dataVolumeAttachments = append(dataVolumeAttachments, model)
			}
		}

		dataVolumeAttachments = append(dataVolumeAttachments, existingDataVolumeAttachments...)

		createInstanceOptions.SetInstancePrototype(&vpcv1.InstancePrototypeInstanceBySourceSnapshot{
			Name:                 &vmReqInfo.IId.NameId,
			BootVolumeAttachment: &bootVolumeAttachment,
			VolumeAttachments:    dataVolumeAttachments,
			Profile: &vpcv1.InstanceProfileIdentity{
				Name: &vmReqInfo.VMSpecName,
			},
			Zone: &vpcv1.ZoneIdentity{
				Name: vpcSubnet.Zone.Name,
			},
			// VNI model: use PrimaryNetworkAttachment instead of PrimaryNetworkInterface.
			PrimaryNetworkAttachment: &vpcv1.InstanceNetworkAttachmentPrototype{
				VirtualNetworkInterface: &vpcv1.InstanceNetworkAttachmentPrototypeVirtualNetworkInterfaceVirtualNetworkInterfacePrototypeInstanceNetworkAttachmentContext{
					Subnet:         &vpcv1.SubnetIdentityByID{ID: vpcSubnet.ID},
					SecurityGroups: sgIdentities,
				},
			},
			Keys: []vpcv1.KeyIdentityIntf{
				&vpcv1.KeyIdentity{
					ID: key.ID,
				},
			},
			VPC: &vpcv1.VPCIdentity{
				ID: &vpcID,
			},
			UserData: userDataPtr,
		})
	} else {
		instancePrototype := &vpcv1.InstancePrototype{
			Name: &vmReqInfo.IId.NameId,
			Image: &vpcv1.ImageIdentity{
				ID: &vmReqInfo.ImageIID.SystemId,
			},
			Profile: &vpcv1.InstanceProfileIdentity{
				Name: &vmReqInfo.VMSpecName,
			},
			Zone: &vpcv1.ZoneIdentity{
				Name: vpcSubnet.Zone.Name,
			},
			// VNI model: use PrimaryNetworkAttachment instead of PrimaryNetworkInterface.
			PrimaryNetworkAttachment: &vpcv1.InstanceNetworkAttachmentPrototype{
				VirtualNetworkInterface: &vpcv1.InstanceNetworkAttachmentPrototypeVirtualNetworkInterfaceVirtualNetworkInterfacePrototypeInstanceNetworkAttachmentContext{
					Subnet:         &vpcv1.SubnetIdentityByID{ID: vpcSubnet.ID},
					SecurityGroups: sgIdentities,
				},
			},
			Keys: []vpcv1.KeyIdentityIntf{
				&vpcv1.KeyIdentity{
					ID: key.ID,
				},
			},
			VPC: &vpcv1.VPCIdentity{
				ID: &vpcID,
			},
			UserData:          userDataPtr,
			VolumeAttachments: existingDataVolumeAttachments,
		}

		// Set boot volume profile and/or capacity if specified
		rootDiskType := vmReqInfo.RootDiskType
		rootDiskSize := vmReqInfo.RootDiskSizeGiB
		if (rootDiskType != "" && strings.ToLower(rootDiskType) != "default") ||
			(rootDiskSize != "" && strings.ToLower(rootDiskSize) != "default") {
			bootVolume := &vpcv1.VolumePrototypeInstanceByImageContext{}

			// Set profile
			if rootDiskType != "" && strings.ToLower(rootDiskType) != "default" {
				bootVolume.Profile = &vpcv1.VolumeProfileIdentityByName{
					Name: core.StringPtr(strings.ToLower(rootDiskType)),
				}
			} else {
				bootVolume.Profile = &vpcv1.VolumeProfileIdentityByName{
					Name: core.StringPtr("general-purpose"),
				}
			}

			// Set capacity
			if rootDiskSize != "" && strings.ToLower(rootDiskSize) != "default" {
				size, _ := strconv.ParseInt(rootDiskSize, 10, 64)
				bootVolume.Capacity = core.Int64Ptr(size)
			}

			instancePrototype.BootVolumeAttachment = &vpcv1.VolumeAttachmentPrototypeInstanceByImageContext{
				Volume: bootVolume,
			}
		}

		createInstanceOptions.SetInstancePrototype(instancePrototype)
	}

	createInstance, _, err := vmHandler.VpcService.CreateInstanceWithContext(vmHandler.Ctx, createInstanceOptions)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}

	// 2-1. Attach Tag
	if vmReqInfo.TagList != nil && len(vmReqInfo.TagList) > 0 {
		if createInstance.CRN == nil {
			createErr := errors.New(fmt.Sprintf("Failed to get created VM's CRN"))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}

		for _, tag := range vmReqInfo.TagList {
			err = addTag(vmHandler.TaggingService, tag, *createInstance.CRN)
			if err != nil {
				createErr := errors.New(fmt.Sprintf("Failed to Attach Tag to VM err = %s", err.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
			}
		}
	}

	// 3.Attach FloatingIP
	if vmReqInfo.AssignPublicIP == nil || *vmReqInfo.AssignPublicIP {
		// 3-1. Create FloatingIP
		rand.Seed(time.Now().UnixNano())
		floatingIPName := *createInstance.Zone.Name + "-floatingip-" + strconv.FormatInt(rand.Int63n(10000000), 10)
		createFloatingIPOptions := &vpcv1.CreateFloatingIPOptions{}
		createFloatingIPOptions.SetFloatingIPPrototype(&vpcv1.FloatingIPPrototype{
			Name: &floatingIPName,
			Zone: &vpcv1.ZoneIdentity{
				Name: createInstance.Zone.Name,
			},
		})

		floatingIP, _, err := vmHandler.VpcService.CreateFloatingIPWithContext(vmHandler.Ctx, createFloatingIPOptions)

		if err != nil {
			deleteErr := deleteInstance(*createInstance.ID, vmHandler.VpcService, vmHandler.Ctx)
			if err != nil {
				if deleteErr != nil {
					newErrText := err.Error() + deleteErr.Error()
					err = errors.New(newErrText)
				}
				createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
			createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}

		//  3-2. Bind FloatingIP via VNI model using UpdateFloatingIP.
		// Get the VNI ID from the primary network attachment returned by CreateInstance.
		// For VNI-model instances, PrimaryNetworkAttachment.VirtualNetworkInterface.ID holds the VNI ID.
		// PrimaryNetworkInterface is always populated (as a read-only representation) but does not
		// support AddInstanceNetworkInterfaceFloatingIP for VNI-model instances.
		var vniID string
		if createInstance.PrimaryNetworkAttachment != nil &&
			createInstance.PrimaryNetworkAttachment.VirtualNetworkInterface != nil &&
			createInstance.PrimaryNetworkAttachment.VirtualNetworkInterface.ID != nil {
			vniID = *createInstance.PrimaryNetworkAttachment.VirtualNetworkInterface.ID
		}
		if vniID == "" {
			// VNI ID unavailable — cannot bind floating IP without fallback to classic NIC model.
			// NO FALLBACK: fail loudly.
			err = errors.New("VNI ID not found in PrimaryNetworkAttachment; cannot bind floating IP in VNI model")
			deleteErr := deleteInstance(*createInstance.ID, vmHandler.VpcService, vmHandler.Ctx)
			if deleteErr != nil {
				err = errors.New(err.Error() + "; " + deleteErr.Error())
			}
			createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		_, err = floatingIPBindVNI(*floatingIP.ID, vniID, vmHandler.VpcService, vmHandler.Ctx)

		if err != nil {
			deleteErr := deleteInstance(*createInstance.ID, vmHandler.VpcService, vmHandler.Ctx)
			if deleteErr != nil {
				err = errors.New(err.Error() + deleteErr.Error())
			}
			createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
	}
	createInstanceIId := irs.IID{
		NameId:   *createInstance.Name,
		SystemId: *createInstance.ID,
	}
	const pollIntervalSec = 5
	const maxWaitSec = 600 // IBM GPU instances (gx3*) can take 5-10 min
	curRetryCnt := 0
	maxRetryCnt := maxWaitSec / pollIntervalSec
	for {
		finalInstance, err := getRawInstance(createInstanceIId, vmHandler.VpcService, vmHandler.Ctx)
		if err != nil {
			removeFloatingIpsErr := removeFloatingIps(finalInstance, vmHandler.VpcService, vmHandler.Ctx)
			if removeFloatingIpsErr != nil {
				err = errors.New(err.Error() + removeFloatingIpsErr.Error() + "and failed delete VM")
				createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
			deleteErr := deleteInstance(*createInstance.ID, vmHandler.VpcService, vmHandler.Ctx)
			if deleteErr != nil {
				err = errors.New(err.Error() + deleteErr.Error())
			}
			createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		if *finalInstance.Status == "failed" {
			// IBM instance entered failed state — collect StatusReasons for diagnosis
			var reasonParts []string
			for _, r := range finalInstance.StatusReasons {
				if r.Code != nil && r.Message != nil {
					reasonParts = append(reasonParts, fmt.Sprintf("%s: %s", *r.Code, *r.Message))
				}
			}
			reason := "IBM instance entered failed status"
			if len(reasonParts) > 0 {
				reason += " (" + strings.Join(reasonParts, "; ") + ")"
			}
			err = errors.New(reason)
			removeFloatingIpsErr := removeFloatingIps(finalInstance, vmHandler.VpcService, vmHandler.Ctx)
			if removeFloatingIpsErr != nil {
				err = errors.New(err.Error() + "; cleanup error: " + removeFloatingIpsErr.Error())
				createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
			deleteErr := deleteInstance(*createInstance.ID, vmHandler.VpcService, vmHandler.Ctx)
			if deleteErr != nil {
				err = errors.New(err.Error() + "; cleanup error: " + deleteErr.Error())
			}
			createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
		if *finalInstance.Status == "running" {
			finalInstanceInfo, err := vmHandler.setVmInfo(finalInstance)
			if err != nil {
				removeFloatingIpsErr := removeFloatingIps(finalInstance, vmHandler.VpcService, vmHandler.Ctx)
				if removeFloatingIpsErr != nil {
					err = errors.New(err.Error() + removeFloatingIpsErr.Error() + "and failed delete VM")
					createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
					cblogger.Error(createErr.Error())
					LoggingError(hiscallInfo, createErr)
					return irs.VMInfo{}, createErr
				}
				deleteErr := deleteInstance(*createInstance.ID, vmHandler.VpcService, vmHandler.Ctx)
				if deleteErr != nil {
					err = errors.New(err.Error() + deleteErr.Error())
				}
				createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
			LoggingInfo(hiscallInfo, start)
			if isWindows {
				finalInstanceInfo.VMUserPasswd = vmReqInfo.VMUserPasswd
			}
			return finalInstanceInfo, nil
		}
		curRetryCnt++
		time.Sleep(time.Duration(pollIntervalSec) * time.Second)
		if curRetryCnt > maxRetryCnt {
			err = errors.New(fmt.Sprintf("IBM instance did not reach running status within %d seconds (last status: %s)", maxWaitSec, *finalInstance.Status))
			removeFloatingIpsErr := removeFloatingIps(finalInstance, vmHandler.VpcService, vmHandler.Ctx)
			if removeFloatingIpsErr != nil {
				err = errors.New(err.Error() + removeFloatingIpsErr.Error() + "and failed delete VM")
				createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
			deleteErr := deleteInstance(*createInstance.ID, vmHandler.VpcService, vmHandler.Ctx)
			if deleteErr != nil {
				err = errors.New(err.Error() + deleteErr.Error())
			}
			createErr := errors.New(fmt.Sprintf("Failed to Create VM. err = %s", err.Error()))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
	}
}
func (vmHandler *IbmVMHandler) SuspendVM(vmIID irs.IID) (irs.VMStatus, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "SuspendVM()")
	start := call.Start()
	err := checkVmIID(vmIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to SuspendVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	instance, err := getRawInstance(vmIID, vmHandler.VpcService, vmHandler.Ctx)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to SuspendVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	err = getSuspendVMCheck(*instance.Status)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to SuspendVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	instanceActionOptions := &vpcv1.CreateInstanceActionOptions{}
	instanceActionOptions.SetInstanceID(*instance.ID)
	instanceActionOptions.SetType("stop")
	_, _, err = vmHandler.VpcService.CreateInstanceActionWithContext(vmHandler.Ctx, instanceActionOptions)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to SuspendVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return irs.Suspending, nil
}
func (vmHandler *IbmVMHandler) ResumeVM(vmIID irs.IID) (irs.VMStatus, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "ResumeVM()")
	start := call.Start()
	err := checkVmIID(vmIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to ResumeVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	instance, err := getRawInstance(vmIID, vmHandler.VpcService, vmHandler.Ctx)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to ResumeVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	err = getResumeVMCheck(*instance.Status)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to ResumeVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	instanceActionOptions := &vpcv1.CreateInstanceActionOptions{}
	instanceActionOptions.SetInstanceID(*instance.ID)
	instanceActionOptions.SetType("start")
	instanceActionOptions.SetForce(true)
	_, _, err = vmHandler.VpcService.CreateInstanceActionWithContext(vmHandler.Ctx, instanceActionOptions)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to ResumeVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return irs.Resuming, nil
}
func (vmHandler *IbmVMHandler) RebootVM(vmIID irs.IID) (irs.VMStatus, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "RebootVM()")
	start := call.Start()
	err := checkVmIID(vmIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to RebootVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	instance, err := getRawInstance(vmIID, vmHandler.VpcService, vmHandler.Ctx)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to RebootVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	err = getRebootCheck(*instance.Status)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to RebootVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	instanceActionOptions := &vpcv1.CreateInstanceActionOptions{}
	instanceActionOptions.SetInstanceID(*instance.ID)
	instanceActionOptions.SetType("reboot")
	instanceActionOptions.SetForce(true)
	_, _, err = vmHandler.VpcService.CreateInstanceActionWithContext(vmHandler.Ctx, instanceActionOptions)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to RebootVM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.Failed, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return irs.Rebooting, nil
}
func (vmHandler *IbmVMHandler) TerminateVM(vmIID irs.IID) (irs.VMStatus, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "TerminateVM()")
	start := call.Start()
	err := checkVmIID(vmIID)
	if err != nil {
		TerminateErr := errors.New(fmt.Sprintf("Failed to Terminate VM err = %s", err.Error()))
		cblogger.Error(TerminateErr.Error())
		LoggingError(hiscallInfo, TerminateErr)
		return irs.Failed, TerminateErr
	}
	instance, err := getRawInstance(vmIID, vmHandler.VpcService, vmHandler.Ctx)
	if err != nil {
		TerminateErr := errors.New(fmt.Sprintf("Failed to Terminate VM err = %s", err.Error()))
		cblogger.Error(TerminateErr.Error())
		LoggingError(hiscallInfo, TerminateErr)
		return irs.Failed, TerminateErr
	}
	err = removeFloatingIps(instance, vmHandler.VpcService, vmHandler.Ctx)
	if err != nil {
		TerminateErr := errors.New(fmt.Sprintf("Failed to Terminate VM err = %s", err.Error()))
		cblogger.Error(TerminateErr.Error())
		LoggingError(hiscallInfo, TerminateErr)
		return irs.Failed, TerminateErr
	}
	err = deleteInstance(*instance.ID, vmHandler.VpcService, vmHandler.Ctx)
	if err != nil {
		TerminateErr := errors.New(fmt.Sprintf("Failed to Terminate VM err = %s", err.Error()))
		cblogger.Error(TerminateErr.Error())
		LoggingError(hiscallInfo, TerminateErr)
		return irs.Failed, TerminateErr
	}
	LoggingInfo(hiscallInfo, start)

	deleteUnusedTags(vmHandler.TaggingService)

	return irs.Terminating, nil
}

func (vmHandler *IbmVMHandler) ListVMStatus() ([]*irs.VMStatusInfo, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, "VMStatus", "ListVMStatus()")
	start := call.Start()
	options := &vpcv1.ListInstancesOptions{}
	instances, _, err := vmHandler.VpcService.ListInstancesWithContext(vmHandler.Ctx, options)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List VMStatus. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}
	var vmStatusList []*irs.VMStatusInfo
	for {
		for _, instance := range instances.Instances {
			vmStatusString, _ := convertInstanceStatus(*instance.Status)
			VMStatusInfo := irs.VMStatusInfo{
				IId: irs.IID{
					NameId:   *instance.Name,
					SystemId: *instance.ID,
				},
				VmStatus: vmStatusString,
			}

			vmStatusList = append(vmStatusList, &VMStatusInfo)
		}
		nextstr, _ := getVMNextHref(instances.Next)
		if nextstr != "" {
			listVpcsOptions2 := &vpcv1.ListInstancesOptions{
				Start: core.StringPtr(nextstr),
			}
			instances, _, err = vmHandler.VpcService.ListInstancesWithContext(vmHandler.Ctx, listVpcsOptions2)
			if err != nil {
				getErr := errors.New(fmt.Sprintf("Failed to List VMStatus. err = %s", err.Error()))
				cblogger.Error(getErr.Error())
				LoggingError(hiscallInfo, getErr)
				return nil, getErr
			}
		} else {
			break
		}
	}
	LoggingInfo(hiscallInfo, start)
	return vmStatusList, nil
}
func (vmHandler *IbmVMHandler) GetVMStatus(vmIID irs.IID) (irs.VMStatus, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "GetVMStatus()")
	start := call.Start()
	err := checkVmIID(vmIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VMStatus. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return "", getErr
	}
	instance, err := getRawInstance(vmIID, vmHandler.VpcService, vmHandler.Ctx)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VMStatus. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return "", getErr
	}
	LoggingInfo(hiscallInfo, start)
	return convertInstanceStatus(*instance.Status)
}

func (vmHandler *IbmVMHandler) ListVM() ([]*irs.VMInfo, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, "VM", "ListVM()")
	start := call.Start()
	options := &vpcv1.ListInstancesOptions{}
	instances, _, err := vmHandler.VpcService.ListInstancesWithContext(vmHandler.Ctx, options)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List VM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}

	var vmInstanceList []vpcv1.Instance

	for {
		vmInstanceList = append(vmInstanceList, instances.Instances...)
		nextstr, _ := getVMNextHref(instances.Next)
		if nextstr != "" {
			listVpcsOptions2 := &vpcv1.ListInstancesOptions{
				Start: core.StringPtr(nextstr),
			}
			instances, _, err = vmHandler.VpcService.ListInstancesWithContext(vmHandler.Ctx, listVpcsOptions2)
			if err != nil {
				getErr := errors.New(fmt.Sprintf("Failed to List VM. err = %s", err.Error()))
				cblogger.Error(getErr.Error())
				LoggingError(hiscallInfo, getErr)
				return nil, getErr
				//break
			}
		} else {
			break
		}
	}

	vmList, err := vmHandler.setVMList(vmInstanceList)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List VM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return vmList, nil
}

func (vmHandler *IbmVMHandler) GetVM(vmIID irs.IID) (irs.VMInfo, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, vmIID.NameId, "GetVM()")
	start := call.Start()
	err := checkVmIID(vmIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.VMInfo{}, getErr
	}
	instance, err := getRawInstance(vmIID, vmHandler.VpcService, vmHandler.Ctx)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.VMInfo{}, getErr
	}

	vmInfo, err := vmHandler.setVmInfo(instance)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VM. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.VMInfo{}, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return vmInfo, nil
}

// floatingIPBindVNI associates a floating IP with a VNI (Virtual Network Interface) using
// UpdateFloatingIP. This is the VNI-model replacement for the classic AddInstanceNetworkInterfaceFloatingIP.
func floatingIPBindVNI(floatingIPID, vniID string, vpcService *vpcv1.VpcV1, ctx context.Context) (vpcv1.FloatingIP, error) {
	if floatingIPID == "" || vniID == "" {
		return vpcv1.FloatingIP{}, errors.New("floatingIPBindVNI: floatingIPID and vniID must not be empty")
	}
	patch := &vpcv1.FloatingIPPatch{
		Target: &vpcv1.FloatingIPTargetPatch{
			ID: &vniID,
		},
	}
	patchMap, err := patch.AsPatch()
	if err != nil {
		return vpcv1.FloatingIP{}, fmt.Errorf("floatingIPBindVNI: failed to build patch: %w", err)
	}
	updateOpts := &vpcv1.UpdateFloatingIPOptions{
		ID:              &floatingIPID,
		FloatingIPPatch: patchMap,
	}
	fip, _, err := vpcService.UpdateFloatingIPWithContext(ctx, updateOpts)
	if err != nil {
		return vpcv1.FloatingIP{}, err
	}
	return *fip, nil
}

// floatingIPUnBindVNI disassociates a floating IP from its current target (VNI) by patching
// the target to nil, waits until it has no target, then deletes the floating IP and waits until
// it is gone. This is the VNI-model replacement for the classic
// RemoveInstanceNetworkInterfaceFloatingIP + DeleteFloatingIP sequence.
func floatingIPUnBindVNI(floatingIPID string, vpcService *vpcv1.VpcV1, ctx context.Context) (bool, error) {
	if floatingIPID == "" {
		return false, errors.New("floatingIPUnBindVNI: floatingIPID must not be empty")
	}
	// Disassociate by patching target to nil (empty FloatingIPTargetPatch removes the association).
	patch := map[string]interface{}{
		"target": nil,
	}
	updateOpts := &vpcv1.UpdateFloatingIPOptions{
		ID:              &floatingIPID,
		FloatingIPPatch: patch,
	}
	_, _, err := vpcService.UpdateFloatingIPWithContext(ctx, updateOpts)
	if err != nil {
		return false, fmt.Errorf("floatingIPUnBindVNI: failed to disassociate floating IP %s: %w", floatingIPID, err)
	}
	// The disassociation is asynchronous; wait until the floating IP has no target.
	fipHandler := &IbmPublicIPHandler{Ctx: ctx, VpcService: vpcService}
	if err := fipHandler.waitForFloatingIPAvailable(floatingIPID, ibmDetachWaitTimeout); err != nil {
		return false, fmt.Errorf("floatingIPUnBindVNI: %w", err)
	}
	deleteFloatingIPOptions := vpcService.NewDeleteFloatingIPOptions(floatingIPID)
	_, err = vpcService.DeleteFloatingIPWithContext(ctx, deleteFloatingIPOptions)
	if err != nil {
		return false, fmt.Errorf("floatingIPUnBindVNI: failed to delete floating IP %s: %w", floatingIPID, err)
	}
	// The floating IP is deleted asynchronously ('deleting'); wait until it is gone (404).
	err = waitUntilIbmResourceGone("floating IP", floatingIPID, ibmDeleteWaitTimeout, ibmWaitInterval,
		func() (string, *core.DetailedResponse, error) {
			fip, res, err := vpcService.GetFloatingIPWithContext(ctx, &vpcv1.GetFloatingIPOptions{ID: &floatingIPID})
			if err != nil {
				return "", res, err
			}
			return core.StringNilMapper(fip.Status), res, nil
		})
	if err != nil {
		return false, fmt.Errorf("floatingIPUnBindVNI: %w", err)
	}
	return true, nil
}

func getFloatIPsNextHref(next *vpcv1.PageLink) (string, error) {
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

func getVMNextHref(next *vpcv1.PageLink) (string, error) {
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
func getVolumeNextHref(next *vpcv1.PageLink) (string, error) {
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
func checkVmIID(vmIID irs.IID) error {
	if vmIID.SystemId == "" && vmIID.NameId == "" {
		return errors.New("invalid IID")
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
	if vmReqInfo.KeyPairIID.NameId == "" && vmReqInfo.KeyPairIID.SystemId == "" {
		return errors.New("invalid VM KeyPairIID")
	}
	if vmReqInfo.VMSpecName == "" {
		return errors.New("invalid VM VMSpecName")
	}
	return nil
}
func getRawVolume(volumeIId irs.IID, vpcService *vpcv1.VpcV1, ctx context.Context) (vpcv1.Volume, error) {
	if volumeIId.SystemId == "" {
		options := &vpcv1.ListVolumesOptions{}
		volumes, _, err := vpcService.ListVolumesWithContext(ctx, options)
		if err != nil {
			return vpcv1.Volume{}, err
		}
		for {
			for _, volume := range volumes.Volumes {
				if *volume.Name == volumeIId.NameId {
					return volume, nil
				}
			}
			nextstr, _ := getVolumeNextHref(volumes.Next)
			if nextstr != "" {
				listVolumeOptionsNext := &vpcv1.ListVolumesOptions{
					Start: core.StringPtr(nextstr),
				}
				volumes, _, err = vpcService.ListVolumesWithContext(ctx, listVolumeOptionsNext)
				if err != nil {
					return vpcv1.Volume{}, err
				}
			} else {
				break
			}
		}
		err = errors.New(fmt.Sprintf("not found Volume %s", volumeIId.NameId))
		return vpcv1.Volume{}, err
	} else {
		options := &vpcv1.GetVolumeOptions{}
		options.SetID(volumeIId.SystemId)
		volume, _, err := vpcService.GetVolumeWithContext(ctx, options)
		if err != nil {
			return vpcv1.Volume{}, err
		}
		return *volume, err
	}
}

func getRawInstance(vmIID irs.IID, vpcService *vpcv1.VpcV1, ctx context.Context) (vpcv1.Instance, error) {
	if vmIID.SystemId == "" {
		options := &vpcv1.ListInstancesOptions{}
		instances, _, err := vpcService.ListInstancesWithContext(ctx, options)
		if err != nil {
			return vpcv1.Instance{}, err
		}
		for {
			for _, instance := range instances.Instances {
				if *instance.Name == vmIID.NameId {
					return instance, nil
				}
			}
			nextstr, _ := getVMNextHref(instances.Next)
			if nextstr != "" {
				listInstanceOptionsNext := &vpcv1.ListInstancesOptions{
					Start: core.StringPtr(nextstr),
				}
				instances, _, err = vpcService.ListInstancesWithContext(ctx, listInstanceOptionsNext)
				if err != nil {
					return vpcv1.Instance{}, err
					//break
				}
			} else {
				break
			}
		}
		err = errors.New(fmt.Sprintf("not found VM %s", vmIID.NameId))
		return vpcv1.Instance{}, err
	} else {
		instanceOptions := &vpcv1.GetInstanceOptions{}
		instanceOptions.SetID(vmIID.SystemId)
		instance, _, err := vpcService.GetInstanceWithContext(ctx, instanceOptions)
		if err != nil {
			return vpcv1.Instance{}, err
		}
		return *instance, nil
	}
}
func getSuspendVMCheck(status string) error {
	switch status {
	case "running":
		return nil
	case "pausing", "pending", "stopping", "resuming", "restarting", "failed", "stopped", "paused", "starting":
		status, _ := convertInstanceStatus(status)
		return errors.New(fmt.Sprintf("can't ReBoot VM when your VM Status is %s", status))
	case "deleting":
		return errors.New("can't ReBoot VM when your VM Status is Terminating")
	case "":
		return errors.New("can't ReBoot VM when your VM Status is NotExist")
	default:
		return errors.New("UnKnown STATUS")
	}
}

func getResumeVMCheck(status string) error {
	switch status {
	case "stopped", "paused":
		return nil
	case "pausing", "pending", "stopping", "running", "resuming", "restarting", "failed", "starting":
		status, _ := convertInstanceStatus(status)
		return errors.New(fmt.Sprintf("can't ReBoot VM when your VM Status is %s", status))
	case "deleting":
		return errors.New("can't ReBoot VM when your VM Status is Terminating")
	case "":
		return errors.New("can't ReBoot VM when your VM Status is NotExist")
	default:
		return errors.New("UnKnown STATUS")
	}
}
func getRebootCheck(status string) error {
	switch status {
	case "pausing", "pending", "stopping", "running", "resuming", "restarting", "failed", "stopped", "paused", "starting":
		return nil
	case "deleting":
		return errors.New("can't ReBoot VM when your VM Status is Terminating")
	case "":
		return errors.New("can't ReBoot VM when your VM Status is NotExist")
	default:
		return errors.New("UnKnown STATUS")
	}
}

func convertInstanceStatus(status string) (irs.VMStatus, error) {
	switch status {
	case "pausing", "pending", "stopping":
		return irs.Suspending, nil
	case "stopped", "paused":
		return irs.Suspended, nil
	case "failed":
		return irs.Failed, nil
	case "restarting":
		return irs.Rebooting, nil
	case "resuming":
		return irs.Resuming, nil
	case "deleting":
		return irs.Terminating, nil
	case "running":
		return irs.Running, nil
	// TODO: cannot distinguish starting from Creating.
	case "starting":
		return irs.Resuming, nil
	case "":
		return irs.NotExist, nil
	default:
		return "", errors.New("UnKnown STATUS")
	}
}

func deleteInstance(instanceId string, vpcService *vpcv1.VpcV1, ctx context.Context) error {
	deleteInstanceOptions := &vpcv1.DeleteInstanceOptions{}
	deleteInstanceOptions.SetID(instanceId)
	_, err := vpcService.DeleteInstanceWithContext(ctx, deleteInstanceOptions)
	return err
}

// removeFloatingIps removes all floating IPs associated with any VNI attached to the instance.
// Uses the VNI model: ListInstanceNetworkAttachments → per VNI: ListFloatingIps(TargetID=vniID)
// → UpdateFloatingIP(target=nil) + DeleteFloatingIP.
func removeFloatingIps(instance vpcv1.Instance, vpcService *vpcv1.VpcV1, ctx context.Context) error {
	if instance.ID == nil {
		return errors.New("removeFloatingIps: instance ID is nil")
	}
	attachments, _, err := vpcService.ListInstanceNetworkAttachmentsWithContext(ctx, &vpcv1.ListInstanceNetworkAttachmentsOptions{
		InstanceID: instance.ID,
	})
	if err != nil {
		return fmt.Errorf("removeFloatingIps: failed to list network attachments for instance %s: %w", *instance.ID, err)
	}
	for _, att := range attachments.NetworkAttachments {
		if att.VirtualNetworkInterface == nil || att.VirtualNetworkInterface.ID == nil {
			continue
		}
		vniID := *att.VirtualNetworkInterface.ID
		// List floating IPs targeting this VNI.
		listFIPOpts := &vpcv1.ListFloatingIpsOptions{}
		listFIPOpts.SetTargetID(vniID)
		fipCollection, _, listFIPErr := vpcService.ListFloatingIpsWithContext(ctx, listFIPOpts)
		if listFIPErr != nil {
			return fmt.Errorf("removeFloatingIps: failed to list floating IPs for VNI %s: %w", vniID, listFIPErr)
		}
		for _, fip := range fipCollection.FloatingIps {
			if fip.ID == nil {
				continue
			}
			_, unbindErr := floatingIPUnBindVNI(*fip.ID, vpcService, ctx)
			if unbindErr != nil {
				return unbindErr
			}
		}
	}
	return nil
}

// getKeyIId returns the key pair of the instance. The error reports a failed lookup;
// a missing initialization (HTTP 404) is not an error.
func (vmHandler *IbmVMHandler) getKeyIId(instance vpcv1.Instance) (irs.IID, error) {
	// KeyGet
	var instanceId = ""
	if instance.ID != nil {
		instanceId = *instance.ID
	} else {
		return irs.IID{}, nil
	}
	instanceInitializationOptions := &vpcv1.GetInstanceInitializationOptions{}
	instanceInitializationOptions.SetID(instanceId)
	initData, res, err := vmHandler.VpcService.GetInstanceInitializationWithContext(vmHandler.Ctx, instanceInitializationOptions)
	if err != nil {
		return irs.IID{}, ibmSubLookupError("the key pair", res, err)
	}
	if initData != nil && len(initData.Keys) > 0 {
		jsonInitDataBytes, err := json.Marshal(initData.Keys[0])
		if err == nil {
			var keyRef vpcv1.KeyReference
			err = json.Unmarshal(jsonInitDataBytes, &keyRef)
			if err == nil && keyRef.ID != nil && keyRef.Name != nil {
				return irs.IID{
					NameId:   *keyRef.Name,
					SystemId: *keyRef.ID,
				}, nil
			}
		}
	}
	return irs.IID{}, nil
}

// ibmSubLookupError returns the error of a failed sub-resource lookup, naming the sub-resource.
// A sub-resource that is not found (HTTP 404) is not an error: its fields are left empty.
func ibmSubLookupError(subResource string, res *core.DetailedResponse, err error) error {
	if err == nil || isIbmHTTPNotFound(res) {
		return nil
	}
	return fmt.Errorf("failed to get %s: %w", subResource, err)
}

// appendLookupError adds msg to the LookupError entry of kvList, creating the entry if needed.
func appendLookupError(kvList []irs.KeyValue, key string, msg string) []irs.KeyValue {
	for i := range kvList {
		if kvList[i].Key == key {
			kvList[i].Value += "; " + msg
			return kvList
		}
	}
	return append(kvList, irs.KeyValue{Key: key, Value: msg})
}

type vmNetworkInfo struct {
	NetworkInterface  string
	PublicIP          string
	AccessPoint       string
	SecurityGroupIIds []irs.IID
	NICs              []irs.VMNICInfo
	PrivateIPs        []string
	PublicIPs         []string
}

// getBootVolumeInfo fetches the boot volume once; size, profile and OS are all read from it.
// The error reports a failed lookup; a boot volume that is not found (HTTP 404) is not an error.
func (vmHandler *IbmVMHandler) getBootVolumeInfo(instance vpcv1.Instance) (*vpcv1.Volume, error) {
	if instance.BootVolumeAttachment == nil || instance.BootVolumeAttachment.Volume == nil || instance.BootVolumeAttachment.Volume.ID == nil {
		return nil, nil
	}
	rawVolume, res, err := vmHandler.VpcService.GetVolumeWithContext(vmHandler.Ctx, &vpcv1.GetVolumeOptions{ID: instance.BootVolumeAttachment.Volume.ID})
	if err != nil || rawVolume == nil {
		return nil, ibmSubLookupError("the boot volume", res, err)
	}
	return rawVolume, nil
}

// getNetworkInfo collects network information using the VNI model.
// Strategy:
//  1. ListInstanceNetworkAttachments → per attachment get VNI ID, subnet, primaryIP
//  2. GetVirtualNetworkInterface(vniID) → security groups
//  3. ListFloatingIps(TargetID=vniID) → floating IPs for each VNI
//
// The classic GetInstanceNetworkInterface / ListInstanceNetworkInterfaces APIs still return
// read-only representations for VNI-model instances (subnet, primaryIP) but do NOT return
// SecurityGroups or FloatingIps for VNI-model NICs. Therefore we do NOT use them for those
// fields and instead query the VNI directly.
//
// The error reports the lookups that failed; a sub-resource that is not found (HTTP 404) is not an error.
func (vmHandler *IbmVMHandler) getNetworkInfo(instance vpcv1.Instance) (vmNetworkInfo, error) {
	var instanceId = ""
	var vpcId = ""
	if instance.ID != nil {
		instanceId = *instance.ID
	}
	if instance.VPC != nil && instance.VPC.ID != nil {
		vpcId = *instance.VPC.ID
	}
	if instanceId == "" {
		return vmNetworkInfo{}, nil
	}

	info := vmNetworkInfo{}
	var lookupErrs []error

	// Step 1: list network attachments to get VNI IDs and basic NIC info.
	attachments, attRes, attErr := vmHandler.VpcService.ListInstanceNetworkAttachmentsWithContext(vmHandler.Ctx, &vpcv1.ListInstanceNetworkAttachmentsOptions{
		InstanceID: &instanceId,
	})
	if attErr != nil || attachments == nil {
		return info, ibmSubLookupError("the network attachments", attRes, attErr)
	}

	// Determine default SG ID for filtering (same logic as before).
	var defaultSGId string
	if vpcId != "" {
		getVpcOptions := &vpcv1.GetVPCOptions{}
		getVpcOptions.SetID(vpcId)
		vpc, vpcRes, vpcErr := vmHandler.VpcService.GetVPCWithContext(vmHandler.Ctx, getVpcOptions)
		if err := ibmSubLookupError("the VPC "+vpcId, vpcRes, vpcErr); err != nil {
			lookupErrs = append(lookupErrs, err)
		}
		if vpc != nil && vpc.DefaultSecurityGroup != nil && vpc.DefaultSecurityGroup.ID != nil {
			defaultSGId = *vpc.DefaultSecurityGroup.ID
		}
	}

	var allPublicIPs []string
	var allPrivateIPs []string

	for deviceIndex, att := range attachments.NetworkAttachments {
		if att.VirtualNetworkInterface == nil || att.VirtualNetworkInterface.ID == nil {
			continue
		}
		vniID := *att.VirtualNetworkInterface.ID

		nicInfo := irs.VMNICInfo{
			DeviceIndex: deviceIndex,
		}

		// Attachment provides name, subnet, primaryIP directly.
		if att.VirtualNetworkInterface.Name != nil {
			nicInfo.IId = irs.IID{NameId: *att.VirtualNetworkInterface.Name, SystemId: vniID}
		} else {
			nicInfo.IId = irs.IID{SystemId: vniID}
		}
		if att.Subnet != nil && att.Subnet.ID != nil {
			subnetName := ""
			if att.Subnet.Name != nil {
				subnetName = *att.Subnet.Name
			}
			nicInfo.SubnetIID = irs.IID{NameId: subnetName, SystemId: *att.Subnet.ID}
		}
		var privateIPs []string
		if att.PrimaryIP != nil && att.PrimaryIP.Address != nil {
			privateIPs = append(privateIPs, *att.PrimaryIP.Address)
		}
		nicInfo.PrivateIPs = privateIPs
		allPrivateIPs = append(allPrivateIPs, privateIPs...)

		// Step 2: GetVirtualNetworkInterface for security groups.
		vni, vniRes, vniErr := vmHandler.VpcService.GetVirtualNetworkInterfaceWithContext(vmHandler.Ctx, &vpcv1.GetVirtualNetworkInterfaceOptions{
			ID: &vniID,
		})
		if err := ibmSubLookupError("the network interface "+vniID, vniRes, vniErr); err != nil {
			lookupErrs = append(lookupErrs, err)
		}
		if vniErr == nil && vni != nil {
			// Primary NIC name from VNI if not set above.
			if nicInfo.IId.NameId == "" && vni.Name != nil {
				nicInfo.IId.NameId = *vni.Name
			}
			// Security groups: collect for first (primary) attachment only.
			if deviceIndex == 0 {
				var sgIIds []irs.IID
				for _, sg := range vni.SecurityGroups {
					if sg.ID == nil {
						continue
					}
					if defaultSGId != "" && defaultSGId == *sg.ID {
						continue // skip default SG (same filter as before)
					}
					sgName := ""
					if sg.Name != nil {
						sgName = *sg.Name
					}
					sgIIds = append(sgIIds, irs.IID{NameId: sgName, SystemId: *sg.ID})
				}
				info.SecurityGroupIIds = sgIIds
			}
			// NIC name for info.NetworkInterface (primary NIC only).
			if deviceIndex == 0 && vni.Name != nil {
				info.NetworkInterface = *vni.Name
			}
		}

		// Step 3: ListFloatingIps(TargetID=vniID) for public IPs on this VNI.
		listFIPOpts := &vpcv1.ListFloatingIpsOptions{}
		listFIPOpts.SetTargetID(vniID)
		fipCollection, fipRes, fipErr := vmHandler.VpcService.ListFloatingIpsWithContext(vmHandler.Ctx, listFIPOpts)
		if err := ibmSubLookupError("the floating IPs of "+vniID, fipRes, fipErr); err != nil {
			lookupErrs = append(lookupErrs, err)
		}
		var publicIPs []string
		if fipErr == nil && fipCollection != nil {
			for _, fip := range fipCollection.FloatingIps {
				if fip.Address != nil {
					publicIPs = append(publicIPs, *fip.Address)
				}
			}
		}
		nicInfo.PublicIPs = publicIPs
		allPublicIPs = append(allPublicIPs, publicIPs...)

		// Set top-level PublicIP/AccessPoint from primary attachment.
		if deviceIndex == 0 && len(publicIPs) > 0 {
			info.PublicIP = publicIPs[0]
			info.AccessPoint = publicIPs[0]
		}

		info.NICs = append(info.NICs, nicInfo)
	}

	info.PrivateIPs = allPrivateIPs
	info.PublicIPs = allPublicIPs

	if len(lookupErrs) == 0 {
		return info, nil
	}
	msgs := make([]string, 0, len(lookupErrs))
	for _, lookupErr := range lookupErrs {
		msgs = append(msgs, lookupErr.Error())
	}
	// Join with "; " (not errors.Join, which uses newlines) to match the other LookupError messages.
	return info, errors.New(strings.Join(msgs, "; "))
}

func (vmHandler *IbmVMHandler) setVmInfo(instance vpcv1.Instance) (irs.VMInfo, error) {
	// Volume is absent until the volume is provisioned (e.g. a pending instance or a new attachment)
	bootVolumeID := ""
	if instance.BootVolumeAttachment != nil && instance.BootVolumeAttachment.Volume != nil && instance.BootVolumeAttachment.Volume.ID != nil {
		bootVolumeID = *instance.BootVolumeAttachment.Volume.ID
	}
	var dataDiskIIDs []irs.IID
	for _, rawDataDisk := range instance.VolumeAttachments {
		if rawDataDisk.Volume == nil || rawDataDisk.Volume.ID == nil {
			continue
		}
		if *rawDataDisk.Volume.ID != bootVolumeID {
			name := ""
			if rawDataDisk.Volume.Name != nil {
				name = *rawDataDisk.Volume.Name
			}
			dataDiskIIDs = append(dataDiskIIDs, irs.IID{
				NameId:   name,
				SystemId: *rawDataDisk.Volume.ID,
			})
		}
	}
	vmInfo := irs.VMInfo{
		IId: irs.IID{
			NameId:   *instance.Name,
			SystemId: *instance.ID,
		},
		StartTime: time.Time(*instance.CreatedAt).Local(),
		Region: irs.RegionInfo{
			Region: vmHandler.Region.Region,
			Zone:   *instance.Zone.Name,
		},
		VMSpecName: *instance.Profile.Name,
		VpcIID: irs.IID{
			NameId:   *instance.VPC.Name,
			SystemId: *instance.VPC.ID,
		},
		SubnetIID: irs.IID{
			NameId:   *instance.PrimaryNetworkInterface.Subnet.Name,
			SystemId: *instance.PrimaryNetworkInterface.Subnet.ID,
		},
		PrivateIP:      *instance.PrimaryNetworkInterface.PrimaryIP.Address,
		VMUserId:       CBDefaultVmUserName,
		RootDeviceName: "Not visible in IBM",
		VMBlockDisk:    "Not visible in IBM",
		DataDiskIIDs:   dataDiskIIDs,
	}
	chanCount := 0
	// Failed sub-resource lookups: reported in the LookupError entry instead of leaving fields silently empty.
	var lookupErrs []error
	// KeyGet
	type keyResult struct {
		iid irs.IID
		err error
	}
	keyDone := make(chan keyResult)
	chanCount++
	go func() {
		iid, err := vmHandler.getKeyIId(instance)
		keyDone <- keyResult{iid, err}
	}()

	type networkResult struct {
		info vmNetworkInfo
		err  error
	}
	networkDone := make(chan networkResult)
	chanCount++
	go func() {
		info, err := vmHandler.getNetworkInfo(instance)
		networkDone <- networkResult{info, err}
	}()

	type volumeResult struct {
		volume *vpcv1.Volume
		err    error
	}
	volumeDone := make(chan volumeResult)
	chanCount++
	go func() {
		volume, err := vmHandler.getBootVolumeInfo(instance)
		volumeDone <- volumeResult{volume, err}
	}()
	var bootVolume *vpcv1.Volume

	for i := 0; i < chanCount; i++ {
		select {
		case keyRes := <-keyDone:
			vmInfo.KeyPairIId = keyRes.iid
			if keyRes.err != nil {
				lookupErrs = append(lookupErrs, keyRes.err)
			}
		case netRes := <-networkDone:
			netInfo := netRes.info
			if netRes.err != nil {
				lookupErrs = append(lookupErrs, netRes.err)
			}
			if len(netInfo.NICs) > 0 {
				vmInfo.NICs = netInfo.NICs
			} else {
				// Fallback if ListInstanceNetworkInterfaces failed
				vmInfo.NICs = append(vmInfo.NICs, irs.VMNICInfo{IId: irs.IID{NameId: netInfo.NetworkInterface, SystemId: netInfo.NetworkInterface}})
			}
			vmInfo.NetworkInterface = netInfo.NetworkInterface
			vmInfo.PublicIP = netInfo.PublicIP
			vmInfo.AccessPoint = netInfo.AccessPoint
			vmInfo.SecurityGroupIIds = netInfo.SecurityGroupIIds
			if len(netInfo.PrivateIPs) > 0 {
				vmInfo.PrivateIPs = netInfo.PrivateIPs
			}
			if len(netInfo.PublicIPs) > 0 {
				vmInfo.PublicIPs = netInfo.PublicIPs
			}
		case volRes := <-volumeDone:
			bootVolume = volRes.volume
			if volRes.err != nil {
				lookupErrs = append(lookupErrs, volRes.err)
			}
		}
	}

	vmInfo.RootDiskType = "general-purpose"
	if bootVolumeID != "" {
		vmInfo.VMBootDisk = bootVolumeID
	}
	// Image is absent for an instance not provisioned from an image (e.g. booted from a volume)
	if instance.Image != nil && instance.Image.ID != nil {
		vmInfo.ImageIId = irs.IID{NameId: *instance.Image.ID, SystemId: *instance.Image.ID}
		if instance.Image.Name != nil {
			vmInfo.ImageIId.NameId = *instance.Image.Name
		}
	}
	if bootVolume != nil {
		if bootVolume.Capacity != nil {
			vmInfo.RootDiskSizeGiB = strconv.Itoa(int(*bootVolume.Capacity))
		}
		if bootVolume.Profile != nil && bootVolume.Profile.Name != nil {
			vmInfo.RootDiskType = *bootVolume.Profile.Name
		}
	}
	if bootVolume != nil && bootVolume.OperatingSystem != nil && bootVolume.OperatingSystem.Name != nil {
		isWindows := strings.Contains(strings.ToLower(*bootVolume.OperatingSystem.Name), "windows")
		if isWindows {
			vmInfo.Platform = irs.WINDOWS
			vmInfo.VMUserId = "Administrator"
			vmInfo.AccessPoint = vmInfo.AccessPoint + ":3389"
		} else {
			vmInfo.Platform = irs.LINUX_UNIX
			vmInfo.VMUserId = "cb-user"
			vmInfo.AccessPoint = vmInfo.AccessPoint + ":22"
		}
	}

	tagHandler := IbmTagHandler{
		Region:         vmHandler.Region,
		CredentialInfo: vmHandler.CredentialInfo,
		VpcService:     vmHandler.VpcService,
		Ctx:            vmHandler.Ctx,
		SearchService:  vmHandler.SearchService,
	}

	var tags []irs.KeyValue
	var err error
	if instance.CRN != nil {
		tags, err = tagHandler.listTagByCRN(*instance.CRN, GetCallLogScheme(vmHandler.Region, call.TAG, *instance.Name, "ListTag()"), call.Start())
	} else {
		tags, err = tagHandler.ListTag(irs.VM, irs.IID{SystemId: *instance.ID})
	}
	if err != nil {
		cblogger.Warn("Failed to get tags of the VM (" + *instance.Name + "). err = " + err.Error())
		lookupErrs = append(lookupErrs, fmt.Errorf("failed to get the tags: %w", err))
	}

	vmInfo.TagList = tags

	vmInfo.KeyValueList = irs.StructToKeyValueList(instance)
	for _, lookupErr := range lookupErrs {
		vmInfo.KeyValueList = appendLookupError(vmInfo.KeyValueList, vmLookupErrorKey, lookupErr.Error())
	}

	return vmInfo, nil
}

// vmLookupErrorKey is the KeyValueList key that reports the failed sub-resource lookups of a VM.
const vmLookupErrorKey = "LookupError"

type vmInfoWithError struct {
	VMInfo irs.VMInfo
	err    error
}

func (vmHandler *IbmVMHandler) setVmInfoWithContext(ctx context.Context, instance vpcv1.Instance) (irs.VMInfo, error) {
	done := make(chan vmInfoWithError)

	go func() {
		vmInfo, err := vmHandler.setVmInfo(instance)
		done <- vmInfoWithError{
			VMInfo: vmInfo,
			err:    err,
		}
	}()
	select {
	case vmInfoWithErrorDone := <-done:
		return vmInfoWithErrorDone.VMInfo, vmInfoWithErrorDone.err
	case <-ctx.Done():
		return irs.VMInfo{}, nil
	}
}

func (vmHandler *IbmVMHandler) setVMList(instanceList []vpcv1.Instance) ([]*irs.VMInfo, error) {
	vmListCount := len(instanceList)
	vmList := make([]*irs.VMInfo, len(instanceList))

	if vmListCount == 0 {
		return vmList, nil
	}
	var wg sync.WaitGroup

	ctx, cancel := context.WithCancel(context.Background())

	defer cancel()

	var globalErr error

	for i, vmInstance := range instanceList {
		wg.Add(1)
		index := i
		dumpInstance := vmInstance
		go func() {
			defer wg.Done()
			vmInfo, err := vmHandler.setVmInfoWithContext(ctx, dumpInstance)
			if err != nil {
				cancel()
				if globalErr == nil {
					globalErr = err
				}
			}
			vmList[index] = &vmInfo
		}()
	}
	wg.Wait()

	if globalErr != nil {
		return nil, globalErr
	}

	return vmList, nil
}

func (vmHandler *IbmVMHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, "VM", "ListIID()")
	start := call.Start()

	var iidList []*irs.IID

	options := &vpcv1.ListInstancesOptions{}
	instances, _, err := vmHandler.VpcService.ListInstancesWithContext(vmHandler.Ctx, options)
	if err != nil {
		err = errors.New(fmt.Sprintf("Failed to List VM. err = %s", err.Error()))
		cblogger.Error(err.Error())
		LoggingError(hiscallInfo, err)
		return make([]*irs.IID, 0), err
	}

	for {
		for _, instance := range instances.Instances {
			var iid irs.IID

			if instance.ID != nil {
				iid.SystemId = *instance.ID
			}
			if instance.Name != nil {
				iid.NameId = *instance.Name
			}

			iidList = append(iidList, &iid)
		}
		nextstr, _ := getVMNextHref(instances.Next)
		if nextstr != "" {
			listVpcsOptions2 := &vpcv1.ListInstancesOptions{
				Start: core.StringPtr(nextstr),
			}
			instances, _, err = vmHandler.VpcService.ListInstancesWithContext(vmHandler.Ctx, listVpcsOptions2)
			if err != nil {
				err = errors.New(fmt.Sprintf("Failed to List VM. err = %s", err.Error()))
				cblogger.Error(err.Error())
				LoggingError(hiscallInfo, err)
				return make([]*irs.IID, 0), err
			}
		} else {
			break
		}
	}

	LoggingInfo(hiscallInfo, start)

	return iidList, nil
}

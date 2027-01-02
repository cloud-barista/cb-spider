// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// program by ysjeon@mz.co.kr, 2019.07.
// modify by devunet@mz.co.kr, 2019.11.
// Updated by CB-Spider Team, 2026.04.

package resources

import (
	"context"
	"errors"
	_ "errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	//keypair "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	cdcom "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	//cim "github.com/cloud-barista/cb-spider/cloud-info-manager"
	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/googleapi"

	// "golang.org/x/oauth2/google"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type GCPVMHandler struct {
	Region     idrv.RegionInfo
	Ctx        context.Context
	Client     *compute.Service
	Credential idrv.CredentialInfo
}

// https://cloud.google.com/compute/docs/reference/rest/v1/instances
// https://cloud.google.com/compute/docs/disks#disk-types
func (vmHandler *GCPVMHandler) StartVM(vmReqInfo irs.VMReqInfo) (irs.VMInfo, error) {
	// Set VM Create Information
	// GCP needs the ProjectID in reqinfo
	vmName := vmReqInfo.IId.NameId
	projectID := vmHandler.Credential.ProjectID
	prefix := "https://www.googleapis.com/compute/v1/projects/" + projectID

	region := vmHandler.Region.Region
	zone := vmHandler.Region.Zone

	if vmHandler.Region.TargetZone != "" {
		zone = vmHandler.Region.TargetZone
	}

	clientEmail := vmHandler.Credential.ClientEmail

	imageURL := vmReqInfo.ImageIID.SystemId
	isMyImage := false
	isWindows := false

	// public Image vs myImage
	if vmReqInfo.ImageType == irs.MyImage {
		isMyImage = true
		imageURL = "global/machineImages/" + imageURL // MyImage uses an ID rather than an image URL, so prepend the URL prefix
	}
	isWindows = vmReqInfo.WindowsType // resolved by the common-runtime (no image lookup here)

	var pubKey string
	cblogger.Info("isMyImage = ", isMyImage)
	cblogger.Info("isWindows = ", isWindows)

	// Set keyPair info only for non-Windows VMs
	if !isWindows && vmReqInfo.SkipDefaultUserSetup {
		// No local key store: the public key is given directly and injected through the native
		// ssh-keys metadata; GCP's guest agent creates the account named by VMUserId.
		if strings.TrimSpace(vmReqInfo.PublicKey) == "" || strings.TrimSpace(vmReqInfo.VMUserId) == "" {
			return irs.VMInfo{}, errors.New("PublicKey and VMUserId are required when SkipDefaultUserSetup is set")
		}
		user := strings.TrimSpace(vmReqInfo.VMUserId)
		pubKey = user + ":" + strings.TrimSpace(vmReqInfo.PublicKey) + " " + user
	} else if !isWindows {
		//KEYPAIR HANDLER
		keypairHandler := GCPKeyPairHandler{
			vmHandler.Credential, vmHandler.Region}
		keypairInfo, errKeypair := keypairHandler.GetKey(vmReqInfo.KeyPairIID)
		if errKeypair != nil {
			cblogger.Error(errKeypair)
			return irs.VMInfo{}, errKeypair
		}

		cblogger.Debug("Creation Public key")
		publicKey, errPub := cdcom.MakePublicKeyFromPrivateKey(keypairInfo.PrivateKey)
		if errPub != nil {
			cblogger.Error(errPub)
			return irs.VMInfo{}, errPub
		}

		pubKey = "cb-user:" + strings.TrimSpace(publicKey) + " " + "cb-user"
		cblogger.Debug("keypairInfo Information")
		cblogger.Debug(keypairInfo)

	}

	// Security Group Tags
	var securityTags []string
	for _, item := range vmReqInfo.SecurityGroupIIDs {
		securityTags = append(securityTags, item.SystemId)
	}
	cblogger.Info("Security Tags Information : ", securityTags)
	networkURL := prefix + "/global/networks/" + vmReqInfo.VpcIID.SystemId
	subnetWorkURL := prefix + "/regions/" + region + "/subnetworks/" + vmReqInfo.SubnetIID.SystemId

	cblogger.Info("networkURL 정보 : ", networkURL)
	cblogger.Info("subnetWorkURL 정보 : ", subnetWorkURL)

	labels := map[string]string{
		"keypair": strings.ToLower(vmReqInfo.KeyPairIID.SystemId),
	}

	for _, t := range vmReqInfo.TagList {
		if t.Key == "keypair" {
			continue
		}
		labels[t.Key] = t.Value
	}

	instance := &compute.Instance{
		Name: vmName,
		Metadata: &compute.Metadata{
			Items: []*compute.MetadataItems{
				{Key: "ssh-keys",
					Value: &pubKey},
			},
		},
		Labels:      labels,
		Description: "compute sample instance",
		MachineType: prefix + "/zones/" + zone + "/machineTypes/" + vmReqInfo.VMSpecName,
		Disks: []*compute.AttachedDisk{
			{
				AutoDelete: true,
				Boot:       true,
				Type:       "PERSISTENT",
			},
		},
		NetworkInterfaces: []*compute.NetworkInterface{
			{
				Network:    networkURL,
				Subnetwork: subnetWorkURL,
			},
		},
		ServiceAccounts: []*compute.ServiceAccount{
			{
				Email: clientEmail,
				Scopes: []string{
					compute.DevstorageFullControlScope,
					compute.ComputeScope,
				},
			},
		},
		Tags: &compute.Tags{
			Items: securityTags,
		},
	}

	if vmReqInfo.AssignPublicIP == nil || *vmReqInfo.AssignPublicIP {
		instance.NetworkInterfaces[0].AccessConfigs = []*compute.AccessConfig{
			{
				Type: "ONE_TO_ONE_NAT",
				Name: "External NAT", // default
			},
		}
	}

	// Windows: set the administrator password and enable the account
	if isWindows && !vmReqInfo.SkipDefaultUserSetup { // skip: no Windows password script (reset the password natively)
		err := cdcom.ValidateWindowsPassword(vmReqInfo.VMUserPasswd)
		if err != nil {
			return irs.VMInfo{}, err
		}

		winOsMeta := "net user \"administrator\" \"" + vmReqInfo.VMUserPasswd + "\"\nnet user administrator /active:yes"
		winOsPwd := compute.MetadataItems{Key: "windows-startup-script-cmd", Value: &winOsMeta}
		instance.Metadata.Items = append(instance.Metadata.Items, &winOsPwd)
	} else if vmReqInfo.UserData != "" {
		// startup-script runs on every boot via the guest agent, regardless of cloud-init support in the image.
		userData := vmReqInfo.UserData
		instance.Metadata.Items = append(instance.Metadata.Items, &compute.MetadataItems{Key: "startup-script", Value: &userData})
	}

	// For a MyImage, set SourceMachineImage
	if isMyImage {
		// GCP does not allow overriding the disk properties of a machine image, so a requested root disk
		// type or size is not applied. It is ignored rather than rejected because CB-Tumblebug resends
		// the current size when it adds nodes.
		isSet := func(v string) bool { return v != "" && !strings.EqualFold(v, "default") }
		if isSet(vmReqInfo.RootDiskType) || isSet(vmReqInfo.RootDiskSizeGiB) {
			cblogger.Warnf("RootDiskType %q and RootDiskSizeGiB %q are ignored for VM %s: a VM from a machine image keeps its disks", vmReqInfo.RootDiskType, vmReqInfo.RootDiskSizeGiB, vmReqInfo.IId.NameId)
		}
		instance.SourceMachineImage = imageURL
	} else {
		// GCP does not propagate instance labels to disks, so set them on the boot disk explicitly.
		instance.Disks[0].InitializeParams = &compute.AttachedDiskInitializeParams{
			SourceImage: imageURL,
			Labels:      labels,
		}

		// Issue #348: support changing the root disk type and size
		// Root disk type

		if vmReqInfo.RootDiskType == "" || strings.EqualFold(vmReqInfo.RootDiskType, "default") {
			// Leave the disk type untouched when none is given
		} else {
			//https://cloud.google.com/compute/docs/disks#disk-types
			instance.Disks[0].InitializeParams.DiskType = prefix + "/zones/" + zone + "/diskTypes/" + vmReqInfo.RootDiskType
		}

		// Root disk size
		if vmReqInfo.RootDiskSizeGiB == "" || strings.EqualFold(vmReqInfo.RootDiskSizeGiB, "default") {
			//instance.Disks[0].InitializeParams.DiskSizeGb = diskSize.minSize
		} else {

			iDiskSize, err := strconv.ParseInt(vmReqInfo.RootDiskSizeGiB, 10, 64)
			if err != nil {
				cblogger.Error(err)
				return irs.VMInfo{}, err
			}

			var diskType = ""

			if vmReqInfo.RootDiskType == "" || strings.EqualFold(vmReqInfo.RootDiskType, "default") {
				// Leave diskType empty so that GCP applies its default disk type
			} else {
				diskType = vmReqInfo.RootDiskType
				cblogger.Infof("Root disk type %s / size %dGB; validation is delegated to GCP.", diskType, iDiskSize)
			}


			cblogger.Infof("Requested root disk size %dGB; validation is delegated to GCP.", iDiskSize)

			instance.Disks[0].InitializeParams.DiskSizeGb = iDiskSize

		}
	}

	for _, dataDisk := range vmReqInfo.DataDiskIIDs {
		disk := compute.AttachedDisk{
			Source: prefix + "/zones/" + zone + "/disks/" + dataDisk.SystemId,
		}
		instance.Disks = append(instance.Disks, &disk)
	}

	cblogger.Info("VM Creation Started")
	cblogger.Debug(instance)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmName,
		CloudOSAPI:   "Insert()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	op, err1 := vmHandler.Client.Instances.Insert(projectID, zone, instance).Do()

	if err1 != nil {
		e, ok := err1.(*googleapi.Error)

		// Certain VM types (GPU VMs, storage-optimized VMs, etc.) do not support live migration
		// and require 'OnHostMaintenance' to be set to 'TERMINATE'.
		// Detect scheduling-related 400 errors using generalized keywords:
		//   - "onhostmaintenance": GCP API field name, present in scheduling constraint errors
		//   - "not support live migration": present in GPU accelerator VM errors
		// If matched, retry VM creation with OnHostMaintenance set to TERMINATE.
		errorLower := strings.ToLower(err1.Error())
		liveMigrationNotSupport := strings.Contains(errorLower, "onhostmaintenance") ||
			strings.Contains(errorLower, "not support live migration")
		if ok && e.Code == http.StatusBadRequest && liveMigrationNotSupport {
			cblogger.Info("vm creating with Scheduling struct to set live migration to TERMINATE")
			instance.Scheduling = &compute.Scheduling{
				OnHostMaintenance: "TERMINATE",
			}
			op, err1 = vmHandler.Client.Instances.Insert(projectID, zone, instance).Do()

			if err1 != nil {
				callLogInfo.ErrorMSG = err1.Error()
				callogger.Error(call.String(callLogInfo))
				cblogger.Error("fail to create vm which does not support live migration")
				cblogger.Error(err1)
				return irs.VMInfo{}, err1
			}
		} else {
			callLogInfo.ErrorMSG = err1.Error()
			callogger.Error(call.String(callLogInfo))
			cblogger.Error("failed to create vm")
			cblogger.Error(err1)
			return irs.VMInfo{}, err1
		}
	}

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Info("VM creation request call completed.")
	cblogger.Debug(op)

	callogger.Info(call.String(callLogInfo))

	// check operation status, wait until operation is completed
	// This process is required because some operations have not error message but failed.
	timeoutDuration := 1 * time.Hour
	timeout := time.Now().Add(timeoutDuration)

	retryCount := 0
	maxRetries := 3

	for {
		if time.Now().After(timeout) {
			return irs.VMInfo{}, fmt.Errorf("Operation %s in project %s, zone %s timed out after %v", op.Name, projectID, zone, timeoutDuration)
		}

		result, err := vmHandler.Client.ZoneOperations.Get(projectID, zone, op.Name).Context(context.Background()).Do()
		if err != nil {
			retryCount++
			if retryCount < maxRetries {
				cblogger.Infof("Failed to get operation (retry %d/%d): %v. Retrying...", retryCount, maxRetries, err)
				continue
			} else {
				return irs.VMInfo{}, fmt.Errorf("Failed to get operation %s in project %s, zone %s after %d retries: %v", op.Name, projectID, zone, maxRetries, err)
			}
		} else {
			retryCount = 0
		}

		// result.Status Possible values: "DONE", "PENDING", "RUNNING"
		if result.Status == "DONE" {
			if result.Error != nil {
				var errorMessages []string
				for _, err := range result.Error.Errors {
					cblogger.Errorf("Operation error: %v", err.Message)
					errorMessages = append(errorMessages, err.Message)
				}
				combinedError := fmt.Errorf("Operation errors: %s", strings.Join(errorMessages, ", "))
				return irs.VMInfo{}, combinedError
			}
			break
		}

		time.Sleep(15 * time.Second)
	}



	// With SourceMachineImage, the boot disk is created from the machine image and
	// InitializeParams cannot carry labels, so set the VM labels on the boot disk after creation.
	if isMyImage {
		vm, errLabel := vmHandler.Client.Instances.Get(projectID, zone, vmName).Do()
		if errLabel == nil {
			errLabel = UpdateBootDiskLabels(vmHandler.Client, projectID, zone, vm, func(diskLabels map[string]string) bool {
				for k, v := range labels {
					diskLabels[k] = v
				}
				return true
			})
		}
		if errLabel != nil {
			cblogger.Errorf("[%s] failed to set labels on the boot disk: %v", vmName, errLabel)
		}
	}

	// GetVM works without WaitForRun too, but WaitForRun is kept until the policy is final
	vmStatus, _ := vmHandler.WaitForRun(irs.IID{NameId: vmName, SystemId: vmName})
	cblogger.Info("VM Status : ", vmStatus)

	cblogger.Debug("VM information retrieval call - GetVM()")
	// Query the VM info with GetVM even if the VM is not Running within 30 seconds
	vmInfo, errVmInfo := vmHandler.GetVM(irs.IID{NameId: vmName, SystemId: vmName})
	if errVmInfo != nil {
		cblogger.Errorf("[%s] VM was created but the information retrieval failed.", vmName)
		cblogger.Error(errVmInfo)

		return irs.VMInfo{}, errVmInfo
	}
	// Return the NameId of ImageIId as requested by the user
	vmInfo.ImageIId.NameId = vmReqInfo.ImageIID.NameId
	return vmInfo, nil
}

// SuspendVM stops the instance
func (vmHandler *GCPVMHandler) SuspendVM(vmID irs.IID) (irs.VMStatus, error) {
	projectID := vmHandler.Credential.ProjectID
	zone := vmHandler.Region.Zone

	// set zone if TargetZone is not empty
	if vmHandler.Region.TargetZone != "" {
		zone = vmHandler.Region.TargetZone
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmID.SystemId,
		CloudOSAPI:   "Stop()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	//inst, err := vmHandler.Client.Instances.Stop(projectID, zone, vmID.SystemId).Context(ctx).Do()
	inst, err := vmHandler.GCPInstanceStop(projectID, zone, vmID.SystemId)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(inst)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.VMStatus("Failed"), err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("instance stop status :", inst.Status)
	return irs.VMStatus("Suspending"), nil
}

// GCP Instance Stop
// GCPInstanceStop is shared by SuspendVM and RebootVM.
// Stop is async: a caller that needs to know when it finished must check the returned operation.
func (vmHandler *GCPVMHandler) GCPInstanceStop(projectID string, zoneID string, gpcInstanceID string) (*compute.Operation, error) {
	ctx := vmHandler.Ctx
	inst, err := vmHandler.Client.Instances.Stop(projectID, zoneID, gpcInstanceID).Context(ctx).Do()
	return inst, err
}

func (vmHandler *GCPVMHandler) ResumeVM(vmID irs.IID) (irs.VMStatus, error) {

	projectID := vmHandler.Credential.ProjectID
	zone := vmHandler.Region.Zone

	// set zone if TargetZone is not empty
	if vmHandler.Region.TargetZone != "" {
		zone = vmHandler.Region.TargetZone
	}

	ctx := vmHandler.Ctx

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmID.SystemId,
		CloudOSAPI:   "Start()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	inst, err := vmHandler.Client.Instances.Start(projectID, zone, vmID.SystemId).Context(ctx).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(inst)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.VMStatus("Failed"), err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("instance resume status :", inst.Status)
	return irs.VMStatus("Resuming"), nil
}

// reboot vm : using reset function
// Suspend/Resume/Reboot are async, so return immediately
func (vmHandler *GCPVMHandler) RebootVM(vmID irs.IID) (irs.VMStatus, error) {
	projectID := vmHandler.Credential.ProjectID
	zone := vmHandler.Region.Zone

	// set zone if TargetZone is not empty
	if vmHandler.Region.TargetZone != "" {
		zone = vmHandler.Region.TargetZone
	}

	ctx := vmHandler.Ctx

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmID.SystemId,
		CloudOSAPI:   "SuspendVM()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	status, err := vmHandler.GetVMStatus(vmID)
	if err != nil {
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return irs.VMStatus("Failed"), err
	}
	// Reset when running
	if status == "Running" {
		cblogger.Info("Since the VM is in a running state, reset is called.")
		operation, err := vmHandler.Client.Instances.Reset(projectID, zone, vmID.SystemId).Context(ctx).Do()

		if err != nil {
			cblogger.Error(err)
			cblogger.Info(operation)
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			return irs.VMStatus("Failed"), err
		}
	} else if status == "Suspended" {
		cblogger.Info("Since the VM is in a Suspended state, ResumeVM is called.")
		_, err := vmHandler.ResumeVM(vmID)
		if err != nil {
			return irs.VMStatus("Failed"), err
		}
	} else {
		// Any state other than running/suspended is abnormal
		return irs.VMStatus("Failed"), errors.New(string("The status of the VM is [" + status + "]."))
	}
	return irs.VMStatus("Rebooting"), nil
}

func (vmHandler *GCPVMHandler) TerminateVM(vmID irs.IID) (irs.VMStatus, error) {
	projectID := vmHandler.Credential.ProjectID
	zone := vmHandler.Region.Zone

	// set zone if TargetZone is not empty
	if vmHandler.Region.TargetZone != "" {
		zone = vmHandler.Region.TargetZone
	}

	ctx := vmHandler.Ctx

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmID.SystemId,
		CloudOSAPI:   "Delete()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	inst, err := vmHandler.Client.Instances.Delete(projectID, zone, vmID.SystemId).Context(ctx).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(inst)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.VMStatus("Failed"), err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("instance status :", inst.Status)

	return irs.VMStatus("Terminating"), nil
}

func (vmHandler *GCPVMHandler) ListVMStatus() ([]*irs.VMStatusInfo, error) {
	projectID := vmHandler.Credential.ProjectID
	regionID := vmHandler.Region.Region

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vmHandler.Region.Region,
		ResourceType: call.VM,
		ResourceName: "",
		CloudOSAPI:   "List()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	// Get all zones in the region
	regionZoneHandler := GCPRegionZoneHandler{
		Client:     vmHandler.Client,
		Credential: vmHandler.Credential,
		Region:     vmHandler.Region,
		Ctx:        vmHandler.Ctx,
	}

	regionZoneInfo, err := regionZoneHandler.GetRegionZone(regionID)
	if err != nil {
		cblogger.Error("failed to get ZoneInfo by region ", err)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return nil, err
	}

	// Initialize VM status list
	var vmStatusList []*irs.VMStatusInfo

	for _, zoneItem := range regionZoneInfo.ZoneList {
		cblogger.Infof("Fetching VM instances in zone: %s", zoneItem.Name)

		err := vmHandler.Client.Instances.List(projectID, zoneItem.Name).Pages(vmHandler.Ctx, func(serverList *compute.InstanceList) error {
			for _, s := range serverList.Items {
				if s.Name != "" {
					vmId := s.Name
					// Use the status in the list response: GetVMStatus looks only in the connection's
					// zone, so VMs in the other zones were reported as Failed.
					status, errStatus := vmHandler.instanceVMStatus(projectID, zoneItem.Name, s)
					if errStatus != nil {
						cblogger.Warnf("ListVMStatus: VM [%s]: %v", vmId, errStatus)
					}
					vmStatusInfo := irs.VMStatusInfo{
						IId: irs.IID{
							NameId:   vmId,
							SystemId: vmId,
						},
						VmStatus: status,
					}
					vmStatusList = append(vmStatusList, &vmStatusInfo)
				}
			}
			return nil
		})
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			cblogger.Error(err)
			// fail instead of returning a list without the VMs of this zone
			return nil, fmt.Errorf("failed to list the VMs in zone %s: %w", zoneItem.Name, err)
		}
		callogger.Info(call.String(callLogInfo))
	}

	return vmStatusList, nil
}

func ConvertVMStatusString(vmStatus string) (irs.VMStatus, error) {
	var resultStatus string
	cblogger.Infof("vmStatus : [%s]", vmStatus)

	if strings.EqualFold(vmStatus, "PROVISIONING") {
		resultStatus = "Creating"
	} else if strings.EqualFold(vmStatus, "RUNNING") {
		resultStatus = "Running"
	} else if strings.EqualFold(vmStatus, "PENDING") {
		// Flex Start: waiting for capacity before provisioning
		resultStatus = "Creating"
	} else if strings.EqualFold(vmStatus, "STOPPING") || strings.EqualFold(vmStatus, "PENDING_STOP") || strings.EqualFold(vmStatus, "SUSPENDING") {
		resultStatus = "Suspending"
	} else if strings.EqualFold(vmStatus, "DEPROVISIONING") {
		// tear-down after the instance halts, both on stop and on delete;
		// GetVMStatus reports Terminating when a delete operation is running
		resultStatus = "Suspending"
	} else if strings.EqualFold(vmStatus, "TERMINATED") || strings.EqualFold(vmStatus, "STOPPED") || strings.EqualFold(vmStatus, "SUSPENDED") {
		resultStatus = "Suspended"
	} else if strings.EqualFold(vmStatus, "STAGING") {
		resultStatus = "Resuming"
	} else {
		cblogger.Errorf("Couldn't find mapping information matching vmStatus [%s].", vmStatus)
		return irs.VMStatus("Failed"), errors.New("Couldn't find CB VM status information matching vmStatus " + vmStatus)
	}
	cblogger.Infof("Replace VMStatus : [%s] ==> [%s]", vmStatus, resultStatus)
	return irs.VMStatus(resultStatus), nil
}

func (vmHandler *GCPVMHandler) GetVMStatus(vmID irs.IID) (irs.VMStatus, error) { // GCP instance IDs are uint64, so the Name is used as the ID
	projectID := vmHandler.Credential.ProjectID
	zone := vmHandler.Region.Zone

	// set zone if TargetZone is not empty
	if vmHandler.Region.TargetZone != "" {
		zone = vmHandler.Region.TargetZone
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmID.SystemId,
		CloudOSAPI:   "GetVMStatus()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	instanceView, err := vmHandler.Client.Instances.Get(projectID, zone, vmID.SystemId).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		// Filtered because Spider Server could check the status of the VM even if it is not created.
		// It will print out many error messages in the log.
		if !strings.Contains(err.Error(), "not found") {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))
		}
		if !strings.Contains(err.Error(), "not found") {
			cblogger.Error(err)
		}
		return irs.VMStatus("Failed"), err
	}
	callogger.Info(call.String(callLogInfo))

	return vmHandler.instanceVMStatus(projectID, zone, instanceView)
}

// instanceVMStatus converts the status of an instance in the given zone.
// GCP reports an instance being deleted as STOPPING, DEPROVISIONING and then TERMINATED (= stopped),
// exactly like a stop. Only in those states, check for a running delete operation to report Terminating.
func (vmHandler *GCPVMHandler) instanceVMStatus(projectID string, zone string, instance *compute.Instance) (irs.VMStatus, error) {
	vmStatus, errStatus := ConvertVMStatusString(instance.Status)
	if errStatus == nil && (strings.EqualFold(instance.Status, "STOPPING") || strings.EqualFold(instance.Status, "DEPROVISIONING") ||
		strings.EqualFold(instance.Status, "TERMINATED")) {
		if vmHandler.isBeingDeleted(projectID, zone, instance.Id) {
			vmStatus = irs.Terminating
		}
	}
	return vmStatus, errStatus
}

// isBeingDeleted reports whether a delete operation on the instance is still in progress.
// A lookup failure is treated as "not being deleted" (the plain status is reported then).
func (vmHandler *GCPVMHandler) isBeingDeleted(projectID string, zone string, instanceId uint64) bool {
	filter := fmt.Sprintf(`(targetId = %d) (operationType = "delete") (status != "DONE")`, instanceId)
	ops, err := vmHandler.Client.ZoneOperations.List(projectID, zone).Filter(filter).Context(vmHandler.Ctx).Do()
	if err != nil {
		cblogger.Infof("Failed to check the delete operation of the instance [%d] : [%v]", instanceId, err)
		return false
	}
	return len(ops.Items) > 0
}

func (vmHandler *GCPVMHandler) ListVM() ([]*irs.VMInfo, error) {
	projectID := vmHandler.Credential.ProjectID
	regionID := vmHandler.Region.Region
	cblogger.Info("VMLIST region info:", regionID)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vmHandler.Region.Region,
		ResourceType: call.VM,
		ResourceName: "",
		CloudOSAPI:   "List()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	// Get all zones in the region
	regionZoneHandler := GCPRegionZoneHandler{
		Client:     vmHandler.Client,
		Credential: vmHandler.Credential,
		Region:     vmHandler.Region,
		Ctx:        vmHandler.Ctx,
	}

	regionZoneInfo, err := regionZoneHandler.GetRegionZone(regionID)
	if err != nil {
		cblogger.Error("failed to get ZoneInfo by region:", err)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return nil, err
	}

	var vmList []*irs.VMInfo

	for _, zoneItem := range regionZoneInfo.ZoneList {
		cblogger.Infof("Fetching VM instances in zone: %s", zoneItem.Name)

		err := vmHandler.Client.Instances.List(projectID, zoneItem.Name).Pages(vmHandler.Ctx, func(serverList *compute.InstanceList) error {
			for _, server := range serverList.Items {
				vmInfo := vmHandler.mappingServerInfo(server)
				vmList = append(vmList, &vmInfo)
			}
			return nil
		})
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
		if err != nil {
			cblogger.Errorf("Error fetching VM instances in zone %s: %v", zoneItem.Name, err)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Info(call.String(callLogInfo))
			// fail instead of returning a list without the VMs of this zone
			return nil, fmt.Errorf("failed to list the VMs in zone %s: %w", zoneItem.Name, err)
		}

		callogger.Info(call.String(callLogInfo))
	}

	if len(vmList) == 0 {
		cblogger.Infof("No VMs found in any zone of the region %s.", regionID)
	}

	return vmList, nil
}

func (vmHandler *GCPVMHandler) GetVM(vmID irs.IID) (irs.VMInfo, error) {
	projectID := vmHandler.Credential.ProjectID
	zone := vmHandler.Region.Zone

	// set zone if TargetZone is not empty
	if vmHandler.Region.TargetZone != "" {
		zone = vmHandler.Region.TargetZone
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmID.SystemId,
		CloudOSAPI:   "GetVM()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	vm, err := vmHandler.Client.Instances.Get(projectID, zone, vmID.SystemId).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		// Filtered because Spider Server could check the status of the VM even if it is not created.
		// It will print out many error messages in the log.
		if !strings.Contains(err.Error(), "not found") {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))
		}
		if !strings.Contains(err.Error(), "not found") {
			cblogger.Error(err)
		}
		return irs.VMInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Debug(vm)

	vmInfo := vmHandler.mappingServerInfo(vm)
	return vmInfo, nil
}

// GetVmById finds a VM by ID alone. Instance lookup in GCP needs project and zone,
// so it lists all instances and filters by id (the id is unique within a project).
func (vmHandler *GCPVMHandler) GetVmById(vmID irs.IID) (irs.VMInfo, error) {
	projectID := vmHandler.Credential.ProjectID

	vmInfo := irs.VMInfo{}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vmHandler.Region.Zone,
		ResourceType: call.VM,
		ResourceName: vmID.SystemId,
		CloudOSAPI:   "GetVM()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	instanceListByzone, err := vmHandler.Client.Instances.AggregatedList(projectID).Filter("name=" + vmID.SystemId).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return irs.VMInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))
	foundVm := false
	for _, item := range instanceListByzone.Items {
		if foundVm {
			break // Found, stop iterating
		}
		if item.Instances != nil {
			for _, instance := range item.Instances {
				if strings.EqualFold(vmID.SystemId, instance.Name) {
					cblogger.Debug(instance)

					vmInfo = vmHandler.mappingServerInfo(instance)
					foundVm = true
					break
				}
			}
		}
	}

	return vmInfo, nil
}

func (vmHandler *GCPVMHandler) mappingServerInfo(server *compute.Instance) irs.VMInfo {
	cblogger.Debug("================Mapping=====================================")
	cblogger.Debug("server: ", server)

	// A listed instance normally has a NIC and a boot disk, but do not index them blindly:
	// a panic here would fail the whole VM list.
	primaryNIC := &compute.NetworkInterface{}
	if len(server.NetworkInterfaces) > 0 && server.NetworkInterfaces[0] != nil {
		primaryNIC = server.NetworkInterfaces[0]
	}
	var bootDisk *compute.AttachedDisk
	if len(server.Disks) > 0 && server.Disks[0] != nil {
		bootDisk = server.Disks[0]
	}

	//var gcpHanler *GCPVMHandler
	vpcArr := strings.Split(primaryNIC.Network, "/")
	subnetArr := strings.Split(primaryNIC.Subnetwork, "/")
	vpcName := vpcArr[len(vpcArr)-1]
	subnetName := subnetArr[len(subnetArr)-1]
	// The root disk type is not returned by instances.get, so call getDiskInfo
	// The boot disk can be gone while the VM is being deleted (autoDelete): leave the root disk fields
	// empty and keep mapping the VM, instead of returning an empty VMInfo with a nil error.
	diskType := ""
	rootDiskSize := ""
	var diskInfo *compute.Disk
	err := errors.New("the VM has no boot disk")
	if bootDisk != nil {
		diskInfo, err = vmHandler.getDiskInfo(bootDisk.Source)
	}
	var rootDiskErr error
	if err != nil {
		cblogger.Infof("Failed to get the boot disk of the VM [%s], so the root disk info is left empty : [%v]", server.Name, err)
		diskInfo = nil
		if !isGCPNotFoundError(err) {
			// A boot disk that is gone (404) is expected while the VM is being deleted: not a lookup failure.
			rootDiskErr = err
		}
	} else {
		diskTypeArr := strings.Split(diskInfo.Type, "/")
		diskType = diskTypeArr[len(diskTypeArr)-1]
		rootDiskSize = strconv.FormatInt(diskInfo.SizeGb, 10)
	}

	type IIDBox struct {
		Items []irs.IID
	}

	var iIdBox IIDBox
	var tagItems []string
	if server.Tags != nil {
		tagItems = server.Tags.Items
	}
	for _, item := range tagItems {
		iId := irs.IID{
			NameId:   item,
			SystemId: item,
		}
		iIdBox.Items = append(iIdBox.Items, iId)
	}

	var attachedDisk IIDBox
	for idx, disk := range server.Disks {
		// Index 0 is the root disk
		if idx > 0 {
			diskArr := strings.Split(disk.Source, "/")
			diskName := diskArr[len(diskArr)-1]
			diskIID := irs.IID{
				NameId:   diskName,
				SystemId: diskName,
			}
			attachedDisk.Items = append(attachedDisk.Items, diskIID)
		}
	}

	var gcpPublicIP string
	if len(server.NetworkInterfaces) > 0 && len(server.NetworkInterfaces[0].AccessConfigs) > 0 {
		gcpPublicIP = server.NetworkInterfaces[0].AccessConfigs[0].NatIP
	}

	vmInfo := irs.VMInfo{
		IId: irs.IID{
			NameId: server.Name,
			//SystemId: strconv.FormatUint(server.Id, 10),
			SystemId: server.Name,
		},
		//VMSpecName: server.MachineType,

		Region: irs.RegionInfo{
			Region: vmHandler.Region.Region,
			//Zone:   vmHandler.Region.Zone,
			Zone: extractZoneName(server.Zone),
		},
		VMUserId:          "cb-user",
		NICs:             gcpBuildVMNICInfos(server.NetworkInterfaces),
		NetworkInterface: (func() string { if len(server.NetworkInterfaces) > 0 { return server.NetworkInterfaces[0].Name }; return "" })(),
		SecurityGroupIIds: iIdBox.Items,
		KeyPairIId: irs.IID{
			NameId:   server.Labels["keypair"],
			SystemId: server.Labels["keypair"],
		},
		ImageIId:  getImageIID(server, diskInfo),
		PublicIP:  gcpPublicIP,
		PrivateIP: primaryNIC.NetworkIP,
		VpcIID: irs.IID{
			NameId:   vpcName,
			SystemId: vpcName,
		},
		SubnetIID: irs.IID{
			NameId:   subnetName,
			SystemId: subnetName,
		},
		RootDiskType:    diskType,
		RootDiskSizeGiB: rootDiskSize,
		RootDeviceName: (func() string {
			if bootDisk != nil {
				return bootDisk.DeviceName
			}
			return ""
		})(),
		DataDiskIIDs:   attachedDisk.Items,
	}

	// Populate flat PrivateIPs / PublicIPs across all NICs
	for _, ni := range server.NetworkInterfaces {
		if ni.NetworkIP != "" {
			vmInfo.PrivateIPs = append(vmInfo.PrivateIPs, ni.NetworkIP)
		}
		for _, ac := range ni.AccessConfigs {
			if ac.NatIP != "" {
				vmInfo.PublicIPs = append(vmInfo.PublicIPs, ac.NatIP)
			}
		}
	}

	vmInfo.ImageType = vmHandler.getImageType(server.SourceMachineImage)

	arrVmSpec := strings.Split(server.MachineType, "/")
	cblogger.Debug(arrVmSpec)
	if len(arrVmSpec) > 1 {
		cblogger.Debug(arrVmSpec[len(arrVmSpec)-1])
		vmInfo.VMSpecName = arrVmSpec[len(arrVmSpec)-1]
	}

	var guestOSFeatures []*compute.GuestOsFeature
	if bootDisk != nil {
		guestOSFeatures = bootDisk.GuestOsFeatures
	}
	vmInfo.Platform = irs.LINUX_UNIX

	for _, feature := range guestOSFeatures {
		osType := feature.Type
		if osType == "WINDOWS" {
			vmInfo.Platform = irs.WINDOWS
			break
		}
	}

	//2020-05-13T00:15:37.183-07:00
	if len(server.CreationTimestamp) > 5 {
		cblogger.Infof("Server uptime processing: [%s]", server.CreationTimestamp)
		t, err := time.Parse(time.RFC3339, server.CreationTimestamp)
		if err != nil {
			cblogger.Error(err)
		} else {
			cblogger.Infof("======> [%v]", t)
			vmInfo.StartTime = t
		}
	}

	tags := make([]irs.KeyValue, 0)
	if server.Labels != nil {
		for k, v := range server.Labels {
			tags = append(tags, irs.KeyValue{Key: k, Value: v})
		}
	}
	vmInfo.TagList = tags

	vmInfo.KeyValueList = irs.StructToKeyValueList(server)
	if rootDiskErr != nil {
		vmInfo.KeyValueList = append(vmInfo.KeyValueList, irs.KeyValue{Key: vmLookupErrorKey, Value: "failed to get the boot disk: " + rootDiskErr.Error()})
	}
	return vmInfo
}

// vmLookupErrorKey is the KeyValueList key set on a VM when a per-VM lookup (e.g. the boot
// disk) failed and the related fields are left empty. Its value is the error message.
const vmLookupErrorKey = "LookupError"

// gcpBuildVMNICInfos builds a []VMNICInfo from GCP NetworkInterfaces, including DeviceIndex,
// PrivateIPs, PublicIPs (from AccessConfigs), and SubnetIID.
func gcpBuildVMNICInfos(networkInterfaces []*compute.NetworkInterface) []irs.VMNICInfo {
	var nics []irs.VMNICInfo
	for idx, ni := range networkInterfaces {
		nicInfo := irs.VMNICInfo{
			IId:         irs.IID{NameId: ni.Name, SystemId: ni.Name},
			DeviceIndex: idx,
			PrivateIPs:  []string{ni.NetworkIP},
			// GCP does not expose hardware MAC addresses via the Instances API.
			MACAddress: "",
		}
		// Subnet IID from ni.Subnetwork URL
		if ni.Subnetwork != "" {
			subnetParts := strings.Split(ni.Subnetwork, "/")
			subnetName := subnetParts[len(subnetParts)-1]
			nicInfo.SubnetIID = irs.IID{NameId: subnetName, SystemId: subnetName}
		}
		// Public IPs from AccessConfigs (one-to-one NAT)
		for _, ac := range ni.AccessConfigs {
			if ac.NatIP != "" {
				nicInfo.PublicIPs = append(nicInfo.PublicIPs, ac.NatIP)
			}
		}
		nics = append(nics, nicInfo)
	}
	return nics
}

func extractZoneName(zoneURL string) string {
	// zoneURL : https://www.googleapis.com/compute/v1/projects/sonic-arcadia-286903/zones/us-central1-a
	parts := strings.Split(zoneURL, "/")
	return parts[len(parts)-1]
}

func (vmHandler *GCPVMHandler) getImageType(sourceMachineImage string) irs.ImageType {
	var imageType irs.ImageType

	if sourceMachineImage != "" {
		imageType = irs.MyImage
	} else {
		imageType = irs.PublicImage
	}

	return imageType
}

// getImageIID returns the image IID; moving from image URLs to image names (in progress)
func getImageIID(server *compute.Instance, bootDisk *compute.Disk) irs.IID {
	if server.SourceMachineImage != "" {
		return irs.IID{NameId: server.SourceMachineImage, SystemId: server.SourceMachineImage}
	}
	if bootDisk == nil {
		return irs.IID{}
	}
	return irs.IID{NameId: bootDisk.SourceImage, SystemId: bootDisk.SourceImage}
}

func (vmHandler *GCPVMHandler) getDiskInfo(diskname string) (*compute.Disk, error) {
	dArr := strings.Split(diskname, "/")
	var result string
	if dArr != nil {
		result = dArr[len(dArr)-1]
	}
	cblogger.Infof("result : [%s]", result)

	// The disk is in the VM's zone, which can differ from the connection's zone:
	// take the zone from the disk URL (.../zones/<zone>/disks/<name>).
	region := vmHandler.Region
	for i := 0; i+1 < len(dArr); i++ {
		if dArr[i] == "zones" && dArr[i+1] != "" {
			region.TargetZone = dArr[i+1]
			break
		}
	}
	info, err := GetDiskInfo(vmHandler.Client, vmHandler.Credential, region, result)

	cblogger.Infof("********************************** Disk Information ****************")
	cblogger.Debug(info)

	if err != nil {
		cblogger.Error(err)
		return &compute.Disk{}, err
	}

	return info, nil
}

// WaitForRun waits until the VM is running (up to 10 minutes)
func (vmHandler *GCPVMHandler) WaitForRun(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("======> Waiting for the VM to be running to verify the final information of the created VM.")

	waitStatus := "Running"

	curRetryCnt := 0
	maxRetryCnt := 40 // 15sec * 40 = 600sec = 10min
	for {
		curStatus, errStatus := vmHandler.GetVMStatus(vmIID)
		if errStatus != nil {
			cblogger.Info(errStatus.Error())
		}

		cblogger.Info("===>VM Status : ", curStatus)
		if curStatus == irs.VMStatus(waitStatus) {
			cblogger.Infof("===> Stopping the wait because the VM status is [%s].", curStatus)
			break
		}

		curRetryCnt++
		cblogger.Debugf("The VM status is not [%s], so waiting for 1 second before querying.", waitStatus)
		time.Sleep(time.Second * 15)
		if curRetryCnt > maxRetryCnt {
			cblogger.Errorf("Forcibly stopping after waiting for a long time (%d seconds) as the VM's Status value hasn't changed to [%s].", maxRetryCnt, waitStatus)
			return irs.VMStatus("Failed"), errors.New("Stopped waiting after waiting for a long time, but the status of the created VM did not change to [" + waitStatus + "].")
		}
	}

	return irs.VMStatus(waitStatus), nil
}

func (vmHandler *GCPVMHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.Region, call.VM, string(call.VM), "ListIID()")
	start := call.Start()

	projectID := vmHandler.Credential.ProjectID
	regionID := vmHandler.Region.Region

	// Get all zones in the region
	regionZoneHandler := GCPRegionZoneHandler{
		Client:     vmHandler.Client,
		Credential: vmHandler.Credential,
		Region:     vmHandler.Region,
		Ctx:        vmHandler.Ctx,
	}

	regionZoneInfo, err := regionZoneHandler.GetRegionZone(regionID)
	if err != nil {
		LoggingError(hiscallInfo, err)
		cblogger.Error("failed to get ZoneInfo by region:", err)
		return nil, err
	}

	var iidList []*irs.IID

	for _, zoneItem := range regionZoneInfo.ZoneList {
		cblogger.Infof("Fetching VM instances in zone: %s", zoneItem.Name)

		err := vmHandler.Client.Instances.List(projectID, zoneItem.Name).Pages(vmHandler.Ctx, func(serverList *compute.InstanceList) error {
			for _, server := range serverList.Items {
				iid := irs.IID{
					NameId:   server.Name,
					SystemId: server.Name,
				}
				iidList = append(iidList, &iid)
			}
			return nil
		})
		hiscallInfo.ElapsedTime = call.Elapsed(start)

		if err != nil {
			cblogger.Errorf("Error fetching VM instances in zone %s: %v", zoneItem.Name, err)
			LoggingError(hiscallInfo, err)
			// fail instead of returning a list without the VMs of this zone
			return nil, fmt.Errorf("failed to list the VMs in zone %s: %w", zoneItem.Name, err)
		}

		calllogger.Info(call.String(hiscallInfo))
	}

	if len(iidList) == 0 {
		cblogger.Infof("No VM instances found in any zone of the region %s.", regionID)
	}

	return iidList, nil
}

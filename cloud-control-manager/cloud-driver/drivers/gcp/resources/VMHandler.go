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
	// GCP 는 reqinfo에 ProjectID를 받아야 함.
	//ctx := vmHandler.Ctx
	vmName := vmReqInfo.IId.NameId
	projectID := vmHandler.Credential.ProjectID
	prefix := "https://www.googleapis.com/compute/v1/projects/" + projectID

	region := vmHandler.Region.Region
	zone := vmHandler.Region.Zone

	if vmHandler.Region.TargetZone != "" {
		zone = vmHandler.Region.TargetZone
	}

	// email을 어디다가 넣지? 이것또한 문제넹
	clientEmail := vmHandler.Credential.ClientEmail

	//imageURL := "projects/ubuntu-os-cloud/global/images/ubuntu-minimal-1804-bionic-v20191024"
	imageURL := vmReqInfo.ImageIID.SystemId
	isMyImage := false
	isWindows := false

	// public Image vs myImage
	if vmReqInfo.ImageType == irs.MyImage {
		isMyImage = true
		imageURL = "global/machineImages/" + imageURL // MyImage는 ImageURL 형태가 아니라 ID를 사용하므로 앞에 URL 형태를 붙여줌
	}
	isWindows = vmReqInfo.WindowsType // resolved by the common-runtime (no image lookup here)

	var pubKey string
	cblogger.Info("isMyImage = ", isMyImage)
	cblogger.Info("isWindows = ", isWindows)

	/* // 2020-05-15 Name 기반 로직을 임의로 막아 놓음 - 다음 버전에 적용 예정. 현재는 URL 방식
	//이미지 URL처리
	cblogger.Infof("[%s] Image Name에 해당하는 Image Url 정보를 조회합니다.", vmReqInfo.ImageIID.SystemId)
	imageHandler := GCPImageHandler{Credential: vmHandler.Credential, Region: vmHandler.Region, Client: vmHandler.Client}
	imageInfo, errImage := imageHandler.FindImageInfo(vmReqInfo.ImageIID.SystemId)
	if errImage != nil {
		return irs.VMInfo{}, nil
	}
	cblogger.Infof("ImageName: [%s] ---> ImageUrl : [%s]", vmReqInfo.ImageIID.SystemId, imageInfo.ImageUrl)
	imageURL = imageInfo.ImageUrl
	*/

	//PublicIP처리
	// var publicIPAddress string
	// cblogger.Info("PublicIp 처리 시작")
	// publicIpHandler := GCPPublicIPHandler{
	// 	vmHandler.Region, vmHandler.Ctx, vmHandler.Client, vmHandler.Credential}

	//PublicIp를 전달 받았으면 전달 받은 Ip를 할당
	// if vmReqInfo.PublicIPId != "" {
	// 	cblogger.Info("PublicIp 정보 조회 시작")
	// 	publicIPInfo, err := publicIpHandler.GetPublicIP(vmReqInfo.PublicIPId)
	// 	if err != nil {
	// 		cblogger.Error(err)
	// 		return irs.VMInfo{}, err
	// 	}
	// 	cblogger.Info("PublicIp 조회됨")
	// 	cblogger.Info(publicIPInfo)
	// 	publicIPAddress = publicIPInfo.PublicIP
	// } else { //PublicIp가 없으면 직접 생성
	// 	cblogger.Info("PublicIp 생성 시작")
	// 	// PublicIPHandler  불러서 처리 해야 함.
	// 	publicIpName := vmReqInfo.VMName
	// 	publicIpReqInfo := irs.PublicIPReqInfo{Name: publicIpName}
	// 	publicIPInfo, err := publicIpHandler.CreatePublicIP(publicIpReqInfo)

	// 	if err != nil {
	// 		cblogger.Error(err)
	// 		return irs.VMInfo{}, err
	// 	}
	// 	cblogger.Info("PublicIp 생성됨")
	// 	cblogger.Info(publicIPInfo)
	// 	publicIPAddress = publicIPInfo.PublicIP
	// }

	/*
		type GCPImageHandler struct {
			Region     idrv.RegionInfo
			Ctx        context.Context
			Client     *compute.Service
			Credential idrv.CredentialInfo
		}
	*/

	// keyPair 정보는 window가 아닐 때만 Set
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

		//pubKey := "cb-user:" + keypairInfo.PublicKey
		pubKey = "cb-user:" + strings.TrimSpace(publicKey) + " " + "cb-user"
		cblogger.Debug("keypairInfo Information")
		cblogger.Debug(keypairInfo)

	}

	// Security Group Tags
	var securityTags []string
	for _, item := range vmReqInfo.SecurityGroupIIDs {
		//securityTags = append(securityTags, item.NameId)
		securityTags = append(securityTags, item.SystemId)
	}
	cblogger.Info("Security Tags Information : ", securityTags)
	//networkURL := prefix + "/global/networks/" + vmReqInfo.VpcIID.NameId
	networkURL := prefix + "/global/networks/" + vmReqInfo.VpcIID.SystemId
	//subnetWorkURL := prefix + "/regions/" + region + "/subnetworks/" + vmReqInfo.SubnetIID.NameId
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
				// InitializeParams: &compute.AttachedDiskInitializeParams{
				// 	//DiskName:    vmName, //disk name 도 매번 바뀌어야 하는 값, 루트 디스크 이름은 특별히 지정하지 않는 경우 vm이름으로 생성됨
				// 	SourceImage: imageURL,
				// },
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

	//Windows OS인 경우 administrator 계정 비번 설정 및 계정 활성화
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

	// imageType이 MyImage인 경우 SourceMachineImage Setting
	if isMyImage {
		instance.SourceMachineImage = imageURL
	} else {
		// GCP does not propagate instance labels to disks, so set them on the boot disk explicitly.
		instance.Disks[0].InitializeParams = &compute.AttachedDiskInitializeParams{
			SourceImage: imageURL,
			Labels:      labels,
		}

		//이슈 #348에 의해 RootDisk 및 사이즈 변경 기능 지원
		//=============================
		// Root Disk Type 변경
		//=============================

		//var validDiskSize = ""
		if vmReqInfo.RootDiskType == "" || strings.EqualFold(vmReqInfo.RootDiskType, "default") {
			//디스크 정보가 없으면 건드리지 않음.
		} else {
			//https://cloud.google.com/compute/docs/disks#disk-types
			instance.Disks[0].InitializeParams.DiskType = prefix + "/zones/" + zone + "/diskTypes/" + vmReqInfo.RootDiskType
		}

		//=============================
		// Root Disk Size 변경
		//=============================
		// if vmReqInfo.RootDiskSize == "" {
		// 	//디스크 정보가 없으면 건드리지 않음.
		// }

		//=============================
		// Root Disk Size 변경
		//=============================
		if vmReqInfo.RootDiskSize == "" || strings.EqualFold(vmReqInfo.RootDiskSize, "default") {
			//instance.Disks[0].InitializeParams.DiskSizeGb = diskSize.minSize
		} else {

			iDiskSize, err := strconv.ParseInt(vmReqInfo.RootDiskSize, 10, 64)
			if err != nil {
				cblogger.Error(err)
				return irs.VMInfo{}, err
			}

			var diskType = ""

			if vmReqInfo.RootDiskType == "" || strings.EqualFold(vmReqInfo.RootDiskType, "default") {
				// cloudOSMetaInfo, err := cim.GetCloudOSMetaInfo("GCP") // cloudos_meta 에 DiskType, min, max 값 정의 되어있음.
				// if err != nil {
				// 	cblogger.Error(err)
				// 	return irs.VMInfo{}, err
				// }
				// diskType = cloudOSMetaInfo.RootDiskType[0]
			} else {
				diskType = vmReqInfo.RootDiskType
				cblogger.Infof("Root disk type %s / size %dGB; validation is delegated to GCP.", diskType, iDiskSize)
			}

			//imageSize = imageResp.DiskSizeGb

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

	/*
		js, err := op.MarshalJSON()
		if err != nil {
			cblogger.Info("VM 생성 실패")
			cblogger.Error(err)
			return irs.VMInfo{}, err
		}
		cblogger.Info("Insert vm to marshal Json : ", string(js))
		cblogger.Infof("Got compute.Operation, err: %#v, %v", op, err)
	*/

	// 이게 시작하는  api Start 내부 매개변수로 projectID, zone, InstanceID
	//vm, err := vmHandler.Client.Instances.Start(project string, zone string, instance string)

	//time.Sleep(time.Second * 10)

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

	//2021-05-11 WaitForRun을 호출하지 않아도 GetVM() 호출 시 에러가 발생하지 않는 것은 확인했음. (우선은 정책이 최종 확정이 아니라서 WaitForRun을 사용하도록 원복함.)
	vmStatus, _ := vmHandler.WaitForRun(irs.IID{NameId: vmName, SystemId: vmName})
	cblogger.Info("VM Status : ", vmStatus)

	cblogger.Debug("VM information retrieval call - GetVM()")
	//만약 30초 이내에 VM이 Running 상태가 되지 않더라도 GetVM으로 VM의 정보 조회를 요청해 봄.
	vmInfo, errVmInfo := vmHandler.GetVM(irs.IID{NameId: vmName, SystemId: vmName})
	if errVmInfo != nil {
		cblogger.Errorf("[%s] VM was created but the information retrieval failed.", vmName)
		cblogger.Error(errVmInfo)

		return irs.VMInfo{}, errVmInfo
	}
	//ImageIId의 NameId는 사용자가 요청한 값으로 리턴
	vmInfo.ImageIId.NameId = vmReqInfo.ImageIID.NameId
	return vmInfo, nil

	/* 2020-05-13 Start & Get 요청 시의 리턴 정보 통일을 위해 기존 로직 임시 제거
	vm, err2 := vmHandler.Client.Instances.Get(projectID, zone, vmName).Context(ctx).Do()
	if err2 != nil {
		cblogger.Error(err2)
		return irs.VMInfo{}, err2
	}
	//vmInfo := vmHandler.mappingServerInfo(vm)
	var securityTag []irs.IID
	for _, item := range vm.Tags.Items {
		iId := irs.IID{
			NameId:   item,
			SystemId: item,
		}
		securityTag = append(securityTag, iId)
	}
	//var vpcHandler *GCPVPCHandler
	vmInfo := irs.VMInfo{
		IId: irs.IID{
			NameId: vm.Name,
			//SystemId: strconv.FormatUint(vm.Id, 10),
			SystemId: vm.Name,
		},
		Region: irs.RegionInfo{
			Region: vmHandler.Region.Region,
			Zone:   vmHandler.Region.Zone,
		},
		VMUserId:          "cb-user",
		NICs: func() []irs.VMNICInfo { var nics []irs.VMNICInfo; for _, ni := range vm.NetworkInterfaces { nics = append(nics, irs.VMNICInfo{IId: irs.IID{NameId: ni.Name, SystemId: ni.Name}}) }; return nics }(),
		SecurityGroupIIds: securityTag,
		VMSpecName:        vm.MachineType,
		KeyPairIId: irs.IID{
			NameId:   vm.Labels["keypair"],
			SystemId: vm.Labels["keypair"],
		},
		ImageIId:  vmHandler.getImageInfo(vm.Disks[0].Source),
		PublicIP:  (func() string { if len(vm.NICs) > 0 { return vm.NICs[0].SystemId }; return "" })()s[0].AccessConfigs[0].NatIP,
		PrivateIP: (func() string { if len(vm.NICs) > 0 { return vm.NICs[0].SystemId }; return "" })()s[0].NetworkIP,
		VpcIID:    vmReqInfo.VpcIID,
		SubnetIID: vmReqInfo.SubnetIID,
		KeyValueList: []irs.KeyValue{
			{"SubNetwork", (func() string { if len(vm.NICs) > 0 { return vm.NICs[0].SystemId }; return "" })()s[0].Subnetwork},
			{"AccessConfigName", (func() string { if len(vm.NICs) > 0 { return vm.NICs[0].SystemId }; return "" })()s[0].AccessConfigs[0].Name},
			{"NetworkTier", (func() string { if len(vm.NICs) > 0 { return vm.NICs[0].SystemId }; return "" })()s[0].AccessConfigs[0].NetworkTier},
			{"DiskDeviceName", vm.Disks[0].DeviceName},
			{"DiskName", vm.Disks[0].Source},
		},
	}
	return vmInfo, nil
	*/
}

// stop이라고 보면 될듯
func (vmHandler *GCPVMHandler) SuspendVM(vmID irs.IID) (irs.VMStatus, error) {
	projectID := vmHandler.Credential.ProjectID
	zone := vmHandler.Region.Zone
	//ctx := vmHandler.Ctx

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
// Spider 의 suspendVM와 reboot에서 공통으로 사용하기 위해 별도로 뺌
// suspend/resume/reboot는 async 인데 다른 function에서 사용하려면 해당 operation이 종료됐는지 체크 필요
// 호출하는 function에 operaion을 전달하여 종료여부 판단이 필요하면 사용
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
// Suspend/Resume/Reboot 는 async 이므로 바로 return
func (vmHandler *GCPVMHandler) RebootVM(vmID irs.IID) (irs.VMStatus, error) {
	projectID := vmHandler.Credential.ProjectID
	//region := vmHandler.Region.Region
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
	// running 상태일 때는 reset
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
		// running/suspended 이외에는 비정상
		return irs.VMStatus("Failed"), errors.New(string("The status of the VM is [" + status + "]."))
	}
	//cblogger.Info(vmID)
	//cblogger.Info(status)

	//operationType := 3 // operationZone := 3
	//err = WaitOperationComplete(vmHandler.Client, projectID, region, zone, operation.Name, operationType)

	//callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	//if err != nil {
	//	callLogInfo.ErrorMSG = err.Error()
	//	callogger.Info(call.String(callLogInfo))
	//	return irs.VMStatus("Failed"), err // stop 자체는 에러가 없으므로 wait 오류는 기록만.
	//}
	//callogger.Info(call.String(callLogInfo))

	return irs.VMStatus("Rebooting"), nil
}

// reboot : suspend -> resome
//func (vmHandler *GCPVMHandler) RebootVM(vmID irs.IID) (irs.VMStatus, error) {
//	projectID := vmHandler.Credential.ProjectID
//	region := vmHandler.Region.Region
//	zone := vmHandler.Region.Zone
//
//	// logger for HisCall
//	callogger := call.GetLogger("HISCALL")
//	callLogInfo := call.CLOUDLOGSCHEMA{
//		CloudOS:      call.GCP,
//		RegionZone:   vmHandler.Region.Zone,
//		ResourceType: call.VM,
//		ResourceName: vmID.SystemId,
//		CloudOSAPI:   "SuspendVM()",
//		ElapsedTime:  "",
//		ErrorMSG:     "",
//	}
//	callLogStart := call.Start()
//	//_, err := vmHandler.SuspendVM(vmID)
//	operation, err := vmHandler.GCPInstanceStop(projectID, zone, vmID.SystemId)
//
//	if err != nil {
//		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
//		callLogInfo.ErrorMSG = err.Error()
//		callogger.Info(call.String(callLogInfo))
//		return irs.VMStatus("Failed"), err
//	}
//
//	operationZone := 3
//	err = WaitOperationComplete(vmHandler.Client, projectID, region, zone, operation.Name, operationZone)
//
//	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
//	if err != nil {
//		callLogInfo.ErrorMSG = err.Error()
//		callogger.Info(call.String(callLogInfo))
//		//return irs.VMStatus("Failed"), err	// stop 자체는 에러가 없으므로 wait 오류는 기록만.
//	}
//	callogger.Info(call.String(callLogInfo))
//
//	_, err2 := vmHandler.ResumeVM(vmID)
//	if err2 != nil {
//		return irs.VMStatus("Failed"), err2
//	}
//
//	return irs.VMStatus("Rebooting"), nil
//}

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
					status, _ := vmHandler.GetVMStatus(irs.IID{NameId: vmId, SystemId: vmId})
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
			continue // skip to next zone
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
		//resultStatus = "Resuming" // Resume 요청을 받아서 재기동되는 단계에도 Pending이 있기 때문에 Pending은 Resuming으로 맵핑함.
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
		//resultStatus = "Failed"
		cblogger.Errorf("Couldn't find mapping information matching vmStatus [%s].", vmStatus)
		return irs.VMStatus("Failed"), errors.New("Couldn't find CB VM status information matching vmStatus " + vmStatus)
	}
	cblogger.Infof("Replace VMStatus : [%s] ==> [%s]", vmStatus, resultStatus)
	return irs.VMStatus(resultStatus), nil
}

func (vmHandler *GCPVMHandler) GetVMStatus(vmID irs.IID) (irs.VMStatus, error) { // GCP의 ID는 uint64 이므로 GCP에서는 Name을 ID값으로 사용한다.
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

	// Get powerState, provisioningState
	//vmStatus := instanceView.Status
	vmStatus, errStatus := ConvertVMStatusString(instanceView.Status)
	// GCP reports an instance being deleted as STOPPING, DEPROVISIONING and then TERMINATED (= stopped),
	// exactly like a stop. Only in those states, check for a running delete operation to report Terminating.
	if errStatus == nil && (strings.EqualFold(instanceView.Status, "STOPPING") || strings.EqualFold(instanceView.Status, "DEPROVISIONING") ||
		strings.EqualFold(instanceView.Status, "TERMINATED")) {
		if vmHandler.isBeingDeleted(projectID, zone, instanceView.Id) {
			vmStatus = irs.Terminating
		}
	}
	//return irs.VMStatus(vmStatus), err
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
			continue // try next zone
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

/*
GCP에서 instance 조회는 Project, ZONE 이 필수임.
경우에 따라서 Zone 없이 VM ID만으로 조회하느 기능이 필요하여
전체 목록에서 id를 filter해서 가져옴.
vmID는 project에서 unique
*/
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
			break // 찾았으면 더 돌 필요 없음.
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

// func getVmStatus(vl *compute.Service) string {
// 	var powerState, provisioningState string

// 	for _, stat := range vl {
// 		statArr := strings.Split(*stat.Code, "/")

// 		if statArr[0] == "PowerState" {
// 			powerState = statArr[1]
// 		} else if statArr[0] == "ProvisioningState" {
// 			provisioningState = statArr[1]
// 		}
// 	}

// 	// Set VM Status Info
// 	var vmState string
// 	if powerState != "" && provisioningState != "" {
// 		vmState = powerState + "(" + provisioningState + ")"
// 	} else if powerState != "" && provisioningState == "" {
// 		vmState = powerState
// 	} else if powerState == "" && provisioningState != "" {
// 		vmState = provisioningState
// 	} else {
// 		vmState = "-"
// 	}
// 	return vmState
// }

func (vmHandler *GCPVMHandler) mappingServerInfo(server *compute.Instance) irs.VMInfo {
	cblogger.Debug("================Mapping=====================================")
	cblogger.Debug("server: ", server)

	//var gcpHanler *GCPVMHandler
	vpcArr := strings.Split(server.NetworkInterfaces[0].Network, "/")
	subnetArr := strings.Split(server.NetworkInterfaces[0].Subnetwork, "/")
	vpcName := vpcArr[len(vpcArr)-1]
	subnetName := subnetArr[len(subnetArr)-1]
	// root disk의 type이 instance의 get으로 조회되지 않아서 getDiskInfo 호출
	// The boot disk can be gone while the VM is being deleted (autoDelete): leave the root disk fields
	// empty and keep mapping the VM, instead of returning an empty VMInfo with a nil error.
	diskType := ""
	rootDiskSize := ""
	diskInfo, err := vmHandler.getDiskInfo(server.Disks[0].Source)
	if err != nil {
		cblogger.Infof("Failed to get the boot disk of the VM [%s], so the root disk info is left empty : [%v]", server.Name, err)
		diskInfo = nil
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
		// index 0은 root disk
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
		PrivateIP: server.NetworkInterfaces[0].NetworkIP,
		VpcIID: irs.IID{
			NameId:   vpcName,
			SystemId: vpcName,
		},
		SubnetIID: irs.IID{
			NameId:   subnetName,
			SystemId: subnetName,
		},
		RootDiskType:   diskType,
		RootDiskSize:   rootDiskSize,
		RootDeviceName: server.Disks[0].DeviceName,
		DataDiskIIDs:   attachedDisk.Items,
		// KeyValueList: []irs.KeyValue{
		// 	{"SubNetwork", server.NetworkInterfaces[0].Subnetwork},
		// 	{"AccessConfigName", server.NetworkInterfaces[0].AccessConfigs[0].Name},
		// 	{"NetworkTier", server.NetworkInterfaces[0].AccessConfigs[0].NetworkTier},
		// 	{"DiskDeviceName", server.Disks[0].DeviceName},
		// 	{"DiskName", server.Disks[0].Source},

		// 	{"Kind", server.Kind},
		// 	{"ZoneUrl", server.Zone},
		// },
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

	guestOSFeatures := server.Disks[0].GuestOsFeatures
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

	// 2025-03-13 StructToKeyValueList 사용으로 변경
	vmInfo.KeyValueList = irs.StructToKeyValueList(server)
	return vmInfo
}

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

// 이미지 URL 방식 대신 이름을 사용하도록 변경 중
// @TODO : 2020-05-15 카푸치노 버전에서는 이름 대신 URL을 사용하기로 했음.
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

	info, err := GetDiskInfo(vmHandler.Client, vmHandler.Credential, vmHandler.Region, result)

	cblogger.Infof("********************************** Disk Information ****************")
	cblogger.Debug(info)

	if err != nil {
		cblogger.Error(err)
		return &compute.Disk{}, err
	}

	return info, nil
}

// func (vmHandler *GCPVMHandler) getKeyPairInfo(diskname string) irs.IID {
// 	projectID := vmHandler.Credential.ProjectID
// 	zone := vmHandler.Region.Zone
// 	var gcpKeyPairHandler *GCPKeyPairHandler
// 	iId := irs.IID{
// 		NameId:   "cb-user",
// 		SystemId: "cb-user",
// 	}
// 	result, err := gcpKeyPairHandler.GetKey(iId)
// 	if err != nil {
// 		cblogger.Error(err)
// 		return result
// 	}

// 	return result
// }

// VM 정보를 조회할 수 있을 때까지 최대 30초간 대기
func (vmHandler *GCPVMHandler) WaitForRun(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("======> Waiting for the VM to be running to verify the final information of the created VM.")

	waitStatus := "Running"

	//===================================
	// Suspending 되도록 3초 정도 대기 함.
	//===================================
	curRetryCnt := 0
	maxRetryCnt := 40 // 15sec * 40 = 600sec = 10min
	for {
		curStatus, errStatus := vmHandler.GetVMStatus(vmIID)
		if errStatus != nil {
			cblogger.Info(errStatus.Error())
		}

		cblogger.Info("===>VM Status : ", curStatus)
		if curStatus == irs.VMStatus(waitStatus) { //|| curStatus == irs.VMStatus("Running") {
			cblogger.Infof("===> Stopping the wait because the VM status is [%s].", curStatus)
			break
		}

		//if curStatus != irs.VMStatus(waitStatus) {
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
			continue // try next zone
		}

		calllogger.Info(call.String(hiscallInfo))
	}

	if len(iidList) == 0 {
		cblogger.Infof("No VM instances found in any zone of the region %s.", regionID)
	}

	return iidList, nil
}

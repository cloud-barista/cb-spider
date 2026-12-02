// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by ETRI, 2022.12.
// Updated by ETRI 2024.01.
// Updated by ETRI 2025.11.
// Updated by ETRI 2026.07.

package resources

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata" // To prevent 'unknown time zone Asia/Seoul' error

	// "encoding/json"
	// "github.com/davecgh/go-spew/spew"

	ktvpcsdk "github.com/cloud-barista/ktcloudvpc-sdk-go"
	volumes2 "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/blockstorage/v2/volumes"
	ktattachinterfaces "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/compute/v2/extensions/attachinterfaces"
	volumeboot "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/compute/v2/extensions/bootfromvolume"
	keys "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/compute/v2/extensions/keypairs"
	startstop "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/compute/v2/extensions/startstop"
	ktsubnets "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/networking/v2/subnets"
	"github.com/cloud-barista/ktcloudvpc-sdk-go/pagination"

	// flavors  "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/compute/v2/flavors"
	servers "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/compute/v2/servers"

	images "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/imageservice/v2/images" // Caution!!
	//Ref) 'Image API' return struct of image : ktcloudvpc-sdk-go/openstack/imageservice/v2/images/results.go
	// "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/compute/v2/images"
	//Ref) 'Compute API' return struct of image : ktcloudvpc-sdk-go/openstack/compute/v2/images/results.go

	ips "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/compute/v2/extensions/floatingips"
	job "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/job"
	rules "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/networking/v2/extensions/fwaas_v2/rules"
	portforward "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/networking/v2/extensions/layer3/portforwarding"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	keycommon "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	sim "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/kt/resources/info_manager/security_group_info_manager"
	ktstore "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/kt/resources/info_manager/store"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const (
	LnxUserName string = "cb-user"
	WinUserName string = "Administrator"

	UbuntuCloudInitFilePath string = "/cloud-driver-libs/.cloud-init-kt/cloud-init-ubuntu"
	CentosCloudInitFilePath string = "/cloud-driver-libs/.cloud-init-kt/cloud-init-centos"
	WinCloudInitFilePath    string = "/cloud-driver-libs/.cloud-init-kt/cloud-init-windows"

	DefaultUsagePlan        string = "hourly"
	DefaultDiskSize         string = "50"
	DefaultDiskSize2        string = "100"
	DefaultWinRootDiskSize  string = "100"
	DefaultWinRootDiskSize2 string = "150"
)

type KTVpcVMHandler struct {
	CredentialInfo idrv.CredentialInfo
	RegionInfo     idrv.RegionInfo
	VMClient       *ktvpcsdk.ServiceClient
	ImageClient    *ktvpcsdk.ServiceClient
	NetworkClient  *ktvpcsdk.ServiceClient
	VolumeClient   *ktvpcsdk.ServiceClient
}

// NetworkInfo holds information about a VM's public network interface.
// PublicIP is the public IP address assigned to the VM.
// PublicIPID is the identifier of the public IP resource.
type NetworkInfo struct {
	PublicIP   string
	PublicIPID string
}

func (vmHandler *KTVpcVMHandler) StartVM(vmReqInfo irs.VMReqInfo) (irs.VMInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called StartVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, vmReqInfo.IId.NameId, "StartVM()")

	if strings.EqualFold(vmReqInfo.IId.NameId, "") {
		newErr := fmt.Errorf("Invalid VM Name!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}

	// VM name uniqueness and S/G existence are guaranteed by the Spider metadb.
	// Check Flavor Info. (Change Name to ID)
	vmSpecId, err := getFlavorIdWithName(vmHandler.VMClient, vmReqInfo.VMSpecName)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get VMSpec ID with the name : %v", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}
	cblogger.Infof("# vmSpec ID : [%s]", vmSpecId)

	// Check Image Info.
	// imageExist, imageErr := vmHandler.imageExists(vmReqInfo.ImageIID)
	// if imageErr != nil {
	// 	newErr := fmt.Errorf("Failed to Create VM. : [%v]", imageErr)
	// 	cblogger.Error(newErr.Error())
	// 	loggingError(callLogInfo, newErr)
	// 	return irs.VMInfo{}, newErr
	// }
	// if !imageExist {
	// 	newErr := fmt.Errorf("Failed to Create VM. The Image System ID [%s] does Not Exist", vmReqInfo.ImageIID.SystemId)
	// 	cblogger.Error(newErr.Error())
	// 	loggingError(callLogInfo, newErr)
	// 	return irs.VMInfo{}, newErr
	// }

	createOpts := keys.CreateOptsExt{
		KeyName: vmReqInfo.KeyPairIID.NameId, // Set KeyPair Name
	}

	// Preparing VM Creation Options
	vmCreateOpts := servers.CreateOpts{
		Name:             vmReqInfo.IId.NameId,
		KeyName:          vmReqInfo.KeyPairIID.NameId,
		FlavorRef:        vmSpecId,
		AvailabilityZone: vmHandler.RegionInfo.Zone, // Caution : D1 flatform supports only 'zone'.
		Networks: []servers.Network{
			{UUID: vmReqInfo.SubnetIID.SystemId}, // Caution : Network 'Tier'의 id 값
		},
		UsagePlanType: DefaultUsagePlan,
	}

	// // Get KeyPair Info (To get PublicKey info for cloud-init)
	// var getOptsBuilder keys.GetOptsBuilder
	// keyPair, err := keys.Get(vmHandler.VMClient, vmReqInfo.KeyPairIID.NameId, getOptsBuilder).Extract()
	// if err != nil {
	// 	newErr := fmt.Errorf("Failed to Get KeyPair Info. with the name : %v", err)
	// 	cblogger.Error(newErr.Error())
	// 	loggingError(callLogInfo, newErr)
	// 	return irs.VMInfo{}, newErr
	// }
	// cblogger.Info("\n ### PublicKey : ")
	// spew.Dump(keyPair.PublicKey)

	// # Preparing for UserData String for Linux and Windows Platform
	var initUserData *string
	var keyPairId string
	var rootDiskSize string
	if !strings.EqualFold(vmReqInfo.KeyPairIID.SystemId, "") {
		keyPairId = vmReqInfo.KeyPairIID.SystemId
	} else {
		keyPairId = vmReqInfo.KeyPairIID.NameId
	}
	if vmReqInfo.ImageType == irs.PublicImage || vmReqInfo.ImageType == "" || vmReqInfo.ImageType == "default" {
		// Windows/Linux is resolved by the common-runtime (WindowsType). Root Disk Size default: 50GB Linux, 100GB Windows.
		rootDiskSize = vmReqInfo.RootDiskSize
		var createErr error
		if vmReqInfo.WindowsType {
			if strings.EqualFold(rootDiskSize, "") || strings.EqualFold(rootDiskSize, "default") {
				rootDiskSize = DefaultWinRootDiskSize
			}
			if !vmReqInfo.SkipDefaultUserSetup { // skip: no Windows password script
				initUserData, createErr = vmHandler.createWinInitUserData(vmReqInfo.VMUserPasswd)
			}
		} else {
			if strings.EqualFold(rootDiskSize, "") || strings.EqualFold(rootDiskSize, "default") {
				rootDiskSize = DefaultDiskSize
			}
			if !vmReqInfo.SkipDefaultUserSetup { // skip: no cb-user template (and no local key store read)
				initUserData, createErr = vmHandler.createLinuxInitUserData(keyPairId)
			}
		}
		if createErr != nil {
			newErr := fmt.Errorf("Failed to Create Cloud-Init Script : [%v]", createErr)
			cblogger.Error(newErr.Error())
			loggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}
	} else { // In case of MyImage
		rootDiskSize = vmReqInfo.RootDiskSize
		if strings.EqualFold(rootDiskSize, "") || strings.EqualFold(rootDiskSize, "default") {
			rootDiskSize = DefaultDiskSize
		}
		var createErr error
		if !vmReqInfo.SkipDefaultUserSetup { // skip: no cb-user template (and no local key store read)
			initUserData, createErr = vmHandler.createLinuxInitUserData(keyPairId)
		}
		if createErr != nil {
			newErr := fmt.Errorf("Failed to Create Cloud-Init Script with the KeyPairId : [%v]", createErr)
			cblogger.Error(newErr.Error())
			loggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}
	}

	if vmReqInfo.SkipDefaultUserSetup {
		// No CB-Spider script: the VM keeps the image's native account; the KeyPair is injected
		// natively through KeyName. UserData is passed as-is (may be empty).
		userData := vmReqInfo.UserData
		initUserData = &userData
	}
	if vmReqInfo.UserData != "" && !vmReqInfo.WindowsType {
		userData := vmReqInfo.UserData
		initUserData = &userData
	}
	vmCreateOpts.UserData = []byte(*initUserData) // Apply cloud-init script
	if vmReqInfo.SkipDefaultUserSetup && vmReqInfo.UserData == "" {
		vmCreateOpts.UserData = nil // no user data at all
	}
	createOpts.CreateOptsBuilder = vmCreateOpts

	// cblogger.Infof("# Image ID : [%s]", vmReqInfo.ImageIID.SystemId)

	// Set VM Booting Source Type
	// Note) In case of 'MyImage', SourceType is 'SourceImage', too.  Not 'volumeboot.SourceSnapshot'
	bootSourceType := volumeboot.SourceImage
	if vmReqInfo.ImageType == irs.PublicImage || vmReqInfo.ImageType == "" || vmReqInfo.ImageType == "default" {
		bootSourceType = volumeboot.SourceImage // volumeboot.SourceType => "image"
	} else if vmReqInfo.ImageType == irs.MyImage {
		bootSourceType = volumeboot.SourceImage // volumeboot.SourceType => "image". Not "snapshot"
		// bootSourceType = volumeboot.SourceSnapshot	// volumeboot.SourceType => "snapshot"
	}

	// When Root Volume Type is not specified, default to SSD
	reqDiskType := vmReqInfo.RootDiskType
	if strings.EqualFold(reqDiskType, "") || strings.EqualFold(reqDiskType, "default") {
		reqDiskType = "SSD"
	}

	blockDeviceSet := []volumeboot.BlockDevice{
		{
			DestinationType: volumeboot.DestinationVolume, // DestinationType is the type that gets created. Possible values are "volume" and "local". volumeboot.DestinationType => "volume"
			BootIndex:       0,                            // BootIndex is the boot index. It defaults to 0. Set as the Root Volume.
			SourceType:      bootSourceType,               // volumeboot.SourceImage
			VolumeSize:      rootDiskSize,                 // VolumeSize is the size of the volume to create (in gigabytes). This can be omitted for existing volumes.
			VolumeType:      reqDiskType,
			UUID:            vmReqInfo.ImageIID.SystemId,
		},
	}

	bootOpts := volumeboot.CreateOptsExt{
		CreateOptsBuilder: createOpts,
		BlockDevice:       blockDeviceSet,
	}
	// cblogger.Info("\n ### Boot Options : ")
	// spew.Dump(bootOpts)

	createResult := volumeboot.Create(vmHandler.VMClient, bootOpts)
	vm, err := createResult.Extract()
	if err != nil {
		switch e := err.(type) { // ErrDefaultNNN hide the response body in Error()
		case ktvpcsdk.ErrDefault500:
			err = fmt.Errorf("%v: %s", err, string(e.Body))
		case ktvpcsdk.ErrDefault400:
			err = fmt.Errorf("%v: %s", err, string(e.Body))
		}
		newErr := fmt.Errorf("Failed to Create VM!! [%v]", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}
	if strings.EqualFold(vm.ID, "") {
		newErr := fmt.Errorf("failed to create VM [%s]: KT Cloud returned no VM ID, response: %v", vmReqInfo.IId.NameId, createResult.Body)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}
	// cblogger.Infof("# New VM ID : [%s]", vm.ID)

	// Because there are some functions that use NameID, so input NameId too
	newVMIID := irs.IID{NameId: vmReqInfo.IId.NameId, SystemId: vm.ID}

	// Wait for created VM info to be inquired
	curStatus, errStatus := vmHandler.waitToGetVMInfo(newVMIID)
	if errStatus != nil {
		cblogger.Error(errStatus.Error())
		loggingError(callLogInfo, errStatus)
		return irs.VMInfo{}, errStatus
	}
	cblogger.Infof("==> VM status of [%s] : [%s]", newVMIID.NameId, curStatus)

	// Check VM Deploy Status
	vmResult, err := servers.Get(vmHandler.VMClient, vm.ID).Extract()
	if err != nil {
		newErr := fmt.Errorf("Failed to Start VM. Failed to Get VMInfo, err : %v", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}

	if strings.ToLower(vmResult.Status) == "active" {
		var privateIP string
		for _, subnet := range vmResult.Addresses {
			// Get PrivateIP Info
			for _, addr := range subnet.([]interface{}) {
				addrMap := addr.(map[string]interface{})
				if addrMap["OS-EXT-IPS:type"] == "fixed" {
					privateIP = addrMap["addr"].(string)
				}
			}
		}
		cblogger.Infof("# PrivateIP of New VM : [%s]", privateIP)

		// To Register SecurityGroupInfo to DB (kept regardless of AssignPublicIP, for VM.SecurityGroupIIds reporting)
		var sgSystemIDs []string
		var keyValueList []irs.KeyValue
		for _, sgIID := range vmReqInfo.SecurityGroupIIDs {
			cblogger.Infof("S/G ID : [%s]", sgIID.SystemId)

			sgSystemIDs = append(sgSystemIDs, sgIID.SystemId)

			// To Register SecurityGroupInfo to DB
			keyValueList = append(keyValueList, irs.KeyValue{
				Key:   sgIID.SystemId,
				Value: sgIID.SystemId,
			})
		}
		cblogger.Infof("The SystemIds of the Security Group : [%s]", sgSystemIDs)

		if vmReqInfo.AssignPublicIP == nil || *vmReqInfo.AssignPublicIP {
			cblogger.Info("# Start to Create New Public IP!!")
			var publicIPId string
			var creatErr error
			var ok bool
			if ok, publicIPId, creatErr = vmHandler.createPublicIP(); !ok {
				newErr := fmt.Errorf("Failed to Create a PublicIP : [%v]", creatErr)
				cblogger.Error(newErr.Error())
				loggingError(callLogInfo, newErr)
				return irs.VMInfo{}, newErr
			}
			cblogger.Infof("# New PublicIP ID : [%s]", publicIPId)
			time.Sleep(time.Second * 2)

			publicIp, err := vmHandler.findPublicIPByID(publicIPId)
			if err != nil {
				newErr := fmt.Errorf("Failed to Find the PublicIP with the ID : [%v]", err)
				cblogger.Error(newErr.Error())
				loggingError(callLogInfo, newErr)
				if r := ips.Delete(vmHandler.NetworkClient, publicIPId); r.Err != nil {
					cblogger.Warnf("Failed to release the new PublicIP [%s]: %v", publicIPId, r.Err)
				}
				return irs.VMInfo{}, newErr
			}

			// // # Get Tier NameId
			// var tierId string
			// for key, _ := range vmResult.Addresses {
			// 	tierId = key
			// }

			vpcHandler := KTVpcVPCHandler{
				RegionInfo:    vmHandler.RegionInfo,
				NetworkClient: vmHandler.NetworkClient, // Required!!
			}
			// One subnet(tier) list gives both the tier network ID and the external network ID
			subnetList, err := vpcHandler.listKTSubnet()
			if err != nil {
				newErr := fmt.Errorf("Failed to Get the Subnet list : [%v]", err)
				cblogger.Error(newErr.Error())
				return irs.VMInfo{}, newErr
			}
			var tierNetworkId, extNetworkId string
			for _, sn := range subnetList {
				if sn.RefID == vmReqInfo.SubnetIID.SystemId {
					tierNetworkId = sn.NetworkID
				}
				if strings.EqualFold(sn.RefName, "external") {
					extNetworkId = sn.NetworkID
				}
			}
			if tierNetworkId == "" {
				newErr := fmt.Errorf("Failed to Get the Network ID!!")
				cblogger.Error(newErr.Error())
				return irs.VMInfo{}, newErr
			}

			// Create PortForwarding and Firewall Rules
			secRuleSet := SecurityRuleSet{
				TierNetworkId:          tierNetworkId,
				ExtNetworkId:           extNetworkId,
				SecurityGroupSystemIDs: sgSystemIDs,
				PrivateIP:              privateIP,
				PublicIP:               publicIp,
				PublicIPId:             publicIPId,
			}
			if ok, err := vmHandler.createPortForwardingFirewallRules(&secRuleSet); !ok {
				newErr := fmt.Errorf("Failed to Create PortForwarding and Firewall Rules : [%v]", err)
				cblogger.Error(newErr.Error())
				loggingError(callLogInfo, newErr)
				return irs.VMInfo{}, newErr
			}
			// Persist the PublicIP mapping: port-forwarding rules are the only CSP-side link between
			// a VM and its PublicIP, and they disappear when the last inbound rule is removed.
			keyValueList = append(keyValueList,
				irs.KeyValue{Key: "PublicIP", Value: publicIp},
				irs.KeyValue{Key: "PublicIPID", Value: publicIPId})
		} else {
			cblogger.Info("# AssignPublicIP=false: skipping Public IP creation and PortForwarding/Firewall rule setup. " +
				"KT Cloud VPC enforces Security Groups only via per-PublicIP Firewall/PortForwarding rules, " +
				"so the requested SecurityGroups will NOT be enforced at the network level for this VM.")
		}

		// Register SecurityGroupInfo (SG IDs + PublicIP mapping) to DB
		// library mode (SpiderLib): a VM without SGs and Public IP has no mapping to keep
		if vmReqInfo.SkipDefaultUserSetup && len(keyValueList) == 0 {
			cblogger.Info("# No SG/PublicIP mapping to register (SkipDefaultUserSetup)")
		} else if _, regErr := sim.RegisterSecurityGroup(vm.ID, "KTVPC", keyValueList); regErr != nil {
			// no local store (SpiderLib library mode, VM created without SGs and Public IP): nothing to keep
			if !errors.Is(regErr, ktstore.ErrStoreNotRegistered) {
				cblogger.Error(regErr)
				return irs.VMInfo{}, regErr
			}
		}

		// Attach the requested data disks (KT cannot attach them at creation time)
		if len(vmReqInfo.DataDiskIIDs) > 0 {
			if attachErr := vmHandler.attachDataDisksOnStart(irs.IID{NameId: vmReqInfo.IId.NameId, SystemId: vm.ID}, vmReqInfo.DataDiskIIDs); attachErr != nil {
				cblogger.Error(attachErr.Error())
				loggingError(callLogInfo, attachErr)
				return irs.VMInfo{}, attachErr
			}
		}

		// Get vm info
		vmResult, err = servers.Get(vmHandler.VMClient, vm.ID).Extract()
		if err != nil {
			newErr := fmt.Errorf("Failed to Get New VM Info from KT Cloud VPC. %s", err)
			cblogger.Error(newErr.Error())
			loggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}

		vmInfo, err := vmHandler.mappingVMInfo(*vmResult)
		if err != nil {
			newErr := fmt.Errorf("Failed to Map New VM Info. %s", err)
			cblogger.Error(newErr.Error())
			loggingError(callLogInfo, newErr)
			return irs.VMInfo{}, newErr
		}
		// vmInfo.SecurityGroupIIds = sgIIDs
		return vmInfo, nil
	}

	// The VM left BUILD in a non-active state (e.g. ERROR). Returning an empty VMInfo with a nil
	// error made TB keep a node without a SystemId that it could never query again; instead
	// delete the failed VM (best effort) and report the failure.
	faultMsg := ""
	if raw := servers.Get(vmHandler.VMClient, vm.ID); raw.Err == nil { // KT SDK's Server struct has no Fault field; read it from the raw body
		if m, ok := raw.Body.(map[string]interface{}); ok {
			if srv, ok := m["server"].(map[string]interface{}); ok {
				if f, ok := srv["fault"].(map[string]interface{}); ok {
					faultMsg = fmt.Sprintf(" (fault: %v)", f["message"])
				}
			}
		}
	}
	newErr := fmt.Errorf("Failed to Start VM. VM [%s] ended in status [%s] instead of active%s", vm.ID, vmResult.Status, faultMsg)
	cblogger.Error(newErr.Error())
	loggingError(callLogInfo, newErr)
	if delErr := servers.Delete(vmHandler.VMClient, vm.ID).ExtractErr(); delErr != nil {
		newErr = fmt.Errorf("%v; cleanup of the failed VM also failed (VM may remain): %v", newErr, delErr)
		cblogger.Error(newErr.Error())
	}
	return irs.VMInfo{}, newErr
}

func (vmHandler *KTVpcVMHandler) GetVM(vmIID irs.IID) (irs.VMInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called GetVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, vmIID.SystemId, "GetVM()")

	if strings.EqualFold(vmIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid VM SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.VMInfo{}, newErr
	}

	start := call.Start()
	vmResult, err := servers.Get(vmHandler.VMClient, vmIID.SystemId).Extract()
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return irs.VMInfo{}, err
	}
	loggingInfo(callLogInfo, start)

	vmInfo, err := vmHandler.mappingVMInfo(*vmResult)
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return irs.VMInfo{}, err
	}
	return vmInfo, nil
}

func (vmHandler *KTVpcVMHandler) SuspendVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("KT Cloud VPC Driver: called SuspendVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, vmIID.SystemId, "SuspendVM()")

	if strings.EqualFold(vmIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid VM SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.Failed, newErr
	}

	var resultStatus string
	cblogger.Info("Start Get VM Status...")
	vmStatus, err := vmHandler.GetVMStatus(vmIID)
	if err != nil {
		cblogger.Errorf("[%s] Failed to Get the VM Status of VM : ", vmIID.SystemId)
		cblogger.Error(err)
		loggingError(callLogInfo, err)
		return irs.VMStatus("Failed to Get the VM Status of VM. "), err
	} else {
		cblogger.Infof("Succeeded in Getting the VM Status of [%s] : [%s]", vmIID.SystemId, vmStatus)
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
		err := startstop.Stop(vmHandler.VMClient, vmIID.SystemId).Err
		if err != nil {
			cblogger.Error(err.Error())
			loggingError(callLogInfo, err)
			return irs.Failed, err
		}
		loggingInfo(callLogInfo, start)
	}

	// Return of the progress status (KT VPC is not provided with information about in progress)
	return irs.Suspending, nil
}

func (vmHandler *KTVpcVMHandler) ResumeVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("KT Cloud VPC Driver: called ResumeVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, vmIID.NameId, "ResumeVM()")

	if strings.EqualFold(vmIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid VM SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.Failed, newErr
	}

	cblogger.Info("Start Get VM Status...")
	var resultStatus string
	vmStatus, err := vmHandler.GetVMStatus(vmIID)
	if err != nil {
		cblogger.Errorf("Failed to Get the VM Status of : [%s]", vmIID.SystemId)
		cblogger.Error(err)
		loggingError(callLogInfo, err)
		return irs.VMStatus("Failed. "), err
	} else {
		cblogger.Infof("Succeeded in Getting the VM Status of [%s] : [%s]", vmIID.SystemId, vmStatus)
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
		err := startstop.Start(vmHandler.VMClient, vmIID.SystemId).Err
		if err != nil {
			cblogger.Error(err.Error())
			loggingError(callLogInfo, err)
			return irs.Failed, err
		}
		loggingInfo(callLogInfo, start)

		// Return of the progress status (KT VPC is not provided with information about in progress)
		return irs.Resuming, nil
	}
}

func (vmHandler *KTVpcVMHandler) RebootVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("KT Cloud VPC Driver: called RebootVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, vmIID.SystemId, "RebootVM()")

	if strings.EqualFold(vmIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid VM SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.Failed, newErr
	}

	cblogger.Info("Start Get VM Status...")
	vmStatus, err := vmHandler.GetVMStatus(vmIID)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the VM Status of [%s] : [%v]", vmIID.SystemId, err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.Failed, newErr
	} else {
		cblogger.Infof("Succeeded in Getting the VM Status of [%s] : [%s]", vmIID.SystemId, string(vmStatus))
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

		err := servers.Reboot(vmHandler.VMClient, vmIID.SystemId, rebootOpts).ExtractErr()
		if err != nil {
			cblogger.Error(err.Error())
			loggingError(callLogInfo, err)
			return irs.Failed, err
		}
		loggingInfo(callLogInfo, start)

		// Return of the progress status (KT VPC is not provided with information about in progress)
		return irs.Rebooting, nil
	}
}

func (vmHandler *KTVpcVMHandler) TerminateVM(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("KT Cloud VPC Driver: called TerminateVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, vmIID.SystemId, "TerminateVM()")

	if strings.EqualFold(vmIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid VM SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.Failed, newErr
	}

	vm, err := vmHandler.GetVM(vmIID)
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return irs.Failed, err
	}

	// Handle public IP and private IP cases separately
	if !strings.EqualFold(vm.PublicIP, "") {
		// Firewall deletion failure is non-fatal: warn and continue to avoid orphaned PF rules and VM.
		_, dellFwErr := vmHandler.removeFirewallRules(vm.PublicIP)
		if dellFwErr != nil {
			cblogger.Warnf("Failed to Delete Firewall Rules (continuing termination): [%v]", dellFwErr)
			loggingError(callLogInfo, fmt.Errorf("Failed to Delete Firewall Rules : [%v]", dellFwErr))
		}

		_, dellPfErr := vmHandler.removePortForwardingRules(vm.PublicIP)
		if dellPfErr != nil {
			newErr := fmt.Errorf("Failed to Delete Port Forwarding Rules : [%v]", dellPfErr)
			cblogger.Error(newErr.Error())
			loggingError(callLogInfo, newErr)
			return irs.Failed, newErr
		}

	} else {
		// PublicIP is empty: try to clean up PF rules by private IP (MappedIP) to avoid orphans.
		cblogger.Info("The VM doesn't have any connected Public IP. Attempting PF rule cleanup by private IP.")
		if !strings.EqualFold(vm.PrivateIP, "") {
			_, dellPfErr := vmHandler.removePortForwardingRulesByPrivateIP(vm.PrivateIP)
			if dellPfErr != nil {
				cblogger.Warnf("Failed to Delete Port Forwarding Rules by private IP (continuing): [%v]", dellPfErr)
			}
		}
	}

	if !strings.EqualFold(vm.PrivateIP, "") {
		// Firewall deletion failure is non-fatal: warn and continue so VM deletion is not blocked.
		_, dellFwErr := vmHandler.removeFirewallRules(vm.PrivateIP)
		if dellFwErr != nil {
			cblogger.Warnf("Failed to Delete Firewall Rules for private IP (continuing termination): [%v]", dellFwErr)
			loggingError(callLogInfo, dellFwErr)
		}
	} else {
		cblogger.Info("The VM doesn't have any Private IP!! Waitting for Termination!!")
	}

	// Delete the PublicIP after all rules referencing it are gone
	if !strings.EqualFold(vm.PublicIP, "") {
		_, dellIpErr := vmHandler.removePublicIP(vm.PublicIP)
		if dellIpErr != nil {
			newErr := fmt.Errorf("Failed to Delete Public IP : [%v]", dellIpErr)
			cblogger.Error(newErr.Error())
			loggingError(callLogInfo, newErr)
			return irs.Failed, newErr
		}
	}

	// Detach the data disks first: when KT deletes (soft-deletes) a VM with data disks attached,
	// the volumes stay 'in-use' with a stale attachment and cannot be deleted for a while.
	// The disks are kept (only detached), like the other CSPs.
	if len(vm.DataDiskIIDs) > 0 {
		if detachErr := vmHandler.detachDataDisks(vm.IId, vm.DataDiskIIDs); detachErr != nil {
			cblogger.Error(detachErr.Error())
			loggingError(callLogInfo, detachErr)
			return irs.Failed, detachErr
		}
	}

	// Terminate VM
	start := call.Start()
	err = servers.Delete(vmHandler.VMClient, vm.IId.SystemId).ExtractErr()
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return irs.Failed, err
	}
	loggingInfo(callLogInfo, start)

	// Delete the S/G info from DB
	_, unRegErr := sim.UnRegisterSecurityGroup(vm.IId.SystemId)
	if unRegErr != nil {
		cblogger.Debug(unRegErr.Error())
		loggingError(callLogInfo, unRegErr)
		// return irs.Failed, unRegErr
	}

	// Return of the progress status (KT VPC is not provided with information about in progress)
	return irs.Terminating, nil
}

func (vmHandler *KTVpcVMHandler) GetVMStatus(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("KT Cloud VPC Driver: called GetVMStatus()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, vmIID.SystemId, "GetVMStatus()")

	if strings.EqualFold(vmIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid VM SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return irs.Failed, newErr
	}

	start := call.Start()
	vmResult, err := servers.Get(vmHandler.VMClient, vmIID.SystemId).Extract()
	if err != nil {
		cblogger.Debug(err.Error()) // For after termination
		loggingError(callLogInfo, err)
		return "", err
	}
	loggingInfo(callLogInfo, start)

	// cblogger.Infof("# vmResult.Status of KT Cloud VPC : [%s]", vmResult.Status)
	vmStatus := getVmStatus(vmResult.Status)
	return vmStatus, nil
}

func (vmHandler *KTVpcVMHandler) ListVMStatus() ([]*irs.VMStatusInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called ListVMStatus()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, "ListVMStatus()", "ListVMStatus()")

	start := call.Start()
	pager, err := servers.List(vmHandler.VMClient, nil).AllPages()
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return nil, err
	}
	loggingInfo(callLogInfo, start)

	vms, err := servers.ExtractServers(pager)
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return nil, err
	}

	// Add to List
	vmStatusList := make([]*irs.VMStatusInfo, len(vms))
	for idx, s := range vms {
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

func (vmHandler *KTVpcVMHandler) ListVM() ([]*irs.VMInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called ListVM()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, "ListVM()", "ListVM()")

	// Get VM list
	listOpts := servers.ListOpts{
		Limit: 100,
	}
	start := call.Start()
	pager, err := servers.List(vmHandler.VMClient, listOpts).AllPages()
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return nil, err
	}
	loggingInfo(callLogInfo, start)

	vmList, err := servers.ExtractServers(pager)
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return nil, err
	}

	// Mapping VM info list
	var vmInfoList []*irs.VMInfo
	for _, vm := range vmList {
		vmInfo, err := vmHandler.mappingVMInfo(vm)
		if err != nil {
			cblogger.Error(err.Error())
			loggingError(callLogInfo, err)
			return nil, err
		}
		vmInfoList = append(vmInfoList, &vmInfo)
	}
	return vmInfoList, nil
}

func (vmHandler *KTVpcVMHandler) createPublicIP() (bool, string, error) {
	cblogger.Info("KT Cloud VPC Driver: called createPublicIP()")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, "createPublicIP()", "createPublicIP()")

	cblogger.Info("### Creating New Public IP!!")
	createOpts := ips.CreateOpts{}
	start := call.Start()
	result, err := ips.Create(vmHandler.NetworkClient, createOpts).ExtractCreate()
	if err != nil {
		if !strings.Contains(err.Error(), ":true") {
			newErr := fmt.Errorf("Failed to create Public IP: %v", err)
			cblogger.Error(newErr.Error())
			loggingError(callLogInfo, newErr)
			return false, "", newErr
		}
	} else if strings.EqualFold(result.Data.PublicIpID, "") {
		newErr := fmt.Errorf("Failed to create Public IP")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return false, "", newErr
	}
	loggingInfo(callLogInfo, start)

	return true, result.Data.PublicIpID, nil
}

type SecurityRuleSet struct {
	TierNetworkId          string
	ExtNetworkId           string // optional: external network ID already resolved by the caller
	SecurityGroupSystemIDs []string
	PrivateIP              string
	PublicIP               string
	PublicIPId             string
}

// ### To Apply 'PortForwarding Rules' and 'Firewall Rules' to the PublicIP ID.
func (vmHandler *KTVpcVMHandler) createPortForwardingFirewallRules(ruleSet *SecurityRuleSet) (bool, error) {
	cblogger.Info("KT Cloud driver: called createPortForwardingFirewallRules()!")

	if strings.EqualFold(ruleSet.TierNetworkId, "") {
		newErr := fmt.Errorf("Invalid Tier Network ID!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	if strings.EqualFold(ruleSet.PrivateIP, "") {
		newErr := fmt.Errorf("Invalid Private IP!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	if strings.EqualFold(ruleSet.PublicIP, "") {
		newErr := fmt.Errorf("Invalid Public IP!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	if strings.EqualFold(ruleSet.PublicIPId, "") {
		newErr := fmt.Errorf("Invalid Public IP ID!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	vpcHandler := KTVpcVPCHandler{
		RegionInfo:    vmHandler.RegionInfo,
		NetworkClient: vmHandler.NetworkClient, // Required!!
	}
	// Gets Network ID of External Subnet among Subnet(Tier) List (unless already resolved by the caller)
	extNetId := &ruleSet.ExtNetworkId
	if ruleSet.ExtNetworkId == "" {
		var getErr error
		extNetId, getErr = vpcHandler.getNetworkID("external")
		if getErr != nil {
			newErr := fmt.Errorf("Failed to Get the External Network ID from Subnet Info : [%v]", getErr)
			cblogger.Error(newErr.Error())
			return false, newErr
		}
	}

	for _, sgSystemID := range ruleSet.SecurityGroupSystemIDs {
		cblogger.Infof("S/G System ID : [%s]", sgSystemID)

		securityHandler := KTVpcSecurityHandler{
			RegionInfo:    vmHandler.RegionInfo,
			VMClient:      vmHandler.VMClient,
			NetworkClient: vmHandler.NetworkClient,
		}
		sgInfo, err := securityHandler.GetSecurity(irs.IID{SystemId: sgSystemID})
		if err != nil {
			newErr := fmt.Errorf("Failed to Get the SecurityGroup Info %s : %v", sgSystemID, err)
			cblogger.Error(newErr.Error())
			return false, newErr
		}

		type ruleTask struct {
			rule        irs.SecurityRuleInfo
			curProtocol string
		}
		var tasks []ruleTask

		for _, sgRule := range *sgInfo.SecurityRules {
			dir := strings.ToLower(sgRule.Direction)
			proto := strings.ToUpper(strings.TrimSpace(sgRule.IPProtocol))

			if dir == "outbound" {
				// Outbound: KT Cloud VPC Firewall supports "ALL" natively, no need to split into TCP/UDP/ICMP
				if proto == "ALL" {
					tasks = append(tasks, ruleTask{rule: sgRule, curProtocol: "ALL"})
				} else if proto == "TCP" || proto == "UDP" || proto == "ICMP" {
					tasks = append(tasks, ruleTask{rule: sgRule, curProtocol: proto})
				} else {
					cblogger.Errorf("Failed to Find mapping Protocol matching with the given Protocol [%s].", sgRule.IPProtocol)
					return false, errors.New("Failed to Find mapping Protocol matching with the given Protocol." + sgRule.IPProtocol)
				}
			} else { // inbound
				// Inbound: PortForwarding supports only TCP and UDP, so ALL expands for PF + ICMP firewall
				if proto == "ALL" {
					tasks = append(tasks, ruleTask{rule: sgRule, curProtocol: "TCP"})
					tasks = append(tasks, ruleTask{rule: sgRule, curProtocol: "UDP"})
					tasks = append(tasks, ruleTask{rule: sgRule, curProtocol: "ICMP"})
				} else if proto == "TCP" || proto == "UDP" || proto == "ICMP" {
					tasks = append(tasks, ruleTask{rule: sgRule, curProtocol: proto})
				} else {
					cblogger.Errorf("Failed to Find mapping Protocol matching with the given Protocol [%s].", sgRule.IPProtocol)
					return false, errors.New("Failed to Find mapping Protocol matching with the given Protocol." + sgRule.IPProtocol)
				}
			}
		}

		// Execute rule tasks in parallel with a bounded worker pool (up to 3 concurrent calls)
		sem := make(chan struct{}, 3)
		var wg sync.WaitGroup
		var firstErr error
		var errOnce sync.Once
		var failed atomic.Bool // set with firstErr; later tasks skip instead of adding more partial rules

		for _, t := range tasks {
			task := t
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				if failed.Load() {
					return
				}

				sgRule := task.rule
				curProtocol := task.curProtocol
				// When the request port number is '-1', all ports are opened.
				if (sgRule.FromPort == "-1") && (sgRule.ToPort == "-1") {
					sgRule.FromPort = "1"
					sgRule.ToPort = "65535"
				}
				if curProtocol == "ICMP" {
					sgRule.FromPort = ""
					sgRule.ToPort = ""
				}

				if strings.EqualFold(sgRule.Direction, "inbound") {
					var pfRuleId string
					if curProtocol != "ICMP" {
						createPfOpts := &portforward.CreateOpts{
							PublicIpID:       ruleSet.PublicIPId,
							MappedIP:         ruleSet.PrivateIP,
							Protocol:         curProtocol,
							StartPrivatePort: sgRule.FromPort,
							EndPrivatePort:   sgRule.ToPort,
							StartPublicPort:  sgRule.FromPort,
							EndPublicPort:    sgRule.ToPort,
						}
						pfResult := portforward.Create(vmHandler.NetworkClient, createPfOpts)
						if pfResult.Err != nil {
							cblogger.Errorf("Failed to Create PortForwarding Rule: [%v]", pfResult.Err)
							errOnce.Do(func() { firstErr = pfResult.Err; failed.Store(true) })
							return
						}
						extractedID, err := portforward.ExtractPortForwardingID(pfResult)
						if err != nil {
							cblogger.Errorf("Failed to extract portForwardingId: %v", err)
						} else {
							pfRuleId = extractedID
						}
						time.Sleep(100 * time.Millisecond)
					}

					destCIDR, err := ipToCidr32(ruleSet.PublicIP)
					if err != nil {
						cblogger.Errorf("Failed to Get Dest Net Band: [%v]", err)
						errOnce.Do(func() { firstErr = err; failed.Store(true) })
						return
					}

					srcIPAdds := "0.0.0.0/0"
					comment := "Allow inbound - " + curProtocol
					if curProtocol != "ICMP" {
						comment += " - " + sgRule.FromPort + " to " + sgRule.ToPort
					}
					inboundFWOpts := &rules.CreateOpts{
						Action:           true,
						Protocol:         curProtocol,
						StartPort:        sgRule.FromPort,
						EndPort:          sgRule.ToPort,
						SrcNetwork:       []string{*extNetId},
						PortForwardingId: pfRuleId,
						SrcAddress:       []string{srcIPAdds},
						DstAddress:       []string{destCIDR},
						Comment:          comment,
						SrcNat:           false,
					}
					fwResult := rules.Create(vmHandler.NetworkClient, inboundFWOpts)
					if fwResult.Err != nil {
						newErr := fmt.Errorf("Failed to Create Firewall 'inbound' Rule: %v", fwResult.Err)
						cblogger.Error(newErr.Error())
						errOnce.Do(func() { firstErr = newErr; failed.Store(true) })
						return
					}
					time.Sleep(100 * time.Millisecond)

				} else if strings.EqualFold(sgRule.Direction, "outbound") {
					srcCIDR, err := ipToCidr32(ruleSet.PrivateIP)
					if err != nil {
						cblogger.Errorf("Failed to Get Source Net Band: [%v]", err)
						errOnce.Do(func() { firstErr = err; failed.Store(true) })
						return
					}

					destIPAdds := "0.0.0.0/0"
					comment := "Allow outbound - " + curProtocol
					if curProtocol != "ALL" && curProtocol != "ICMP" {
						comment += " - " + sgRule.FromPort + " to " + sgRule.ToPort
					}
					outboundFWOpts := &rules.CreateOpts{
						Action:     true,
						Protocol:   curProtocol,
						StartPort:  sgRule.FromPort,
						EndPort:    sgRule.ToPort,
						SrcNetwork: []string{ruleSet.TierNetworkId},
						DstNetwork: []string{*extNetId},
						SrcAddress: []string{srcCIDR},
						DstAddress: []string{destIPAdds},
						Comment:    comment,
						SrcNat:     true,
					}
					fwResult := rules.Create(vmHandler.NetworkClient, outboundFWOpts)
					if fwResult.Err != nil {
						newErr := fmt.Errorf("Failed to Create Firewall 'outbound' Rule: %v", fwResult.Err)
						cblogger.Error(newErr.Error())
						errOnce.Do(func() { firstErr = newErr; failed.Store(true) })
						return
					}
					time.Sleep(100 * time.Millisecond)
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return false, firstErr
		}
	}
	return true, nil
}

func getVmStatus(vmStatus string) irs.VMStatus {
	cblogger.Info("KT Cloud VPC Driver: called getVmStatus()")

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

func (vmHandler *KTVpcVMHandler) mappingVMInfo(vm servers.Server) (irs.VMInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called mappingVMInfo()")
	// cblogger.Info("\n# VM from KT Cloud VPC :")
	// spew.Dump(vm)

	convertedTime, err := convertTimeToKTC(vm.Created)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Converted Time. [%v]", err)
		return irs.VMInfo{}, newErr
	}

	vmInfo := irs.VMInfo{
		IId: irs.IID{
			NameId:   vm.Name,
			SystemId: vm.ID,
		},
		Region: irs.RegionInfo{
			Region: vmHandler.RegionInfo.Region,
			Zone:   vmHandler.RegionInfo.Zone,
		},
		KeyPairIId: irs.IID{
			NameId:   vm.KeyName,
			SystemId: vm.KeyName,
		},
		VMUserId: LnxUserName,
		// VMUserPasswd:      "N/A",

		KeyValueList: irs.StructToKeyValueList(vm),
	}
	vmInfo.StartTime = convertedTime
	vmInfo.VMSpecName, _ = vm.Flavor["original_name"].(string) // no panic on a minimal flavor object

	// Get SecurityGroupInfo from DB
	sgInfo, getSGErr := sim.GetSecurityGroup(vm.ID)
	if getSGErr != nil {
		cblogger.Debug(getSGErr)
		// return irs.VMInfo{}, getSGErr
	}
	if sgInfo != nil && countSgKvList(*sgInfo) > 0 {
		// Since S/G is managed as a file, the systemID is the same as the name ID.
		var sgIIDs []irs.IID
		for _, kv := range sgInfo.KeyValueInfoList {
			if kv.Key == "PublicIP" || kv.Key == "PublicIPID" { // persisted PublicIP mapping, not an SG
				continue
			}
			sgIIDs = append(sgIIDs, irs.IID{NameId: kv.Key, SystemId: kv.Value})
		}
		vmInfo.SecurityGroupIIds = sgIIDs
	}

	// # Get Network Info
	for key, subnet := range vm.Addresses {
		// VPC Info
		vmInfo.SubnetIID.NameId = key
		// Get PrivateIP Info
		for _, addr := range subnet.([]interface{}) {
			addrMap := addr.(map[string]interface{})
			if addrMap["OS-EXT-IPS:type"] == "fixed" {
				vmInfo.PrivateIP = addrMap["addr"].(string)
			}
		}
	}

	// PortForwarding rules are listed once and reused for NIC public IPs and the VM's public IP
	pfRuleList, _ := vmHandler.listPortForwarding()

	// Build NICs info from attachinterfaces
	{
		// Private IP -> Public IP map, built once from PortForwarding rules -
		// the mechanism KT Cloud VPC actually uses to bind a public IP to a
		// private IP (see StartVM/AssociatePublicIP). Neutron's layer-3
		// floating-ip model (ktl3fips) does not reflect this and was
		// previously queried per-NIC for no real benefit; a single
		// PortForwarding list covers every NIC.
		fipMap := map[string]string{}
		for _, rule := range pfRuleList {
			if rule.MappedIP != "" {
				fipMap[rule.MappedIP] = rule.PublicIP
			}
		}

		pager := ktattachinterfaces.List(vmHandler.VMClient, vm.ID)
		allPages, aiErr := pager.AllPages()
		if aiErr == nil {
			ifaces, aiErr2 := ktattachinterfaces.ExtractInterfaces(allPages)
			if aiErr2 == nil {
				var vmNICs []irs.VMNICInfo
				var allPrivateIPs []string
				for idx, iface := range ifaces {
					// NIC NameId: KT Cloud VPC's Neutron-shaped `ports` API is
					// the only source for a friendlier port name, and it has
					// been observed to hang/fail persistently - not worth the
					// risk for a display-only value, so this just uses the
					// port ID directly (same as every other CSP falls back to
					// when no friendly name is available).
					nicNameId := iface.PortID
					nicInfo := irs.VMNICInfo{
						DeviceIndex: idx,
						IId:         irs.IID{NameId: nicNameId, SystemId: iface.PortID},
						MACAddress:  iface.MACAddr,
					}
					if len(iface.FixedIPs) > 0 {
						subnetID := iface.FixedIPs[0].SubnetID
						nicInfo.SubnetIID = irs.IID{SystemId: subnetID}
						sub, subErr := ktsubnets.Get(vmHandler.NetworkClient, subnetID).ExtractSubnet()
						if subErr == nil && sub != nil {
							nicInfo.SubnetIID.NameId = sub.NetworkName // zone subnet name for NIC display
						}
						// Note: vmInfo.SubnetIID is set from vm.Addresses key below (not from NIC loop),
						// which gives the tier name directly (old approach, more reliable for KT Cloud).
					}
					var privateIPs []string
					var publicIPs []string
					for _, fip := range iface.FixedIPs {
						if fip.IPAddress != "" {
							privateIPs = append(privateIPs, fip.IPAddress)
							publicIPs = append(publicIPs, fipMap[fip.IPAddress])
						}
					}
					nicInfo.PrivateIPs = privateIPs
					nicInfo.PublicIPs = publicIPs
					allPrivateIPs = append(allPrivateIPs, privateIPs...)
					if idx == 0 {
						vmInfo.NetworkInterface = nicNameId
					}
					vmNICs = append(vmNICs, nicInfo)
				}
				if len(vmNICs) > 0 {
					vmInfo.NICs = vmNICs
				}
				if len(allPrivateIPs) > 0 {
					vmInfo.PrivateIPs = allPrivateIPs
				}
			}
		}
	}

	var netInfo *NetworkInfo
	for _, rule := range pfRuleList {
		if vmInfo.PrivateIP != "" && strings.EqualFold(rule.MappedIP, vmInfo.PrivateIP) {
			netInfo = &NetworkInfo{PublicIP: rule.PublicIP, PublicIPID: rule.PublicIPID}
			break
		}
	}
	if netInfo == nil { // no port-forwarding rule left (e.g. last inbound rule removed)
		if ip, id := storedPublicIP(vm.ID); ip != "" {
			netInfo = &NetworkInfo{PublicIP: ip, PublicIPID: id}
		}
	}
	// cblogger.Info("\n\n### netInfo : ")
	// spew.Dump(netInfo)
	// cblogger.Info("\n")

	if (netInfo != nil) && !strings.EqualFold(netInfo.PublicIP, "") {
		vmInfo.PublicIP = netInfo.PublicIP
	}

	vpcHandler := KTVpcVPCHandler{
		RegionInfo:    vmHandler.RegionInfo,
		NetworkClient: vmHandler.NetworkClient, // Required!!
	}
	// OsNetId, getError := vpcHandler.getOsNetworkIdWithTierId(netInfo.VpcID, netInfo.SubnetID)
	// if getError != nil {
	// 	newErr := fmt.Errorf("Failed to Get the OsNetwork ID of the Tier : [%v]", getError)
	// 	cblogger.Error(newErr.Error())
	// 	return irs.VMInfo{}, newErr
	// } else {
	// 	cblogger.Infof("# OsNetwork ID : %s", OsNetId)
	// }

	// Find the correct KT tier by name.
	// vm.Addresses map key = tier name (e.g. "spider-watch") — this is set above and matches
	// the RefName stored in Spider metadb via mappingSubnetInfo, so getTierRefIdWithTierName works correctly.
	// Tier RefID and VPC ID from one subnet(tier) list
	subnetList, getNetErr := vpcHandler.listKTSubnet()
	if getNetErr != nil {
		newErr := fmt.Errorf("Failed to Get the Subnet list : [%v]", getNetErr)
		cblogger.Error(newErr.Error())
		return irs.VMInfo{}, newErr
	}
	for _, sn := range subnetList {
		if strings.EqualFold(sn.RefName, vmInfo.SubnetIID.NameId) {
			vmInfo.SubnetIID.SystemId = sn.RefID // Caution!!) Not Tier 'NetworkId' but 'tierRefId' to Create VM through REST API!!
			vmInfo.VpcIID.SystemId = sn.VpcID
			break
		}
	}

	// # Get ImageInfo from the Disk Volume
	var diskIIDs []irs.IID
	var imageIID irs.IID
	if len(vm.AttachedVolumes) > 0 && vmHandler.VolumeClient != nil {
		for _, volume := range vm.AttachedVolumes {
			cblogger.Infof("# Volume ID : %s", volume.ID)

			ktVolume, err := volumes2.Get(vmHandler.VolumeClient, volume.ID).Extract()
			if err != nil {
				cblogger.Warnf("Failed to Get the KT Disk Info!! : [%v] ", err)
				continue
			}

			if ktVolume.Bootable == "true" {
				if ktVolume.VolumeType != "" {
					vmInfo.RootDiskType = ktVolume.VolumeType
				}
				if ktVolume.Size != 0 {
					vmInfo.RootDiskSize = strconv.Itoa(ktVolume.Size)
				}
				if (vm.Status == "ACTIVE") && len(ktVolume.Attachments) > 0 { // Caution!!
					vmInfo.RootDeviceName = ktVolume.Attachments[0].Device
				}

				imageIID = irs.IID{NameId: ktVolume.VolumeImageMetadata["image_name"], SystemId: ktVolume.VolumeImageMetadata["image_id"]}
			} else {
				diskIIDs = append(diskIIDs, irs.IID{SystemId: volume.ID}) // Data Disk. (Not bootable)
			}
		}
	}
	vmInfo.DataDiskIIDs = diskIIDs

	// Set the VM Image Info
	imageHandler := KTVpcImageHandler{
		RegionInfo:  vmHandler.RegionInfo,
		VMClient:    vmHandler.VMClient,
		ImageClient: vmHandler.ImageClient,
	}
	if !strings.EqualFold(imageIID.SystemId, "") {
		vmInfo.ImageIId.NameId = imageIID.NameId
		vmInfo.ImageIId.SystemId = imageIID.SystemId

		if vmHandler.ImageClient != nil {
			isPublicImage, err := imageHandler.isPublicImage(irs.IID{SystemId: imageIID.SystemId})
			if err != nil {
				newErr := fmt.Errorf("Failed to Check Whether the Image is Public Image : [%v]", err)
				cblogger.Error(newErr.Error())
				// return irs.VMInfo{}, newErr // Caution!!
			}
			if isPublicImage {
				vmInfo.ImageType = irs.PublicImage
			} else {
				vmInfo.ImageType = irs.MyImage
			}
		} else {
			vmInfo.ImageType = irs.PublicImage
		}
	}

	if !strings.EqualFold(imageIID.NameId, "") {
		if strings.Contains(strings.ToLower(imageIID.NameId), "windows") {
			vmInfo.Platform = irs.WINDOWS
			vmInfo.VMUserId = WinUserName
			vmInfo.VMUserPasswd = "User Specified Passwd"
			if (netInfo != nil) && !strings.EqualFold(netInfo.PublicIP, "") {
				vmInfo.SSHAccessPoint = netInfo.PublicIP + ":3389"
			}
		} else {
			vmInfo.Platform = irs.LINUX_UNIX
			vmInfo.VMUserId = LnxUserName
			vmInfo.RootDeviceName = "/dev/xvda"
			// vmInfo.VMUserPasswd		= "N/A"
			if (netInfo != nil) && !strings.EqualFold(netInfo.PublicIP, "") {
				vmInfo.SSHAccessPoint = netInfo.PublicIP + ":22"
			}
		}
	}

	float64Vcpus, _ := vm.Flavor["vcpus"].(float64) // no panic on a minimal flavor object
	float64Ram, _ := vm.Flavor["ram"].(float64)

	var vCPU string
	var vRAM string
	if float64Vcpus != 0 {
		vCPU = strconv.FormatFloat(float64Vcpus, 'f', -1, 64)
	}
	if float64Ram != 0 {
		vRAM = strconv.FormatFloat(float64Ram, 'f', -1, 64)
	}

	//# Append to KeyValueList
	var keyValueList []irs.KeyValue
	if vCPU != "" {
		keyValue := irs.KeyValue{Key: "vCPU", Value: vCPU}
		keyValueList = append(keyValueList, keyValue)
	}
	if vRAM != "" {
		keyValue := irs.KeyValue{Key: "vRAM(GB)", Value: vRAM}
		keyValueList = append(keyValueList, keyValue)
	}
	if vm.Status != "" {
		keyValue := irs.KeyValue{Key: "VM_Status", Value: string(getVmStatus(vm.Status))}
		keyValueList = append(keyValueList, keyValue)
	}
	if (netInfo != nil) && !strings.EqualFold(netInfo.PublicIP, "") {
		keyValue := irs.KeyValue{Key: "PublicIPID", Value: netInfo.PublicIPID}
		keyValueList = append(keyValueList, keyValue)
	}
	vmInfo.KeyValueList = append(vmInfo.KeyValueList, keyValueList...)

	return vmInfo, nil
}

// Waiting for up to 500 seconds during VM creation until VM info. can be get
func (vmHandler *KTVpcVMHandler) waitToGetVMInfo(vmIID irs.IID) (irs.VMStatus, error) {
	cblogger.Info("KT Cloud VPC Driver: called waitToGetVMInfo()")

	cblogger.Info("======> As VM info. cannot be retrieved immediately after VM creation, it waits until running.")
	curRetryCnt := 0
	maxRetryCnt := 500

	for {
		curStatus, errStatus := vmHandler.GetVMStatus(vmIID)
		if errStatus != nil {
			cblogger.Errorf("Failed to Get the VM Status of : [%s]", vmIID)
			cblogger.Error(errStatus.Error())
			return irs.VMStatus("Failed. "), errors.New("Failed to Get the VM Status.")
		} else {
			// cblogger.Infof("Succeeded in Getting the VM Status of [%s] : [%s]", vmIID.SystemId, curStatus)
			cblogger.Info("===> VM Status : ", curStatus)
		}

		switch string(curStatus) {
		case "Creating", "Booting":
			curRetryCnt++
			cblogger.Infof("The VM is still 'Creating', so wait for a second more before inquiring the VM info.")
			time.Sleep(time.Second * 5)
			if curRetryCnt > maxRetryCnt {
				cblogger.Errorf("Despite waiting for a long time(%d sec), the VM status is %s, so it is forcibly finishied.", maxRetryCnt, curStatus)
				return irs.VMStatus("Failed. "), errors.New("Despite waiting for a long time, the VM status is 'Creating', so it is forcibly finishied.")
			}

		default:
			cblogger.Infof("===> ### The VM Creation is finished, stopping the waiting.")
			return irs.VMStatus(curStatus), nil
			//break
		}
	}
}

func (vmHandler *KTVpcVMHandler) imageExists(imageIID irs.IID) (bool, error) {
	cblogger.Info("KT Cloud VPC Driver: called imageExists()")

	if strings.EqualFold(imageIID.SystemId, "") {
		newErr := fmt.Errorf("Invalid Image System ID!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	imageHandler := KTVpcImageHandler{
		RegionInfo:  vmHandler.RegionInfo,
		VMClient:    vmHandler.VMClient,
		ImageClient: vmHandler.ImageClient,
	}
	listOpts := images.ListOpts{
		Limit:      300,                          //default : 20
		Visibility: images.ImageVisibilityPublic, // Note : Public image only
	}
	allPages, err := images.List(imageHandler.ImageClient, listOpts).AllPages()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get KT Cloud VPC Image Pages. [%v]", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	}
	imageList, err := images.ExtractImages(allPages)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get KT Cloud VPC Image List. [%v]", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	}
	for _, image := range imageList {
		if strings.EqualFold(image.ID, imageIID.SystemId) {
			return true, nil
		}
	}
	return false, nil
}

func (vmHandler *KTVpcVMHandler) listFirewallRule() ([]rules.FirewallRule, error) {
	cblogger.Info("KT Cloud VPC Driver: called listFirewallRule()!")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VPCSUBNET, "listFirewallRule()", "listFirewallRule()")

	var firewallRuleList []rules.FirewallRule
	// ### If enter a different number to ListOpts, the value will not be retrieved correctly.
	listOpts := rules.ListOpts{
		Page: 1,
		Size: 2000, // Max page size, to list all data in a single page
	}
	pager := rules.List(vmHandler.NetworkClient, listOpts) // Caution!!) Not VMClient but NetworkClient
	err := pager.EachPage(func(page pagination.Page) (bool, error) {
		rules, err := rules.ExtractRules(page)
		if err != nil {
			newErr := fmt.Errorf("Failed to Extract FirewallRule list : [%v]", err)
			cblogger.Error(newErr.Error())
			return false, newErr
		}
		if len(rules) > 0 {
			firewallRuleList = append(firewallRuleList, rules...)
		}
		return true, nil
	})
	if err != nil {
		newErr := fmt.Errorf("Failed to Get FirewallRule list : [%v]", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return nil, newErr
	}

	return firewallRuleList, nil
}

func (vmHandler *KTVpcVMHandler) listPortForwarding() ([]portforward.PortForwarding, error) {
	cblogger.Info("KT Cloud VPC Driver: called listPortForwarding()!")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VPCSUBNET, "listPortForwarding()", "listPortForwarding()")

	var pfRuls []portforward.PortForwarding
	var extErr error

	// ### If enter a different number to ListOpts, the value will not be retrieved correctly.
	listOpts := portforward.ListOpts{
		Page: 1,
		Size: 2000, // Max page size, to list all data in a single page
	}
	pager := portforward.List(vmHandler.NetworkClient, listOpts)
	err := pager.EachPage(func(page pagination.Page) (bool, error) {
		pfRuls, extErr = portforward.ExtractPFs(page)
		if extErr != nil {
			newErr := fmt.Errorf("Failed to Extract Port Forwarding list : [%v]", extErr)
			cblogger.Error(newErr.Error())
			return false, newErr
		}
		return true, nil
	})
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Port Forwarding list : [%v]", err)
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return nil, newErr
	}

	if len(pfRuls) < 1 {
		newErr := fmt.Errorf("Failed to Get Any Port Forwarding Info.")
		cblogger.Debug("No Port Forwarding found : %v", newErr)
		return nil, nil
		// return nil, newErr
	}

	return pfRuls, nil
}

/*
type NetworkInfo struct {
	VpcID  			string
	SubnetID		string
	PublicIP 		string
	PublicIPID		string
}
*/

// storedPublicIP returns the PublicIP/PublicIPID persisted at StartVM (see RegisterSecurityGroup).
func storedPublicIP(vmID string) (string, string) {
	info, err := sim.GetSecurityGroup(vmID)
	if err != nil || info == nil {
		return "", ""
	}
	var ip, id string
	for _, kv := range info.KeyValueInfoList {
		switch kv.Key {
		case "PublicIP":
			ip = kv.Value
		case "PublicIPID":
			id = kv.Value
		}
	}
	return ip, id
}

func (vmHandler *KTVpcVMHandler) getNetIDsWithPrivateIP(privateIpAddr string) (*NetworkInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called getNetIDsWithPrivateIP()!")

	if strings.EqualFold(privateIpAddr, "") {
		newErr := fmt.Errorf("Invalid Private IP Address!!")
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	pfRuleList, err := vmHandler.listPortForwarding()
	if err != nil {
		if strings.Contains(err.Error(), "Failed to Get Any Port Forwarding Info") {
			cblogger.Debug(err.Error())
			return nil, nil
		}
		newErr := fmt.Errorf("Failed to Get PortForwarding Rule List. [%v]", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}
	if len(pfRuleList) < 1 {
		newErr := fmt.Errorf("Failed to Find Any PortForwarding Rule : [%v]", err)
		cblogger.Debug(newErr.Error())
		return nil, nil
		// return nil, newErr
	}

	netInfo := NetworkInfo{}
	for _, rule := range pfRuleList {
		if strings.EqualFold(rule.MappedIP, privateIpAddr) {
			// cblogger.Infof("\n# PortForwardingName : [%s]", rule.PortForwardingName)
			netInfo.PublicIP = rule.PublicIP
			netInfo.PublicIPID = rule.PublicIPID
			break
		}
	}

	if strings.EqualFold(netInfo.PublicIP, "") {
		newErr := fmt.Errorf("Failed to Find any PublicIP Address with the Private IP!!")
		cblogger.Debug(newErr.Error())
		// return nil, newErr
	}

	return &netInfo, nil
}

func (vmHandler *KTVpcVMHandler) getPortForwardingIDs(privateIpAddr string) ([]string, error) {
	cblogger.Info("KT Cloud VPC Driver: called getPortForwardingIDs()!")

	if strings.EqualFold(privateIpAddr, "") {
		newErr := fmt.Errorf("Invalid Private IP Address!!")
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	pfRuleList, err := vmHandler.listPortForwarding()
	if err != nil {
		if strings.Contains(err.Error(), "Failed to Get Any Port Forwarding Info") {
			return nil, nil
		}
		newErr := fmt.Errorf("Failed to Get PortForwarding ID. [%v]", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}
	if len(pfRuleList) < 1 {
		newErr := fmt.Errorf("Failed to Find Any PortForwarding Rule : [%v]", err)
		cblogger.Debug(newErr.Error())
		return nil, nil
		// return nil, newErr
	}

	var portForwardingIds []string
	for _, rule := range pfRuleList {
		if strings.EqualFold(rule.MappedIP, privateIpAddr) {
			portForwardingIds = append(portForwardingIds, rule.ID) // Caution!!
		}
	}
	return portForwardingIds, nil
}

func (vmHandler *KTVpcVMHandler) getPortForwardingID(privateIpAddr string, protocol string) (string, error) {
	cblogger.Info("KT Cloud VPC Driver: called getPortForwardingID()!")

	if strings.EqualFold(privateIpAddr, "") {
		newErr := fmt.Errorf("Invalid Private IP Address!!")
		cblogger.Error(newErr.Error())
		return "", newErr
	}

	if strings.EqualFold(protocol, "") {
		newErr := fmt.Errorf("Invalid Protocol!!")
		cblogger.Error(newErr.Error())
		return "", newErr
	}

	pfRuleList, err := vmHandler.listPortForwarding()
	if err != nil {
		if strings.Contains(err.Error(), "Failed to Get Any Port Forwarding Info") {
			return "", nil
		}
		newErr := fmt.Errorf("Failed to Get PortForwarding ID. [%v]", err)
		cblogger.Error(newErr.Error())
		return "", newErr
	}
	if len(pfRuleList) < 1 {
		newErr := fmt.Errorf("Failed to Find Any PortForwarding Rule : [%v]", err)
		cblogger.Error(newErr.Error())
		return "", newErr
	}

	var portForwardingId string
	for _, rule := range pfRuleList {
		if strings.EqualFold(rule.MappedIP, privateIpAddr) && strings.EqualFold(rule.Protocol, protocol) {
			portForwardingId = rule.ID
			break
		}
	}
	return portForwardingId, nil
}

func (vmHandler *KTVpcVMHandler) removeFirewallRules(ip string) (bool, error) {
	cblogger.Info("KT Cloud VPC Driver: called removeFirewallRules()!")

	if strings.EqualFold(ip, "") {
		newErr := fmt.Errorf("Invalid IP Address!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	cblogger.Info("listFirewallRule()!!")
	fwRuleList, err := vmHandler.listFirewallRule()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Firewall Rule List. [%v]", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	}
	if len(fwRuleList) < 1 {
		newErr := fmt.Errorf("Failed to Find Any Firewall Rule : [%v]", err)
		cblogger.Debug(newErr.Error())
		return true, nil // Not false, newErr
	}
	// cblogger.Infof("/n＃ fwRuleList :")
	// spew.Dump(fwRuleList)

	policyIDs, err := vmHandler.findFirewallPolicyIDsByIP(fwRuleList, ip)
	if err != nil {
		if strings.Contains(err.Error(), "No PolicyIDs found") {
			newErr := fmt.Errorf(err.Error())
			cblogger.Debug(newErr.Error())
			return false, nil
		}
		newErr := fmt.Errorf("Failed to Find FirewallPolicy IDs [%v]", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	}
	// fmt.Printf("PolicyIDs for IP %s: %v\n", publicIp, policyIDs)

	// Deletes all firewall rules matching the given policyIDs.
	for _, policyID := range policyIDs {
		cblogger.Infof("＃ PolicyID: %s", policyID)
		result := rules.Delete(vmHandler.NetworkClient, policyID)
		if result.Err != nil {
			errMsg := result.Err.Error()
			// 404 means the rule is already gone — treat as success (idempotent delete).
			if strings.Contains(errMsg, "404") || strings.Contains(errMsg, "Resource not found") || strings.Contains(errMsg, "Not Found") {
				cblogger.Warnf("Firewall rule (PolicyID: %s) already deleted (404), skipping", policyID)
				continue
			}
			newErr := fmt.Errorf("Failed to delete firewall rule (PolicyID: %s): %v", policyID, result.Err)
			cblogger.Error(newErr.Error())
			return false, newErr
		} else {
			cblogger.Infof("Successfully Deleted Firewall rule (PolicyID: %s)", policyID)
		}
	}

	return true, nil
}

func (vmHandler *KTVpcVMHandler) removePortForwardingRules(publicIp string) (bool, error) {
	cblogger.Info("KT Cloud VPC Driver: called removePortForwardingRules()!")

	if strings.EqualFold(publicIp, "") {
		newErr := fmt.Errorf("Invalid Public IP Address!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	// 1. List all port forwarding rules with pagination
	listOpts := portforward.ListOpts{
		Page: 1,
		Size: 2000, // Max page size, to list all data in a single page
	}
	pager := portforward.List(vmHandler.NetworkClient, listOpts)

	var pfIDs []string

	err := pager.EachPage(func(page pagination.Page) (bool, error) {
		pfs, err := portforward.ExtractPFs(page)
		if err != nil {
			newErr := fmt.Errorf("Failed to Extract Portforwarding Rules : [%v]", err)
			cblogger.Error(newErr.Error())
			return false, newErr
		}
		// Filter by public IP since ListOpts doesn't support PublicIP filter
		for _, pf := range pfs {
			if pf.PublicIP == publicIp {
				pfIDs = append(pfIDs, pf.ID)
			}
		}
		return true, nil
	})
	if err != nil {
		newErr := fmt.Errorf("Failed to Get Portforwarding Rule ID List : [%v]", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	// 2. Delete each port forwarding rule by ID
	for _, pfID := range pfIDs {
		result := portforward.Delete(vmHandler.NetworkClient, pfID)
		if result.Err != nil {
			newErr := fmt.Errorf("Failed to Delete Portforwarding Rule (ID: %s): [%v]", pfID, result.Err)
			cblogger.Error(newErr.Error())
			return false, newErr
		} else {
			cblogger.Infof("Successfully Deleted Portforwarding Rule (ID: %s)", pfID)
		}
	}

	// Wait 3 seconds for deletion to complete
	time.Sleep(3 * time.Second)

	return true, nil
}

// removePortForwardingRulesByPrivateIP deletes PF rules matching by MappedIP (private IP),
// used when PublicIP is unavailable from GetVM().
func (vmHandler *KTVpcVMHandler) removePortForwardingRulesByPrivateIP(privateIP string) (bool, error) {
	cblogger.Info("KT Cloud VPC Driver: called removePortForwardingRulesByPrivateIP()!")

	if strings.EqualFold(privateIP, "") {
		return false, fmt.Errorf("Invalid Private IP Address!!")
	}

	listOpts := portforward.ListOpts{
		Page: 1,
		Size: 2000,
	}
	pager := portforward.List(vmHandler.NetworkClient, listOpts)

	var pfIDs []string
	err := pager.EachPage(func(page pagination.Page) (bool, error) {
		pfs, err := portforward.ExtractPFs(page)
		if err != nil {
			return false, fmt.Errorf("Failed to Extract Portforwarding Rules : [%v]", err)
		}
		for _, pf := range pfs {
			if pf.MappedIP == privateIP {
				pfIDs = append(pfIDs, pf.ID)
			}
		}
		return true, nil
	})
	if err != nil {
		return false, fmt.Errorf("Failed to Get Portforwarding Rule ID List : [%v]", err)
	}

	for _, pfID := range pfIDs {
		result := portforward.Delete(vmHandler.NetworkClient, pfID)
		if result.Err != nil {
			cblogger.Warnf("Failed to Delete Portforwarding Rule (ID: %s): [%v]", pfID, result.Err)
		} else {
			cblogger.Infof("Successfully Deleted Portforwarding Rule by private IP (ID: %s)", pfID)
		}
	}

	time.Sleep(3 * time.Second)
	return true, nil
}

func (vmHandler *KTVpcVMHandler) removePublicIP(publicIpAddr string) (bool, error) {
	cblogger.Info("KT Cloud VPC Driver: called removePublicIP()!")

	if strings.EqualFold(publicIpAddr, "") {
		newErr := fmt.Errorf("Invalid Public IP Address!!")
		cblogger.Error(newErr.Error())
		return false, newErr
	}

	// 1. Find the public IP ID by IP address
	fip, err := vmHandler.findPublicIPByAddr(publicIpAddr)
	if err != nil {
		newErr := fmt.Errorf("Failed to Find the PublicIP ID: [%v]", err)
		cblogger.Error(newErr.Error())
		return false, newErr
	}
	publicIPID := fip.PublicIpID
	if strings.EqualFold(fip.Type, "SRCNAT") {
		// Account-level SRCNAT IP: not deletable
		cblogger.Infof("PublicIP %s (ID: %s) is the account's SRCNAT IP; keeping it", publicIpAddr, publicIPID)
		return true, nil
	}
	cblogger.Infof("PublicIP ID : %s", publicIPID)

	// 2. Delete the public IP using the found ID
	result := ips.Delete(vmHandler.NetworkClient, publicIPID)
	if result.Err != nil {
		newErr := fmt.Errorf("Failed to Delete the Public IP (ID: %s): [%v]", publicIPID, result.Err)
		cblogger.Error(newErr.Error())
		return false, newErr
	}
	cblogger.Infof("Successfully Deleted Public IP: %s (ID: %s)", publicIpAddr, publicIPID)

	return true, nil
}

// Blocks until the the asynchronous job has executed or has timed out.
// time.Duration unit => 1 nanosecond.  timeOut * 1,000,000,000 => 1 second
func (vmHandler *KTVpcVMHandler) waitForAsyncJob(jobId string, timeOut time.Duration) error {
	cblogger.Info("KT Cloud VPC Driver: called waitForAsyncJob()!")

	c := vmHandler.NetworkClient

	done := make(chan struct{})
	defer close(done)

	result := make(chan error, 1)
	go func() {
		attempts := 0
		for {
			attempts += 1

			cblogger.Infof("Checking the async job status... (attempt: %d)", attempts)
			jobResult, err := job.GetJobResult(c, jobId)
			if err != nil {
				result <- err
				return
			}

			// # Check status of the job
			// 0 - Pending / In progress, Continue job
			// 1 - Succeeded
			// 2 - Failed
			status := (*jobResult).JobState
			cblogger.Infof("The job status : %d", status)
			switch status {
			case 1:
				result <- nil
				return
			case 2:
				err := fmt.Errorf("waitForAsyncJob() failed")
				result <- err
				return
			}

			// Wait 3 seconds between requests
			time.Sleep(3 * time.Second)

			// Verify whether we shouldn't exit or ...
			select {
			case <-done:
				// Finished, so just exit the goroutine
				return
			default:
				// Keep going
			}
		}
	}()

	cblogger.Infof("Waiting for up to %f seconds for async job : %s", timeOut.Seconds(), jobId)
	select {
	case err := <-result:
		return err
	case <-time.After(timeOut):
		err := fmt.Errorf("Timeout while waiting to for the async job to finish")
		return err
	}
}

func (vmHandler *KTVpcVMHandler) listKtVM() ([]servers.Server, error) {
	cblogger.Info("KT Cloud driver: called listKtVM()!")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, "listKtVM()", "listKtVM()")

	// Get VM list
	listOpts := servers.ListOpts{
		Limit:            100,
		AvailabilityZone: vmHandler.RegionInfo.Zone,
	}
	start := call.Start()
	pager, err := servers.List(vmHandler.VMClient, listOpts).AllPages()
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return nil, err
	}
	loggingInfo(callLogInfo, start)

	vmList, err := servers.ExtractServers(pager)
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return nil, err
	}
	// spew.Dump(vmList)
	return vmList, nil
}

func (vmHandler *KTVpcVMHandler) getKtVMInfo(vmId string) (servers.Server, error) {
	cblogger.Info("KT Cloud driver: called getKtVMInfo()!")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, vmId, "GetVM()")

	if strings.EqualFold(vmId, "") {
		newErr := fmt.Errorf("Invalid VM SystemId!!")
		cblogger.Error(newErr.Error())
		loggingError(callLogInfo, newErr)
		return servers.Server{}, newErr
	}

	start := call.Start()
	vmResult, err := servers.Get(vmHandler.VMClient, vmId).Extract()
	if err != nil {
		cblogger.Error(err.Error())
		loggingError(callLogInfo, err)
		return servers.Server{}, err
	}
	loggingInfo(callLogInfo, start)

	// spew.Dump(*vmResult)
	return *vmResult, nil
}

func (vmHandler *KTVpcVMHandler) getVmIdAndPrivateIPWithName(vmName string) (string, string, error) {
	cblogger.Info("KT Cloud driver: called getVmIdAndPrivateIPWithName()!")

	if strings.EqualFold(vmName, "") {
		newErr := fmt.Errorf("Invalid VM Name!!")
		cblogger.Error(newErr.Error())
		return "", "", newErr
	}

	// Get KT Cloud VM list
	ktVMList, err := vmHandler.listKtVM()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get KT Cloud VM List : [%v]", err)
		cblogger.Error(newErr.Error())
		return "", "", newErr
	}
	if len(ktVMList) < 1 {
		newErr := fmt.Errorf("Failed to Find Any VM form KT Cloud : [%v]", err)
		cblogger.Error(newErr.Error())
		return "", "", newErr
	}

	var vmId string
	var vmPrivateIP string
	for _, vm := range ktVMList {
		if strings.EqualFold(vm.Name, vmName) {
			vmId = vm.ID

			for _, subnet := range vm.Addresses {
				// Get PrivateIP Info
				for _, addr := range subnet.([]interface{}) {
					addrMap := addr.(map[string]interface{})
					if addrMap["OS-EXT-IPS:type"] == "fixed" {
						vmPrivateIP = addrMap["addr"].(string)
					}
				}
			}
			break
		}
	}

	if vmId == "" {
		err := fmt.Errorf("Failed to Find the VM ID with the VM Name %s", vmName)
		return "", "", err
	} else if vmPrivateIP == "" {
		err := fmt.Errorf("Failed to Find the VM Private IP with the VM Name %s", vmName)
		return "", "", err
	} else {
		cblogger.Infof("Found VM ID and Private IP : [%s], [%s]", vmId, vmPrivateIP)
		return vmId, vmPrivateIP, nil
	}
}

func (vmHandler *KTVpcVMHandler) getVmNameWithId(vmId string) (string, error) {
	cblogger.Info("KT Cloud driver: called getVmNameWithId()!")

	if strings.EqualFold(vmId, "") {
		newErr := fmt.Errorf("Invalid VM ID!!")
		cblogger.Error(newErr.Error())
		return "", newErr
	}

	ktVM, err := vmHandler.getKtVMInfo(vmId)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the VM Info from KT Cloud : [%v]", err)
		cblogger.Error(newErr.Error())
		return "", newErr
	}
	vmName := ktVM.Name
	if vmName == "" {
		err := fmt.Errorf("Failed to Find the VM Name with the VM ID %s", vmId)
		return "", err
	} else {
		return vmName, nil
	}
}

func (vmHandler *KTVpcVMHandler) getPublicIPWithVMId(vmId string) (string, error) {
	cblogger.Info("KT Cloud driver: called getPublicIPWithVMId()!")

	if strings.EqualFold(vmId, "") {
		newErr := fmt.Errorf("Invalid VM ID!!")
		cblogger.Error(newErr.Error())
		return "", newErr
	}

	ktVM, err := vmHandler.getKtVMInfo(vmId)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the VM Info from KT Cloud : [%v]", err)
		cblogger.Error(newErr.Error())
		return "", newErr
	}

	// RF) VMHandler mappingVMInfo()
	var subnetNameId string
	var privateIP string
	for key, subnet := range ktVM.Addresses {
		// VPC Info
		subnetNameId = key
		// Get PrivateIP Info
		for _, addr := range subnet.([]interface{}) {
			addrMap := addr.(map[string]interface{})
			if addrMap["OS-EXT-IPS:type"] == "fixed" {
				privateIP = addrMap["addr"].(string)
			}
		}
	}
	cblogger.Infof("Subnet NameId and Private IP : [%s], [%s]", subnetNameId, privateIP)

	netInfo, err := vmHandler.getNetIDsWithPrivateIP(privateIP)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get PortForwarding Info. [%v]", err)
		cblogger.Error(newErr.Error())
		return "", newErr
	}

	if netInfo.PublicIP == "" {
		newErr := fmt.Errorf("Failed to Find the Public IP of the VM ID(%s)", vmId)
		return "", newErr
	} else {
		return netInfo.PublicIP, nil
	}
}

// Get VM PrivateIP and OSNetworkID with VMID
func (vmHandler *KTVpcVMHandler) getVmPrivateIpAndNetIdWithVMId(vmId string) (string, string, error) {
	cblogger.Info("KT Cloud driver: called getVmPrivateIpAndNetIdWithVMId()!")

	if strings.EqualFold(vmId, "") {
		newErr := fmt.Errorf("Invalid VM ID!!")
		cblogger.Error(newErr.Error())
		return "", "", newErr
	}

	ktVM, err := vmHandler.getKtVMInfo(vmId)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the VM Info from KT Cloud : [%v]", err)
		cblogger.Error(newErr.Error())
		return "", "", newErr
	}

	var subnetName string
	var privateIP string
	for key, subnet := range ktVM.Addresses {
		subnetName = key
		// Get PrivateIP Info
		for _, addr := range subnet.([]interface{}) {
			addrMap := addr.(map[string]interface{})
			if addrMap["OS-EXT-IPS:type"] == "fixed" {
				privateIP = addrMap["addr"].(string)
			}
		}
	}
	cblogger.Infof("Subnet Name and Private IP : [%s], [%s]", subnetName, privateIP)

	vpcHandler := KTVpcVPCHandler{
		RegionInfo:    vmHandler.RegionInfo,
		NetworkClient: vmHandler.NetworkClient, // Required!!
	}
	tierId, getOsNetErr := vpcHandler.getTierRefIdWithTierName(subnetName)
	if getOsNetErr != nil {
		newErr := fmt.Errorf("Failed to Get the OsNetwork ID with the Tier Name : [%v]", getOsNetErr)
		cblogger.Error(newErr.Error())
		return "", "", newErr
	}

	if privateIP == "" {
		err := fmt.Errorf("Failed to Find the Privatge IP with the VM ID %s", vmId)
		return "", "", err
	} else if *tierId == "" {
		err := fmt.Errorf("Failed to Find the OsNetworkId with the VM ID %s", vmId)
		return "", "", err
	} else {
		cblogger.Infof("Found Private IP and Tier ID : [%s], [%s]", privateIP, *tierId)
		return privateIP, *tierId, nil
	}
}

func (vmHandler *KTVpcVMHandler) createLinuxInitUserData(keyPairId string) (*string, error) {
	cblogger.Info("KT Cloud driver: called createLinuxInitUserData()!!")

	initFilePath := os.Getenv("CBSPIDER_ROOT") + UbuntuCloudInitFilePath
	fileData, readErr := os.ReadFile(initFilePath)
	if readErr != nil {
		newErr := fmt.Errorf("Failed to Read the file : [%v]", readErr)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}
	cmdString := string(fileData)

	// # Get the publicKey from DB // Caution!! ~.KeyPairIID."SystemId"
	strList := []string{
		vmHandler.CredentialInfo.Username,
		vmHandler.CredentialInfo.Password,
	}
	hashString, err := keycommon.GenHash(strList)
	if err != nil {
		newErr := fmt.Errorf("Failed to Generate Hash String : [%v]", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}
	keyValue, getKeyErr := keycommon.GetKey("KT", hashString, keyPairId)
	if getKeyErr != nil {
		newErr := fmt.Errorf("Failed to Get the Public Key from DB : [%v]", getKeyErr)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	// Set Linux cloud-init script
	cmdString = strings.ReplaceAll(cmdString, "{{username}}", LnxUserName)
	cmdString = strings.ReplaceAll(cmdString, "{{public_key}}", keyValue.Value)
	// cblogger.Info("cmdString : ", cmdString)
	return &cmdString, nil
}

func (vmHandler *KTVpcVMHandler) createWinInitUserData(passWord string) (*string, error) {
	cblogger.Info("KT Cloud driver: called createWinInitUserData()!!")

	// Preparing for UserData String
	initFilePath := os.Getenv("CBSPIDER_ROOT") + WinCloudInitFilePath
	fileData, readErr := os.ReadFile(initFilePath)
	if readErr != nil {
		newErr := fmt.Errorf("Failed to Read the file : [%v]", readErr)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}
	cmdString := string(fileData)

	// Set Windows cloud-init script
	cmdString = strings.ReplaceAll(cmdString, "{{PASSWORD}}", passWord)
	// cblogger.Info("cmdString : ", cmdString)
	return &cmdString, nil
}

func countSgKvList(sg sim.SecurityGroupInfo) int {
	if sg.KeyValueInfoList == nil {
		return 0
	}
	return len(sg.KeyValueInfoList)
}

func (vmHandler *KTVpcVMHandler) ListIID() ([]*irs.IID, error) {
	cblogger.Info("KT Cloud driver: called ListIID()!!")
	callLogInfo := getCallLogScheme(vmHandler.RegionInfo.Zone, call.VM, "ListIID()", "ListIID()")

	// Get VM list
	listOpts := servers.ListOpts{
		Limit: 100,
	}
	start := call.Start()
	pager, err := servers.List(vmHandler.VMClient, listOpts).AllPages()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get VM Pages from KT Cloud. : [%v]", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}
	loggingInfo(callLogInfo, start)

	vmList, err := servers.ExtractServers(pager)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get VM list. : [%v]", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	var iidList []*irs.IID
	for _, vm := range vmList {
		iid := &irs.IID{
			NameId:   vm.Name,
			SystemId: vm.ID,
		}
		iidList = append(iidList, iid)
	}
	return iidList, nil
}

// findFirewallPolicyIDsByIP returns a list of PolicyIDs from the given FirewallRule list
// that match the given 'public IP' or 'private IP' (as substring, CIDR, or exact match).
func (vmHandler *KTVpcVMHandler) findFirewallPolicyIDsByIP(fwRules []rules.FirewallRule, ip string) ([]string, error) {
	cblogger.Info("KT Cloud driver: called findFirewallPolicyIDsByIP()!!")

	if strings.EqualFold(ip, "") {
		newErr := fmt.Errorf("Invalid IP Address!!")
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	var policyIDs []string
	// Check for both CIDR (e.g., "211.34.246.113/32") and plain IP (e.g., "211.34.246.113")
	ipCidr := ip
	if !strings.Contains(ip, "/") {
		ipCidr = ip + "/32"
	}

	for _, rule := range fwRules {
		// Check SrcAddress
		for _, src := range rule.SrcAddress {
			if strings.Contains(src.Name, ip) || strings.Contains(src.Name, ipCidr) {
				policyIDs = append(policyIDs, rule.PolicyID)
				break
			}
		}
		// Check DstAddress
		for _, dst := range rule.DstAddress {
			if strings.Contains(dst.Name, ip) || strings.Contains(dst.Name, ipCidr) {
				policyIDs = append(policyIDs, rule.PolicyID)
				break
			}
		}
	}

	if policyIDs == nil {
		return nil, fmt.Errorf("No PolicyIDs found with the IP Address: %s", ip)
	} else {
		return policyIDs, nil
	}
}

// findPublicIPIDByIP searches for a public IP ID based on the given public IP address
func (vmHandler *KTVpcVMHandler) findPublicIPIDByIP(publicIPAddress string) (string, error) {
	fip, err := vmHandler.findPublicIPByAddr(publicIPAddress)
	if err != nil {
		return "", err
	}
	return fip.PublicIpID, nil
}

func (vmHandler *KTVpcVMHandler) findPublicIPByAddr(publicIPAddress string) (*ips.FloatingIP, error) {
	cblogger.Info("KT Cloud driver: called findPublicIPByAddr()")

	if strings.EqualFold(publicIPAddress, "") {
		newErr := fmt.Errorf("Invalid PublicIP Address!!")
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	// List all floating IPs with pagination
	listOpts := ips.ListOpts{
		Page: 1,
		Size: 2000, // Max page size, to list all data in a single page
	}
	pager := ips.List(vmHandler.NetworkClient, listOpts)

	var found *ips.FloatingIP

	err := pager.EachPage(func(page pagination.Page) (bool, error) {
		fips, err := ips.ExtractFloatingIPs(page)
		if err != nil {
			newErr := fmt.Errorf("Failed to Extract FloatingIPs Info [%v]", err)
			cblogger.Error(newErr.Error())
			return false, newErr
		}

		// Search for matching public IP address
		for _, fip := range fips {
			if strings.EqualFold(fip.PublicIP, publicIPAddress) {
				f := fip
				found = &f
				return false, nil // Stop iteration when found
			}
		}
		return true, nil // Continue to next page
	})
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the FloatingIP ID [%v]", err)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	if found == nil {
		newErr := fmt.Errorf("The PublicIP address %s not found", publicIPAddress)
		cblogger.Error(newErr.Error())
		return nil, newErr
	}

	return found, nil
}

// findPublicIPByID searches for a public IP address based on the given public IP ID
func (vmHandler *KTVpcVMHandler) findPublicIPByID(publicIPId string) (string, error) {
	cblogger.Info("KT Cloud driver: called findPublicIPByID()!!")

	if strings.EqualFold(publicIPId, "") {
		newErr := fmt.Errorf("Invalid PublicIP ID!!")
		cblogger.Error(newErr.Error())
		return "", newErr
	}

	// Get the floating IP details
	result := ips.Get(vmHandler.NetworkClient, publicIPId)
	if result.Err != nil {
		newErr := fmt.Errorf("Floating IP with ID [%s] does NOT exist or error occurred: %v\n", publicIPId, result.Err)
		cblogger.Error(newErr.Error())
		return "", newErr
	}
	ipInfo, extErr := result.ExtractFloatingIP()
	if extErr != nil {
		newErr := fmt.Errorf("Failed to Extract the PublicIP Info [%v]", extErr)
		cblogger.Error(newErr.Error())
		return "", newErr
	}
	// cblogger.Infof("# PublicIP Address : [%s]", ipInfo.PublicIP)

	if strings.EqualFold(ipInfo.PublicIP, "") {
		return "", fmt.Errorf("No Public IP found with the ID: %s", publicIPId)
	} else {
		return ipInfo.PublicIP, nil
	}
}

// detachDataDisks detaches the given data disks from the VM and waits for each to become 'Available',
// so that the VM is deleted without attached data disks. The disks themselves are not deleted.
func (vmHandler *KTVpcVMHandler) detachDataDisks(vmIID irs.IID, dataDisks []irs.IID) error {
	diskHandler := KTVpcDiskHandler{RegionInfo: vmHandler.RegionInfo, VMClient: vmHandler.VMClient, VolumeClient: vmHandler.VolumeClient}
	for _, disk := range dataDisks {
		if disk.SystemId == "" {
			continue
		}
		cblogger.Infof("Detaching the data disk [%s] before terminating the VM [%s]", disk.SystemId, vmIID.SystemId)
		if _, err := diskHandler.DetachDisk(disk, vmIID); err != nil {
			return fmt.Errorf("failed to detach the data disk [%s] before terminating the VM [%s] : %w", disk.SystemId, vmIID.SystemId, err)
		}
		detached := false
		for i := 0; i < 60; i++ {
			status, err := diskHandler.getDiskStatus(disk)
			if err == nil && status == irs.DiskAvailable {
				detached = true
				break
			}
			time.Sleep(2 * time.Second)
		}
		if !detached {
			return fmt.Errorf("the data disk [%s] did not become 'Available' after detaching it from the VM [%s]", disk.SystemId, vmIID.SystemId)
		}
	}
	return nil
}

// attachDataDisksOnStart attaches the data disks requested in StartVM (VMReqInfo.DataDiskIIDs) to the new VM,
// which KT cannot attach at creation time. On failure the new VM is terminated (its data disks are detached
// first by TerminateVM, so the disks themselves are kept) and the error is returned.
func (vmHandler *KTVpcVMHandler) attachDataDisksOnStart(vmIID irs.IID, dataDisks []irs.IID) error {
	diskHandler := KTVpcDiskHandler{RegionInfo: vmHandler.RegionInfo, VMClient: vmHandler.VMClient, VolumeClient: vmHandler.VolumeClient}
	for _, disk := range dataDisks {
		if disk.SystemId == "" {
			continue
		}
		cblogger.Infof("Attaching the data disk [%s] to the new VM [%s]", disk.SystemId, vmIID.SystemId)
		if _, err := diskHandler.AttachDisk(disk, vmIID); err != nil {
			attachErr := fmt.Errorf("failed to attach the data disk [%s] to the new VM [%s] : %w", disk.SystemId, vmIID.SystemId, err)
			if _, termErr := vmHandler.TerminateVM(vmIID); termErr != nil {
				attachErr = fmt.Errorf("%v; cleanup of the new VM also failed (VM may remain): %v", attachErr, termErr)
			}
			return attachErr
		}
	}
	return nil
}

// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by hyokyung.kim@innogrid.co.kr, 2019.07.

package resources

import (
	"context"
	"errors"
	"fmt"
	"io/ioutil"
	"math/rand"
	"net"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	cdcom "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	"github.com/gophercloud/gophercloud/v2"
	volumes3 "github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/attachinterfaces"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/keypairs"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/secgroups"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	layer3floatingips "github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/subnets"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const (
	WindowBaseUser = "Administrator"
	VM             = "VM"
	SSHDefaultUser = "cb-user"
)

type OpenStackVMHandler struct {
	Region         idrv.RegionInfo
	CredentialInfo idrv.CredentialInfo
	IdentityClient *gophercloud.ServiceClient
	ComputeClient  *gophercloud.ServiceClient
	NetworkClient  *gophercloud.ServiceClient
	NLBClient      *gophercloud.ServiceClient
	VolumeClient   *gophercloud.ServiceClient
	ImageClient    *gophercloud.ServiceClient
}

func (vmHandler *OpenStackVMHandler) StartVM(vmReqInfo irs.VMReqInfo) (startvm irs.VMInfo, createErr error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.ComputeClient.IdentityEndpoint, call.VM, vmReqInfo.IId.NameId, "StartVM()")
	err := notSupportRootDiskCustom(vmReqInfo)
	if err != nil {
		createErr = errors.New(fmt.Sprintf("Failed to startVM err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}
	// VM name uniqueness is guaranteed by the Spider metadb.
	if len(vmReqInfo.DataDiskIIDs) > 0 {
		if vmHandler.VolumeClient == nil {
			createErr := errors.New(fmt.Sprintf("Failed to startVM err = this Openstack cannot provide VolumeClient. DataDisk cannot be attach"))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
	}
	// get flavor info (Name)
	vmSpec, err := GetFlavorByName(vmHandler.ComputeClient, vmReqInfo.VMSpecName)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to startVM err = failed to get vmspec, err : %s", err))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}
	// subnet for Private IP allocation (IDs are resolved by the common-runtime)
	fixedIPSubnet := irs.IID{SystemId: vmReqInfo.SubnetIID.SystemId, NameId: vmReqInfo.SubnetIID.NameId}
	fixedIp, err := vmHandler.availableFixedIP(fixedIPSubnet)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to startVM err %s", err))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VMInfo{}, createErr
	}
	// SecurityGroup IDs are resolved by the common-runtime
	sgIdArr := make([]string, len(vmReqInfo.SecurityGroupIIDs))
	for i, sg := range vmReqInfo.SecurityGroupIIDs {
		sgIdArr[i] = sg.SystemId
	}
	serverCreateOpts := servers.CreateOpts{
		Name:      vmReqInfo.IId.NameId,
		FlavorRef: vmSpec.ID,
		Networks: []servers.Network{
			{UUID: vmReqInfo.VpcIID.SystemId, FixedIP: fixedIp},
		},
		SecurityGroups: sgIdArr,
	}
	if vmHandler.Region.TargetZone != "" {
		serverCreateOpts.AvailabilityZone = vmHandler.Region.TargetZone
	} else if vmHandler.Region.Zone != "" {
		serverCreateOpts.AvailabilityZone = vmHandler.Region.Zone
	}

	var server servers.Server
	// Public
	if vmReqInfo.ImageType != irs.MyImage {
		if vmReqInfo.WindowsType {
			server, err = severCreatePublicImageWindowOS(serverCreateOpts, vmReqInfo, vmSpec, vmHandler.VolumeClient, vmHandler.ComputeClient)
			if err != nil {
				createErr := errors.New(fmt.Sprintf("Failed to startVM err =  %s", err))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
		} else {
			server, err = severCreatePublicImageLinuxOS(serverCreateOpts, vmReqInfo, vmSpec, vmHandler.VolumeClient, vmHandler.ComputeClient)
			if err != nil {
				createErr := errors.New(fmt.Sprintf("Failed to startVM err = %s", err))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
		}
	} else {
		//MyImage
		// the VM is created from the snapshot image as-is: a requested root disk size is not applied.
		// It is ignored rather than rejected because CB-Tumblebug resends the current size when it adds nodes.
		if vmReqInfo.RootDiskSizeGiB != "" && !strings.EqualFold(vmReqInfo.RootDiskSizeGiB, "default") {
			cblogger.Warnf("RootDiskSizeGiB %s is ignored for VM %s: a VM from a MyImage keeps the snapshot disk size", vmReqInfo.RootDiskSizeGiB, vmReqInfo.IId.NameId)
		}
		if vmReqInfo.WindowsType {
			server, err = severCreateMyImageWindowOS(serverCreateOpts, vmReqInfo, vmHandler.VolumeClient, vmHandler.ImageClient, vmHandler.ComputeClient)
			if err != nil {
				createErr := errors.New(fmt.Sprintf("Failed to startVM err = %s", err))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
		} else {
			server, err = severCreateMyImageLinuxOS(serverCreateOpts, vmReqInfo, vmHandler.VolumeClient, vmHandler.ImageClient, vmHandler.ComputeClient)
			if err != nil {
				createErr := errors.New(fmt.Sprintf("Failed to startVM err = %s", err))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VMInfo{}, createErr
			}
		}
	}

	var publicIPStr string
	defer func() {
		if createErr != nil {
			cleanVMIId := irs.IID{
				SystemId: server.ID,
			}
			cleanErr := vmHandler.vmCleaner(cleanVMIId, publicIPStr)
			if cleanErr != nil {
				createErr = errors.New(fmt.Sprintf("%s Failed to rollback deleting err = %s", createErr, cleanErr))
			}
		}
	}()

	var serverResult *servers.Server
	var serverInfo irs.VMInfo
	start := call.Start()
	// wait until VM creation completes
	curRetryCnt := 0
	maxRetryCnt := 240
	for {
		serverResult, err = servers.Get(context.TODO(), vmHandler.ComputeClient, server.ID).Extract()
		if err != nil {
			createErr = errors.New(fmt.Sprintf("Failed to startVM err = failed to get vmInfo, err : %s", err))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}

		currentStatus := strings.ToLower(serverResult.Status)

		// Log status periodically (every 10 retries = ~10 seconds)
		if curRetryCnt%10 == 0 {
			cblogger.Info(fmt.Sprintf("Waiting for VM %s to become active, current status: %s (retry %d/%d)",
				server.ID, serverResult.Status, curRetryCnt, maxRetryCnt))
		}

		// Early exit on error status — capture Nova fault details
		if currentStatus == "error" {
			faultMsg := fmt.Sprintf("VM entered ERROR state (status: %s)", serverResult.Status)
			if serverResult.Fault.Message != "" {
				faultMsg = fmt.Sprintf("VM entered ERROR state: [code=%d] %s (details: %s)",
					serverResult.Fault.Code, serverResult.Fault.Message, serverResult.Fault.Details)
			}
			createErr = errors.New(fmt.Sprintf("Failed to start VM: %s", faultMsg))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}

		if currentStatus == "active" {
			if vmReqInfo.AssignPublicIP == nil || *vmReqInfo.AssignPublicIP {
				// try to attach a floating IP
				ok, ipStr, err := vmHandler.AssociatePublicIP(serverResult.ID)
				if !ok {
					publicIPStr = ipStr // the created public IP value is returned even on failure
					createErr = errors.New(fmt.Sprintf("Failed to startVM err = failed to Associate PublicIP, err : %s", err))
					cblogger.Error(createErr.Error())
					LoggingError(hiscallInfo, createErr)
					return irs.VMInfo{}, createErr
				}
				publicIPStr = ipStr // store the created public IP value on success
				cblogger.Info(fmt.Sprintf("Public IP created and associated: %s", publicIPStr))
			}
			break
		}
		curRetryCnt++
		time.Sleep(1 * time.Second)
		if curRetryCnt > maxRetryCnt {
			createErr = errors.New(fmt.Sprintf("failed to start vm, exceeded maximum retry count %d (last status: %s)",
				maxRetryCnt, serverResult.Status))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
	}

	//  If DataDisk Exist
	if len(vmReqInfo.DataDiskIIDs) > 0 {
		serverResult, err = AttachList(vmReqInfo.DataDiskIIDs, vmReqInfo.IId, vmHandler.ComputeClient, vmHandler.VolumeClient)
		if err != nil {
			createErr = errors.New(fmt.Sprintf("Failed to startVM err = %s", err))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
	} else {
		serverResult, err = servers.Get(context.TODO(), vmHandler.ComputeClient, server.ID).Extract()
		if err != nil {
			createErr = errors.New(fmt.Sprintf("Failed to startVM err = %s", err))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VMInfo{}, createErr
		}
	}

	// Tagging
	tagHandler := OpenStackTagHandler{
		CredentialInfo: vmHandler.CredentialInfo,
		IdentityClient: vmHandler.IdentityClient,
		ComputeClient:  vmHandler.ComputeClient,
		NetworkClient:  vmHandler.NetworkClient,
		NLBClient:      vmHandler.NLBClient,
	}

	var errTags []irs.KeyValue
	var errMsg string
	for _, tag := range vmReqInfo.TagList {
		_, err = tagHandler.AddTag(irs.VM, irs.IID{SystemId: server.ID}, tag)
		if err != nil {
			cblogger.Error(err)
			errTags = append(errTags, tag)
			errMsg += err.Error() + ", "
		}
	}
	if len(errTags) > 0 {
		return irs.VMInfo{}, returnTaggingError(errTags, errMsg[:len(errMsg)-2])
	}

	serverInfo = vmHandler.mappingServerInfo(*serverResult)
	// AssociatePublicIP succeeded but Nova's addresses field may not yet reflect
	// the floating IP due to Neutron→Nova propagation delay. Fill it in directly.
	if serverInfo.PublicIP == "" && publicIPStr != "" {
		serverInfo.PublicIP = publicIPStr
		serverInfo.AccessPoint = fmt.Sprintf("%s:%s", publicIPStr, "22")
	}
	password, err := getPassword(*serverResult)
	if err == nil {
		serverInfo.VMUserPasswd = password
	}
	LoggingInfo(hiscallInfo, start)
	return serverInfo, nil
}

func (vmHandler *OpenStackVMHandler) SuspendVM(vmIID irs.IID) (irs.VMStatus, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.ComputeClient.IdentityEndpoint, call.VM, vmIID.NameId, "SuspendVM()")

	/*vmID, err := vmHandler.getVmIdByName(vmNameID)
	if err != nil {
		cblogger.Error(err)
		return irs.Failed, err
	}*/
	start := call.Start()
	err := servers.Stop(context.TODO(), vmHandler.ComputeClient, vmIID.SystemId).Err
	if err != nil {
		suspendErr := errors.New(fmt.Sprintf("Failed to Suspend VM. err = %s", err))
		cblogger.Error(suspendErr.Error())
		LoggingError(hiscallInfo, suspendErr)
		return irs.Failed, suspendErr
	}
	LoggingInfo(hiscallInfo, start)

	// return self-managed status (OpenStack does not report in-progress states)
	return irs.Suspending, nil
}

func (vmHandler *OpenStackVMHandler) ResumeVM(vmIID irs.IID) (irs.VMStatus, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.ComputeClient.IdentityEndpoint, call.VM, vmIID.NameId, "ResumeVM()")

	/*vmID, err := vmHandler.getVmIdByName(vmNameID)
	if err != nil {
		cblogger.Error(err)
		return irs.Failed, err
	}*/
	start := call.Start()
	err := servers.Start(context.TODO(), vmHandler.ComputeClient, vmIID.SystemId).Err
	if err != nil {
		resumeErr := errors.New(fmt.Sprintf("Failed to Resume VM. err = %s", err))
		cblogger.Error(resumeErr.Error())
		LoggingError(hiscallInfo, resumeErr)
		return irs.Failed, resumeErr
	}
	LoggingInfo(hiscallInfo, start)

	// return self-managed status (OpenStack does not report in-progress states)
	return irs.Resuming, nil
}

func (vmHandler *OpenStackVMHandler) RebootVM(vmIID irs.IID) (irs.VMStatus, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.ComputeClient.IdentityEndpoint, call.VM, vmIID.NameId, "RebootVM()")

	/*vmID, err := vmHandler.getVmIdByName(vmNameID)
	if err != nil {
		cblogger.Error(err)
		return irs.Failed, err
	}*/
	start := call.Start()
	rebootOpts := servers.RebootOpts{
		Type: servers.SoftReboot,
	}

	err := servers.Reboot(context.TODO(), vmHandler.ComputeClient, vmIID.SystemId, rebootOpts).ExtractErr()
	if err != nil {
		rebootErr := errors.New(fmt.Sprintf("Failed to Reboot VM. err = %s", err))
		cblogger.Error(rebootErr.Error())
		LoggingError(hiscallInfo, rebootErr)
		return irs.Failed, rebootErr
	}
	LoggingInfo(hiscallInfo, start)

	// return self-managed status (OpenStack does not report in-progress states)
	return irs.Rebooting, nil
}

func (vmHandler *OpenStackVMHandler) TerminateVM(vmIID irs.IID) (irs.VMStatus, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.ComputeClient.IdentityEndpoint, call.VM, vmIID.NameId, "TerminateVM()")
	start := call.Start()

	// get server info (to check PublicIP)
	server, err := vmHandler.GetVM(vmIID)
	if err != nil {
		terminateErr := errors.New(fmt.Sprintf("Failed to get VM info. err = %s", err))
		cblogger.Error(terminateErr.Error())
		LoggingError(hiscallInfo, terminateErr)
		return irs.Failed, terminateErr
	}

	cleanErr := vmHandler.vmCleaner(vmIID, server.PublicIP)
	if cleanErr != nil {
		terminateErr := errors.New(fmt.Sprintf("Failed to Terminate VM. err = %s", cleanErr))
		cblogger.Error(terminateErr.Error())
		LoggingError(hiscallInfo, terminateErr)
		return irs.Failed, terminateErr
	}
	LoggingInfo(hiscallInfo, start)

	// return self-managed status (OpenStack does not report in-progress states)
	return irs.Terminated, nil
}

func (vmHandler *OpenStackVMHandler) ListVMStatus() ([]*irs.VMStatusInfo, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.ComputeClient.IdentityEndpoint, call.VM, VM, "ListVMStatus()")

	start := call.Start()
	pager, err := servers.List(vmHandler.ComputeClient, nil).AllPages(context.TODO())
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List VMStatus. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}
	LoggingInfo(hiscallInfo, start)

	servers, err := servers.ExtractServers(pager)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List VMStatus. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}

	// Add to List
	vmStatusList := make([]*irs.VMStatusInfo, len(servers))
	for idx, s := range servers {
		vmStatus := getServerStatus(s.Status, s.TaskState)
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

func (vmHandler *OpenStackVMHandler) GetVMStatus(vmIID irs.IID) (irs.VMStatus, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.ComputeClient.IdentityEndpoint, call.VM, vmIID.NameId, "GetVMStatus()")

	start := call.Start()
	serverResult, err := servers.Get(context.TODO(), vmHandler.ComputeClient, vmIID.SystemId).Extract()
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return "", getErr
	}
	LoggingInfo(hiscallInfo, start)

	vmStatus := getServerStatus(serverResult.Status, serverResult.TaskState)
	return vmStatus, nil
}

func (vmHandler *OpenStackVMHandler) ListVM() ([]*irs.VMInfo, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmHandler.ComputeClient.IdentityEndpoint, call.VM, VM, "ListVM()")

	start := call.Start()
	pager, err := servers.List(vmHandler.ComputeClient, nil).AllPages(context.TODO())
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}
	LoggingInfo(hiscallInfo, start)

	servers, err := servers.ExtractServers(pager)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}

	vmList := make([]*irs.VMInfo, len(servers))
	for i, v := range servers {
		serverInfo := vmHandler.mappingServerInfo(v)
		vmList[i] = &serverInfo
	}
	return vmList, nil
}

func (vmHandler *OpenStackVMHandler) GetVM(vmIID irs.IID) (irs.VMInfo, error) {
	hiscallInfo := GetCallLogScheme(vmHandler.ComputeClient.IdentityEndpoint, call.VM, vmIID.NameId, "GetVM()")

	// look up VM by the existing vmID (old)
	/*serverResult, err := servers.Get(vmHandler.ComputeClient, vmID).Extract()
	if err != nil {
		cblogger.Info(err)
		return irs.VMInfo{}, err
	}*/
	/*vmID, err := vmHandler.getVmIdByName(vmIID.NameId)
	if err != nil {
		return irs.VMInfo{}, err
	}*/

	start := call.Start()
	serverResult, err := vmHandler.getRawVM(vmIID)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VM. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.VMInfo{}, getErr
	}
	LoggingInfo(hiscallInfo, start)

	vmInfo := vmHandler.mappingServerInfo(*serverResult)
	return vmInfo, nil
}

func (vmHandler *OpenStackVMHandler) AssociatePublicIP(serverID string) (bool, string, error) {
	externVPCID, _ := GetPublicVPCInfo(vmHandler.NetworkClient, "ID")
	createOpts := layer3floatingips.CreateOpts{
		FloatingNetworkID: externVPCID,
	}
	publicIP, err := layer3floatingips.Create(context.TODO(), vmHandler.NetworkClient, createOpts).Extract()
	if err != nil {

		return false, "", err
	}

	curRetryCnt := 0
	maxRetryCnt := 120

	for {
		port, err := GetPortByDeviceID(vmHandler.NetworkClient, serverID)
		if err == nil && port != nil {
			portID := port.ID
			_, err = layer3floatingips.Update(context.TODO(), vmHandler.NetworkClient, publicIP.ID, layer3floatingips.UpdateOpts{PortID: &portID}).Extract()
			if err == nil {
				break
			}
		}

		time.Sleep(1 * time.Second)
		curRetryCnt++
		if curRetryCnt > maxRetryCnt {
			cblogger.Errorf(fmt.Sprintf("failed to associate floating ip to vm, exceeded maximum retry count %d, err = %s", maxRetryCnt, err))

			return false, publicIP.FloatingIP, errors.New(fmt.Sprintf("failed to associate floating ip to vm, exceeded maximum retry count %d, err = %s", maxRetryCnt, err))
		}
	}

	return true, publicIP.FloatingIP, nil
}

// getServerStatus maps a Nova server status, plus its task_state, to a Spider VM status.
// While a server is being deleted, Nova keeps the previous status (e.g. ACTIVE) with
// task_state 'deleting' and then reports DELETED / SOFT_DELETED, so these map to Terminating/Terminated.
func getServerStatus(status string, taskState string) irs.VMStatus {
	if strings.EqualFold(taskState, "deleting") || strings.EqualFold(taskState, "soft-deleting") {
		return irs.Terminating
	}
	return getVmStatus(status)
}

func getVmStatus(vmStatus string) irs.VMStatus {
	var resultStatus string
	switch strings.ToLower(vmStatus) {
	case "build":
		resultStatus = "Creating"
	case "active":
		resultStatus = "Running"
	case "shutoff":
		resultStatus = "Suspended"
	case "reboot", "hard_reboot":
		resultStatus = "Rebooting"
	case "deleted", "soft_deleted":
		resultStatus = "Terminated"
	default: // "error" and unmapped statuses (the empty 'case "error":' used to return "")
		resultStatus = "Failed"
	}
	return irs.VMStatus(resultStatus)
}

func getAvailabilityZoneFromAPI(computeClient *gophercloud.ServiceClient, serverID string) (string, error) {
	var r struct {
		Server struct {
			Zone string `json:"OS-EXT-AZ:availability_zone"`
		} `json:"server"`
	}
	if _, err := computeClient.Get(context.TODO(), computeClient.ServiceURL("servers", serverID), &r, nil); err != nil {
		return "", err
	}
	if r.Server.Zone == "" {
		return "", fmt.Errorf("availability zone not found")
	}
	return r.Server.Zone, nil
}

func (vmHandler *OpenStackVMHandler) mappingServerInfo(server servers.Server) irs.VMInfo {
	iid := irs.IID{
		NameId:   server.Name,
		SystemId: server.ID,
	}

	// Get Default VM Info
	vmInfo := irs.VMInfo{
		IId: iid,
		Region: irs.RegionInfo{
			Region: vmHandler.Region.Region,
		},

		//VMUserId:          server.UserID,
		//VMUserPasswd:      server.AdminPass,
		KeyValueList:      nil,
		SecurityGroupIIds: nil,
	}

	zone, err := getAvailabilityZoneFromAPI(vmHandler.ComputeClient, server.ID)
	if err != nil {
		cblogger.Warn(err)
	}
	if zone != "" {
		vmInfo.Region.Zone = zone
	} else if vmHandler.Region.TargetZone != "" {
		vmInfo.Region.Zone = vmHandler.Region.TargetZone
	} else {
		vmInfo.Region.Zone = vmHandler.Region.Zone
	}

	OSType, err := getOSTypeByServer(server)
	if err == nil {
		if OSType == irs.WINDOWS {
			vmInfo.VMUserId = WindowBaseUser
		} else {
			vmInfo.VMUserId = SSHDefaultUser
			vmInfo.KeyPairIId = irs.IID{
				NameId:   server.KeyName,
				SystemId: server.KeyName,
			}
		}
	}
	if !server.Created.IsZero() {
		vmInfo.StartTime = server.Created.Local()
	}
	for key, value := range server.Metadata {
		if key == "imagekey" {
			imageInfo := irs.IID{
				NameId: value,
			}
			image, err := getRawImage(imageInfo, vmHandler.ImageClient)
			if err == nil {
				imageInfo.SystemId = image.ID
			}
			vmInfo.ImageIId = imageInfo
		}
	}

	// Sub-lookup failures other than not found are reported in the KeyValueList (vmLookupErrorKey).
	var partErrs []string

	// VM DiskSize Custom
	if len(server.AttachedVolumes) > 0 && vmHandler.VolumeClient != nil {
		var dataDisks []irs.IID
		allVolume, err := getAllVolumeByServerAttachedVolume(server.AttachedVolumes, vmHandler.VolumeClient)
		if err != nil {
			partErrs = append(partErrs, "failed to get the attached volumes: "+err.Error())
		} else {
			for _, vol := range allVolume {
				if vol.Bootable == "true" {
					vmInfo.RootDiskSizeGiB = strconv.Itoa(vol.Size)
					if vol.VolumeType != "" {
						vmInfo.RootDiskType = vol.VolumeType
					}
					for _, att := range vol.Attachments {
						if att.ServerID == server.ID {
							vmInfo.RootDeviceName = att.Device
						}
					}
				} else {
					dataDisks = append(dataDisks, irs.IID{NameId: vol.Name, SystemId: vol.ID})
				}
			}
			vmInfo.DataDiskIIDs = dataDisks
		}
	}

	flavorId, ok := server.Flavor["id"].(string)
	if ok {
		flavor, err := flavors.Get(context.TODO(), vmHandler.ComputeClient, flavorId).Extract()
		if err != nil && !isNotFoundErr(err) {
			partErrs = append(partErrs, fmt.Sprintf("failed to get the flavor %s: %v", flavorId, err))
		}
		if err == nil && flavor != nil {
			vmInfo.VMSpecName = flavor.Name
			if vmInfo.RootDiskSizeGiB == "" {
				vmInfo.RootDiskSizeGiB = strconv.Itoa(flavor.Disk)
			}
		}
	}

	if len(server.SecurityGroups) != 0 {
		sgIdByName := map[string]string{}
		if pages, err := secgroups.List(vmHandler.ComputeClient).AllPages(context.TODO()); err != nil {
			cblogger.Errorf("failed to list security groups for VM %s: %v", server.ID, err)
			partErrs = append(partErrs, "failed to list the security groups: "+err.Error())
		} else if sgList, err := secgroups.ExtractSecurityGroups(pages); err != nil {
			cblogger.Errorf("failed to extract security groups for VM %s: %v", server.ID, err)
			partErrs = append(partErrs, "failed to read the security groups: "+err.Error())
		} else {
			for _, sg := range sgList {
				sgIdByName[sg.Name] = sg.ID
			}
		}
		securityGroupIdArr := make([]irs.IID, len(server.SecurityGroups))
		for i, secGroupMap := range server.SecurityGroups {
			secGroupName, _ := secGroupMap["name"].(string)
			securityGroupIdArr[i] = irs.IID{NameId: secGroupName, SystemId: sgIdByName[secGroupName]}
		}
		vmInfo.SecurityGroupIIds = securityGroupIdArr
	}

	for k, subnet := range server.Addresses {
		vmInfo.VpcIID.NameId = k
		network, _ := GetNetworkByName(vmHandler.NetworkClient, vmInfo.VpcIID.NameId)
		if network != nil {
			vmInfo.VpcIID.SystemId = network.ID
		}
		addrs, _ := subnet.([]interface{})
		for _, addr := range addrs {
			addrMap, _ := addr.(map[string]interface{}) // a nil map reads as empty
			ip, _ := addrMap["addr"].(string)
			if addrMap["OS-EXT-IPS:type"] == "floating" {
				vmInfo.PublicIP = ip
			}
			if addrMap["OS-EXT-IPS:type"] == "fixed" {
				vmInfo.PrivateIP = ip
			}
		}
	}

	// Subnet and Network Interface info - use attachinterfaces to get real NIC info
	{
		pager := attachinterfaces.List(vmHandler.ComputeClient, server.ID)
		allPages, err := pager.AllPages(context.TODO())
		if err != nil && !isNotFoundErr(err) {
			partErrs = append(partErrs, "failed to list the network interfaces: "+err.Error())
		}
		if err == nil {
			ifaces, err := attachinterfaces.ExtractInterfaces(allPages)
			if err == nil {
				// Sort: original VM NICs (port name == port UUID = not Spider-named) first.
				// OpenStack may return newly hot-attached NICs first, mis-indexing NIC[0].
				// Resolve port names upfront so we can sort before processing.
				uuidRe := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
				ifaceNames := make([]string, len(ifaces))
				for i, iface := range ifaces {
					name := iface.PortID
					if p, pErr := ports.Get(context.TODO(), vmHandler.NetworkClient, iface.PortID).Extract(); pErr == nil && p.Name != "" {
						name = p.Name
					}
					ifaceNames[i] = name
				}
				// Sort the interfaces and their names together: sorting ifaces alone left ifaceNames
				// in the old order, so the comparator and the NIC NameIds used mismatched names.
				type namedIface struct {
					iface attachinterfaces.Interface
					name  string
				}
				pairs := make([]namedIface, len(ifaces))
				for i := range ifaces {
					pairs[i] = namedIface{iface: ifaces[i], name: ifaceNames[i]}
				}
				sort.SliceStable(pairs, func(i, j int) bool {
					// UUID-named ports (original VM NICs) sort before Spider-named ports (hot-attached).
					iIsUUID := uuidRe.MatchString(pairs[i].name)
					jIsUUID := uuidRe.MatchString(pairs[j].name)
					if iIsUUID != jIsUUID {
						return iIsUUID // original NIC first
					}
					return pairs[i].name < pairs[j].name // stable tie-break
				})
				for i := range pairs {
					ifaces[i] = pairs[i].iface
					ifaceNames[i] = pairs[i].name
				}
				var vmNICs []irs.VMNICInfo
				var allPrivateIPs []string
				var allPublicIPs []string
				for idx, iface := range ifaces {
					nicNameId := ifaceNames[idx]
					nicInfo := irs.VMNICInfo{
						DeviceIndex: idx,
						IId:         irs.IID{NameId: nicNameId, SystemId: iface.PortID},
						MACAddress:  iface.MACAddr,
					}
					// SubnetIID from first FixedIP
					if len(iface.FixedIPs) > 0 {
						subnetID := iface.FixedIPs[0].SubnetID
						nicInfo.SubnetIID = irs.IID{SystemId: subnetID}
						sub, _ := GetSubnetByID(vmHandler.NetworkClient, subnetID)
						if sub != nil {
							nicInfo.SubnetIID.NameId = sub.Name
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
					if idx == 0 && len(privateIPs) > 0 {
						vmInfo.PrivateIP = privateIPs[0]
						vmInfo.NetworkInterface = nicNameId
					}
					// PublicIPs via floating IP list filtered by PortID
					floatingPager, ferr := layer3floatingips.List(vmHandler.NetworkClient, layer3floatingips.ListOpts{PortID: iface.PortID}).AllPages(context.TODO())
					if ferr == nil {
						fips, ferr2 := layer3floatingips.ExtractFloatingIPs(floatingPager)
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

	osPlatform, err := getOSTypeByServer(server)
	if err == nil {
		vmInfo.Platform = osPlatform
	}
	if vmInfo.PublicIP != "" {
		if osPlatform == irs.WINDOWS {
			vmInfo.AccessPoint = fmt.Sprintf("%s:%s", vmInfo.PublicIP, "3389")
		} else {
			vmInfo.AccessPoint = fmt.Sprintf("%s:%s", vmInfo.PublicIP, "22")
		}
	}

	tagHandler := OpenStackTagHandler{
		CredentialInfo: vmHandler.CredentialInfo,
		IdentityClient: vmHandler.IdentityClient,
		ComputeClient:  vmHandler.ComputeClient,
		NetworkClient:  vmHandler.NetworkClient,
		NLBClient:      vmHandler.NLBClient,
	}

	tags, err := tagHandler.ListTag(irs.VM, iid)
	if err == nil {
		vmInfo.TagList = tags
	} else {
		cblogger.Warn("Failed to get VM tags. err = " + err.Error())
	}

	vmInfo.KeyValueList = irs.StructToKeyValueList(server)
	if len(partErrs) > 0 {
		vmInfo.KeyValueList = append(vmInfo.KeyValueList, irs.KeyValue{Key: vmLookupErrorKey, Value: strings.Join(partErrs, "; ")})
	}

	return vmInfo
}

// vmLookupErrorKey is the KeyValueList key set on a VM whose sub-resources could not be read.
const vmLookupErrorKey = "LookupError"

func inc(ip net.IP) {
	for j := len(ip) - 1; j >= 0; j-- {
		ip[j]++
		if ip[j] > 0 {
			break
		}
	}
}

func Hosts(cidr string) ([]string, error) {
	ip, ipnet, err := net.ParseCIDR(cidr)
	if err != nil {
		return nil, err
	}
	var ips []string
	for ip := ip.Mask(ipnet.Mask); ipnet.Contains(ip); inc(ip) {
		ips = append(ips, ip.String())
	}
	// remove network address and broadcast address and gateway, dhcp
	if ips != nil && len(ips) > 3 {
		return ips[3 : len(ips)-1], nil
	}
	return nil, errors.New("Not Exist Available IPs")
}

func difference(a, b []string) []string {
	mb := make(map[string]struct{}, len(b))
	for _, x := range b {
		mb[x] = struct{}{}
	}
	var diff []string
	for _, x := range a {
		if _, found := mb[x]; !found {
			diff = append(diff, x)
		}
	}
	return diff
}

func (vmHandler *OpenStackVMHandler) availableFixedIP(subnetIId irs.IID) (string, error) {
	if subnetIId.SystemId == "" {
		return "", errors.New(fmt.Sprintf("Failed to Create SubnetIP err = invalid subnetIId"))
	}
	subnet, err := subnets.Get(context.TODO(), vmHandler.NetworkClient, subnetIId.SystemId).Extract()
	if err != nil {
		return "", errors.New(fmt.Sprintf("Failed to Create SubnetIP err = %s", err))
	}

	pager, err := servers.List(vmHandler.ComputeClient, nil).AllPages(context.TODO())
	if err != nil {
		return "", errors.New(fmt.Sprintf("Failed to Create SubnetIP err = %s", err))
	}
	allVMList, err := servers.ExtractServers(pager)
	if err != nil {
		return "", errors.New(fmt.Sprintf("Failed to Create SubnetIP err = %s", err))
	}
	//vms, err := vmHandler.ListVM()
	if err != nil {
		return "", errors.New(fmt.Sprintf("Failed to Create SubnetIP err = %s", err))
	}
	subnetIps, err := Hosts(subnet.CIDR)
	if err != nil {
		return "", errors.New(fmt.Sprintf("Failed to Create SubnetIP err = %s", err))
	}
	var vmIps []string
	for _, vm := range allVMList {
		privateIP := ""
		for _, addrs := range vm.Addresses {
			addrList, _ := addrs.([]interface{})
			for _, addr := range addrList {
				addrMap, _ := addr.(map[string]interface{}) // a nil map reads as empty
				if addrMap["OS-EXT-IPS:type"] == "fixed" {
					privateIP, _ = addrMap["addr"].(string)
				}
			}
		}
		if privateIP != "" {
			vmIps = append(vmIps, privateIP)
		}

	}
	filteredIps := difference(subnetIps, vmIps)
	if len(filteredIps) > 0 {
		rand.Seed(time.Now().UnixNano())
		index := rand.Intn(len(filteredIps))
		return filteredIps[index], nil
	}
	return "", errors.New(fmt.Sprintf("Failed to Create SubnetIP err = Not Exist Available IPs"))
}

func (vmHandler *OpenStackVMHandler) vmCleaner(vmIId irs.IID, publicIP string) error {
	server, err := vmHandler.GetVM(vmIId)
	if err != nil {
		return err
	}

	if publicIP != "" {
		server.PublicIP = publicIP
	}

	if server.PublicIP != "" {
		// delete the PublicIP attached to the VM
		pager, err := layer3floatingips.List(vmHandler.NetworkClient, layer3floatingips.ListOpts{}).AllPages(context.TODO())
		if err != nil {
			return err
		}
		publicIPList, err := layer3floatingips.ExtractFloatingIPs(pager)
		if err != nil {
			return err
		}

		// search PublicIP by IP
		var publicIPId string
		for _, p := range publicIPList {
			if strings.EqualFold(server.PublicIP, p.FloatingIP) {
				publicIPId = p.ID
				break
			}
		}
		if publicIPId != "" {
			err := layer3floatingips.Delete(context.TODO(), vmHandler.NetworkClient, publicIPId).ExtractErr()
			if err != nil {
				return err
			}
		}
	}

	err = servers.Delete(context.TODO(), vmHandler.ComputeClient, server.IId.SystemId).ExtractErr()
	if err != nil {
		return err
	}

	// Wait until the VM is gone. Look it up by ID: the Name filter of servers.List is a regular
	// expression, so it also matches other VMs (e.g. "vm-1" matches "vm-10").
	// Every path is bounded by the deadline; lookup errors are retried until then.
	const terminateWaitTimeout = 5 * time.Minute
	const terminateWaitInterval = 2 * time.Second
	deadline := time.Now().Add(terminateWaitTimeout)
	var lastErr error
	for {
		rawServer, err := servers.Get(context.TODO(), vmHandler.ComputeClient, server.IId.SystemId).Extract()
		if err != nil {
			if isNotFoundError(err) {
				return nil
			}
			lastErr = err
		} else {
			lastErr = nil
			if status := strings.ToLower(rawServer.Status); status == "deleted" || status == "soft_deleted" {
				return nil
			}
		}

		if time.Now().After(deadline) {
			err := fmt.Errorf("the VM delete was requested, but the VM %s still exists after %v", server.IId.SystemId, terminateWaitTimeout)
			if lastErr != nil {
				err = fmt.Errorf("%v: last check error: %w", err, lastErr)
			}
			return err
		}
		time.Sleep(terminateWaitInterval)
	}
}

func (vmHandler *OpenStackVMHandler) getRawVM(vmIId irs.IID) (*servers.Server, error) {
	if !CheckIIDValidation(vmIId) {
		return nil, errors.New("invalid IID")
	}
	if vmIId.SystemId == "" {
		pager, err := servers.List(vmHandler.ComputeClient, nil).AllPages(context.TODO())
		if err != nil {
			return nil, err
		}
		rawServers, err := servers.ExtractServers(pager)
		if err != nil {
			return nil, err
		}
		for _, vm := range rawServers {
			if vm.Name == vmIId.NameId {
				return &vm, nil
			}
		}
		return nil, errors.New("not found vm")
	} else {
		return servers.Get(context.TODO(), vmHandler.ComputeClient, vmIId.SystemId).Extract()
	}
}

func notSupportRootDiskCustom(vmReqInfo irs.VMReqInfo) error {
	if vmReqInfo.RootDiskType != "" && strings.ToLower(vmReqInfo.RootDiskType) != "default" {
		return errors.New("OPENSTACK_CANNOT_CHANGE_ROOTDISKTYPE")
	}
	return nil
}

func getAllVolumeByServerAttachedVolume(attachedVolumes []servers.AttachedVolume, volumeClient *gophercloud.ServiceClient) (volumeList []volumes3.Volume, err error) {
	if volumeClient == nil {
		return make([]volumes3.Volume, 0), nil
	}
	volumeList = make([]volumes3.Volume, 0, len(attachedVolumes))
	for _, attachedVolume := range attachedVolumes {
		vol, err := getRawDisk(irs.IID{SystemId: attachedVolume.ID}, volumeClient)
		if isNotFoundErr(err) {
			// A volume can be gone while the server still lists it: leave it out.
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("volume %s: %w", attachedVolume.ID, err)
		}
		volumeList = append(volumeList, vol)
	}
	return volumeList, nil
}

func getOSTypeByServer(server servers.Server) (irs.Platform, error) {
	value, exist := server.Metadata["os_type"]
	if !exist {
		return irs.LINUX_UNIX, nil
	}
	if value == "windows" {
		return irs.WINDOWS, nil
	}
	return irs.LINUX_UNIX, nil
}

func getPassword(server servers.Server) (string, error) {
	pw, exist := server.Metadata["admin_pass"]
	if exist {
		return pw, nil
	}
	return "", errors.New("failed get password err = password information not found")
}

func checkWindowVMReqInfo(vmReqInfo irs.VMReqInfo) error {
	//if len(vmReqInfo.IId.NameId) > 15 {
	//	return errors.New("for Windows, VM's computeName cannot exceed 15 characters")
	//}
	// https://learn.microsoft.com/ko-KR/troubleshoot/windows-server/identity/naming-conventions-for-computer-domain-site-ou
	matchCase, _ := regexp.MatchString(`[\/?:|*<>\\\"]+`, vmReqInfo.IId.NameId)
	if matchCase {
		return errors.New("for Windows, VM's computeName contains unacceptable special characters")
	}
	if vmReqInfo.VMUserId != WindowBaseUser {
		return errors.New("for Windows, the userId only provides Administrator")
	}
	// password
	err := cdcom.ValidateWindowsPassword(vmReqInfo.VMUserPasswd)
	if err != nil {
		return err
	}
	//if vmReqInfo.KeyPairIID.NameId != "" || vmReqInfo.KeyPairIID.SystemId != "" {
	//	return errors.New("for Windows, SSH key login method is not supported")
	//}
	return nil
}

func linuxServerCreatOptConvertKeyPairWrapping(baseServerCreateOpt servers.CreateOpts, keyPairIID irs.IID, userData string, skipDefaultUserSetup bool, computeClient *gophercloud.ServiceClient) (keypairs.CreateOptsExt, error) {
	keyPair, err := GetRawKey(computeClient, keyPairIID)
	if err != nil {
		return keypairs.CreateOptsExt{}, err
	}
	var fileStr string
	if skipDefaultUserSetup {
		// No CB-Spider script: the VM keeps the image's native account; the KeyPair is injected
		// natively through key_name. UserData is passed as-is (may be empty).
		fileStr = userData
	} else if userData != "" {
		// the user's script replaces the cb-user template (the template is not needed)
		fileStr = userData
	} else {
		rootPath := os.Getenv("CBSPIDER_ROOT")
		fileData, err := ioutil.ReadFile(rootPath + "/cloud-driver-libs/.cloud-init-openstack/cloud-init")
		if err != nil {
			return keypairs.CreateOptsExt{}, err
		}
		fileStr = string(fileData)
		fileStr = strings.ReplaceAll(fileStr, "{{username}}", SSHDefaultUser)
		fileStr = strings.ReplaceAll(fileStr, "{{public_key}}", keyPair.PublicKey)
	}

	if fileStr != "" {
		baseServerCreateOpt.UserData = []byte(fileStr)
	}
	createOptsExt := keypairs.CreateOptsExt{
		KeyName: keyPair.Name,
	}
	createOptsExt.CreateOptsBuilder = baseServerCreateOpt
	return createOptsExt, nil
}

func createBlockDeviceSet(imageUUID string, diskSize string) (servers.BlockDevice, error) {
	volumeSize, err := strconv.Atoi(diskSize)
	if err != nil {
		return servers.BlockDevice{}, errors.New(fmt.Sprintf("Invalid RootDiskSize"))
	}
	return servers.BlockDevice{
		UUID:                imageUUID,
		SourceType:          servers.SourceImage,
		VolumeSize:          volumeSize,
		DestinationType:     servers.DestinationVolume,
		DeleteOnTermination: true,
	}, nil
}

func severCreatePublicImageLinuxOS(baseServerCreateOpt servers.CreateOpts, vmReqInfo irs.VMReqInfo, vmSpec flavors.Flavor, VolumeClient *gophercloud.ServiceClient, computeClient *gophercloud.ServiceClient) (servers.Server, error) {
	imageID := vmReqInfo.ImageIID.SystemId
	baseServerCreateOpt.ImageRef = imageID
	baseServerCreateOpt.Metadata = map[string]string{
		"imagekey": imageID,
		"os_type":  "linux",
	}

	if !(vmReqInfo.RootDiskSizeGiB == "" || vmReqInfo.RootDiskSizeGiB == "default") {
		if VolumeClient == nil {
			// disk size changed && vmHandler.VolumeClient == nil
			return servers.Server{}, errors.New(fmt.Sprintf("this Openstack cannot provide VolumeClient. RootDiskSize cannot be changed"))
		}
		rootBlockDeviceSet, err := createBlockDeviceSet(imageID, vmReqInfo.RootDiskSizeGiB)
		if err != nil {
			return servers.Server{}, err
		}
		blockDeviceSet := []servers.BlockDevice{
			rootBlockDeviceSet,
		}
		// Linux
		baseServerCreateOpt.BlockDevice = blockDeviceSet
		createOptsExt, err := linuxServerCreatOptConvertKeyPairWrapping(baseServerCreateOpt, vmReqInfo.KeyPairIID, vmReqInfo.UserData, vmReqInfo.SkipDefaultUserSetup, computeClient)
		if err != nil {
			return servers.Server{}, err
		}
		server, err := servers.Create(context.TODO(), computeClient, createOptsExt, nil).Extract()
		if err != nil {
			return servers.Server{}, err
		}
		return *server, nil
	} else {
		// disk size unchanged
		if VolumeClient == nil { // disk size unchanged && VolumeClient == nil
			createOptsExt, err := linuxServerCreatOptConvertKeyPairWrapping(baseServerCreateOpt, vmReqInfo.KeyPairIID, vmReqInfo.UserData, vmReqInfo.SkipDefaultUserSetup, computeClient)
			if err != nil {
				return servers.Server{}, err
			}
			server, err := servers.Create(context.TODO(), computeClient, createOptsExt, nil).Extract()
			if err != nil {
				return servers.Server{}, err
			}
			return *server, nil
		} else { // disk size unchanged && VolumeClient != nil
			rootBlockDeviceSet, err := createBlockDeviceSet(imageID, strconv.Itoa(vmSpec.Disk))
			if err != nil {
				return servers.Server{}, err
			}
			blockDeviceSet := []servers.BlockDevice{
				rootBlockDeviceSet,
			}
			baseServerCreateOpt.BlockDevice = blockDeviceSet
			createOptsExt, err := linuxServerCreatOptConvertKeyPairWrapping(baseServerCreateOpt, vmReqInfo.KeyPairIID, vmReqInfo.UserData, vmReqInfo.SkipDefaultUserSetup, computeClient)
			if err != nil {
				return servers.Server{}, err
			}
			server, err := servers.Create(context.TODO(), computeClient, createOptsExt, nil).Extract()
			if err != nil {
				return servers.Server{}, err
			}
			return *server, nil
		}
	}

}

func severCreatePublicImageWindowOS(baseServerCreateOpt servers.CreateOpts, vmReqInfo irs.VMReqInfo, vmSpec flavors.Flavor, VolumeClient *gophercloud.ServiceClient, computeClient *gophercloud.ServiceClient) (servers.Server, error) {
	err := checkWindowVMReqInfo(vmReqInfo)
	if err != nil {
		return servers.Server{}, err
	}
	imageID := vmReqInfo.ImageIID.SystemId
	baseServerCreateOpt.ImageRef = imageID
	baseServerCreateOpt.Metadata = map[string]string{
		"imagekey":   imageID,
		"admin_pass": vmReqInfo.VMUserPasswd,
		// os_type "windows" is a fixed value; keep it static in case irs.Platform values change
		"os_type": "windows",
	}
	// disk size changed
	if !(vmReqInfo.RootDiskSizeGiB == "" || vmReqInfo.RootDiskSizeGiB == "default") {
		if VolumeClient == nil {
			// disk size changed && vmHandler.VolumeClient == nil
			return servers.Server{}, errors.New(fmt.Sprintf("this Openstack cannot provide VolumeClient. RootDiskSize cannot be changed"))
		}
		rootBlockDeviceSet, err := createBlockDeviceSet(imageID, vmReqInfo.RootDiskSizeGiB)
		if err != nil {
			return servers.Server{}, err
		}
		blockDeviceSet := []servers.BlockDevice{
			rootBlockDeviceSet,
		}
		// Window
		baseServerCreateOpt.BlockDevice = blockDeviceSet
		server, err := servers.Create(context.TODO(), computeClient, baseServerCreateOpt, nil).Extract()
		if err != nil {
			return servers.Server{}, err
		}
		return *server, nil
	} else {
		// disk size unchanged
		if VolumeClient == nil { // disk size unchanged && VolumeClient == nil
			server, err := servers.Create(context.TODO(), computeClient, baseServerCreateOpt, nil).Extract()
			if err != nil {
				return servers.Server{}, err
			}
			return *server, nil
		} else { // disk size unchanged && VolumeClient != nil
			rootBlockDeviceSet, err := createBlockDeviceSet(imageID, strconv.Itoa(vmSpec.Disk))
			if err != nil {
				return servers.Server{}, err
			}
			blockDeviceSet := []servers.BlockDevice{
				rootBlockDeviceSet,
			}
			baseServerCreateOpt.BlockDevice = blockDeviceSet
			server, err := servers.Create(context.TODO(), computeClient, baseServerCreateOpt, nil).Extract()
			if err != nil {
				return servers.Server{}, err
			}
			return *server, nil
		}
	}
}

func severCreateMyImageWindowOS(baseServerCreateOpt servers.CreateOpts, vmReqInfo irs.VMReqInfo, VolumeClient *gophercloud.ServiceClient, imageClient *gophercloud.ServiceClient, ComputeClient *gophercloud.ServiceClient) (servers.Server, error) {
	err := checkWindowVMReqInfo(vmReqInfo)
	if err != nil {
		return servers.Server{}, err
	}
	image, err := getRawSnapshot(vmReqInfo.ImageIID, imageClient)
	if err != nil {
		return servers.Server{}, err
	}
	baseServerCreateOpt.ImageRef = image.ID
	baseServerCreateOpt.Metadata = map[string]string{
		"imagekey": image.ID,
		// os_type "windows" is a fixed value; keep it static in case irs.Platform values change
		"os_type":    "windows",
		"admin_pass": vmReqInfo.VMUserPasswd,
	}
	_, exist := image.Metadata["block_device_mapping"]
	if exist && VolumeClient == nil {
		return servers.Server{}, errors.New(fmt.Sprintf("Failed to startVM err = this Openstack cannot provide VolumeClient. BlockDevice information is located within the snapshot."))
	}
	server, err := servers.Create(context.TODO(), ComputeClient, baseServerCreateOpt, nil).Extract()
	if err != nil {
		return servers.Server{}, err
	}
	return *server, err
}

func severCreateMyImageLinuxOS(baseServerCreateOpt servers.CreateOpts, vmReqInfo irs.VMReqInfo, volumeClient *gophercloud.ServiceClient, imageClient *gophercloud.ServiceClient, computeClient *gophercloud.ServiceClient) (servers.Server, error) {
	image, err := getRawSnapshot(vmReqInfo.ImageIID, imageClient)
	if err != nil {
		return servers.Server{}, errors.New(fmt.Sprintf("failed to get image, err : %s", err))
	}
	baseServerCreateOpt.ImageRef = image.ID
	baseServerCreateOpt.Metadata = map[string]string{
		"imagekey": image.ID,
		"os_type":  "linux",
	}
	// snapshot block_device_mapping Check (volumeClient)
	_, exist := image.Metadata["block_device_mapping"]
	if exist && volumeClient == nil {
		return servers.Server{}, errors.New(fmt.Sprintf("Failed to startVM err = this Openstack cannot provide VolumeClient. BlockDevice information is located within the snapshot."))
	}

	createOptsExt, err := linuxServerCreatOptConvertKeyPairWrapping(baseServerCreateOpt, vmReqInfo.KeyPairIID, vmReqInfo.UserData, vmReqInfo.SkipDefaultUserSetup, computeClient)
	server, err := servers.Create(context.TODO(), computeClient, createOptsExt, nil).Extract()
	if err != nil {
		return servers.Server{}, err
	}
	return *server, err
}

func (vmHandler *OpenStackVMHandler) ListIID() ([]*irs.IID, error) {
	cblogger.Info("Cloud driver: called ListIID()!!")
	hiscallInfo := GetCallLogScheme(vmHandler.ComputeClient.IdentityEndpoint, call.VM, VM, "ListIID()")

	start := call.Start()

	var iidList []*irs.IID

	allPages, err := servers.List(vmHandler.ComputeClient, servers.ListOpts{}).AllPages(context.TODO())
	if err != nil {
		newErr := fmt.Errorf("Failed to Get vm information from Openstack!! : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(hiscallInfo, newErr)
		return make([]*irs.IID, 0), newErr

	}

	allServers, err := servers.ExtractServers(allPages)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get vm List from Openstack!! : [%v] ", err)
		cblogger.Error(newErr.Error())
		LoggingError(hiscallInfo, newErr)
		return make([]*irs.IID, 0), newErr
	}

	for _, server := range allServers {
		var iid irs.IID
		iid.NameId = server.Name
		iid.SystemId = server.ID

		iidList = append(iidList, &iid)
	}

	LoggingInfo(hiscallInfo, start)

	return iidList, nil
}

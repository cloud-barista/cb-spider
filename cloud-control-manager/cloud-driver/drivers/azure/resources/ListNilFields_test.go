package resources

import (
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v8"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/network/armnetwork/v9"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func testStrPtr(s string) *string { return &s }

// TestMappingServerInfoWithoutOptionalFields checks that a VM without a hardware profile,
// image reference, network profile or OS profile (e.g. created from an attached OS disk) is mapped.
func TestMappingServerInfoWithoutOptionalFields(t *testing.T) {
	windows := armcompute.OperatingSystemTypesWindows
	vm := armcompute.VirtualMachine{
		Name:     testStrPtr("vm-1"),
		ID:       testStrPtr("/subscriptions/s/resourceGroups/rg/providers/Microsoft.Compute/virtualMachines/vm-1"),
		Location: testStrPtr("koreacentral"),
		Properties: &armcompute.VirtualMachineProperties{
			StorageProfile: &armcompute.StorageProfile{OSDisk: &armcompute.OSDisk{OSType: &windows}},
		},
	}
	info := (&AzureVMHandler{}).mappingServerInfo(vm)
	if info.IId.NameId != "vm-1" || info.VMSpecName != "" || info.ImageIId.SystemId != "" {
		t.Errorf("mapped = %+v, spec %q, image %+v", info.IId, info.VMSpecName, info.ImageIId)
	}
	if getOSTypeByVM(vm) != irs.WINDOWS {
		t.Errorf("OS type = %v, want WINDOWS from the OS disk", getOSTypeByVM(vm))
	}

	// No properties at all
	info = (&AzureVMHandler{}).mappingServerInfo(armcompute.VirtualMachine{Name: testStrPtr("vm-2")})
	if info.IId.NameId != "vm-2" {
		t.Errorf("mapped = %+v", info.IId)
	}
}

// TestSetterMyImageInfoWithoutSourceVM checks that an image made from a disk or snapshot is mapped.
func TestSetterMyImageInfoWithoutSourceVM(t *testing.T) {
	succeeded := "Succeeded"
	info, err := setterMyImageInfo(&armcompute.Image{
		Name:       testStrPtr("img-1"),
		ID:         testStrPtr("/subscriptions/s/resourceGroups/rg/providers/Microsoft.Compute/images/img-1"),
		Properties: &armcompute.ImageProperties{ProvisioningState: &succeeded},
	}, idrv.CredentialInfo{}, idrv.RegionInfo{Region: "rg"})
	if err != nil {
		t.Fatalf("setterMyImageInfo failed: %v", err)
	}
	if info.IId.NameId != "img-1" || info.SourceVM.SystemId != "" || info.Status != irs.MyImageAvailable {
		t.Errorf("image = %+v, source VM %+v, status %v", info.IId, info.SourceVM, info.Status)
	}
}

// TestSetterKeyWithoutPublicKey checks that an SSH key resource without a key yet is listed.
func TestSetterKeyWithoutPublicKey(t *testing.T) {
	info, err := (&AzureKeyPairHandler{}).setterKey(&armcompute.SSHPublicKeyResource{
		Name: testStrPtr("key-1"),
		ID:   testStrPtr("/subscriptions/s/resourceGroups/rg/providers/Microsoft.Compute/sshPublicKeys/key-1"),
	}, "")
	if err != nil {
		t.Fatalf("setterKey failed: %v", err)
	}
	if info.IId.NameId != "key-1" || info.PublicKey != "" {
		t.Errorf("key = %+v, public key %q", info.IId, info.PublicKey)
	}
}

// TestBackendAddressVNetIDSkipsNICAddresses checks that a backend address that refers to a NIC
// IP configuration (no virtual network) does not panic.
func TestBackendAddressVNetIDSkipsNICAddresses(t *testing.T) {
	addresses := []*armnetwork.LoadBalancerBackendAddress{
		nil,
		{Properties: &armnetwork.LoadBalancerBackendAddressPropertiesFormat{}},
		{Properties: &armnetwork.LoadBalancerBackendAddressPropertiesFormat{VirtualNetwork: &armnetwork.SubResource{ID: testStrPtr("vnet-1")}}},
	}
	if got := azureBackendAddressVNetID(addresses); got != "vnet-1" {
		t.Errorf("VNet ID = %q, want vnet-1", got)
	}
	if got := azureBackendAddressVNetID(addresses[:2]); got != "" {
		t.Errorf("VNet ID = %q, want empty", got)
	}
}

// TestSetterDiskInfoWithoutOptionalFields checks that a disk without SKU name, disk state,
// creation time or zone is mapped, and that a disk without a name or ID gives an error.
func TestSetterDiskInfoWithoutOptionalFields(t *testing.T) {
	succeeded := "Succeeded"
	disk := &armcompute.Disk{
		Name:       testStrPtr("disk-1"),
		ID:         testStrPtr("/subscriptions/s/resourceGroups/rg/providers/Microsoft.Compute/disks/disk-1"),
		SKU:        &armcompute.DiskSKU{},
		Zones:      []*string{nil},
		Properties: &armcompute.DiskProperties{ProvisioningState: &succeeded},
	}
	info, err := setterDiskInfo(disk)
	if err != nil {
		t.Fatalf("setterDiskInfo() error = %v", err)
	}
	if info.IId.NameId != "disk-1" || info.Status != irs.DiskAttached {
		t.Errorf("setterDiskInfo() = %+v", info)
	}
	if _, err := setterDiskInfo(&armcompute.Disk{}); err == nil {
		t.Error("setterDiskInfo() of a disk without a name gave no error")
	}
}

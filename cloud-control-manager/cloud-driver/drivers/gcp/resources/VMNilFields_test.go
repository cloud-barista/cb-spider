package resources

import (
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"google.golang.org/api/compute/v1"
)

// TestMappingServerInfoWithoutNICOrDisk checks that an instance without a network interface
// or a boot disk is mapped, with a LookupError for the missing boot disk, instead of panicking.
func TestMappingServerInfoWithoutNICOrDisk(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	info := (&GCPVMHandler{}).mappingServerInfo(&compute.Instance{
		Name:        "vm-1",
		Zone:        "https://x/projects/p/zones/r-a",
		MachineType: "https://x/projects/p/zones/r-a/machineTypes/e2-small",
	})
	if info.IId.NameId != "vm-1" || info.PrivateIP != "" || info.RootDeviceName != "" || info.VMSpecName != "e2-small" {
		t.Errorf("mapped = %+v, private IP %q, root device %q, spec %q", info.IId, info.PrivateIP, info.RootDeviceName, info.VMSpecName)
	}
	lookupErr := ""
	for _, kv := range info.KeyValueList {
		if kv.Key == vmLookupErrorKey {
			lookupErr = kv.Value
		}
	}
	if !strings.Contains(lookupErr, "no boot disk") {
		t.Errorf("%s = %q, want the missing boot disk", vmLookupErrorKey, lookupErr)
	}
}

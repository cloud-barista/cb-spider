package resources

import (
	"testing"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
)

func TestIbmGpuMemoryGiB(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value vpcv1.InstanceProfileGpuMemoryIntf
		want  string
	}{
		{"fixed", &vpcv1.InstanceProfileGpuMemory{Type: core.StringPtr("fixed"), Value: core.Int64Ptr(48)}, "48"},
		{"fixed type", &vpcv1.InstanceProfileGpuMemoryFixed{Value: core.Int64Ptr(80)}, "80"},
		{"range default", &vpcv1.InstanceProfileGpuMemoryRange{Default: core.Int64Ptr(16)}, "16"},
		{"dependent", &vpcv1.InstanceProfileGpuMemoryDependent{Type: core.StringPtr("dependent")}, "0"},
	} {
		if got := ibmGpuMemoryGiB(tc.value); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	for _, tc := range []struct{ count, mem, want string }{{"2", "48", "96"}, {"-1", "48", "-1"}, {"8", "0", "0"}} {
		if got := ibmTotalGpuMemoryGiB(tc.count, tc.mem); got != tc.want {
			t.Errorf("total %s x %s: got %q, want %q", tc.count, tc.mem, got, tc.want)
		}
	}
}

func TestIbmSetVmSpecInfoGpuMemory(t *testing.T) {
	profile := vpcv1.InstanceProfile{Name: core.StringPtr("gx3-48x240x2l40s"),
		GpuMemory: &vpcv1.InstanceProfileGpuMemory{Type: core.StringPtr("fixed"), Value: core.Int64Ptr(48)}}
	spec, err := setVmSpecInfo(profile, "au-syd")
	if err != nil || len(spec.Gpu) != 1 || spec.Gpu[0].MemSizeGiB != "48" || spec.Gpu[0].TotalMemSizeGiB != "96" {
		t.Errorf("got %+v err %v, want 48/96", spec.Gpu, err)
	}
}

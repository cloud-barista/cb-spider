package resources

import "testing"

func TestFillVMSpecGpuMemSizeGB(t *testing.T) {
	spec := &VMSpecInfo{
		Gpu:         []GpuInfo{{Count: "8", MemSizeGiB: "40", TotalMemSizeGiB: "320"}, {Count: "1", MemSizeGiB: "0"}},
		Accelerator: []AcceleratorInfo{{Type: AcceleratorGPU, Count: "1", MemSizeGiB: "16", TotalMemSizeGiB: "-1"}},
	}
	FillVMSpecGpuMemSizeGB(spec)
	for _, tc := range []struct{ name, gotGB, gotGiB, wantGB, wantGiB string }{
		{"gpu0 mem", spec.Gpu[0].MemSizeGB, spec.Gpu[0].MemSizeGiB, "43", "40"},
		{"gpu0 total", spec.Gpu[0].TotalMemSizeGB, spec.Gpu[0].TotalMemSizeGiB, "344", "320"},
		{"gpu1 mem zero", spec.Gpu[1].MemSizeGB, spec.Gpu[1].MemSizeGiB, "0", "0"},
		{"gpu1 total empty", spec.Gpu[1].TotalMemSizeGB, spec.Gpu[1].TotalMemSizeGiB, "-1", "-1"},
		{"acc mem", spec.Accelerator[0].MemSizeGB, spec.Accelerator[0].MemSizeGiB, "17", "16"},
		{"acc total unknown", spec.Accelerator[0].TotalMemSizeGB, spec.Accelerator[0].TotalMemSizeGiB, "-1", "-1"},
	} {
		if tc.gotGB != tc.wantGB || tc.gotGiB != tc.wantGiB {
			t.Errorf("%s: GB %q GiB %q, want %q and %q", tc.name, tc.gotGB, tc.gotGiB, tc.wantGB, tc.wantGiB)
		}
	}
	FillVMSpecGpuMemSizeGB(nil)
}

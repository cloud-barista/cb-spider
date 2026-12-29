package resources

import "testing"

func TestConvertDiskSizeGiBToGB(t *testing.T) {
	for _, tc := range []struct{ gib, want string }{
		{"8", "9"}, {"10", "11"}, {"20", "21"}, {"30", "32"}, {"75", "81"}, {"440", "472"},
		{"0", "0"}, {"-1", "-1"}, {"", "-1"}, {"abc", "-1"}, {"-5", "-1"},
	} {
		if got := ConvertDiskSizeGiBToGB(tc.gib); got != tc.want {
			t.Errorf("ConvertDiskSizeGiBToGB(%q) = %q, want %q", tc.gib, got, tc.want)
		}
	}
}

func TestFillDiskSizeGB(t *testing.T) {
	image := &ImageInfo{OSDiskSizeGiB: "8"}
	FillImageDiskSizeGB(image)
	if image.OSDiskSizeGB != "9" || image.OSDiskSizeGiB != "8" {
		t.Errorf("image: GB %q GiB %q, want 9 and 8", image.OSDiskSizeGB, image.OSDiskSizeGiB)
	}
	image = &ImageInfo{}
	FillImageDiskSizeGB(image)
	if image.OSDiskSizeGB != "-1" || image.OSDiskSizeGiB != "-1" {
		t.Errorf("empty image: GB %q GiB %q, want -1 and -1", image.OSDiskSizeGB, image.OSDiskSizeGiB)
	}
	spec := &VMSpecInfo{DiskSizeGiB: "0"}
	FillVMSpecDiskSizeGB(spec)
	if spec.DiskSizeGB != "0" {
		t.Errorf("spec: GB %q, want 0", spec.DiskSizeGB)
	}
	spec = &VMSpecInfo{}
	FillVMSpecDiskSizeGB(spec)
	if spec.DiskSizeGB != "-1" || spec.DiskSizeGiB != "-1" {
		t.Errorf("empty spec: GB %q GiB %q, want -1 and -1", spec.DiskSizeGB, spec.DiskSizeGiB)
	}
	FillImageDiskSizeGB(nil)
	FillVMSpecDiskSizeGB(nil)
}

func TestDiskUnitHelpers(t *testing.T) {
	checks := []struct{ name, got, want string }{
		{"byte ceil 10GiB", ConvertByteToGiBCeil(10737418240), "10"},
		{"byte ceil 10GiB+1", ConvertByteToGiBCeil(10737418241), "11"},
		{"byte ceil 0", ConvertByteToGiBCeil(0), "0"},
		{"MiB 76800", ConvertMiBToGiBInt64(76800), "75"},
		{"MiB 4096", ConvertMiBToGiBInt64(4096), "4"},
		{"MiB 0", ConvertMiBToGiBInt64(0), "0"},
		{"GB 75", ConvertDecimalGBToGiBInt64(75), "70"},
		{"GB 3800", ConvertDecimalGBToGiBInt64(3800), "3539"},
		{"GB 0", ConvertDecimalGBToGiBInt64(0), "0"},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
}

func TestFillVMSpecSizeGB(t *testing.T) {
	info := &VMSpecInfo{DiskSizeGiB: "75", Gpu: []GpuInfo{{Count: "8", MemSizeGiB: "40", TotalMemSizeGiB: "320"}, {Count: "1"}}}
	FillVMSpecSizeGB(info)
	if info.DiskSizeGB != "81" {
		t.Errorf("DiskSizeGB: got %s, want 81", info.DiskSizeGB)
	}
	if g := info.Gpu[0]; g.MemSizeGB != "43" || g.TotalMemSizeGB != "344" {
		t.Errorf("Gpu[0]: got %s/%s, want 43/344", g.MemSizeGB, g.TotalMemSizeGB)
	}
	if g := info.Gpu[1]; g.MemSizeGiB != "-1" || g.MemSizeGB != "-1" || g.TotalMemSizeGiB != "-1" || g.TotalMemSizeGB != "-1" {
		t.Errorf("Gpu[1] with no GiB values: got %+v, want all -1", g)
	}
	FillVMSpecSizeGB(nil) // no panic
}

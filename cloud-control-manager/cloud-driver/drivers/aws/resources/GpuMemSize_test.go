package resources

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	typesv2 "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

func TestExtractGpuInfoMemSizeGiB(t *testing.T) {
	for _, tc := range []struct {
		name               string
		dev                typesv2.GpuDeviceInfo
		wantMem, wantTotal string
	}{
		{"A100 x8", typesv2.GpuDeviceInfo{Count: aws.Int32(8), MemoryInfo: &typesv2.GpuDeviceMemoryInfo{SizeInMiB: aws.Int32(40960)}}, "40", "320"},
		{"T4 x1", typesv2.GpuDeviceInfo{Count: aws.Int32(1), MemoryInfo: &typesv2.GpuDeviceMemoryInfo{SizeInMiB: aws.Int32(16384)}}, "16", "16"},
		{"no count", typesv2.GpuDeviceInfo{MemoryInfo: &typesv2.GpuDeviceMemoryInfo{SizeInMiB: aws.Int32(24576)}}, "24", "-1"},
		{"zero memory", typesv2.GpuDeviceInfo{Count: aws.Int32(1), MemoryInfo: &typesv2.GpuDeviceMemoryInfo{SizeInMiB: aws.Int32(0)}}, "0", "0"},
		{"no memory info", typesv2.GpuDeviceInfo{Count: aws.Int32(1)}, "-1", "-1"},
	} {
		got := ExtractGpuInfo(tc.dev)
		if got.MemSizeGiB != tc.wantMem || got.TotalMemSizeGiB != tc.wantTotal {
			t.Errorf("%s: got %q/%q, want %q/%q", tc.name, got.MemSizeGiB, got.TotalMemSizeGiB, tc.wantMem, tc.wantTotal)
		}
	}
	acc := newAcceleratorInfo("GPU", nil, nil, aws.Int32(4), aws.Int32(81920))
	if acc.MemSizeGiB != "80" || acc.TotalMemSizeGiB != "320" {
		t.Errorf("accelerator: got %q/%q, want 80/320", acc.MemSizeGiB, acc.TotalMemSizeGiB)
	}
}

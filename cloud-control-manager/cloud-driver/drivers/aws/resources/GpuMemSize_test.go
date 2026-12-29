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

func TestPartialGpuAndNeuronInGpuInfo(t *testing.T) {
	// g6f.large: 1/8 of an L4; the CSP gives Count 0, GpuPartitionSize 0.125 and 2861 MiB per partition
	g6f := typesv2.InstanceTypeInfo{InstanceType: "g6f.large", GpuInfo: &typesv2.GpuInfo{Gpus: []typesv2.GpuDeviceInfo{{
		Name: aws.String("L4"), Manufacturer: aws.String("NVIDIA"), Count: aws.Int32(0),
		GpuPartitionSize: aws.Float64(0.125), LogicalGpuCount: aws.Int32(1),
		MemoryInfo: &typesv2.GpuDeviceMemoryInfo{SizeInMiB: aws.Int32(2861)},
	}}}}
	spec := ExtractVMSpecInfo("us-east-2", g6f)
	if len(spec.Gpu) != 1 || spec.Gpu[0].Count != "0.125" || spec.Gpu[0].MemSizeGiB != "22" || spec.Gpu[0].TotalMemSizeGiB != "3" {
		t.Errorf("g6f Gpu: got %+v, want Count 0.125, 22/3 GiB", spec.Gpu)
	}
	if len(spec.Accelerator) != 1 {
		t.Fatalf("g6f Accelerator: got %+v", spec.Accelerator)
	}
	if acc := spec.Accelerator[0]; acc.Type != "GPU" || acc.Count != "1" || acc.Fraction != "1/8" || acc.MemSizeGiB != "3" || acc.TotalMemSizeGiB != "3" {
		t.Errorf("g6f Accelerator: got %+v, want GPU, Count 1, Fraction 1/8, 3/3 GiB", acc)
	}

	// trn3.48xlarge: the CSP lists Trainium3 (Annapurna) in GpuInfo
	trn3 := typesv2.InstanceTypeInfo{InstanceType: "trn3.48xlarge", GpuInfo: &typesv2.GpuInfo{Gpus: []typesv2.GpuDeviceInfo{{
		Name: aws.String("Trainium3"), Manufacturer: aws.String("Annapurna"), Count: aws.Int32(16),
		GpuPartitionSize: aws.Float64(1), LogicalGpuCount: aws.Int32(16),
		MemoryInfo: &typesv2.GpuDeviceMemoryInfo{SizeInMiB: aws.Int32(147456)},
	}}}}
	spec = ExtractVMSpecInfo("us-east-2", trn3)
	if len(spec.Gpu) != 0 {
		t.Errorf("trn3 Gpu: got %+v, want none", spec.Gpu)
	}
	if len(spec.Accelerator) != 1 {
		t.Fatalf("trn3 Accelerator: got %+v", spec.Accelerator)
	}
	if acc := spec.Accelerator[0]; acc.Type != "NPU" || acc.Mfr != "AWS" || acc.Count != "16" || acc.MemSizeGiB != "144" || acc.TotalMemSizeGiB != "2304" {
		t.Errorf("trn3 Accelerator: got %+v, want NPU, AWS, 16, 144/2304 GiB", acc)
	}

	// a chip in both GpuInfo and NeuronInfo is reported once
	both := trn3
	both.NeuronInfo = &typesv2.NeuronInfo{NeuronDevices: []typesv2.NeuronDeviceInfo{{Name: aws.String("Trainium3"), Count: aws.Int32(16)}}}
	if acc := ExtractAcceleratorInfo(both); len(acc) != 1 {
		t.Errorf("GpuInfo+NeuronInfo: got %d accelerators, want 1: %+v", len(acc), acc)
	}

	// a whole GPU keeps its count and has no Fraction
	g6e := typesv2.InstanceTypeInfo{InstanceType: "g6e.12xlarge", GpuInfo: &typesv2.GpuInfo{Gpus: []typesv2.GpuDeviceInfo{{
		Name: aws.String("L40S"), Manufacturer: aws.String("NVIDIA"), Count: aws.Int32(4),
		GpuPartitionSize: aws.Float64(1), LogicalGpuCount: aws.Int32(4),
		MemoryInfo: &typesv2.GpuDeviceMemoryInfo{SizeInMiB: aws.Int32(45776)},
	}}}}
	spec = ExtractVMSpecInfo("us-east-2", g6e)
	if spec.Gpu[0].Count != "4" || spec.Accelerator[0].Count != "4" || spec.Accelerator[0].Fraction != "" {
		t.Errorf("g6e: got Gpu %+v Accelerator %+v", spec.Gpu, spec.Accelerator)
	}
}

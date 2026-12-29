package resources

import (
	"testing"

	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs"
)

func TestAlibabaGpuMemSizeGiB(t *testing.T) {
	for _, tc := range []struct {
		name               string
		amount             int
		memGiB             float64
		wantMem, wantTotal string
	}{
		{"A10 x2", 2, 24, "24", "48"},
		{"no value", 1, 0, "0", "0"},
	} {
		spec := ExtractVMSpecInfo("ap-southeast-1", ecs.InstanceType{GPUAmount: tc.amount, GPUMemorySize: tc.memGiB, GPUSpec: "NVIDIA A10"})
		if len(spec.Gpu) != 1 || spec.Gpu[0].MemSizeGiB != tc.wantMem || spec.Gpu[0].TotalMemSizeGiB != tc.wantTotal {
			t.Errorf("%s: got %+v, want %s/%s", tc.name, spec.Gpu, tc.wantMem, tc.wantTotal)
		}
	}
}

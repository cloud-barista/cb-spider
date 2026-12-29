package resources

import "testing"

// TestParseGpuInfoModel checks the GPU model taken from NCP GPU server spec descriptions.
func TestParseGpuInfoModel(t *testing.T) {
	tests := []struct {
		count                     int32
		desc                      string
		mfr, model, mem, totalMem string
	}{
		{1, "NVIDIA L4 GPU 1EA, GPUMemory 24GB, vCPU 4EA, Memory 48GB", "NVIDIA", "L4", "24", "24"},
		{4, "NVIDIA L4 GPU 4EA, GPUMemory 96GB, vCPU 32EA, Memory 192GB", "NVIDIA", "L4", "24", "96"},
		{8, "NVIDIA A100P GPU 8EA, GPUMemory 640GB, vCPU 56EA, Memory 1960GB", "NVIDIA", "A100P", "80", "640"},
		{2, "Tesla T4 GPU 2EA, GPUMemory 32GB, vCPU 8EA, Memory 40GB, [SSD]Disk 50GB", "NVIDIA", "TESLA T4", "16", "32"},
		{1, "NVIDIA H100 SXM GPU 1EA, GPUMemory 80GB, vCPU 24EA, Memory 240GB", "NVIDIA", "H100 SXM", "80", "80"},
	}
	for _, tt := range tests {
		g := parseGpuInfo(tt.count, tt.desc)
		if g.Mfr != tt.mfr || g.Model != tt.model || g.MemSizeGiB != tt.mem || g.TotalMemSizeGiB != tt.totalMem {
			t.Errorf("%q: got %s %s %s/%s, want %s %s %s/%s", tt.desc,
				g.Mfr, g.Model, g.MemSizeGiB, g.TotalMemSizeGiB, tt.mfr, tt.model, tt.mem, tt.totalMem)
		}
	}
}

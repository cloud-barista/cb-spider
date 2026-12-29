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

// TestNcpGpuCountFromDescription checks the GPU count of bare metal GPU specs, which have no GpuCount.
func TestNcpGpuCountFromDescription(t *testing.T) {
	tests := []struct {
		desc  string
		count int32
		ok    bool
		model string
	}{
		{"NVIDIA H200 GPU 8EA, Dual Intel Xeon Platinum 8462Y+(2.8 GHz), 64C(32x2) cores, 2048GB RAM", 8, true, "H200"},
		{"NVIDIA A100 GPU 8EA, Dual AMD Epyc Milan 7313(3.0 GHz), 32 cores, 2048GB RAM", 8, true, "A100"},
		{"Single Intel Xeon Silver 4215(2.6GHz), 8 cores, 128GB RAM, 4 x 1.9TB SSD", 0, false, ""},
		{"vCPU 2EA, Memory 8GB", 0, false, ""},
	}
	for _, tt := range tests {
		count, ok := ncpGpuCountFromDescription(tt.desc)
		if count != tt.count || ok != tt.ok {
			t.Errorf("%q: got %d %v, want %d %v", tt.desc, count, ok, tt.count, tt.ok)
			continue
		}
		if ok {
			if g := parseGpuInfo(count, tt.desc); g.Model != tt.model || g.Count != "8" || g.MemSizeGiB != "-1" {
				t.Errorf("%q: got %+v, want model %s, count 8, memory -1", tt.desc, g, tt.model)
			}
		}
	}
}

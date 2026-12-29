package resources

import (
	"testing"

	"github.com/sirupsen/logrus"
)

// TestParseGpuSpecByName checks GPU info derived from Azure size names against the Azure size documents.
func TestParseGpuSpecByName(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New() // parseGpuSpec logs; InitLog needs $CBSPIDER_ROOT
	}
	tests := []struct {
		name, model, count, mem, totalMem string
		accCount, fraction, accMem        string
	}{
		{"Standard_NC6_Promo", "Tesla K80", "1", "12", "12", "1", "", "12"},
		{"Standard_NC24s_v3", "Tesla V100", "4", "16", "64", "4", "", "16"},
		{"Standard_NC64as_T4_v3", "Tesla T4", "4", "16", "64", "4", "", "16"},
		{"Standard_NCC40ads_H100_v5", "H100", "1", "94", "94", "1", "", "94"},
		{"Standard_ND96amsr_A100_v4", "A100", "8", "80", "640", "8", "", "80"},
		{"Standard_ND96asr_v4", "A100", "8", "40", "320", "8", "", "40"},
		{"Standard_ND128isr_NDR_GB200_v6", "GB200", "4", "192", "768", "4", "", "192"},
		{"Standard_ND128isrG5_GB300_v6", "GB300", "4", "288", "1152", "4", "", "288"},
		{"Standard_NC24lds_xl_RTXPRO6000BSE_v6", "RTX PRO 6000 Blackwell Server Edition", "0.250", "96", "24", "1", "1/4", "24"},
		{"Standard_NC288ds_xl_RTXPRO6000BSE_v6", "RTX PRO 6000 Blackwell Server Edition", "2", "96", "192", "2", "", "96"},
		{"Standard_NV24s_v3", "Tesla M60", "2", "8", "16", "2", "", "8"},
		{"Standard_NV48s_v3", "Tesla M60", "4", "8", "32", "4", "", "8"},
		{"Standard_NV16as_v4", "Radeon Instinct MI25", "0.500", "16", "8", "1", "1/2", "8"},
		{"Standard_NV6ads_A10_v5", "A10", "0.167", "24", "4", "1", "1/6", "4"},
		{"Standard_NV36adms_A10_v5", "A10", "1", "24", "24", "1", "", "24"},
		{"Standard_NV28adms_V710_v5", "Radeon PRO V710", "1", "24", "24", "1", "", "24"},
		// sizes the Azure documents do not describe: the count and memory are unknown, not guessed
		{"Standard_NV4ads_A10_v5", "A10", "-1", "-1", "-1", "-1", "", "-1"},
		{"Standard_NC8ads_A10_v4", "A10", "-1", "-1", "-1", "-1", "", "-1"},
		{"Standard_NC336ds_xl_RTXPRO6000BSE_v6", "RTX PRO 6000 Blackwell Server Edition", "-1", "-1", "-1", "-1", "", "-1"},
		{"Standard_NV99xyz_v9", "NA", "-1", "-1", "-1", "-1", "", "-1"},
	}
	for _, tt := range tests {
		spec := parseGpuSpec(tt.name)
		g := gpuSpecToGpuInfo(spec)
		if g.Model != tt.model || g.Count != tt.count || g.MemSizeGiB != tt.mem || g.TotalMemSizeGiB != tt.totalMem {
			t.Errorf("%s Gpu: got %s %s %s/%s, want %s %s %s/%s", tt.name,
				g.Model, g.Count, g.MemSizeGiB, g.TotalMemSizeGiB, tt.model, tt.count, tt.mem, tt.totalMem)
		}
		a := gpuSpecToAcceleratorInfo(tt.name, spec, "")
		if a.Count != tt.accCount || a.Fraction != tt.fraction || a.MemSizeGiB != tt.accMem || a.TotalMemSizeGiB != tt.totalMem {
			t.Errorf("%s Accelerator: got %s %q %s/%s, want %s %q %s/%s", tt.name,
				a.Count, a.Fraction, a.MemSizeGiB, a.TotalMemSizeGiB, tt.accCount, tt.fraction, tt.accMem, tt.totalMem)
		}
	}

	if parseGpuSpec("Standard_D2s_v5") != nil {
		t.Errorf("Standard_D2s_v5: want no GPU")
	}
	// an undescribed size takes the device count from ResourceSKU "GPUs"
	if a := gpuSpecToAcceleratorInfo("Standard_NC336ds_xl_RTXPRO6000BSE_v6", parseGpuSpec("Standard_NC336ds_xl_RTXPRO6000BSE_v6"), "2"); a.Count != "2" || a.MemSizeGiB != "-1" {
		t.Errorf("NC336ds with SKU GPUs 2: got Count %s Mem %s, want 2, -1", a.Count, a.MemSizeGiB)
	}
}

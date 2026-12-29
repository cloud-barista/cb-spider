package resources

import (
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// TestPriceVMSpecSizes checks the sizes of the PriceInfo VMSpecInfo built from AWS Pricing attributes
// (values from the Pricing API, us-east-2, 2026-12). These values are used only for instance types
// that EC2 DescribeInstanceTypes does not return; see TestApplyEC2VMSpec.
func TestPriceVMSpecSizes(t *testing.T) {
	tests := []struct {
		name, attrs                                string
		memMiB, diskGiB, diskGB                    string
		gpuCount, memGiB, totalGiB, memGB, totalGB string
	}{
		{"t3.nano", `{"instanceType":"t3.nano","vcpu":"2","memory":"0.5 GiB","regionCode":"us-east-2","storage":"EBS only"}`,
			"512", "0", "0", "", "", "", "", ""},
		{"g4dn.12xlarge", `{"instanceType":"g4dn.12xlarge","vcpu":"48","memory":"192 GiB","regionCode":"us-east-2","storage":"900 GB NVMe SSD","gpu":"4","gpuMemory":"64 GB"}`,
			"196608", "838", "900", "4", "16", "64", "17", "69"},
		{"p4d.24xlarge", `{"instanceType":"p4d.24xlarge","vcpu":"96","memory":"1152 GiB","regionCode":"us-east-2","storage":"8 x 1000 SSD","gpu":"8","gpuMemory":"320 GB HBM2"}`,
			"1179648", "7451", "8000", "8", "40", "320", "43", "344"},
		{"g6f.large", `{"instanceType":"g6f.large","vcpu":"2","memory":"8 GiB","regionCode":"us-east-2","storage":"1 x 100 NVMe SSD","gpu":"0.125","gpuMemory":"3 GB"}`,
			"8192", "93", "100", "0.125", "24", "3", "26", "3"},
		{"unknown storage", `{"instanceType":"x.large","vcpu":"2","memory":"NA","regionCode":"us-east-2","storage":"NA"}`,
			"-1", "-1", "-1", "", "", "", "", ""},
	}
	for _, tt := range tests {
		productInfo := irs.ProductInfo{}
		if err := setVMspecInfo(&productInfo, tt.attrs, false); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		spec := productInfo.VMSpecInfo
		if spec.MemSizeMiB != tt.memMiB || spec.DiskSizeGiB != tt.diskGiB || spec.DiskSizeGB != tt.diskGB {
			t.Errorf("%s: got MemSizeMiB %s Disk %s GiB/%s GB, want %s %s/%s", tt.name,
				spec.MemSizeMiB, spec.DiskSizeGiB, spec.DiskSizeGB, tt.memMiB, tt.diskGiB, tt.diskGB)
		}
		if tt.gpuCount == "" {
			if len(spec.Gpu) != 0 {
				t.Errorf("%s: got Gpu %+v, want none", tt.name, spec.Gpu)
			}
			continue
		}
		if len(spec.Gpu) != 1 {
			t.Fatalf("%s: got Gpu %+v", tt.name, spec.Gpu)
		}
		g := spec.Gpu[0]
		if g.Count != tt.gpuCount || g.MemSizeGiB != tt.memGiB || g.TotalMemSizeGiB != tt.totalGiB || g.MemSizeGB != tt.memGB || g.TotalMemSizeGB != tt.totalGB {
			t.Errorf("%s: got Gpu %s %s/%s GiB %s/%s GB, want %s %s/%s GiB %s/%s GB", tt.name,
				g.Count, g.MemSizeGiB, g.TotalMemSizeGiB, g.MemSizeGB, g.TotalMemSizeGB,
				tt.gpuCount, tt.memGiB, tt.totalGiB, tt.memGB, tt.totalGB)
		}
	}
}

// TestApplyEC2VMSpec checks that the EC2 (VMSpec API) values replace the Pricing values,
// and that the Pricing Gpu list is kept when EC2 reports no GPU (AWS AI chips).
func TestApplyEC2VMSpec(t *testing.T) {
	// g6f.large: Pricing says 24/3 GiB, EC2 says L4 22/3 GiB with 1/8 fraction.
	price := &irs.VMSpecInfo{Name: "g6f.large", VCpu: irs.VCpuInfo{Count: "2", ClockGHz: "-1"}, MemSizeMiB: "8192", DiskSizeGiB: "93",
		Gpu: []irs.GpuInfo{{Count: "0.125", Mfr: "NA", Model: "NA", MemSizeGiB: "24", TotalMemSizeGiB: "3"}}}
	ec2 := irs.VMSpecInfo{Name: "g6f.large", VCpu: irs.VCpuInfo{Count: "2", ClockGHz: "3.7"}, MemSizeMiB: "8192", DiskSizeGiB: "94",
		Gpu: []irs.GpuInfo{{Count: "0.125", Mfr: "NVIDIA", Model: "L4", MemSizeGiB: "22", TotalMemSizeGiB: "3"}}}
	applyEC2VMSpec(price, ec2)
	g := price.Gpu[0]
	if price.VCpu.ClockGHz != "3.7" || price.DiskSizeGiB != "94" || price.DiskSizeGB != "101" ||
		g.Model != "L4" || g.MemSizeGiB != "22" || g.MemSizeGB != "24" || g.TotalMemSizeGiB != "3" || g.TotalMemSizeGB != "3" {
		t.Errorf("g6f.large: got %+v", *price)
	}

	// trn1.32xlarge: EC2 reports the Trainium chips only in Accelerator, so the Pricing Gpu list stays.
	price = &irs.VMSpecInfo{Name: "trn1.32xlarge", MemSizeMiB: "524288", DiskSizeGiB: "7451",
		Gpu: []irs.GpuInfo{{Count: "16", Mfr: "NA", Model: "NA", MemSizeGiB: "32", TotalMemSizeGiB: "512"}}}
	applyEC2VMSpec(price, irs.VMSpecInfo{Name: "trn1.32xlarge", VCpu: irs.VCpuInfo{Count: "128", ClockGHz: "3.5"}, MemSizeMiB: "524288", DiskSizeGiB: "7600"})
	if len(price.Gpu) != 1 || price.Gpu[0].MemSizeGiB != "32" || price.Gpu[0].MemSizeGB != "34" || price.DiskSizeGiB != "7600" || price.VCpu.Count != "128" {
		t.Errorf("trn1.32xlarge: got %+v", *price)
	}

	applyEC2VMSpec(nil, ec2) // must not panic
}

// TestPriceSizeFilter checks that the DiskSizeGB and Gpu.MemSizeGB filters match the values of the response
// (decimal GB, the same as the VMSpec API), not the Pricing "storage" text or the "gpuMemory" total of the instance.
func TestPriceSizeFilter(t *testing.T) {
	newSpec := func(name, diskGiB string, gpu []irs.GpuInfo) *irs.VMSpecInfo {
		info := &irs.VMSpecInfo{Name: name, DiskSizeGiB: diskGiB, Gpu: gpu}
		irs.FillVMSpecSizeGB(info)
		return info
	}
	p4d := newSpec("p4d.24xlarge", "7451", []irs.GpuInfo{{Count: "8", MemSizeGiB: "40", TotalMemSizeGiB: "320"}}) // disk 8000, GPU 43/344
	g4dn := newSpec("g4dn.12xlarge", "838", []irs.GpuInfo{{Count: "4", MemSizeGiB: "16", TotalMemSizeGiB: "64"}}) // disk 900, GPU 17/69
	g6f := newSpec("g6f.large", "93", []irs.GpuInfo{{Count: "0.125", MemSizeGiB: "22", TotalMemSizeGiB: "3"}})    // disk 100, GPU 24/3
	t3 := newSpec("t3.nano", "0", nil)                                                                            // EBS only
	unknown := newSpec("x.large", "-1", []irs.GpuInfo{{Count: "1", MemSizeGiB: "-1", TotalMemSizeGiB: "-1"}})

	kv := func(pairs ...string) []irs.KeyValue {
		list := []irs.KeyValue{{Key: "VCpu.Count", Value: "2"}}
		for i := 0; i+1 < len(pairs); i += 2 {
			list = append(list, irs.KeyValue{Key: pairs[i], Value: pairs[i+1]})
		}
		return list
	}
	tests := []struct {
		name    string
		filters []irs.KeyValue
		info    *irs.VMSpecInfo
		want    bool
	}{
		{"gpu 43 p4d", kv("Gpu.MemSizeGB", "43"), p4d, true},
		{"gpu spaces", kv("Gpu.MemSizeGB", " 43 "), p4d, true},
		{"gpu total is not per-GPU", kv("Gpu.MemSizeGB", "320"), p4d, false},
		{"gpu GiB is not GB", kv("Gpu.MemSizeGB", "40"), p4d, false},
		{"gpu 24 g6f", kv("Gpu.MemSizeGB", "24"), g6f, true},
		{"gpu on CPU spec", kv("Gpu.MemSizeGB", "43"), t3, false},
		{"gpu -1", kv("Gpu.MemSizeGB", "-1"), unknown, false},
		{"disk 900 g4dn", kv("DiskSizeGB", "900"), g4dn, true},
		{"disk GiB is not GB", kv("DiskSizeGB", "838"), g4dn, false},
		{"disk 8000 p4d", kv("DiskSizeGB", "8000"), p4d, true},
		{"disk 0 EBS only", kv("DiskSizeGB", "0"), t3, true},
		{"disk 0 not local", kv("DiskSizeGB", "0"), g4dn, false},
		{"disk -1", kv("DiskSizeGB", "-1"), unknown, false},
		{"disk and gpu", kv("DiskSizeGB", "900", "Gpu.MemSizeGB", "17"), g4dn, true},
		{"disk and gpu one fails", kv("DiskSizeGB", "900", "Gpu.MemSizeGB", "43"), g4dn, false},
		{"nil spec", kv("DiskSizeGB", "900"), nil, false},
		{"no size filter", kv(), nil, true},
		{"non-numeric disk is a Pricing filter", kv("DiskSizeGB", "900 GB NVMe SSD"), t3, true},
		{"non-numeric gpu ignored", kv("Gpu.MemSizeGB", "abc"), t3, true},
	}
	for _, tt := range tests {
		if got := newAwsPriceSizeFilter(tt.filters).matched(tt.info); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}

	filters, err := setProductsInputRequestFilter(kv("DiskSizeGB", "900", "Gpu.MemSizeGB", "43"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range filters {
		if f.Field != nil && (*f.Field == "gpuMemory" || *f.Field == "storage") {
			t.Errorf("size filter must not be sent as the Pricing %s filter", *f.Field)
		}
	}
	if len(filters) != 1 { // VCpu.Count only
		t.Errorf("got %d Pricing filters, want 1", len(filters))
	}

	// A non-numeric DiskSizeGB value is the Pricing "storage" text, as before.
	filters, err = setProductsInputRequestFilter([]irs.KeyValue{{Key: "DiskSizeGB", Value: "900 GB NVMe SSD"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(filters) != 1 || *filters[0].Field != "storage" || *filters[0].Value != "900 GB NVMe SSD" {
		t.Errorf("non-numeric DiskSizeGB: got %v", filters)
	}
}

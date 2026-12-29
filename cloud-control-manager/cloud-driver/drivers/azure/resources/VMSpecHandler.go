package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute/v8"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const (
	VMSpec = "VMSPEC"
)

type AzureVmSpecHandler struct {
	Region             idrv.RegionInfo
	Ctx                context.Context
	Client             *armcompute.VirtualMachineSizesClient
	ResourceSKUsClient *armcompute.ResourceSKUsClient
}

// azureGpuSize is the GPU of one Azure VM size: count of physical GPUs
// (fractional for a partial GPU, ex: 1.0/6) and total GPU memory(GiB) available to the VM.
type azureGpuSize struct {
	count    float64
	totalMem int
}

// azureGpuSeries maps the sizes of one GPU series, matched by the whole size name
// (lower case, without "standard_" and "_promo"), to its GPU.
// The first group of pattern is the size number (ex: "6" of "nc6s_v3").
// A size number missing from sizes is a size the Azure document does not describe:
// its GPU count and memory are unknown(-1), never guessed.
type azureGpuSeries struct {
	pattern *regexp.Regexp
	mfr     string
	model   string
	sizes   map[int]azureGpuSize
}

// azureGpuSeriesList is from the Azure GPU size documents.
// https://learn.microsoft.com/azure/virtual-machines/sizes/overview#gpu-accelerated
var azureGpuSeriesList = []azureGpuSeries{
	// NC family: https://learn.microsoft.com/azure/virtual-machines/sizes/gpu-accelerated/nc-family
	{regexp.MustCompile(`^nc(\d+)r?$`), "NVIDIA", "Tesla K80",
		map[int]azureGpuSize{6: {1, 12}, 12: {2, 24}, 24: {4, 48}}},
	{regexp.MustCompile(`^nc(\d+)r?s_v2$`), "NVIDIA", "Tesla P100",
		map[int]azureGpuSize{6: {1, 16}, 12: {2, 32}, 24: {4, 64}}},
	{regexp.MustCompile(`^nc(\d+)r?s_v3$`), "NVIDIA", "Tesla V100",
		map[int]azureGpuSize{6: {1, 16}, 12: {2, 32}, 24: {4, 64}}},
	{regexp.MustCompile(`^nc(\d+)as_t4_v3$`), "NVIDIA", "Tesla T4",
		map[int]azureGpuSize{4: {1, 16}, 8: {1, 16}, 16: {1, 16}, 64: {4, 64}}},
	{regexp.MustCompile(`^nc(\d+)ads_a100_v4$`), "NVIDIA", "A100",
		map[int]azureGpuSize{24: {1, 80}, 48: {2, 160}, 96: {4, 320}}},
	// NCads A10 v4 is not described by the Azure documents
	{regexp.MustCompile(`^nc(\d+)ads_a10_v4$`), "NVIDIA", "A10", nil},
	{regexp.MustCompile(`^ncc?(\d+)adi?s_h100_v5$`), "NVIDIA", "H100",
		map[int]azureGpuSize{40: {1, 94}, 80: {2, 188}}},
	// https://learn.microsoft.com/azure/virtual-machines/sizes/gpu-accelerated/nc-rtxpro6000-bse-v6-series
	// NC336ds/NC336lds are not described by the document
	{regexp.MustCompile(`^nc(\d+)l?ds_xl_rtxpro6000bse_v6$`), "NVIDIA", "RTX PRO 6000 Blackwell Server Edition",
		map[int]azureGpuSize{24: {0.25, 24}, 36: {0.25, 24}, 72: {0.5, 48}, 144: {1, 96}, 288: {2, 192}}},

	// ND family: https://learn.microsoft.com/azure/virtual-machines/sizes/gpu-accelerated/nd-family
	{regexp.MustCompile(`^nd(\d+)r?s$`), "NVIDIA", "Tesla P40",
		map[int]azureGpuSize{6: {1, 24}, 12: {2, 48}, 24: {4, 96}}},
	{regexp.MustCompile(`^nd(\d+)r?s_v2$`), "NVIDIA", "Tesla V100 NVLINK",
		map[int]azureGpuSize{40: {8, 256}}},
	{regexp.MustCompile(`^nd(\d+)r?s_v3$`), "NVIDIA", "Tesla V100",
		map[int]azureGpuSize{40: {8, 256}}},
	{regexp.MustCompile(`^nd(\d+)asr_v4$`), "NVIDIA", "A100",
		map[int]azureGpuSize{96: {8, 320}}},
	{regexp.MustCompile(`^nd(\d+)amsr_a100_v4$`), "NVIDIA", "A100",
		map[int]azureGpuSize{96: {8, 640}}},
	{regexp.MustCompile(`^nd(\d+)isr_h100_v5$`), "NVIDIA", "H100",
		map[int]azureGpuSize{96: {8, 640}}},
	{regexp.MustCompile(`^nd(\d+)isr_h200_v5$`), "NVIDIA", "H200",
		map[int]azureGpuSize{96: {8, 1128}}},
	{regexp.MustCompile(`^nd(\d+)isr?_mi300x_v5$`), "AMD", "Instinct MI300X",
		map[int]azureGpuSize{96: {8, 1535}}},
	{regexp.MustCompile(`^nd(\d+)isr_ndr_gb200_v6$`), "NVIDIA", "GB200",
		map[int]azureGpuSize{128: {4, 768}}},
	{regexp.MustCompile(`^nd(\d+)isr(g5)?_gb300_v6$`), "NVIDIA", "GB300",
		map[int]azureGpuSize{128: {4, 1152}}},

	// NG family: https://learn.microsoft.com/azure/virtual-machines/sizes/gpu-accelerated/ng-family
	{regexp.MustCompile(`^ng(\d+)adm?s_v620_v1$`), "AMD", "Radeon PRO V620",
		map[int]azureGpuSize{8: {0.25, 8}, 16: {0.5, 16}, 32: {1, 32}}},

	// NV family: https://learn.microsoft.com/azure/virtual-machines/sizes/gpu-accelerated/nv-family
	{regexp.MustCompile(`^nv(\d+)(s_v2)?$`), "NVIDIA", "Tesla M60",
		map[int]azureGpuSize{6: {1, 8}, 12: {2, 16}, 24: {4, 32}}},
	{regexp.MustCompile(`^nv(\d+)s_v3$`), "NVIDIA", "Tesla M60",
		map[int]azureGpuSize{12: {1, 8}, 24: {2, 16}, 48: {4, 32}}},
	{regexp.MustCompile(`^nv(\d+)as_v4$`), "AMD", "Radeon Instinct MI25",
		map[int]azureGpuSize{4: {0.125, 2}, 8: {0.25, 4}, 16: {0.5, 8}, 32: {1, 16}}},
	// https://learn.microsoft.com/azure/virtual-machines/sizes/gpu-accelerated/nvadsa10v5-series
	// NV4/NV10/NV20/NV30/NV40 are not described by the document
	{regexp.MustCompile(`^nv(\d+)adm?s_a10_v5$`), "NVIDIA", "A10",
		map[int]azureGpuSize{6: {1.0 / 6, 4}, 12: {1.0 / 3, 8}, 18: {0.5, 12}, 36: {1, 24}, 72: {2, 48}}},
	// https://learn.microsoft.com/azure/virtual-machines/sizes/gpu-accelerated/nvadsv710-v5-series
	{regexp.MustCompile(`^nv(\d+)adm?s_v710_v5$`), "AMD", "Radeon PRO V710",
		map[int]azureGpuSize{4: {1.0 / 6, 4}, 8: {1.0 / 3, 8}, 12: {0.5, 12}, 24: {1, 24}, 28: {1, 24}}},
}

// normalizeAzureSizeName returns the size name used to match azureGpuSeriesList.
// ex) "Standard_NC6_Promo" => "nc6"
func normalizeAzureSizeName(vmSizeName string) string {
	name := strings.ToLower(vmSizeName)
	name = strings.TrimPrefix(name, "standard_")
	name = strings.TrimPrefix(name, "basic_")
	return strings.TrimSuffix(name, "_promo")
}

// gpuSpec is the GPU information of an Azure VM size derived from the size name.
type gpuSpec struct {
	count    float64 // number of GPUs, fractional for a partial GPU (ex: 1.0/6)
	totalMem int     // total GPU memory(GB) available to the VM
	mfr      string
	model    string
}

func parseGpuInfo(vmSizeName string) *irs.GpuInfo {
	return gpuSpecToGpuInfo(parseGpuSpec(vmSizeName))
}

func gpuSpecToGpuInfo(spec *gpuSpec) *irs.GpuInfo {
	if spec == nil {
		return nil
	}

	// GPU Memroy Size (memory of one physical GPU)
	var memPerGpu string
	if spec.count <= 0 || spec.totalMem <= 0 {
		memPerGpu = "-1"
	} else {
		memPerGpu = fmt.Sprintf("%d", int64(math.Round(float64(spec.totalMem)/spec.count)))
	}
	totalMem := "-1"
	if spec.totalMem > 0 {
		totalMem = fmt.Sprintf("%d", spec.totalMem)
	}

	gpuInfo := &irs.GpuInfo{
		Mfr:             spec.mfr,
		Model:           spec.model,
		MemSizeGiB:      memPerGpu,
		Count:           formatGpuCountValue(spec.count),
		TotalMemSizeGiB: totalMem,
	}

	return gpuInfo
}

// gpuSpecToAcceleratorInfo returns the GPU accelerator information as seen by the VM.
// A partial GPU size is reported as one GPU device with the partition memory and its Fraction.
//
//	ex) Standard_NV6ads_A10_v5 => Count: "1", Fraction: "1/6", MemSizeGiB: "4", TotalMemSizeGiB: "4"
//
// skuGpuCount is the "GPUs" capability of the ResourceSKU API ("" if not available).
// It is used as the device count of whole GPU sizes.
func gpuSpecToAcceleratorInfo(vmSizeName string, spec *gpuSpec, skuGpuCount string) *irs.AcceleratorInfo {
	if spec == nil {
		skuCount, err := strconv.Atoi(skuGpuCount)
		if err != nil || skuCount <= 0 {
			return nil
		}
		// GPU size that is not known by the name rules
		return &irs.AcceleratorInfo{Type: irs.AcceleratorGPU, Mfr: "NA", Model: "NA",
			Count: skuGpuCount, MemSizeGiB: "-1", TotalMemSizeGiB: "-1"}
	}

	accInfo := &irs.AcceleratorInfo{
		Type:            irs.AcceleratorGPU,
		Mfr:             spec.mfr,
		Model:           spec.model,
		Count:           "-1",
		MemSizeGiB:      "-1",
		TotalMemSizeGiB: "-1",
	}
	if spec.totalMem > 0 {
		accInfo.TotalMemSizeGiB = fmt.Sprintf("%d", spec.totalMem)
	}

	switch {
	case spec.count <= 0:
		// size not described by the Azure documents: only the device count of ResourceSKU is known
		if skuCount, err := strconv.Atoi(skuGpuCount); err == nil && skuCount > 0 {
			accInfo.Count = skuGpuCount
		}
	case spec.count > 0 && spec.count < 1:
		// partial GPU: one virtual GPU device with a share of a physical GPU
		accInfo.Count = "1"
		accInfo.Fraction = fmt.Sprintf("1/%d", int(math.Round(1/spec.count)))
		accInfo.MemSizeGiB = accInfo.TotalMemSizeGiB
	case spec.count >= 1:
		count := int(math.Round(spec.count))
		if skuCount, err := strconv.Atoi(skuGpuCount); err == nil && skuCount > 0 && skuCount != count {
			cblogger.Warnf("GPU count of %s differs: name rule=%d, ResourceSKU GPUs=%d; using ResourceSKU", vmSizeName, count, skuCount)
			count = skuCount
		}
		accInfo.Count = strconv.Itoa(count)
		if spec.totalMem > 0 {
			accInfo.MemSizeGiB = fmt.Sprintf("%d", int64(math.Round(float64(spec.totalMem)/float64(count))))
		}
	}

	return accInfo
}

// parseGpuSpec returns the GPU of an Azure VM size from its name, or nil if it is not a GPU size.
// A GPU size not described by the Azure documents has count and memory -1.
func parseGpuSpec(vmSizeName string) *gpuSpec {
	name := normalizeAzureSizeName(vmSizeName)

	isGpuSeries := false
	for _, prefix := range []string{"nc", "nd", "ng", "nv"} {
		if strings.HasPrefix(name, prefix) {
			isGpuSeries = true
			break
		}
	}
	if !isGpuSeries {
		return nil
	}

	for _, series := range azureGpuSeriesList {
		matches := series.pattern.FindStringSubmatch(name)
		if matches == nil {
			continue
		}
		spec := &gpuSpec{count: -1, totalMem: -1, mfr: series.mfr, model: series.model}
		sizeNum, _ := strconv.Atoi(matches[1])
		if size, ok := series.sizes[sizeNum]; ok {
			spec.count = size.count
			spec.totalMem = size.totalMem
		} else {
			cblogger.Infof("GPU count and memory of %s are not known by the Azure documents", vmSizeName)
		}
		return spec
	}

	cblogger.Infof("GPU of %s is not known by the Azure documents", vmSizeName)
	return &gpuSpec{count: -1, totalMem: -1, mfr: "NA", model: "NA"}
}

func formatGpuCountValue(value float64) string {
	// Check if integer
	if value == math.Trunc(value) {
		return fmt.Sprintf("%d", int32(value))
	}
	return fmt.Sprintf("%.3f", value)
}

func setterVmSpec(region string, vmSpec *armcompute.VirtualMachineSize, resourceSKU *armcompute.ResourceSKU) *irs.VMSpecInfo {
	var keyValueList []irs.KeyValue

	if vmSpec.Name == nil {
		return nil
	}

	// Add basic VM spec info to KeyValueList
	keyValueList = irs.StructToKeyValueList(vmSpec)

	// Add ResourceSKU capabilities if available
	if resourceSKU != nil && resourceSKU.Capabilities != nil {
		for _, capability := range resourceSKU.Capabilities {
			if capability.Name != nil && capability.Value != nil {
				keyValueList = append(keyValueList, irs.KeyValue{
					Key:   *capability.Name,
					Value: *capability.Value,
				})
			}
		}

		// Add LocationInfo if available
		if resourceSKU.LocationInfo != nil {
			for i, locationInfo := range resourceSKU.LocationInfo {
				if locationInfo.Location != nil {
					keyValueList = append(keyValueList, irs.KeyValue{
						Key:   fmt.Sprintf("LocationInfo_%d_Location", i),
						Value: *locationInfo.Location,
					})
				}
				if locationInfo.Zones != nil {
					for j, zone := range locationInfo.Zones {
						keyValueList = append(keyValueList, irs.KeyValue{
							Key:   fmt.Sprintf("LocationInfo_%d_Zone_%d", i, j),
							Value: *zone,
						})
					}
				}
				if locationInfo.ZoneDetails != nil {
					for j, zoneDetail := range locationInfo.ZoneDetails {
						if zoneDetail.Name != nil {
							for k, zoneName := range zoneDetail.Name {
								keyValueList = append(keyValueList, irs.KeyValue{
									Key:   fmt.Sprintf("LocationInfo_%d_ZoneDetail_%d_Name_%d", i, j, k),
									Value: *zoneName,
								})
							}
						}
						if zoneDetail.Capabilities != nil {
							for k, capability := range zoneDetail.Capabilities {
								if capability.Name != nil && capability.Value != nil {
									keyValueList = append(keyValueList, irs.KeyValue{
										Key:   fmt.Sprintf("LocationInfo_%d_ZoneDetail_%d_Capability_%d_%s", i, j, k, *capability.Name),
										Value: *capability.Value,
									})
								}
							}
						}
					}
				}
			}
		}

		// Add family, tier, size, and resourceType if available
		if resourceSKU.Family != nil {
			keyValueList = append(keyValueList, irs.KeyValue{
				Key:   "Family",
				Value: *resourceSKU.Family,
			})
		}
		if resourceSKU.Tier != nil {
			keyValueList = append(keyValueList, irs.KeyValue{
				Key:   "Tier",
				Value: *resourceSKU.Tier,
			})
		}
		if resourceSKU.Size != nil {
			keyValueList = append(keyValueList, irs.KeyValue{
				Key:   "Size",
				Value: *resourceSKU.Size,
			})
		}
		if resourceSKU.ResourceType != nil {
			keyValueList = append(keyValueList, irs.KeyValue{
				Key:   "ResourceType",
				Value: *resourceSKU.ResourceType,
			})
		}
	}

	gpuSpec := parseGpuSpec(*vmSpec.Name)

	gpuInfoList := make([]irs.GpuInfo, 0)
	gpuInfo := gpuSpecToGpuInfo(gpuSpec)
	if gpuInfo != nil {
		gpuInfoList = append(gpuInfoList, *gpuInfo)
	}

	accInfoList := make([]irs.AcceleratorInfo, 0)
	if accInfo := gpuSpecToAcceleratorInfo(*vmSpec.Name, gpuSpec, getSkuCapability(resourceSKU, "GPUs")); accInfo != nil {
		accInfoList = append(accInfoList, *accInfo)
	}

	vmSpecInfo := &irs.VMSpecInfo{
		Region: region,
		Name:   *vmSpec.Name,
		VCpu:   irs.VCpuInfo{Count: strconv.FormatInt(int64(*vmSpec.NumberOfCores), 10), ClockGHz: "-1"},
		// Azure's VirtualMachineSize.MemoryInMB is documented as "MB" but is actually already
		// MiB (e.g. Standard_B12ms returns 49152, matching its real 48 GiB spec exactly, the
		// same "MB"-labeled-but-really-MiB convention as ResourceDiskSizeInMB below); no unit
		// conversion is applied.
		MemSizeMiB: strconv.FormatInt(int64(*vmSpec.MemoryInMB), 10),
		// ref) https://learn.microsoft.com/en-us/azure/virtual-machines/sizes/gpu-accelerated/ncast4v3-series
		DiskSizeGiB:  azureResourceDiskSizeGiB(vmSpec.ResourceDiskSizeInMB),
		Gpu:          gpuInfoList,
		Accelerator:  accInfoList,
		KeyValueList: keyValueList,
	}
	return vmSpecInfo
}

func (vmSpecHandler *AzureVmSpecHandler) ListVMSpec() ([]*irs.VMSpecInfo, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmSpecHandler.Region, call.VMSPEC, VMSpec, "ListVMSpec()")

	start := call.Start()

	var vmSpecList []*armcompute.VirtualMachineSize

	pager := vmSpecHandler.Client.NewListPager(vmSpecHandler.Region.Region, nil)

	for pager.More() {
		page, err := pager.NextPage(vmSpecHandler.Ctx)
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to Get VMSpec. err = %s", err))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return nil, getErr
		}

		for _, vmSpec := range page.Value {
			vmSpecList = append(vmSpecList, vmSpec)
		}
	}

	// Get ResourceSKU information for enhanced capabilities
	var skuMap map[string]*armcompute.ResourceSKU
	if vmSpecHandler.ResourceSKUsClient != nil {
		skuMap = make(map[string]*armcompute.ResourceSKU)

		skuPager := vmSpecHandler.ResourceSKUsClient.NewListPager(&armcompute.ResourceSKUsClientListOptions{
			Filter: toStrPtr(fmt.Sprintf("location eq '%s'", vmSpecHandler.Region.Region)),
		})

		for skuPager.More() {
			skuPage, err := skuPager.NextPage(vmSpecHandler.Ctx)
			if err != nil {
				cblogger.Warnf("Failed to get ResourceSKU information for region %s: %s", vmSpecHandler.Region.Region, err)
				break
			}

			for _, sku := range skuPage.Value {
				if sku.Name != nil && sku.ResourceType != nil && *sku.ResourceType == "virtualMachines" {
					skuMap[*sku.Name] = sku
				}
			}
		}
	}

	LoggingInfo(hiscallInfo, start)

	vmSpecInfoList := make([]*irs.VMSpecInfo, len(vmSpecList))
	for i, spec := range vmSpecList {
		var resourceSKU *armcompute.ResourceSKU
		if spec.Name != nil && skuMap != nil {
			resourceSKU = skuMap[*spec.Name]
		}
		vmSpecInfoList[i] = setterVmSpec(vmSpecHandler.Region.Region, spec, resourceSKU)
	}
	return vmSpecInfoList, nil
}

func (vmSpecHandler *AzureVmSpecHandler) GetVMSpec(Name string) (irs.VMSpecInfo, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmSpecHandler.Region, call.VMSPEC, Name, "GetVMSpec()")

	start := call.Start()

	var vmSpecList []*armcompute.VirtualMachineSize

	pager := vmSpecHandler.Client.NewListPager(vmSpecHandler.Region.Region, nil)

	for pager.More() {
		page, err := pager.NextPage(vmSpecHandler.Ctx)
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to Get VMSpec. err = %s", err))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return irs.VMSpecInfo{}, getErr
		}

		for _, vmSpec := range page.Value {
			vmSpecList = append(vmSpecList, vmSpec)
		}
	}

	// Get ResourceSKU information for the specific VM
	// Filter by location only, and match the name below: the Resource SKUs API supports only the
	// location filter, and adding a name condition made it return SKUs of all regions (about 40s
	// instead of about 3s in northeurope).
	var resourceSKU *armcompute.ResourceSKU
	if vmSpecHandler.ResourceSKUsClient != nil {
		skuPager := vmSpecHandler.ResourceSKUsClient.NewListPager(&armcompute.ResourceSKUsClientListOptions{
			Filter: toStrPtr(fmt.Sprintf("location eq '%s'", vmSpecHandler.Region.Region)),
		})

		for skuPager.More() {
			skuPage, err := skuPager.NextPage(vmSpecHandler.Ctx)
			if err != nil {
				cblogger.Warnf("Failed to get ResourceSKU information for %s: %s", Name, err)
				break
			}

			for _, sku := range skuPage.Value {
				if sku.Name != nil && *sku.Name == Name && sku.ResourceType != nil && *sku.ResourceType == "virtualMachines" {
					resourceSKU = sku
					break
				}
			}
			if resourceSKU != nil {
				break
			}
		}
	}

	for _, spec := range vmSpecList {
		if Name == *spec.Name {
			LoggingInfo(hiscallInfo, start)
			vmSpecInfo := setterVmSpec(vmSpecHandler.Region.Region, spec, resourceSKU)
			return *vmSpecInfo, nil
		}
	}
	getErr := errors.New(fmt.Sprintf("Failed to Get VMSpec. err = Not Exist"))
	cblogger.Error(getErr.Error())
	LoggingError(hiscallInfo, getErr)
	return irs.VMSpecInfo{}, getErr
}

func (vmSpecHandler *AzureVmSpecHandler) ListOrgVMSpec() (string, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmSpecHandler.Region, call.VMSPEC, VMSpec, "ListOrgVMSpec()")

	start := call.Start()

	var vmSpecList []*armcompute.VirtualMachineSize

	pager := vmSpecHandler.Client.NewListPager(vmSpecHandler.Region.Region, nil)

	for pager.More() {
		page, err := pager.NextPage(vmSpecHandler.Ctx)
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to List OrgVMSpec. err = %s", err))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return "", getErr
		}

		for _, vmSpec := range page.Value {
			vmSpecList = append(vmSpecList, vmSpec)
		}
	}

	LoggingInfo(hiscallInfo, start)

	var jsonResult struct {
		Result []*armcompute.VirtualMachineSize `json:"list"`
	}
	jsonResult.Result = vmSpecList
	jsonBytes, err := json.Marshal(jsonResult)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List OrgVMSpec. err = %s", err))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return "", getErr
	}

	jsonString := string(jsonBytes)
	return jsonString, nil
}

func (vmSpecHandler *AzureVmSpecHandler) GetOrgVMSpec(Name string) (string, error) {
	// log HisCall
	hiscallInfo := GetCallLogScheme(vmSpecHandler.Region, call.VMSPEC, Name, "GetOrgVMSpec()")

	start := call.Start()

	var vmSpecList []*armcompute.VirtualMachineSize

	pager := vmSpecHandler.Client.NewListPager(vmSpecHandler.Region.Region, nil)

	for pager.More() {
		page, err := pager.NextPage(vmSpecHandler.Ctx)
		if err != nil {
			getErr := errors.New(fmt.Sprintf("Failed to List OrgVMSpec. err = %s", err))
			cblogger.Error(getErr.Error())
			LoggingError(hiscallInfo, getErr)
			return "", getErr
		}

		for _, vmSpec := range page.Value {
			vmSpecList = append(vmSpecList, vmSpec)
		}
	}

	LoggingInfo(hiscallInfo, start)

	for _, spec := range vmSpecList {
		if Name == *spec.Name {
			jsonBytes, err := json.Marshal(spec)
			if err != nil {
				getErr := errors.New(fmt.Sprintf("Failed to Get OrgVMSpec. err = %s", err.Error()))
				cblogger.Error(getErr.Error())
				LoggingError(hiscallInfo, getErr)
				return "", getErr
			}

			jsonString := string(jsonBytes)
			return jsonString, nil
		}
	}
	getErr := errors.New(fmt.Sprintf("Failed to Get OrgVMSpec. err = Not Exist"))
	cblogger.Error(getErr.Error())
	LoggingError(hiscallInfo, getErr)
	return "", getErr
}

// getSkuCapability returns the value of the named ResourceSKU capability ("" if not found).
func getSkuCapability(resourceSKU *armcompute.ResourceSKU, name string) string {
	if resourceSKU == nil {
		return ""
	}
	for _, capability := range resourceSKU.Capabilities {
		if capability.Name != nil && capability.Value != nil && *capability.Name == name {
			return *capability.Value
		}
	}
	return ""
}

// azureResourceDiskSizeGiB returns the temporary (resource) disk size in GiB.
// ResourceDiskSizeInMB is labeled MB but is MiB (D2ds_v5: 76800 = 75 GiB, measured in a VM).
// Returns "0" when the field has no value or the size has no temporary disk.
func azureResourceDiskSizeGiB(sizeMiB *int32) string {
	if sizeMiB == nil {
		return "0"
	}
	return irs.ConvertMiBToGiBInt64(int64(*sizeMiB))
}

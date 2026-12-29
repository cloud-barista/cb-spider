package resources

import (
	"errors"
	"strconv"
	"strings"

	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AlibabaVmSpecHandler struct {
	Region idrv.RegionInfo
	Client *ecs.Client
}

// Extract the instance spec info
func ExtractVMSpecInfo(Region string, instanceTypeInfo ecs.InstanceType) irs.VMSpecInfo {
	cblogger.Infof("ExtractVMSpecInfo : Region:[%s] / SpecName:[%s]", Region, instanceTypeInfo.InstanceTypeFamily)

	vCpuInfo := irs.VCpuInfo{
		Count:    "-1",
		ClockGHz: "-1",
	}
	gpuInfoList := []irs.GpuInfo{}

	// default values
	gpuInfo := irs.GpuInfo{
		Count:           "-1",
		Model:           "NA",
		Mfr:             "NA",
		MemSizeGiB:      "-1",
		TotalMemSizeGiB: "-1",
	}

	if instanceTypeInfo.GPUAmount != 0 {
		gpuInfo.Count = strconv.Itoa(instanceTypeInfo.GPUAmount)
		if instanceTypeInfo.GPUSpec != "" {
			gpuInfo.Model = strings.ToUpper(instanceTypeInfo.GPUSpec)
			gpu := strings.Split(instanceTypeInfo.GPUSpec, " ") // "Nvidia Tesla P4"
			if len(gpu) > 0 {
				gpuInfo.Mfr = strings.ToUpper(gpu[0])
				cblogger.Infof("Manufacturer Information Extraction: Original[%s] / Extracted[%s]", instanceTypeInfo.GPUSpec, gpuInfo.Mfr)
			}
		}

		// GPUMemorySize is the GPU memory per GPU in GiB; the CSP gives 0 when it has no value
		gpuInfo.MemSizeGiB = strconv.FormatFloat(instanceTypeInfo.GPUMemorySize, 'f', -1, 64)
		gpuInfo.TotalMemSizeGiB = strconv.FormatFloat(instanceTypeInfo.GPUMemorySize*float64(instanceTypeInfo.GPUAmount), 'f', -1, 64)

		gpuInfoList = append(gpuInfoList, gpuInfo)
	}

	// The result has no Region, so use the queried Region
	vmSpecInfo := irs.VMSpecInfo{
		Region: Region,
	}

	// vCPU info - Count
	//if !reflect.ValueOf(&instanceTypeInfo.CpuCoreCount).IsNil() {
	vCpuInfo.Count = strconv.Itoa(instanceTypeInfo.CpuCoreCount)
	//}

	vmSpecInfo.VCpu = vCpuInfo

	vmSpecInfo.Gpu = gpuInfoList

	//if !reflect.ValueOf(&instanceTypeInfo.InstanceTypeId).IsNil() {
	vmSpecInfo.Name = instanceTypeInfo.InstanceTypeId
	//}

	vmSpecInfo.MemSizeMiB = strconv.FormatFloat(instanceTypeInfo.MemorySize*1024, 'f', 0, 64) // GiB (real) to MiB
	//}

	// Local disks: LocalStorageCapacity (GiB per disk) x LocalStorageAmount; "0" when there is no local disk
	vmSpecInfo.DiskSizeGiB = alibabaLocalStorageSizeGiB(instanceTypeInfo.LocalStorageCapacity, instanceTypeInfo.LocalStorageAmount)

	vmSpecInfo.KeyValueList = irs.StructToKeyValueList(instanceTypeInfo)

	return vmSpecInfo
}

// describeAllInstanceTypes fetches every instance type for a region, following
// the DescribeInstanceTypes NextToken cursor until it's exhausted.
func describeAllInstanceTypes(client *ecs.Client, region string) ([]ecs.InstanceType, error) {
	return describeInstanceTypes(client, region, nil)
}

// describeInstanceTypes returns the instance types of the region.
// When names is not empty, only those instance types are requested from the CSP,
// which is much faster than retrieving all instance types (about 2,000 per region).
func describeInstanceTypes(client *ecs.Client, region string, names []string) ([]ecs.InstanceType, error) {
	var allTypes []ecs.InstanceType
	nextToken := ""
	for {
		request := ecs.CreateDescribeInstanceTypesRequest()
		request.Scheme = "https"
		request.RegionId = region
		if len(names) > 0 {
			request.InstanceTypes = &names
		}
		if nextToken != "" {
			request.NextToken = nextToken
		}

		resp, err := client.DescribeInstanceTypes(request)
		if err != nil {
			return nil, err
		}

		allTypes = append(allTypes, resp.InstanceTypes.InstanceType...)
		if resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}
	return allTypes, nil
}

func (vmSpecHandler *AlibabaVmSpecHandler) ListVMSpec() ([]*irs.VMSpecInfo, error) {
	Region := vmSpecHandler.Region.Region
	cblogger.Infof("Start ListVMSpec(Session Region:[%s])", Region)
	var vMSpecInfoList []*irs.VMSpecInfo

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   Region,
		ResourceType: call.VMSPEC,
		ResourceName: "ListVMSpec()",
		CloudOSAPI:   "DescribeInstanceTypes()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	instanceTypes, err := describeAllInstanceTypes(vmSpecHandler.Client, Region)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Errorf("Unable to get ListVMSpec - %v", err)
		return vMSpecInfoList, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("Number of Retrieved Instance Types : ", len(instanceTypes))
	for _, curInstance := range instanceTypes {
		cblogger.Infof("[%s] VM Retrieve Specification Information", curInstance.InstanceTypeFamily)
		vMSpecInfo := ExtractVMSpecInfo(Region, curInstance)
		vMSpecInfoList = append(vMSpecInfoList, &vMSpecInfo)
	}
	return vMSpecInfoList, nil
}

func (vmSpecHandler *AlibabaVmSpecHandler) GetVMSpec(Name string) (irs.VMSpecInfo, error) {
	Region := vmSpecHandler.Region.Region
	cblogger.Infof("Start GetVMSpec(Session Region:[%s], Name:[%s])", Region, Name)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   Region,
		ResourceType: call.VMSPEC,
		ResourceName: "Region:" + Region + "/ Name:" + Name,
		CloudOSAPI:   "DescribeInstanceTypes()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	instanceTypes, err := describeInstanceTypes(vmSpecHandler.Client, Region, []string{Name})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Errorf("Unable to get GetVMSpec - %v", err)
		return irs.VMSpecInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("Number of Retrieved Instance Types : ", len(instanceTypes))

	if len(instanceTypes) < 1 {
		return irs.VMSpecInfo{}, errors.New("Notfound: '" + Name + "'Cannot find Spec information for the specified item.")
	}

	var vMSpecInfo irs.VMSpecInfo
	// only the requested instance type is retrieved, but match the name again to be safe
	for _, curInstance := range instanceTypes {
		cblogger.Debugf("[%s]", curInstance.InstanceTypeId)
		if Name == curInstance.InstanceTypeId {
			cblogger.Debugf("===> [%s]", curInstance.InstanceTypeId)
			cblogger.Infof("[%s] VM Retrieve Specification Information", curInstance.InstanceTypeId)
			vMSpecInfo = ExtractVMSpecInfo(Region, curInstance)
			break
		}
	}

	return vMSpecInfo, nil
}

// Return Alibaba Cloud's info as JSON without processing.
func (vmSpecHandler *AlibabaVmSpecHandler) ListOrgVMSpec() (string, error) {
	Region := vmSpecHandler.Region.Region
	cblogger.Infof("Start ListOrgVMSpec(Session Region:[%s])", Region)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   Region,
		ResourceType: call.VMSPEC,
		ResourceName: "ListOrgVMSpec()",
		CloudOSAPI:   "DescribeInstanceTypes()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	instanceTypes, err := describeAllInstanceTypes(vmSpecHandler.Client, Region)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Errorf("Unable to get ListOrgVMSpec - %v", err)
		return "", err
	}
	callogger.Info(call.String(callLogInfo))

	jsonString, errJson := ConvertJsonString(ecs.InstanceTypesInDescribeInstanceTypes{InstanceType: instanceTypes})
	if errJson != nil {
		cblogger.Error(errJson)
	}
	return jsonString, errJson
}

func (vmSpecHandler *AlibabaVmSpecHandler) GetOrgVMSpec(Name string) (string, error) {
	Region := vmSpecHandler.Region.Region
	cblogger.Infof("Start GetOrgVMSpec(Session Region:[%s], Name:[%s])", Region, Name)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   Region,
		ResourceType: call.VMSPEC,
		ResourceName: "Region:" + Region + "/ Name:" + Name,
		CloudOSAPI:   "DescribeInstanceTypes()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	instanceTypes, err := describeInstanceTypes(vmSpecHandler.Client, Region, []string{Name})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Errorf("Unable to get GetVMSpec - %v", err)
		return "", err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Info("Number of Retrieved Instance Types : ", len(instanceTypes))

	if len(instanceTypes) < 1 {
		return "", errors.New(Name + "Cannot find Spec information for the specified item.")
	}

	var jsonString string
	var errJson error
	// only the requested instance type is retrieved, but match the name again to be safe
	for _, curInstance := range instanceTypes {
		cblogger.Debugf("[%s]", curInstance.InstanceTypeId)
		if Name == curInstance.InstanceTypeId {
			cblogger.Debugf("===> [%s]", curInstance.InstanceTypeId)
			cblogger.Infof("[%s] VM Retrieve Specification Information", curInstance.InstanceTypeId)

			jsonString, errJson = ConvertJsonString(curInstance)
			if errJson != nil {
				cblogger.Error(errJson)
				return "", errJson
			}

			break
		}
	}

	return jsonString, nil
}

// alibabaLocalStorageSizeGiB returns the total local disk size in GiB.
// LocalStorageCapacity is the size of each local disk in GiB, LocalStorageAmount is the number of disks.
func alibabaLocalStorageSizeGiB(capacityGiB int64, amount int) string {
	if capacityGiB <= 0 {
		return "0"
	}
	if amount < 1 {
		amount = 1
	}
	return strconv.FormatInt(capacityGiB*int64(amount), 10)
}

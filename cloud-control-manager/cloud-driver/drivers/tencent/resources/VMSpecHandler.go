package resources

import (
	"errors"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	cvm "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cvm/v20170312"
)

type TencentVmSpecHandler struct {
	Region idrv.RegionInfo
	Client *cvm.Client
}

// TODO: query by zone ID, not by region
func (vmSpecHandler *TencentVmSpecHandler) ListVMSpec() ([]*irs.VMSpecInfo, error) {

	zoneId := vmSpecHandler.Region.Zone
	//zoneId := Region
	cblogger.Infof("Session Zone : [%s]", zoneId)
	if zoneId == "" {
		cblogger.Error("Connection information does not contain Zone information.")
		return nil, errors.New("Connection information does not contain Zone information.")
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   vmSpecHandler.Region.Zone,
		ResourceType: call.VMSPEC,
		ResourceName: "ListVMSpec()",
		CloudOSAPI:   "DescribeInstanceTypeConfigs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := cvm.NewDescribeZoneInstanceConfigInfosRequest()
	// request := cvm.NewDescribeInstanceTypeConfigsRequest()
	request.Filters = []*cvm.Filter{
		&cvm.Filter{
			Name:   common.StringPtr("zone"),
			Values: common.StringPtrs([]string{zoneId}),
		},
	}
	callLogStart := call.Start()
	response, err := vmSpecHandler.Client.DescribeZoneInstanceConfigInfos(request)
	// response, err := vmSpecHandler.Client.DescribeInstanceTypeConfigs(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		return nil, err
	}

	callogger.Info(call.String(callLogInfo))

	var vmSpecInfoList []*irs.VMSpecInfo
	for _, curSpec := range response.Response.InstanceTypeQuotaSet {
		cblogger.Debugf("[%s] VM Spec Information Processing", *curSpec.InstanceType)

		vmSpecInfo := extractVmSpec(curSpec)
		vmSpecInfoList = append(vmSpecInfoList, &vmSpecInfo)
	}

	// for _, curSpec := range response.Response.InstanceTypeConfigSet {

	// 	vmSpecInfo := ExtractVMSpecInfo(curSpec)
	// 	vmSpecInfoList = append(vmSpecInfoList, &vmSpecInfo)
	// }

	cblogger.Debug(vmSpecInfoList)
	return vmSpecInfoList, nil
}

// name = "MA5.LARGE32"
// name = "S2.SMALL1"
// name = "GN7.20XLARGE320"
func (vmSpecHandler *TencentVmSpecHandler) GetVMSpec(name string) (irs.VMSpecInfo, error) {
	cblogger.Infof("Spec Name:[%s]", name)

	zoneId := vmSpecHandler.Region.Zone
	//zoneId := Region
	cblogger.Infof("Session Zone : [%s]", zoneId)
	if zoneId == "" {
		cblogger.Error("Connection information does not contain Zone information.")
		return irs.VMSpecInfo{}, errors.New("Connection information does not contain Zone information.")
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   vmSpecHandler.Region.Zone,
		ResourceType: call.VMSPEC,
		ResourceName: name,
		CloudOSAPI:   "DescribeInstanceTypeConfigs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	//request := cvm.NewDescribeInstanceTypeConfigsRequest()
	request := cvm.NewDescribeZoneInstanceConfigInfosRequest()
	request.Filters = []*cvm.Filter{
		&cvm.Filter{
			Name:   common.StringPtr("zone"), // filter by zone
			Values: common.StringPtrs([]string{zoneId}),
		},
		&cvm.Filter{
			Name:   common.StringPtr("instance-type"), // filter by instance type
			Values: common.StringPtrs([]string{name}),
		},
	}
	callLogStart := call.Start()
	//response, err := vmSpecHandler.Client.DescribeInstanceTypeConfigs(request)
	response, err := vmSpecHandler.Client.DescribeZoneInstanceConfigInfos(request)

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		return irs.VMSpecInfo{}, err
	}

	callogger.Info(call.String(callLogInfo))

	if len(response.Response.InstanceTypeQuotaSet) > 0 { // entries differ only by charge plan, so the first one is fine
		vmSpecInfo := extractVmSpec(response.Response.InstanceTypeQuotaSet[0])
		cblogger.Debug(vmSpecInfo)
		return vmSpecInfo, nil
	} else {
		return irs.VMSpecInfo{}, errors.New("No information found")
	}
}

func (vmSpecHandler *TencentVmSpecHandler) ListOrgVMSpec() (string, error) {

	zoneId := vmSpecHandler.Region.Zone
	//zoneId := Region
	cblogger.Infof("Session Zone : [%s]", zoneId)
	if zoneId == "" {
		cblogger.Error("Connection information does not contain Zone information.")
		return "", errors.New("Connection information does not contain Zone information.")
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   vmSpecHandler.Region.Zone,
		ResourceType: call.VMSPEC,
		ResourceName: "ListOrgVMSpec()",
		CloudOSAPI:   "DescribeInstanceTypeConfigs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := cvm.NewDescribeInstanceTypeConfigsRequest()
	request.Filters = []*cvm.Filter{
		&cvm.Filter{
			Name:   common.StringPtr("zone"),
			Values: common.StringPtrs([]string{zoneId}),
		},
	}
	callLogStart := call.Start()
	response, err := vmSpecHandler.Client.DescribeInstanceTypeConfigs(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		return "", err
	}

	callogger.Info(call.String(callLogInfo))

	jsonString, errJson := ConvertJsonString(response.Response.InstanceTypeConfigSet)
	if errJson != nil {
		cblogger.Error(errJson)
		return "", errJson
	}
	cblogger.Debug(jsonString)
	return jsonString, errJson
}

func (vmSpecHandler *TencentVmSpecHandler) GetOrgVMSpec(Name string) (string, error) {
	cblogger.Infof("Spec Name:[%s]", Name)

	zoneId := vmSpecHandler.Region.Zone
	//zoneId := Region
	cblogger.Infof("Session Zone : [%s]", zoneId)
	if zoneId == "" {
		cblogger.Error("Connection information does not contain Zone information.")
		return "", errors.New("Connection information does not contain Zone information.")
	}

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   vmSpecHandler.Region.Zone,
		ResourceType: call.VMSPEC,
		ResourceName: Name,
		CloudOSAPI:   "DescribeInstanceTypeConfigs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := cvm.NewDescribeInstanceTypeConfigsRequest()
	request.Filters = []*cvm.Filter{
		&cvm.Filter{
			Name:   common.StringPtr("zone"),
			Values: common.StringPtrs([]string{zoneId}),
		},
		&cvm.Filter{
			Name:   common.StringPtr("instance-type"), // filter by instance type
			Values: common.StringPtrs([]string{Name}),
		},
	}
	callLogStart := call.Start()
	response, err := vmSpecHandler.Client.DescribeInstanceTypeConfigs(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		return "", err
	}

	callogger.Info(call.String(callLogInfo))

	if len(response.Response.InstanceTypeConfigSet) > 0 {
		jsonString, errJson := ConvertJsonString(response.Response.InstanceTypeConfigSet[0])
		if errJson != nil {
			cblogger.Error(errJson)
			return "", errJson
		}
		cblogger.Debug(jsonString)
		return jsonString, errJson
	} else {

		return "", errors.New("Unable to find information")

	}
}

func extractVmSpec(instanceTypeInfo *cvm.InstanceTypeQuotaItem) irs.VMSpecInfo {
	vCpuInfo := irs.VCpuInfo{}
	// gpuInfoList := []irs.GpuInfo{}

	// basic info
	vmSpecInfo := irs.VMSpecInfo{
		Name:   *instanceTypeInfo.InstanceType,
		Region: *instanceTypeInfo.Zone,
	}

	// memory
	if !reflect.ValueOf(instanceTypeInfo.Memory).IsNil() {
		vmSpecInfo.MemSizeMiB = irs.ConvertGiBToMiBInt64(*instanceTypeInfo.Memory)
	}

	// vCPU count
	if !reflect.ValueOf(instanceTypeInfo.Cpu).IsNil() {
		vCpuInfo.Count = strconv.FormatInt(*instanceTypeInfo.Cpu, 10)

		// Extract the clock
		//"Frequency": "-/3.1GHz", "Frequency": "2.5GHz/-", "Frequency": "2.5GHz/3.1GHz",

		parts := strings.Split(derefString(instanceTypeInfo.Frequency), "/")
		var targetClock string

		if parts[0] != "-" {
			targetClock = parts[0] // prefer the base frequency
		} else if len(parts) > 1 && parts[1] != "-" {
			targetClock = parts[1] // use the max turbo frequency
		} else {
			targetClock = "-1"
		}

		re := regexp.MustCompile(`[-+]?([0-9]*\.[0-9]+|[0-9]+)`)
		match := re.FindString(targetClock)

		if match != "" {
			//targetClock = match
			vCpuInfo.ClockGHz = match
		} else {
			vCpuInfo.ClockGHz = "-1"
		}

	}
	vmSpecInfo.VCpu = vCpuInfo

	gpuInfoList := []irs.GpuInfo{}
	// GPU instances. Gpu can be absent for a non-GPU type: read it as 0.
	var gpuCount int64
	if instanceTypeInfo.Gpu != nil {
		gpuCount = *instanceTypeInfo.Gpu
	}
	val := reflect.ValueOf(gpuCount)
	//val int64 :: int64 ::: 4
	cblogger.Debug("instanceTypeInfo.Gpu val ", val.Kind(), " :: ", reflect.Int64, " ::: ", val.Int())
	//if !reflect.ValueOf(*instanceTypeInfo.Gpu).IsNil() {
	if val.Kind() == reflect.Int64 && val.Int() > 0 {
		//vmSpecInfo.Gpu = []irs.GpuInfo{irs.GpuInfo{Count: strconv.FormatInt(*instanceTypeInfo.GPU, 10)}}
		//GPUInfo

		// defaults
		gpuInfo := irs.GpuInfo{
			Count:          "-1",
			Model:          "NA",
			Mfr:            "NA",
			MemSizeGB:      "-1",
			TotalMemSizeGB: "-1",
		}
		gpuInfo.Count = strconv.FormatInt(gpuCount, 10)

		gpuInfoList = append(gpuInfoList, gpuInfo)
	} else {
		cblogger.Debug("val.Kind() == reflect.Int64", val.Kind() == reflect.Int64)
		cblogger.Debug("val.Int() > 0", val.Int() > 0)
	}
	vmSpecInfo.Gpu = gpuInfoList

	// Disk   string    `json:"Disk" validate:"required" example:"8"`           // Disk size in GB, "-1" when not applicable
	vmSpecInfo.DiskSizeGB = "-1"

	vmSpecInfo.KeyValueList = irs.StructToKeyValueList(instanceTypeInfo)

	return vmSpecInfo
}

// Extract the instance spec info
func ExtractVMSpecInfo(instanceTypeInfo *cvm.InstanceTypeConfig) irs.VMSpecInfo {
	cblogger.Debugf("ExtractVMSpecInfo : SpecName:[%s]", *instanceTypeInfo.InstanceType)

	vCpuInfo := irs.VCpuInfo{}
	// gpuInfoList := []irs.GpuInfo{}

	// basic info
	vmSpecInfo := irs.VMSpecInfo{
		Name:   *instanceTypeInfo.InstanceType,
		Region: *instanceTypeInfo.Zone,
	}

	// memory
	if !reflect.ValueOf(instanceTypeInfo.Memory).IsNil() {
		vmSpecInfo.MemSizeMiB = strconv.FormatInt(*instanceTypeInfo.Memory*1024, 10) // Memory is GiB; GiB->MiB (same as extractVmSpec's ConvertGiBToMiBInt64 above)
	}

	// vCPU count
	if !reflect.ValueOf(instanceTypeInfo.CPU).IsNil() {
		vCpuInfo.Count = strconv.FormatInt(*instanceTypeInfo.CPU, 10)
	}
	vmSpecInfo.VCpu = vCpuInfo

	// GPU instances
	if !reflect.ValueOf(instanceTypeInfo.GPU).IsNil() {
		vCpuInfo.Count = strconv.FormatInt(*instanceTypeInfo.GPU, 10)
		vmSpecInfo.Gpu = []irs.GpuInfo{irs.GpuInfo{Count: strconv.FormatInt(*instanceTypeInfo.GPU, 10)}}
	}

	// KeyValue list
	keyValueList, errKeyValue := ConvertKeyValueList(instanceTypeInfo)
	if errKeyValue != nil {

		cblogger.Error(errKeyValue)

	}
	vmSpecInfo.KeyValueList = keyValueList

	return vmSpecInfo
}

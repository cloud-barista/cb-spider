// Proof of Concepts for the Cloud-Barista Multi-Cloud Project.
//      * Cloud-Barista: https://github.com/cloud-barista
//
// NCP VPC VMSpec Handler
//
// by ETRI, 2020.12.
// Updated by ETRI, 2025.02.

package resources

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	// "github.com/davecgh/go-spew/spew"

	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/ncloud"
	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vserver"
	cblog "github.com/cloud-barista/cb-log"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type NcpVpcVMSpecHandler struct {
	CredentialInfo idrv.CredentialInfo
	RegionInfo     idrv.RegionInfo
	VMClient       *vserver.APIClient
}

func init() {
	// cblog is a global variable.
	cblogger = cblog.GetLogger("NCP VPC VMSpecHandler")
}

func (vmSpecHandler *NcpVpcVMSpecHandler) ListVMSpec() ([]*irs.VMSpecInfo, error) {
	cblogger.Info("NCP VPC Cloud driver: called ListVMSpec()!")
	InitLog()
	callLogInfo := GetCallLogScheme(vmSpecHandler.RegionInfo.Zone, call.VMSPEC, "ListVMSpec()", "ListVMSpec()")

	imageHandler := NcpVpcImageHandler{
		RegionInfo: vmSpecHandler.RegionInfo, //CAUTION!!
		VMClient:   vmSpecHandler.VMClient,
	}
	imgListResult, err := imageHandler.ListImage()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the NCP Image list!! : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	vmSpecMap := make(map[string]*irs.VMSpecInfo)
	var zoneCode *string
	if vmSpecHandler.RegionInfo.Zone == "" { // this case used by PriceInfoHandler
		zoneCode = nil
	} else {
		zoneCode = &vmSpecHandler.RegionInfo.Zone
	}
	for _, image := range imgListResult {
		cblogger.Debugf("\n### Lookup by NCP VPC Image ID(ImageProductCode) : [%s]", image.IId.SystemId)
		vmSpecReq := vserver.GetServerSpecListRequest{
			RegionCode:    &vmSpecHandler.RegionInfo.Region,
			ZoneCode:      zoneCode,
			ServerImageNo: ncloud.String(image.IId.SystemId), // ***** Caution : Mandatory. *****
		}
		callLogStart := call.Start()
		result, err := vmSpecHandler.VMClient.V2Api.GetServerSpecList(&vmSpecReq)
		if err != nil {
			rtnErr := logAndReturnError(callLogInfo, "Failed to Get VMSpec list from NCP VPC : ", err)
			return nil, rtnErr
		}
		LoggingInfo(callLogInfo, callLogStart)

		if len(result.ServerSpecList) < 1 {
			cblogger.Info("# VMSpec info corresponding to the Image ID does Not Exist!!")
			continue // some region may not have VMSpec related specific image
		} else {
			for _, vmSpec := range result.ServerSpecList {
				vmSpecInfo := vmSpecHandler.mappingVMSpecInfo(image.IId.SystemId, vmSpec)
				if existingSpec, exists := vmSpecMap[vmSpecInfo.Name]; exists {
					// If the VMSpec already exists, add the image ID to the corresponding images list in KeyValueList
					for i, kv := range existingSpec.KeyValueList {
						if kv.Key == "CorrespondingImageIds" {
							existingSpec.KeyValueList[i].Value += "," + image.IId.SystemId
							break
						}
					}
				} else {
					vmSpecInfo.KeyValueList = append(vmSpecInfo.KeyValueList, irs.KeyValue{Key: "CorrespondingImageIds", Value: image.IId.SystemId})
					vmSpecMap[vmSpecInfo.Name] = &vmSpecInfo
				}
			}
		}
	}

	var vmSpecInfoList []*irs.VMSpecInfo
	for _, specInfo := range vmSpecMap {
		vmSpecInfoList = append(vmSpecInfoList, specInfo)
	}
	return vmSpecInfoList, nil
}

func (vmSpecHandler *NcpVpcVMSpecHandler) GetVMSpec(specName string) (irs.VMSpecInfo, error) {
	cblogger.Info("NCP VPC Cloud driver: called GetVMSpec()!")
	InitLog()
	callLogInfo := GetCallLogScheme(vmSpecHandler.RegionInfo.Zone, call.VMSPEC, specName, "GetVMSpec()")

	if strings.EqualFold(specName, "") {
		newErr := fmt.Errorf("Invalid specName!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMSpecInfo{}, newErr
	}

	// Note!!) Use ListVMSpec() to include 'CorrespondingImageIds' parameter.
	specListResult, err := vmSpecHandler.ListVMSpec()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the VMSpec info list!! : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return irs.VMSpecInfo{}, newErr
	}

	for _, spec := range specListResult {
		if strings.EqualFold(spec.Name, specName) {
			return *spec, nil
		}
	}
	return irs.VMSpecInfo{}, errors.New("Failed to find the VMSpec info : '" + specName)
}

func (vmSpecHandler *NcpVpcVMSpecHandler) ListOrgVMSpec() (string, error) {
	cblogger.Info("NCP VPC Cloud driver: called ListOrgVMSpec()!")
	InitLog()
	callLogInfo := GetCallLogScheme(vmSpecHandler.RegionInfo.Zone, call.VMSPEC, "ListOrgVMSpec()", "ListOrgVMSpec()")

	vmSpecList, err := vmSpecHandler.getNcpVpcVMSpecList()
	if err != nil {
		newErr := fmt.Errorf("Failed to Get the VMSpec info list!! : [%v]", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}

	jsonString, cvtErr := ConvertJsonString(vmSpecList)
	if cvtErr != nil {
		newErr := fmt.Errorf("Failed to Convert JSON to String : [%v]", cvtErr)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}
	return jsonString, nil
}

func (vmSpecHandler *NcpVpcVMSpecHandler) GetOrgVMSpec(specName string) (string, error) {
	cblogger.Info("NCP VPC Cloud driver: called GetOrgVMSpec()!")
	InitLog()
	callLogInfo := GetCallLogScheme(vmSpecHandler.RegionInfo.Zone, call.VMSPEC, specName, "GetOrgVMSpec()")

	if strings.EqualFold(specName, "") {
		newErr := fmt.Errorf("Invalid specName!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}

	vmSpec, err := vmSpecHandler.getNcpVpcVMSpec(specName)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get VMSpec from NCP VPC : ", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}

	jsonString, cvtErr := ConvertJsonString(vmSpec)
	if cvtErr != nil {
		rtnErr := logAndReturnError(callLogInfo, "Failed to Convert JSON to String : ", cvtErr)
		return "", rtnErr
	}
	return jsonString, nil
}

// func (vmSpecHandler *NcpVpcVMSpecHandler) mappingVMSpecInfo(ImageId string, NcpVMSpec *vserver.Product) irs.VMSpecInfo {
func (vmSpecHandler *NcpVpcVMSpecHandler) mappingVMSpecInfo(ImageId string, vmSpec *vserver.ServerSpec) irs.VMSpecInfo {
	cblogger.Debug("NCP VPC Cloud driver: called mappingVMSpecInfo()!")

	if strings.EqualFold(ImageId, "") {
		newErr := fmt.Errorf("Invalid ImageId!!")
		cblogger.Error(newErr.Error())
		return irs.VMSpecInfo{}
	}

	vmSpecInfo := irs.VMSpecInfo{
		Region:     vmSpecHandler.RegionInfo.Region,
		Name:       *vmSpec.ServerSpecCode,
		VCpu:       irs.VCpuInfo{Count: String(*vmSpec.CpuCount), ClockGHz: "-1"},
		MemSizeMiB: irs.ConvertByteToMiBInt64(int64(*vmSpec.MemorySize)), // Byte -> MiB
		// ServerSpec has no local disk field; the "Disk" in the description is the root block storage
		DiskSizeGiB: "-1",

		KeyValueList: irs.StructToKeyValueList(vmSpec),
	}

	// If the GPU count is not nil, add the GPU information to the VMSpecInfo.
	// Bare metal GPU specs have no GpuCount, only the description (ex: "NVIDIA H200 GPU 8EA, ..."): take the count from it.
	description := ""
	if vmSpec.ServerSpecDescription != nil {
		description = *vmSpec.ServerSpecDescription
	}
	if vmSpec.GpuCount != nil {
		vmSpecInfo.Gpu = []irs.GpuInfo{parseGpuInfo(*vmSpec.GpuCount, description)}
	} else if count, ok := ncpGpuCountFromDescription(description); ok {
		vmSpecInfo.Gpu = []irs.GpuInfo{parseGpuInfo(count, description)}
	}

	return vmSpecInfo
}

// ncpGpuCountRegex gets the GPU count from a GPU server spec description: "... GPU <n>EA, ..."
var ncpGpuCountRegex = regexp.MustCompile(`\bGPU\s+(\d+)EA\b`)

// ncpGpuCountFromDescription returns the GPU count in a spec description, ok is false if there is none.
func ncpGpuCountFromDescription(description string) (int32, bool) {
	m := ncpGpuCountRegex.FindStringSubmatch(description)
	if m == nil {
		return 0, false
	}
	count, err := strconv.Atoi(m[1])
	if err != nil || count <= 0 {
		return 0, false
	}
	return int32(count), true
}

// ncpGpuModelRegex gets the GPU model from a GPU server spec description: "<Mfr> <Model> GPU <n>EA, ..."
var ncpGpuModelRegex = regexp.MustCompile(`^(?:NVIDIA|Tesla)\s+(\S+(?:\s+\S+)*?)\s+GPU\s+\d+EA`)

func parseGpuInfo(gpuCount int32, description string) (gpuInfo irs.GpuInfo) {
	gpuInfo = irs.GpuInfo{
		Count:      strconv.Itoa(int(gpuCount)),
		Mfr:        "NA",
		Model:      "NA",
		MemSizeGiB: "-1",
	}

	if !strings.Contains(description, "GPU") {
		return
	}

	// Manufacturer
	if strings.Contains(description, "NVIDIA") {
		gpuInfo.Mfr = "NVIDIA"
	} else if strings.Contains(description, "Tesla") {
		gpuInfo.Mfr = "NVIDIA"
	}

	// Model
	if strings.Contains(description, "A100P") {
		gpuInfo.Model = "A100P"
	} else if strings.Contains(description, "T4") {
		gpuInfo.Model = "TESLA T4"
	} else if modelMatch := ncpGpuModelRegex.FindStringSubmatch(description); len(modelMatch) > 1 {
		// ex) "NVIDIA L4 GPU 1EA, GPUMemory 24GB, ..." => "L4"
		gpuInfo.Model = modelMatch[1]
	}

	// GPU Memory
	memMatch := regexp.MustCompile(`GPUMemory\s+(\d+)GB`).FindStringSubmatch(description)
	if len(memMatch) > 1 {
		gpuInfo.TotalMemSizeGiB = memMatch[1]
		memSize, err := strconv.Atoi(memMatch[1])
		if err != nil {
			cblogger.Errorf("Failed to convert GPU Memory size to integer : %v", err)
			return irs.GpuInfo{}
		}
		gpuInfo.MemSizeGiB = fmt.Sprintf("%d", int64(memSize)/int64(gpuCount))
	}

	return
}

func (vmSpecHandler *NcpVpcVMSpecHandler) getNcpVpcVMSpecList() ([]*vserver.ServerSpec, error) {
	cblogger.Info("NCP VPC Cloud driver: called getNcpVpcVMSpecList()!")
	InitLog()
	callLogInfo := GetCallLogScheme(vmSpecHandler.RegionInfo.Zone, call.VMSPEC, "getNcpVpcVMSpecList()", "getNcpVpcVMSpecList()")

	imgHandler := NcpVpcImageHandler{
		RegionInfo: vmSpecHandler.RegionInfo,
		VMClient:   vmSpecHandler.VMClient,
	}
	imgListResult, err := imgHandler.ListImage()
	if err != nil {
		rtnErr := logAndReturnError(callLogInfo, "Failed to Get Image Info list :  : ", err)
		return nil, rtnErr
	} else {
		cblogger.Infof("Image list Count of the Region : [%d]", len(imgListResult))
	}

	var vmSpecList []*vserver.ServerSpec
	for _, image := range imgListResult {

		specReq := vserver.GetServerSpecListRequest{
			RegionCode:    &vmSpecHandler.RegionInfo.Region, //CAUTION!!
			ZoneCode:      &vmSpecHandler.RegionInfo.Zone,
			ServerImageNo: ncloud.String(image.IId.SystemId), // ***** Caution : ServerImageNo is mandatory. *****
		}
		callLogStart := call.Start()
		result, err := vmSpecHandler.VMClient.V2Api.GetServerSpecList(&specReq)
		if err != nil {
			rtnErr := logAndReturnError(callLogInfo, "Failed to Get VMSpec list from NCP VPC : ", err)
			return nil, rtnErr
		}
		LoggingInfo(callLogInfo, callLogStart)

		if len(result.ServerSpecList) < 1 {
			rtnErr := logAndReturnError(callLogInfo, "# VMSpec info corresponding to the Image ID does Not Exist!!", "")
			return nil, rtnErr
		} else {
			vmSpecList = append(vmSpecList, result.ServerSpecList...)
		}
	}
	return vmSpecList, nil
}

func (vmSpecHandler *NcpVpcVMSpecHandler) getNcpVpcVMSpec(specName string) (*vserver.ServerSpec, error) {
	cblogger.Info("NCP VPC Cloud driver: called getNcpVpcVMSpec()!")
	InitLog()
	callLogInfo := GetCallLogScheme(vmSpecHandler.RegionInfo.Zone, call.VMSPEC, specName, "getNcpVpcVMSpec()")

	if strings.EqualFold(specName, "") {
		newErr := fmt.Errorf("Invalid specName!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return nil, newErr
	}

	specReq := vserver.GetServerSpecListRequest{
		RegionCode:         &vmSpecHandler.RegionInfo.Region,
		ZoneCode:           &vmSpecHandler.RegionInfo.Zone,
		ServerSpecCodeList: []*string{ncloud.String(specName)},
	}
	callLogStart := call.Start()
	result, err := vmSpecHandler.VMClient.V2Api.GetServerSpecList(&specReq)
	if err != nil {
		if err != nil {
			rtnErr := logAndReturnError(callLogInfo, "Failed to Get VMSpec list from NCP VPC : ", err)
			return nil, rtnErr
		}
	}
	LoggingInfo(callLogInfo, callLogStart)

	if len(result.ServerSpecList) < 1 {
		rtnErr := logAndReturnError(callLogInfo, "The VMSpec Name does Not Exist!!", "")
		return nil, rtnErr
	} else {
		return result.ServerSpecList[0], nil
	}
}

func (vmSpecHandler *NcpVpcVMSpecHandler) getNcpVpcServerProductCode(specName string) (string, error) {
	cblogger.Info("NCP VPC Cloud driver: called getNcpVpcServerProductCode()!")
	InitLog()
	callLogInfo := GetCallLogScheme(vmSpecHandler.RegionInfo.Zone, call.VMSPEC, specName, "getNcpVpcServerProductCode()")

	if strings.EqualFold(specName, "") {
		newErr := fmt.Errorf("Invalid specName!!")
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}

	vmSpec, err := vmSpecHandler.getNcpVpcVMSpec(specName)
	if err != nil {
		newErr := fmt.Errorf("Failed to Get VMSpec from NCP VPC : ", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	}

	if len(*vmSpec.ServerProductCode) < 1 {
		newErr := fmt.Errorf("Failed to Get ServerProductCode from NCP VPC : ", err)
		cblogger.Error(newErr.Error())
		LoggingError(callLogInfo, newErr)
		return "", newErr
	} else {
		return *vmSpec.ServerProductCode, nil
	}
}

// getServerProductCodeForMyImage returns a ServerProductCode for use with MemberServerImageInstanceNo.
// NCP VPC requires querying GetServerProductList with the MyImage number to get compatible product codes;
// the result is matched to the requested spec by CPU count and memory size.
func (vmSpecHandler *NcpVpcVMSpecHandler) getServerProductCodeForMyImage(myImageInstanceNo, specName string) (string, error) {
	cblogger.Info("NCP VPC Cloud driver: called getServerProductCodeForMyImage()!")
	InitLog()

	if strings.EqualFold(myImageInstanceNo, "") || strings.EqualFold(specName, "") {
		return "", fmt.Errorf("Invalid myImageInstanceNo or specName")
	}

	vmSpec, err := vmSpecHandler.getNcpVpcVMSpec(specName)
	if err != nil {
		return "", fmt.Errorf("Failed to Get VMSpec [%s] : [%v]", specName, err)
	}

	productListReq := vserver.GetServerProductListRequest{
		RegionCode:                  ncloud.String(vmSpecHandler.RegionInfo.Region),
		MemberServerImageInstanceNo: ncloud.String(myImageInstanceNo),
	}
	result, err := vmSpecHandler.VMClient.V2Api.GetServerProductList(&productListReq)
	if err != nil {
		return "", fmt.Errorf("Failed to Get ServerProductList for MyImage [%s] : [%v]", myImageInstanceNo, err)
	}
	if len(result.ProductList) < 1 {
		return "", fmt.Errorf("No ServerProduct found for MyImage [%s]", myImageInstanceNo)
	}

	for _, product := range result.ProductList {
		if ncloud.Int32Value(product.CpuCount) == ncloud.Int32Value(vmSpec.CpuCount) &&
			ncloud.Int64Value(product.MemorySize) == ncloud.Int64Value(vmSpec.MemorySize) {
			cblogger.Infof("Matched ServerProductCode [%s] for spec [%s] (CPU:%d, Mem:%d)",
				ncloud.StringValue(product.ProductCode), specName,
				ncloud.Int32Value(product.CpuCount), ncloud.Int64Value(product.MemorySize))
			return ncloud.StringValue(product.ProductCode), nil
		}
	}
	return "", fmt.Errorf("No matching ServerProduct for spec [%s] (CPU:%d, Mem:%d) in MyImage [%s]",
		specName, ncloud.Int32Value(vmSpec.CpuCount), ncloud.Int64Value(vmSpec.MemorySize), myImageInstanceNo)
}

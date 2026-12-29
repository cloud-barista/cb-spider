// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Mock Driver.
//
// by CB-Spider Team, 2020.09.

package resources

import (
	"encoding/json"
	"fmt"
	"sync"

	cblog "github.com/cloud-barista/cb-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

var vmSpecInfoMap map[string][]*irs.VMSpecInfo

// vmSpecMapLock guards vmSpecInfoMap: concurrent map read and write ends the whole process.
var vmSpecMapLock = new(sync.RWMutex)

type MockVMSpecHandler struct {
	MockName string
}

var prepareVMSpecInfoList []*irs.VMSpecInfo

func init() {
	vmSpecInfoMap = make(map[string][]*irs.VMSpecInfo)
}

// Be called before using the User function.
// Called in MockDriver
func PrepareVMSpec(mockName string) {
	cblogger := cblog.GetLogger("CB-SPIDER")
	cblogger.Info("Mock Driver: called prepare()!")

	vmSpecMapLock.Lock()
	defer vmSpecMapLock.Unlock()
	if vmSpecInfoMap[mockName] != nil {
		return
	}

	prepareVMSpecInfoList = []*irs.VMSpecInfo{
		{
			Region: "common-region", Name: "mock-vmspec-01", VCpu: irs.VCpuInfo{Count: "4", ClockGHz: "2.7"}, MemSizeMiB: "32768",
			DiskSizeGB: "", DiskSizeGiB: "-1", Gpu: []irs.GpuInfo{{Count: "2", Mfr: "NVIDIA", Model: "V100", MemSizeGiB: "512", TotalMemSizeGiB: "1024"}}, Accelerator: []irs.AcceleratorInfo{{Type: irs.AcceleratorGPU, Mfr: "NVIDIA", Model: "V100", Count: "2", Fraction: "", MemSizeGiB: "512", TotalMemSizeGiB: "1024"}}, KeyValueList: nil,
		},
		{
			Region: "common-region", Name: "mock-vmspec-02", VCpu: irs.VCpuInfo{Count: "4", ClockGHz: "3.2"}, MemSizeMiB: "32768",
			DiskSizeGB: "", DiskSizeGiB: "-1", Gpu: []irs.GpuInfo{{Count: "1", Mfr: "NVIDIA", Model: "V100", MemSizeGiB: "512", TotalMemSizeGiB: "512"}}, Accelerator: []irs.AcceleratorInfo{{Type: irs.AcceleratorGPU, Mfr: "NVIDIA", Model: "V100", Count: "1", Fraction: "", MemSizeGiB: "512", TotalMemSizeGiB: "512"}}, KeyValueList: nil,
		},
		{
			Region: "common-region", Name: "mock-vmspec-03", VCpu: irs.VCpuInfo{Count: "8", ClockGHz: "2.7"}, MemSizeMiB: "62464",
			DiskSizeGB: "", DiskSizeGiB: "-1", Gpu: nil, Accelerator: nil, KeyValueList: nil,
		},
		{
			Region: "common-region", Name: "mock-vmspec-04", VCpu: irs.VCpuInfo{Count: "8", ClockGHz: "2.7"}, MemSizeMiB: "1024",
			DiskSizeGB: "", DiskSizeGiB: "-1", Gpu: nil, Accelerator: nil, KeyValueList: nil,
		},
	}
	vmSpecInfoMap[mockName] = prepareVMSpecInfoList
}

func (vmSpecHandler *MockVMSpecHandler) ListVMSpec() ([]*irs.VMSpecInfo, error) {
	cblogger := cblog.GetLogger("CB-SPIDER")
	cblogger.Info("Mock Driver: called ListVMSpec()!")

	mockName := vmSpecHandler.MockName

	vmSpecMapLock.RLock()
	defer vmSpecMapLock.RUnlock()
	infoList, ok := vmSpecInfoMap[mockName]
	if !ok {
		return []*irs.VMSpecInfo{}, nil
	}

	// cloning list of VMSpec
	resultList := make([]*irs.VMSpecInfo, len(infoList))
	copy(resultList, infoList)
	return resultList, nil
}

func (vmSpecHandler *MockVMSpecHandler) GetVMSpec(Name string) (irs.VMSpecInfo, error) {
	cblogger := cblog.GetLogger("CB-SPIDER")
	cblogger.Info("Mock Driver: called GetVMSpec()!")

	infoList, err := vmSpecHandler.ListVMSpec()
	if err != nil {
		cblogger.Error(err)
		return irs.VMSpecInfo{}, err
	}

	for _, info := range infoList {
		if (*info).Name == Name {
			return *info, nil
		}
	}

	return irs.VMSpecInfo{}, fmt.Errorf("%s VMSpec does not exist!!", Name)
}

func (vmSpecHandler *MockVMSpecHandler) ListOrgVMSpec() (string, error) { // return string: json format
	cblogger := cblog.GetLogger("CB-SPIDER")
	cblogger.Info("Mock Driver: called ListOrgVMSpec()!")

	// Convert prepareVMSpecInfoList to JSON
	jsonData, err := json.MarshalIndent(prepareVMSpecInfoList, "", "  ")
	if err != nil {
		cblogger.Error("Error while converting to JSON: ", err)
		return "", err
	}

	return string(jsonData), nil
}

func (vmSpecHandler *MockVMSpecHandler) GetOrgVMSpec(Name string) (string, error) { // return string: json format
	cblogger := cblog.GetLogger("CB-SPIDER")
	cblogger.Info("Mock Driver: called GetOrgVMSpec()!")

	for _, info := range prepareVMSpecInfoList {
		if (*info).Name == Name {
			jsonData, err := json.MarshalIndent(info, "", "  ")
			if err != nil {
				cblogger.Error("Error while converting to JSON: ", err)
				return "", err
			}
			return string(jsonData), nil
		}
	}

	return "", fmt.Errorf("%s VMSpec does not exist!!", Name)
}

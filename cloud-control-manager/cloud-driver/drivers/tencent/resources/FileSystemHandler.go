// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2025.06.

package resources

import (
	"errors"
	"fmt"
	"strings"
	"time"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	cfs "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cfs/v20190719"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"

	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

type TencentFileSystemHandler struct {
	Region    idrv.RegionInfo
	CFSClient *cfs.Client
	VPCClient *vpc.Client
}

// Storage type of the file system.
// Valid values: SD (Standard), HP (High-Performance),
// TB (Standard Turbo), and TP (High-Performance Turbo). Default value: SD.
type TfsStorageType string

const TfsStorageTypeStandard TfsStorageType = "SD"
const TfsStorageTypeHighPerformance TfsStorageType = "HP"
const TfsStorageTypeStandardTurbo TfsStorageType = "TB"
const TfsStorageTypeHighPerformanceTurbo TfsStorageType = "TP"

type TfsNetInterfaceType string

const TfsNetInterfaceTypeVPC TfsNetInterfaceType = "VPC" //for a Standard or High-Performance file system
const TfsNetInterfaceTypeCCN TfsNetInterfaceType = "CCN" //for a Standard Turbo or High-Performance Turbo one.

type TfsProtocol string

const TfsProtocolNFS TfsProtocol = "NFS" // default
const TfsProtocolCIFS TfsProtocol = "CIFS"
const TfsProtocolTURBO TfsProtocol = "TURBO"

type TfsLifeCycleState string

const TfsLifeCycleStateCreating TfsLifeCycleState = "creating"
const TfsLifeCycleStateCreateFailed TfsLifeCycleState = "create_failed"
const TfsLifeCycleStateAvailable TfsLifeCycleState = "available"
const TfsLifeCycleStateMounting TfsLifeCycleState = "mounting"
const TfsLifeCycleStateMountFailed TfsLifeCycleState = "unserviced"
const TfsLifeCycleStateUnmounting TfsLifeCycleState = "upgrading"
const TfsLifeCycleStateDeleting TfsLifeCycleState = "deleting" // actualy it is not a tencent file system state. just for CB-Spider

// Performance specifications for different storage types
type TfsPerformanceSpec struct {
	Tier                           string
	MaxSystemCapacity              string
	MinSystemCapacity              string
	MaxSystemBandwidth             string
	MaxSystemFiles                 string
	MaxSystemDirectories           string
	MaxFilenameLength              string
	MaxAbsolutePathLength          string
	MaxDirectoryLevels             string
	MaxFilesPerDirectory           string
	MaxConcurrentlyOpenedFiles     string
	MaxLocksPerFile                string
	MaxClients                     string
	MaxBandwidthPerClient          string
	MaxMountedFileSystemsPerClient string
	Billing                        string
	SupportedProtocol              string
	SupportedOS                    string
	Notes                          string
}

// Performance specifications map for each storage type
var performanceSpecs = map[TfsStorageType]TfsPerformanceSpec{
	TfsStorageTypeStandard: {
		Tier:                           "STANDARD",
		MaxSystemCapacity:              "160 TiB",
		MaxSystemBandwidth:             "300 MiB/s",
		MaxSystemFiles:                 "Min[15,000 x used capacity (GiB), 1 billion]",
		MaxSystemDirectories:           "10 million",
		MaxFilenameLength:              "255 bytes",
		MaxAbsolutePathLength:          "4096 bytes",
		MaxDirectoryLevels:             "1000",
		MaxFilesPerDirectory:           "1 million",
		MaxConcurrentlyOpenedFiles:     "65536",
		MaxLocksPerFile:                "512",
		MaxClients:                     "1000",
		MaxBandwidthPerClient:          "300 MiB/s",
		MaxMountedFileSystemsPerClient: "1000",
		Billing:                        "Billed by the actual usage (excluding prepaid)",
		SupportedProtocol:              "NFS/SMB",
		SupportedOS:                    "Linux/Windows",
		Notes:                          "Recommended for general data storage, log storage, and data backup",
	},
	TfsStorageTypeHighPerformance: {
		Tier:                           "HIGH_PERFORMANCE",
		MaxSystemCapacity:              "32 TiB",
		MinSystemCapacity:              "40 TiB",
		MaxSystemBandwidth:             "1 GiB/s",
		MaxSystemFiles:                 "Min[20,000 x used capacity (GiB), 15 billion]",
		MaxSystemDirectories:           "15 million",
		MaxFilenameLength:              "255 bytes",
		MaxAbsolutePathLength:          "4096 bytes",
		MaxDirectoryLevels:             "1000",
		MaxFilesPerDirectory:           "1 million",
		MaxConcurrentlyOpenedFiles:     "65536",
		MaxLocksPerFile:                "512",
		MaxClients:                     "1000",
		MaxBandwidthPerClient:          "500 MiB/s",
		MaxMountedFileSystemsPerClient: "1000",
		Billing:                        "Billed by the purchased capacity",
		SupportedProtocol:              "NFS",
		SupportedOS:                    "Linux",
		Notes:                          "High performance and low latency - Suitable for latency-sensitive core businesses such as DevOps, website application source code, and cloud desktop",
	},
	TfsStorageTypeStandardTurbo: {
		Tier:                           "STANDARD_TURBO",
		MaxSystemCapacity:              "100 PiB",
		MaxSystemBandwidth:             "100 GiB/s",
		MaxSystemFiles:                 "Min[15,000 x deployed capacity (GiB), 1 billion]",
		MaxSystemDirectories:           "10 million",
		MaxFilenameLength:              "255 bytes",
		MaxAbsolutePathLength:          "4096 bytes",
		MaxDirectoryLevels:             "1000",
		MaxFilesPerDirectory:           "1 million",
		MaxConcurrentlyOpenedFiles:     "65536",
		MaxLocksPerFile:                "512",
		MaxClients:                     "2000",
		MaxBandwidthPerClient:          "10 GiB/s",
		MaxMountedFileSystemsPerClient: "16",
		Billing:                        "Billed by the purchased capacity",
		SupportedProtocol:              "POSIX/MPI",
		SupportedOS:                    "Linux",
		Notes:                          "Turbo series - Mounted using client, billed by purchased capacity, cannot be scaled down, initial creation takes ~20 minutes",
	},
	TfsStorageTypeHighPerformanceTurbo: {
		Tier:                           "HIGH_PERFORMANCE_TURBO",
		MaxSystemCapacity:              "100 PiB",
		MaxSystemBandwidth:             "100 GiB/s",
		MaxSystemFiles:                 "Min[30,000 x deployed capacity (GiB), 1.5 billion]",
		MaxSystemDirectories:           "15 million",
		MaxFilenameLength:              "255 bytes",
		MaxAbsolutePathLength:          "4096 bytes",
		MaxDirectoryLevels:             "1000",
		MaxFilesPerDirectory:           "1 million",
		MaxConcurrentlyOpenedFiles:     "65536",
		MaxLocksPerFile:                "512",
		MaxClients:                     "2000",
		MaxBandwidthPerClient:          "10 GiB/s",
		MaxMountedFileSystemsPerClient: "16",
		Billing:                        "Billed by the purchased capacity",
		SupportedProtocol:              "POSIX/MPI",
		SupportedOS:                    "Linux",
		Notes:                          "High-Performance Turbo series - Highest performance tier, mounted using client, billed by purchased capacity, cannot be scaled down",
	},
}

// GetMetaInfo returns metadata about file system capabilities
func (fsHandler *TencentFileSystemHandler) GetMetaInfo() (irs.FileSystemMetaInfo, error) {
	cblogger.Info("Start GetMetaInfo()")

	metaInfo := irs.FileSystemMetaInfo{
		// Tencent Cloud CFS supports both Region and Zone level file systems
		SupportsFileSystemType: map[irs.FileSystemType]bool{
			irs.RegionType: true, // CFS Turbo supports cross-zone deployment
			irs.ZoneType:   true, // Standard CFS (SD, HP) is zone-specific
		},
		// Tencent Cloud CFS requires VPC for network connectivity
		SupportsVPC: map[irs.RSType]bool{
			irs.VPC: true,
		},
		// Tencent Cloud CFS supports NFS 3.0 and 4.0 protocols
		SupportsNFSVersion: []string{"3.0", "4.0"},
		// Tencent Cloud CFS supports capacity specification
		SupportsCapacity: true,
		// Capacity options based on storage type
		// Standard (SD, HP): 10GB to 32TB
		// Turbo (TB, TP): 20TB to 1PB
		CapacityGBOptions: map[string]irs.CapacityGBRange{
			// SD Capacity:0-160TiB
			string(TfsStorageTypeStandard):             {Min: 4000, Max: 163840},      // SD, HP: 4GB to 160TiB
			string(TfsStorageTypeStandardTurbo):        {Min: 40960, Max: 160 * 1024}, // TB, TP: 20TB to 1PB
			string(TfsStorageTypeHighPerformance):      {Min: 10, Max: 32768},         // SD, HP: 10GB to 32TB
			string(TfsStorageTypeHighPerformanceTurbo): {Min: 10, Max: 32768},         // SD, HP: 10GB to 32TB
			// HP Capacity:0-32TiB

		},
		// SD default 160TiB
		// File system capacity, in GiB (required for the Turbo series).
		// For Standard Turbo, the minimum purchase required is 40,960 GiB (40 TiB)
		// and the expansion increment is 20,480 GiB (20 TiB).
		// For High-Performance Turbo, the minimum purchase required is 20,480 GiB (20 TiB)
		// and the expansion increment is 10,240 GiB (10 TiB).

		// Performance options based on storage type
		// Standard: SD (Standard), HP (High-Performance)
		// Turbo: TB (Turbo), TP (High-Performance Turbo)
		PerformanceOptions: map[string][]string{
			"StorageType": {string(TfsStorageTypeStandard), string(TfsStorageTypeStandardTurbo), string(TfsStorageTypeHighPerformance), string(TfsStorageTypeHighPerformanceTurbo)},
		},
	}

	return metaInfo, nil
}

// ListIID returns list of file system IDs
func (fsHandler *TencentFileSystemHandler) ListIID() ([]*irs.IID, error) {
	cblogger.Info("Start ListIID()")

	// Query all file systems with the common function (no filter)
	fileSystems, err := fsHandler.describeCfsFileSystem(nil, nil, nil)
	if err != nil {
		return nil, err
	}

	// Convert to an IID list
	var allIidList []*irs.IID
	for _, fs := range fileSystems {
		iid := &irs.IID{
			//NameId:   *fs.FsName, // NameId is set later
			SystemId: *fs.FileSystemId,
		}
		allIidList = append(allIidList, iid)
	}

	cblogger.Infof("Total file system IDs extracted: %d", len(allIidList))
	return allIidList, nil
}

// CreateFileSystem creates a new file system
func (fsHandler *TencentFileSystemHandler) CreateFileSystem(reqInfo irs.FileSystemInfo) (irs.FileSystemInfo, error) {
	cblogger.Info("Start CreateFileSystem()")

	// Get meta info for validation and default values
	metaInfo, err := fsHandler.GetMetaInfo()
	if err != nil {
		cblogger.Error(err)
		return irs.FileSystemInfo{}, err
	}

	ccnId := ""
	cidrBlock := ""
	pGroupId := "pgroupbasic" // Default permission group

	if reqInfo.KeyValueList != nil {
		for _, kv := range reqInfo.KeyValueList {
			switch kv.Key {
			case "CcnId":
				ccnId = kv.Value
			case "CidrBlock":
				cidrBlock = kv.Value
			case "PGroupId":
				pGroupId = kv.Value
			}
		}
	}

	request := cfs.NewCreateCfsFileSystemRequest()
	request.Zone = common.StringPtr(reqInfo.Zone)
	request.FsName = common.StringPtr(reqInfo.IId.NameId)

	// FileSystemType FileSystemType `json:"FileSystemType,omitempty" example:"RegionType"` // RegionType, ZoneType; CSP default if omitted
	// NFSVersion     string         `json:"NFSVersion" validate:"required" example:"4.1"`  // NFS protocol version, e.g., "3.0", "4.1"; CSP default if omitted
	// CapacityGB     int64          `json:"CapacityGB,omitempty" example:"1024"`           // Capacity in GB, -1 when not applicable. Ignored if CSP unsupported.; CSP default if omitted

	// Set storage type based on performance info or use default

	storageType := string(TfsStorageTypeStandard) // Default to Standard

	if reqInfo.PerformanceInfo != nil {
		if tier, exists := reqInfo.PerformanceInfo["Tier"]; exists {
			// Map performance tier to storage type
			switch tier {
			case string(TfsStorageTypeStandard):
				storageType = string(TfsStorageTypeStandard)
			case string(TfsStorageTypeHighPerformance):
				storageType = string(TfsStorageTypeHighPerformance)
			case string(TfsStorageTypeStandardTurbo):
				storageType = string(TfsStorageTypeStandardTurbo)
			case string(TfsStorageTypeHighPerformanceTurbo):
				storageType = string(TfsStorageTypeHighPerformanceTurbo)
			default:
				cblogger.Warnf("Unknown performance tier: %s, using default SD", tier)
			}
		}
	}
	request.StorageType = common.StringPtr(storageType)

	// Set network interface based on storage type
	// VPC for Standard/High-Performance, CCN for Turbo series
	if storageType == string(TfsStorageTypeStandardTurbo) || storageType == string(TfsStorageTypeHighPerformanceTurbo) {
		// For CCN, we need CcnId and CidrBlock (required)
		// These should be provided in reqInfo.KeyValueList

		// Validate required CCN parameters
		if ccnId == "" {
			return irs.FileSystemInfo{}, errors.New("CcnId is required for Turbo file systems (CCN network interface)")
		}
		if cidrBlock == "" {
			return irs.FileSystemInfo{}, errors.New("CidrBlock is required for Turbo file systems (CCN network interface)")
		}

		request.NetInterface = common.StringPtr(string(TfsNetInterfaceTypeCCN))
		request.CcnId = common.StringPtr(ccnId)
		request.CidrBlock = common.StringPtr(cidrBlock)
	} else {

		if reqInfo.VpcIID.SystemId == "" {
			return irs.FileSystemInfo{}, errors.New("VPC ID is required")
		}
		if len(reqInfo.AccessSubnetList) == 0 {
			return irs.FileSystemInfo{}, errors.New("AccessSubnetList is required")
		}

		request.NetInterface = common.StringPtr(string(TfsNetInterfaceTypeVPC))
		// For VPC, we need VpcId and SubnetId
		request.VpcId = common.StringPtr(reqInfo.VpcIID.SystemId)
		request.SubnetId = common.StringPtr(reqInfo.AccessSubnetList[0].SystemId) // only one subnet is allowed
	}

	// Set protocol based on storage type and NFS version( NFS, CIFS, TURBO)
	if storageType == string(TfsStorageTypeStandardTurbo) || storageType == string(TfsStorageTypeHighPerformanceTurbo) {
		// Turbo series must use TURBO protocol
		request.Protocol = common.StringPtr(string(TfsProtocolTURBO))
	} else {
		// Standard/High-Performance can use NFS or CIFS
		if reqInfo.NFSVersion != "" {
			request.Protocol = common.StringPtr(string(TfsProtocolNFS))
		}
	}

	// Validate capacity against storage type limits
	if reqInfo.CapacityGB > 0 {
		// Determine capacity range based on storage type
		var capacityRange irs.CapacityGBRange
		switch storageType {
		case string(TfsStorageTypeStandardTurbo):
			capacityRange = metaInfo.CapacityGBOptions[string(TfsStorageTypeStandardTurbo)]
		case string(TfsStorageTypeHighPerformanceTurbo):
			capacityRange = metaInfo.CapacityGBOptions[string(TfsStorageTypeHighPerformanceTurbo)]
		case string(TfsStorageTypeStandard):
			capacityRange = metaInfo.CapacityGBOptions[string(TfsStorageTypeStandard)]
		case string(TfsStorageTypeHighPerformance):
			capacityRange = metaInfo.CapacityGBOptions[string(TfsStorageTypeHighPerformance)]
		default:
			return irs.FileSystemInfo{}, fmt.Errorf("unknown storage type: %s", storageType)
		}

		if reqInfo.CapacityGB < capacityRange.Min || reqInfo.CapacityGB > capacityRange.Max {
			return irs.FileSystemInfo{}, fmt.Errorf("capacity %dGB is out of range for storage type %s. Valid range: %dGB to %dGB",
				reqInfo.CapacityGB, storageType, capacityRange.Min, capacityRange.Max)
		}

		request.Capacity = common.Uint64Ptr(uint64(reqInfo.CapacityGB))
	} else {
		// Use minimum capacity for selected storage type
		var minCapacity int64
		switch storageType {
		case string(TfsStorageTypeStandardTurbo):
			minCapacity = metaInfo.CapacityGBOptions[string(TfsStorageTypeStandardTurbo)].Min
		case string(TfsStorageTypeHighPerformanceTurbo):
			minCapacity = metaInfo.CapacityGBOptions[string(TfsStorageTypeHighPerformanceTurbo)].Min
		case string(TfsStorageTypeStandard):
			minCapacity = metaInfo.CapacityGBOptions[string(TfsStorageTypeStandard)].Min
		case string(TfsStorageTypeHighPerformance):
			minCapacity = metaInfo.CapacityGBOptions[string(TfsStorageTypeHighPerformance)].Min
		default:
			return irs.FileSystemInfo{}, fmt.Errorf("unknown storage type: %s", storageType)
		}
		request.Capacity = common.Uint64Ptr(uint64(minCapacity))
	}

	// Set permission group ID (PGroupId)

	request.PGroupId = common.StringPtr(pGroupId)
	//request.ClientToken = common.StringPtr(fmt.Sprintf("cb-%d", time.Now().Unix()))// valid for 2 hours

	// Add tags
	var tags []*cfs.TagInfo
	for _, tag := range reqInfo.TagList {
		tags = append(tags, &cfs.TagInfo{
			TagKey:   common.StringPtr(tag.Key),
			TagValue: common.StringPtr(tag.Value),
		})
	}
	request.ResourceTags = tags

	response, err := fsHandler.CFSClient.CreateCfsFileSystem(request)
	if err != nil {
		cblogger.Error(err)
		return irs.FileSystemInfo{}, err
	}

	// Query after creation
	// Wait for file system to be available
	fileSystemId := *response.Response.FileSystemId
	availableFileSystem, err := fsHandler.waitForFileSystemAvailable(fileSystemId) // describeCfsFileSystem is called inside the wait
	if err != nil {
		return irs.FileSystemInfo{}, err
	}

	// Convert the already queried file system info to CB-Spider form
	resultFileSystemInfo, err := fsHandler.convertToFileSystemInfo(availableFileSystem)
	if err != nil {
		return resultFileSystemInfo, err
	}

	////////////////
	// FileSystemType FileSystemType `json:"FileSystemType,omitempty" example:"RegionType"` // RegionType, ZoneType; CSP default if omitted
	// NFSVersion     string         `json:"NFSVersion" validate:"required" example:"4.1"`  // NFS protocol version, e.g., "3.0", "4.1"; CSP default if omitted
	// CapacityGB     int64          `json:"CapacityGB,omitempty" example:"1024"`           // Capacity in GB, -1 when not applicable. Ignored if CSP unsupported.; CSP default if omitted
	// // Each key/value must match one of the PerformanceOptions provided by the cloud driver for the selected file system type.
	// PerformanceInfo map[string]string `json:"PerformanceInfo,omitempty"` // Performance options, e.g., {"Tier": "STANDARD"}, {"ThroughputMode": "provisioned", "Throughput": "128"}; CSP default if omitted
	// //**************************************************************************************************

	// // only for response, not for request
	// Status          FileSystemStatus  `json:"Status" validate:"required" example:"Available"`
	// UsedSizeGB      int64             `json:"UsedSizeGB" validate:"required" example:"256"` // Current used size in GB.
	// MountTargetList []MountTargetInfo `json:"MountTargetList,omitempty"`

	// CreatedTime  time.Time  `json:"CreatedTime" validate:"required"`
	// KeyValueList []KeyValue `json:"KeyValueList,omitempty" validate:"omitempty"` // Additional key-value pairs associated with this File System

	/////////////////

	return resultFileSystemInfo, nil
}

// ListFileSystem returns list of all file systems
func (fsHandler *TencentFileSystemHandler) ListFileSystem() ([]*irs.FileSystemInfo, error) {
	cblogger.Info("Start ListFileSystem()")

	// Query all file systems with the common function (no filter)
	fileSystems, err := fsHandler.describeCfsFileSystem(nil, nil, nil)
	if err != nil {
		return nil, err
	}

	// Convert the file systems to CB-Spider form
	var allFileSystemList []*irs.FileSystemInfo
	for _, fs := range fileSystems {
		fileSystemInfo, err := fsHandler.convertToFileSystemInfo(fs)
		if err != nil {
			cblogger.Error(err)
			continue
		}
		allFileSystemList = append(allFileSystemList, &fileSystemInfo)
	}

	cblogger.Infof("Total file systems converted: %d", len(allFileSystemList))
	return allFileSystemList, nil
}

// GetFileSystem returns file system information by IID
func (fsHandler *TencentFileSystemHandler) GetFileSystem(iid irs.IID) (irs.FileSystemInfo, error) {
	cblogger.Info("Start GetFileSystem()")

	// IID check
	if iid.SystemId == "" {
		return irs.FileSystemInfo{}, errors.New("file system ID is required")
	}

	// Query a file system by ID with the common function
	fileSystems, err := fsHandler.describeCfsFileSystem(&iid.SystemId, nil, nil)
	if err != nil {
		cblogger.Error(err)
		return irs.FileSystemInfo{}, err
	}

	if len(fileSystems) == 0 {
		return irs.FileSystemInfo{}, errors.New("file system not found")
	}

	return fsHandler.convertToFileSystemInfo(fileSystems[0])
}

// DeleteFileSystem deletes a file system
func (fsHandler *TencentFileSystemHandler) DeleteFileSystem(iid irs.IID) (bool, error) {
	cblogger.Info("Start DeleteFileSystem()")

	// IID check
	if iid.SystemId == "" {
		return false, errors.New("file system ID is required")
	}

	request := cfs.NewDeleteCfsFileSystemRequest()
	request.FileSystemId = common.StringPtr(iid.SystemId)

	_, err := fsHandler.CFSClient.DeleteCfsFileSystem(request)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	return true, nil
}

// AddAccessSubnet adds a subnet to the file system access list
func (fsHandler *TencentFileSystemHandler) AddAccessSubnet(iid irs.IID, subnetIID irs.IID) (irs.FileSystemInfo, error) {

	// A Tencent file system takes its subnet at creation; it cannot be added, removed or changed.
	return irs.FileSystemInfo{}, errors.New("only a single network is supported")
}

// RemoveAccessSubnet removes a subnet from the file system access list
func (fsHandler *TencentFileSystemHandler) RemoveAccessSubnet(iid irs.IID, subnetIID irs.IID) (bool, error) {

	// A Tencent file system takes its subnet at creation; it cannot be added, removed or changed.
	return false, errors.New("only a single network is supported")
}

// ListAccessSubnet returns list of subnets that can access the file system
func (fsHandler *TencentFileSystemHandler) ListAccessSubnet(iid irs.IID) ([]irs.IID, error) {
	cblogger.Info("Start ListAccessSubnet()")

	fileSystemInfo, err := fsHandler.GetFileSystem(iid)
	if err != nil {
		return nil, err
	}

	accessSubnetList := fileSystemInfo.AccessSubnetList

	//return nil, errors.New("only a single network is supported")
	return accessSubnetList, nil
}

// ScheduleBackup schedules a backup for the file system
func (fsHandler *TencentFileSystemHandler) ScheduleBackup(reqInfo irs.FileSystemBackupInfo) (irs.FileSystemBackupInfo, error) {
	cblogger.Info("Start ScheduleBackup()")

	// Tencent Cloud CFS doesn't support scheduled backups through API
	// This would need to be implemented using Cloud Functions or other services
	return irs.FileSystemBackupInfo{}, errors.New("scheduled backups not supported by Tencent Cloud CFS")
}

// OnDemandBackup creates an on-demand backup
func (fsHandler *TencentFileSystemHandler) OnDemandBackup(fsIID irs.IID) (irs.FileSystemBackupInfo, error) {
	cblogger.Info("Start OnDemandBackup()")

	// Tencent Cloud CFS doesn't support on-demand backups through API
	return irs.FileSystemBackupInfo{}, errors.New("on-demand backups not supported by Tencent Cloud CFS")
}

// ListBackup returns list of backups for the file system
func (fsHandler *TencentFileSystemHandler) ListBackup(fsIID irs.IID) ([]irs.FileSystemBackupInfo, error) {
	cblogger.Info("Start ListBackup()")

	// Tencent Cloud CFS doesn't support backups through API
	return []irs.FileSystemBackupInfo{}, nil
}

// GetBackup returns backup information
func (fsHandler *TencentFileSystemHandler) GetBackup(fsIID irs.IID, backupID string) (irs.FileSystemBackupInfo, error) {
	cblogger.Info("Start GetBackup()")

	// Tencent Cloud CFS doesn't support backups through API
	return irs.FileSystemBackupInfo{}, errors.New("backups not supported by Tencent Cloud CFS")
}

// DeleteBackup deletes a backup
func (fsHandler *TencentFileSystemHandler) DeleteBackup(fsIID irs.IID, backupID string) (bool, error) {
	cblogger.Info("Start DeleteBackup()")

	// Tencent Cloud CFS doesn't support backups through API
	return false, errors.New("backups not supported by Tencent Cloud CFS")
}

// Helper functions

// describeCfsFileSystem retrieves file systems using pagination with optional filters
func (fsHandler *TencentFileSystemHandler) describeCfsFileSystem(fileSystemId *string, vpcId *string, subnetId *string) ([]*cfs.FileSystemInfo, error) {
	// Check if current region is supported by CFS API
	if err := fsHandler.checkSupportedRegion(); err != nil {
		cblogger.Error(err)
		return nil, err
	}

	var fileSystems []*cfs.FileSystemInfo
	offset := uint64(0)
	limit := uint64(100) // query at most 100 at a time

	for {
		request := cfs.NewDescribeCfsFileSystemsRequest()
		// Note: the Tencent CFS API client is created with a region.
		// The CFS API supports only some regions: ap-bangkok, ap-beijing, ap-chengdu, ap-chongqing,
		// ap-guangzhou, ap-hongkong, ap-jakarta, ap-mumbai, ap-nanjing, ap-seoul,
		// ap-shanghai, ap-shanghai-fsi, ap-shenzhen-fsi, ap-singapore, ap-tokyo,
		// eu-frankfurt, na-ashburn, na-siliconvalley
		request.Offset = common.Uint64Ptr(offset)
		request.Limit = common.Uint64Ptr(limit)

		// Apply the optional filter
		if fileSystemId != nil {
			request.FileSystemId = fileSystemId
		}
		if vpcId != nil {
			request.VpcId = vpcId
		}
		if subnetId != nil {
			request.SubnetId = subnetId
		}

		response, err := fsHandler.CFSClient.DescribeCfsFileSystems(request)
		if err != nil {
			cblogger.Error(err)
			return nil, err
		}

		// Stop if there is no response or no file system
		if response.Response.FileSystems == nil || len(response.Response.FileSystems) == 0 {
			break
		}

		// Add the file systems of this page
		fileSystems = append(fileSystems, response.Response.FileSystems...)

		// No paging when querying by file system ID
		if fileSystemId != nil {
			break
		}

		// Check for a next page
		if len(response.Response.FileSystems) < int(limit) {
			break
		}

		// Move to the next page
		offset += limit
	}

	cblogger.Infof("Total file systems retrieved: %d", len(fileSystems))
	return fileSystems, nil
}

// fileSystemExist checks if a file system with the given ID exists
func (fsHandler *TencentFileSystemHandler) fileSystemExist(fsIID irs.IID) (bool, error) {
	// Query a file system by ID with the common function
	fileSystems, err := fsHandler.describeCfsFileSystem(&fsIID.SystemId, nil, nil)
	if err != nil {
		return false, err
	}

	return len(fileSystems) > 0, nil
}

// waitForFileSystemAvailable waits for the file system to become available
func (fsHandler *TencentFileSystemHandler) waitForFileSystemAvailable(fileSystemId string) (*cfs.FileSystemInfo, error) {
	cblogger.Info("Waiting for file system to become available...")

	maxRetryCnt := 60
	for i := 0; i < maxRetryCnt; i++ {
		// Query a file system by ID with the common function
		fileSystems, err := fsHandler.describeCfsFileSystem(&fileSystemId, nil, nil)
		if err != nil {
			cblogger.Error(err)
			time.Sleep(10 * time.Second)
			continue
		}

		if len(fileSystems) > 0 {
			status := *fileSystems[0].LifeCycleState
			cblogger.Infof("File system status: %s", status)

			if status == "available" {
				return fileSystems[0], nil
			}
		}

		time.Sleep(10 * time.Second)
	}

	return nil, errors.New("timeout waiting for file system to become available")
}

// checkSupportedRegion checks if the current region is supported by CFS API
func (fsHandler *TencentFileSystemHandler) checkSupportedRegion() error {
	supportedRegions := []string{
		"ap-bangkok", "ap-beijing", "ap-chengdu", "ap-chongqing", "ap-guangzhou",
		"ap-hongkong", "ap-jakarta", "ap-mumbai", "ap-nanjing", "ap-seoul",
		"ap-shanghai", "ap-shanghai-fsi", "ap-shenzhen-fsi", "ap-singapore",
		"ap-tokyo", "eu-frankfurt", "na-ashburn", "na-siliconvalley",
	}

	currentRegion := fsHandler.Region.Region
	for _, region := range supportedRegions {
		if region == currentRegion {
			return nil
		}
	}

	return fmt.Errorf("CFS API does not support region: %s. Supported regions: %v", currentRegion, supportedRegions)
}

// convertToFileSystemInfo converts Tencent Cloud CFS file system to CB-Spider format
func (fsHandler *TencentFileSystemHandler) convertToFileSystemInfo(fs *cfs.FileSystemInfo) (irs.FileSystemInfo, error) {

	// Parse capacity from Capacity field (in GB)
	capacityGB := int64(-1)
	if fs.Capacity != nil {
		// Capacity is in GB, convert to int64
		capacityGB = int64(*fs.Capacity)
	}

	// Parse NFS version from protocol
	nfsVersion := "4.0" // default
	if fs.Protocol != nil {
		protocol := *fs.Protocol
		// use 4.0 when the protocol is "NFS"
		// use the given version when it is "NFS3", "NFS4", etc.
		if strings.HasPrefix(protocol, "NFS") {
			version := strings.TrimPrefix(protocol, "NFS")
			if version != "" {
				nfsVersion = version
			}
		}
	}

	// Convert status
	status := fsHandler.convertStatus(*fs.LifeCycleState)

	// Parse creation time from CreationTime field
	createdTime := time.Now() // default
	if fs.CreationTime != nil {
		// CreationTime format: "2025-08-11 09:39:57"
		parsedTime, err := time.Parse("2006-01-02 15:04:05", *fs.CreationTime)
		if err == nil {
			createdTime = parsedTime
		} else {
			cblogger.Warnf("Failed to parse creation time: %s, using current time", *fs.CreationTime)
		}
	}

	// Parse used size from SizeByte field (if available)
	usedSizeGB := int64(0) // default
	if fs.SizeByte != nil {
		// SizeByte is in bytes, convert to GB
		usedSizeGB = int64(*fs.SizeByte) / (1024 * 1024 * 1024)
	}

	// Mount target info
	// Get the actual mount targets with the DescribeMountTargets API
	mountTargets, err := fsHandler.getMountTargets(*fs.FileSystemId)
	if err != nil {
		cblogger.Errorf("Failed to get mount targets: %v", err)
	}
	mountTargetList, vpcID, accessSubnetList := fsHandler.convertMountTargetsToInfo(mountTargets, nfsVersion)

	// PerformanceInfo
	performanceInfo := make(map[string]string)

	// Map StorageType and set the detailed performance info
	if fs.StorageType != nil {
		storageType := TfsStorageType(*fs.StorageType)
		if spec, exists := performanceSpecs[storageType]; exists {
			// use the performance info defined by the constants
			performanceInfo["Tier"] = spec.Tier
			performanceInfo["MaxSystemCapacity"] = spec.MaxSystemCapacity
			if spec.MinSystemCapacity != "" {
				performanceInfo["MinSystemCapacity"] = spec.MinSystemCapacity
			}
			performanceInfo["MaxSystemBandwidth"] = spec.MaxSystemBandwidth
			performanceInfo["MaxSystemFiles"] = spec.MaxSystemFiles
			performanceInfo["MaxSystemDirectories"] = spec.MaxSystemDirectories
			performanceInfo["MaxFilenameLength"] = spec.MaxFilenameLength
			performanceInfo["MaxAbsolutePathLength"] = spec.MaxAbsolutePathLength
			performanceInfo["MaxDirectoryLevels"] = spec.MaxDirectoryLevels
			performanceInfo["MaxFilesPerDirectory"] = spec.MaxFilesPerDirectory
			performanceInfo["MaxConcurrentlyOpenedFiles"] = spec.MaxConcurrentlyOpenedFiles
			performanceInfo["MaxLocksPerFile"] = spec.MaxLocksPerFile
			performanceInfo["MaxClients"] = spec.MaxClients
			performanceInfo["MaxBandwidthPerClient"] = spec.MaxBandwidthPerClient
			performanceInfo["MaxMountedFileSystemsPerClient"] = spec.MaxMountedFileSystemsPerClient
			performanceInfo["Billing"] = spec.Billing
			performanceInfo["SupportedProtocol"] = spec.SupportedProtocol
			performanceInfo["SupportedOS"] = spec.SupportedOS
			performanceInfo["Notes"] = spec.Notes
		} else {
			// default to STANDARD
			defaultSpec := performanceSpecs[TfsStorageTypeStandard]
			performanceInfo["Tier"] = defaultSpec.Tier
			performanceInfo["MaxSystemCapacity"] = defaultSpec.MaxSystemCapacity
			performanceInfo["MaxSystemBandwidth"] = defaultSpec.MaxSystemBandwidth
			performanceInfo["MaxSystemFiles"] = defaultSpec.MaxSystemFiles
			performanceInfo["MaxSystemDirectories"] = defaultSpec.MaxSystemDirectories
			performanceInfo["MaxFilenameLength"] = defaultSpec.MaxFilenameLength
			performanceInfo["MaxAbsolutePathLength"] = defaultSpec.MaxAbsolutePathLength
			performanceInfo["MaxDirectoryLevels"] = defaultSpec.MaxDirectoryLevels
			performanceInfo["MaxFilesPerDirectory"] = defaultSpec.MaxFilesPerDirectory
			performanceInfo["MaxConcurrentlyOpenedFiles"] = defaultSpec.MaxConcurrentlyOpenedFiles
			performanceInfo["MaxLocksPerFile"] = defaultSpec.MaxLocksPerFile
			performanceInfo["MaxClients"] = defaultSpec.MaxClients
			performanceInfo["MaxBandwidthPerClient"] = defaultSpec.MaxBandwidthPerClient
			performanceInfo["MaxMountedFileSystemsPerClient"] = defaultSpec.MaxMountedFileSystemsPerClient
			performanceInfo["Billing"] = defaultSpec.Billing
			performanceInfo["SupportedProtocol"] = defaultSpec.SupportedProtocol
			performanceInfo["SupportedOS"] = defaultSpec.SupportedOS
			performanceInfo["Notes"] = defaultSpec.Notes
		}
	}

	// BandwidthLimit
	if fs.BandwidthLimit != nil {
		performanceInfo["BandwidthLimit"] = fmt.Sprintf("%d", *fs.BandwidthLimit)
	}

	// TieringState
	if fs.TieringState != nil {
		performanceInfo["TieringState"] = *fs.TieringState
	}

	// TieringDetail
	if fs.TieringDetail != nil {
		if fs.TieringDetail.TieringSizeInBytes != nil {
			performanceInfo["TieringSizeInBytes"] = fmt.Sprintf("%d", *fs.TieringDetail.TieringSizeInBytes)
		}
		if fs.TieringDetail.SecondaryTieringSizeInBytes != nil {
			performanceInfo["SecondaryTieringSizeInBytes"] = fmt.Sprintf("%d", *fs.TieringDetail.SecondaryTieringSizeInBytes)
		}
	}

	// SizeLimit
	if fs.SizeLimit != nil {
		performanceInfo["SizeLimit"] = fmt.Sprintf("%d", *fs.SizeLimit)
	}

	// SnapStatus
	if fs.SnapStatus != nil {
		performanceInfo["SnapStatus"] = *fs.SnapStatus
	}

	// AutoSnapshotPolicyId
	if fs.AutoSnapshotPolicyId != nil && *fs.AutoSnapshotPolicyId != "" {
		performanceInfo["AutoSnapshotPolicyId"] = *fs.AutoSnapshotPolicyId
	}

	// Encrypted
	if fs.Encrypted != nil {
		performanceInfo["Encrypted"] = fmt.Sprintf("%t", *fs.Encrypted)
	}

	// KmsKeyId (when encrypted)
	if fs.KmsKeyId != nil && *fs.KmsKeyId != "" {
		performanceInfo["KmsKeyId"] = *fs.KmsKeyId
	}

	// Tags
	var tagList []irs.KeyValue
	if fs.Tags != nil {
		for _, tag := range fs.Tags {
			tagList = append(tagList, irs.KeyValue{
				Key:   *tag.TagKey,
				Value: *tag.TagValue,
			})
		}
	}

	// KeyValueList
	var keyValueList []irs.KeyValue
	pgroup := fs.PGroup
	if pgroup != nil {
		keyValueList = append(keyValueList, irs.KeyValue{
			Key:   "PGroupId",
			Value: *pgroup.PGroupId,
		})
	}

	fileSystemInfo := irs.FileSystemInfo{
		IId: irs.IID{
			NameId:   *fs.FsName,
			SystemId: *fs.FileSystemId,
		},
		Region:           fsHandler.Region.Region,
		Zone:             *fs.Zone, // Zone field from the JSON
		VpcIID:           irs.IID{SystemId: vpcID},
		AccessSubnetList: accessSubnetList,
		FileSystemType:   irs.ZoneType,
		NFSVersion:       nfsVersion,
		CapacityGB:       capacityGB,
		Status:           status,
		UsedSizeGB:       usedSizeGB,
		CreatedTime:      createdTime,
		MountTargetList:  mountTargetList,
		TagList:          tagList,
		PerformanceInfo:  performanceInfo,
		KeyValueList:     keyValueList,
	}

	return fileSystemInfo, nil
}

// convertMountTargetsToInfo converts Tencent Cloud CFS mount targets to CB-Spider MountTargetInfo format
// Returns MountTargetInfo list and extracted VPC/Subnet information
func (fsHandler *TencentFileSystemHandler) convertMountTargetsToInfo(mountTargets []*cfs.MountInfo, nfsVersion string) ([]irs.MountTargetInfo, string, []irs.IID) {
	var mountTargetInfoList []irs.MountTargetInfo
	var vpcID string
	var accessSubnetList []irs.IID

	if mountTargets == nil || len(mountTargets) == 0 {
		cblogger.Infof("No mount targets provided for conversion")
		return mountTargetInfoList, vpcID, accessSubnetList
	}

	// Handle everything in one pass
	for i, mountTarget := range mountTargets {
		// Take the VPC ID from the first mount target
		if i == 0 {
			vpcID = *mountTarget.VpcId
			// Add the subnet to AccessSubnetList
			accessSubnetList = append(accessSubnetList, irs.IID{
				SystemId: *mountTarget.SubnetId,
			})
		}

		// Convert the mount target to MountTargetInfo
		mountTargetInfo := irs.MountTargetInfo{
			SubnetIID:           irs.IID{SystemId: *mountTarget.SubnetId},
			Endpoint:            *mountTarget.IpAddress,
			MountCommandExample: fsHandler.generateMountCommandExample(*mountTarget.IpAddress, nfsVersion),
			// Store the extra mount target info in KeyValueList
			KeyValueList: []irs.KeyValue{
				{Key: "MountTargetId", Value: *mountTarget.MountTargetId},
				{Key: "FileSystemId", Value: *mountTarget.FileSystemId},
				{Key: "FSID", Value: *mountTarget.FSID},
				{Key: "LifeCycleState", Value: *mountTarget.LifeCycleState},
				{Key: "NetworkInterface", Value: *mountTarget.NetworkInterface},
				{Key: "VpcId", Value: *mountTarget.VpcId},
				{Key: "VpcName", Value: *mountTarget.VpcName},
				{Key: "SubnetName", Value: *mountTarget.SubnetName},
				{Key: "CidrBlock", Value: *mountTarget.CidrBlock},
			},
		}

		// add the CCN ID only when valid (CCN is used by CFS Turbo)
		if mountTarget.CcnID != nil && *mountTarget.CcnID != "-" {
			mountTargetInfo.KeyValueList = append(mountTargetInfo.KeyValueList, irs.KeyValue{
				Key: "CcnID", Value: *mountTarget.CcnID,
			})
		}

		mountTargetInfoList = append(mountTargetInfoList, mountTargetInfo)
	}

	cblogger.Infof("Successfully converted %d mount targets to MountTargetInfo", len(mountTargetInfoList))
	return mountTargetInfoList, vpcID, accessSubnetList
}

// convertFileSystemClientsToMountInfo converts Tencent Cloud CFS file system clients to CB-Spider MountTargetInfo format
func (fsHandler *TencentFileSystemHandler) convertFileSystemClientsToMountInfo(clients []*cfs.FileSystemClient, nfsVersion string) []irs.MountTargetInfo {
	var mountTargetInfoList []irs.MountTargetInfo

	if clients == nil || len(clients) == 0 {
		cblogger.Infof("No clients provided for conversion")
		return mountTargetInfoList
	}

	// Convert each client to MountTargetInfo
	for _, client := range clients {
		mountTargetInfo := irs.MountTargetInfo{
			// based on the CFS client info
			Endpoint:            *client.CfsVip, // use the CFS VIP address
			MountCommandExample: fsHandler.generateMountCommandExample(*client.CfsVip, nfsVersion),
			// Store the extra client info in KeyValueList
			KeyValueList: []irs.KeyValue{
				{Key: "ClientIp", Value: *client.ClientIp},
				{Key: "MountDirectory", Value: *client.MountDirectory},
				{Key: "VpcId", Value: *client.VpcId},
				{Key: "Zone", Value: *client.Zone},
				{Key: "ZoneName", Value: *client.ZoneName},
			},
		}
		mountTargetInfoList = append(mountTargetInfoList, mountTargetInfo)
	}

	cblogger.Infof("Successfully converted %d CFS clients to MountTargetInfo", len(mountTargetInfoList))
	return mountTargetInfoList
}

// generateMountCommandExample generates mount command examples for specific NFS version and platform
func (fsHandler *TencentFileSystemHandler) generateMountCommandExample(ipAddress string, nfsVersion string) string {
	// Initialize the string for the Linux commands
	linuxCommands := ""

	// The Windows mount command is the same for every NFS version
	windowsMountCommand := `Mount under Windows:
mount -o nolock mtype=hard ` + ipAddress + `:/1age0tne x:`

	linuxCommandsNFS3 := `Mount under Linux (NFS 3.0):
sudo mount -t nfs -o vers=3,nolock,proto=tcp,noresvport ` + ipAddress + `:/1age0tne/ /localfolder

Mount subdirectory (NFS 3.0):
sudo mount -t nfs -o vers=3,nolock,proto=tcp,noresvport ` + ipAddress + `:/1age0tne/subfolder /localfolder`

	linuxCommandsNFS4 := `Mount under Linux (NFS 4.0):
sudo mount -t nfs -o vers=4.0,noresvport ` + ipAddress + `:/ /localfolder

Mount subdirectory (NFS 4.0):
sudo mount -t nfs -o vers=4.0,noresvport ` + ipAddress + `:/subfolder /localfolder

NFS 4.0 Credential Mounting:
sudo mount -t cfs -o vers=4.0,noresvport,tls,cert=/path/to/pem ` + ipAddress + `:/ /localfolder`

	switch nfsVersion {
	case "3.0":
		linuxCommands = linuxCommandsNFS3
	case "4.0":
		linuxCommands = linuxCommandsNFS4
	default:
		linuxCommands = linuxCommandsNFS3 + linuxCommandsNFS4
	}

	// Add the note
	noteInfo := `

Note:
    "localfolder" refers to the local directory you create, and "subfolder" is the subdirectory created in the CFS instance.
    You are advised to mount using the NFSv3 protocol for better performance. If your application requires file locking, that is, multiple CVM instances need to edit one single file, use NFSv4.`

	// Combine and return the Linux commands, Windows commands and note
	return linuxCommands + windowsMountCommand + noteInfo
}

// getCfsFileSystemClients gets CFS file system clients using DescribeCfsFileSystemClients API
func (fsHandler *TencentFileSystemHandler) getCfsFileSystemClients(fileSystemId string) ([]*cfs.FileSystemClient, error) {
	request := cfs.NewDescribeCfsFileSystemClientsRequest()
	request.FileSystemId = common.StringPtr(fileSystemId)

	response, err := fsHandler.CFSClient.DescribeCfsFileSystemClients(request)
	if err != nil {
		cblogger.Errorf("Failed to describe CFS file system clients: %v", err)
		return nil, err
	}

	if response.Response.ClientList == nil {
		return []*cfs.FileSystemClient{}, nil
	}

	return response.Response.ClientList, nil
}

// getMountTargets gets mount targets for a file system (kept for backward compatibility)
func (fsHandler *TencentFileSystemHandler) getMountTargets(fileSystemId string) ([]*cfs.MountInfo, error) {
	request := cfs.NewDescribeMountTargetsRequest()
	request.FileSystemId = common.StringPtr(fileSystemId)

	response, err := fsHandler.CFSClient.DescribeMountTargets(request)
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}

	if response.Response.MountTargets == nil {
		return []*cfs.MountInfo{}, nil
	}

	return response.Response.MountTargets, nil
}

// convertStatus converts Tencent Cloud status to CB-Spider status
func (fsHandler *TencentFileSystemHandler) convertStatus(status string) irs.FileSystemStatus {
	switch status {
	case string(TfsLifeCycleStateCreating):
		return irs.FileSystemCreating
	case string(TfsLifeCycleStateAvailable):
		return irs.FileSystemAvailable
	case string(TfsLifeCycleStateDeleting):
		return irs.FileSystemDeleting
	case string(TfsLifeCycleStateCreateFailed):
		return irs.FileSystemError
	default:
		return irs.FileSystemError
	}
}

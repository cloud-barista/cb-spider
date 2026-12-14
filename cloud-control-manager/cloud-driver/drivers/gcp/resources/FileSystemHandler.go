package resources

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	filestore "cloud.google.com/go/filestore/apiv1"
	filestorepb "cloud.google.com/go/filestore/apiv1/filestorepb"

	monitoring "cloud.google.com/go/monitoring/apiv3/v2"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	compute "google.golang.org/api/compute/v1"
	container "google.golang.org/api/container/v1"
)

type GCPFileSystemHandler struct {
	Region           idrv.RegionInfo
	Ctx              context.Context
	Client           *compute.Service
	FilestoreClient  *filestore.CloudFilestoreManagerClient
	ContainerClient  *container.Service
	MonitoringClient *monitoring.MetricClient
	Credential       idrv.CredentialInfo
}

type GCPNFSVersion string

const (
	NFS_V3   GCPNFSVersion = "3.0"
	NFS_V4_1 GCPNFSVersion = "4.1"
)

// GetMetaInfo returns the file system meta info.
// Supported types are RegionType, ZoneType and DefaultType; DefaultType is handled as ZoneType.
func (fsHandler *GCPFileSystemHandler) GetMetaInfo() (irs.FileSystemMetaInfo, error) {
	metaInfo := irs.FileSystemMetaInfo{
		SupportsFileSystemType: map[irs.FileSystemType]bool{
			irs.RegionType: true,
			irs.ZoneType:   true,
		},
		SupportsVPC: map[irs.RSType]bool{
			irs.VPC: true,
		},
		SupportsNFSVersion: []string{"3.0", "4.1"},
		SupportsCapacity:   true,
		CapacityGBOptions: map[string]irs.CapacityGBRange{
			"BASIC_HDD":                     {Min: 1024, Max: 65433},   // 1~63.9T (65433.6GB)
			"BASIC_SSD":                     {Min: 2560, Max: 65433},   // 2.5~63.9T (65433.6GB)
			"ZONAL_BETWEEN_1_TO_9.75TiB":    {Min: 1024, Max: 9984},    // 1~9.75TiB, increse 0.25TiB
			"ZONAL_BETWEEN_10_TO_100TiB":    {Min: 10240, Max: 102400}, // increse 2.5TiB
			"REGIONAL_BETWEEN_1_TO_9.75TiB": {Min: 1024, Max: 9984},    // increse 0.25TiB
			"REGIONAL_BETWEEN_10_TO_100TiB": {Min: 10240, Max: 102400}, // increse 2.5TiB
		},
		PerformanceOptions: map[string][]string{
			"BASIC_HDD":                     {"DEFAULT"},                                                                           // Basic cannot be selected
			"BASIC_SSD":                     {"DEFAULT"},                                                                           // Basic cannot be selected
			"ZONAL_BETWEEN_1_TO_9.75TiB":    {"Default_fixed_9000", "Custom_Default_12000", "Custom_Min_4000", "Custom_Max_17000"}, // The default is 9200, changed to 9000
			"ZONAL_BETWEEN_10_TO_100TiB":    {"Default_fixed_92000", "Custom_Default_75000", "Custom_Min_30000", "Custom_Max_75000"},
			"REGIONAL_BETWEEN_1_TO_9.75TiB": {"Default_fixed_12000", "Custom_Default_12000", "Custom_Min_4000", "Custom_Max_17000"},
			"REGIONAL_BETWEEN_10_TO_100TiB": {"Default_fixed_92000", "Custom_Default_75000", "Custom_Min_30000", "Custom_Max_75000"},
			"IS_CUSTOM_PERFORMANCE_MODE":    {"true", "false"},
		},
		// Without Performance set, Default_fixed is used and CustomPerformanceSupported is false.
		// With CustomPerformanceSupported true, the value in PerformanceConfig is used.
		// The value must be within the Custom Min/Max; the default is Custom_Default.
	}

	return metaInfo, nil
}

// List all file system IDs, not detailed info
// Covers the connection's region and its zones.
func (fsHandler *GCPFileSystemHandler) ListIID() ([]*irs.IID, error) {

	instances, err := ListFilestoreInstancesByRegionAndZones(fsHandler.FilestoreClient, fsHandler.Client, fsHandler.Credential, fsHandler.Region, fsHandler.Ctx)
	if err != nil {
		cblogger.Error("error while listing file system instances")
		return nil, err
	}

	fsIIDList := make([]*irs.IID, 0)
	for _, instance := range instances {
		cblogger.Debug("instance", instance.Name)
		// Extract the last part of "projects/%s/locations/%s/instances/%s"
		fileStoreName := ExtractFilestoreName(instance.Name)
		cblogger.Debug("fileStoreName", fileStoreName)
		fsIIDList = append(fsIIDList, &irs.IID{SystemId: fileStoreName})
	}
	return fsIIDList, nil
}

// File System Management
func (fsHandler *GCPFileSystemHandler) CreateFileSystem(reqInfo irs.FileSystemInfo) (irs.FileSystemInfo, error) {
	cblogger.Info("CreateFileSystem")
	cblogger.Info(fsHandler.Region)
	cblogger.Info(fsHandler.Credential.ProjectID)
	cblogger.Info("context region : ", fsHandler.Region.Region, ", zone : ", fsHandler.Region.Zone, ", targetZone : ", fsHandler.Region.TargetZone)
	regionZone := ""
	tier := ""
	cblogger.Info("Check tier : ", tier, ",region : ", fsHandler.Region.Region, ",zone : ", reqInfo.Zone)
	if reqInfo.Zone != "" {
		tier = "ZONAL"
		regionZone = reqInfo.Zone
	} else {
		tier = "REGIONAL"                    // Regional by default
		regionZone = fsHandler.Region.Region // Use the region when no zone is given
	}

	// Other tiers (e.g. HDD or not) are not handled yet: they need more input.

	parent := FormatParentPath(fsHandler.Credential.ProjectID, regionZone)
	cblogger.Info("parent : ", parent)

	instanceName := reqInfo.IId.NameId
	// name check : Must be a match of regex "^(?:[a-z](?:[-a-z0-9]{0,61}[a-z0-9])?)$", (ID must start with a lowercase letter followed by up to 62 lowercase letters, numbers, or hyphens, and cannot end with a hyphen).
	if !regexp.MustCompile(`^(?:[a-z](?:[-a-z0-9]{0,61}[a-z0-9])?)$`).MatchString(instanceName) {
		return irs.FileSystemInfo{}, errors.New("instance name must start with a lowercase letter followed by up to 62 lowercase letters, numbers, or hyphens, and cannot end with a hyphen")
	}

	volumeName := reqInfo.IId.NameId
	// name check : must start with a letter followed by letters, numbers, or underscores, and cannot end with an underscore.
	if !regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]*$`).MatchString(volumeName) {
		return irs.FileSystemInfo{}, errors.New("file system name must start with a letter followed by letters, numbers, or underscores, and cannot end with an underscore")
	}

	cblogger.Info("Check capacity")
	// Capacity must be within the tier's range
	capacity := reqInfo.CapacityGB
	metaInfo, err := fsHandler.GetMetaInfo()
	if err != nil {
		return irs.FileSystemInfo{}, err
	}

	if capacity > 0 {
		err = validateInstanceCapacityRange(metaInfo, tier, capacity)
		if err != nil {
			return irs.FileSystemInfo{}, err
		}
	}
	cblogger.Info("Check performance")
	customPerformanceSupported := false
	performanceConfig := &filestorepb.Instance_PerformanceConfig{}
	if reqInfo.PerformanceInfo != nil {
		if reqInfo.PerformanceInfo["IS_CUSTOM_PERFORMANCE_MODE"] == "true" {
			// Set the performance info when given
			if reqInfo.PerformanceInfo["Throughput"] != "" {
				performanceConfig, err = extractInstancePerformanceRange(metaInfo, tier, capacity, reqInfo.PerformanceInfo)
				if err != nil {
					return irs.FileSystemInfo{}, err
				}
				customPerformanceSupported = true
			}
		}
	}
	cblogger.Info("Check squash mode")
	squashMode := getSquashMode("")
	anonUid := 0 //An integer representing the anonymous user id with a default value of 65534. Anon_uid may only be set with squashMode of ROOT_SQUASH. An error will be returned if this field is specified for other squashMode settings.
	anonGid := 0 //An integer representing the anonymous group id with a default value of 65534. Anon_gid may only be set with squashMode of ROOT_SQUASH. An error will be returned if this field is specified for other squashMode settings.
	if squashMode == filestorepb.NfsExportOptions_ROOT_SQUASH {
		anonUid = 65534
		anonGid = 65534
	}

	// PerformanceConfig is set by extractInstancePerformanceRange

	cblogger.Info("Check network")
	vpcID := reqInfo.VpcIID.SystemId
	network := fmt.Sprintf("projects/%s/global/networks/%s", fsHandler.Credential.ProjectID, vpcID)
	modes := []filestorepb.NetworkConfig_AddressMode{filestorepb.NetworkConfig_MODE_IPV4}

	cblogger.Info("Check file protocol")
	fileProtocol := filestorepb.Instance_FILE_PROTOCOL_UNSPECIFIED // The default is NFS_V3
	if reqInfo.NFSVersion == string(NFS_V4_1) {
		fileProtocol = filestorepb.Instance_NFS_V4_1
	} else if reqInfo.NFSVersion == string(NFS_V3) {
		fileProtocol = filestorepb.Instance_NFS_V3
	} else {
		fileProtocol = filestorepb.Instance_NFS_V3 // The default is NFS_V3
	}

	// IpCidrRange: "10.0.0.0/29", // Optional: a specific IP range can be set with IpCidrRange (e.g. "10.0.0.0/29")
	cblogger.Info("Check file shares") // Only one is allowed
	fileShares := []*filestorepb.FileShareConfig{
		{
			CapacityGb: capacity,
			Name:       volumeName,
			NfsExportOptions: []*filestorepb.NfsExportOptions{
				{
					IpRanges:   []string{"0.0.0.0/0"},
					AccessMode: filestorepb.NfsExportOptions_READ_WRITE,
					SquashMode: squashMode,
					AnonUid:    int64(anonUid),
					AnonGid:    int64(anonGid),
				},
			},
		},
	}

	cblogger.Info("Check network configs")
	networkConfigs := []*filestorepb.NetworkConfig{
		{
			Network: network,
			Modes:   modes,
		},
	}

	cblogger.Info("Check tags")
	tagList := make(map[string]string)
	for _, tag := range reqInfo.TagList {
		tagList[tag.Key] = tag.Value
	}

	cblogger.Info("set filestore instance")
	filestoreInstance := &filestorepb.Instance{
		//Name:              reqInfo.IId.NameId,// output only
		Tier:       getTier(tier),
		FileShares: fileShares,
		Networks:   networkConfigs,
		// PerformanceLimits: performanceLimits,
		Protocol: fileProtocol,
		Labels:   tagList,
		//Tags: tagList,// Tags have a fixed format, so key-value labels are used instead
	}
	filestoreInstance.CustomPerformanceSupported = customPerformanceSupported
	if customPerformanceSupported {
		filestoreInstance.PerformanceConfig = performanceConfig
	}

	cblogger.Info("set create instance request")
	req := &filestorepb.CreateInstanceRequest{
		Parent:     parent,
		InstanceId: instanceName,
		Instance:   filestoreInstance,
	}

	cblogger.Info("create filestore instance", req)
	// Wait until the operation completes
	instance, err := CreateFilestoreInstance(fsHandler.FilestoreClient, fsHandler.Ctx, req)
	if err != nil {
		return irs.FileSystemInfo{}, err
	}

	cblogger.Info("get filestore instance")
	instance, err2 := GetFilestoreInstance(fsHandler.FilestoreClient, fsHandler.Ctx, instance.Name)
	if err2 != nil {
		cblogger.Error(err2)
		return irs.FileSystemInfo{}, err2
	}

	instances := []*filestorepb.Instance{instance}
	// Extract the file system info (the extract helpers take arrays)
	fsInfoList, err := extractFileSystemInfo(fsHandler.Client, fsHandler.FilestoreClient, fsHandler.MonitoringClient, fsHandler.Credential, fsHandler.Region, instances)
	if err != nil {
		cblogger.Error("error while extracting file system info")
		return irs.FileSystemInfo{}, err
	}

	if len(fsInfoList) == 0 {
		return irs.FileSystemInfo{}, errors.New("file system not found")
	}

	fsInfo := fsInfoList[0]

	return *fsInfo, nil

}
func (fsHandler *GCPFileSystemHandler) ListFileSystem() ([]*irs.FileSystemInfo, error) {
	instances, err := ListFilestoreInstancesByRegionAndZones(fsHandler.FilestoreClient, fsHandler.Client, fsHandler.Credential, fsHandler.Region, fsHandler.Ctx)
	if err != nil {
		cblogger.Error("error while listing file system instances")
		return nil, err
	}
	cblogger.Debug("instances", instances)

	fsInfoList, err := extractFileSystemInfo(fsHandler.Client, fsHandler.FilestoreClient, fsHandler.MonitoringClient, fsHandler.Credential, fsHandler.Region, instances)
	if err != nil {
		cblogger.Error("error while extracting file system info")
		return nil, err
	}

	return fsInfoList, nil
}
func (fsHandler *GCPFileSystemHandler) GetFileSystem(iid irs.IID) (irs.FileSystemInfo, error) {
	instances := []*filestorepb.Instance{}
	// Look up the instance in the region
	instanceName := FormatFilestoreInstanceName(fsHandler.Credential.ProjectID, fsHandler.Region.Region, iid.SystemId)

	instance, err := GetFilestoreInstance(fsHandler.FilestoreClient, fsHandler.Ctx, instanceName)
	if err != nil {
		return irs.FileSystemInfo{}, err
	}

	if instance == nil {
		// Look up the instance in the zone
		zone := fsHandler.Region.Zone
		if fsHandler.Region.TargetZone != "" {
			zone = fsHandler.Region.TargetZone
		}
		instanceName := FormatFilestoreInstanceName(fsHandler.Credential.ProjectID, zone, iid.SystemId)

		instance, err := GetFilestoreInstance(fsHandler.FilestoreClient, fsHandler.Ctx, instanceName)
		if err != nil {
			return irs.FileSystemInfo{}, err
		}
		instances = append(instances, instance)
	} else {
		instances = append(instances, instance)
	}

	// Extract the file system info (the extract helpers take arrays)
	fsInfoList, err := extractFileSystemInfo(fsHandler.Client, fsHandler.FilestoreClient, fsHandler.MonitoringClient, fsHandler.Credential, fsHandler.Region, instances)
	if err != nil {
		cblogger.Error("error while extracting file system info")
		return irs.FileSystemInfo{}, err
	}

	if len(fsInfoList) == 0 {
		return irs.FileSystemInfo{}, errors.New("file system not found")
	}

	fsInfo := fsInfoList[0]

	return *fsInfo, nil
}
func (fsHandler *GCPFileSystemHandler) DeleteFileSystem(iid irs.IID) (bool, error) {

	// Look up by the connection's region
	instanceName := FormatFilestoreInstanceName(fsHandler.Credential.ProjectID, fsHandler.Region.Region, iid.SystemId)

	// Look up the instance in the region
	instance, err := GetFilestoreInstance(fsHandler.FilestoreClient, fsHandler.Ctx, instanceName)
	if err != nil {
		// The instance may not exist in the region
	}

	if instance == nil {
		zone := fsHandler.Region.Zone
		if fsHandler.Region.TargetZone != "" {
			zone = fsHandler.Region.TargetZone
		}
		instanceName = FormatFilestoreInstanceName(fsHandler.Credential.ProjectID, zone, iid.SystemId)
		// Look up the instance in the zone
		instance, err = GetFilestoreInstance(fsHandler.FilestoreClient, fsHandler.Ctx, instanceName)
		if err != nil {
			return false, err
		}

		if instance == nil {
			return false, errors.New("file system not found")
		}
	}

	err = DeleteFilestoreInstance(fsHandler.FilestoreClient, fsHandler.Ctx, instanceName)
	if err != nil {
		return false, err
	}
	return true, nil
}

// Access Subnet Management
// VPC networks to which the instance is connected. For this version, only a single network is supported.
func (fsHandler *GCPFileSystemHandler) AddAccessSubnet(iid irs.IID, subnetIID irs.IID) (irs.FileSystemInfo, error) {
	return irs.FileSystemInfo{}, errors.New("only a single network is supported.")
}
func (fsHandler *GCPFileSystemHandler) RemoveAccessSubnet(iid irs.IID, subnetIID irs.IID) (bool, error) {
	return false, errors.New("only a single network is supported.")
}
func (fsHandler *GCPFileSystemHandler) ListAccessSubnet(iid irs.IID) ([]irs.IID, error) {
	return nil, errors.New("only a single network is supported.")
}

// Backup Management
func (fsHandler *GCPFileSystemHandler) ScheduleBackup(reqInfo irs.FileSystemBackupInfo) (irs.FileSystemBackupInfo, error) {
	return irs.FileSystemBackupInfo{}, nil
}
func (fsHandler *GCPFileSystemHandler) OnDemandBackup(fsIID irs.IID) (irs.FileSystemBackupInfo, error) {
	return irs.FileSystemBackupInfo{}, nil
}
func (fsHandler *GCPFileSystemHandler) ListBackup(fsIID irs.IID) ([]irs.FileSystemBackupInfo, error) {
	return nil, nil
}
func (fsHandler *GCPFileSystemHandler) GetBackup(fsIID irs.IID, backupID string) (irs.FileSystemBackupInfo, error) {
	return irs.FileSystemBackupInfo{}, nil
}
func (fsHandler *GCPFileSystemHandler) DeleteBackup(fsIID irs.IID, backupID string) (bool, error) {
	return false, nil
}

func getTier(tier string) filestorepb.Instance_Tier {
	switch tier {
	case "BASIC_HDD":
		return filestorepb.Instance_STANDARD
	case "BASIC_SSD":
		return filestorepb.Instance_PREMIUM
	case "HIGH_SCALE_SSD":
		return filestorepb.Instance_HIGH_SCALE_SSD
	case "ENTERPRISE":
		return filestorepb.Instance_ENTERPRISE
	case "ZONAL":
		return filestorepb.Instance_ZONAL
	case "REGIONAL":
		return filestorepb.Instance_REGIONAL
	default:
		return filestorepb.Instance_REGIONAL
	}
}

// getSquashMode maps the squash mode name to the Filestore enum
func getSquashMode(squashMode string) filestorepb.NfsExportOptions_SquashMode {
	switch squashMode {
	case "SQUASH_MODE_UNSPECIFIED": //SquashMode not set.
		return filestorepb.NfsExportOptions_SQUASH_MODE_UNSPECIFIED
	case "NO_ROOT_SQUASH": //The Root user has root access to the file share
		return filestorepb.NfsExportOptions_NO_ROOT_SQUASH
	case "ROOT_SQUASH": //The Root user has squashed access to the anonymous uid/gid.
		return filestorepb.NfsExportOptions_ROOT_SQUASH
	default: //The Root user has root access to the file share (default).
		return filestorepb.NfsExportOptions_NO_ROOT_SQUASH
	}
}

// validateInstanceCapacityRange returns nil when the capacity is within the tier's range.
// TODO: check whether the BASIC tier needs handling
func validateInstanceCapacityRange(metaInfo irs.FileSystemMetaInfo, tier string, capacity int64) error {
	capacityGbRange := irs.CapacityGBRange{}
	switch tier {
	case "ZONAL":
		if capacity >= 1024 && capacity <= 9984 {
			capacityGbRange = metaInfo.CapacityGBOptions["ZONAL_BETWEEN_1_TO_9.75TiB"]
			if capacity >= capacityGbRange.Min && capacity <= capacityGbRange.Max {
				return nil
			}
		} else if capacity >= 10240 && capacity <= 102400 {
			capacityGbRange = metaInfo.CapacityGBOptions["ZONAL_BETWEEN_10_TO_100TiB"]
			if capacity >= capacityGbRange.Min && capacity <= capacityGbRange.Max {
				return nil
			}
		}
	case "REGIONAL":
		if capacity >= 1024 && capacity <= 9984 {
			capacityGbRange = metaInfo.CapacityGBOptions["REGIONAL_BETWEEN_1_TO_9.75TiB"]
			if capacity >= capacityGbRange.Min && capacity <= capacityGbRange.Max {
				return nil
			}
		} else if capacity >= 10240 && capacity <= 102400 {
			capacityGbRange = metaInfo.CapacityGBOptions["REGIONAL_BETWEEN_10_TO_100TiB"]
			if capacity >= capacityGbRange.Min && capacity <= capacityGbRange.Max {
				return nil
			}
		}
	}
	return errors.New("capacity is out of range. min: " + strconv.FormatInt(capacityGbRange.Min, 10) + " max: " + strconv.FormatInt(capacityGbRange.Max, 10))
}

// extractInstancePerformanceRange returns the performance config; the allowed range depends on the capacity.
func extractInstancePerformanceRange(metaInfo irs.FileSystemMetaInfo, tier string, capacityGiB int64, performanceInfo map[string]string) (*filestorepb.Instance_PerformanceConfig, error) {
	performanceConfig := &filestorepb.Instance_PerformanceConfig{}
	// Determine the actual tier key from tier and capacityGiB
	var actualTierKey string
	GiBPerTiB := int64(1024)

	if tier == "ZONAL" {
		if capacityGiB >= 1*GiBPerTiB && capacityGiB <= int64(9.75*float64(GiBPerTiB)) {
			actualTierKey = "ZONAL_BETWEEN_1_TO_9.75TiB"
		} else if capacityGiB >= 10*GiBPerTiB && capacityGiB <= 100*GiBPerTiB {
			actualTierKey = "ZONAL_BETWEEN_10_TO_100TiB"
		} else {
			return nil, fmt.Errorf("unsupported capacity for ZONAL tier: %d GiB", capacityGiB)
		}
	} else if tier == "REGIONAL" {
		if capacityGiB >= 1*GiBPerTiB && capacityGiB <= int64(9.75*float64(GiBPerTiB)) {
			actualTierKey = "REGIONAL_BETWEEN_1_TO_9.75TiB"
		} else if capacityGiB >= 10*GiBPerTiB && capacityGiB <= 100*GiBPerTiB {
			actualTierKey = "REGIONAL_BETWEEN_10_TO_100TiB"
		} else {
			return nil, fmt.Errorf("unsupported capacity for REGIONAL tier: %d GiB", capacityGiB)
		}
	} else {
		// For BASIC_HDD, BASIC_SSD, etc.
		actualTierKey = tier
	}

	// Resolve the performance tier from performanceInfo
	performanceTier := performanceInfo["PerformanceTier"]
	if performanceTier == "" {
		performanceTier = tier
	}

	performanceThroughput := performanceInfo["Throughput"]
	var requestedIops int64
	var err error

	cblogger.Debug("performanceThroughput ", performanceThroughput)
	if performanceThroughput != "" {
		requestedIops, err = strconv.ParseInt(performanceThroughput, 10, 64)
		if err != nil {
			return nil, errors.New("performance throughput is not a number")
		}

		if requestedIops == 0 { // Nothing given: use the default
			return nil, nil
		}
	}

	if tier == "BASIC_HDD" || tier == "BASIC_SSD" {
		// BASIC tiers cannot set custom IOPS/throughput:
		// return an error if the user requested a value.
		if requestedIops != 0 {
			return nil, fmt.Errorf("%s tier does not support custom IOPS. Requested IOPS: %d", tier, requestedIops)
		}
		// BASIC needs no further validation: return nil (always DEFAULT mode)
		return nil, nil
	}

	// 3. Handle ZONAL and REGIONAL tiers

	// Get the performance rules for the capacity range
	performanceCapacityRange, ok := metaInfo.PerformanceOptions[actualTierKey]
	if !ok {
		return nil, fmt.Errorf("performance rules not found for Tier '%s' capacity %d GiB (key: %s).", tier, capacityGiB, actualTierKey)
	}

	// 4. Parse the Min, Max and Default IOPS values
	var defaultIops, customMin, customMax int64
	for _, valStr := range performanceCapacityRange {
		if strings.HasPrefix(valStr, "Default_fixed_") { // Probably unused
			defaultIops, err = extractPerformanceIOPSValue(valStr)
			if err != nil {
				return nil, fmt.Errorf("default IOPS '%s' parsing error: %w", valStr, err)
			}
		} else if strings.HasPrefix(valStr, "Custom_Default_") {
			defaultIops, err = extractPerformanceIOPSValue(valStr)
			if err != nil {
				return nil, fmt.Errorf("default IOPS '%s' parsing error: %w", valStr, err)
			}
		} else if strings.HasPrefix(valStr, "Custom_Min_") {
			customMin, err = extractPerformanceIOPSValue(valStr)
			if err != nil {
				return nil, fmt.Errorf("minimum IOPS '%s' parsing error: %w", valStr, err)
			}
		} else if strings.HasPrefix(valStr, "Custom_Max_") {
			customMax, err = extractPerformanceIOPSValue(valStr)
			if err != nil {
				return nil, fmt.Errorf("maximum IOPS '%s' parsing error: %w", valStr, err)
			}
		}
	}

	// 5. Validate the requested IOPS and decide Default/Custom
	if requestedIops != 0 { // The user explicitly requested IOPS
		// Check whether it equals the default value
		if requestedIops == defaultIops {
			// The default was requested: treated as DEFAULT (CUSTOM would also work)
			fmt.Printf("Tier %s, capacity %d GiB: Default IOPS %d explicitly requested.\n", tier, capacityGiB, requestedIops)
			performanceConfig.Mode = &filestorepb.Instance_PerformanceConfig_FixedIops{
				FixedIops: &filestorepb.Instance_FixedIOPS{
					MaxIops: defaultIops,
				},
			}
		} else {
			// Validate a Custom value against Min/Max
			if requestedIops < customMin || requestedIops > customMax {
				return nil, fmt.Errorf("requested IOPS %d is outside the allowed range %d~%d IOPS for Tier '%s' (%s).",
					requestedIops, customMin, customMax, tier, formatGiB(capacityGiB))
			}
			fmt.Printf("Tier %s, capacity %d GiB: Custom IOPS %d is valid.\n", tier, capacityGiB, requestedIops)
			performanceConfig.Mode = &filestorepb.Instance_PerformanceConfig_FixedIops{
				FixedIops: &filestorepb.Instance_FixedIOPS{
					MaxIops: requestedIops,
				},
			}
		}

		//supplied IOPS 4100 must be a multiple of 1000.
		if requestedIops%1000 != 0 {
			return nil, fmt.Errorf("supplied IOPS %d must be a multiple of 1000.", requestedIops)
		}
	} else { // No IOPS requested: apply the default
		fmt.Printf("Tier %s, capacity %d GiB: No IOPS requested, applying default IOPS %d.\n", tier, capacityGiB, defaultIops)
		performanceConfig.Mode = &filestorepb.Instance_PerformanceConfig_FixedIops{
			FixedIops: &filestorepb.Instance_FixedIOPS{
				MaxIops: defaultIops,
			},
		}
	}

	return performanceConfig, nil
}

// extractPerformanceIOPSValue extracts the IOPS number from a PerformanceConfig option string.
func extractPerformanceIOPSValue(s string) (int64, error) {
	valueNumRegex := regexp.MustCompile(`_(\d+)$`)
	matches := valueNumRegex.FindStringSubmatch(s)
	if len(matches) < 2 {
		return 0, fmt.Errorf("no matching number format found: %s", s)
	}
	return strconv.ParseInt(matches[1], 10, 64)
}

// formatGiB formats GiB as TiB/GiB.
func formatGiB(gib int64) string {
	GiBPerTiB := int64(1024)
	if gib%GiBPerTiB == 0 {
		return fmt.Sprintf("%dTiB", gib/GiBPerTiB)
	}
	return fmt.Sprintf("%dGiB", gib)
}

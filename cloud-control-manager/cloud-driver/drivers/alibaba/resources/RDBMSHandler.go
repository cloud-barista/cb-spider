// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by CB-Spider Team, April 2026.

package resources

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/rds"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AlibabaRDBMSHandler struct {
	Region     idrv.RegionInfo
	Client     *rds.Client
	TagHandler *AlibabaTagHandler
}

type alibabaRDBMSEngine struct {
	cbName  string
	aliName string
}

type alibabaRDBMSStorageLookup struct {
	zoneID        string
	engineVersion string
	category      string
	storageType   string
}

func (handler *AlibabaRDBMSHandler) GetMetaInfo(dbEngine string) (irs.RDBMSMetaInfo, error) {
	cblogger.Debug("Alibaba RDS GetMetaInfo() called")

	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, "GetMetaInfo", "GetMetaInfo()")
	start := call.Start()
	requestedEngine, err := irs.NormalizeRDBMSEngine(dbEngine)
	if err != nil {
		return irs.RDBMSMetaInfo{}, err
	}
	supportedEngines, instanceSpecOptions, storageTypeOptions, storageSizeRange, err := handler.fetchRDBMSMetaOptions(requestedEngine)
	if err != nil {
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSMetaInfo{}, err
	}

	metaInfo, err := irs.BuildRDBMSMetaInfo(requestedEngine, supportedEngines, instanceSpecOptions, storageTypeOptions, storageSizeRange, true, true, true, true, true, "7-730", true, false, true, true, true)
	if err != nil {
		return irs.RDBMSMetaInfo{}, err
	}

	hiscallInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Info(call.String(hiscallInfo))

	return metaInfo, nil
}

func (handler *AlibabaRDBMSHandler) fetchRDBMSMetaOptions(dbEngine string) (map[string][]string, map[string][]string, map[string][]string, irs.StorageSizeRange, error) {
	engineNames, supportedEngines, storageTypeOptions, storageLookups, err := handler.fetchRDBMSZoneDiscovery(dbEngine)
	if err != nil {
		return nil, nil, nil, irs.StorageSizeRange{}, err
	}

	instanceSpecOptions, storageSizeRange, err := handler.fetchRDBMSInstanceOptions(engineNames, storageLookups)
	if err != nil {
		return nil, nil, nil, irs.StorageSizeRange{}, err
	}

	return supportedEngines, instanceSpecOptions, storageTypeOptions, storageSizeRange, nil
}

// fetchRDBMSZoneDiscovery queries DescribeAvailableZones for the requested engine and
// derives (a) supported engine versions, (b) supported storage types, and (c) the
// (zone, engineVersion, category, storageType) lookup combinations needed to query
// DescribeAvailableClasses. Extracted out of fetchRDBMSMetaOptions so the DBSpec
// catalog (DBSpecHandler.go) can reuse the same zone/version discovery instead of
// duplicating it.
func (handler *AlibabaRDBMSHandler) fetchRDBMSZoneDiscovery(dbEngine string) ([]alibabaRDBMSEngine, map[string][]string, map[string][]string, map[string][]alibabaRDBMSStorageLookup, error) {
	allEngineNames := []alibabaRDBMSEngine{
		{cbName: "mysql", aliName: "MySQL"},
		{cbName: "mariadb", aliName: "MariaDB"},
		{cbName: "postgresql", aliName: "PostgreSQL"},
	}
	engineNames := make([]alibabaRDBMSEngine, 0, 1)
	for _, eng := range allEngineNames {
		if eng.cbName == dbEngine {
			engineNames = append(engineNames, eng)
			break
		}
	}
	if len(engineNames) == 0 {
		return nil, nil, nil, nil, fmt.Errorf("DBEngine '%s' is not supported by Alibaba RDS", dbEngine)
	}
	engineByAlibabaName := map[string]alibabaRDBMSEngine{}
	for _, eng := range engineNames {
		engineByAlibabaName[strings.ToLower(eng.aliName)] = eng
	}

	versionSets := map[string]map[string]bool{}
	storageTypeSets := map[string]map[string]bool{}
	storageLookups := map[string][]alibabaRDBMSStorageLookup{}
	for _, eng := range engineNames {
		zonesReq := rds.CreateDescribeAvailableZonesRequest()
		zonesReq.Engine = eng.aliName
		zonesReq.InstanceChargeType = "Postpaid"
		if handler.Region.Zone != "" {
			zonesReq.ZoneId = handler.Region.Zone
		}
		zonesResp, err := handler.Client.DescribeAvailableZones(zonesReq)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("DescribeAvailableZones failed for engine %s: %w", eng.aliName, err)
		}
		selectedZoneID := handler.Region.Zone
		if selectedZoneID == "" && len(zonesResp.AvailableZones) > 0 {
			selectedZoneID = zonesResp.AvailableZones[0].ZoneId
		}
		if selectedZoneID == "" {
			return nil, nil, nil, nil, fmt.Errorf("DescribeAvailableZones returned no zones for %s", eng.aliName)
		}

		for _, zone := range zonesResp.AvailableZones {
			if zone.ZoneId != selectedZoneID {
				continue
			}
			for _, supportedEngine := range zone.SupportedEngines {
				if _, ok := engineByAlibabaName[strings.ToLower(supportedEngine.Engine)]; !ok || !strings.EqualFold(supportedEngine.Engine, eng.aliName) {
					continue
				}
				if versionSets[eng.cbName] == nil {
					versionSets[eng.cbName] = map[string]bool{}
				}
				if storageTypeSets[eng.cbName] == nil {
					storageTypeSets[eng.cbName] = map[string]bool{}
				}
				for _, engineVersion := range supportedEngine.SupportedEngineVersions {
					if engineVersion.Version == "" {
						continue
					}
					versionSets[eng.cbName][engineVersion.Version] = true
					for _, category := range engineVersion.SupportedCategorys {
						for _, storageType := range category.SupportedStorageTypes {
							if storageType.StorageType != "" {
								storageTypeSets[eng.cbName][storageType.StorageType] = true
								storageLookups[eng.aliName] = append(storageLookups[eng.aliName], alibabaRDBMSStorageLookup{
									zoneID:        zone.ZoneId,
									engineVersion: engineVersion.Version,
									category:      category.Category,
									storageType:   storageType.StorageType,
								})
							}
						}
					}
				}
			}
		}
	}

	supportedEngines := map[string][]string{}
	storageTypeOptions := map[string][]string{}
	for _, eng := range engineNames {
		versions := alibabaSortedSet(versionSets[eng.cbName])
		if len(versions) == 0 {
			return nil, nil, nil, nil, fmt.Errorf("DescribeAvailableZones returned no engine versions for %s", eng.aliName)
		}
		supportedEngines[eng.cbName] = versions

		storageTypes := alibabaSortedSet(storageTypeSets[eng.cbName])
		if len(storageTypes) == 0 {
			return nil, nil, nil, nil, fmt.Errorf("DescribeAvailableZones returned no storage types for %s", eng.aliName)
		}
		storageTypeOptions[eng.cbName] = storageTypes
	}

	return engineNames, supportedEngines, storageTypeOptions, storageLookups, nil
}

func (handler *AlibabaRDBMSHandler) fetchRDBMSInstanceOptions(engineNames []alibabaRDBMSEngine, storageLookups map[string][]alibabaRDBMSStorageLookup) (map[string][]string, irs.StorageSizeRange, error) {
	instanceSpecOptions := map[string][]string{}
	var minStorage int64
	var maxStorage int64
	latestVersionByEngine := map[string]string{}
	for _, eng := range engineNames {
		for _, lookup := range storageLookups[eng.aliName] {
			if latestVersionByEngine[eng.aliName] == "" || alibabaCompareVersionStrings(lookup.engineVersion, latestVersionByEngine[eng.aliName]) > 0 {
				latestVersionByEngine[eng.aliName] = lookup.engineVersion
			}
		}
	}

	for _, eng := range engineNames {
		instanceSpecSet := map[string]bool{}
		seenLookup := map[string]bool{}
		firstCall := true
		for _, lookup := range storageLookups[eng.aliName] {
			if lookup.engineVersion != latestVersionByEngine[eng.aliName] {
				continue
			}
			lookupKey := lookup.zoneID + ":" + lookup.engineVersion + ":" + lookup.category + ":" + lookup.storageType
			if seenLookup[lookupKey] {
				continue
			}
			seenLookup[lookupKey] = true

			// A single GetMetaInfo() call can require one DescribeAvailableClasses
			// request per (category, storageType) combination — for engines with
			// several categories (Basic/HighAvailability/AlwaysOn/Finance) and
			// storage types this can easily reach 10-20+ sequential calls. Pace
			// them instead of firing back-to-back, or Alibaba's per-user rate
			// limit rejects the burst with a "Throttling.User" error.
			if !firstCall {
				time.Sleep(describeAvailableClassesPacingDelay)
			}
			firstCall = false

			classesReq := rds.CreateDescribeAvailableClassesRequest()
			classesReq.Engine = eng.aliName
			classesReq.EngineVersion = lookup.engineVersion
			classesReq.DBInstanceStorageType = lookup.storageType
			classesReq.InstanceChargeType = "Postpaid"
			classesReq.ZoneId = lookup.zoneID
			classesReq.Category = lookup.category

			classesResp, err := handler.describeAvailableClasses(classesReq)
			if err != nil {
				return nil, irs.StorageSizeRange{}, fmt.Errorf("DescribeAvailableClasses failed for engine %s version %s category %s storage type %s zone %s: %w", eng.aliName, lookup.engineVersion, lookup.category, lookup.storageType, lookup.zoneID, err)
			}

			for _, class := range classesResp.DBInstanceClasses {
				if class.DBInstanceClass != "" {
					instanceSpecSet[class.DBInstanceClass] = true
				}
				classMin, classMax := alibabaStorageRangeValues(class)
				if classMin > 0 && (minStorage == 0 || classMin < minStorage) {
					minStorage = classMin
				}
				if classMax > maxStorage {
					maxStorage = classMax
				}
			}
		}

		instanceSpecs := alibabaSortedSet(instanceSpecSet)
		if len(instanceSpecs) > 0 {
			instanceSpecOptions[eng.cbName] = instanceSpecs
		}
	}

	if minStorage == 0 || maxStorage == 0 {
		return nil, irs.StorageSizeRange{}, errors.New("DescribeAvailableClasses returned no storage size range")
	}

	// No unit conversion applied: DescribeAvailableClasses' DBInstanceStorageRange/StorageRange
	// is widely documented as decimal GB, but the vendored SDK (auto-generated) carries no unit
	// comment to confirm this independently, so it is passed through as-is rather than guessed.
	return instanceSpecOptions, irs.StorageSizeRange{Min: minStorage, Max: maxStorage}, nil
}

// describeAvailableClassesPacingDelay is slept between successive
// DescribeAvailableClasses calls within a single GetMetaInfo() request (see
// fetchRDBMSInstanceOptions) so the (category, storageType) combinations for
// an engine version are queried as a paced sequence rather than a burst,
// which is what triggers Alibaba's per-user "Throttling.User" rate limit.
const describeAvailableClassesPacingDelay = 400 * time.Millisecond

func (handler *AlibabaRDBMSHandler) describeAvailableClasses(request *rds.DescribeAvailableClassesRequest) (*rds.DescribeAvailableClassesResponse, error) {
	type describeAvailableClassesResult struct {
		response *rds.DescribeAvailableClassesResponse
		err      error
	}

	const maxThrottleRetry = 6
	const throttleBaseWait = 5 * time.Second
	const throttleMaxWait = 60 * time.Second

	for attempt := 0; ; attempt++ {
		resultChan := make(chan describeAvailableClassesResult, 1)
		go func() {
			response, err := handler.Client.DescribeAvailableClasses(request)
			resultChan <- describeAvailableClassesResult{response: response, err: err}
		}()

		timer := time.NewTimer(20 * time.Second)
		select {
		case result := <-resultChan:
			timer.Stop()
			if result.err != nil {
				if strings.Contains(result.err.Error(), "ErrorCode: Throttling") && attempt < maxThrottleRetry {
					// Exponential backoff (5s, 10s, 20s, 40s, 60s, 60s...): a fixed
					// 5s retry proved too short against Alibaba's observed
					// recommended cooldown (X-Acs-Retry-After up to ~14s) for this
					// API, so back off further on repeated throttling instead of
					// hammering it at the same short interval.
					wait := throttleBaseWait << attempt
					if wait > throttleMaxWait || wait <= 0 {
						wait = throttleMaxWait
					}
					cblogger.Warnf("Throttling error for DescribeAvailableClasses (engine=%s, version=%s, zone=%s): %v. Waiting %s before retrying (attempt %d/%d)...",
						request.Engine, request.EngineVersion, request.ZoneId, result.err, wait, attempt+1, maxThrottleRetry)
					time.Sleep(wait)
					continue
				}
				return nil, result.err
			}
			if result.response == nil {
				return nil, errors.New("DescribeAvailableClasses returned no response")
			}
			return result.response, nil
		case <-timer.C:
			timer.Stop()
			return nil, errors.New("DescribeAvailableClasses timed out")
		}
	}
}

func alibabaStorageRangeValues(class rds.DBInstanceClass) (int64, int64) {
	if class.DBInstanceStorageRange.MinValue > 0 || class.DBInstanceStorageRange.MaxValue > 0 {
		return int64(class.DBInstanceStorageRange.MinValue), int64(class.DBInstanceStorageRange.MaxValue)
	}

	replacer := strings.NewReplacer("~", "-", ",", "-", " ", "")
	parts := strings.Split(replacer.Replace(class.StorageRange), "-")
	if len(parts) < 2 {
		return 0, 0
	}
	minValue, minErr := strconv.ParseInt(parts[0], 10, 64)
	maxValue, maxErr := strconv.ParseInt(parts[len(parts)-1], 10, 64)
	if minErr != nil || maxErr != nil {
		return 0, 0
	}
	return minValue, maxValue
}

func alibabaSortedSet(set map[string]bool) []string {
	values := make([]string, 0, len(set))
	for value := range set {
		values = append(values, value)
	}
	sort.Slice(values, func(i, j int) bool {
		return alibabaCompareVersionStrings(values[i], values[j]) < 0
	})
	return values
}

func alibabaCompareVersionStrings(leftVersion, rightVersion string) int {
	leftParts := strings.Split(leftVersion, ".")
	rightParts := strings.Split(rightVersion, ".")
	maxLen := len(leftParts)
	if len(rightParts) > maxLen {
		maxLen = len(rightParts)
	}

	for index := 0; index < maxLen; index++ {
		leftValue, rightValue := 0, 0
		if index < len(leftParts) {
			leftValue, _ = strconv.Atoi(leftParts[index])
		}
		if index < len(rightParts) {
			rightValue, _ = strconv.Atoi(rightParts[index])
		}
		if leftValue < rightValue {
			return -1
		}
		if leftValue > rightValue {
			return 1
		}
	}
	return strings.Compare(leftVersion, rightVersion)
}

func (handler *AlibabaRDBMSHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, "ListIID", "DescribeDBInstances()")
	start := call.Start()

	request := rds.CreateDescribeDBInstancesRequest()
	request.RegionId = handler.Region.Region

	var iidList []*irs.IID
	pageNumber := 1
	for {
		request.PageNumber = requests.NewInteger(pageNumber)
		request.PageSize = requests.NewInteger(100)

		response, err := handler.Client.DescribeDBInstances(request)
		if err != nil {
			hiscallInfo.ElapsedTime = call.Elapsed(start)
			cblogger.Error(err)
			LoggingError(hiscallInfo, err)
			return nil, err
		}

		for _, db := range response.Items.DBInstance {
			iid := &irs.IID{
				NameId:   db.DBInstanceDescription,
				SystemId: db.DBInstanceId,
			}
			if iid.NameId == "" {
				iid.NameId = db.DBInstanceId
			}
			iidList = append(iidList, iid)
		}

		if len(response.Items.DBInstance) < 100 {
			break
		}
		pageNumber++
	}

	hiscallInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Info(call.String(hiscallInfo))

	return iidList, nil
}

func (handler *AlibabaRDBMSHandler) CreateRDBMS(rdbmsReqInfo irs.RDBMSInfo) (irs.RDBMSInfo, error) {
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, rdbmsReqInfo.IId.NameId, "CreateDBInstance()")
	start := call.Start()

	// Validate required fields
	if rdbmsReqInfo.IId.NameId == "" {
		return irs.RDBMSInfo{}, errors.New("RDBMS NameId is required")
	}
	if rdbmsReqInfo.DBEngine == "" {
		return irs.RDBMSInfo{}, errors.New("DBEngine is required")
	}
	if rdbmsReqInfo.DBEngineVersion == "" {
		return irs.RDBMSInfo{}, errors.New("DBEngineVersion is required")
	}
	if rdbmsReqInfo.DBSpec == "" {
		return irs.RDBMSInfo{}, errors.New("DBSpec is required")
	}
	if rdbmsReqInfo.MasterUserName == "" {
		return irs.RDBMSInfo{}, errors.New("MasterUserName is required")
	}
	if rdbmsReqInfo.MasterUserPassword == "" {
		return irs.RDBMSInfo{}, errors.New("MasterUserPassword is required")
	}
	if rdbmsReqInfo.StorageSizeGiB == "" {
		return irs.RDBMSInfo{}, errors.New("StorageSizeGiB is required")
	}
	// Alibaba RDS requires VPC and Subnet (VSwitch) for instance creation
	if rdbmsReqInfo.VpcIID.SystemId == "" {
		return irs.RDBMSInfo{}, errors.New("VPC (VpcIID.SystemId) is required for Alibaba RDS")
	}
	if len(rdbmsReqInfo.SubnetIIDs) == 0 || rdbmsReqInfo.SubnetIIDs[0].SystemId == "" {
		return irs.RDBMSInfo{}, errors.New("Subnet (SubnetIIDs[0].SystemId / VSwitch) is required for Alibaba RDS")
	}

	request := rds.CreateCreateDBInstanceRequest()
	request.RegionId = handler.Region.Region
	request.Engine = strings.ToUpper(rdbmsReqInfo.DBEngine[:1]) + strings.ToLower(rdbmsReqInfo.DBEngine[1:])
	// Alibaba expects: MySQL, MariaDB, PostgreSQL
	switch strings.ToLower(rdbmsReqInfo.DBEngine) {
	case "mysql":
		request.Engine = "MySQL"
	case "mariadb":
		request.Engine = "MariaDB"
	case "postgresql":
		request.Engine = "PostgreSQL"
	default:
		return irs.RDBMSInfo{}, fmt.Errorf("unsupported engine: %s", rdbmsReqInfo.DBEngine)
	}

	request.EngineVersion = rdbmsReqInfo.DBEngineVersion
	request.DBInstanceClass = rdbmsReqInfo.DBSpec
	request.DBInstanceStorage = requests.Integer(rdbmsReqInfo.StorageSizeGiB)
	request.DBInstanceDescription = rdbmsReqInfo.IId.NameId
	request.SecurityIPList = "0.0.0.0/0" // Default, user can modify later
	request.PayType = "Postpaid"
	request.InstanceNetworkType = "VPC"
	request.DBInstanceNetType = "Intranet"

	// Storage type
	if rdbmsReqInfo.StorageType != "" {
		request.DBInstanceStorageType = rdbmsReqInfo.StorageType
	} else {
		request.DBInstanceStorageType = "cloud_essd"
	}

	// VPC and Subnet (VSwitch)
	if rdbmsReqInfo.VpcIID.SystemId != "" {
		request.VPCId = rdbmsReqInfo.VpcIID.SystemId
	}
	if len(rdbmsReqInfo.SubnetIIDs) > 0 && rdbmsReqInfo.SubnetIIDs[0].SystemId != "" {
		request.VSwitchId = rdbmsReqInfo.SubnetIIDs[0].SystemId
	}

	// Zone
	if handler.Region.Zone != "" {
		request.ZoneId = handler.Region.Zone
	}

	// HA (Category)
	if rdbmsReqInfo.HighAvailability {
		request.Category = "HighAvailability"
	} else {
		request.Category = "Basic"
	}

	// Backup Configuration
	// Note: Alibaba RDS CreateDBInstance API does not support backup settings.
	// BackupRetentionDays and BackupTime must be configured via ModifyBackupPolicy API after instance creation.
	// TODO: Implement post-creation backup configuration using ModifyBackupPolicy API
	// if rdbmsReqInfo.BackupRetentionDays > 0 || rdbmsReqInfo.BackupTime != "" {
	//     cblogger.Infof("[Alibaba RDBMS] Backup settings (RetentionDays=%d, Time=%s) will use CSP defaults. "+
	//         "Post-creation configuration via ModifyBackupPolicy is not yet implemented.",
	//         rdbmsReqInfo.BackupRetentionDays, rdbmsReqInfo.BackupTime)
	// }

	// Tags
	if len(rdbmsReqInfo.TagList) > 0 {
		tags := make([]rds.CreateDBInstanceTag, 0, len(rdbmsReqInfo.TagList))
		for _, tag := range rdbmsReqInfo.TagList {
			tags = append(tags, rds.CreateDBInstanceTag{
				Key:   tag.Key,
				Value: tag.Value,
			})
		}
		request.Tag = &tags
	}

	response, err := handler.Client.CreateDBInstance(request)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// Wait for the instance to be running
	dbInstanceId := response.DBInstanceId
	err = handler.waitForDBInstanceStatus(dbInstanceId, "Running", 600)
	if err != nil {
		cblogger.Warn("Instance created but wait for Running state failed: ", err)
	}

	// Allocate public endpoint if PublicAccess is requested
	if rdbmsReqInfo.PublicAccess {
		// The earlier wait for Running is warning-only, so the instance may still be
		// initializing; retry before giving up and rolling back.
		const maxAllocAttempts = 3
		for attempt := 1; ; attempt++ {
			allocReq := rds.CreateAllocateInstancePublicConnectionRequest()
			allocReq.DBInstanceId = dbInstanceId
			allocReq.ConnectionStringPrefix = dbInstanceId + "-pub"
			allocReq.Port = "3306"
			if strings.ToLower(rdbmsReqInfo.DBEngine) == "postgresql" {
				allocReq.Port = "5432"
			}
			_, allocErr := handler.Client.AllocateInstancePublicConnection(allocReq)
			if allocErr == nil {
				break
			}
			if attempt >= maxAllocAttempts {
				cblogger.Errorf("Failed to allocate public connection for [%s]: %v", dbInstanceId, allocErr)
				return irs.RDBMSInfo{}, handler.rollbackCreatedRDBMS(irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: dbInstanceId},
					fmt.Errorf("failed to allocate public connection after %d attempts: %w", attempt, allocErr))
			}
			cblogger.Warnf("[Alibaba] AllocateInstancePublicConnection failed (attempt %d/%d), retrying in 10s: %v", attempt, maxAllocAttempts, allocErr)
			time.Sleep(10 * time.Second)
		}
		cblogger.Infof("Public connection allocated for [%s]", dbInstanceId)

		// Wait for Running state again after public connection allocation
		err = handler.waitForDBInstanceStatus(dbInstanceId, "Running", 120)
		if err != nil {
			cblogger.Warnf("Wait for Running after public connection allocation: %v", err)
		}
	}

	// Create master user account with retry for IncorrectDBInstanceState.
	// The instance may still be initializing after public connection allocation.
	if rdbmsReqInfo.MasterUserName != "" {
		const acctRetryInterval = 15
		const acctRetryTimeout = 180
		acctAttempts := 0
		for {
			acctReq := rds.CreateCreateAccountRequest()
			acctReq.DBInstanceId = dbInstanceId
			acctReq.AccountName = rdbmsReqInfo.MasterUserName
			acctReq.AccountPassword = rdbmsReqInfo.MasterUserPassword
			acctReq.AccountType = "Super"
			_, acctErr := handler.Client.CreateAccount(acctReq)
			if acctErr == nil {
				cblogger.Infof("Master account [%s] created for [%s]", rdbmsReqInfo.MasterUserName, dbInstanceId)
				break
			}
			if strings.Contains(acctErr.Error(), "IncorrectDBInstanceState") {
				elapsed := acctAttempts * acctRetryInterval
				if elapsed >= acctRetryTimeout {
					return irs.RDBMSInfo{}, handler.rollbackCreatedRDBMS(irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: dbInstanceId},
						fmt.Errorf("failed to create master account after %ds: %w", acctRetryTimeout, acctErr))
				}
				cblogger.Warnf("[Alibaba] IncorrectDBInstanceState on account create attempt %d – retrying in %ds: %v",
					acctAttempts+1, acctRetryInterval, acctErr)
				time.Sleep(time.Duration(acctRetryInterval) * time.Second)
				acctAttempts++
				continue
			}
			return irs.RDBMSInfo{}, handler.rollbackCreatedRDBMS(irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: dbInstanceId},
				fmt.Errorf("failed to create master account: %w", acctErr))
		}
	}

	// Set deletion protection if requested
	if rdbmsReqInfo.DeletionProtection {
		modReq := rds.CreateModifyDBInstanceDeletionProtectionRequest()
		modReq.DBInstanceId = dbInstanceId
		modReq.DeletionProtection = "true"
		_, modErr := handler.Client.ModifyDBInstanceDeletionProtection(modReq)
		if modErr != nil {
			cblogger.Warn("Failed to set deletion protection: ", modErr)
		}
	}

	// The post-create steps above (public connection, master account, deletion protection)
	// can leave the instance in a transitional state for a while. Wait until it is Running
	// again, so the caller does not treat an instance that is still changing as finished
	// (e.g., an immediate DeleteRDBMS would fail with IncorrectDBInstanceState).
	if rdbmsReqInfo.PublicAccess || rdbmsReqInfo.MasterUserName != "" || rdbmsReqInfo.DeletionProtection {
		if waitErr := handler.waitForDBInstanceStatus(dbInstanceId, "Running", 600); waitErr != nil {
			cblogger.Warnf("[Alibaba] RDBMS %s did not return to Running after the post-create steps: %v", dbInstanceId, waitErr)
		}
	}

	// Get the created instance info.
	// Retry the final info fetch so a transient API error does not destroy a
	// successfully created instance.
	const maxGetAttempts = 3
	var rdbmsInfo irs.RDBMSInfo
	for attempt := 1; ; attempt++ {
		rdbmsInfo, err = handler.GetRDBMS(irs.IID{SystemId: dbInstanceId})
		if err == nil {
			break
		}
		if attempt >= maxGetAttempts {
			return irs.RDBMSInfo{}, handler.rollbackCreatedRDBMS(irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: dbInstanceId},
				fmt.Errorf("failed to get created RDBMS info after %d attempts: %w", attempt, err))
		}
		cblogger.Warnf("[Alibaba] get created RDBMS info failed (attempt %d/%d), retrying in 10s: %v", attempt, maxGetAttempts, err)
		time.Sleep(10 * time.Second)
	}
	return rdbmsInfo, nil
}

// rollbackCreatedRDBMS best-effort deletes a partially-created instance when a
// post-create step fails, so the CSP is not left with an orphaned RDBMS.
func (handler *AlibabaRDBMSHandler) rollbackCreatedRDBMS(rdbmsIID irs.IID, cause error) error {
	cblogger.Errorf("CreateRDBMS failed after instance creation (%s); attempting rollback deletion: %v", rdbmsIID.SystemId, cause)
	if _, delErr := handler.DeleteRDBMS(rdbmsIID); delErr != nil {
		cblogger.Errorf("rollback deletion of RDBMS (%s) failed: %v", rdbmsIID.SystemId, delErr)
		return fmt.Errorf("%w (rollback deletion also failed: %v)", cause, delErr)
	}
	cblogger.Infof("rollback deletion of RDBMS (%s) succeeded", rdbmsIID.SystemId)
	return fmt.Errorf("%w (partially-created RDBMS was rolled back and deleted)", cause)
}

func (handler *AlibabaRDBMSHandler) ListRDBMS() ([]*irs.RDBMSInfo, error) {
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, "ListRDBMS", "DescribeDBInstances()")
	start := call.Start()

	request := rds.CreateDescribeDBInstancesRequest()
	request.RegionId = handler.Region.Region

	rdbmsList := []*irs.RDBMSInfo{}
	pageNumber := 1
	for {
		request.PageNumber = requests.NewInteger(pageNumber)
		request.PageSize = requests.NewInteger(100)

		response, err := handler.Client.DescribeDBInstances(request)
		if err != nil {
			hiscallInfo.ElapsedTime = call.Elapsed(start)
			cblogger.Error(err)
			LoggingError(hiscallInfo, err)
			return nil, err
		}

		for _, db := range response.Items.DBInstance {
			// Get detailed attribute for each instance
			attrInfo, err := handler.getDBInstanceAttribute(db.DBInstanceId)
			if err != nil {
				cblogger.Warn("Failed to get attribute for ", db.DBInstanceId, ": ", err)
				// An instance deleted after the list call is left out instead of listed from
				// the stale list item.
				if errors.Is(err, errAlibabaDBInstanceNotFound) || isAlibabaNotFoundError(err) {
					continue
				}
				// Any other failure: use basic info from the list and report the error.
				rdbmsInfo := handler.convertListItemToRDBMSInfo(&db)
				rdbmsInfo.KeyValueList = addLookupError(rdbmsInfo.KeyValueList, fmt.Sprintf("failed to get the instance details: %v", err))
				rdbmsList = append(rdbmsList, &rdbmsInfo)
				continue
			}
			rdbmsList = append(rdbmsList, &attrInfo)
		}

		if len(response.Items.DBInstance) < 100 {
			break
		}
		pageNumber++
	}

	hiscallInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Info(call.String(hiscallInfo))

	return rdbmsList, nil
}

func (handler *AlibabaRDBMSHandler) GetRDBMS(rdbmsIID irs.IID) (irs.RDBMSInfo, error) {
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, rdbmsIID.NameId, "DescribeDBInstanceAttribute()")
	start := call.Start()

	rdbmsInfo, err := handler.getDBInstanceAttribute(rdbmsIID.SystemId)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	return rdbmsInfo, nil
}

func (handler *AlibabaRDBMSHandler) DeleteRDBMS(rdbmsIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, rdbmsIID.NameId, "DeleteDBInstance()")
	start := call.Start()

	// Check and disable deletion protection first
	attrInfo, err := handler.getDBInstanceAttribute(rdbmsIID.SystemId)
	if err == nil && attrInfo.DeletionProtection {
		modReq := rds.CreateModifyDBInstanceDeletionProtectionRequest()
		modReq.DBInstanceId = rdbmsIID.SystemId
		modReq.DeletionProtection = "false"
		_, modErr := handler.Client.ModifyDBInstanceDeletionProtection(modReq)
		if modErr != nil {
			cblogger.Warn("Failed to disable deletion protection: ", modErr)
		}
	}

	// The instance rejects deletion with IncorrectDBInstanceState while another operation
	// is in progress (e.g., right after creation); retry for a while before giving up.
	deadline := time.Now().Add(alibabaRDBMSBusyRetryTimeout)
	for {
		request := rds.CreateDeleteDBInstanceRequest()
		request.DBInstanceId = rdbmsIID.SystemId
		_, err = handler.Client.DeleteDBInstance(request)
		if err == nil || !strings.Contains(err.Error(), "IncorrectDBInstanceState") || time.Now().After(deadline) {
			break
		}
		cblogger.Warnf("[Alibaba] DeleteRDBMS %s: the instance is busy (IncorrectDBInstanceState); retrying in 15s", rdbmsIID.SystemId)
		time.Sleep(15 * time.Second)
	}
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}

	// Alibaba deletes asynchronously. Wait until the instance is gone, so the caller does
	// not drop the metadata (and the user does not delete the VPC/VSwitch, which fails with
	// DependencyViolation.Rds) while the instance still exists in the CSP. On a timeout an
	// error is returned, so the metadata is kept and the deletion can be checked later.
	if err := handler.waitForDBInstanceDeleted(rdbmsIID.SystemId, alibabaRDBMSDeleteTimeout); err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	return true, nil
}

const (
	alibabaRDBMSBusyRetryTimeout = 10 * time.Minute
	alibabaRDBMSDeleteTimeout    = 30 * time.Minute
)

// waitForDBInstanceDeleted polls until DescribeDBInstanceAttribute no longer finds the instance.
// Other lookup errors are tolerated up to deleteWaitMaxConsecutiveErrors in a row.
func (handler *AlibabaRDBMSHandler) waitForDBInstanceDeleted(dbInstanceId string, timeout time.Duration) error {
	return waitUntil(fmt.Sprintf("RDBMS instance '%s' is deleted", dbInstanceId), timeout, 15*time.Second, func() (bool, error) {
		request := rds.CreateDescribeDBInstanceAttributeRequest()
		request.DBInstanceId = dbInstanceId
		response, err := handler.Client.DescribeDBInstanceAttribute(request)
		if err != nil {
			// A deleted instance is reported as InvalidDBInstanceName.NotFound (observed) or
			// InvalidDBInstanceId.NotFound.
			if strings.Contains(err.Error(), "InvalidDBInstanceName.NotFound") || strings.Contains(err.Error(), "InvalidDBInstanceId.NotFound") {
				return true, nil
			}
			return false, err
		}
		if len(response.Items.DBInstanceAttribute) == 0 {
			return true, nil
		}
		cblogger.Infof("[Alibaba] RDBMS %s status while waiting for deletion: %s", dbInstanceId, response.Items.DBInstanceAttribute[0].DBInstanceStatus)
		return false, nil
	})
}

// ===== Helper Functions =====

// errAlibabaDBInstanceNotFound is returned when DescribeDBInstanceAttribute returns no instance.
var errAlibabaDBInstanceNotFound = errors.New("DB instance not found")

func (handler *AlibabaRDBMSHandler) getDBInstanceAttribute(dbInstanceId string) (irs.RDBMSInfo, error) {
	request := rds.CreateDescribeDBInstanceAttributeRequest()
	request.DBInstanceId = dbInstanceId

	response, err := handler.Client.DescribeDBInstanceAttribute(request)
	if err != nil {
		return irs.RDBMSInfo{}, err
	}

	if len(response.Items.DBInstanceAttribute) == 0 {
		return irs.RDBMSInfo{}, fmt.Errorf("%w: %s", errAlibabaDBInstanceNotFound, dbInstanceId)
	}

	attr := response.Items.DBInstanceAttribute[0]
	rdbmsInfo := handler.convertAttributeToRDBMSInfo(&attr)

	// Retrieve public endpoint via DescribeDBInstanceNetInfo
	netReq := rds.CreateDescribeDBInstanceNetInfoRequest()
	netReq.DBInstanceId = dbInstanceId
	netResp, netErr := handler.Client.DescribeDBInstanceNetInfo(netReq)
	if netErr != nil && !isAlibabaNotFoundError(netErr) {
		// Without the network info the public endpoint is unknown: report it instead of showing no public access.
		cblogger.Errorf("failed to get the network info of RDBMS %s: %v", dbInstanceId, netErr)
		rdbmsInfo.KeyValueList = addLookupError(rdbmsInfo.KeyValueList, "failed to get the network info: "+netErr.Error())
	}
	if netErr == nil && netResp != nil {
		for _, netInfo := range netResp.DBInstanceNetInfos.DBInstanceNetInfo {
			if netInfo.IPType == "Public" {
				// Add port to endpoint
				if netInfo.Port != "" {
					rdbmsInfo.Endpoint = fmt.Sprintf("%s:%s", netInfo.IPAddress, netInfo.Port)
				} else {
					rdbmsInfo.Endpoint = netInfo.IPAddress
				}
				rdbmsInfo.PublicAccess = true
				break
			}
		}
	}

	// Retrieve backup policy via DescribeBackupPolicy
	backupReq := rds.CreateDescribeBackupPolicyRequest()
	backupReq.DBInstanceId = dbInstanceId
	backupResp, backupErr := handler.Client.DescribeBackupPolicy(backupReq)
	if backupErr == nil && backupResp != nil {
		rdbmsInfo.BackupRetentionDays = backupResp.BackupRetentionPeriod
		rdbmsInfo.BackupTime = backupResp.PreferredBackupTime
	} else if backupErr != nil {
		cblogger.Debug("Failed to retrieve backup policy: ", backupErr)
		if !isAlibabaNotFoundError(backupErr) {
			rdbmsInfo.KeyValueList = addLookupError(rdbmsInfo.KeyValueList, "failed to get the backup policy: "+backupErr.Error())
		}
	}

	return rdbmsInfo, nil
}

func (handler *AlibabaRDBMSHandler) convertAttributeToRDBMSInfo(attr *rds.DBInstanceAttribute) irs.RDBMSInfo {
	rdbmsInfo := irs.RDBMSInfo{}

	rdbmsInfo.IId = irs.IID{
		NameId:   attr.DBInstanceDescription,
		SystemId: attr.DBInstanceId,
	}
	if rdbmsInfo.IId.NameId == "" {
		rdbmsInfo.IId.NameId = attr.DBInstanceId
	}

	rdbmsInfo.DBEngine = strings.ToLower(attr.Engine)
	rdbmsInfo.DBEngineVersion = attr.EngineVersion
	rdbmsInfo.DBSpec = attr.DBInstanceClass
	rdbmsInfo.StorageType = attr.DBInstanceStorageType
	rdbmsInfo.StorageSizeGiB = strconv.Itoa(attr.DBInstanceStorage)
	rdbmsInfo.Endpoint = attr.ConnectionString

	// VPC
	rdbmsInfo.VpcIID = irs.IID{SystemId: attr.VpcId}

	// Subnet (VSwitch)
	if attr.VSwitchId != "" {
		rdbmsInfo.SubnetIIDs = []irs.IID{{SystemId: attr.VSwitchId}}
	}

	// Status
	rdbmsInfo.Status = convertAlibabaStatusToRDBMSStatus(attr.DBInstanceStatus)

	// HA and DBInstanceType (Category)
	if attr.Category == "HighAvailability" || attr.Category == "AlwaysOn" || attr.Category == "Finance" {
		rdbmsInfo.HighAvailability = true
	}
	rdbmsInfo.DBInstanceType = attr.Category

	// Deletion protection
	rdbmsInfo.DeletionProtection = attr.DeletionProtection

	// Created time
	if attr.CreationTime != "" {
		t, err := time.Parse("2006-01-02T15:04:05Z", attr.CreationTime)
		if err == nil {
			rdbmsInfo.CreatedTime = t
		}
	}

	// Backup/Encryption are not directly exposed in attribute - requires separate API calls
	// BackupRetentionDays and BackupTime are retrieved via DescribeBackupPolicy in getDBInstanceAttribute
	rdbmsInfo.BackupRetentionDays = 0
	rdbmsInfo.BackupTime = "NA"
	rdbmsInfo.Encryption = false // Requires separate DescribeDBInstanceSSL/encryption API

	// PublicAccess is determined by DescribeDBInstanceNetInfo in getDBInstanceAttribute
	rdbmsInfo.PublicAccess = false

	// KeyValueList
	rdbmsInfo.KeyValueList = irs.StructToKeyValueList(attr)

	// TagList
	handler.setRDBMSTags(&rdbmsInfo)

	return rdbmsInfo
}

func (handler *AlibabaRDBMSHandler) convertListItemToRDBMSInfo(db *rds.DBInstance) irs.RDBMSInfo {
	rdbmsInfo := irs.RDBMSInfo{}

	rdbmsInfo.IId = irs.IID{
		NameId:   db.DBInstanceDescription,
		SystemId: db.DBInstanceId,
	}
	if rdbmsInfo.IId.NameId == "" {
		rdbmsInfo.IId.NameId = db.DBInstanceId
	}

	rdbmsInfo.DBEngine = strings.ToLower(db.Engine)
	rdbmsInfo.DBEngineVersion = db.EngineVersion
	rdbmsInfo.DBSpec = db.DBInstanceClass
	rdbmsInfo.StorageType = db.DBInstanceStorageType
	rdbmsInfo.Endpoint = db.ConnectionString
	rdbmsInfo.StorageSizeGiB = "NA"
	rdbmsInfo.BackupTime = "NA"

	rdbmsInfo.VpcIID = irs.IID{SystemId: db.VpcId}
	if db.VSwitchId != "" {
		rdbmsInfo.SubnetIIDs = []irs.IID{{SystemId: db.VSwitchId}}
	}

	rdbmsInfo.Status = convertAlibabaStatusToRDBMSStatus(db.DBInstanceStatus)

	if db.Category == "HighAvailability" || db.Category == "AlwaysOn" || db.Category == "Finance" {
		rdbmsInfo.HighAvailability = true
	}
	rdbmsInfo.DBInstanceType = db.Category

	if db.CreateTime != "" {
		t, err := time.Parse("2006-01-02T15:04:05Z", db.CreateTime)
		if err == nil {
			rdbmsInfo.CreatedTime = t
		}
	}

	// TagList
	handler.setRDBMSTags(&rdbmsInfo)

	return rdbmsInfo
}

// setRDBMSTags sets the tags of the instance; a failed tag lookup is reported in the LookupError entry.
func (handler *AlibabaRDBMSHandler) setRDBMSTags(rdbmsInfo *irs.RDBMSInfo) {
	if handler.TagHandler == nil {
		return
	}
	tags, err := handler.TagHandler.ListTag(irs.RDBMS, rdbmsInfo.IId)
	if err != nil && !isAlibabaNotFoundError(err) {
		cblogger.Errorf("failed to get the tags of RDBMS %s: %v", rdbmsInfo.IId.SystemId, err)
		rdbmsInfo.KeyValueList = addLookupError(rdbmsInfo.KeyValueList, "failed to get the tags: "+err.Error())
	}
	rdbmsInfo.TagList = tags
}

func convertAlibabaStatusToRDBMSStatus(status string) irs.RDBMSStatus {
	switch status {
	case "Creating", "Restoring", "Importing":
		return irs.RDBMSCreating
	case "Running":
		return irs.RDBMSAvailable
	case "Deleting":
		return irs.RDBMSDeleting
	case "DBInstanceClassChanging", "GuardDBInstanceCreating", "ReplicaCreating",
		"Rebooting", "Transing", "TransingToOthers", "EngineVersionUpgrading",
		"MinorVersionUpgrading", "NET_CREATING", "NET_DELETING",
		"Switching", "DISK_EXPANDING",
		// transient statuses of a working instance, e.g. while the public connection is allocated
		// right after the creation (DBInstanceNetTypeChanging): they were reported as Error
		"DBInstanceNetTypeChanging", "NET_MODIFYING", "TRANSING", "ImportingFromOthers",
		"GuardSwitching", "INS_CLONING", "MAINTAINING", "DBInstanceRenewing",
		// transient status right after the master account is created (observed during CreateRDBMS)
		"ACCOUNT_MODE_UPGRADING":
		return irs.RDBMSAvailable
	case "Locked", "LockMode":
		return irs.RDBMSStopped
	default:
		cblogger.Warnf("Unknown Alibaba RDBMS status [%s]: reported as %s", status, irs.RDBMSError)
		return irs.RDBMSError
	}
}

func (handler *AlibabaRDBMSHandler) waitForDBInstanceStatus(dbInstanceId string, targetStatus string, timeoutSec int) error {
	for elapsed := 0; elapsed < timeoutSec; elapsed += 15 {
		request := rds.CreateDescribeDBInstanceAttributeRequest()
		request.DBInstanceId = dbInstanceId

		response, err := handler.Client.DescribeDBInstanceAttribute(request)
		if err != nil {
			return err
		}

		if len(response.Items.DBInstanceAttribute) > 0 {
			if response.Items.DBInstanceAttribute[0].DBInstanceStatus == targetStatus {
				return nil
			}
		}

		time.Sleep(15 * time.Second)
	}
	return fmt.Errorf("timeout waiting for instance %s to reach status %s", dbInstanceId, targetStatus)
}

// ─── rdbmsDatabaseManager interface implementation ───────────────────────────

// CreateDatabase creates a database in an Alibaba Cloud RDS instance.
func (handler *AlibabaRDBMSHandler) CreateDatabase(rdbmsSystemId, dbEngine, dbName string) error {
	return handler.CreateDatabaseWithOptions(rdbmsSystemId, dbEngine, dbName, "", "")
}

// CreateDatabaseWithOptions creates a database in an Alibaba Cloud RDS instance, optionally with an
// explicit charset and/or collation. Charset defaults to utf8mb4 when not specified, preserving
// CB-Spider's prior default. CB-Spider only checks that the value is safe to use as a SQL identifier
// (see RDBMSManager.go) and otherwise passes it through unvalidated -- Alibaba RDS itself rejects
// anything it doesn't recognize.
//
// CollationName has no typed field on this version of the Alibaba Go SDK's CreateDatabaseRequest
// even though the underlying RDS CreateDatabase API accepts it, so it's added to the request's raw
// query parameters instead. Alibaba's docs describe CollationName as MySQL-only; behavior when
// dbEngine is mariadb is unverified -- let the API's own response be the source of truth.
func (handler *AlibabaRDBMSHandler) CreateDatabaseWithOptions(rdbmsSystemId, dbEngine, dbName, charset, collation string) error {
	// Alibaba's RDS CreateDatabase API documents CollationName as "MySQL instances only" -- and
	// empirically (see test/rdbms-mariadb-test/collation-test), a MariaDB instance accepts the
	// request without error but silently keeps its own default collation instead, discarding the
	// requested value. Reject this combination explicitly rather than let the caller believe their
	// collation was applied when it wasn't.
	if collation != "" && strings.EqualFold(dbEngine, "mariadb") {
		return fmt.Errorf("Alibaba CreateDatabase: Collation is not supported on MariaDB instances (Alibaba's API documents CollationName as MySQL-only, and a MariaDB instance silently ignores it rather than erroring) -- omit Collation and specify only Charset")
	}

	req := rds.CreateCreateDatabaseRequest()
	req.DBInstanceId = rdbmsSystemId
	req.DBName = dbName
	if charset == "" {
		charset = "utf8mb4"
	}
	req.CharacterSetName = charset
	if collation != "" {
		if req.QueryParams == nil {
			req.QueryParams = map[string]string{}
		}
		req.QueryParams["CollationName"] = collation
	}
	if _, err := handler.Client.CreateDatabase(req); err != nil {
		return fmt.Errorf("Alibaba CreateDatabase: %w", err)
	}
	return nil
}

// ListDatabases lists all databases in an Alibaba Cloud RDS instance.
func (handler *AlibabaRDBMSHandler) ListDatabases(rdbmsSystemId, dbEngine string) ([]string, error) {
	req := rds.CreateDescribeDatabasesRequest()
	req.DBInstanceId = rdbmsSystemId
	resp, err := handler.Client.DescribeDatabases(req)
	if err != nil {
		return nil, fmt.Errorf("Alibaba ListDatabases: %w", err)
	}
	var names []string
	for _, db := range resp.Databases.Database {
		names = append(names, db.DBName)
	}
	return names, nil
}

// DeleteDatabase deletes a database from an Alibaba Cloud RDS instance.
func (handler *AlibabaRDBMSHandler) DeleteDatabase(rdbmsSystemId, dbEngine, dbName string) error {
	req := rds.CreateDeleteDatabaseRequest()
	req.DBInstanceId = rdbmsSystemId
	req.DBName = dbName
	if _, err := handler.Client.DeleteDatabase(req); err != nil {
		return fmt.Errorf("Alibaba DeleteDatabase: %w", err)
	}
	return nil
}

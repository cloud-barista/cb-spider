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
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IBM/cloud-databases-go-sdk/clouddatabasesv5"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/globaltaggingv1"
	"github.com/IBM/platform-services-go-sdk/resourcecontrollerv2"
	"github.com/IBM/platform-services-go-sdk/resourcemanagerv2"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// IBM Cloud Databases service plan IDs (from IBM Global Catalog)
const (
	ibmServiceIDMySQL   = "databases-for-mysql"
	ibmServiceIDPG      = "databases-for-postgresql"
	ibmStorageUnitGB    = 1024
	ibmDefaultAdminUser = "admin"
	ibmRDBMSTimeoutSec  = 60 * 60

	// ibmGen1StorageType is the only platform generation CB-Spider provisions.
	// IBM's Global Catalog plans ("standard" / "standard-gen2") are not a
	// storage type - they select Gen1 vs Gen2 platform generation, and Gen2
	// is only available in select regions with a different endpoint/compute
	// model. See resolveRDBMSResourcePlanID.
	ibmGen1StorageType = "standard"

	ibmCatalogRetryCount    = 3
	ibmCatalogRetryInterval = 5 * time.Second
)

// isTransientIBMCatalogError reports whether err is IBM's transient Global
// Catalog inconsistency ("plan is listed but not yet resolvable for
// provisioning"), which is worth retrying rather than failing immediately.
func isTransientIBMCatalogError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "retrieving data from global catalog") ||
		strings.Contains(msg, "error while retrieving the resource")
}

var ibmRDBMSHostFlavorIDs = map[string]bool{
	"multitenant":          true,
	"b3c.4x16.encrypted":   true,
	"b3c.8x32.encrypted":   true,
	"m3c.8x64.encrypted":   true,
	"b3c.16x64.encrypted":  true,
	"b3c.32x128.encrypted": true,
	"m3c.30x240.encrypted": true,
	"bx3d.4x20":            true,
	"bx3d.8x40":            true,
	"mx3d.8x64":            true,
}

type IbmRDBMSHandler struct {
	CredentialInfo     idrv.CredentialInfo
	Region             idrv.RegionInfo
	Ctx                context.Context
	ResourceController *resourcecontrollerv2.ResourceControllerV2
	TaggingService     *globaltaggingv1.GlobalTaggingV1
	CloudDBService     *clouddatabasesv5.CloudDatabasesV5
}

func (handler *IbmRDBMSHandler) GetMetaInfo(dbEngine string) (irs.RDBMSMetaInfo, error) {
	cblogger.Debug("IBM Cloud GetMetaInfo() called")

	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, "GetMetaInfo", "ListDeployables()/GetDefaultScalingGroups()")
	start := call.Start()
	requestedEngine, err := irs.NormalizeRDBMSEngine(dbEngine)
	if err != nil {
		return irs.RDBMSMetaInfo{}, err
	}
	supportedEngines, err := handler.fetchRDBMSVersions()
	if err != nil {
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSMetaInfo{}, err
	}
	instanceSpecOptions := handler.fetchRDBMSInstanceSpecOptions()
	storageTypeOptions := map[string][]string{"mysql": {"NA"}, "postgresql": {"NA"}}
	storageSizeRange, err := handler.fetchRDBMSStorageSizeRange(requestedEngine)
	if err != nil {
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSMetaInfo{}, err
	}
	// fetchRDBMSStorageSizeRange() returns Disk.MinimumMb/MaximumMb divided by
	// ibmStorageUnitGB(1024), i.e. GiB — but that raw GiB value is also reused as-is by
	// validateRDBMSStorageSizeRange()/CreateRDBMS() for request validation and the
	// members_disk_allocation_mb calculation, so it must NOT be changed there. Convert to
	// decimal GB only for this GetMetaInfo() response (RDBMSMetaInfo.StorageSizeRangeGB).
	metaInfoStorageSizeRange := irs.StorageSizeRange{
		Min: irs.GiBToGB(storageSizeRange.Min),
		Max: irs.GiBToGB(storageSizeRange.Max),
	}

	metaInfo, err := irs.BuildRDBMSMetaInfo(requestedEngine, supportedEngines, instanceSpecOptions, storageTypeOptions, metaInfoStorageSizeRange, true, true, true, true, true, "NA", false, false, false, true, true)
	if err != nil {
		return irs.RDBMSMetaInfo{}, err
	}
	metaInfo.MarkStatic("StorageTypeOptions", "IBM Cloud Databases' Global Catalog plans (\"standard\"/\"standard-gen2\") select the Gen1 vs Gen2 platform generation, not a storage type; CB-Spider only provisions Gen1 (\"standard\").")

	hiscallInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Info(call.String(hiscallInfo))

	return metaInfo, nil
}

func (handler *IbmRDBMSHandler) fetchRDBMSVersions() (map[string][]string, error) {
	validEngines := map[string]bool{
		"mysql":      true,
		"postgresql": true,
	}
	supportedEngines := map[string][]string{}

	resp, _, err := handler.CloudDBService.ListDeployablesWithContext(handler.getContext(), handler.CloudDBService.NewListDeployablesOptions())
	if err != nil {
		return nil, fmt.Errorf("ListDeployables failed: %w", err)
	}
	if resp == nil || len(resp.Deployables) == 0 {
		return nil, errors.New("ListDeployables returned no deployable database metadata")
	}

	for _, deployable := range resp.Deployables {
		if deployable.Type == nil || !validEngines[*deployable.Type] {
			continue
		}
		var versions []string
		for _, version := range deployable.Versions {
			if version.Version == nil || version.Status == nil || *version.Status == clouddatabasesv5.DeployablesVersionsItemStatusDeprecatedConst {
				continue
			}
			versions = append(versions, *version.Version)
		}
		if len(versions) > 0 {
			supportedEngines[*deployable.Type] = versions
		}
	}

	return supportedEngines, nil
}

// fetchRDBMSInstanceSpecOptions lists currently orderable host flavor IDs per engine via
// fetchIbmHostFlavorSet (CreateCapability(flavors); falls back to the static
// ibmRDBMSHostFlavorIDs catalog if that call fails), rather than always returning the fixed
// catalog regardless of what IBM actually sells in this engine/region right now.
func (handler *IbmRDBMSHandler) fetchRDBMSInstanceSpecOptions() map[string][]string {
	result := map[string][]string{}
	for _, engine := range []string{"mysql", "postgresql"} {
		set := handler.fetchIbmHostFlavorSet(engine)
		hostFlavors := make([]string, 0, len(set))
		for flavor := range set {
			hostFlavors = append(hostFlavors, flavor)
		}
		sort.Strings(hostFlavors)
		result[engine] = hostFlavors
	}
	return result
}

func (handler *IbmRDBMSHandler) fetchRDBMSStorageSizeRange(dbEngine string) (irs.StorageSizeRange, error) {
	resp, _, err := handler.CloudDBService.GetDefaultScalingGroupsWithContext(handler.getContext(), handler.CloudDBService.NewGetDefaultScalingGroupsOptions(dbEngine))
	if err != nil {
		return irs.StorageSizeRange{}, fmt.Errorf("GetDefaultScalingGroups failed for %s: %w", dbEngine, err)
	}
	if resp == nil || len(resp.Groups) == 0 {
		return irs.StorageSizeRange{}, fmt.Errorf("GetDefaultScalingGroups returned no scaling groups for %s", dbEngine)
	}

	var minMB, maxMB int64
	for _, group := range resp.Groups {
		if group.ID == nil || *group.ID != clouddatabasesv5.GroupIDMemberConst || group.Disk == nil {
			continue
		}
		if group.Disk.MinimumMb != nil {
			minMB = *group.Disk.MinimumMb
		}
		if group.Disk.MaximumMb != nil {
			maxMB = *group.Disk.MaximumMb
		}
		break
	}
	if minMB <= 0 || maxMB <= 0 {
		return irs.StorageSizeRange{}, fmt.Errorf("GetDefaultScalingGroups returned invalid member disk range for %s: minMB=%d, maxMB=%d", dbEngine, minMB, maxMB)
	}

	return irs.StorageSizeRange{
		Min: minMB / ibmStorageUnitGB,
		Max: maxMB / ibmStorageUnitGB,
	}, nil
}

func ibmRDBMSServiceID(dbEngine string) (string, error) {
	switch dbEngine {
	case "mysql":
		return ibmServiceIDMySQL, nil
	case "postgresql":
		return ibmServiceIDPG, nil
	default:
		return "", fmt.Errorf("unsupported IBM RDBMS engine: %s", dbEngine)
	}
}

func (handler *IbmRDBMSHandler) getContext() context.Context {
	if handler.Ctx != nil {
		return handler.Ctx
	}
	return context.Background()
}

func (handler *IbmRDBMSHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, "ListIID", "ListResourceInstances()")
	start := call.Start()

	var iidList []*irs.IID

	// List MySQL instances
	mysqlIIDs, err := handler.listResourceInstancesByType(ibmServiceIDMySQL)
	if err != nil {
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	iidList = append(iidList, mysqlIIDs...)

	// List PostgreSQL instances
	pgIIDs, err := handler.listResourceInstancesByType(ibmServiceIDPG)
	if err != nil {
		// As in ListRDBMS: a partial list would hide the PostgreSQL instances.
		err = fmt.Errorf("failed to list the PostgreSQL instances: %w", err)
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	iidList = append(iidList, pgIIDs...)

	hiscallInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Info(call.String(hiscallInfo))

	return iidList, nil
}

func (handler *IbmRDBMSHandler) CreateRDBMS(rdbmsReqInfo irs.RDBMSInfo) (irs.RDBMSInfo, error) {
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, rdbmsReqInfo.IId.NameId, "CreateResourceInstance()")
	start := call.Start()

	// Validate required fields
	if rdbmsReqInfo.IId.NameId == "" {
		return irs.RDBMSInfo{}, errors.New("RDBMS NameId is required")
	}
	if rdbmsReqInfo.DBEngine == "" {
		return irs.RDBMSInfo{}, errors.New("DBEngine is required (mysql or postgresql)")
	}
	validHostFlavors := handler.fetchIbmHostFlavorSet(rdbmsReqInfo.DBEngine)
	if err := validateIBMCreateRequest(rdbmsReqInfo, validHostFlavors); err != nil {
		return irs.RDBMSInfo{}, err
	}

	resourcePlanID, err := handler.resolveRDBMSResourcePlanID(rdbmsReqInfo.DBEngine, rdbmsReqInfo.StorageType)
	if err != nil {
		return irs.RDBMSInfo{}, err
	}
	if err := handler.validateRDBMSStorageSizeRange(rdbmsReqInfo.DBEngine, rdbmsReqInfo.StorageSize); err != nil {
		return irs.RDBMSInfo{}, err
	}
	resourceGroupID, err := handler.getDefaultResourceGroupId()
	if err != nil {
		return irs.RDBMSInfo{}, fmt.Errorf("failed to get IBM default resource group: %w", err)
	}

	// Build parameters
	params := map[string]interface{}{}
	if rdbmsReqInfo.DBEngineVersion != "" {
		params["version"] = rdbmsReqInfo.DBEngineVersion
	}
	// Note: admin_password is NOT passed as a provisioning parameter because IBM Cloud
	// Databases does not reliably apply it during provisioning. The password is set
	// explicitly via UpdateUser after the instance is ready (see setAdminPassword below).
	if rdbmsReqInfo.HighAvailability {
		params["members"] = 3 // IBM HA uses 3 members
	}
	if rdbmsReqInfo.PublicAccess {
		params["service-endpoints"] = "public"
	}
	if rdbmsReqInfo.StorageSize != "" {
		storageSizeGB, err := strconv.ParseInt(rdbmsReqInfo.StorageSize, 10, 64)
		if err != nil {
			return irs.RDBMSInfo{}, fmt.Errorf("IBM StorageSize must be an integer GB value: %w", err)
		}
		memberCount, err := handler.getInitialMemberCount(rdbmsReqInfo.DBEngine, rdbmsReqInfo.DBSpec)
		if err != nil {
			return irs.RDBMSInfo{}, err
		}
		params["members_disk_allocation_mb"] = storageSizeGB * ibmStorageUnitGB * memberCount
	}
	if isIBMHostFlavor(rdbmsReqInfo.DBSpec, validHostFlavors) {
		params["members_host_flavor"] = rdbmsReqInfo.DBSpec
	}

	// Target region
	target := handler.Region.Region

	createOpts := &resourcecontrollerv2.CreateResourceInstanceOptions{
		Name:           &rdbmsReqInfo.IId.NameId,
		Target:         &target,
		ResourceGroup:  &resourceGroupID,
		ResourcePlanID: &resourcePlanID,
		Parameters:     params,
	}
	if rdbmsReqInfo.DeletionProtection {
		createOpts.EntityLock = core.BoolPtr(true)
	}

	// Tags
	tags := make([]string, 0, len(rdbmsReqInfo.TagList))
	if len(rdbmsReqInfo.TagList) > 0 {
		for _, tag := range rdbmsReqInfo.TagList {
			tags = append(tags, tag.Key+":"+tag.Value)
		}
		createOpts.Tags = tags
	}

	// IBM's Global Catalog can be briefly inconsistent right after a plan lookup
	// (the plan shows up when listing, but provisioning against it fails with a
	// "retrieving data from global catalog" error). Retry a few times before
	// giving up, since this is usually a transient catalog propagation delay.
	var result *resourcecontrollerv2.ResourceInstance
	for attempt := 1; attempt <= ibmCatalogRetryCount; attempt++ {
		result, _, err = handler.ResourceController.CreateResourceInstanceWithContext(handler.getContext(), createOpts)
		if err == nil || !isTransientIBMCatalogError(err) {
			break
		}
		cblogger.Warnf("CreateResourceInstance attempt %d/%d hit a transient Global Catalog error, retrying: %v", attempt, ibmCatalogRetryCount, err)
		if attempt < ibmCatalogRetryCount {
			time.Sleep(ibmCatalogRetryInterval)
		}
	}
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// Wait for active state
	if result == nil {
		return irs.RDBMSInfo{}, errors.New("CreateResourceInstance returned empty result")
	}
	resourceInstanceID := ""
	if result.GUID != nil {
		resourceInstanceID = *result.GUID
	}
	if resourceInstanceID == "" {
		return irs.RDBMSInfo{}, errors.New("CreateResourceInstance returned no GUID for Resource Controller polling")
	}
	deploymentID := ""
	if result.CRN != nil {
		deploymentID = *result.CRN
	} else if result.ID != nil {
		deploymentID = *result.ID
	}
	if deploymentID == "" {
		return irs.RDBMSInfo{}, errors.New("CreateResourceInstance returned no CRN for Cloud Databases API calls")
	}
	err = handler.waitForResourceInstanceState(resourceInstanceID, "active", ibmRDBMSTimeoutSec)
	if err != nil {
		return irs.RDBMSInfo{}, handler.rollbackCreatedRDBMS(irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: resourceInstanceID},
			fmt.Errorf("created IBM RDBMS instance but failed to wait for active state: %w", err))
	}
	if err := handler.waitForCloudDBDeploymentReady(deploymentID, ibmRDBMSTimeoutSec); err != nil {
		return irs.RDBMSInfo{}, handler.rollbackCreatedRDBMS(irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: resourceInstanceID},
			fmt.Errorf("created IBM RDBMS instance but Cloud Databases API is not ready: %w", err))
	}
	if rdbmsReqInfo.MasterUserPassword != "" {
		if err := handler.setAdminPassword(deploymentID, rdbmsReqInfo.MasterUserPassword); err != nil {
			return irs.RDBMSInfo{}, handler.rollbackCreatedRDBMS(irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: resourceInstanceID},
				fmt.Errorf("IBM RDBMS instance created but failed to set admin password: %w", err))
		}
	}

	// The CreateResourceInstance result is a snapshot taken at provisioning time
	// (state "provisioning", no endpoint). Read the instance again now that it is
	// ready, so the caller gets its current status and endpoint.
	createdIID := irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: resourceInstanceID}
	createdInfo, getErr := handler.GetRDBMS(createdIID)
	if getErr == nil {
		// GetRDBMS does not report these; keep the requested values.
		if createdInfo.MasterUserName == "" {
			createdInfo.MasterUserName = rdbmsReqInfo.MasterUserName
		}
		createdInfo.HighAvailability = createdInfo.HighAvailability || rdbmsReqInfo.HighAvailability
		return createdInfo, nil
	}
	cblogger.Warnf("[IBM] CreateRDBMS: failed to read created RDBMS %s(%s), returning request-based info: %v",
		createdIID.NameId, createdIID.SystemId, getErr)

	info := handler.convertResourceInstanceToRDBMSInfo(result)
	// The instance reached "active" above; the snapshot still says "provisioning".
	info.Status = irs.RDBMSAvailable
	info.DBEngineVersion = rdbmsReqInfo.DBEngineVersion
	info.StorageSize = rdbmsReqInfo.StorageSize
	info.DBSpec = rdbmsReqInfo.DBSpec
	info.MasterUserName = rdbmsReqInfo.MasterUserName
	info.HighAvailability = rdbmsReqInfo.HighAvailability
	info.PublicAccess = rdbmsReqInfo.PublicAccess
	info.DeletionProtection = rdbmsReqInfo.DeletionProtection
	info.TagList = rdbmsReqInfo.TagList

	return info, nil
}

// rollbackCreatedRDBMS best-effort deletes a partially-created instance when a
// post-create step fails, so the CSP is not left with an orphaned RDBMS.
func (handler *IbmRDBMSHandler) rollbackCreatedRDBMS(rdbmsIID irs.IID, cause error) error {
	cblogger.Errorf("CreateRDBMS failed after instance creation (%s); attempting rollback deletion: %v", rdbmsIID.SystemId, cause)
	if _, delErr := handler.DeleteRDBMS(rdbmsIID); delErr != nil {
		cblogger.Errorf("rollback deletion of RDBMS (%s) failed: %v", rdbmsIID.SystemId, delErr)
		return fmt.Errorf("%w (rollback deletion also failed: %v)", cause, delErr)
	}
	cblogger.Infof("rollback deletion of RDBMS (%s) succeeded", rdbmsIID.SystemId)
	return fmt.Errorf("%w (partially-created RDBMS was rolled back and deleted)", cause)
}

func validateIBMCreateRequest(rdbmsReqInfo irs.RDBMSInfo, validHostFlavors map[string]bool) error {
	// SubnetIIDs and SecurityGroupIIDs are silently ignored: IBM Cloud Databases uses
	// service endpoints, not VPC subnets or security groups, for network access control.
	if rdbmsReqInfo.BackupRetentionDays > 0 {
		return errors.New("IBM Cloud Databases API does not support setting BackupRetentionDays during provisioning")
	}
	if rdbmsReqInfo.BackupTime != "" && !isIBMDefaultValue(rdbmsReqInfo.BackupTime) {
		return errors.New("IBM Cloud Databases API does not support setting BackupTime during provisioning")
	}
	if rdbmsReqInfo.DBSpec != "" && !isIBMDefaultValue(rdbmsReqInfo.DBSpec) && !isIBMHostFlavor(rdbmsReqInfo.DBSpec, validHostFlavors) {
		return fmt.Errorf("IBM DBSpec must be an IBM host_flavor id, got %s", rdbmsReqInfo.DBSpec)
	}
	if rdbmsReqInfo.StorageSize != "" {
		if _, err := strconv.ParseInt(rdbmsReqInfo.StorageSize, 10, 64); err != nil {
			return fmt.Errorf("IBM StorageSize must be an integer GB value: %w", err)
		}
	}
	if rdbmsReqInfo.MasterUserName != "" && rdbmsReqInfo.MasterUserName != ibmDefaultAdminUser {
		return fmt.Errorf("IBM Cloud Databases does not support custom MasterUserName: the admin user is always %q. Set MasterUserName to %q or leave it empty", ibmDefaultAdminUser, ibmDefaultAdminUser)
	}
	if rdbmsReqInfo.MasterUserPassword != "" {
		if err := validateIBMAdminPassword(rdbmsReqInfo.MasterUserPassword); err != nil {
			return fmt.Errorf("IBM Cloud Databases MasterUserPassword validation failed: %w", err)
		}
	}
	return nil
}

// validateIBMAdminPassword validates MasterUserPassword against IBM Cloud Databases
// password requirements for the database (admin) user type, as stated in the
// IBM Cloud Console "Change database admin password" UI:
//   - At least 15 characters long
//   - Must contain at least one number and one letter
//   - Allowed characters: uppercase letters, lowercase letters, numbers, - (hyphen), _ (underscore)
//   - Must not begin with a special character (_ or -)
//
// Max length of 72 is derived from the IBM Terraform Provider (ibm_database resource).
// Reference: https://github.com/IBM-Cloud/terraform-provider-ibm/blob/master/ibm/service/database/resource_ibm_database.go
func validateIBMAdminPassword(password string) error {
	const minLen = 15
	const maxLen = 72

	if len(password) < minLen || len(password) > maxLen {
		return fmt.Errorf("must be between %d and %d characters long (got %d)", minLen, maxLen, len(password))
	}

	allowedChars := regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	if !allowedChars.MatchString(password) {
		return fmt.Errorf("must contain only letters (a-z, A-Z), digits (0-9), underscore (_), or hyphen (-)")
	}

	if password[0] == '_' || password[0] == '-' {
		return fmt.Errorf("must not begin with a special character (_ or -)")
	}

	hasLetter := regexp.MustCompile(`[a-zA-Z]`)
	if !hasLetter.MatchString(password) {
		return fmt.Errorf("must contain at least one letter")
	}

	hasDigit := regexp.MustCompile(`[0-9]`)
	if !hasDigit.MatchString(password) {
		return fmt.Errorf("must contain at least one digit")
	}

	return nil
}

// resolveRDBMSResourcePlanID always resolves to the Gen1 ("standard") IBM
// Cloud Databases plan. IBM's Global Catalog plans for this service
// ("standard" / "standard-gen2") are not a storage type at all - they select
// the Gen1 vs Gen2 platform generation (Gen2 has its own endpoint/compute
// model and is only available in select regions). CB-Spider only provisions
// Gen1, so any other value is rejected rather than silently substituted.
func (handler *IbmRDBMSHandler) resolveRDBMSResourcePlanID(dbEngine string, requestedStorageType string) (string, error) {
	serviceID, err := ibmRDBMSServiceID(dbEngine)
	if err != nil {
		return "", err
	}
	if requestedStorageType != "" && !isIBMDefaultValue(requestedStorageType) {
		return "", fmt.Errorf("StorageType is not supported for IBM: CB-Spider only provisions the Gen1 platform (%q). See SupportsStorageTypeSelection in GetMetaInfo", ibmGen1StorageType)
	}
	return serviceID + "-" + ibmGen1StorageType, nil
}

func (handler *IbmRDBMSHandler) validateRDBMSStorageSizeRange(dbEngine string, storageSize string) error {
	if storageSize == "" {
		return nil
	}
	storageSizeGB, err := strconv.ParseInt(storageSize, 10, 64)
	if err != nil {
		return fmt.Errorf("IBM StorageSize must be an integer GB value: %w", err)
	}
	storageRange, err := handler.fetchRDBMSStorageSizeRange(dbEngine)
	if err != nil {
		return err
	}
	if storageSizeGB < storageRange.Min || storageSizeGB > storageRange.Max {
		return fmt.Errorf("IBM StorageSize %dGB is outside supported range for %s in %s: %dGB-%dGB", storageSizeGB, dbEngine, handler.Region.Region, storageRange.Min, storageRange.Max)
	}
	return nil
}

func (handler *IbmRDBMSHandler) getInitialMemberCount(dbEngine string, hostFlavor string) (int64, error) {
	group, err := handler.getDefaultMemberScalingGroup(dbEngine, hostFlavor)
	if err != nil {
		return 0, err
	}
	if group.Members != nil && group.Members.MinimumCount != nil && *group.Members.MinimumCount > 0 {
		return *group.Members.MinimumCount, nil
	}
	return 1, nil
}

func (handler *IbmRDBMSHandler) getDefaultMemberScalingGroup(dbEngine string, hostFlavor string) (*clouddatabasesv5.Group, error) {
	options := handler.CloudDBService.NewGetDefaultScalingGroupsOptions(dbEngine)
	// GetDefaultScalingGroups' HostFlavor parameter is only meaningful for the literal value
	// "multitenant" (see fetchIbmFlavors' comment) — any other flavor ID is not a supported
	// per-flavor lookup, so it is only set for that one case.
	if hostFlavor == clouddatabasesv5.GetDefaultScalingGroupsOptionsHostFlavorMultitenantConst {
		options.SetHostFlavor(hostFlavor)
	}
	resp, _, err := handler.CloudDBService.GetDefaultScalingGroupsWithContext(handler.getContext(), options)
	if err != nil {
		return nil, fmt.Errorf("GetDefaultScalingGroups failed for %s: %w", dbEngine, err)
	}
	if resp == nil || len(resp.Groups) == 0 {
		return nil, fmt.Errorf("GetDefaultScalingGroups returned no scaling groups for %s", dbEngine)
	}
	for _, group := range resp.Groups {
		if group.ID != nil && *group.ID == clouddatabasesv5.GroupIDMemberConst {
			return &group, nil
		}
	}
	return nil, fmt.Errorf("GetDefaultScalingGroups returned no member scaling group for %s", dbEngine)
}

// setAdminPassword sets the admin (database) user password via the IBM Cloud Databases
// UpdateUser API after the instance is provisioned and ready. IBM does not reliably
// apply admin_password passed as a provisioning parameter; the explicit UpdateUser call
// (matching the IBM Terraform Provider approach) is required to actually set the password.
func (handler *IbmRDBMSHandler) setAdminPassword(deploymentID, password string) error {
	const retryInterval = 15
	const retryTimeout = 180
	var deployment *clouddatabasesv5.GetDeploymentInfoResponse
	var err error
	for elapsed := 0; elapsed < retryTimeout; elapsed += retryInterval {
		deployment, _, err = handler.CloudDBService.GetDeploymentInfoWithContext(
			handler.getContext(),
			handler.CloudDBService.NewGetDeploymentInfoOptions(deploymentID),
		)
		if err == nil && deployment != nil && deployment.Deployment != nil {
			break
		}
		time.Sleep(retryInterval * time.Second)
	}
	if err != nil || deployment == nil || deployment.Deployment == nil {
		return fmt.Errorf("failed to get deployment info for setting admin password: %w", err)
	}

	adminUser := deployment.Deployment.AdminUsernames["database"]
	if adminUser == "" {
		return fmt.Errorf("IBM Cloud Databases deployment has no database admin user in AdminUsernames")
	}

	updateUserOptions := &clouddatabasesv5.UpdateUserOptions{
		ID:       core.StringPtr(deploymentID),
		UserType: core.StringPtr("database"),
		Username: core.StringPtr(adminUser),
		User:     &clouddatabasesv5.UserUpdatePasswordSetting{Password: core.StringPtr(password)},
	}

	resp, _, err := handler.CloudDBService.UpdateUserWithContext(handler.getContext(), updateUserOptions)
	if err != nil {
		return fmt.Errorf("failed to set admin password via UpdateUser: %w", err)
	}
	if resp == nil || resp.Task == nil {
		return nil
	}
	return handler.waitForCloudDBTask(resp.Task, ibmRDBMSTimeoutSec)
}

func (handler *IbmRDBMSHandler) waitForCloudDBDeploymentReady(instanceID string, timeoutSec int) error {
	for elapsed := 0; elapsed < timeoutSec; elapsed += 30 {
		deployment, _, err := handler.CloudDBService.GetDeploymentInfoWithContext(handler.getContext(), handler.CloudDBService.NewGetDeploymentInfoOptions(instanceID))
		if err != nil || deployment == nil || deployment.Deployment == nil {
			time.Sleep(30 * time.Second)
			continue
		}

		groups, _, err := handler.CloudDBService.ListDeploymentScalingGroupsWithContext(handler.getContext(), handler.CloudDBService.NewListDeploymentScalingGroupsOptions(instanceID))
		if err != nil || groups == nil || len(groups.Groups) == 0 {
			time.Sleep(30 * time.Second)
			continue
		}
		return nil
	}
	return fmt.Errorf("timeout waiting for IBM Cloud Databases deployment %s to become ready", instanceID)
}

func (handler *IbmRDBMSHandler) waitForCloudDBTask(task *clouddatabasesv5.Task, timeoutSec int) error {
	if task == nil || task.ID == nil || *task.ID == "" {
		return errors.New("IBM Cloud Databases task response did not include task id")
	}
	for elapsed := 0; elapsed < timeoutSec; elapsed += 30 {
		result, response, err := handler.CloudDBService.GetTaskWithContext(handler.getContext(), handler.CloudDBService.NewGetTaskOptions(*task.ID))
		if err != nil {
			return err
		}
		if response != nil && response.StatusCode == http.StatusSeeOther {
			return nil
		}
		if result == nil || result.Task == nil {
			return nil
		}
		if result.Task.Status != nil {
			switch *result.Task.Status {
			case clouddatabasesv5.TaskStatusCompletedConst:
				return nil
			case clouddatabasesv5.TaskStatusFailedConst, clouddatabasesv5.TaskStatusExpiredConst:
				return fmt.Errorf("task %s ended with status %s", *task.ID, *result.Task.Status)
			}
		}
		time.Sleep(30 * time.Second)
	}
	return fmt.Errorf("timeout waiting for IBM Cloud Databases task %s", *task.ID)
}

func isIBMDefaultValue(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "na", "n/a", "default", "standard":
		return true
	default:
		return false
	}
}

// isIBMHostFlavor checks value against validFlavors — the live catalog from
// fetchIbmHostFlavorSet (falling back to the static ibmRDBMSHostFlavorIDs list on API failure),
// rather than the static list directly, so validation reflects what is actually orderable.
func isIBMHostFlavor(value string, validFlavors map[string]bool) bool {
	return validFlavors[strings.TrimSpace(value)]
}

func (handler *IbmRDBMSHandler) ListRDBMS() ([]*irs.RDBMSInfo, error) {
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, "ListRDBMS", "ListResourceInstances()")
	start := call.Start()

	var rdbmsList []*irs.RDBMSInfo

	// List MySQL instances
	mysqlInstances, err := handler.listResourceInstances(ibmServiceIDMySQL)
	if err != nil {
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	for _, inst := range mysqlInstances {
		if info, keep := handler.listItemRDBMSInfo(&inst); keep {
			rdbmsList = append(rdbmsList, &info)
		}
	}

	// List PostgreSQL instances
	pgInstances, err := handler.listResourceInstances(ibmServiceIDPG)
	if err != nil {
		err = fmt.Errorf("failed to list the PostgreSQL instances: %w", err)
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	for _, inst := range pgInstances {
		if info, keep := handler.listItemRDBMSInfo(&inst); keep {
			rdbmsList = append(rdbmsList, &info)
		}
	}

	hiscallInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Info(call.String(hiscallInfo))

	return rdbmsList, nil
}

// rdbmsLookupErrorKey is the KeyValueList key that ListRDBMS sets on an instance whose details could not be read.
const rdbmsLookupErrorKey = "LookupError"

// listItemRDBMSInfo builds the ListRDBMS item of a listed instance. When the Cloud Databases
// details cannot be read, the instance is left out only if it no longer exists; otherwise it is
// kept with the fields of the list response and the failure in its KeyValueList.
func (handler *IbmRDBMSHandler) listItemRDBMSInfo(inst *resourcecontrollerv2.ResourceInstance) (irs.RDBMSInfo, bool) {
	info := handler.convertResourceInstanceToRDBMSInfo(inst)
	enrichErr := handler.enrichRDBMSInfoFromCloudDB(&info, inst)
	if enrichErr == nil {
		return info, true
	}
	if handler.isRDBMSGone(info.IId.SystemId) {
		cblogger.Infof("ListRDBMS: RDBMS %s is gone, so it is left out: %v", info.IId.NameId, enrichErr)
		return irs.RDBMSInfo{}, false
	}
	cblogger.Error(enrichErr)
	info = handler.convertResourceInstanceToRDBMSInfo(inst)
	info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: rdbmsLookupErrorKey, Value: enrichErr.Error()})
	return info, true
}

// isRDBMSGone reports whether the resource instance no longer exists: HTTP 404/410, or a removed state.
func (handler *IbmRDBMSHandler) isRDBMSGone(instanceID string) bool {
	if instanceID == "" {
		return false
	}
	result, resp, err := handler.ResourceController.GetResourceInstance(&resourcecontrollerv2.GetResourceInstanceOptions{ID: &instanceID})
	if err != nil {
		return resp != nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone)
	}
	return result != nil && result.State != nil && isIBMInstanceRemovedState(*result.State)
}

func (handler *IbmRDBMSHandler) GetRDBMS(rdbmsIID irs.IID) (irs.RDBMSInfo, error) {
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, rdbmsIID.NameId, "GetResourceInstance()")
	start := call.Start()

	getOpts := &resourcecontrollerv2.GetResourceInstanceOptions{
		ID: &rdbmsIID.SystemId,
	}

	result, resp, err := handler.ResourceController.GetResourceInstance(getOpts)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone) {
			err = fmt.Errorf("IBM RDBMS %s(%s) does not exist: %w", rdbmsIID.NameId, rdbmsIID.SystemId, err)
		}
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSInfo{}, err
	}
	calllogger.Info(call.String(hiscallInfo))

	// IBM Resource Controller keeps returning a deleted instance by ID with
	// state "removed" (or "pending_reclamation") long after deletion, while the
	// console no longer shows it. Report it as non-existent so callers do not
	// render a ghost RDBMS built from the stale record and driver defaults.
	if result != nil && result.State != nil && isIBMInstanceRemovedState(*result.State) {
		err := fmt.Errorf("IBM RDBMS %s(%s) does not exist (state: %s)", rdbmsIID.NameId, rdbmsIID.SystemId, *result.State)
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSInfo{}, err
	}

	info := handler.convertResourceInstanceToRDBMSInfo(result)

	// enrichRDBMSInfoFromCloudDB chains several IBM Cloud Databases/Global Tagging
	// API calls (deployment info, scaling groups, tags, connection). A transient
	// network blip in any one of them (observed e.g. as ECONNRESET against the
	// Global Tagging API) would otherwise wipe out an already-successful,
	// available instance's info entirely. Retry a few times before giving up.
	const maxEnrichAttempts = 3
	const enrichRetryInterval = 5 * time.Second
	var enrichErr error
	for attempt := 1; attempt <= maxEnrichAttempts; attempt++ {
		enrichErr = handler.enrichRDBMSInfoFromCloudDB(&info, result)
		if enrichErr == nil {
			break
		}
		if attempt < maxEnrichAttempts {
			cblogger.Warnf("[IBM] GetRDBMS: enrichment attempt %d/%d failed for %s, retrying in %s: %v",
				attempt, maxEnrichAttempts, info.IId.NameId, enrichRetryInterval, enrichErr)
			time.Sleep(enrichRetryInterval)
		}
	}
	if enrichErr != nil {
		return irs.RDBMSInfo{}, enrichErr
	}
	return info, nil
}

func (handler *IbmRDBMSHandler) DeleteRDBMS(rdbmsIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, rdbmsIID.NameId, "DeleteResourceInstance()")
	start := call.Start()

	deleteOpts := &resourcecontrollerv2.DeleteResourceInstanceOptions{
		ID: &rdbmsIID.SystemId,
	}

	resp, err := handler.ResourceController.DeleteResourceInstance(deleteOpts)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		// IBM Resource Controller returns 410 Gone when the instance is already
		// removed or pending reclamation (e.g., a previous delete succeeded on the
		// CSP side but the caller timed out and retried, or it was deleted via the
		// console). The desired end state is reached, so treat it as success.
		if resp != nil && resp.StatusCode == http.StatusGone {
			cblogger.Warnf("[IBM] DeleteRDBMS: instance %s(%s) is already removed (410 Gone); treating as deleted",
				rdbmsIID.NameId, rdbmsIID.SystemId)
			calllogger.Info(call.String(hiscallInfo))
			return true, nil
		}
		// A delete on an instance that is already pending reclamation (e.g., the previous
		// delete timed out while waiting, then the CSP finished it) is rejected with a non-410
		// error. Check the current state: if it is already removed, the deletion is done.
		if handler.isResourceInstanceRemoved(rdbmsIID.SystemId) {
			cblogger.Warnf("[IBM] DeleteRDBMS: instance %s(%s) is already removed or pending reclamation; treating as deleted (delete error: %v)",
				rdbmsIID.NameId, rdbmsIID.SystemId, err)
			calllogger.Info(call.String(hiscallInfo))
			return true, nil
		}
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}

	// The Resource Controller deletes asynchronously. Wait until the instance is removed,
	// so the caller does not drop the metadata (and the user does not delete the VPC/subnet
	// it uses) while the instance still exists. On a timeout an error is returned, so the
	// metadata is kept and the deletion can be checked later.
	if err := handler.waitForResourceInstanceRemoved(rdbmsIID.SystemId, 30*time.Minute); err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}
	calllogger.Info(call.String(hiscallInfo))

	return true, nil
}

// isResourceInstanceRemoved reports whether the resource instance is gone (404/410) or in a
// removed state ("removed" / "pending_reclamation").
func (handler *IbmRDBMSHandler) isResourceInstanceRemoved(instanceId string) bool {
	result, resp, err := handler.ResourceController.GetResourceInstance(&resourcecontrollerv2.GetResourceInstanceOptions{ID: &instanceId})
	if err != nil {
		return resp != nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone)
	}
	return result != nil && result.State != nil && isIBMInstanceRemovedState(*result.State)
}

// waitForResourceInstanceRemoved polls until the resource instance is gone (404/410) or in a
// removed state ("removed" / "pending_reclamation"). The terminal "failed" state stops the wait at
// once with an error; other lookup errors are tolerated up to 3 in a row (see waitUntil).
func (handler *IbmRDBMSHandler) waitForResourceInstanceRemoved(instanceId string, timeout time.Duration) error {
	err := waitUntil(timeout, 15*time.Second, func() (bool, error) {
		result, resp, err := handler.ResourceController.GetResourceInstance(&resourcecontrollerv2.GetResourceInstanceOptions{ID: &instanceId})
		if err != nil {
			if resp != nil && (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone) {
				return true, nil
			}
			cblogger.Warnf("[IBM] GetResourceInstance(%s) failed while waiting for deletion: %v; retrying", instanceId, err)
			return false, err
		}
		if result == nil || result.State == nil {
			return false, nil
		}
		if isIBMInstanceRemovedState(*result.State) {
			return true, nil
		}
		if isIbmFailedStatus(*result.State) {
			return false, abortWait(fmt.Errorf("RDBMS instance '%s' is in the '%s' state", instanceId, *result.State))
		}
		cblogger.Infof("[IBM] RDBMS %s state while waiting for deletion: %s", instanceId, *result.State)
		return false, nil
	})
	if err != nil {
		if errors.Is(err, errIbmWaitTimeout) {
			return fmt.Errorf("timed out after %v waiting for RDBMS instance '%s' to be removed: %w", timeout, instanceId, err)
		}
		return fmt.Errorf("failed to wait for RDBMS instance '%s' to be removed: %w", instanceId, err)
	}
	return nil
}

// ===== Helper Functions =====

func (handler *IbmRDBMSHandler) listResourceInstancesByType(serviceID string) ([]*irs.IID, error) {
	instances, err := handler.listResourceInstances(serviceID)
	if err != nil {
		return nil, err
	}

	var iidList []*irs.IID
	for _, inst := range instances {
		name := ""
		sysId := ""
		if inst.Name != nil {
			name = *inst.Name
		}
		if inst.GUID != nil {
			sysId = *inst.GUID
		}
		iidList = append(iidList, &irs.IID{NameId: name, SystemId: sysId})
	}
	return iidList, nil
}

func (handler *IbmRDBMSHandler) listResourceInstances(serviceID string) ([]resourcecontrollerv2.ResourceInstance, error) {
	var allInstances []resourcecontrollerv2.ResourceInstance

	listOpts := &resourcecontrollerv2.ListResourceInstancesOptions{
		ResourceID: &serviceID,
	}

	for {
		result, _, err := handler.ResourceController.ListResourceInstances(listOpts)
		if err != nil {
			return nil, err
		}
		if result == nil {
			break
		}

		for _, inst := range result.Resources {
			if inst.State != nil && isIBMInstanceRemovedState(*inst.State) {
				continue
			}
			// The Resource Controller lists the instances of every region: keep the connection's region
			if inst.RegionID != nil && handler.Region.Region != "" && *inst.RegionID != handler.Region.Region {
				continue
			}
			allInstances = append(allInstances, inst)
		}

		if result.NextURL == nil || *result.NextURL == "" {
			break
		}
		next, err := core.GetQueryParam(result.NextURL, "start")
		if err != nil || next == nil || *next == "" {
			break
		}
		listOpts.Start = next
	}

	return allInstances, nil
}

func (handler *IbmRDBMSHandler) convertResourceInstanceToRDBMSInfo(inst *resourcecontrollerv2.ResourceInstance) irs.RDBMSInfo {
	rdbmsInfo := irs.RDBMSInfo{}

	if inst.Name != nil {
		rdbmsInfo.IId.NameId = *inst.Name
	}
	if inst.GUID != nil {
		rdbmsInfo.IId.SystemId = *inst.GUID
	}

	// Determine engine from resource plan ID. The plan ID's suffix
	// ("standard"/"standard-gen2") is IBM's Gen1/Gen2 *platform generation*,
	// not a storage type - IBM Cloud Databases has no storage type/media
	// selection at all, so StorageType is always reported as "NA" (see
	// convertResourceInstanceToRDBMSInfo below), matching Azure/NCP's
	// convention for CSPs with SupportsStorageTypeSelection=false.
	if inst.ResourcePlanID != nil {
		resourcePlanID := *inst.ResourcePlanID
		switch {
		case strings.HasPrefix(resourcePlanID, ibmServiceIDMySQL+"-"):
			rdbmsInfo.DBEngine = "mysql"
		case strings.HasPrefix(resourcePlanID, ibmServiceIDPG+"-"):
			rdbmsInfo.DBEngine = "postgresql"
		}
	}

	// State
	if inst.State != nil {
		rdbmsInfo.Status = convertIBMStateToRDBMSStatus(*inst.State)
	}

	// Created time
	if inst.CreatedAt != nil {
		rdbmsInfo.CreatedTime = time.Time(*inst.CreatedAt)
	}

	// Parameters (version, etc.)
	if inst.Parameters != nil {
		if ver, ok := inst.Parameters["version"]; ok {
			if verStr, ok := ver.(string); ok {
				rdbmsInfo.DBEngineVersion = verStr
			}
		}
	}

	// IBM Cloud Databases are always encrypted at rest
	rdbmsInfo.Encryption = true
	rdbmsInfo.StorageSize = "NA"
	rdbmsInfo.StorageType = "NA"
	rdbmsInfo.DBSpec = "NA"
	rdbmsInfo.DBInstanceType = "NA"    // IBM Cloud Databases does not provide instance type information
	rdbmsInfo.BackupTime = "AUTO"      // IBM manages backup schedule automatically
	rdbmsInfo.BackupRetentionDays = 30 // IBM Cloud Databases automatic backups are kept for 30 days (not configurable)
	rdbmsInfo.Endpoint = "NA"
	rdbmsInfo.VpcIID = irs.IID{SystemId: "NA"}
	if inst.Locked != nil {
		rdbmsInfo.DeletionProtection = *inst.Locked
	}
	rdbmsInfo.PublicAccess = false

	// KeyValueList
	rdbmsInfo.KeyValueList = irs.StructToKeyValueList(inst)

	return rdbmsInfo
}

func (handler *IbmRDBMSHandler) enrichRDBMSInfoFromCloudDB(info *irs.RDBMSInfo, inst *resourcecontrollerv2.ResourceInstance) error {
	if info == nil || inst == nil || info.Status != irs.RDBMSAvailable {
		return nil
	}

	deploymentID := ibmDeploymentIDFromResourceInstance(inst)
	if deploymentID == "" {
		return errors.New("IBM Resource Controller instance did not include CRN for Cloud Databases API calls")
	}

	deployment, _, err := handler.CloudDBService.GetDeploymentInfoWithContext(handler.getContext(), handler.CloudDBService.NewGetDeploymentInfoOptions(deploymentID))
	if err != nil {
		return fmt.Errorf("failed to get IBM Cloud Databases deployment info for %s: %w", info.IId.NameId, err)
	}
	if deployment != nil && deployment.Deployment != nil {
		if deployment.Deployment.Version != nil {
			info.DBEngineVersion = *deployment.Deployment.Version
		}
		if deployment.Deployment.EnablePublicEndpoints != nil {
			info.PublicAccess = *deployment.Deployment.EnablePublicEndpoints
		}
	}
	tagList, err := handler.getTaggedRDBMSInfo(deploymentID)
	if err != nil {
		return err
	}
	info.TagList = tagList

	groups, _, err := handler.CloudDBService.ListDeploymentScalingGroupsWithContext(handler.getContext(), handler.CloudDBService.NewListDeploymentScalingGroupsOptions(deploymentID))
	if err != nil {
		return fmt.Errorf("failed to get IBM Cloud Databases scaling groups for %s: %w", info.IId.NameId, err)
	}
	if groups != nil {
		for _, group := range groups.Groups {
			if group.ID == nil || *group.ID != clouddatabasesv5.GroupIDMemberConst {
				continue
			}
			memberCount := int64(1)
			if group.Members != nil && group.Members.AllocationCount != nil && *group.Members.AllocationCount > 0 {
				memberCount = *group.Members.AllocationCount
			}
			if group.Disk != nil && group.Disk.AllocationMb != nil {
				info.StorageSize = strconv.FormatInt((*group.Disk.AllocationMb/memberCount)/ibmStorageUnitGB, 10)
			}
			if group.HostFlavor != nil && group.HostFlavor.ID != nil && *group.HostFlavor.ID != "" {
				info.DBSpec = *group.HostFlavor.ID
			}
			break
		}
	}

	endpointType := clouddatabasesv5.GetConnectionOptionsEndpointTypePrivateConst
	if info.PublicAccess {
		endpointType = clouddatabasesv5.GetConnectionOptionsEndpointTypePublicConst
	}
	// IBM Cloud Databases does not support a custom master user; the database admin
	// user is always "admin" (enforced in CreateRDBMS), so look up the connection
	// for that fixed user directly.
	connection, _, err := handler.CloudDBService.GetConnectionWithContext(handler.getContext(), handler.CloudDBService.NewGetConnectionOptions(deploymentID, "database", ibmDefaultAdminUser, endpointType))
	if err != nil {
		return fmt.Errorf("failed to get IBM Cloud Databases %s connection for %s: %w", endpointType, info.IId.NameId, err)
	}
	if err := applyIBMConnectionInfo(info, connection); err != nil {
		return err
	}

	return nil
}

func ibmDeploymentIDFromResourceInstance(inst *resourcecontrollerv2.ResourceInstance) string {
	if inst == nil {
		return ""
	}
	if inst.CRN != nil && *inst.CRN != "" {
		return *inst.CRN
	}
	if inst.ID != nil && *inst.ID != "" {
		return *inst.ID
	}
	return ""
}

func (handler *IbmRDBMSHandler) getTaggedRDBMSInfo(deploymentID string) ([]irs.KeyValue, error) {
	if handler.TaggingService == nil || deploymentID == "" {
		return nil, errors.New("IBM Global Tagging service is not configured for RDBMS tag lookup")
	}
	tags, _, err := handler.TaggingService.ListTagsWithContext(handler.getContext(), &globaltaggingv1.ListTagsOptions{
		TagType:    core.StringPtr(globaltaggingv1.ListTagsOptionsTagTypeUserConst),
		Providers:  []string{globaltaggingv1.ListTagsOptionsProvidersGhostConst},
		AttachedTo: core.StringPtr(deploymentID),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list IBM RDBMS resource tags: %w", err)
	}
	if tags == nil {
		return nil, nil
	}

	var tagList []irs.KeyValue
	for _, tag := range tags.Items {
		if tag.Name == nil {
			continue
		}
		tagKey, tagValue, _ := strings.Cut(*tag.Name, ":")
		if tagKey != "" {
			tagList = append(tagList, irs.KeyValue{Key: tagKey, Value: tagValue})
		}
	}
	return tagList, nil
}

func applyIBMConnectionInfo(info *irs.RDBMSInfo, response *clouddatabasesv5.GetConnectionResponse) error {
	if info == nil || response == nil || response.Connection == nil {
		return errors.New("IBM Cloud Databases connection response did not include connection information")
	}
	connection, ok := response.Connection.(*clouddatabasesv5.Connection)
	if !ok || connection == nil {
		return errors.New("IBM Cloud Databases connection response had unexpected connection type")
	}

	switch info.DBEngine {
	case "mysql":
		if connection.Mysql == nil {
			return errors.New("IBM Cloud Databases MySQL connection response did not include mysql endpoint")
		}
		if err := applyIBMConnectionHosts(info, connection.Mysql.Hosts); err != nil {
			return err
		}
	case "postgresql":
		if connection.Postgres == nil {
			return errors.New("IBM Cloud Databases PostgreSQL connection response did not include postgres endpoint")
		}
		if err := applyIBMConnectionHosts(info, connection.Postgres.Hosts); err != nil {
			return err
		}
	default:
		return fmt.Errorf("IBM Cloud Databases connection response is not supported for DBEngine %s", info.DBEngine)
	}

	return nil
}

func applyIBMConnectionHosts(info *irs.RDBMSInfo, hosts []clouddatabasesv5.ConnectionHost) error {
	if len(hosts) == 0 || hosts[0].Hostname == nil || *hosts[0].Hostname == "" {
		return errors.New("IBM Cloud Databases connection response did not include endpoint hostname")
	}
	if hosts[0].Port == nil || *hosts[0].Port <= 0 {
		return errors.New("IBM Cloud Databases connection response did not include endpoint port")
	}
	info.Endpoint = fmt.Sprintf("%s:%d", *hosts[0].Hostname, *hosts[0].Port)
	return nil
}

// isIBMInstanceRemovedState reports whether a Resource Controller instance state
// means the instance has been deleted (removed, or awaiting reclamation).
func isIBMInstanceRemovedState(state string) bool {
	switch strings.ToLower(state) {
	case "removed", "pending_reclamation":
		return true
	}
	return false
}

func convertIBMStateToRDBMSStatus(state string) irs.RDBMSStatus {
	switch state {
	case "active":
		return irs.RDBMSAvailable
	case "pre_provisioning", "provisioning":
		return irs.RDBMSCreating
	case "inactive":
		return irs.RDBMSStopped
	case "pending_removal":
		// Deletion is in progress; the instance still exists until it becomes
		// "pending_reclamation" or "removed".
		return irs.RDBMSDeleting
	case "removed", "pending_reclamation":
		// Instance has been deleted (or is awaiting reclamation); it is not a
		// stopped instance that can be resumed.
		return irs.RDBMSDeleting
	case "failed":
		return irs.RDBMSError
	default:
		return irs.RDBMSError
	}
}

func (handler *IbmRDBMSHandler) waitForResourceInstanceState(instanceId string, targetState string, timeoutSec int) error {
	for elapsed := 0; elapsed < timeoutSec; elapsed += 30 {
		getOpts := &resourcecontrollerv2.GetResourceInstanceOptions{
			ID: &instanceId,
		}

		result, _, err := handler.ResourceController.GetResourceInstance(getOpts)
		if err != nil {
			return err
		}

		if result != nil && result.State != nil && *result.State == targetState {
			return nil
		}

		time.Sleep(30 * time.Second)
	}
	return fmt.Errorf("timeout waiting for instance %s to reach state %s", instanceId, targetState)
}

func (handler *IbmRDBMSHandler) getDefaultResourceGroupId() (string, error) {
	if defaultResourceGroupId != "" {
		return defaultResourceGroupId, nil
	}

	resourceManagerService, err := resourcemanagerv2.NewResourceManagerV2UsingExternalConfig(&resourcemanagerv2.ResourceManagerV2Options{
		Authenticator: &core.IamAuthenticator{ApiKey: handler.CredentialInfo.ApiKey},
	})
	if err != nil {
		return "", err
	}
	SetIbmHTTPTimeout(resourceManagerService.Service)

	resourceGroups, _, err := resourceManagerService.ListResourceGroupsWithContext(handler.getContext(), &resourcemanagerv2.ListResourceGroupsOptions{Default: core.BoolPtr(true)})
	if err != nil {
		return "", err
	}
	for _, resourceGroup := range resourceGroups.Resources {
		if resourceGroup.Name != nil && resourceGroup.ID != nil && strings.EqualFold(*resourceGroup.Name, DefaultResourceGroup) {
			defaultResourceGroupId = *resourceGroup.ID
			return defaultResourceGroupId, nil
		}
	}

	return "", errors.New("failed to get default resource group")
}

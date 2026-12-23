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
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/limits"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/quotasets"
	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumetypes"
	computeflavors "github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/db/v1/databases"
	"github.com/gophercloud/gophercloud/v2/openstack/db/v1/datastores"
	dbflavors "github.com/gophercloud/gophercloud/v2/openstack/db/v1/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/db/v1/instances"
	"github.com/gophercloud/gophercloud/v2/openstack/db/v1/users"
	"github.com/gophercloud/gophercloud/v2/pagination"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type OpenStackRDBMSHandler struct {
	CredentialInfo idrv.CredentialInfo
	Region         idrv.RegionInfo
	DBClient       *gophercloud.ServiceClient
	VolumeClient   *gophercloud.ServiceClient // for Cinder volume type and quota metadata
	ComputeClient  *gophercloud.ServiceClient // for flavor name→UUID resolution
	NetworkClient  *gophercloud.ServiceClient // for floating IP management
}

// GetMetaInfo returns metadata about OpenStack Trove capabilities.
func (handler *OpenStackRDBMSHandler) GetMetaInfo(dbEngine string) (irs.RDBMSMetaInfo, error) {
	cblogger.Debug("OpenStack Trove GetMetaInfo() called")

	hiscallInfo := GetCallLogScheme(handler.CredentialInfo.IdentityEndpoint, call.RDBMS, "GetMetaInfo", "GetMetaInfo()")
	start := call.Start()
	requestedEngine, err := irs.NormalizeRDBMSEngine(dbEngine)
	if err != nil {
		return irs.RDBMSMetaInfo{}, err
	}

	supportedEngines, err := handler.fetchSupportedEngines()
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSMetaInfo{}, err
	}

	storageTypeOptions, err := handler.fetchStorageTypeOptions(supportedEngines)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSMetaInfo{}, err
	}

	storageSizeRange, err := handler.fetchStorageSizeRange()
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSMetaInfo{}, err
	}

	instanceSpecOptions, err := handler.fetchInstanceSpecOptions(supportedEngines)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSMetaInfo{}, err
	}

	metaInfo, err := irs.BuildRDBMSMetaInfo(requestedEngine, supportedEngines, instanceSpecOptions, storageTypeOptions, storageSizeRange, false, true, true, false, false, "NA", false, false, true, true, false)
	if err != nil {
		return irs.RDBMSMetaInfo{}, err
	}

	if len(instanceSpecOptions[requestedEngine]) == 0 {
		metaInfo.MarkStatic("DBSpecOptions", "Trove returned no flavors for this deployment; showing an empty list rather than live data.")
	}

	// Min is never derived from a live value; Trove/Cinder don't expose a minimum disk size.
	// No unit conversion is applied here: this range is not a Trove/RDBMS spec limit at all,
	// it is the OpenStack project's (tenant's) Cinder block-storage quota, and Cinder's
	// "gigabytes" quota has no documented/objective binary-vs-decimal basis to convert from.
	metaInfo.MarkStatic("StorageSizeRangeGB", "Minimum storage size is a fixed constant; not derived from a live Cinder value. This range reflects the project's Cinder volume quota, not a per-flavor RDBMS storage limit; its native unit (decimal vs binary GB) is not documented by Cinder, so no conversion is applied.")
	metaInfo.MarkStatic("StorageSizeRangeGB.Min", "OpenStack Cinder does not expose a minimum volume size; fixed at 1GB.")
	if storageSizeRange.Max <= 0 {
		metaInfo.MarkStatic("StorageSizeRangeGB.Max", "No Cinder volume quota is configured for this project (unlimited); -1 is a sentinel, not a real upper bound.")
	}

	LoggingInfo(hiscallInfo, start)
	return metaInfo, nil
}

func (handler *OpenStackRDBMSHandler) fetchSupportedEngines() (map[string][]string, error) {
	if handler.DBClient == nil {
		return nil, errors.New("OpenStack Trove DB client is not initialized")
	}

	allPages, err := datastores.List(handler.DBClient).AllPages(context.TODO())
	if err != nil {
		return nil, fmt.Errorf("failed to list Trove datastores: %w", err)
	}

	dsList, err := datastores.ExtractDatastores(allPages)
	if err != nil {
		return nil, fmt.Errorf("failed to extract Trove datastores: %w", err)
	}

	supportedEngines := make(map[string][]string)
	for _, ds := range dsList {
		dsName := strings.ToLower(ds.Name)
		if dsName != "mysql" && dsName != "mariadb" && dsName != "postgresql" {
			continue
		}

		versions, err := handler.listActiveVersionNames(ds)
		if err != nil {
			return nil, err
		}
		if len(versions) == 0 {
			return nil, fmt.Errorf("Trove datastore %s returned no versions", dsName)
		}
		sort.Strings(versions)
		supportedEngines[dsName] = versions
	}

	if len(supportedEngines) == 0 {
		return nil, errors.New("Trove returned no supported RDBMS datastores")
	}

	return supportedEngines, nil
}

// listActiveVersionNames returns the names of the datastore's versions that can be used to create an instance.
// The datastore list also includes inactive versions (e.g. old versions kept after an upgrade), and
// creating with one fails with "Datastore version '<name>' is not active.". The gophercloud Version type
// has no active field, so the raw "active" value of each version is read from the versions API.
// A version without an "active" value is kept.
func (handler *OpenStackRDBMSHandler) listActiveVersionNames(ds datastores.Datastore) ([]string, error) {
	allPages, err := datastores.ListVersions(handler.DBClient, ds.ID).AllPages(context.TODO())
	if err != nil {
		return nil, fmt.Errorf("failed to list versions of Trove datastore %s: %w", ds.Name, err)
	}

	var raw struct {
		Versions []struct {
			Name   string          `json:"name"`
			Active json.RawMessage `json:"active"`
		} `json:"versions"`
	}
	if err := allPages.(datastores.VersionPage).ExtractInto(&raw); err != nil {
		return nil, fmt.Errorf("failed to extract versions of Trove datastore %s: %w", ds.Name, err)
	}

	versions := make([]string, 0, len(raw.Versions))
	for _, v := range raw.Versions {
		if v.Name == "" {
			continue
		}
		if !isTroveVersionActive(v.Active) {
			cblogger.Infof("Trove datastore %s version %s is not active; excluded from SupportedVersions", ds.Name, v.Name)
			continue
		}
		versions = append(versions, v.Name)
	}
	return versions, nil
}

// isTroveVersionActive interprets Trove's "active" value (true/false, 1/0 or their string forms).
// A missing value is treated as active.
func isTroveVersionActive(active json.RawMessage) bool {
	switch strings.Trim(strings.ToLower(strings.TrimSpace(string(active))), `"`) {
	case "false", "0":
		return false
	default:
		return true
	}
}

func (handler *OpenStackRDBMSHandler) fetchStorageTypeOptions(supportedEngines map[string][]string) (map[string][]string, error) {
	if handler.VolumeClient == nil {
		return nil, errors.New("OpenStack Cinder volume client is not initialized")
	}

	allPages, err := volumetypes.List(handler.VolumeClient, volumetypes.ListOpts{}).AllPages(context.TODO())
	if err != nil {
		return nil, fmt.Errorf("failed to list Cinder volume types: %w", err)
	}

	volumeTypeList, err := volumetypes.ExtractVolumeTypes(allPages)
	if err != nil {
		return nil, fmt.Errorf("failed to extract Cinder volume types: %w", err)
	}

	storageTypes := make([]string, 0, len(volumeTypeList))
	for _, volumeType := range volumeTypeList {
		if volumeType.Name != "" {
			storageTypes = append(storageTypes, volumeType.Name)
		}
	}
	if len(storageTypes) == 0 {
		return nil, errors.New("Cinder returned no volume types")
	}
	sort.Strings(storageTypes)

	storageTypeOptions := make(map[string][]string, len(supportedEngines))
	for engine := range supportedEngines {
		engineStorageTypes := make([]string, len(storageTypes))
		copy(engineStorageTypes, storageTypes)
		storageTypeOptions[engine] = engineStorageTypes
	}

	return storageTypeOptions, nil
}

func (handler *OpenStackRDBMSHandler) fetchStorageSizeRange() (irs.StorageSizeRange, error) {
	if handler.VolumeClient == nil {
		return irs.StorageSizeRange{}, errors.New("OpenStack Cinder volume client is not initialized")
	}
	if handler.CredentialInfo.ProjectID == "" {
		return irs.StorageSizeRange{}, errors.New("OpenStack project ID is required to query Cinder quota")
	}

	quotaSet, err := quotasets.Get(context.TODO(), handler.VolumeClient, handler.CredentialInfo.ProjectID).Extract()
	if err != nil {
		return irs.StorageSizeRange{}, fmt.Errorf("failed to get Cinder quota set: %w", err)
	}

	cinderLimits, err := limits.Get(context.TODO(), handler.VolumeClient).Extract()
	if err != nil {
		return irs.StorageSizeRange{}, fmt.Errorf("failed to get Cinder limits: %w", err)
	}

	maxSize := quotaSet.PerVolumeGigabytes
	if maxSize <= 0 {
		maxSize = quotaSet.Gigabytes
	}
	if cinderLimits.Absolute.MaxTotalVolumeGigabytes > 0 && (maxSize <= 0 || cinderLimits.Absolute.MaxTotalVolumeGigabytes < maxSize) {
		maxSize = cinderLimits.Absolute.MaxTotalVolumeGigabytes
	}
	if quotaSet.PerVolumeGigabytes == -1 && quotaSet.Gigabytes == -1 && cinderLimits.Absolute.MaxTotalVolumeGigabytes == -1 {
		return irs.StorageSizeRange{Min: 1, Max: -1}, nil
	}
	if maxSize <= 0 {
		return irs.StorageSizeRange{}, fmt.Errorf("Cinder returned invalid storage size limit: perVolume=%d, gigabytes=%d, maxTotal=%d", quotaSet.PerVolumeGigabytes, quotaSet.Gigabytes, cinderLimits.Absolute.MaxTotalVolumeGigabytes)
	}

	return irs.StorageSizeRange{Min: 1, Max: int64(maxSize)}, nil
}

// fetchInstanceSpecOptions queries Trove flavors API to retrieve available instance specifications.
func (handler *OpenStackRDBMSHandler) fetchInstanceSpecOptions(supportedEngines map[string][]string) (map[string][]string, error) {
	if handler.DBClient == nil {
		return nil, errors.New("OpenStack Trove DB client is not initialized")
	}

	allPages, err := dbflavors.List(handler.DBClient).AllPages(context.TODO())
	if err != nil {
		return nil, fmt.Errorf("failed to list Trove flavors: %w", err)
	}

	flavorList, err := dbflavors.ExtractFlavors(allPages)
	if err != nil {
		return nil, fmt.Errorf("failed to extract Trove flavors: %w", err)
	}

	if len(flavorList) == 0 {
		cblogger.Warn("Trove returned no flavors, using empty list")
		instanceSpecOptions := make(map[string][]string, len(supportedEngines))
		for engine := range supportedEngines {
			instanceSpecOptions[engine] = []string{}
		}
		return instanceSpecOptions, nil
	}

	// Extract flavor names or IDs
	flavorNames := make([]string, 0, len(flavorList))
	for _, flavor := range flavorList {
		if flavor.Name != "" {
			flavorNames = append(flavorNames, flavor.Name)
		} else if flavor.StrID != "" {
			flavorNames = append(flavorNames, flavor.StrID)
		}
	}
	sort.Strings(flavorNames)

	// All engines share the same flavor list in Trove
	instanceSpecOptions := make(map[string][]string, len(supportedEngines))
	for engine := range supportedEngines {
		engineFlavors := make([]string, len(flavorNames))
		copy(engineFlavors, flavorNames)
		instanceSpecOptions[engine] = engineFlavors
	}

	return instanceSpecOptions, nil
}

// ListIID returns a list of RDBMS instance IIDs.
func (handler *OpenStackRDBMSHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(handler.CredentialInfo.IdentityEndpoint, call.RDBMS, "ListIID", "instances.List()")
	start := call.Start()

	var iidList []*irs.IID

	err := instances.List(handler.DBClient).EachPage(context.TODO(), func(_ context.Context, page pagination.Page) (bool, error) {
		instanceList, err := instances.ExtractInstances(page)
		if err != nil {
			return false, err
		}
		for _, inst := range instanceList {
			iid := &irs.IID{
				NameId:   inst.Name,
				SystemId: inst.ID,
			}
			iidList = append(iidList, iid)
		}
		return true, nil
	})

	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, fmt.Errorf("failed to list RDBMS IIDs: %w", err)
	}

	LoggingInfo(hiscallInfo, start)
	return iidList, nil
}

// troveCreateOpts extends instances.CreateOpts with Trove access settings
// (is_public, allowed_cidrs) which are not yet supported by gophercloud.
type troveCreateOpts struct {
	instances.CreateOpts
	IsPublic     bool
	AllowedCIDRs []string
}

func (opts troveCreateOpts) ToInstanceCreateMap() (map[string]any, error) {
	m, err := opts.CreateOpts.ToInstanceCreateMap()
	if err != nil {
		return nil, err
	}
	if opts.IsPublic {
		access := map[string]any{"is_public": true}
		if len(opts.AllowedCIDRs) > 0 {
			access["allowed_cidrs"] = opts.AllowedCIDRs
		}
		m["instance"].(map[string]any)["access"] = access
	}
	return m, nil
}

// CreateRDBMS creates a new Trove database instance.
// DBSpec accepts either a Nova flavor UUID or a flavor name (e.g.
// "m1.small"). In DevStack, Trove uses the same Nova flavor catalog so the
// names and UUIDs are identical to the VM spec list.
// After the instance reaches ACTIVE status, EnableRootUser is called and, when
// MasterUserName/MasterUserPassword are provided for a non-root user, that user
// is created via the Trove users API.
func (handler *OpenStackRDBMSHandler) CreateRDBMS(rdbmsReqInfo irs.RDBMSInfo) (irs.RDBMSInfo, error) {
	hiscallInfo := GetCallLogScheme(handler.CredentialInfo.IdentityEndpoint, call.RDBMS, rdbmsReqInfo.IId.NameId, "instances.Create()")
	start := call.Start()

	// Validate required fields
	if rdbmsReqInfo.IId.NameId == "" {
		return irs.RDBMSInfo{}, errors.New("RDBMS instance name is required")
	}
	if rdbmsReqInfo.DBEngine == "" {
		return irs.RDBMSInfo{}, errors.New("DBEngine is required")
	}
	if rdbmsReqInfo.DBEngineVersion == "" {
		return irs.RDBMSInfo{}, errors.New("DBEngineVersion is required")
	}
	if rdbmsReqInfo.DBSpec == "" {
		return irs.RDBMSInfo{}, errors.New("DBSpec (flavor name or UUID) is required")
	}
	if rdbmsReqInfo.StorageSize == "" {
		return irs.RDBMSInfo{}, errors.New("StorageSize is required")
	}

	storageSize, err := strconv.Atoi(rdbmsReqInfo.StorageSize)
	if err != nil {
		return irs.RDBMSInfo{}, fmt.Errorf("invalid StorageSize '%s': %w", rdbmsReqInfo.StorageSize, err)
	}

	// Resolve flavor name → UUID (Trove shares Nova flavors in DevStack)
	flavorRef, err := handler.resolveFlavorRef(rdbmsReqInfo.DBSpec)
	if err != nil {
		return irs.RDBMSInfo{}, err
	}

	// Map engine name to Trove datastore type
	engineType := strings.ToLower(rdbmsReqInfo.DBEngine)

	createOpts := troveCreateOpts{
		CreateOpts: instances.CreateOpts{
			Name:      rdbmsReqInfo.IId.NameId,
			FlavorRef: flavorRef,
			Size:      storageSize,
			Datastore: &instances.DatastoreOpts{
				Type:    engineType,
				Version: rdbmsReqInfo.DBEngineVersion,
			},
		},
		IsPublic: rdbmsReqInfo.PublicAccess,
	}

	if rdbmsReqInfo.StorageType != "" {
		createOpts.VolumeType = rdbmsReqInfo.StorageType
	}

	// Network validation: Trove needs a neutron *network* UUID (= VPC SystemId), not subnet IDs.
	if rdbmsReqInfo.VpcIID.SystemId == "" {
		return irs.RDBMSInfo{}, errors.New("VPC (VpcIID.SystemId) is required for OpenStack Trove")
	}
	createOpts.Networks = []instances.NetworkOpts{
		{UUID: rdbmsReqInfo.VpcIID.SystemId},
	}

	// Set availability zone if provided in Region
	if handler.Region.Zone != "" {
		createOpts.AvailabilityZone = handler.Region.Zone
	}

	result := instances.Create(context.TODO(), handler.DBClient, createOpts)
	createdInstance, err := result.Extract()
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSInfo{}, fmt.Errorf("failed to create RDBMS instance: %w", err)
	}

	instanceID := createdInstance.ID
	cblogger.Infof("Trove instance %s created – waiting for ACTIVE status…", instanceID)

	// Wait up to 10 minutes for the instance to become ACTIVE
	if waitErr := handler.waitForTroveActive(instanceID, 600); waitErr != nil {
		cblogger.Error(waitErr)
		LoggingError(hiscallInfo, waitErr)
		return irs.RDBMSInfo{}, handler.rollbackCreatedRDBMS(irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: instanceID},
			fmt.Errorf("RDBMS instance %s did not reach ACTIVE: %w", instanceID, waitErr))
	}

	// Enable root (when needed) and create the requested DB user
	effectiveUser, rootPwd, userErr := handler.enableAndConfigureUser(
		instanceID,
		rdbmsReqInfo.MasterUserName,
		rdbmsReqInfo.MasterUserPassword,
		rdbmsReqInfo.PublicAccess,
	)
	if userErr != nil {
		cblogger.Error(userErr)
		LoggingError(hiscallInfo, userErr)
		return irs.RDBMSInfo{}, handler.rollbackCreatedRDBMS(irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: instanceID}, userErr)
	}

	LoggingInfo(hiscallInfo, start)

	// Re-fetch to get the latest status/endpoint after ACTIVE
	freshResult := instances.Get(context.TODO(), handler.DBClient, instanceID)
	freshInst, err := freshResult.Extract()
	if err != nil {
		cblogger.Warnf("failed to re-fetch instance %s after creation: %v", instanceID, err)
		freshInst = createdInstance
	}
	freshVolumeType := extractVolumeTypeFromBody(freshResult.Body)

	rdbmsInfo, err := handler.convertInstanceToRDBMSInfo(freshInst, freshVolumeType)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSInfo{}, handler.rollbackCreatedRDBMS(irs.IID{NameId: rdbmsReqInfo.IId.NameId, SystemId: instanceID}, err)
	}
	rdbmsInfo.MasterUserName = effectiveUser

	// Grant global admin privileges to the non-root master user so it can
	// create/drop databases (Trove's user API only grants db-specific access).
	if effectiveUser != "root" {
		if !rdbmsInfo.PublicAccess {
			// A Private Mode (PublicAccess=false) instance has no route from wherever
			// CB-Spider runs, so grantAdminPrivileges' direct SQL connection is known to
			// fail up front -- skip it instead of blocking CreateRDBMS for up to
			// OPENSTACK_GRANT_ADMIN_TIMEOUT waiting on a connection that can't succeed.
			cblogger.Warnf("CreateRDBMS: instance is Private Mode (PublicAccess=false); skipping automatic GRANT of admin privileges to '%s' -- run it manually (GRANT ALL PRIVILEGES ON *.* TO '%s'@'%%' WITH GRANT OPTION; FLUSH PRIVILEGES;) from inside the instance's network", effectiveUser, effectiveUser)
		} else {
			// Determine default port based on engine type
			engineType := strings.ToLower(rdbmsReqInfo.DBEngine)
			defaultPort := "3306"
			if strings.Contains(engineType, "postgresql") {
				defaultPort = "5432"
			}
			if grantErr := grantAdminPrivileges(rdbmsInfo.Endpoint, defaultPort, rootPwd, effectiveUser); grantErr != nil {
				cblogger.Warnf("CreateRDBMS: could not grant admin privileges to '%s': %v", effectiveUser, grantErr)
			} else {
				cblogger.Infof("CreateRDBMS: granted ALL PRIVILEGES ON *.* to '%s'", effectiveUser)
			}
		}
	}

	return rdbmsInfo, nil
}

// rollbackCreatedRDBMS best-effort deletes a partially-created instance when a
// post-create step fails, so the CSP is not left with an orphaned RDBMS.
func (handler *OpenStackRDBMSHandler) rollbackCreatedRDBMS(rdbmsIID irs.IID, cause error) error {
	cblogger.Errorf("CreateRDBMS failed after instance creation (%s); attempting rollback deletion: %v", rdbmsIID.SystemId, cause)
	if _, delErr := handler.DeleteRDBMS(rdbmsIID); delErr != nil {
		cblogger.Errorf("rollback deletion of RDBMS (%s) failed: %v", rdbmsIID.SystemId, delErr)
		return fmt.Errorf("%w (rollback deletion also failed: %v)", cause, delErr)
	}
	cblogger.Infof("rollback deletion of RDBMS (%s) succeeded", rdbmsIID.SystemId)
	return fmt.Errorf("%w (partially-created RDBMS was rolled back and deleted)", cause)
}

// ListRDBMS returns a list of all RDBMS instances.
func (handler *OpenStackRDBMSHandler) ListRDBMS() ([]*irs.RDBMSInfo, error) {
	hiscallInfo := GetCallLogScheme(handler.CredentialInfo.IdentityEndpoint, call.RDBMS, "ListRDBMS", "instances.List()")
	start := call.Start()

	var rdbmsList []*irs.RDBMSInfo

	err := instances.List(handler.DBClient).EachPage(context.TODO(), func(_ context.Context, page pagination.Page) (bool, error) {
		instanceList, err := instances.ExtractInstances(page)
		if err != nil {
			return false, err
		}
		volumeTypes := extractVolumeTypesFromPageBody(page.GetBody())
		for _, inst := range instanceList {
			info, err := handler.convertInstanceToRDBMSInfo(&inst, volumeTypes[inst.ID])
			if err != nil {
				// Keep the instance from the list response and report what could not be read.
				cblogger.Error(err)
				info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: rdbmsLookupErrorKey, Value: err.Error()})
			}
			rdbmsList = append(rdbmsList, &info)
		}
		return true, nil
	})

	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, fmt.Errorf("failed to list RDBMS instances: %w", err)
	}

	LoggingInfo(hiscallInfo, start)
	return rdbmsList, nil
}

// GetRDBMS retrieves a specific RDBMS instance by IID.
func (handler *OpenStackRDBMSHandler) GetRDBMS(rdbmsIID irs.IID) (irs.RDBMSInfo, error) {
	instanceID := rdbmsIID.SystemId
	if instanceID == "" {
		instanceID = rdbmsIID.NameId
	}

	hiscallInfo := GetCallLogScheme(handler.CredentialInfo.IdentityEndpoint, call.RDBMS, instanceID, "instances.Get()")
	start := call.Start()

	// If only NameId is provided, find by name
	if rdbmsIID.SystemId == "" {
		foundID, err := handler.findInstanceIDByName(rdbmsIID.NameId)
		if err != nil {
			LoggingError(hiscallInfo, err)
			return irs.RDBMSInfo{}, err
		}
		instanceID = foundID
	}

	result := instances.Get(context.TODO(), handler.DBClient, instanceID)
	inst, err := result.Extract()
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSInfo{}, fmt.Errorf("failed to get RDBMS instance '%s': %w", instanceID, err)
	}

	LoggingInfo(hiscallInfo, start)

	rdbmsInfo, err := handler.convertInstanceToRDBMSInfo(inst, extractVolumeTypeFromBody(result.Body))
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return irs.RDBMSInfo{}, err
	}
	return rdbmsInfo, nil
}

// DeleteRDBMS deletes a Trove database instance.
func (handler *OpenStackRDBMSHandler) DeleteRDBMS(rdbmsIID irs.IID) (bool, error) {
	instanceID := rdbmsIID.SystemId
	if instanceID == "" {
		instanceID = rdbmsIID.NameId
	}

	hiscallInfo := GetCallLogScheme(handler.CredentialInfo.IdentityEndpoint, call.RDBMS, instanceID, "instances.Delete()")
	start := call.Start()

	// If only NameId is provided, find by name
	if rdbmsIID.SystemId == "" {
		foundID, err := handler.findInstanceIDByName(rdbmsIID.NameId)
		if err != nil {
			LoggingError(hiscallInfo, err)
			return false, err
		}
		instanceID = foundID
	}

	// While deleting, Trove reports ERROR when the deletion fails, but an instance that was
	// already in ERROR keeps reporting ERROR until it is gone; stop on ERROR only for the others.
	stopOnError := false
	if inst, getErr := instances.Get(context.TODO(), handler.DBClient, instanceID).Extract(); getErr == nil {
		stopOnError = strings.ToUpper(inst.Status) != "ERROR"
	}

	// Trove automatically releases the floating IP for is_public instances on deletion.
	result := instances.Delete(context.TODO(), handler.DBClient, instanceID)
	if result.Err != nil {
		cblogger.Error(result.Err)
		LoggingError(hiscallInfo, result.Err)
		return false, fmt.Errorf("failed to delete RDBMS instance '%s': %w", instanceID, result.Err)
	}

	// Trove deletes asynchronously. Wait until the instance is gone, so the caller does not
	// drop the metadata (and the user does not delete the network/subnet, whose ports are
	// still in use) while the instance still exists. On a timeout an error is returned, so
	// the metadata is kept and the deletion can be checked later.
	if err := handler.waitForTroveDeleted(instanceID, 30*time.Minute, stopOnError); err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return false, err
	}

	LoggingInfo(hiscallInfo, start)
	return true, nil
}

// resolveFlavorRef resolves a VM spec name (e.g. "m1.small") or UUID to the
// flavor UUID accepted by Trove's FlavorRef. In DevStack, Trove shares the
// same Nova flavor catalog, so the IDs are identical to VM spec IDs.
func (handler *OpenStackRDBMSHandler) resolveFlavorRef(spec string) (string, error) {
	if handler.ComputeClient == nil {
		return "", fmt.Errorf("resolveFlavorRef: ComputeClient is not available; cannot resolve flavor name '%s' to UUID", spec)
	}

	// Look up by name via Nova flavors (same catalog used by Trove in DevStack)
	allPages, err := computeflavors.ListDetail(handler.ComputeClient, computeflavors.ListOpts{}).AllPages(context.TODO())
	if err != nil {
		return "", fmt.Errorf("failed to list flavors for spec resolution: %w", err)
	}
	flavorList, err := computeflavors.ExtractFlavors(allPages)
	if err != nil {
		return "", fmt.Errorf("failed to extract flavors: %w", err)
	}
	for _, f := range flavorList {
		if f.Name == spec {
			return f.ID, nil
		}
	}
	return "", fmt.Errorf("flavor '%s' not found; available: %s",
		spec, joinFlavorNames(flavorList))
}

func (handler *OpenStackRDBMSHandler) resolveFlavorName(flavorID string) (string, error) {
	if flavorID == "" {
		return "", fmt.Errorf("the flavor ID is empty: %w", errFlavorNotFound)
	}
	if handler.ComputeClient == nil {
		return "", fmt.Errorf("resolveFlavorName: ComputeClient is not available; cannot resolve flavor ID '%s' to name", flavorID)
	}

	allPages, err := computeflavors.ListDetail(handler.ComputeClient, computeflavors.ListOpts{}).AllPages(context.TODO())
	if err != nil {
		return "", fmt.Errorf("failed to list flavors for flavor name resolution: %w", err)
	}
	flavorList, err := computeflavors.ExtractFlavors(allPages)
	if err != nil {
		return "", fmt.Errorf("failed to extract flavors: %w", err)
	}
	for _, f := range flavorList {
		if f.ID == flavorID {
			return f.Name, nil
		}
	}
	return "", fmt.Errorf("flavor ID '%s': %w; available: %s", flavorID, errFlavorNotFound, joinFlavorNames(flavorList))
}

// joinFlavorNames returns a comma-separated list of flavor names for error messages.
func joinFlavorNames(fl []computeflavors.Flavor) string {
	names := make([]string, 0, len(fl))
	for _, f := range fl {
		names = append(names, f.Name)
	}
	return strings.Join(names, ", ")
}

// waitForTroveActive polls the Trove instance status every 10 s until it
// reaches ACTIVE (or ERROR / timeout).
// waitForTroveDeleted polls until the Trove instance is no longer found (404).
// Trove reports SHUTDOWN while deleting and ERROR when the deletion fails; with stopOnError
// the wait stops at once on ERROR. Other lookup errors are tolerated up to 3 in a row.
func (handler *OpenStackRDBMSHandler) waitForTroveDeleted(instanceID string, timeout time.Duration, stopOnError bool) error {
	err := pollUntil(timeout, 10*time.Second, 3, func() (bool, error) {
		inst, err := instances.Get(context.TODO(), handler.DBClient, instanceID).Extract()
		if err != nil {
			if isNotFoundError(err) {
				return true, nil
			}
			cblogger.Warnf("Trove instance %s: get failed while waiting for deletion: %v", instanceID, err)
			return false, err
		}
		cblogger.Infof("Trove instance %s status while waiting for deletion: %s", instanceID, inst.Status)
		if stopOnError && strings.ToUpper(inst.Status) == "ERROR" {
			if inst.Fault != nil && inst.Fault.Message != "" {
				return false, stopPolling(fmt.Errorf("the instance entered ERROR status: %s (%s)", inst.Fault.Message, inst.Fault.Details))
			}
			return false, stopPolling(errors.New("the instance entered ERROR status"))
		}
		return false, nil
	})
	if err != nil {
		return fmt.Errorf("failed to wait for RDBMS instance '%s' to be deleted: %w", instanceID, err)
	}
	return nil
}

func (handler *OpenStackRDBMSHandler) waitForTroveActive(instanceID string, timeoutSec int) error {
	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)
	for time.Now().Before(deadline) {
		inst, err := instances.Get(context.TODO(), handler.DBClient, instanceID).Extract()
		if err != nil {
			return fmt.Errorf("waitForTroveActive: get instance failed: %w", err)
		}
		switch strings.ToUpper(inst.Status) {
		case "ACTIVE":
			return nil
		case "ERROR", "FAILED":
			if inst.Fault != nil && inst.Fault.Message != "" {
				return fmt.Errorf("Trove instance %s entered %s status: %s (%s)",
					instanceID, inst.Status, inst.Fault.Message, inst.Fault.Details)
			}
			return fmt.Errorf("Trove instance %s entered %s status", instanceID, inst.Status)
		}
		cblogger.Infof("Trove instance %s status=%s – waiting…", instanceID, inst.Status)
		time.Sleep(10 * time.Second)
	}
	return fmt.Errorf("waitForTroveActive: timed out after %d seconds for instance %s", timeoutSec, instanceID)
}

// enableAndConfigureUser enables the root user via Trove and, when a non-root
// MasterUserName is given, creates that user with the supplied password.
// Returns (effectiveUserName, rootPassword, error). rootPassword is non-empty
// so callers can use it to grant global privileges via a direct MySQL connection.
func (handler *OpenStackRDBMSHandler) enableAndConfigureUser(instanceID, masterUserName, masterUserPassword string, publicAccess bool) (string, string, error) {
	var rootPassword string
	// In Private Mode (!publicAccess), grantAdminPrivileges is skipped, so EnableRootUser
	// is only needed when publicAccess is true or when the master user itself is root.
	if publicAccess || masterUserName == "" || strings.EqualFold(masterUserName, "root") {
		rootResult := instances.EnableRootUser(context.TODO(), handler.DBClient, instanceID)
		rootUser, err := rootResult.Extract()
		if err != nil {
			return "", "", fmt.Errorf("EnableRootUser for instance %s failed: %w", instanceID, err)
		}
		rootPassword = rootUser.Password
		cblogger.Infof("EnableRootUser succeeded for instance %s", instanceID)
	}

	// Create the requested non-root user with the supplied password.
	if masterUserName != "" && strings.ToLower(masterUserName) != "root" && masterUserPassword != "" {
		createOpts := users.BatchCreateOpts{
			users.CreateOpts{
				Name:     masterUserName,
				Password: masterUserPassword,
			},
		}
		if err := users.Create(context.TODO(), handler.DBClient, instanceID, createOpts).ExtractErr(); err != nil {
			return "", "", fmt.Errorf("failed to create DB user '%s' on instance %s: %w", masterUserName, instanceID, err)
		}
		cblogger.Infof("DB user '%s' created on instance %s", masterUserName, instanceID)
		return masterUserName, rootPassword, nil
	}
	return "root", rootPassword, nil
}

const (
	// The DB instance's port can take a while to become reachable after Trove
	// reports the instance ACTIVE (security-group propagation / agent startup
	// delay), so a single short-timeout attempt is not reliable -- see
	// grantAdminPrivileges.
	OPENSTACK_GRANT_ADMIN_MAX_ATTEMPTS   = 5
	OPENSTACK_GRANT_ADMIN_TIMEOUT        = 2 * time.Minute
	OPENSTACK_GRANT_ADMIN_RETRY_INTERVAL = 5 * time.Second
)

// grantAdminPrivileges connects to MySQL as root and grants ALL PRIVILEGES ON *.*
// to the given user so they can create databases and manage the instance.
// The connection/exec is retried with backoff on transient network errors
// (e.g. the instance's DB port not yet reachable), since Trove reporting the
// instance ACTIVE does not guarantee the port is already open. Failures are
// still non-fatal to the caller -- logged as warnings only -- but retrying
// here fixes the common case where a single short-timeout attempt observed
// the instance before it became reachable.
func grantAdminPrivileges(endpoint, port, rootPassword, userName string) error {
	if endpoint == "" || endpoint == "NA" || rootPassword == "" || userName == "" {
		return nil
	}
	if port == "" || port == "NA" {
		port = "3306"
	}
	// endpoint may already be a "host:port" pair (e.g. as returned by
	// convertInstanceToRDBMSInfo), so avoid blindly re-appending port, which
	// would produce an invalid address like "host:3306:3306".
	address := net.JoinHostPort(endpoint, port)
	if host, existingPort, err := net.SplitHostPort(endpoint); err == nil {
		address = net.JoinHostPort(host, existingPort)
	}
	// DSN: root:<pass>@tcp(<address>)/?timeout=10s
	dsn := fmt.Sprintf("root:%s@tcp(%s)/?timeout=10s", rootPassword, address)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return fmt.Errorf("grantAdminPrivileges: sql.Open failed: %w", err)
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), OPENSTACK_GRANT_ADMIN_TIMEOUT)
	defer cancel()

	grantSQL := fmt.Sprintf("GRANT ALL PRIVILEGES ON *.* TO '%s'@'%%' WITH GRANT OPTION", userName)

	retryInterval := OPENSTACK_GRANT_ADMIN_RETRY_INTERVAL
	var lastErr error
	for attempt := 1; attempt <= OPENSTACK_GRANT_ADMIN_MAX_ATTEMPTS; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fmt.Errorf("grantAdminPrivileges: cancelled: %w", ctxErr)
		}

		if _, execErr := db.ExecContext(ctx, grantSQL); execErr != nil {
			lastErr = fmt.Errorf("grantAdminPrivileges: GRANT failed: %w", execErr)
		} else if _, flushErr := db.ExecContext(ctx, "FLUSH PRIVILEGES"); flushErr != nil {
			lastErr = fmt.Errorf("grantAdminPrivileges: FLUSH PRIVILEGES failed: %w", flushErr)
		} else {
			return nil
		}

		var networkErr net.Error
		if attempt == OPENSTACK_GRANT_ADMIN_MAX_ATTEMPTS || !errors.As(lastErr, &networkErr) || (!networkErr.Timeout() && !networkErr.Temporary()) {
			return lastErr
		}
		cblogger.Warnf("grantAdminPrivileges: attempt %d/%d failed with a transient network error (DB port at %s not yet reachable?); retrying: %v",
			attempt, OPENSTACK_GRANT_ADMIN_MAX_ATTEMPTS, address, lastErr)
		timer := time.NewTimer(retryInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("grantAdminPrivileges: cancelled while waiting to retry: %w", ctx.Err())
		case <-timer.C:
		}
		retryInterval *= 2
	}
	return lastErr
}

// findInstanceIDByName finds a Trove instance's system ID by its name.
func (handler *OpenStackRDBMSHandler) findInstanceIDByName(name string) (string, error) {
	var foundID string

	err := instances.List(handler.DBClient).EachPage(context.TODO(), func(_ context.Context, page pagination.Page) (bool, error) {
		instanceList, err := instances.ExtractInstances(page)
		if err != nil {
			return false, err
		}
		for _, inst := range instanceList {
			if inst.Name == name {
				foundID = inst.ID
				return false, nil // stop iteration
			}
		}
		return true, nil
	})

	if err != nil {
		return "", fmt.Errorf("failed to find RDBMS instance by name '%s': %w", name, err)
	}
	if foundID == "" {
		return "", fmt.Errorf("RDBMS instance with name '%s' not found", name)
	}
	return foundID, nil
}

// extractVolumeTypeFromBody extracts volume.type from a Trove single-instance raw response body.
// gophercloud's Volume struct does not include the Type field, so we parse it from the raw JSON.
// Note: Trove API does not return volume.type or volume.id in instance detail responses in many
// deployments. StorageType will be "NA" if the Trove API omits volume.type.
func extractVolumeTypeFromBody(body interface{}) string {
	raw, ok := body.(map[string]interface{})
	if !ok {
		return ""
	}
	rawInst, ok := raw["instance"].(map[string]interface{})
	if !ok {
		return ""
	}
	rawVol, ok := rawInst["volume"].(map[string]interface{})
	if !ok {
		return ""
	}
	vt, _ := rawVol["type"].(string)
	return vt
}

// extractVolumeTypesFromPageBody extracts volume.type for each instance in a list page body.
// Returns a map of instanceID -> volumeType.
func extractVolumeTypesFromPageBody(body interface{}) map[string]string {
	result := map[string]string{}
	raw, ok := body.(map[string]interface{})
	if !ok {
		return result
	}
	rawInsts, ok := raw["instances"].([]interface{})
	if !ok {
		return result
	}
	for _, ri := range rawInsts {
		rawInst, ok := ri.(map[string]interface{})
		if !ok {
			continue
		}
		id, _ := rawInst["id"].(string)
		if id == "" {
			continue
		}
		rawVol, ok := rawInst["volume"].(map[string]interface{})
		if !ok {
			continue
		}
		vt, _ := rawVol["type"].(string)
		result[id] = vt
	}
	return result
}

// rdbmsLookupErrorKey is the KeyValueList key that ListRDBMS sets on an instance whose details could not be read.
const rdbmsLookupErrorKey = "LookupError"

// errFlavorNotFound means the flavor of an instance is no longer in the flavor catalog.
var errFlavorNotFound = errors.New("flavor not found")

// convertInstanceToRDBMSInfo converts a Trove Instance to RDBMSInfo.
// volumeType is passed explicitly because gophercloud's Volume struct omits the Type field.
// It always returns the instance info. When the flavor name cannot be
// resolved because the flavor lookup failed, DBSpec is left empty and the error is returned
// with the info; a flavor that is no longer in the catalog only leaves DBSpec empty.
func (handler *OpenStackRDBMSHandler) convertInstanceToRDBMSInfo(inst *instances.Instance, volumeType string) (irs.RDBMSInfo, error) {
	flavorName, flavorErr := handler.resolveFlavorName(inst.Flavor.ID)
	if errors.Is(flavorErr, errFlavorNotFound) {
		flavorName, flavorErr = "", nil
	}

	// Extract endpoint: prefer public-type address (is_public floating IP), then any address.
	endpoint := "NA"
	publicAccess := false
	for _, addr := range inst.Addresses {
		if strings.ToLower(addr.Type) == "public" {
			endpoint = addr.Address
			publicAccess = true
			break
		}
	}
	if endpoint == "NA" {
		if len(inst.Addresses) > 0 {
			endpoint = inst.Addresses[0].Address
		} else if inst.Hostname != "" {
			endpoint = inst.Hostname
		} else if len(inst.IP) > 0 {
			endpoint = inst.IP[0]
		}
	}

	// Determine default port for endpoint
	engineType := strings.ToLower(inst.Datastore.Type)
	defaultPort := "3306" // MySQL/MariaDB default
	if strings.Contains(engineType, "postgresql") {
		defaultPort = "5432"
	}
	if endpoint != "NA" {
		endpoint = fmt.Sprintf("%s:%s", endpoint, defaultPort)
	}

	return irs.RDBMSInfo{
		IId: irs.IID{
			NameId:   inst.Name,
			SystemId: inst.ID,
		},
		VpcIID: irs.IID{NameId: "NA", SystemId: "NA"},

		DBEngine:        inst.Datastore.Type,
		DBEngineVersion: inst.Datastore.Version,
		DBSpec:          flavorName,
		DBInstanceType:  "NA",

		StorageType: func() string {
			if volumeType != "" {
				return volumeType
			}
			return "NA"
		}(),
		StorageSize: strconv.Itoa(inst.Volume.Size),

		Endpoint: endpoint,

		HighAvailability: false, // Trove HA is deployment-specific

		BackupRetentionDays: 0,
		BackupTime:          "NA",

		PublicAccess:       publicAccess,
		Encryption:         false, // Trove does not expose encryption status
		DeletionProtection: false, // Trove does not support deletion protection

		Status:      convertTroveStatusToRDBMSStatus(inst.Status),
		CreatedTime: inst.Created,

		KeyValueList: []irs.KeyValue{
			{Key: "Hostname", Value: inst.Hostname},
			{Key: "VolumeUsed", Value: fmt.Sprintf("%.2f", inst.Volume.Used)},
		},
	}, flavorErr
}

// convertTroveStatusToRDBMSStatus maps Trove status strings to RDBMSStatus.
func convertTroveStatusToRDBMSStatus(status string) irs.RDBMSStatus {
	switch strings.ToUpper(status) {
	case "BUILD", "BACKUP", "RESTART_REQUIRED":
		return irs.RDBMSCreating
	case "ACTIVE":
		return irs.RDBMSAvailable
	case "SHUTDOWN":
		return irs.RDBMSStopped
	case "DELETED":
		return irs.RDBMSDeleting
	case "ERROR", "FAILED":
		return irs.RDBMSError
	default:
		return irs.RDBMSError
	}
}

// ─── rdbmsDatabaseManager interface implementation ───────────────────────────

// CreateDatabase creates a database in an OpenStack Trove instance.
func (handler *OpenStackRDBMSHandler) CreateDatabase(rdbmsSystemId, dbEngine, dbName string) error {
	return handler.CreateDatabaseWithOptions(rdbmsSystemId, dbEngine, dbName, "", "")
}

// CreateDatabaseWithOptions creates a database in an OpenStack Trove instance, optionally with an
// explicit charset and/or collation (empty = datastore default). Trove's Database API natively
// supports both (character_set/collate) for the mysql datastore; CB-Spider only checks that the
// value is safe to use as a SQL identifier (see RDBMSManager.go) and otherwise passes it through
// unvalidated. Support on a MariaDB datastore is not guaranteed by the Trove API spec and depends
// on the deployment.
func (handler *OpenStackRDBMSHandler) CreateDatabaseWithOptions(rdbmsSystemId, dbEngine, dbName, charset, collation string) error {
	ctx := context.Background()
	opts := databases.BatchCreateOpts{databases.CreateOpts{Name: dbName, CharSet: charset, Collate: collation}}
	if err := databases.Create(ctx, handler.DBClient, rdbmsSystemId, opts).ExtractErr(); err != nil {
		return fmt.Errorf("OpenStack CreateDatabase: %w", err)
	}
	// Grant non-root users on the instance access to the newly created database via Trove API.
	if pages, err := users.List(handler.DBClient, rdbmsSystemId).AllPages(ctx); err == nil {
		if userList, err := users.ExtractUsers(pages); err == nil {
			body := map[string]interface{}{"databases": []map[string]string{{"name": dbName}}}
			for _, u := range userList {
				if u.Name != "" && !strings.EqualFold(u.Name, "root") {
					_, _ = handler.DBClient.Put(ctx, handler.DBClient.ServiceURL("instances", rdbmsSystemId, "users", u.Name, "databases"), body, nil, &gophercloud.RequestOpts{OkCodes: []int{200, 202, 204}})
				}
			}
		}
	}
	return nil
}

// ListDatabases lists all user-created databases in an OpenStack Trove instance.
func (handler *OpenStackRDBMSHandler) ListDatabases(rdbmsSystemId, dbEngine string) ([]string, error) {
	allPages, err := databases.List(handler.DBClient, rdbmsSystemId).AllPages(context.Background())
	if err != nil {
		return nil, fmt.Errorf("OpenStack ListDatabases: %w", err)
	}
	dbList, err := databases.ExtractDBs(allPages)
	if err != nil {
		return nil, fmt.Errorf("OpenStack ListDatabases extract: %w", err)
	}
	var names []string
	for _, db := range dbList {
		names = append(names, db.Name)
	}
	return names, nil
}

// DeleteDatabase deletes a database from an OpenStack Trove instance.
func (handler *OpenStackRDBMSHandler) DeleteDatabase(rdbmsSystemId, dbEngine, dbName string) error {
	ctx := context.Background()
	if err := databases.Delete(ctx, handler.DBClient, rdbmsSystemId, dbName).ExtractErr(); err != nil {
		return fmt.Errorf("OpenStack DeleteDatabase: %w", err)
	}
	return nil
}

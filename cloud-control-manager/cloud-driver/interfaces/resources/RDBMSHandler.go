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
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// -------- Const
type RDBMSStatus string

const (
	RDBMSCreating  RDBMSStatus = "Creating"
	RDBMSAvailable RDBMSStatus = "Available"
	RDBMSDeleting  RDBMSStatus = "Deleting"
	RDBMSStopped   RDBMSStatus = "Stopped"
	RDBMSError     RDBMSStatus = "Error"
)

// RDBMSDataSource indicates whether a RDBMSMetaInfo field's value was obtained
// live from the CSP API for this call, or is a fixed/static value (either
// because the CSP driver never queries this field live, or because the live
// call failed/returned nothing usable and a fixed value was substituted).
// A field absent from RDBMSMetaInfo.DataSource is implicitly "API".
type RDBMSDataSource string

const (
	DataSourceAPI    RDBMSDataSource = "API"
	DataSourceStatic RDBMSDataSource = "Static"
)

// -------- Meta Info Structures

// RDBMSMetaInfo provides CSP-specific capability information for RDBMS provisioning.
// Use GetMetaInfo() to discover what each CSP supports before creating an RDBMS instance.
// @description RDBMS Meta Information for CSP-specific capabilities
type RDBMSMetaInfo struct {
	DBEngine           string   `json:"DBEngine" example:"mysql"`                            // Requested DB engine name. e.g., mysql, mariadb, postgresql
	SupportedVersions  []string `json:"SupportedVersions" example:"8.0,8.4"`                 // Supported versions for the requested DB engine
	DBSpecOptions      []string `json:"DBSpecOptions,omitempty" example:"db.t3.medium,1000"` // Available DBSpec values for the requested DB engine. "NA" if CSP does not provide spec list API.
	StorageTypeOptions []string `json:"StorageTypeOptions,omitempty" example:"gp2,gp3,io1"`  // Available storage types for the requested DB engine
	// StorageSizeRangeGiB is the Min/Max storage size in GiB (2^30 bytes) for the requested DB engine,
	// set by the driver. StorageSizeRangeGB is the same range in decimal GB (10^9 bytes), derived by
	// the Spider server from StorageSizeRangeGiB (see FillRDBMSMetaStorageSizeRangeGB).
	StorageSizeRangeGiB StorageSizeRange `json:"StorageSizeRangeGiB,omitempty"`
	StorageSizeRangeGB  StorageSizeRange `json:"StorageSizeRangeGB,omitempty"` // Same range in decimal GB (10^9 bytes), derived by the Spider server from StorageSizeRangeGiB

	SupportsHighAvailability   bool   `json:"SupportsHighAvailability"`       // true if HA/Multi-AZ can be configured
	SupportsBackup             bool   `json:"SupportsBackup"`                 // true if managed automatic backup is supported
	BackupRetentionRange       string `json:"BackupRetentionRange,omitempty"` // Backup retention range at creation time (e.g., "1-35", "7-730"). "NA" if not configurable at creation.
	SupportsPublicAccess       bool   `json:"SupportsPublicAccess"`           // true if public access can be toggled
	SupportsDeletionProtection bool   `json:"SupportsDeletionProtection"`     // true if deletion protection is available
	SupportsEncryption         bool   `json:"SupportsEncryption"`             // true if storage encryption is available

	SupportsStorageTypeSelection     bool `json:"SupportsStorageTypeSelection"`     // true if user can specify StorageType at creation; false if CSP sets it automatically (e.g., Azure, NCP)
	SupportsStorageSizeConfiguration bool `json:"SupportsStorageSizeConfiguration"` // true if user can specify StorageSize at creation; false if CSP manages size automatically (e.g., NCP)

	RequiresSubnet        bool `json:"RequiresSubnet"`        // true if SubnetNames is required at creation
	RequiresSecurityGroup bool `json:"RequiresSecurityGroup"` // true if SecurityGroupNames is required at creation

	SupportsTag bool `json:"SupportsTag"` // true if tagging is supported for RDBMS resources on this CSP

	// DataSource records, per field name (e.g. "StorageTypeOptions", "StorageSizeRangeGiB",
	// or "StorageSizeRangeGiB.Min"/"StorageSizeRangeGiB.Max" for a partially-static range),
	// whether that field's value above was obtained live from the CSP API ("API") or is
	// a fixed value ("Static") for this response. A field with no entry here is "API".
	DataSource map[string]RDBMSDataSource `json:"DataSource,omitempty"`
	// DataSourceNotes optionally explains, per field name, why a field is marked "Static"
	// in DataSource (e.g. why the CSP has no live API for it, or what caused a live call
	// to fail this time).
	DataSourceNotes map[string]string `json:"DataSourceNotes,omitempty"`
}

// MarkStatic records that the given metadata field (e.g. "StorageTypeOptions",
// "StorageSizeRangeGiB", or a sub-path like "StorageSizeRangeGiB.Min") is a fixed value
// for this response rather than a live CSP API result, with an optional
// human-readable explanation.
func (m *RDBMSMetaInfo) MarkStatic(field string, note string) {
	if m.DataSource == nil {
		m.DataSource = map[string]RDBMSDataSource{}
	}
	m.DataSource[field] = DataSourceStatic
	if note != "" {
		if m.DataSourceNotes == nil {
			m.DataSourceNotes = map[string]string{}
		}
		m.DataSourceNotes[field] = note
	}
}

func NormalizeRDBMSEngine(dbEngine string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(dbEngine))
	switch normalized {
	case "mysql", "mariadb", "postgresql":
		return normalized, nil
	default:
		return "", fmt.Errorf("unsupported DBEngine '%s'; valid values are mysql, mariadb, postgresql", dbEngine)
	}
}

func BuildRDBMSMetaInfo(dbEngine string, supportedEngines map[string][]string, dbSpecOptions map[string][]string, storageTypeOptions map[string][]string, storageSizeRange StorageSizeRange, supportsHighAvailability, supportsBackup, supportsPublicAccess, supportsDeletionProtection, supportsEncryption bool, backupRetentionRange string, requiresSubnet, requiresSecurityGroup, supportsStorageTypeSelection, supportsStorageSizeConfiguration bool, supportsTag bool) (RDBMSMetaInfo, error) {
	normalizedEngine, err := NormalizeRDBMSEngine(dbEngine)
	if err != nil {
		return RDBMSMetaInfo{}, err
	}

	versions := append([]string(nil), supportedEngines[normalizedEngine]...)
	if len(versions) == 0 {
		return RDBMSMetaInfo{}, fmt.Errorf("DBEngine '%s' is not supported", normalizedEngine)
	}

	instanceSpecs := append([]string(nil), dbSpecOptions[normalizedEngine]...)
	storageTypes := append([]string(nil), storageTypeOptions[normalizedEngine]...)
	return RDBMSMetaInfo{
		DBEngine:                         normalizedEngine,
		SupportedVersions:                versions,
		DBSpecOptions:                    instanceSpecs,
		StorageTypeOptions:               storageTypes,
		StorageSizeRangeGiB:              storageSizeRange,
		SupportsHighAvailability:         supportsHighAvailability,
		SupportsBackup:                   supportsBackup,
		BackupRetentionRange:             backupRetentionRange,
		SupportsPublicAccess:             supportsPublicAccess,
		SupportsDeletionProtection:       supportsDeletionProtection,
		SupportsEncryption:               supportsEncryption,
		SupportsStorageTypeSelection:     supportsStorageTypeSelection,
		SupportsStorageSizeConfiguration: supportsStorageSizeConfiguration,
		RequiresSubnet:                   requiresSubnet,
		RequiresSecurityGroup:            requiresSecurityGroup,
		SupportsTag:                      supportsTag,
	}, nil
}

// StorageSizeRange represents the minimum and maximum storage size. The unit is given by the
// name of the field that holds it (StorageSizeRangeGiB or StorageSizeRangeGB).
// -1 means the value is not provided by the CSP.
type StorageSizeRange struct {
	Min int64 `json:"Min" example:"20"`    // Minimum storage size
	Max int64 `json:"Max" example:"65536"` // Maximum storage size
}

// gibToGBFactor is 2^30 / 10^9: the ratio to convert a gibibyte (binary,
// 1024-based) quantity into decimal gigabytes (1000-based).
const gibToGBFactor = 1073741824.0 / 1000000000.0

// GiBToGB converts a gibibyte (2^30 bytes) quantity to the nearest whole
// decimal gigabyte (10^9 bytes), rounding to the nearest integer.
// Zero and negative values (e.g. the -1 "not provided" sentinel) are kept.
func GiBToGB(gib int64) int64 {
	if gib <= 0 {
		return gib
	}
	return int64(math.Round(float64(gib) * gibToGBFactor))
}

// StorageSizeRangeGiBToGB converts a storage size range in GiB to decimal GB.
func StorageSizeRangeGiBToGB(r StorageSizeRange) StorageSizeRange {
	return StorageSizeRange{Min: GiBToGB(r.Min), Max: GiBToGB(r.Max)}
}

// copyStorageSizeRangeDataSource marks every "StorageSizeRangeGB*" field with the DataSource
// value of the matching "StorageSizeRangeGiB*" field, since the GB range is derived from the
// GiB range. The DataSourceNotes stay on the GiB fields only.
func copyStorageSizeRangeDataSource(dataSource map[string]RDBMSDataSource) {
	for _, suffix := range []string{"", ".Min", ".Max"} {
		if v, ok := dataSource["StorageSizeRangeGiB"+suffix]; ok {
			dataSource["StorageSizeRangeGB"+suffix] = v
		}
	}
}

// FillRDBMSMetaStorageSizeRangeGB sets StorageSizeRangeGB from StorageSizeRangeGiB.
// Called by the Spider server on every GetMetaInfo result.
func FillRDBMSMetaStorageSizeRangeGB(info *RDBMSMetaInfo) {
	if info == nil {
		return
	}
	info.StorageSizeRangeGB = StorageSizeRangeGiBToGB(info.StorageSizeRangeGiB)
	copyStorageSizeRangeDataSource(info.DataSource)
}

// NormalizeRDBMSStorageSizeRequest resolves the requested storage size of a create request.
// StorageSizeGiB is the primary field and StorageSize is its legacy alias kept for backward
// compatibility: both hold the same value in GiB. The caller may set either one; if both are
// set, they must be equal. On success both fields hold the same value.
func NormalizeRDBMSStorageSizeRequest(info *RDBMSInfo) error {
	if info == nil {
		return nil
	}
	gib := strings.TrimSpace(info.StorageSizeGiB)
	legacy := strings.TrimSpace(info.StorageSize)
	if gib != "" && legacy != "" && gib != legacy {
		gibValue, gibErr := strconv.ParseInt(gib, 10, 64)
		legacyValue, legacyErr := strconv.ParseInt(legacy, 10, 64)
		if gibErr != nil || legacyErr != nil || gibValue != legacyValue {
			return fmt.Errorf("StorageSizeGiB (%s) and StorageSize (%s) differ: StorageSize is a legacy alias of StorageSizeGiB (both in GiB); set only StorageSizeGiB", gib, legacy)
		}
	}
	if gib == "" {
		gib = legacy
	}
	info.StorageSizeGiB = gib
	info.StorageSize = gib
	return nil
}

// FillRDBMSStorageSize makes StorageSizeGiB and its legacy alias StorageSize hold the same
// value in an RDBMS response. Drivers set StorageSizeGiB; StorageSize is only a fallback for
// a driver that did not.
func FillRDBMSStorageSize(info *RDBMSInfo) {
	if info == nil {
		return
	}
	if info.StorageSizeGiB == "" {
		info.StorageSizeGiB = info.StorageSize
	}
	info.StorageSize = info.StorageSizeGiB
}

// -------- Info Structure

// RDBMSInfo represents the details of a Relational Database instance.
// @description Relational Database (RDBMS) Information
type RDBMSInfo struct {
	IId    IID `json:"IId" validate:"required"`    // {NameId, SystemId}
	VpcIID IID `json:"VpcIID" validate:"required"` // Owner VPC IID

	// DB Engine
	DBEngine        string `json:"DBEngine" validate:"required" example:"mysql"`      // mysql | mariadb | postgresql
	DBEngineVersion string `json:"DBEngineVersion" validate:"required" example:"8.0"` // e.g., "8.0", "10.6", "15"

	// Instance Spec
	DBSpec         string `json:"DBSpec" validate:"required" example:"db.t3.medium"` // CSP instance class/type
	DBInstanceType string `json:"DBInstanceType,omitempty" example:"Primary"`        // Primary | ReadReplica (for response)

	// Storage
	// StorageType: storage volume type for the RDBMS instance.
	// e.g., "gp2", "io1", "SSD", "cloud_essd"
	// OpenStack: configurable at creation time, but Trove API does not return this field in responses (always "NA").
	StorageType string `json:"StorageType,omitempty" example:"gp2"`
	// StorageSizeGiB: storage size in GiB (2^30 bytes). The primary field, in both requests and responses.
	// StorageSize: legacy alias of StorageSizeGiB with the same GiB value, kept for backward compatibility.
	// In a create request, set either one (if both are set, they must be equal).
	StorageSizeGiB string `json:"StorageSizeGiB" example:"100"`
	StorageSize    string `json:"StorageSize" example:"100"` // Legacy alias of StorageSizeGiB (same GiB value), kept for backward compatibility
	// Iops: Provisioned IOPS for the storage volume.
	// AWS: required for io1/io2 (100–64000).
	// Other CSPs: not used.
	Iops string `json:"Iops,omitempty" example:"3000"`

	// Network
	SubnetIIDs        []IID `json:"SubnetIIDs,omitempty"`        // Subnet IIDs for DB placement
	SecurityGroupIIDs []IID `json:"SecurityGroupIIDs,omitempty"` // Associated Security Groups

	// Authentication
	MasterUserName     string `json:"MasterUserName" validate:"required" example:"admin"` // Master user name
	MasterUserPassword string `json:"MasterUserPassword,omitempty"`                       // Master user password (for Create request only)

	// High Availability
	HighAvailability bool `json:"HighAvailability,omitempty" default:"false"` // Multi-AZ / HA enabled

	// Backup
	BackupRetentionDays int    `json:"BackupRetentionDays,omitempty" example:"7"` // Automated backup retention period in days (configurable at creation if CSP supports)
	BackupTime          string `json:"BackupTime,omitempty" example:"03:00"`      // Preferred backup time (read-only, CSP-managed. Not configurable at creation via Spider.)

	// Access
	PublicAccess bool   `json:"PublicAccess,omitempty" default:"false"` // Whether publicly accessible
	Endpoint     string `json:"Endpoint,omitempty"`                     // Connection endpoint (for response)

	// NHNAutoOpenDBSecurityGroup (NHN Cloud only): when true, CB-Spider
	// auto-creates a fully-open (0.0.0.0/0) NHN Cloud RDS DB Security Group,
	// attaches it at creation, and deletes it automatically when the
	// instance is deleted. Works regardless of PublicAccess. Ignored by
	// every other CSP. SecurityGroupNames/SecurityGroupIIDs is not used for
	// NHN Cloud RDBMS at all: NHN Cloud RDS DB Security Groups are a
	// resource type separate from the VPC/Neutron security group CB-Spider
	// manages, so when this flag is false (the default), you must create
	// one yourself via the NHN Cloud console or API and attach it to the
	// instance for external SQL access.
	NHNAutoOpenDBSecurityGroup bool `json:"NHNAutoOpenDBSecurityGroup,omitempty" default:"false"`

	// NCPAutoOpenACG (NCP only): NCP Cloud DB for MySQL/PostgreSQL does not
	// expose a public-domain assignment API, so CB-Spider rejects
	// PublicAccess=true for NCP (see SupportsPublicAccess in GetMetaInfo).
	// When NCPAutoOpenACG is true, CB-Spider waits for the instance to reach
	// running state and adds a TCP 0.0.0.0/0 inbound rule (on the DB port) to
	// the dedicated Access Control Group NCP auto-creates for the instance.
	// This only opens the ACG; to actually reach the instance from outside
	// the VPC, a Public Domain must still be configured manually via the NCP
	// Console (NCP provides no API for that step). Ignored by every other CSP.
	NCPAutoOpenACG bool `json:"NCPAutoOpenACG,omitempty" default:"false"`

	// Encryption - read-only, CSP-managed. Not configurable at creation via Spider.
	Encryption bool `json:"Encryption,omitempty" default:"false"` // Storage encryption enabled (CSP default)

	// Protection
	DeletionProtection bool `json:"DeletionProtection,omitempty" default:"false"` // Deletion protection enabled

	//**************************************************************************************************
	//** (1) Basic setup: If not set by the user, these fields use CSP default values.
	//** (2) Advanced setup: If set by the user, these fields enable CSP-specific RDBMS features.
	//**    → Use GetMetaInfo() to discover CSP-supported options before setting advanced fields.
	//**    Advanced fields: StorageType, HighAvailability, PublicAccess, DeletionProtection
	//**    Read-only fields (CSP-managed): BackupTime, Encryption
	//**************************************************************************************************

	// Status (for response)
	Status RDBMSStatus `json:"Status,omitempty" validate:"required" example:"Available"`

	CreatedTime  time.Time  `json:"CreatedTime,omitempty"`
	TagList      []KeyValue `json:"TagList,omitempty" validate:"omitempty"`
	KeyValueList []KeyValue `json:"KeyValueList,omitempty" validate:"omitempty"`
}

// -------- RDBMS Handler API
type RDBMSHandler interface {

	// Meta API
	GetMetaInfo(dbEngine string) (RDBMSMetaInfo, error)

	//------ RDBMS Management
	ListIID() ([]*IID, error)
	CreateRDBMS(rdbmsReqInfo RDBMSInfo) (RDBMSInfo, error)
	ListRDBMS() ([]*RDBMSInfo, error)
	GetRDBMS(rdbmsIID IID) (RDBMSInfo, error)
	DeleteRDBMS(rdbmsIID IID) (bool, error)

	//------ Instance Control (TBD: support will be decided later)
	// ChangeSpec(rdbmsIID IID, newSpec string) (RDBMSInfo, error)        // Change instance class/spec
	// ChangeStorageSize(rdbmsIID IID, newSize string) (bool, error)      // Expand storage
}

// Info <-> MetaDB Store for CB-Spider
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2023.07.
// by CB-Spider Team, 2019.09.

package infostore

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	// Use pure Go SQLite driver (no CGO required)
	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	cblogger "github.com/cloud-barista/cb-log"
	icdrs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
)

var cblog *logrus.Logger

var DB_FILE_PATH string
var DB_ENGINE string
var DB_DSN string
var dbConfigErr error
var sharedDB *gorm.DB
var sharedSQLDB *sql.DB
var openOnce sync.Once
var openErr error

const (
	dbEngineSQLite   = "sqlite"
	dbEnginePostgres = "postgres"
)

func init() {
	cblog = cblogger.GetLogger("CLOUD-BARISTA")

	/*###############################################################*/
	DB_PATH := os.Getenv("CBSPIDER_ROOT") + "/meta_db"
	DB_FILE_PATH = DB_PATH + "/cb-spider.db"
	/*###############################################################*/

	DB_ENGINE, DB_DSN, dbConfigErr = resolveMetaDBConfig()
	if dbConfigErr != nil {
		// A PostgreSQL MetaDB was requested but its settings are wrong. Stop with a clear
		// error: it is never replaced by SQLite, whose performance differs.
		cblog.Fatalf("[MSDB] %v", dbConfigErr)
	}

	if DB_ENGINE == dbEngineSQLite {
		// if no path, makes it
		_, err := os.Stat(DB_PATH)
		if os.IsNotExist(err) {
			err := os.Mkdir(DB_PATH, 0755)
			if err != nil {
				cblog.Fatal(err)
				return
			}
		}
	}

	if IsPostgres() {
		// Check the connection now, before the packages that use the MetaDB start,
		// so a configured but unreachable PostgreSQL stops the process with a clear error.
		if err := Ping(); err != nil {
			cblog.Fatalf("[MSDB] cannot use the PostgreSQL MetaDB: %v", err)
		}
	}

	cblog.Infof("[MSDB] Meta DB engine: %s", DB_ENGINE)
}

func resolveMetaDBConfig() (string, string, error) {
	metaDBURL := strings.TrimSpace(os.Getenv("SPIDER_METADB_URL"))

	metaDBUser := strings.TrimSpace(os.Getenv("SPIDER_METADB_USER"))
	metaDBPassword := strings.TrimSpace(os.Getenv("SPIDER_METADB_PASSWORD"))
	metaDBEndpoint := strings.TrimSpace(os.Getenv("SPIDER_METADB_ENDPOINT"))
	metaDBDatabase := strings.TrimSpace(os.Getenv("SPIDER_METADB_DATABASE"))
	metaDBSSLMode := strings.TrimSpace(os.Getenv("SPIDER_METADB_SSLMODE"))
	metaDBConnectTimeout := strings.TrimSpace(os.Getenv("SPIDER_METADB_CONNECT_TIMEOUT"))

	hasURLConfig := metaDBURL != ""
	hasKVConfig := metaDBUser != "" || metaDBPassword != "" || metaDBEndpoint != "" ||
		metaDBDatabase != "" || metaDBSSLMode != "" || metaDBConnectTimeout != ""

	if hasURLConfig && hasKVConfig {
		return dbEngineSQLite, "", fmt.Errorf("invalid MetaDB configuration: use only one mode (SPIDER_METADB_URL or SPIDER_METADB_{USER,PASSWORD,ENDPOINT,DATABASE,SSLMODE,CONNECT_TIMEOUT})")
	}

	if !hasURLConfig && !hasKVConfig {
		return dbEngineSQLite, "", nil
	}

	if hasURLConfig {
		lowerURL := strings.ToLower(metaDBURL)
		if strings.HasPrefix(lowerURL, "postgres://") || strings.HasPrefix(lowerURL, "postgresql://") {
			return dbEnginePostgres, metaDBURL, nil
		}

		return dbEngineSQLite, "", fmt.Errorf("invalid SPIDER_METADB_URL format: %q (expected: postgresql://user:pass@host:port/dbname)", metaDBURL)
	}

	missing := []string{}
	if metaDBUser == "" {
		missing = append(missing, "SPIDER_METADB_USER")
	}
	if metaDBPassword == "" {
		missing = append(missing, "SPIDER_METADB_PASSWORD")
	}
	if metaDBEndpoint == "" {
		missing = append(missing, "SPIDER_METADB_ENDPOINT")
	}
	if metaDBDatabase == "" {
		missing = append(missing, "SPIDER_METADB_DATABASE")
	}
	if len(missing) > 0 {
		return dbEngineSQLite, "", fmt.Errorf("invalid MetaDB key-value configuration: missing required variable(s): %s", strings.Join(missing, ", "))
	}

	if metaDBConnectTimeout != "" {
		if _, err := strconv.Atoi(metaDBConnectTimeout); err != nil {
			return dbEngineSQLite, "", fmt.Errorf("invalid SPIDER_METADB_CONNECT_TIMEOUT: %q (must be an integer in seconds)", metaDBConnectTimeout)
		}
	}

	dbURL := &url.URL{
		Scheme: "postgresql",
		User:   url.UserPassword(metaDBUser, metaDBPassword),
		Host:   metaDBEndpoint,
		Path:   "/" + metaDBDatabase,
	}

	query := url.Values{}
	if metaDBSSLMode != "" {
		query.Set("sslmode", metaDBSSLMode)
	}
	if metaDBConnectTimeout != "" {
		query.Set("connect_timeout", metaDBConnectTimeout)
	}
	if len(query) > 0 {
		dbURL.RawQuery = query.Encode()
	}

	return dbEnginePostgres, dbURL.String(), nil
}

func IsPostgres() bool {
	return DB_ENGINE == dbEnginePostgres
}

func IsSQLite() bool {
	return !IsPostgres()
}

func Ping() error {
	// check database connection
	db, err := Open()
	if err != nil {
		return err
	}

	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("Failed to connect to database: %s", err.Error())
	}

	defer Close(db)
	err = sqlDB.Ping()
	if err != nil {
		return fmt.Errorf("Database not responding: %s", err.Error())
	}

	return nil
}

// KVList represents a list of key-value pairs.
// @Description A list of key-value pairs, where each entry is a key and its associated value.
type KVList []icdrs.KeyValue

func unmarshalJSONFromDB(src any, out any) error {
	switch v := src.(type) {
	case nil:
		return nil
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return json.Unmarshal([]byte(v), out)
	case []byte:
		if len(v) == 0 {
			return nil
		}
		return json.Unmarshal(v, out)
	default:
		return fmt.Errorf("unsupported JSON source type: %T", src)
	}
}

func (o *KVList) Scan(src any) error {
	return unmarshalJSONFromDB(src, o)
}

func (o KVList) Value() (driver.Value, error) {
	if len(o) == 0 {
		return nil, nil
	}
	jsonData, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	return string(jsonData), nil
}

// AZList represents a list of availability zones.
// @Description A list of availability zones within a region.
type AZList []string

func (o *AZList) Scan(src any) error {
	return unmarshalJSONFromDB(src, o)
}

func (o AZList) Value() (driver.Value, error) {
	if len(o) == 0 {
		return nil, nil
	}
	jsonData, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	return string(jsonData), nil
}

// Meta DB Opener
func Open() (*gorm.DB, error) {
	if dbConfigErr != nil {
		return nil, dbConfigErr
	}

	openOnce.Do(func() {
		sharedDB, openErr = openSharedDB()
		if openErr != nil {
			return
		}

		sharedSQLDB, openErr = sharedDB.DB()
		if openErr != nil {
			sharedDB = nil
			return
		}

		configureConnectionPool(sharedSQLDB)
	})

	if openErr != nil {
		return nil, openErr
	}

	return sharedDB, nil
}

func openSharedDB() (*gorm.DB, error) {
	if IsPostgres() {
		return gorm.Open(postgres.Open(DB_DSN), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
	}

	return gorm.Open(sqlite.Open(DB_FILE_PATH+"?_busy_timeout=60000"), &gorm.Config{ // busy timeout: 1 minute
		Logger: logger.Default.LogMode(logger.Silent),
	})
}

func configureConnectionPool(sqlDB *sql.DB) {
	if IsPostgres() {
		sqlDB.SetMaxOpenConns(20)
		sqlDB.SetMaxIdleConns(5)
		sqlDB.SetConnMaxLifetime(30 * time.Minute)
		sqlDB.SetConnMaxIdleTime(10 * time.Minute)
		return
	}

	// SQLite works best with a very small pool because it is file-based.
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)
	sqlDB.SetConnMaxLifetime(0)
	sqlDB.SetConnMaxIdleTime(0)
}

// Meta DB Closer
func Close(db *gorm.DB) error {
	if db == nil {
		return nil
	}

	if sharedDB != nil && db == sharedDB {
		return nil
	}

	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	sqlDB.Close()
	return nil
}

// Insert a Info
func Insert(info interface{}) error {
	db, err := Open()
	if err != nil {
		return err
	}

	defer Close(db)
	if err := db.Save(info).Error; err != nil {
		return err
	}

	return nil
}

//////////////////////////////////
// API for Tables with single key
// DriverInfo, CredentialInfo, ...
//////////////////////////////////

// List all Info
func List(infoList interface{}) error {
	db, err := Open()
	if err != nil {
		return err
	}

	defer Close(db)
	if err := db.Find(infoList).Error; err != nil {
		return err
	}

	return nil
}

// Get a Info with a condition
func Get(info interface{}, columnName string, columnValue string) error {
	db, err := Open()
	if err != nil {
		return err
	}
	defer Close(db)

	if err := db.First(&info, columnName+" = ?", columnValue).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return fmt.Errorf("%s: does not exist!", columnValue)
		} else {
			return fmt.Errorf(columnValue+": %v", err)
		}
	}

	return nil
}

// Check if a Info exists with a condition
func Has(info interface{}, columnName string, columnValue string) (bool, error) {
	db, err := Open()
	if err != nil {
		return false, err
	}

	defer Close(db)
	if err := db.First(&info, columnName+" = ?", columnValue).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, nil
		} else {
			return false, fmt.Errorf(columnValue+": %v", err)
		}
	}
	return true, nil
}

// Delete a Info with a condition
func Delete(info interface{}, columName string, columnValue string) (bool, error) {
	db, err := Open()
	if err != nil {
		return false, err
	}

	defer Close(db)

	if err := db.Delete(&info, columName+" = ?", columnValue).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, fmt.Errorf("%s: does not exist!", columnValue)
		} else {
			return false, fmt.Errorf(columnValue+": %v", err)
		}
	}

	return true, nil
}

// Helper function to get resource type name from struct type
func getResourceTypeName(info interface{}) string {
	typeName := fmt.Sprintf("%T", info)
	// Remove package prefix and pointer indicator
	if len(typeName) > 0 && typeName[0] == '*' {
		typeName = typeName[1:]
	}
	// Extract last part after dot
	for i := len(typeName) - 1; i >= 0; i-- {
		if typeName[i] == '.' {
			typeName = typeName[i+1:]
			break
		}
	}
	// Convert IIDInfo suffix to resource name
	if len(typeName) > 7 && typeName[len(typeName)-7:] == "IIDInfo" {
		typeName = typeName[:len(typeName)-7]
	}
	// Handle special cases
	switch typeName {
	case "VPC":
		return "VPC"
	case "SG":
		return "Security Group"
	case "Key":
		return "VM KeyPair"
	case "VM":
		return "VM"
	case "NLB":
		return "NLB"
	case "Disk":
		return "Disk"
	case "MyImage":
		return "MyImage"
	case "Cluster":
		return "Cluster"
	case "Subnet":
		return "Subnet"
	case "NodeGroup":
		return "NodeGroup"
	default:
		return "Resource"
	}
}

// ////////////////////////////////
// API for Tables with composite key
// VPCInfo, SecurityInfo, ...
// composit key ex) Connection Name + Resource Name
// ////////////////////////////////

// List all Info with a condition(ex. Conneciton Name)
func ListByCondition(infoList interface{}, columnName string, columnValue string) error {
	db, err := Open()
	if err != nil {
		return err
	}
	defer Close(db)

	if err := db.Find(infoList, columnName+" = ?", columnValue).Error; err != nil {
		return err
	}

	return nil
}

// List all Info with two conditions(ex. Conneciton Name and Owner VPC Name)
// Used for SubnetInfoList, ...
func ListByConditions(infoList interface{}, columnName1 string, columnValue1 string, columnName2 string, columnValue2 string) error {
	db, err := Open()
	if err != nil {
		return err
	}
	defer Close(db)

	if err := db.Find(infoList, columnName1+" = ? AND "+columnName2+" = ?", columnValue1, columnValue2).Error; err != nil {
		return err
	}

	return nil
}

// Get a Info with two conditions(Conneciton Name, Resource NameId)
func GetByConditions(info interface{}, columnName1 string, columnValue1 string, columnName2 string, columnValue2 string) error {
	db, err := Open()
	if err != nil {
		return err
	}
	defer Close(db)

	if err := db.Where(columnName1+" = ? AND "+columnName2+" = ?", columnValue1, columnValue2).First(&info).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			resourceType := getResourceTypeName(info)
			return fmt.Errorf("%s '%s' does not exist in connection '%s'", resourceType, columnValue2, columnValue1)
		} else {
			return fmt.Errorf(columnValue1+", "+columnValue2+": %v", err)
		}
	}

	return nil
}

// Get a Info with three conditions(Conneciton Name, Resource NameId, Owner VPC Name)
func GetBy3Conditions(info interface{}, columnName1 string, columnValue1 string, columnName2 string, columnValue2 string,
	columnName3 string, columnValue3 string) error {
	db, err := Open()
	if err != nil {
		return err
	}
	defer Close(db)

	if err := db.Where(columnName1+" = ? AND "+columnName2+" = ? AND "+columnName3+" = ?", columnValue1, columnValue2, columnValue3).First(&info).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			resourceType := getResourceTypeName(info)
			return fmt.Errorf("%s '%s' does not exist in connection '%s'", resourceType, columnValue2, columnValue1)
		} else {
			return fmt.Errorf(columnValue1+", "+columnValue2+": %v", err)
		}
	}

	return nil
}

// Get a Info with a condition(Conneciton Name) and contains(contained_text)
func GetByContain(info interface{}, columnName1 string, columnValue1 string, columnName2 string, columnValue2 string) error {
	db, err := Open()
	if err != nil {
		return err
	}
	defer Close(db)

	if err := db.Where(columnName1+" = ? AND "+columnName2+" LIKE ?",
		columnValue1, fmt.Sprintf("%%%s%%", columnValue2)).First(&info).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			resourceType := getResourceTypeName(info)
			return fmt.Errorf("%s with SystemID containing '%s' does not exist in connection '%s'", resourceType, columnValue2, columnValue1)
		} else {
			return fmt.Errorf(columnValue1+", "+columnValue2+": %v", err)
		}
	}

	return nil
}

// GetByConditionAndContain finds an entry that matches the given conditions:
// - columnName1 must equal columnValue1
// - columnName2 must contain columnContainValue2
func GetByConditionAndContain(info interface{}, columnName1 string, columnValue1 string, columnName2 string, columnContainValue2 string) error {
	db, err := Open()
	if err != nil {
		return err
	}
	defer Close(db)

	// Check if columnValue3 is empty and handle accordingly
	resourceType := getResourceTypeName(info)
	if columnContainValue2 == "" {
		return fmt.Errorf("%s with empty SystemID does not exist in connection '%s'", resourceType, columnValue1)
	}

	// Use LIKE operator for columnName2 to check if it contains columnContainValue2
	query := fmt.Sprintf("%s = ? AND %s LIKE ?", columnName1, columnName2)
	if err := db.Where(query, columnValue1, "%"+columnContainValue2+"%").First(&info).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return fmt.Errorf("%s with SystemID containing '%s' does not exist in connection '%s'", resourceType, columnContainValue2, columnValue1)
		} else {
			return fmt.Errorf("%s, %s: %v", columnValue1, columnContainValue2, err)
		}
	}

	return nil
}

// Get a Info with two conditions(Conneciton Name, Resource NameId) and contain(contained_text)
func GetByConditionsAndContain(info interface{}, columnName1 string, columnValue1 string, columnName2 string, columnValue2 string,
	columnName3 string, columnValue3 string) error {
	db, err := Open()
	if err != nil {
		return err
	}
	defer Close(db)

	// Check if columnValue3 is empty and handle accordingly
	resourceType := getResourceTypeName(info)
	if columnValue3 == "" {
		return fmt.Errorf("%s with empty SystemID does not exist (connection: '%s', owner: '%s')", resourceType, columnValue1, columnValue2)
	}

	if err := db.Where(columnName1+" = ? AND "+columnName2+" = ? AND "+columnName3+" LIKE ?",
		columnValue1, columnValue2, fmt.Sprintf("%%%s%%", columnValue3)).First(&info).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return fmt.Errorf("%s with SystemID containing '%s' does not exist (connection: '%s', owner: '%s')", resourceType, columnValue3, columnValue1, columnValue2)
		} else {
			return fmt.Errorf(columnValue1+", "+columnValue2+": %v", err)
		}
	}

	return nil
}

// Check if an Info exists with one condition (Connection Name or Resource NameId)
func HasByCondition(info interface{}, columnName1 string, columnValue1 string) (bool, error) {
	db, err := Open()
	if err != nil {
		return false, err
	}
	defer Close(db)

	if err := db.Where(columnName1+" = ?", columnValue1).First(&info).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, nil
		} else {
			return false, fmt.Errorf("%s: %v", columnValue1, err)
		}
	}

	return true, nil
}

// Check if a Info exists with two conditions(Conneciton Name, Resource NameId)
func HasByConditions(info interface{}, columnName1 string, columnValue1 string, columnName2 string, columnValue2 string) (bool, error) {
	db, err := Open()
	if err != nil {
		return false, err
	}
	defer Close(db)

	if err := db.Where(columnName1+" = ? AND "+columnName2+" = ?", columnValue1, columnValue2).First(&info).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, nil
		} else {
			return false, fmt.Errorf(columnValue1+", "+columnValue2+": %v", err)
		}
	}

	return true, nil
}

// Check if a Info exists with three conditions(Conneciton Name, Resource NameId, Owner vpc name)
func HasBy3Conditions(info interface{}, columnName1 string, columnValue1 string, columnName2 string, columnValue2 string,
	columnName3 string, columnValue3 string) (bool, error) {
	db, err := Open()
	if err != nil {
		return false, err
	}
	defer Close(db)

	if err := db.Where(columnName1+" = ? AND "+columnName2+" = ? AND "+columnName3+" = ?", columnValue1, columnValue2, columnValue3).First(&info).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, nil
		} else {
			return false, fmt.Errorf(columnValue1+", "+columnValue2+": %v", err)
		}
	}

	return true, nil
}

// Delete Info with one condition
// ex) Owner VPC Name
func DeleteByCondition(info interface{}, columnName string, columnValue string) (bool, error) {
	db, err := Open()
	if err != nil {
		return false, err
	}

	defer Close(db)

	if err := db.Delete(&info, columnName+" = ?", columnValue).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, fmt.Errorf("%s: does not exist!", columnValue)
		} else {
			return false, fmt.Errorf("%s: %v", columnValue, err)
		}
	}

	return true, nil
}

// Delete all Infos with two conditions
// ex) Conneciton Name, Resource Name
// ex) Conneciton Name, Owner VPC Name
func DeleteByConditions(info interface{}, columnName1 string, columnValue1 string, columnName2 string, columnValue2 string) (bool, error) {
	db, err := Open()
	if err != nil {
		return false, err
	}

	defer Close(db)

	if err := db.Delete(&info, columnName1+" = ? AND "+columnName2+" = ?", columnValue1, columnValue2).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, fmt.Errorf("%s, %s: does not exist!", columnValue1, columnValue2)
		} else {
			return false, fmt.Errorf(columnValue1+", "+columnValue2+": %v", err)
		}
	}

	return true, nil
}

// Delete all Infos with three conditions
// ex) Conneciton Name, Resource Name, Owner VPC Name
func DeleteBy3Conditions(info interface{}, columnName1 string, columnValue1 string, columnName2 string, columnValue2 string,
	columnName3 string, columnValue3 string) (bool, error) {
	db, err := Open()
	if err != nil {
		return false, err
	}

	defer Close(db)

	if err := db.Delete(&info, columnName1+" = ? AND "+columnName2+" = ?  AND "+columnName3+" = ?", columnValue1, columnValue2, columnValue3).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return false, fmt.Errorf("%s, %s: does not exist!", columnValue1, columnValue2)
		} else {
			return false, fmt.Errorf(columnValue1+", "+columnValue2+": %v", err)
		}
	}

	return true, nil
}

// CountAllConnections counts all entries in the connection_config_infos table
// info is a pointer to a ConnectionConfigInfo struct
func CountAllConnections(info interface{}) (int64, error) {
	db, err := Open()
	if err != nil {
		return 0, err
	}
	defer Close(db)

	var count int64
	if err := db.Model(&info).Count(&count).Error; err != nil {
		return 0, err
	}

	return count, nil
}

// CountConnectionsByProvider counts entries in the connection_config_infos table by provider_name
// info is a pointer to a ConnectionConfigInfo struct
func CountConnectionsByProvider(info interface{}, providerName string) (int64, error) {
	db, err := Open()
	if err != nil {
		return 0, err
	}
	defer Close(db)

	var count int64
	if err := db.Model(&info).Where("provider_name = ?", providerName).Count(&count).Error; err != nil {
		return 0, err
	}

	return count, nil
}

// CountAllNameIDs counts all name_ids using the model type passed as info
func CountAllNameIDs(info interface{}) (int64, error) {
	db, err := Open()
	if err != nil {
		return 0, err
	}
	defer Close(db)

	var count int64
	if err := db.Model(&info).Count(&count).Error; err != nil {
		return 0, err
	}

	return count, nil
}

// CountNameIDsByConnection counts name_ids in a model filtered by connection_name
func CountNameIDsByConnection(info interface{}, connectionName string) (int64, error) {
	db, err := Open()
	if err != nil {
		return 0, err
	}
	defer Close(db)

	var count int64
	if err := db.Model(&info).Where("connection_name = ?", connectionName).Count(&count).Error; err != nil {
		return 0, err
	}

	return count, nil
}

// ListNameIDByConnection retrieves a list of name_ids in a model filtered by connection_name
func ListNameIDByConnection(info interface{}, connectionName string) ([]string, error) {
	db, err := Open()
	if err != nil {
		return nil, err
	}
	defer Close(db)

	var nameIds []string
	if err := db.Model(&info).Where("connection_name = ?", connectionName).Pluck("name_id", &nameIds).Error; err != nil {
		return nil, err
	}

	return nameIds, nil
}

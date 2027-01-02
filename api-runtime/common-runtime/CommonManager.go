// Cloud Control Manager's Rest Runtime of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2020.06.

package commonruntime

import (
	"fmt"
	"os"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"encoding/json"

	cblogger "github.com/cloud-barista/cb-log"
	splock "github.com/cloud-barista/cb-spider/api-runtime/common-runtime/sp-lock"
	ccm "github.com/cloud-barista/cb-spider/cloud-control-manager"
	icon "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/connect"
	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	iidm "github.com/cloud-barista/cb-spider/cloud-control-manager/iid-manager"
	infostore "github.com/cloud-barista/cb-spider/info-store"

	"github.com/sirupsen/logrus"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
)

// define string of resource types
// redefined for backward compatibility
const (
	IMAGE      string = string(cres.IMAGE)
	VPC        string = string(cres.VPC)
	SUBNET     string = string(cres.SUBNET)
	SG         string = string(cres.SG)
	KEY        string = string(cres.KEY)
	VM         string = string(cres.VM)
	NLB        string = string(cres.NLB)
	DISK       string = string(cres.DISK)
	MYIMAGE    string = string(cres.MYIMAGE)
	CLUSTER    string = string(cres.CLUSTER)
	NODEGROUP  string = string(cres.NODEGROUP)
	FILESYSTEM string = string(cres.FILESYSTEM)
	RDBMS      string = string(cres.RDBMS)
	PUBLICIP   string = string(cres.PUBLICIP)
	NIC        string = string(cres.NIC)
	DNS        string = string(cres.DNS)
	DNSRECORD  string = string(cres.DNSRECORD)
)

func RSTypeString(rsType string) string {
	return cres.RSTypeString(cres.RSType(rsType))
}

// definition of SPLock for each Resource Ops
var vpcSPLock = splock.New()
var sgSPLock = splock.New()
var keySPLock = splock.New()
var vmSPLock = splock.New()
var nlbSPLock = splock.New()
var diskSPLock = splock.New()
var myImageSPLock = splock.New()
var clusterSPLock = splock.New()
var fsSPLock = splock.New()
var rdbmsSPLock = splock.New()
var publicipSPLock = splock.New()
var nicSPLock = splock.New()

// vmPublicIPSPLock serializes the VM-level PublicIP operations (Assign/Unassign/Attach/DetachVMPublicIP) per VM.
// Each of them is a check-then-act over several calls (GetVM -> Create/Associate/Disassociate/DeletePublicIP)
// that take their own locks one at a time; without this, two requests on the same VM can both pass the check.
// It is always taken first and never while holding vmSPLock/publicipSPLock, so it cannot deadlock with them.
var vmPublicIPSPLock = splock.New()

// vpcSharedResourceSPLock protects VPC-level shared resources (e.g., GCP Service Networking Peering, Azure Private DNS Zone)
// that are created/deleted per VPC but shared by multiple RDBMS instances.
var vpcSharedResourceSPLock = splock.New()

// s3BucketSPLock serializes the operations that change a bucket's existence or its mapping
// (create, register, unregister, delete, force-delete) and the bucket CORS writes, per (connection, bucket name).
// Object operations do not take it: deleting a non-empty bucket is rejected by the CSP.
var s3BucketSPLock = splock.New()

// refRLocks is a set of read locks on the resources a create request refers to (VPC, SG, KeyPair, ...).
// Typical use: read-lock the VPC only while IIDs are resolved from metadb and release() it before the
// long CSP create call (a CSP refuses to delete an in-use VPC/Subnet). Keep resources a CSP lets you
// delete while in use (e.g. KeyPair) marked with registerCreateRefs (see InUseRegistry.go) instead.
// Usage:
//
//	var refLocks refRLocks
//	defer refLocks.release() // for early-return paths
//	refLocks.rLock(vpcSPLock, connectionName, vpcName)
//	... resolve IIDs ...
//	refLocks.release()
//	... CSP create call ...
//
// The same (lock, id) is read-locked only once: re-RLocking one RWMutex in a goroutine
// deadlocks if a writer queues between the two RLocks.
type refRLocks struct {
	held []refRLockKey
	seen map[refRLockKey]bool
}

type refRLockKey struct {
	spLock *splock.SPLOCK
	conn   string
	id     string
}

func (r *refRLocks) rLock(spLock *splock.SPLOCK, conn string, id string) {
	key := refRLockKey{spLock, conn, id}
	if r.seen == nil {
		r.seen = map[refRLockKey]bool{}
	}
	if r.seen[key] {
		return
	}
	spLock.RLock(conn, id)
	r.seen[key] = true
	r.held = append(r.held, key)
}

// rLockAll read-locks several ids of one lock type in sorted order.
// Holding one read lock while waiting for another can deadlock when two requests lock
// the same ids in different orders and writers are queued on both (RWMutex writer
// preference): e.g. CreateCluster[sgA,sgB] + CreateCluster[sgB,sgA] + AddRules(sgA) + AddRules(sgB).
// A global (lock type, then sorted id) order prevents that cycle.
func (r *refRLocks) rLockAll(spLock *splock.SPLOCK, conn string, ids []string) {
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	for _, id := range sorted {
		r.rLock(spLock, conn, id)
	}
}

// release unlocks all held locks in reverse order; safe to call more than once.
func (r *refRLocks) release() {
	for i := len(r.held) - 1; i >= 0; i-- {
		k := r.held[i]
		k.spLock.RUnlock(k.conn, k.id)
	}
	r.held = nil
	r.seen = nil
}

// ====================================================================
// Common column name and struct for GORM
const CONNECTION_NAME_COLUMN = "connection_name"
const NAME_ID_COLUMN = "name_id"
const SYSTEM_ID_COLUMN = "system_id"
const OWNER_VPC_NAME_COLUMN = "owner_vpc_name"
const OWNER_CLUSTER_NAME_COLUMN = "owner_cluster_name"
const OWNER_VM_NAME_COLUMN = "owner_vm_name"

type FirstIIDInfo struct {
	ConnectionName string `gorm:"primaryKey"` // ex) "aws-seoul-config"
	NameId         string `gorm:"primaryKey"` // ex) "my_resource"
	SystemId       string // ID in CSP, ex) "i7baab81a4ez"
}

type ZoneLevelIIDInfo struct {
	ConnectionName string `gorm:"primaryKey"` // ex) "aws-seoul-config"
	ZoneId         string // ex) "ap-northeast-2a"
	NameId         string `gorm:"primaryKey"` // ex) "my_resource"
	SystemId       string // ID in CSP, ex) "i7baab81a4ez"
}

type VPCDependentIIDInfo struct {
	ConnectionName string `gorm:"primaryKey"` // ex) "aws-seoul-config"
	NameId         string `gorm:"primaryKey"` // ex) "my_resource"
	SystemId       string // ID in CSP, ex) "i7baab81a4ez"
	OwnerVPCName   string `gorm:"primaryKey"` // ex) "my_vpc" for NLB
}

type ZoneLevelVPCDependentIIDInfo struct {
	ConnectionName string `gorm:"primaryKey"` // ex) "aws-seoul-config"
	ZoneId         string // ex) "ap-northeast-2a"
	NameId         string `gorm:"primaryKey"` // ex) "my_resource"
	SystemId       string // ID in CSP, ex) "i7baab81a4ez"
	OwnerVPCName   string `gorm:"primaryKey"` // ex) "my_vpc" for NLB
}

type ClusterDependentIIDInfo struct {
	ConnectionName   string `gorm:"primaryKey"` // ex) "aws-seoul-config"
	NameId           string `gorm:"primaryKey"` // ex) "my_resource"
	SystemId         string // ID in CSP, ex) "i7baab81a4ez"
	OwnerClusterName string `gorm:"primaryKey"` // ex) "my_cluster"' for NodeGroup
}

// ====================================================================

var cblog *logrus.Logger
var callogger *logrus.Logger

func init() {
	cblog = cblogger.GetLogger("CLOUD-BARISTA")
	// logger for HisCall
	callogger = call.GetLogger("HISCALL")
	setLogLevel()
}

type AllResourceList struct {
	AllList struct {
		MappedList     []*cres.IID `json:"MappedList"`
		OnlySpiderList []*cres.IID `json:"OnlySpiderList"`
		OnlyCSPList    []*cres.IID `json:"OnlyCSPList"`
	}
}

type AllResourceInfoList struct {
	ResourceType cres.RSType `json:"ResourceType"`
	AllListInfo  struct {
		MappedInfoList  []interface{} `json:"MappedInfoList"`
		OnlySpiderList  []*cres.IID   `json:"OnlySpiderList"`
		OnlyCSPInfoList []interface{} `json:"OnlyCSPInfoList"`
	}
}

func setLogLevel() {
	logLevel := strings.ToLower(os.Getenv("SPIDER_LOG_LEVEL"))
	if logLevel != "" {
		cblogger.SetLevel(logLevel)
	}

	callLogLevel := strings.ToLower(os.Getenv("SPIDER_HISCALL_LOG_LEVEL"))
	if callLogLevel != "" {
		call.SetLevel(callLogLevel)
	}
}

func GetID_MGMT(thisMode string) string {

	switch strings.ToUpper(thisMode) {
	case "ON":
		return "ON"
	case "OFF":
		return "OFF"
	}

	// default: ON
	if os.Getenv("ID_TRANSFORM_MODE") != "OFF" {
		return "ON"
	}
	return "OFF"
}

func GetAllSPLockInfo() []string {
	var results []string

	results = append(results, vpcSPLock.GetSPLockMapStatus("VPC SPLock"))
	results = append(results, sgSPLock.GetSPLockMapStatus("SG SPLock"))
	results = append(results, keySPLock.GetSPLockMapStatus("Key SPLock"))
	results = append(results, vmSPLock.GetSPLockMapStatus("VM SPLock"))

	return results
}

func getMSShortID(inID string) string {
	// /subscriptions/a20fed83~/Microsoft.Network/~/sg01-c5n27e2ba5ofr0fnbck0
	// ==> sg01-c5n27e2ba5ofr0fnbck0
	var shortID string
	if strings.Contains(inID, "/Microsoft.") {
		strList := strings.Split(inID, "/")
		shortID = strList[len(strList)-1]
	} else {
		return inID
	}
	return shortID
}

func getAWSNLBShortID(inID string) string {
	// arn:aws:elasticloadbalancing:us-east-2:6354xxxxxx:loadbalancer/net/aws-ohio-nl-cs0m9i3p70iv8ge0c8v0/ef56833f5b959319
	// ==> aws-ohio-nl-cs0m9i3p70iv8ge0c8v0
	if strings.Contains(inID, "loadbalancer/net/") {
		// Split by "loadbalancer/net/" to find the relevant part of the string
		parts := strings.Split(inID, "loadbalancer/net/")
		if len(parts) > 1 {
			// Split again by "/" to isolate the NLB name
			nameParts := strings.Split(parts[1], "/")
			return nameParts[0] // Return the NLB name
		}
	}
	return inID
}

// checkNotFoundError reports whether err means "this resource does not exist in the CSP".
//
// CONTRACT FOR DRIVER AUTHORS: when a resource is absent, a driver MUST return an
// error whose message contains "not found" or "not exist" (spaces and case are
// ignored here). Delete and List flows in common-runtime depend on it:
//   - DeleteXXX() polls GetXXX() until the resource is gone from the CSP and ends
//     the wait on this check. A message it cannot recognize turns a successful
//     deletion into an error and leaves a stale IID in the meta DB.
//   - ListXXX() degrades to a stub IID instead of failing the whole listing.
// callDriver calls a driver function and turns a panic inside it into an error.
// List APIs run without resource locks, so drivers can see half-built or half-deleted CSP
// resources (e.g. a terminating VM without NICs) and may dereference a missing field.
// Several List paths call drivers in their own goroutines, which Echo's Recover middleware
// does not cover, so a driver panic there would otherwise crash the whole server.
func callDriver[T any](what string, f func() (T, error)) (ret T, err error) {
	defer func() {
		if r := recover(); r != nil {
			var zero T
			ret = zero
			err = fmt.Errorf("%s: driver panic: %v", what, r)
			cblog.Errorf("%v\n%s", err, debug.Stack())
		}
	}()
	return f()
}

func checkNotFoundError(err error) bool {
	msg := err.Error()
	msg = strings.ReplaceAll(msg, " ", "")
	msg = strings.ToLower(msg)

	return strings.Contains(msg, "notexist") || strings.Contains(msg, "notfound") ||
		strings.Contains(msg, "failedtofind") || strings.Contains(msg, "failedtogetthevm") ||
		strings.Contains(msg, "noresult") || strings.Contains(msg, "isundefined") ||
		strings.Contains(msg, "cannotbefound") || // e.g. IBM: "The load balancer with ID '...' cannot be found."
		strings.Contains(msg, "couldnotbefound") // e.g. IBM IKS: "The specified cluster could not be found."
}

func getUserIIDList(iidInfoList []*iidm.IIDInfo) []*cres.IID {
	iidList := []*cres.IID{}
	for _, iidInfo := range iidInfoList {
		userIId := getUserIID(iidInfo.IId)
		iidList = append(iidList, &userIId)
	}
	return iidList
}

// Get driverSystemId from SpiderIID
func getDriverSystemId(spiderIId cres.IID) string {
	// if AWS NLB's SystmeId,
	//     ex) arn:aws:elasticloadbalancing:us-east-2:635484366616:loadbalancer/net/spider-nl-cangp8aba5o2pi8oa7o0/1dee7370037afd6d
	strArray := strings.Split(spiderIId.SystemId, ":")
	systemId := strings.ReplaceAll(spiderIId.SystemId, strArray[0]+":", "")
	return systemId
}

// Get driverIID from SpiderIID
func getDriverIID(spiderIId cres.IID) cres.IID {
	// if AWS NLB's SystmeId,
	//     ex) arn:aws:elasticloadbalancing:us-east-2:635484366616:loadbalancer/net/spider-nl-cangp8aba5o2pi8oa7o0/1dee7370037afd6d
	strArray := strings.Split(spiderIId.SystemId, ":")
	systemId := strings.ReplaceAll(spiderIId.SystemId, strArray[0]+":", "")
	driverIId := cres.IID{NameId: strArray[0], SystemId: systemId}
	return driverIId
}

// make a DriverIID from NameId and SystemId
func makeDriverIID(NameId string, SystemId string) cres.IID {
	// if AWS NLB's SystmeId,
	//     ex) arn:aws:elasticloadbalancing:us-east-2:635484366616:loadbalancer/net/spider-nl-cangp8aba5o2pi8oa7o0/1dee7370037afd6d
	strArray := strings.Split(SystemId, ":")
	systemId := strings.ReplaceAll(SystemId, strArray[0]+":", "")
	driverIId := cres.IID{NameId: strArray[0], SystemId: systemId}
	return driverIId
}

// Get userIID from SpiderIID
func getUserIID(spiderIId cres.IID) cres.IID {
	// if AWS NLB's SystmeId,
	//     ex) arn:aws:elasticloadbalancing:us-east-2:635484366616:loadbalancer/net/spider-nl-cangp8aba5o2pi8oa7o0/1dee7370037afd6d
	strArray := strings.Split(spiderIId.SystemId, ":")
	userIId := cres.IID{NameId: spiderIId.NameId, SystemId: strings.ReplaceAll(spiderIId.SystemId, strArray[0]+":", "")}
	return userIId
}

// make a UserIID from NameId and SystemId
func makeUserIID(NameId string, SystemId string) cres.IID {
	// if AWS NLB's SystmeId,
	//     ex) arn:aws:elasticloadbalancing:us-east-2:635484366616:loadbalancer/net/spider-nl-cangp8aba5o2pi8oa7o0/1dee7370037afd6d
	strArray := strings.Split(SystemId, ":")
	userIId := cres.IID{NameId: NameId, SystemId: strings.ReplaceAll(SystemId, strArray[0]+":", "")}
	return userIId
}

//======================== Common Handling

// UnregisterResource API does not delete the real resource.
// This API just unregister the resource from Spider.
// (1) check exist(NameID)
// (2) delete SpiderIID
func UnregisterResource(connectionName string, rsType string, nameId string) (bool, error) {
	cblog.Info("call UnregisterResource()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	nameId, err = EmptyCheckAndTrim("nameId", nameId)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	switch rsType {
	case VPC, SUBNET:
		vpcSPLock.Lock(connectionName, nameId)
		defer vpcSPLock.Unlock(connectionName, nameId)
	case SG:
		sgSPLock.Lock(connectionName, nameId)
		defer sgSPLock.Unlock(connectionName, nameId)
	case KEY:
		keySPLock.Lock(connectionName, nameId)
		defer keySPLock.Unlock(connectionName, nameId)
	case VM:
		vmSPLock.Lock(connectionName, nameId)
		defer vmSPLock.Unlock(connectionName, nameId)
	case NLB:
		nlbSPLock.Lock(connectionName, nameId)
		defer nlbSPLock.Unlock(connectionName, nameId)
	case DISK:
		diskSPLock.Lock(connectionName, nameId)
		defer diskSPLock.Unlock(connectionName, nameId)
	case MYIMAGE:
		myImageSPLock.Lock(connectionName, nameId)
		defer myImageSPLock.Unlock(connectionName, nameId)
	case CLUSTER:
		clusterSPLock.Lock(connectionName, nameId)
		defer clusterSPLock.Unlock(connectionName, nameId)
	case FILESYSTEM:
		fsSPLock.Lock(connectionName, nameId)
		defer fsSPLock.Unlock(connectionName, nameId)
	case RDBMS:
		rdbmsSPLock.Lock(connectionName, nameId)
		defer rdbmsSPLock.Unlock(connectionName, nameId)
	case PUBLICIP:
		publicipSPLock.Lock(connectionName, nameId)
		defer publicipSPLock.Unlock(connectionName, nameId)
	case NIC:
		nicSPLock.Lock(connectionName, nameId)
		defer nicSPLock.Unlock(connectionName, nameId)
	default:
		return false, fmt.Errorf(rsType + " is not supported Resource!!")
	}

	// reject while a VM/RDBMS/Cluster being created refers to it (see InUseRegistry.go)
	inUseKind := map[string]string{VPC: inUseVPC, SG: inUseSG, KEY: inUseKey}[rsType]
	if inUseKind != "" {
		if err := checkNotInUse(connectionName, inUseKind, nameId, nameId); err != nil {
			cblog.Error(err)
			return false, err
		}
	}

	// reject while the cluster is being deleted (DeleteCluster releases the lock while waiting)
	if rsType == CLUSTER {
		if err := checkClusterNotDeleting(connectionName, nameId); err != nil {
			cblog.Error(err)
			return false, err
		}
	}

	// check existence(UserID) and unregister it from metadb
	switch rsType {
	case VPC:
		var iidInfoList []*VPCIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			_, err := getAuthIIDInfo(&iidInfoList, nameId)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
				} else {
					cblog.Error(err)
					return false, err
				}
			}
			_, err = infostore.DeleteByCondition(&VPCIIDInfo{}, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}

			// unregister Subnets of this VPC
			_, err = infostore.DeleteByCondition(&SubnetIIDInfo{}, OWNER_VPC_NAME_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
		} else {
			err := infostore.ListByConditions(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			if len(iidInfoList) <= 0 {
				return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
			}

			_, err = infostore.DeleteByConditions(&VPCIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}

			// unregister Subnets of this VPC
			_, err = infostore.DeleteByConditions(&SubnetIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, OWNER_VPC_NAME_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
		}
		return true, nil

		//// following resources are dependent on the VPC.
	case SG:
		var iidInfoList []*SGIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			_, err := getAuthIIDInfo(&iidInfoList, nameId)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
				} else {
					cblog.Error(err)
					return false, err
				}
			}
			for _, OneIIdInfo := range iidInfoList {
				if OneIIdInfo.NameId == nameId {
					_, err2 := infostore.DeleteByConditions(OneIIdInfo, NAME_ID_COLUMN, nameId, OWNER_VPC_NAME_COLUMN, OneIIdInfo.OwnerVPCName)
					if err2 != nil {
						cblog.Error(err2)
						return false, err2
					}
					return true, nil
				}
			}
		} else {
			err := infostore.ListByConditions(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			if len(iidInfoList) <= 0 {
				return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
			}
			for _, OneIIdInfo := range iidInfoList {
				if OneIIdInfo.NameId == nameId {
					_, err2 := infostore.DeleteBy3Conditions(OneIIdInfo, CONNECTION_NAME_COLUMN, connectionName,
						NAME_ID_COLUMN, nameId, OWNER_VPC_NAME_COLUMN, OneIIdInfo.OwnerVPCName)
					if err2 != nil {
						cblog.Error(err2)
						return false, err2
					}
					return true, nil
				}
			}
		}

	case KEY:
		var iidInfoList []*KeyIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			_, err := getAuthIIDInfo(&iidInfoList, nameId)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
				} else {
					cblog.Error(err)
					return false, err
				}
			}
			_, err = infostore.DeleteByCondition(&KeyIIDInfo{}, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
		} else {
			err := infostore.ListByConditions(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			if len(iidInfoList) <= 0 {
				return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
			}

			_, err = infostore.DeleteByConditions(&KeyIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
		}
		return true, nil

	case VM:
		var iidInfoList []*VMIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			_, err := getAuthIIDInfo(&iidInfoList, nameId)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
				} else {
					cblog.Error(err)
					return false, err
				}
			}
			_, err = infostore.DeleteByCondition(&VMIIDInfo{}, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
		} else {
			err := infostore.ListByConditions(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			if len(iidInfoList) <= 0 {
				return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
			}

			_, err = infostore.DeleteByConditions(&VMIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
		}
		return true, nil

	case DISK:
		var iidInfoList []*DiskIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			_, err := getAuthIIDInfo(&iidInfoList, nameId)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
				} else {
					cblog.Error(err)
					return false, err
				}
			}
			_, err = infostore.DeleteByCondition(&DiskIIDInfo{}, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
		} else {
			err := infostore.ListByConditions(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			if len(iidInfoList) <= 0 {
				return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
			}

			_, err = infostore.DeleteByConditions(&DiskIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
		}
		return true, nil

	case MYIMAGE:
		var iidInfoList []*MyImageIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			_, err := getAuthIIDInfo(&iidInfoList, nameId)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
				} else {
					cblog.Error(err)
					return false, err
				}
			}
			_, err = infostore.DeleteByCondition(&DiskIIDInfo{}, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
		} else {
			err := infostore.ListByConditions(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			if len(iidInfoList) <= 0 {
				return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
			}

			_, err = infostore.DeleteByConditions(&MyImageIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
		}
		return true, nil

	case NLB:
		var iidInfoList []*NLBIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			_, err := getAuthIIDInfo(&iidInfoList, nameId)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
				} else {
					cblog.Error(err)
					return false, err
				}
			}
			for _, OneIIdInfo := range iidInfoList {
				if OneIIdInfo.NameId == nameId {
					_, err2 := infostore.DeleteByConditions(OneIIdInfo, NAME_ID_COLUMN, nameId, OWNER_VPC_NAME_COLUMN, OneIIdInfo.OwnerVPCName)
					if err2 != nil {
						cblog.Error(err2)
						return false, err2
					}
					return true, nil
				}
			}
		} else {
			err := infostore.ListByConditions(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			if len(iidInfoList) <= 0 {
				return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
			}
			for _, OneIIdInfo := range iidInfoList {
				if OneIIdInfo.NameId == nameId {
					_, err2 := infostore.DeleteBy3Conditions(OneIIdInfo, CONNECTION_NAME_COLUMN, connectionName,
						NAME_ID_COLUMN, nameId, OWNER_VPC_NAME_COLUMN, OneIIdInfo.OwnerVPCName)
					if err2 != nil {
						cblog.Error(err2)
						return false, err2
					}
					return true, nil
				}
			}
		}

	case CLUSTER:
		var iidInfoList []*ClusterIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			_, err := getAuthIIDInfo(&iidInfoList, nameId)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
				} else {
					cblog.Error(err)
					return false, err
				}
			}
			for _, OneIIdInfo := range iidInfoList {
				if OneIIdInfo.NameId == nameId {
					_, err2 := infostore.DeleteByConditions(OneIIdInfo, NAME_ID_COLUMN, nameId, OWNER_VPC_NAME_COLUMN, OneIIdInfo.OwnerVPCName)
					if err2 != nil {
						cblog.Error(err2)
						return false, err2
					}
					if err := deleteNodeGroupIIDInfos(OneIIdInfo.ConnectionName, nameId); err != nil {
						return false, err
					}
					return true, nil
				}
			}
		} else {
			err := infostore.ListByConditions(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			if len(iidInfoList) <= 0 {
				return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
			}
			for _, OneIIdInfo := range iidInfoList {
				if OneIIdInfo.NameId == nameId {
					_, err2 := infostore.DeleteBy3Conditions(OneIIdInfo, CONNECTION_NAME_COLUMN, connectionName,
						NAME_ID_COLUMN, nameId, OWNER_VPC_NAME_COLUMN, OneIIdInfo.OwnerVPCName)
					if err2 != nil {
						cblog.Error(err2)
						return false, err2
					}
					if err := deleteNodeGroupIIDInfos(OneIIdInfo.ConnectionName, nameId); err != nil {
						return false, err
					}
					return true, nil
				}
			}
		}

	case RDBMS:
		var iidInfoList []*RDBMSIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			_, err := getAuthIIDInfo(&iidInfoList, nameId)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
				} else {
					cblog.Error(err)
					return false, err
				}
			}
			for _, OneIIdInfo := range iidInfoList {
				if OneIIdInfo.NameId == nameId {
					_, err2 := infostore.DeleteByConditions(OneIIdInfo, NAME_ID_COLUMN, nameId, OWNER_VPC_NAME_COLUMN, OneIIdInfo.OwnerVPCName)
					if err2 != nil {
						cblog.Error(err2)
						return false, err2
					}
					return true, nil
				}
			}
		} else {
			err := infostore.ListByConditions(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
			if err != nil {
				cblog.Error(err)
				return false, err
			}
			if len(iidInfoList) <= 0 {
				return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
			}
			for _, OneIIdInfo := range iidInfoList {
				if OneIIdInfo.NameId == nameId {
					_, err2 := infostore.DeleteBy3Conditions(OneIIdInfo, CONNECTION_NAME_COLUMN, connectionName,
						NAME_ID_COLUMN, nameId, OWNER_VPC_NAME_COLUMN, OneIIdInfo.OwnerVPCName)
					if err2 != nil {
						cblog.Error(err2)
						return false, err2
					}
					return true, nil
				}
			}
		}

	case PUBLICIP:
		return unregisterFirstIIDInfo(connectionName, rsType, nameId, &PublicIPIIDInfo{})
	case NIC:
		return unregisterFirstIIDInfo(connectionName, rsType, nameId, &NICIIDInfo{})

	default:
		return false, fmt.Errorf(rsType + " is not supported Resource!!")
	}

	return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
}

// unregisterFirstIIDInfo removes the metadb entry of a resource without an owner VPC (PublicIP, NIC).
// It follows the same name scope as their Register/Create: global NameId in PERMISSION_BASED_CONTROL_MODE,
// (connection, NameId) otherwise.
func unregisterFirstIIDInfo(connectionName string, rsType string, nameId string, info interface{}) (bool, error) {
	var isExist bool
	var err error
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		isExist, err = infostore.HasByCondition(info, NAME_ID_COLUMN, nameId)
	} else {
		isExist, err = infostore.HasByConditions(info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
	}
	if err != nil {
		cblog.Error(err)
		return false, err
	}
	if !isExist {
		return false, fmt.Errorf("The %s '%s' does not exist!", RSTypeString(rsType), nameId)
	}

	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		_, err = infostore.DeleteByCondition(info, NAME_ID_COLUMN, nameId)
	} else {
		_, err = infostore.DeleteByConditions(info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameId)
	}
	if err != nil {
		cblog.Error(err)
		return false, err
	}
	return true, nil
}

// list all Resources for management
// (1) get IID:list
// (2) get CSP:list
// (3) filtering CSP-list by IID-list
// (4) make MappedList, OnlySpiderList, OnlyCSPList
func ListAllResource(connectionName string, rsType string) (AllResourceList, error) {
	cblog.Info("call ListAllResource()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return AllResourceList{}, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		return AllResourceList{}, err
	}

	var handler interface{}

	switch rsType {
	case VPC:
		handler, err = cldConn.CreateVPCHandler()
	case SG:
		handler, err = cldConn.CreateSecurityHandler()
	case KEY:
		handler, err = cldConn.CreateKeyPairHandler()
	case VM:
		handler, err = cldConn.CreateVMHandler()
	case NLB:
		handler, err = cldConn.CreateNLBHandler()
	case DISK:
		handler, err = cldConn.CreateDiskHandler()
	case MYIMAGE:
		handler, err = cldConn.CreateMyImageHandler()
	case CLUSTER:
		handler, err = cldConn.CreateClusterHandler()
	case RDBMS:
		handler, err = cldConn.CreateRDBMSHandler()
	case PUBLICIP:
		handler, err = cldConn.CreatePublicIPHandler()
	case NIC:
		handler, err = cldConn.CreateNICHandler()
	default:
		return AllResourceList{}, fmt.Errorf(rsType + " is not supported Resource!!")
	}
	if err != nil {
		return AllResourceList{}, err
	}

	var allResList AllResourceList

	// (1) get IID:list from metadb
	iidList := []*cres.IID{}
	switch rsType {
	case VPC:
		var iidInfoList []*VPCIIDInfo
		err := infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}
	case KEY:
		var iidInfoList []*KeyIIDInfo
		err := infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}
	case VM:
		var iidInfoList []*VMIIDInfo
		err := infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}
	case DISK:
		var iidInfoList []*DiskIIDInfo
		err := infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}
	case MYIMAGE:
		var iidInfoList []*MyImageIIDInfo
		err := infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}
	case SG:
		var iidInfoList []*SGIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}
	case NLB:
		var iidInfoList []*NLBIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}
	case CLUSTER:
		var iidInfoList []*ClusterIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}
	case RDBMS:
		var iidInfoList []*RDBMSIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}

	case PUBLICIP:
		var iidInfoList []*PublicIPIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}
	case NIC:
		var iidInfoList []*NICIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range iidInfoList {
			iid := makeUserIID(info.NameId, info.SystemId)
			iidList = append(iidList, &iid)
		}
	default:
		return AllResourceList{}, fmt.Errorf(rsType + " is not supported Resource!!")
	}

	// if iidInfoList is empty, OnlySpiderList is empty.
	if iidList == nil || len(iidList) <= 0 {
		emptyIIDInfoList := []*cres.IID{}
		allResList.AllList.MappedList = emptyIIDInfoList
		allResList.AllList.OnlySpiderList = emptyIIDInfoList
	}

	// (2) get IID:list from CSP
	iidCSPList := []*cres.IID{}
	switch rsType {
	case VPC:
		infoList, err := handler.(cres.VPCHandler).ListVPC()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		if infoList != nil {
			for _, info := range infoList {
				iidCSPList = append(iidCSPList, &info.IId)
			}
		}
	case SG:
		infoList, err := handler.(cres.SecurityHandler).ListSecurity()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		if infoList != nil {
			for _, info := range infoList {
				iidCSPList = append(iidCSPList, &info.IId)
			}
		}
	case KEY:
		infoList, err := handler.(cres.KeyPairHandler).ListKey()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		if infoList != nil {
			for _, info := range infoList {
				iidCSPList = append(iidCSPList, &info.IId)
			}
		}
	case VM:
		infoList, err := handler.(cres.VMHandler).ListVM()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		if infoList != nil {
			for _, info := range infoList {
				iidCSPList = append(iidCSPList, &info.IId)
			}
		}
	case NLB:
		infoList, err := handler.(cres.NLBHandler).ListNLB()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		if infoList != nil {
			for _, info := range infoList {
				iidCSPList = append(iidCSPList, &info.IId)
			}
		}
	case DISK:
		infoList, err := handler.(cres.DiskHandler).ListDisk()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		if infoList != nil {
			for _, info := range infoList {
				iidCSPList = append(iidCSPList, &info.IId)
			}
		}
	case MYIMAGE:
		infoList, err := handler.(cres.MyImageHandler).ListMyImage()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		if infoList != nil {
			for _, info := range infoList {
				iidCSPList = append(iidCSPList, &info.IId)
			}
		}
	case CLUSTER:
		infoList, err := handler.(cres.ClusterHandler).ListCluster()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		if infoList != nil {
			for _, info := range infoList {
				iidCSPList = append(iidCSPList, &info.IId)
			}
		}
	case RDBMS:
		infoList, err := handler.(cres.RDBMSHandler).ListRDBMS()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		if infoList != nil {
			for _, info := range infoList {
				iidCSPList = append(iidCSPList, &info.IId)
			}
		}

	case PUBLICIP:
		infoList, err := handler.(cres.PublicIPHandler).ListPublicIP()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range infoList {
			iidCSPList = append(iidCSPList, &info.IId)
		}
	case NIC:
		infoList, err := handler.(cres.NICHandler).ListNIC()
		if err != nil {
			cblog.Error(err)
			return AllResourceList{}, err
		}
		for _, info := range infoList {
			iidCSPList = append(iidCSPList, &info.IId)
		}
	default:
		return AllResourceList{}, fmt.Errorf(rsType + " is not supported Resource!!")
	}

	if iidCSPList == nil || len(iidCSPList) <= 0 {
		// if iidCSPList is empty, iidInfoList is empty => all list is empty <-------------- (1)
		if iidList == nil || len(iidList) <= 0 {
			emptyIIDInfoList := []*cres.IID{}
			allResList.AllList.OnlyCSPList = emptyIIDInfoList

			return allResList, nil
		} else { // iidCSPList is empty and iidInfoList has value => only OnlySpiderList <--(2)
			emptyIIDInfoList := []*cres.IID{}
			allResList.AllList.MappedList = emptyIIDInfoList
			allResList.AllList.OnlyCSPList = emptyIIDInfoList
			allResList.AllList.OnlySpiderList = iidList

			return allResList, nil
		}
	}

	// iidInfoList is empty, iidCSPList has values => only OnlyCSPList <--------------------------(3)
	if iidList == nil || len(iidList) <= 0 {
		OnlyCSPList := []*cres.IID{}
		for _, iid := range iidCSPList {
			OnlyCSPList = append(OnlyCSPList, iid)
		}
		allResList.AllList.OnlyCSPList = OnlyCSPList

		return allResList, nil
	}

	////// iidInfoList has values, iidCSPList has values  <----------------------------------(4)
	// (3) filtering CSP-list by IID-list
	MappedList := []*cres.IID{}
	OnlySpiderList := []*cres.IID{}
	for _, userIId := range iidList { // iidList has already userIId
		exist := false
		for _, iid := range iidCSPList {
			if userIId.SystemId == iid.SystemId {
				MappedList = append(MappedList, userIId)
				exist = true
			}
		}
		if !exist {
			OnlySpiderList = append(OnlySpiderList, userIId)
		}
	}

	allResList.AllList.MappedList = MappedList
	allResList.AllList.OnlySpiderList = OnlySpiderList

	OnlyCSPList := []*cres.IID{}
	for _, iid := range iidCSPList {
		if MappedList == nil || len(MappedList) <= 0 {
			//userIId := getUserIID(*iid)
			OnlyCSPList = append(OnlyCSPList, iid)
		} else {
			isMapped := false
			for _, mappedInfo := range MappedList {
				if iid.SystemId == mappedInfo.SystemId {
					isMapped = true
				}
			}
			if isMapped == false {
				// userIId := getUserIID(*iid)
				OnlyCSPList = append(OnlyCSPList, iid)
			}
		}
	}
	allResList.AllList.OnlyCSPList = OnlyCSPList

	return allResList, nil
}

func ListAllResourceInfo(connectionName string, rsType cres.RSType) (AllResourceInfoList, error) {
	cblog.Info("call ListAllResourceInfo()")

	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return AllResourceInfoList{}, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		return AllResourceInfoList{}, err
	}

	var handler interface{}
	switch rsType {
	case cres.VPC:
		handler, err = cldConn.CreateVPCHandler()
	case cres.SG:
		handler, err = cldConn.CreateSecurityHandler()
	case cres.KEY:
		handler, err = cldConn.CreateKeyPairHandler()
	case cres.VM:
		handler, err = cldConn.CreateVMHandler()
	case cres.NLB:
		handler, err = cldConn.CreateNLBHandler()
	case cres.DISK:
		handler, err = cldConn.CreateDiskHandler()
	case cres.MYIMAGE:
		handler, err = cldConn.CreateMyImageHandler()
	case cres.CLUSTER:
		handler, err = cldConn.CreateClusterHandler()
	case cres.RDBMS:
		handler, err = cldConn.CreateRDBMSHandler()
	case cres.PUBLICIP:
		handler, err = cldConn.CreatePublicIPHandler()
	case cres.NIC:
		handler, err = cldConn.CreateNICHandler()
	default:
		return AllResourceInfoList{}, fmt.Errorf("%s is not a supported resource type", rsType)
	}
	if err != nil {
		return AllResourceInfoList{}, err
	}

	var allResInfoList AllResourceInfoList
	allResInfoList.ResourceType = rsType

	iidList := []*cres.IID{}
	err = fetchIIDList(connectionName, rsType, &iidList)
	if err != nil {
		return AllResourceInfoList{}, err
	}

	infoList, err := fetchResourceInfoList(handler, rsType)
	if err != nil {
		return AllResourceInfoList{}, err
	}

	if len(iidList) == 0 && len(infoList) == 0 {
		return allResInfoList, nil
	}

	MappedInfoList, OnlySpiderList, OnlyCSPInfoList := classifyResourceLists(rsType, iidList, infoList)
	allResInfoList.AllListInfo.MappedInfoList = MappedInfoList
	allResInfoList.AllListInfo.OnlySpiderList = OnlySpiderList
	allResInfoList.AllListInfo.OnlyCSPInfoList = OnlyCSPInfoList

	return allResInfoList, nil
}

func fetchIIDList(connectionName string, rsType cres.RSType, iidList *[]*cres.IID) error {
	var err error

	switch rsType {
	case cres.VPC:
		var iidInfoList []*VPCIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	case cres.SG:
		var iidInfoList []*SGIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	case cres.KEY:
		var iidInfoList []*KeyIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	case cres.VM:
		var iidInfoList []*VMIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	case cres.NLB:
		var iidInfoList []*NLBIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	case cres.DISK:
		var iidInfoList []*DiskIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	case cres.MYIMAGE:
		var iidInfoList []*MyImageIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	case cres.CLUSTER:
		var iidInfoList []*ClusterIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	case cres.RDBMS:
		var iidInfoList []*RDBMSIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	case cres.PUBLICIP:
		var iidInfoList []*PublicIPIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	case cres.NIC:
		var iidInfoList []*NICIIDInfo
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		for _, info := range iidInfoList {
			*iidList = append(*iidList, &cres.IID{NameId: info.NameId, SystemId: info.SystemId})
		}
	default:
		return fmt.Errorf("%s is not a supported resource type", rsType)
	}

	return err
}

func fetchResourceInfoList(handler interface{}, rsType cres.RSType) ([]interface{}, error) {
	switch rsType {
	case cres.VPC:
		infoList, err := handler.(cres.VPCHandler).ListVPC()
		return convertToInterfaceSlice(infoList), err
	case cres.SG:
		infoList, err := handler.(cres.SecurityHandler).ListSecurity()
		return convertToInterfaceSlice(infoList), err
	case cres.KEY:
		infoList, err := handler.(cres.KeyPairHandler).ListKey()
		return convertToInterfaceSlice(infoList), err
	case cres.VM:
		infoList, err := handler.(cres.VMHandler).ListVM()
		for _, info := range infoList {
			cres.FillVMRootDiskSize(info)
		}
		return convertToInterfaceSlice(infoList), err
	case cres.NLB:
		infoList, err := handler.(cres.NLBHandler).ListNLB()
		return convertToInterfaceSlice(infoList), err
	case cres.DISK:
		infoList, err := handler.(cres.DiskHandler).ListDisk()
		return convertToInterfaceSlice(infoList), err
	case cres.MYIMAGE:
		infoList, err := handler.(cres.MyImageHandler).ListMyImage()
		return convertToInterfaceSlice(infoList), err
	case cres.CLUSTER:
		infoList, err := handler.(cres.ClusterHandler).ListCluster()
		return convertToInterfaceSlice(infoList), err
	case cres.RDBMS:
		infoList, err := handler.(cres.RDBMSHandler).ListRDBMS()
		// This bypasses RDBMSManager.go's own ListRDBMS/GetRDBMS (used by ListAllRDBMSInfo
		// instead), so the same master-credential redaction has to be repeated here.
		for _, info := range infoList {
			redactRDBMSMasterCredentials(info)
			cres.FillRDBMSStorageSize(info)
		}
		return convertToInterfaceSlice(infoList), err
	case cres.PUBLICIP:
		infoList, err := handler.(cres.PublicIPHandler).ListPublicIP()
		return convertToInterfaceSlice(infoList), err
	case cres.NIC:
		infoList, err := handler.(cres.NICHandler).ListNIC()
		return convertToInterfaceSlice(infoList), err
	default:
		return nil, fmt.Errorf("%s is not a supported resource type", rsType)
	}
}

func convertToInterfaceSlice[T any](items []*T) []interface{} {
	result := make([]interface{}, len(items))
	for i, item := range items {
		result[i] = item
	}
	return result
}

func classifyResourceLists(rsType cres.RSType, iidList []*cres.IID, infoList []interface{}) ([]interface{}, []*cres.IID, []interface{}) {
	MappedInfoList := []interface{}{}
	OnlySpiderList := []*cres.IID{}
	OnlyCSPInfoList := []interface{}{}

	for _, iid := range iidList {
		found := false
		for _, info := range infoList {
			if resourceInfoMatchesIID(info, getDriverSystemId(*iid)) {
				MappedInfoList = append(MappedInfoList, info)
				found = true
				break
			}
		}
		if !found {
			OnlySpiderList = append(OnlySpiderList, iid)
		}
	}

	for _, info := range infoList {
		if !resourceInfoInMappedList(rsType, info, MappedInfoList) {
			OnlyCSPInfoList = append(OnlyCSPInfoList, info)
		}
	}

	return MappedInfoList, OnlySpiderList, OnlyCSPInfoList
}

func resourceInfoMatchesIID(info interface{}, driverSystemId string) bool {
	switch v := info.(type) {
	case *cres.VPCInfo:
		return v.IId.SystemId == driverSystemId
	case *cres.SecurityInfo:
		return v.IId.SystemId == driverSystemId
	case *cres.KeyPairInfo:
		return v.IId.SystemId == driverSystemId
	case *cres.VMInfo:
		return v.IId.SystemId == driverSystemId
	case *cres.NLBInfo:
		return v.IId.SystemId == driverSystemId
	case *cres.DiskInfo:
		return v.IId.SystemId == driverSystemId
	case *cres.MyImageInfo:
		return v.IId.SystemId == driverSystemId
	case *cres.ClusterInfo:
		return v.IId.SystemId == driverSystemId
	case *cres.RDBMSInfo:
		return v.IId.SystemId == driverSystemId
	case *cres.PublicIPInfo:
		return v.IId.SystemId == driverSystemId
	case *cres.NICInfo:
		return v.IId.SystemId == driverSystemId
	default:
		return false
	}
}

func resourceInfoInMappedList(rsType cres.RSType, info interface{}, mappedList []interface{}) bool {
	for _, mappedInfo := range mappedList {
		switch rsType {
		case cres.VPC:
			if mapped, ok := mappedInfo.(*cres.VPCInfo); ok && mapped.IId.SystemId == info.(*cres.VPCInfo).IId.SystemId {
				return true
			}
		case cres.SG:
			if mapped, ok := mappedInfo.(*cres.SecurityInfo); ok && mapped.IId.SystemId == info.(*cres.SecurityInfo).IId.SystemId {
				return true
			}
		case cres.KEY:
			if mapped, ok := mappedInfo.(*cres.KeyPairInfo); ok && mapped.IId.SystemId == info.(*cres.KeyPairInfo).IId.SystemId {
				return true
			}
		case cres.VM:
			if mapped, ok := mappedInfo.(*cres.VMInfo); ok && mapped.IId.SystemId == info.(*cres.VMInfo).IId.SystemId {
				return true
			}
		case cres.NLB:
			if mapped, ok := mappedInfo.(*cres.NLBInfo); ok && mapped.IId.SystemId == info.(*cres.NLBInfo).IId.SystemId {
				return true
			}
		case cres.DISK:
			if mapped, ok := mappedInfo.(*cres.DiskInfo); ok && mapped.IId.SystemId == info.(*cres.DiskInfo).IId.SystemId {
				return true
			}
		case cres.MYIMAGE:
			if mapped, ok := mappedInfo.(*cres.MyImageInfo); ok && mapped.IId.SystemId == info.(*cres.MyImageInfo).IId.SystemId {
				return true
			}
		case cres.CLUSTER:
			if mapped, ok := mappedInfo.(*cres.ClusterInfo); ok && mapped.IId.SystemId == info.(*cres.ClusterInfo).IId.SystemId {
				return true
			}
		case cres.RDBMS:
			if mapped, ok := mappedInfo.(*cres.RDBMSInfo); ok && mapped.IId.SystemId == info.(*cres.RDBMSInfo).IId.SystemId {
				return true
			}
		case cres.PUBLICIP:
			if mapped, ok := mappedInfo.(*cres.PublicIPInfo); ok && mapped.IId.SystemId == info.(*cres.PublicIPInfo).IId.SystemId {
				return true
			}
		case cres.NIC:
			if mapped, ok := mappedInfo.(*cres.NICInfo); ok && mapped.IId.SystemId == info.(*cres.NICInfo).IId.SystemId {
				return true
			}
		default:
			continue
		}
	}
	return false
}

// delete CSP's Resource(SystemId)
func DeleteCSPResource(connectionName string, rsType string, systemID string) (bool, cres.VMStatus, error) {
	cblog.Info("call DeleteCSPResource()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return false, "", err
	}

	systemID, err = EmptyCheckAndTrim("systemID", systemID)
	if err != nil {
		cblog.Error(err)
		return false, "", err
	}

	var cldConn icon.CloudConnection
	zoneId := ""
	switch rsType {
	case DISK: // Zone-Level Control Resource(ex. Disk)
		// (1) get IID(SystemId)
		var iidInfo DiskIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			var iidInfoList []*DiskIIDInfo
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return false, "", err
			}
			_, err := getAuthIIDInfoBySystemIdContain(&iidInfoList, systemID)
			if err != nil {
				if strings.Contains(err.Error(), "not found") {
					// if not exist, find Owner ZoneId
					zoneId, err = findDiskOwnerZoneId(connectionName, systemID)
					if err != nil {
						cblog.Error(err)
						return false, "", err
					}

				} else {
					cblog.Error(err)
					return false, "", err
				}
			}
		} else {
			err = infostore.GetByConditionAndContain(&iidInfo, CONNECTION_NAME_COLUMN, connectionName, SYSTEM_ID_COLUMN, systemID)
			if err != nil {
				if strings.Contains(err.Error(), "not exist") {
					// if not exist, find Owner ZoneId
					zoneId, err = findDiskOwnerZoneId(connectionName, systemID)
					if err != nil {
						cblog.Error(err)
						return false, "", err
					}

				} else {
					cblog.Error(err)
					return false, "", err
				}
			} else {
				zoneId = iidInfo.ZoneId
			}
		}

		cldConn, err = ccm.GetZoneLevelCloudConnection(connectionName, zoneId)

	default:
		cldConn, err = ccm.GetCloudConnection(connectionName)
	}
	if err != nil {
		cblog.Error(err)
		return false, "", err
	}

	var handler interface{}

	switch rsType {
	case VPC:
		handler, err = cldConn.CreateVPCHandler()
	case SG:
		handler, err = cldConn.CreateSecurityHandler()
	case KEY:
		handler, err = cldConn.CreateKeyPairHandler()
	case VM:
		handler, err = cldConn.CreateVMHandler()
	case NLB:
		handler, err = cldConn.CreateNLBHandler()
	case DISK:
		handler, err = cldConn.CreateDiskHandler()
	case MYIMAGE:
		handler, err = cldConn.CreateMyImageHandler()
	case CLUSTER:
		handler, err = cldConn.CreateClusterHandler()
	case RDBMS:
		handler, err = cldConn.CreateRDBMSHandler()
	case PUBLICIP:
		handler, err = cldConn.CreatePublicIPHandler()
	case NIC:
		handler, err = cldConn.CreateNICHandler()
	default:
		return false, "", fmt.Errorf(rsType + " is not supported Resource!!")
	}
	if err != nil {
		cblog.Error(err)
		return false, "", err
	}

	iid := cres.IID{getMSShortID(systemID), getMSShortID(systemID)}

	// delete CSP's Resource(SystemId)
	result := false
	var vmStatus cres.VMStatus
	switch rsType {
	case VPC:
		result, err = handler.(cres.VPCHandler).DeleteVPC(iid)
		if err != nil {
			cblog.Error(err)
			return false, "", err
		}
	case SG:
		result, err = handler.(cres.SecurityHandler).DeleteSecurity(iid)
		if err != nil {
			cblog.Error(err)
			return false, "", err
		}
	case KEY:
		result, err = handler.(cres.KeyPairHandler).DeleteKey(iid)
		if err != nil {
			cblog.Error(err)
			return false, "", err
		}
	case VM:
		vmStatus, err = handler.(cres.VMHandler).TerminateVM(iid)
		if err != nil {
			cblog.Error(err)
			return false, vmStatus, err
		}
	case NLB:
		result, err = handler.(cres.NLBHandler).DeleteNLB(iid)
		if err != nil {
			cblog.Error(err)
			return false, "", err
		}
	case DISK:
		result, err = handler.(cres.DiskHandler).DeleteDisk(iid)
		if err != nil {
			cblog.Error(err)
			return false, "", err
		}
	case MYIMAGE:
		result, err = handler.(cres.MyImageHandler).DeleteMyImage(iid)
		if err != nil {
			cblog.Error(err)
			return false, "", err
		}
	case CLUSTER:
		result, err = handler.(cres.ClusterHandler).DeleteCluster(iid)
		if err != nil {
			cblog.Error(err)
			return false, "", err
		}
	case RDBMS:
		result, err = handler.(cres.RDBMSHandler).DeleteRDBMS(iid)
		if err != nil {
			cblog.Error(err)
			return false, "", err
		}

	case PUBLICIP:
		result, err = handler.(cres.PublicIPHandler).DeletePublicIP(iid)
		if err != nil {
			cblog.Error(err)
			return false, "", err
		}
	case NIC:
		result, err = handler.(cres.NICHandler).DeleteNIC(iid)
		if err != nil {
			cblog.Error(err)
			return false, "", err
		}
	default:
		return false, "", fmt.Errorf(rsType + " is not supported Resource!!")
	}

	if rsType != VM {
		if !result {
			return result, "", nil
		}
	}

	if rsType == VM {
		return result, vmStatus, nil
	} else {
		return result, "", nil
	}
}

func findDiskOwnerZoneId(connectionName string, systemID string) (string, error) {
	regionName, _, err := ccm.GetRegionNameByConnectionName(connectionName)
	if err != nil {
		cblog.Error(err)
		return "", err
	}

	// Get current Region Info with ZoneList
	regionZoneInfo, err := GetRegionZone(connectionName, regionName)
	if err != nil {
		cblog.Error(err)
		return "", err
	}

	// find Owner ZoneId in all Zones
	for _, zoneInfo := range regionZoneInfo.ZoneList {
		cldConn, err := ccm.GetZoneLevelCloudConnection(connectionName, zoneInfo.Name)
		if err != nil {
			cblog.Error(err)
			return "", err
		}

		handler, err := cldConn.CreateDiskHandler()
		if err != nil {
			cblog.Error(err)
			return "", err
		}

		// (2) get resource(SystemId)
		_, err = handler.GetDisk(getDriverIID(cres.IID{NameId: systemID, SystemId: systemID}))
		if err != nil {
			cblog.Info(err)
			continue // for loop
		}
		return zoneInfo.Name, nil
	}
	return "", fmt.Errorf("The '%s' does not exist in %s(%s)", systemID, connectionName, regionName)
}

// Get Json string of CSP's Resource(SystemId) Info
func GetCSPResourceInfo(connectionName string, rsType string, systemID string) ([]byte, error) {
	cblog.Info("call GetCSPResourceInfo()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	systemID, err = EmptyCheckAndTrim("systemID", systemID)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	var cldConn icon.CloudConnection
	zoneId := ""
	switch rsType {
	case VM: // Zone-Level Control Resource(ex. VM)
		// (1) get IID(SystemId)
		var iidInfo VMIIDInfo
		err = infostore.GetByConditionAndContain(&iidInfo, CONNECTION_NAME_COLUMN, connectionName, SYSTEM_ID_COLUMN, systemID)
		if err != nil {
			cblog.Error(err)
			return nil, err
		} else {
			zoneId = iidInfo.ZoneId
		}
		cldConn, err = ccm.GetZoneLevelCloudConnection(connectionName, zoneId)

	case DISK: // Zone-Level Control Resource(ex. Disk)
		// (1) get IID(SystemId)
		var iidInfo DiskIIDInfo
		err = infostore.GetByConditionAndContain(&iidInfo, CONNECTION_NAME_COLUMN, connectionName, SYSTEM_ID_COLUMN, systemID)
		if err != nil {
			if strings.Contains(err.Error(), "not exist") {
				// if not exist, find Owner ZoneId
				zoneId, err = findDiskOwnerZoneId(connectionName, systemID)
				if err != nil {
					cblog.Error(err)
					return nil, err
				}

			} else {
				cblog.Error(err)
				return nil, err
			}
		} else {
			zoneId = iidInfo.ZoneId
		}

		cldConn, err = ccm.GetZoneLevelCloudConnection(connectionName, zoneId)

	default:
		cldConn, err = ccm.GetCloudConnection(connectionName)
	}
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	var handler interface{}

	switch rsType {
	case VPC:
		handler, err = cldConn.CreateVPCHandler()
	case SG:
		handler, err = cldConn.CreateSecurityHandler()
	case KEY:
		handler, err = cldConn.CreateKeyPairHandler()
	case VM:
		handler, err = cldConn.CreateVMHandler()
	case NLB:
		handler, err = cldConn.CreateNLBHandler()
	case DISK:
		handler, err = cldConn.CreateDiskHandler()
	case MYIMAGE:
		handler, err = cldConn.CreateMyImageHandler()
	case CLUSTER:
		handler, err = cldConn.CreateClusterHandler()
	case RDBMS:
		handler, err = cldConn.CreateRDBMSHandler()
	case PUBLICIP:
		handler, err = cldConn.CreatePublicIPHandler()
	case NIC:
		handler, err = cldConn.CreateNICHandler()
	default:
		return nil, fmt.Errorf(rsType + " is not supported Resource!!")
	}
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	iid := cres.IID{getMSShortID(systemID), getMSShortID(systemID)}

	// Get CSP's Resource(SystemId)
	jsonResult := []byte{}
	switch rsType {
	case VPC:
		result, err := handler.(cres.VPCHandler).GetVPC(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		jsonResult, _ = json.Marshal(result)
	case SG:
		result, err := handler.(cres.SecurityHandler).GetSecurity(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		jsonResult, _ = json.Marshal(result)
	case KEY:
		result, err := handler.(cres.KeyPairHandler).GetKey(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		jsonResult, _ = json.Marshal(result)
	case VM:
		result, err := handler.(cres.VMHandler).GetVM(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		cres.FillVMRootDiskSize(&result)
		jsonResult, _ = json.Marshal(result)
	case NLB:
		result, err := handler.(cres.NLBHandler).GetNLB(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		jsonResult, _ = json.Marshal(result)
	case DISK:
		result, err := handler.(cres.DiskHandler).GetDisk(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		jsonResult, _ = json.Marshal(result)
	case MYIMAGE:
		result, err := handler.(cres.MyImageHandler).GetMyImage(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		jsonResult, _ = json.Marshal(result)
	case CLUSTER:
		result, err := handler.(cres.ClusterHandler).GetCluster(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		jsonResult, _ = json.Marshal(result)
	case RDBMS:
		result, err := handler.(cres.RDBMSHandler).GetRDBMS(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		cres.FillRDBMSStorageSize(&result)
		jsonResult, _ = json.Marshal(result)

	case PUBLICIP:
		result, err := handler.(cres.PublicIPHandler).GetPublicIP(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		jsonResult, _ = json.Marshal(result)
	case NIC:
		result, err := handler.(cres.NICHandler).GetNIC(iid)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		jsonResult, _ = json.Marshal(result)
	default:
		return nil, fmt.Errorf(rsType + " is not supported Resource!!")
	}

	//return string(jsonResult), nil
	return jsonResult, nil
}

// ================ get CSP Name
func GetCSPResourceName(connectionName string, rsType string, nameID string) (string, error) {
	cblog.Info("call GetCSPResourceName()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return "", err
	}

	nameID, err = EmptyCheckAndTrim("nameID", nameID)
	if err != nil {
		cblog.Error(err)
		return "", err
	}

	switch rsType {
	case VPC:
		// (1) get IID(NameId)
		var iid VPCIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		// (2) get DriverNameId and return it
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	case SG:
		// (1) get IID(NameId)
		var iid SGIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		// (2) get DriverNameId and return it
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	case KEY:
		// (1) get IID(NameId)
		var iid KeyIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		// (2) get DriverNameId and return it
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	case VM:
		// (1) get IID(NameId)
		var iid VMIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		// (2) get DriverNameId and return it
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	case NLB:
		// (1) get IID(NameId)
		var iid NLBIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		// (2) get DriverNameId and return it
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	case DISK:
		// (1) get IID(NameId)
		var iid DiskIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		// (2) get DriverNameId and return it
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	case MYIMAGE:
		// (1) get IID(NameId)
		var iid MyImageIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		// (2) get DriverNameId and return it
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	case CLUSTER:
		// (1) get IID(NameId)
		var iid ClusterIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		// (2) get DriverNameId and return it
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	case RDBMS:
		// (1) get IID(NameId)
		var iid RDBMSIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		// (2) get DriverNameId and return it
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	case PUBLICIP:
		var iid PublicIPIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	case NIC:
		var iid NICIIDInfo
		err = infostore.GetByConditions(&iid, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return "", err
		}
		return makeDriverIID(iid.NameId, iid.SystemId).NameId, nil
	default:
		return "", fmt.Errorf(rsType + " is not supported Resource!!")
	}
}

// DestroyedInfo represents the status of resource destruction in a connection
type DestroyedInfo struct {
	IsAllDestroyed bool                       `json:"IsAllDestroyed" validate:"required" example:"true"` // true: all destroyed, false: some remained
	DestroyedList  []*DeletedResourceInfoList `json:"DeletedAllListByResourceType" validate:"required"`  // List of resources deleted by type
}

// DeletedResourceInfoList represents information about deleted resources by type
type DeletedResourceInfoList struct {
	ResourceType          string               `json:"ResourceType" validate:"required" example:"VPC"`  // Resource type
	IsAllDeleted          bool                 `json:"IsAllDeleted" validate:"required" example:"true"` // true: all deleted, false: some remained
	DeletedIIDList        []*cres.IID          `json:"DeletedIIDList" validate:"required"`              // List of deleted resource IDs
	RemainedErrorInfoList []*RemainedErrorInfo `json:"RemainedErrorInfoList" validate:"required"`       // List of resources that failed to delete
}

// RemainedErrorInfo provides details of resources that failed to delete
type RemainedErrorInfo struct {
	Name     string `json:"Name" validate:"required" example:"vpc-01"`           // Resource name that failed to delete
	ErrorMsg string `json:"ErrorMsg" validate:"required" example:"delete error"` // Error message for the failed resource
}

// Destroy all Resources in a Connection
func Destroy(connectionName string) (DestroyedInfo, error) {
	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Println(err)
		return DestroyedInfo{}, err
	}

	var destroyedInfo DestroyedInfo
	destroyedInfo.IsAllDestroyed = true

	// Define resource type groups
	resourceTypeGroups := [][]string{
		{CLUSTER, MYIMAGE, NLB, RDBMS},
		{VM},
		{DISK, NIC}, // NIC after VM (detached on termination), before SG/VPC (it holds them)
		{PUBLICIP},  // after VM and NIC: an associated PublicIP cannot be released (e.g. AWS EIP)
		{KEY, SG},
		{VPC},
	}

	for _, resourceTypes := range resourceTypeGroups {
		var wg sync.WaitGroup
		var mu sync.Mutex
		var groupErr error

		for _, resourceType := range resourceTypes {
			wg.Add(1)
			go func(resourceType string) {
				defer wg.Done()

				var finalDeletedResourceInfoList DeletedResourceInfoList
				finalDeletedResourceInfoList.ResourceType = resourceType

				for retry := 0; retry < 10; retry++ {
					deletedResourceInfoList, err := deleteAllResourcesInResType(connectionName, resourceType)
					mu.Lock()
					if err != nil {
						cblog.Println(err)
						groupErr = err
						mu.Unlock()
						return
					}
					if deletedResourceInfoList == nil {
						mu.Unlock()
						return
					}

					// Append the deleted resource info list
					finalDeletedResourceInfoList.DeletedIIDList = append(finalDeletedResourceInfoList.DeletedIIDList, deletedResourceInfoList.DeletedIIDList...)
					finalDeletedResourceInfoList.IsAllDeleted = deletedResourceInfoList.IsAllDeleted
					if !deletedResourceInfoList.IsAllDeleted {
						finalDeletedResourceInfoList.RemainedErrorInfoList = deletedResourceInfoList.RemainedErrorInfoList
					}

					if deletedResourceInfoList.IsAllDeleted {
						destroyedInfo.DestroyedList = append(destroyedInfo.DestroyedList, &finalDeletedResourceInfoList)
						mu.Unlock()
						return
					}
					mu.Unlock()
					time.Sleep(3 * time.Second)
				}

				mu.Lock()
				destroyedInfo.IsAllDestroyed = false
				destroyedInfo.DestroyedList = append(destroyedInfo.DestroyedList, &finalDeletedResourceInfoList)
				mu.Unlock()
			}(resourceType)
		}

		wg.Wait()

		if groupErr != nil {
			return DestroyedInfo{}, groupErr
		}
	}

	return destroyedInfo, nil
}

// deletes all resources of a specific resource type in a connection
func deleteAllResourcesInResType(connectionName string, rsType string) (*DeletedResourceInfoList, error) {

	nameList, err := ListResourceName(connectionName, rsType)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	if len(nameList) <= 0 {
		return nil, nil
	}

	deletedResourceInfoList := &DeletedResourceInfoList{
		ResourceType: rsType,
		IsAllDeleted: true,
	}

	var wg sync.WaitGroup
	var mu sync.Mutex

	for _, nameId := range nameList {
		wg.Add(1)
		go func(nameId string) {
			defer wg.Done()
			var err error

			switch rsType {
			case VPC:
				_, err = DeleteVPC(connectionName, VPC, nameId, "false")
			case SG:
				_, err = DeleteSecurity(connectionName, SG, nameId, "false")
			case KEY:
				_, err = DeleteKey(connectionName, KEY, nameId, "false")
			case VM:
				_, _, err = DeleteVM(connectionName, VM, nameId, "false")
			case NLB:
				_, err = DeleteNLB(connectionName, NLB, nameId, "false")
			case DISK:
				_, err = DeleteDisk(connectionName, DISK, nameId, "false")
			case MYIMAGE:
				_, err = DeleteMyImage(connectionName, MYIMAGE, nameId, "false")
			case CLUSTER:
				_, err = DeleteCluster(connectionName, CLUSTER, nameId, "false")
			case RDBMS:
				_, err = DeleteRDBMS(connectionName, RDBMS, nameId, "false")
			case PUBLICIP:
				_, err = DeletePublicIP(connectionName, PUBLICIP, nameId, "false")
			case NIC:
				_, err = DeleteNIC(connectionName, NIC, nameId, "false")
			default:
				err = fmt.Errorf("%s is not supported Resource!!", rsType)
			}

			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				deletedResourceInfoList.IsAllDeleted = false
				deletedResourceInfoList.RemainedErrorInfoList = append(deletedResourceInfoList.RemainedErrorInfoList, &RemainedErrorInfo{
					Name:     nameId,
					ErrorMsg: err.Error(),
				})
			} else {
				deletedResourceInfoList.DeletedIIDList = append(deletedResourceInfoList.DeletedIIDList, &cres.IID{NameId: nameId})
			}
		}(nameId)
	}

	wg.Wait()

	return deletedResourceInfoList, nil
}

// ListResourceName lists resource names by connectionName and rsType
func ListResourceName(connectionName, rsType string) ([]string, error) {
	var info interface{}

	// Determine the type of info based on rsType
	switch rsType {
	case VPC:
		v := VPCIIDInfo{}
		info = &v
	case SG:
		v := SGIIDInfo{}
		info = &v
	case KEY:
		v := KeyIIDInfo{}
		info = &v
	case VM:
		v := VMIIDInfo{}
		info = &v
	case NLB:
		v := NLBIIDInfo{}
		info = &v
	case DISK:
		v := DiskIIDInfo{}
		info = &v
	case MYIMAGE:
		v := MyImageIIDInfo{}
		info = &v
	case CLUSTER:
		v := ClusterIIDInfo{}
		info = &v
	case RDBMS:
		v := RDBMSIIDInfo{}
		info = &v
	case PUBLICIP:
		v := PublicIPIIDInfo{}
		info = &v
	case NIC:
		v := NICIIDInfo{}
		info = &v
	default:
		return nil, fmt.Errorf("%s is not a supported Resource!!", rsType)
	}

	// List Name IDs by connectionName
	nameIds, err := infostore.ListNameIDByConnection(info, connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	return nameIds, nil
}

// Get authorized IIDInfo list based on type
func getAuthIIDInfoList(connectionName string, iidInfoList interface{}) error {
	// Get cloud connection
	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return fmt.Errorf("failed to get cloud connection: %v", err)
	}

	// Fetch all ID list from MetaDB without connectionName condition
	switch v := iidInfoList.(type) {
	case *[]*VPCIIDInfo:
		tmpIIDInfoList := []*VPCIIDInfo{}
		handler, err := cldConn.CreateVPCHandler()
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	case *[]*SGIIDInfo:
		tmpIIDInfoList := []*SGIIDInfo{}
		handler, err := cldConn.CreateSecurityHandler()
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	case *[]*KeyIIDInfo:
		tmpIIDInfoList := []*KeyIIDInfo{}
		handler, err := cldConn.CreateKeyPairHandler()
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	case *[]*VMIIDInfo:
		tmpIIDInfoList := []*VMIIDInfo{}
		handler, err := cldConn.CreateVMHandler()
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	case *[]*NLBIIDInfo:
		tmpIIDInfoList := []*NLBIIDInfo{}
		handler, err := cldConn.CreateNLBHandler()
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	case *[]*DiskIIDInfo:
		tmpIIDInfoList := []*DiskIIDInfo{}
		handler, err := cldConn.CreateDiskHandler()
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	case *[]*MyImageIIDInfo:
		tmpIIDInfoList := []*MyImageIIDInfo{}
		handler, err := cldConn.CreateMyImageHandler()
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	case *[]*ClusterIIDInfo:
		tmpIIDInfoList := []*ClusterIIDInfo{}
		handler, err := cldConn.CreateClusterHandler()
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	case *[]*RDBMSIIDInfo:
		tmpIIDInfoList := []*RDBMSIIDInfo{}
		handler, err := cldConn.CreateRDBMSHandler()
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	case *[]*PublicIPIIDInfo:
		tmpIIDInfoList := []*PublicIPIIDInfo{}
		handler, err := cldConn.CreatePublicIPHandler()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to create handler: %v", err)
		}
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	case *[]*NICIIDInfo:
		tmpIIDInfoList := []*NICIIDInfo{}
		handler, err := cldConn.CreateNICHandler()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to create handler: %v", err)
		}
		// Fetch granted ID list from CSP
		iidList, err := handler.ListIID()
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list IIDs from CSP: %v", err)
		}
		err = infostore.List(&tmpIIDInfoList)
		if err != nil {
			cblog.Error(err)
			return fmt.Errorf("failed to list from MetaDB: %v", err)
		}

		for _, tmp := range tmpIIDInfoList {
			for _, iid := range iidList {
				if iid.SystemId == getDriverSystemId(cres.IID{NameId: tmp.NameId, SystemId: tmp.SystemId}) {
					*v = append(*v, tmp)
				}
			}
		}
	default:
		return fmt.Errorf("unsupported type for iidInfoList")
	}

	return nil
}

// Check if NameId exists in IIDInfo list
func isNameIdExists(iidInfoList interface{}, nameId string) (bool, error) {
	if iidInfoList == nil {
		return false, fmt.Errorf("the iidInfoList is nil")
	}

	switch v := iidInfoList.(type) {
	case *[]*VPCIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	case *[]*SGIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	case *[]*KeyIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	case *[]*VMIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	case *[]*NLBIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	case *[]*DiskIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	case *[]*MyImageIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	case *[]*ClusterIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	case *[]*RDBMSIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	case *[]*PublicIPIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	case *[]*NICIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return true, nil // NameId exists
			}
		}
	default:
		return false, fmt.Errorf("unsupported type for iidInfoList")
	}

	return false, nil // NameId does not exist
}

// Get IIDInfo by NameId from IIDInfo list
func getAuthIIDInfo(iidInfoList interface{}, nameId string) (interface{}, error) {
	if iidInfoList == nil {
		return nil, fmt.Errorf("the iidInfoList is nil")
	}

	switch v := iidInfoList.(type) {
	case *[]*VPCIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil // Return matching VPCIIDInfo
			}
		}
		return nil, fmt.Errorf("VPC '%s' does not exist", nameId)
	case *[]*SGIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil // Return matching SGIIDInfo
			}
		}
		return nil, fmt.Errorf("SecurityGroup '%s' does not exist", nameId)
	case *[]*KeyIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil // Return matching KeyIIDInfo
			}
		}
		return nil, fmt.Errorf("KeyPair '%s' does not exist", nameId)
	case *[]*VMIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil // Return matching VMIIDInfo
			}
		}
		return nil, fmt.Errorf("VM '%s' does not exist", nameId)
	case *[]*NLBIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil // Return matching NLBIIDInfo
			}
		}
		return nil, fmt.Errorf("NLB '%s' does not exist", nameId)
	case *[]*DiskIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil // Return matching DiskIIDInfo
			}
		}
		return nil, fmt.Errorf("Disk '%s' does not exist", nameId)
	case *[]*MyImageIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil // Return matching MyImageIIDInfo
			}
		}
		return nil, fmt.Errorf("MyImage '%s' does not exist", nameId)
	case *[]*ClusterIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil // Return matching ClusterIIDInfo
			}
		}
		return nil, fmt.Errorf("Cluster '%s' does not exist", nameId)
	case *[]*RDBMSIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil // Return matching RDBMSIIDInfo
			}
		}
		return nil, fmt.Errorf("RDBMS '%s' does not exist", nameId)
	case *[]*PublicIPIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil
			}
		}
		return nil, fmt.Errorf("PublicIP '%s' does not exist", nameId)
	case *[]*NICIIDInfo:
		for _, iidInfo := range *v {
			if iidInfo.NameId == nameId {
				return iidInfo, nil
			}
		}
		return nil, fmt.Errorf("NIC '%s' does not exist", nameId)
	default:
		return nil, fmt.Errorf("unsupported type for iidInfoList")
	}
}

// Get IIDInfo by SystemId (contains match) from IIDInfo list
func getAuthIIDInfoBySystemIdContain(iidInfoList interface{}, systemId string) (interface{}, error) {
	if iidInfoList == nil {
		return nil, fmt.Errorf("the iidInfoList is nil")
	}

	switch v := iidInfoList.(type) {
	case *[]*VPCIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil // Return matching VPCIIDInfo
			}
		}
		return nil, fmt.Errorf("VPC with SystemId containing '%s' not found", systemId)
	case *[]*SGIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil // Return matching SGIIDInfo
			}
		}
		return nil, fmt.Errorf("SecurityGroup with SystemId containing '%s' not found", systemId)
	case *[]*KeyIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil // Return matching KeyIIDInfo
			}
		}
		return nil, fmt.Errorf("KeyPair with SystemId containing '%s' not found", systemId)
	case *[]*VMIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil // Return matching VMIIDInfo
			}
		}
		return nil, fmt.Errorf("VM with SystemId containing '%s' not found", systemId)
	case *[]*NLBIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil // Return matching NLBIIDInfo
			}
		}
		return nil, fmt.Errorf("NLB with SystemId containing '%s' not found", systemId)
	case *[]*DiskIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil // Return matching DiskIIDInfo
			}
		}
		return nil, fmt.Errorf("Disk with SystemId containing '%s' not found", systemId)
	case *[]*MyImageIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil // Return matching MyImageIIDInfo
			}
		}
		return nil, fmt.Errorf("MyImage with SystemId containing '%s' not found", systemId)
	case *[]*ClusterIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil // Return matching ClusterIIDInfo
			}
		}
		return nil, fmt.Errorf("Cluster with SystemId containing '%s' not found", systemId)
	case *[]*RDBMSIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil // Return matching RDBMSIIDInfo
			}
		}
		return nil, fmt.Errorf("RDBMS with SystemId containing '%s' not found", systemId)
	case *[]*PublicIPIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil
			}
		}
		return nil, fmt.Errorf("PublicIP with SystemId containing '%s' not found", systemId)
	case *[]*NICIIDInfo:
		for _, iidInfo := range *v {
			if strings.Contains(iidInfo.SystemId, systemId) {
				return iidInfo, nil
			}
		}
		return nil, fmt.Errorf("NIC with SystemId containing '%s' not found", systemId)
	default:
		return nil, fmt.Errorf("unsupported type for iidInfoList")
	}
}

type CapabilityType string

const (
	PRICE_INFO         CapabilityType = "PriceInfo"
	CLUSTER_HANDLER    CapabilityType = "ClusterHandler"
	TAG_HANDLER        CapabilityType = "TagHandler"
	QUOTA_INFO_HANDLER CapabilityType = "QuotaInfoHandler"

	ZONE_BASED_CONTROL CapabilityType = "Zone-based Control"
)

// checkCapability checks if the given connection supports specified capability
func checkCapability(connectionName string, capability CapabilityType) error {
	drvCapabilityInfo, err := GetDriverCapabilityInfo(connectionName)
	if err != nil {
		cblog.Error(err)
		return err
	}

	var supported bool
	switch capability {
	case PRICE_INFO:
		supported = drvCapabilityInfo.PriceInfoHandler
	case CLUSTER_HANDLER:
		supported = drvCapabilityInfo.ClusterHandler
	case TAG_HANDLER:
		supported = drvCapabilityInfo.TagHandler
	case QUOTA_INFO_HANDLER:
		supported = drvCapabilityInfo.QuotaInfoHandler
	case ZONE_BASED_CONTROL:
		supported = drvCapabilityInfo.ZoneBasedControl
	default:
		return fmt.Errorf("unknown capability type: %s", capability)
	}

	if !supported {
		err := fmt.Errorf("%s does not support %s", connectionName, capability)
		cblog.Error(err)
		return err
	}

	return nil
}

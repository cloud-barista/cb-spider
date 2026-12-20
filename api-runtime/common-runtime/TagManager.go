// Cloud Control Manager's Rest Runtime of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2024.07.

package commonruntime

import (
	"fmt"
	"os"
	"strings"

	splock "github.com/cloud-barista/cb-spider/api-runtime/common-runtime/sp-lock"
	ccm "github.com/cloud-barista/cb-spider/cloud-control-manager"
	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	infostore "github.com/cloud-barista/cb-spider/info-store"
)

//================ Tag Handler

// AddTag adds a tag to a resource.
func AddTag(connectionName string, resType cres.RSType, resName string, tag cres.KeyValue) (cres.KeyValue, error) {
	cblog.Info("call AddTag()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.KeyValue{}, err
	}

	if err := checkCapability(connectionName, TAG_HANDLER); err != nil {
		return cres.KeyValue{}, err
	}

	// convert to lowercase
	resType = cres.RSType(strings.ToLower(string(resType)))

	// Check if tagging is supported for the resource type
	if err := checkTagSupported(connectionName, resType); err != nil {
		cblog.Error(err)
		return cres.KeyValue{}, err
	}

	// lock the target resource and look it up while locked
	nameId, systemId, unlock, err := lockTagTarget(connectionName, resType, resName, true)
	if err != nil {
		cblog.Error(err)
		return cres.KeyValue{}, err
	}
	defer unlock()

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.KeyValue{}, err
	}

	handler, err := cldConn.CreateTagHandler()
	if err != nil {
		cblog.Error(err)
		return cres.KeyValue{}, err
	}

	// Check duplicate key: AddTag with an existing key is not allowed
	resIID := getDriverIID(cres.IID{NameId: nameId, SystemId: systemId})
	existing, getErr := handler.GetTag(resType, resIID, tag.Key)
	if getErr != nil {
		// Drivers report a missing key either as an empty result or as a "not found" error.
		// Any other error means the check failed: stop, so an existing value is not overwritten.
		if !isTagKeyNotFoundError(getErr) {
			cblog.Error(getErr)
			return cres.KeyValue{}, fmt.Errorf("failed to check whether tag key '%s' exists for the resource '%s': %w", tag.Key, resName, getErr)
		}
	} else if existing.Key != "" {
		return cres.KeyValue{}, fmt.Errorf("tag key '%s' already exists for the resource '%s'", tag.Key, resName)
	}

	return handler.AddTag(resType, resIID, tag)
}

// isTagKeyNotFoundError reports whether a driver GetTag error means the key is not set.
// Drivers word it differently, e.g. "tag not found" (Azure, IBM, OpenStack, KTClassic),
// "tag with key k not found" (Tencent), "k tag key does not exist" (AWS).
func isTagKeyNotFoundError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") || strings.Contains(msg, "does not exist")
}

// ListTag lists all tags of a resource.
func ListTag(connectionName string, resType cres.RSType, resName string) ([]cres.KeyValue, error) {
	cblog.Info("call ListTag()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	if err := checkCapability(connectionName, TAG_HANDLER); err != nil {
		return nil, err
	}

	// convert to lowercase
	resType = cres.RSType(strings.ToLower(string(resType)))

	// Check if tagging is supported for the resource type
	if err := checkTagSupported(connectionName, resType); err != nil {
		cblog.Error(err)
		return nil, err
	}

	// lock the target resource and look it up while locked
	nameId, systemId, unlock, err := lockTagTarget(connectionName, resType, resName, false)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}
	defer unlock()

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateTagHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	return handler.ListTag(resType, getDriverIID(cres.IID{NameId: nameId, SystemId: systemId}))
}

// GetTag gets a specific tag of a resource.
func GetTag(connectionName string, resType cres.RSType, resName string, key string) (cres.KeyValue, error) {
	cblog.Info("call GetTag()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.KeyValue{}, err
	}

	if err := checkCapability(connectionName, TAG_HANDLER); err != nil {
		return cres.KeyValue{}, err
	}

	// convert to lowercase
	resType = cres.RSType(strings.ToLower(string(resType)))

	// Check if tagging is supported for the resource type
	if err := checkTagSupported(connectionName, resType); err != nil {
		cblog.Error(err)
		return cres.KeyValue{}, err
	}

	// lock the target resource and look it up while locked
	nameId, systemId, unlock, err := lockTagTarget(connectionName, resType, resName, false)
	if err != nil {
		cblog.Error(err)
		return cres.KeyValue{}, err
	}
	defer unlock()

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.KeyValue{}, err
	}

	handler, err := cldConn.CreateTagHandler()
	if err != nil {
		cblog.Error(err)
		return cres.KeyValue{}, err
	}

	return handler.GetTag(resType, getDriverIID(cres.IID{NameId: nameId, SystemId: systemId}), key)
}

// RemoveTag removes a specific tag from a resource.
func RemoveTag(connectionName string, resType cres.RSType, resName string, key string) (bool, error) {
	cblog.Info("call RemoveTag()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	if err := checkCapability(connectionName, TAG_HANDLER); err != nil {
		return false, err
	}

	// convert to lowercase
	resType = cres.RSType(strings.ToLower(string(resType)))

	// Check if tagging is supported for the resource type
	if err := checkTagSupported(connectionName, resType); err != nil {
		cblog.Error(err)
		return false, err
	}

	// lock the target resource and look it up while locked
	nameId, systemId, unlock, err := lockTagTarget(connectionName, resType, resName, true)
	if err != nil {
		cblog.Error(err)
		return false, err
	}
	defer unlock()

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	handler, err := cldConn.CreateTagHandler()
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	// Check existence: some drivers (AWS, Alibaba ECS) return true for a missing key, so without this check
	// two concurrent RemoveTag calls for the same key would both succeed.
	// If the tag list cannot be read, the driver's RemoveTag decides.
	resIID := getDriverIID(cres.IID{NameId: nameId, SystemId: systemId})
	if tags, listErr := handler.ListTag(resType, resIID); listErr == nil && !hasTagKey(tags, key) {
		return false, fmt.Errorf("tag key '%s' does not exist for the resource '%s'", key, resName)
	}

	return handler.RemoveTag(resType, resIID, key)
}

// FindTag finds tags by key or value.
func FindTag(connectionName string, resType cres.RSType, keyword string) ([]*cres.TagInfo, error) {
	cblog.Info("call FindTag()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	if err := checkCapability(connectionName, TAG_HANDLER); err != nil {
		return nil, err
	}

	// convert to lowercase
	resType = cres.RSType(strings.ToLower(string(resType)))

	// Check if tagging is supported for the resource type
	if err := checkTagSupported(connectionName, resType); err != nil {
		cblog.Error(err)
		return nil, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateTagHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	return handler.FindTag(resType, keyword)
}

// tagSPLock serializes tag changes (AddTag, RemoveTag) of one resource.
// Several drivers change tags by read-modify-write of the whole tag set (Azure: all types,
// OpenStack: NLB, GCP: labels with a fingerprint), and AddTag checks for a duplicate key before adding,
// so two concurrent changes on the same resource could lose one update or both pass the duplicate check.
// The lock key is "<resource type>:<resource lock id>/<resource name>".
var tagSPLock = splock.New()

// lockTagTarget locks the tag target resource and returns its NameId and SystemId read while locked.
//   - The resource is read-locked with the same lock and key that its delete uses, so the resource
//     cannot be deleted or unregistered while its tags are handled.
//   - A Subnet is guarded by its owner VPC's name in vpcSPLock (the key used by AddSubnet/RemoveSubnet/
//     DeleteVPC). Subnet names are unique only within a VPC, so a name used in several VPCs is rejected.
//   - forChange also takes tagSPLock exclusively for the resource (always after the resource lock).
//
// Call unlock() when done.
func lockTagTarget(connectionName string, resType cres.RSType, resName string, forChange bool) (string, string, func(), error) {
	resName, err := EmptyCheckAndTrim("resName", resName)
	if err != nil {
		return "", "", nil, err
	}

	var spLock *splock.SPLOCK
	lockId := resName
	ownerVPC := ""
	subnetConnection := ""

	switch resType {
	case cres.VPC:
		spLock = vpcSPLock
	case cres.SUBNET:
		ownerVPC, subnetConnection, err = getSubnetOwnerVPC(connectionName, resName)
		if err != nil {
			return "", "", nil, err
		}
		spLock = vpcSPLock
		lockId = ownerVPC
	case cres.SG:
		spLock = sgSPLock
	case cres.KEY:
		spLock = keySPLock
	case cres.VM:
		spLock = vmSPLock
	case cres.NLB:
		spLock = nlbSPLock
	case cres.DISK:
		spLock = diskSPLock
	case cres.MYIMAGE:
		spLock = myImageSPLock
	case cres.CLUSTER:
		spLock = clusterSPLock
	case cres.FILESYSTEM:
		spLock = fsSPLock
	case cres.RDBMS:
		spLock = rdbmsSPLock
	default:
		return "", "", nil, fmt.Errorf("%s is not supported Resource!!", resType)
	}

	spLock.RLock(connectionName, lockId)
	tagLockId := ""
	if forChange {
		tagLockId = string(resType) + ":" + lockId + "/" + resName
		tagSPLock.Lock(connectionName, tagLockId)
	}
	unlock := func() {
		if forChange {
			tagSPLock.Unlock(connectionName, tagLockId)
		}
		spLock.RUnlock(connectionName, lockId)
	}

	nameId, systemId, err := getIIDInfoByResourceType(connectionName, resType, resName, ownerVPC, subnetConnection)
	if err != nil {
		unlock()
		return "", "", nil, err
	}
	return nameId, systemId, unlock, nil
}

// getSubnetOwnerVPC returns the owner VPC name of a Subnet name and the connection name the Subnet is
// stored with. In PERMISSION_BASED_CONTROL_MODE the Subnet may belong to a VPC created with another
// connection: only Subnets of the VPCs that this connection can access (getAuthIIDInfoList) are searched,
// and the Subnet's connection is the VPC's connection (as AddSubnet stores it).
func getSubnetOwnerVPC(connectionName string, subnetName string) (string, string, error) {
	var infos []*SubnetIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		var vpcInfos []*VPCIIDInfo
		if err := getAuthIIDInfoList(connectionName, &vpcInfos); err != nil {
			return "", "", err
		}
		var candidates []*SubnetIIDInfo
		if err := infostore.ListByCondition(&candidates, NAME_ID_COLUMN, subnetName); err != nil {
			return "", "", err
		}
		infos = filterSubnetsOfVPCs(candidates, vpcInfos)
	} else {
		if err := infostore.ListByConditions(&infos, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, subnetName); err != nil {
			return "", "", err
		}
	}
	switch len(infos) {
	case 0:
		return "", "", fmt.Errorf("subnet '%s' does not exist in connection '%s'", subnetName, connectionName)
	case 1:
		return infos[0].OwnerVPCName, infos[0].ConnectionName, nil
	default:
		vpcs := make([]string, 0, len(infos))
		for _, info := range infos {
			vpcs = append(vpcs, info.OwnerVPCName)
		}
		return "", "", fmt.Errorf("subnet name '%s' is used in several VPCs %v in connection '%s'; the target Subnet is ambiguous",
			subnetName, vpcs, connectionName)
	}
}

// filterSubnetsOfVPCs keeps the Subnets whose owner VPC (connection name and VPC name) is in vpcInfos.
func filterSubnetsOfVPCs(subnets []*SubnetIIDInfo, vpcInfos []*VPCIIDInfo) []*SubnetIIDInfo {
	var result []*SubnetIIDInfo
	for _, subnet := range subnets {
		for _, vpc := range vpcInfos {
			if subnet.ConnectionName == vpc.ConnectionName && subnet.OwnerVPCName == vpc.NameId {
				result = append(result, subnet)
				break
			}
		}
	}
	return result
}

// getAuthTagTargetIID gets the IID info of a tag target in PERMISSION_BASED_CONTROL_MODE, where the
// resource may have been created with another connection that shares the same CSP account.
// It searches the resources this connection can access (getAuthIIDInfoList), as the other Managers do.
// ok is false for a type without that support (Subnet is handled by the caller; FileSystem has no
// getAuthIIDInfoList support yet), and the caller then uses the connection-scoped lookup.
func getAuthTagTargetIID(connectionName string, resType cres.RSType, resName string) (nameId string, systemId string, ok bool, err error) {
	lookup := func(list interface{}) (interface{}, error) {
		if err := getAuthIIDInfoList(connectionName, list); err != nil {
			return nil, err
		}
		return getAuthIIDInfo(list, resName)
	}

	var found interface{}
	switch resType {
	case cres.VPC:
		found, err = lookup(&[]*VPCIIDInfo{})
	case cres.SG:
		found, err = lookup(&[]*SGIIDInfo{})
	case cres.KEY:
		found, err = lookup(&[]*KeyIIDInfo{})
	case cres.VM:
		found, err = lookup(&[]*VMIIDInfo{})
	case cres.NLB:
		found, err = lookup(&[]*NLBIIDInfo{})
	case cres.DISK:
		found, err = lookup(&[]*DiskIIDInfo{})
	case cres.MYIMAGE:
		found, err = lookup(&[]*MyImageIIDInfo{})
	case cres.CLUSTER:
		found, err = lookup(&[]*ClusterIIDInfo{})
	case cres.RDBMS:
		found, err = lookup(&[]*RDBMSIIDInfo{})
	default:
		return "", "", false, nil
	}
	if err != nil {
		return "", "", true, err
	}

	switch info := found.(type) {
	case *VPCIIDInfo:
		return info.NameId, info.SystemId, true, nil
	case *SGIIDInfo:
		return info.NameId, info.SystemId, true, nil
	case *KeyIIDInfo:
		return info.NameId, info.SystemId, true, nil
	case *VMIIDInfo:
		return info.NameId, info.SystemId, true, nil
	case *NLBIIDInfo:
		return info.NameId, info.SystemId, true, nil
	case *DiskIIDInfo:
		return info.NameId, info.SystemId, true, nil
	case *MyImageIIDInfo:
		return info.NameId, info.SystemId, true, nil
	case *ClusterIIDInfo:
		return info.NameId, info.SystemId, true, nil
	case *RDBMSIIDInfo:
		return info.NameId, info.SystemId, true, nil
	default:
		return "", "", true, fmt.Errorf("unexpected IID info type %T for %s '%s'", found, resType, resName)
	}
}

// getIIDInfoByResourceType gets the IID info for a given resource type and resource name.
// ownerVPC and subnetConnection (the connection the Subnet is stored with) are used only for a Subnet.
func getIIDInfoByResourceType(connectionName string, resType cres.RSType, resName string, ownerVPC string, subnetConnection string) (string, string, error) {
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		if nameId, systemId, ok, err := getAuthTagTargetIID(connectionName, resType, resName); ok {
			return nameId, systemId, err
		}
	}
	if subnetConnection == "" {
		subnetConnection = connectionName
	}

	switch resType {
	case cres.VPC:
		var info VPCIIDInfo
		err := infostore.GetByConditions(&info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, resName)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	case cres.SUBNET:
		var info SubnetIIDInfo
		err := infostore.GetBy3Conditions(&info, CONNECTION_NAME_COLUMN, subnetConnection, NAME_ID_COLUMN, resName,
			OWNER_VPC_NAME_COLUMN, ownerVPC)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	case cres.SG:
		var info SGIIDInfo
		err := infostore.GetByConditions(&info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, resName)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	case cres.KEY:
		var info KeyIIDInfo
		err := infostore.GetByConditions(&info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, resName)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	case cres.VM:
		var info VMIIDInfo
		err := infostore.GetByConditions(&info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, resName)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	case cres.NLB:
		var info NLBIIDInfo
		err := infostore.GetByConditions(&info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, resName)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	case cres.DISK:
		var info DiskIIDInfo
		err := infostore.GetByConditions(&info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, resName)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	case cres.MYIMAGE:
		var info MyImageIIDInfo
		err := infostore.GetByConditions(&info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, resName)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	case cres.CLUSTER:
		var info ClusterIIDInfo
		err := infostore.GetByConditions(&info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, resName)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	case cres.FILESYSTEM:
		var info FileSystemIIDInfo
		err := infostore.GetByConditions(&info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, resName)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	case cres.RDBMS:
		var info RDBMSIIDInfo
		err := infostore.GetByConditions(&info, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, resName)
		if err != nil {
			return "", "", err
		}
		return info.NameId, info.SystemId, nil
	default:
		return "", "", fmt.Errorf("unsupported resource type: %s", resType)
	}
}

func checkTagSupported(connectionName string, resType cres.RSType) error {
	// Get the CSP (Cloud Service Provider) name using the connection name
	providerName, err := ccm.GetProviderNameByConnectionName(connectionName)
	if err != nil {
		return fmt.Errorf("failed to get provider name for connection %s: %v", connectionName, err)
	}

	// Get the Cloud Driver instance
	cloudDriver, err := ccm.GetCloudDriver(connectionName)
	if err != nil {
		return fmt.Errorf("failed to get cloud driver for provider %s: %v", providerName, err)
	}

	// Get the capabilities of the cloud driver
	driverCapability := cloudDriver.GetDriverCapability()

	// Define a common error message format for unsupported tagging
	errMsg := fmt.Sprintf("[TAG_NOT_SUPPORTED] Tagging is not supported for the resource: %s-%s", providerName, resType)

	// Check if tagging is supported at all
	if !driverCapability.TagHandler {
		return fmt.Errorf("%s", errMsg)
	}

	// Iterate through the supported resource types for tagging
	for _, supportedType := range driverCapability.TagSupportResourceType {
		if supportedType == resType {
			return nil
		}
	}

	// If the resource type is not found in the supported types
	return fmt.Errorf("%s", errMsg)
}

func hasTagKey(tags []cres.KeyValue, key string) bool {
	for _, t := range tags {
		if t.Key == key {
			return true
		}
	}
	return false
}

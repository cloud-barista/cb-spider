// Cloud Control Manager's Rest Runtime of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2022.10.

package commonruntime

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	ccm "github.com/cloud-barista/cb-spider/cloud-control-manager"
	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	iidm "github.com/cloud-barista/cb-spider/cloud-control-manager/iid-manager"
	cim "github.com/cloud-barista/cb-spider/cloud-info-manager"
	infostore "github.com/cloud-barista/cb-spider/info-store"
)

const (
	// NCP returns "1" as a NodeGroup SystemId until the NodePool's InstanceNo is assigned.
	// It is usually assigned within tens of seconds; wait up to 5 minutes (60 x 5s).
	ncpNodeGroupIDPollInterval = 5 * time.Second
	ncpNodeGroupIDPollMaxTry   = 60
)

// ====================================================================
// type for GORM
type ClusterIIDInfo VPCDependentIIDInfo

func (ClusterIIDInfo) TableName() string {
	return "cluster_iid_infos"
}

type NodeGroupIIDInfo ClusterDependentIIDInfo

func (NodeGroupIIDInfo) TableName() string {
	return "node_group_iid_infos"
}

//====================================================================

func init() {
	db, err := infostore.Open()
	if err != nil {
		cblog.Error(err)
		return
	}
	db.AutoMigrate(&ClusterIIDInfo{})
	db.AutoMigrate(&NodeGroupIIDInfo{})
	infostore.Close(db)
}

//================ Cluster Handler

func GetClusterOwnerVPC(connectionName string, cspID string) (owerVPC cres.IID, err error) {
	cblog.Info("call GetClusterOwnerVPC()")

	// check empty and trim user inputs
	connectionName, err = EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.IID{}, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return cres.IID{}, err
	}

	cspID, err = EmptyCheckAndTrim("cspID", cspID)
	if err != nil {
		cblog.Error(err)
		return cres.IID{}, err
	}

	rsType := CLUSTER

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.IID{}, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return cres.IID{}, err
	}

	// Except Management API
	//clusterSPLock.RLock()
	//vpcSPLock.RLock()

	// (1) check existence(cspID)
	var iidInfoList []*ClusterIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			//vpcSPLock.RUnlock()
			//clusterSPLock.RUnlock()
			cblog.Error(err)
			return cres.IID{}, err
		}
	} else {
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			//vpcSPLock.RUnlock()
			//clusterSPLock.RUnlock()
			cblog.Error(err)
			return cres.IID{}, err
		}
	}

	var isExist = false
	var nameId string
	for _, OneIIdInfo := range iidInfoList {
		if getMSShortID(getDriverSystemId(cres.IID{NameId: OneIIdInfo.NameId, SystemId: OneIIdInfo.SystemId})) == cspID {
			nameId = OneIIdInfo.NameId
			isExist = true
			break
		}
	}
	if isExist {
		//vpcSPLock.RUnlock()
		//clusterSPLock.RUnlock()
		err := fmt.Errorf("%s with SystemID '%s' already exists in connection '%s' (NameID: '%s')", RSTypeString(rsType), cspID, connectionName, nameId)
		cblog.Error(err)
		return cres.IID{}, err
	}

	// (2) get resource info(CSP-ID)
	// check existence and get info of this resouce in the CSP
	// Do not user NameId, because Azure driver use it like SystemId
	getInfo, err := handler.GetCluster(cres.IID{NameId: getMSShortID(cspID), SystemId: cspID})
	if err != nil {
		//vpcSPLock.RUnlock()
		//clusterSPLock.RUnlock()
		cblog.Error(err)
		return cres.IID{}, err
	}

	// (3) get VPC IID:list
	var vpcIIDInfoList []*VPCIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		err = getAuthIIDInfoList(connectionName, &vpcIIDInfoList)
		if err != nil {
			//vpcSPLock.RUnlock()
			//clusterSPLock.RUnlock()
			cblog.Error(err)
			return cres.IID{}, err
		}
	} else {
		err = infostore.ListByCondition(&vpcIIDInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			//vpcSPLock.RUnlock()
			//clusterSPLock.RUnlock()
			cblog.Error(err)
			return cres.IID{}, err
		}
	}
	//vpcSPLock.RUnlock()
	//clusterSPLock.RUnlock()

	//--------
	//-------- ex) spiderIID {"vpc-01", "vpc-01-9m4e2mr0ui3e8a215n4g:i-0bc7123b7e5cbf79d"}
	//--------
	// Do not user NameId, because Azure driver use it like SystemId
	vpcCSPID := getMSShortID(getInfo.Network.VpcIID.SystemId)
	if len(vpcIIDInfoList) <= 0 {
		return cres.IID{NameId: "", SystemId: vpcCSPID}, nil
	}

	// (4) check existence in the MetaDB
	for _, one := range vpcIIDInfoList {
		if getMSShortID(getDriverSystemId(cres.IID{NameId: one.NameId, SystemId: one.SystemId})) == vpcCSPID {
			return cres.IID{NameId: one.NameId, SystemId: vpcCSPID}, nil
		}
	}

	return cres.IID{NameId: "", SystemId: vpcCSPID}, nil
}

// UserIID{UserID, CSP-ID} => SpiderIID{UserID, SP-XID:CSP-ID}
// (0) check VPC existence(VPC UserID)
// (1) check existence(UserID)
// (2) get resource info(CSP-ID)
// (3) create spiderIID: {UserID, SP-XID:CSP-ID}
// (4) insert spiderIID
func RegisterCluster(connectionName string, vpcUserID string, userIID cres.IID) (*cres.ClusterInfo, error) {
	cblog.Info("call RegisterCluster()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return nil, err
	}

	vpcUserID, err = EmptyCheckAndTrim("vpcUserID", vpcUserID)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	emptyPermissionList := []string{}

	err = ValidateStruct(userIID, emptyPermissionList)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	rsType := CLUSTER

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	vpcSPLock.RLock(connectionName, vpcUserID)
	defer vpcSPLock.RUnlock(connectionName, vpcUserID)
	clusterSPLock.Lock(connectionName, userIID.NameId)
	defer clusterSPLock.Unlock(connectionName, userIID.NameId)

	// (0) check VPC existence(VPC UserID)
	var bool_ret bool
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		// check permission to vpcName
		var iidInfoList []*VPCIIDInfo
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		bool_ret, err = isNameIdExists(&iidInfoList, vpcUserID)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else {
		bool_ret, err = infostore.HasByConditions(&VPCIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, vpcUserID)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}
	if !bool_ret {
		err := fmt.Errorf("%s '%s' does not exist in connection '%s'", RSTypeString(VPC), vpcUserID, connectionName)
		cblog.Error(err)
		return nil, err
	}

	// (1) check existence(UserID)
	var isExist bool
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		isExist, err = infostore.HasByCondition(&ClusterIIDInfo{}, NAME_ID_COLUMN, userIID.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else {
		isExist, err = infostore.HasByConditions(&ClusterIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, userIID.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}

	if isExist {
		err := fmt.Errorf("%s '%s' already exists in connection '%s'", RSTypeString(rsType), userIID.NameId, connectionName)
		cblog.Error(err)
		return nil, err
	}

	// (2) get resource info(CSP-ID)
	// check existence and get info of this resouce in the CSP
	// Do not user NameId, because Azure driver use it like SystemId
	getInfo, err := handler.GetCluster(cres.IID{NameId: getMSShortID(userIID.SystemId), SystemId: userIID.SystemId})
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (3) create spiderIID: {UserID, SP-XID:CSP-ID}
	//     ex) spiderIID {"vpc-01", "vpc-01-9m4e2mr0ui3e8a215n4g:i-0bc7123b7e5cbf79d"}
	// Do not user NameId, because Azure driver use it like SystemId
	systemId := getMSShortID(getInfo.IId.SystemId)
	spiderIId := cres.IID{NameId: userIID.NameId, SystemId: systemId + ":" + getInfo.IId.SystemId}

	// (4) insert spiderIID
	// insert Cluster SpiderIID to metadb
	err = infostore.Insert(&ClusterIIDInfo{ConnectionName: connectionName, NameId: spiderIId.NameId, SystemId: spiderIId.SystemId,
		OwnerVPCName: vpcUserID})
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	//++++++++++++++++++++++++
	// set up Cluster User IID for return info
	getInfo.IId = userIID
	// set up NodeGroupList User IID in this Cluster
	err = registerNodeGroupList(connectionName, &getInfo)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}
	// set up inner Resource User IID for return info
	setResourcesNameId(connectionName, &getInfo)

	return &getInfo, nil
}

func registerNodeGroupList(connectionName string, info *cres.ClusterInfo) error {
	// insert NodeGroup's spiderIIDs to metadb and setup NodeGroup IID for return info
	for count, ngInfo := range info.NodeGroupList {
		// generate NodeGroup's UserID
		ngUserId := info.IId.NameId + "-nodegroup-" + strconv.Itoa(count)

		// insert a NodeGroup SpiderIID to metadb
		// Do not user NameId, because Azure driver use it like SystemId
		systemId := getMSShortID(ngInfo.IId.SystemId)
		ngSpiderIId := cres.IID{NameId: ngUserId, SystemId: systemId + ":" + ngInfo.IId.SystemId}
		err := infostore.Insert(&NodeGroupIIDInfo{ConnectionName: connectionName, NameId: ngSpiderIId.NameId, SystemId: ngSpiderIId.SystemId,
			OwnerClusterName: info.IId.NameId})
		if err != nil {
			cblog.Error(err)
			return err
		}
	} // end of for _, info

	return nil
}

// (1) check exist(NameID)
// (2) generate SP-XID and create reqIID, driverIID
// (3) create Resource
// (4) create spiderIID: {reqNameID, "driverNameID:driverSystemID"}
// (5) insert spiderIID
// (6) create userIID
// (7) set used Resources's userIID
func CreateCluster(connectionName string, rsType string, reqInfo cres.ClusterInfo, IDTransformMode string) (*cres.ClusterInfo, error) {
	cblog.Info("call CreateCluster()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return nil, err
	}

	// @todo
	/* Currently, Validator does not support the struct has a point of Array such as SecurityReqInfo
	   emptyPermissionList := []string{
	           "resources.IID:SystemId",
	           "resources.SecurityReqInfo:Direction", // because can be unused in some CSP
	           "resources.SecurityRuleInfo:CIDR",     // because can be set without soruce CIDR
	   }

	   err = ValidateStruct(reqInfo, emptyPermissionList)
	   if err != nil {
	           cblog.Error(err)
	           return nil, err
	   }
	*/

	//+++++++++++++++++++++ Set NetworkInfo's SystemId
	netReqInfo := &reqInfo.Network
	// Mark the VPC, Subnets, SecurityGroups and KeyPairs as in use until this create ends, so that
	// deleting them meanwhile is rejected right away (see InUseRegistry.go). Spider and some CSPs
	// (e.g. AWS) do not block deleting an in-use KeyPair, and AWS uses it only when NodeGroups are
	// created after the cluster is ACTIVE. The RLocks below are held only while resolving IIDs:
	// holding the SG/KeyPair RLocks for the whole create (10-20 minutes) made a waiting
	// DeleteSecurity/AddRules/DeleteKey block Get/List of those resources for that long.
	createRefs := registerCreateRefs(connectionName, clusterCreateRefTargets(reqInfo))
	defer createRefs.release()

	var refLocks refRLocks
	defer refLocks.release()
	refLocks.rLock(vpcSPLock, connectionName, netReqInfo.VpcIID.NameId)
	// (1) VpcIID
	var vpcIIDInfo VPCIIDInfo
	if netReqInfo.VpcIID.NameId != "" {
		// get spiderIID
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			var iidInfoList []*VPCIIDInfo
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
			castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, netReqInfo.VpcIID.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
			vpcIIDInfo = *castedIIDInfo.(*VPCIIDInfo)
		} else {
			err = infostore.GetByConditions(&vpcIIDInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, netReqInfo.VpcIID.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
		}
		// set driverIID
		netReqInfo.VpcIID = getDriverIID(cres.IID{NameId: vpcIIDInfo.NameId, SystemId: vpcIIDInfo.SystemId})
	}

	// (2) SubnetIIDs
	for idx, subnetIID := range netReqInfo.SubnetIIDs {
		var subnetIIdInfo SubnetIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			// 1. get VPC IIDInfo
			var iidInfoList []*VPCIIDInfo
			err = getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
			castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, vpcIIDInfo.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
			vpcIIDInfo := *castedIIDInfo.(*VPCIIDInfo)

			// 2. get Subnet IIDInfo
			err = infostore.GetBy3Conditions(&subnetIIdInfo, CONNECTION_NAME_COLUMN, vpcIIDInfo.ConnectionName, NAME_ID_COLUMN, subnetIID.NameId, OWNER_VPC_NAME_COLUMN, vpcIIDInfo.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
		} else {
			err = infostore.GetBy3Conditions(&subnetIIdInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, subnetIID.NameId, OWNER_VPC_NAME_COLUMN, vpcIIDInfo.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
		}
		// set driverIID
		netReqInfo.SubnetIIDs[idx] = getDriverIID(cres.IID{NameId: subnetIIdInfo.NameId, SystemId: subnetIIdInfo.SystemId})
	}

	// (3) SecurityGroupIIDs
	// lock all SGs first in sorted order (see rLockAll); duplicated names are locked once
	sgNames := make([]string, 0, len(netReqInfo.SecurityGroupIIDs))
	for _, sgIID := range netReqInfo.SecurityGroupIIDs {
		sgNames = append(sgNames, sgIID.NameId)
	}
	refLocks.rLockAll(sgSPLock, connectionName, sgNames)
	for idx, sgIID := range netReqInfo.SecurityGroupIIDs {
		var sgIIdInfo SGIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			var iidInfoList []*SGIIDInfo
			err := getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
			castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, sgIID.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
			sgIIdInfo = *castedIIDInfo.(*SGIIDInfo)
		} else {
			err = infostore.GetByConditions(&sgIIdInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, sgIID.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
		}
		// set driverIID
		netReqInfo.SecurityGroupIIDs[idx] = getDriverIID(cres.IID{NameId: sgIIdInfo.NameId, SystemId: sgIIdInfo.SystemId})
	}

	//+++++++++++++++++++++ Set NodeGroupInfo's SystemId
	// lock all KeyPairs first in sorted order (see rLockAll);
	// NodeGroups often share one KeyPair: refLocks locks each name only once.
	keyNames := make([]string, 0, len(reqInfo.NodeGroupList))
	for _, ngInfo := range reqInfo.NodeGroupList {
		keyNames = append(keyNames, ngInfo.KeyPairIID.NameId)
	}
	refLocks.rLockAll(keySPLock, connectionName, keyNames)
	for idx, ngInfo := range reqInfo.NodeGroupList {
		// (1) ImageIID
		reqInfo.NodeGroupList[idx].ImageIID.SystemId = ngInfo.ImageIID.NameId

		// (2) KeyPair
		var keyIIDInfo KeyIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			var iidInfoList []*KeyIIDInfo
			err := getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
			castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, ngInfo.KeyPairIID.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
			keyIIDInfo = *castedIIDInfo.(*KeyIIDInfo)
		} else {
			err := infostore.GetByConditions(&keyIIDInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, ngInfo.KeyPairIID.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
		}
		reqInfo.NodeGroupList[idx].KeyPairIID = getDriverIID(cres.IID{NameId: keyIIDInfo.NameId, SystemId: keyIIDInfo.SystemId})
	}
	//+++++++++++++++++++++++++++++++++++++++++++

	// IIDs are resolved: do not hold the VPC/SG/KeyPair locks during the long CSP create call
	refLocks.release()

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	clusterSPLock.Lock(connectionName, reqInfo.IId.NameId)
	defer clusterSPLock.Unlock(connectionName, reqInfo.IId.NameId)

	// (1) check exist(NameID)
	var iidInfoList []*ClusterIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		err = infostore.List(&iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else {
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}
	var isExist = false
	for _, OneIIdInfo := range iidInfoList {
		if OneIIdInfo.NameId == reqInfo.IId.NameId {
			isExist = true
		}
	}

	if isExist {
		err := fmt.Errorf("%s '%s' already exists in connection '%s'", RSTypeString(rsType), reqInfo.IId.NameId, connectionName)
		cblog.Error(err)
		return nil, err
	}

	spUUID := ""
	if GetID_MGMT(IDTransformMode) == "ON" { // Use IID Management
		// (2) generate SP-XID and create reqIID, driverIID
		//     ex) SP-XID {"vm-01-9m4e2mr0ui3e8a215n4g"}
		//
		//     create reqIID: {reqNameID, reqSystemID}   # reqSystemID=SP-XID
		//         ex) reqIID {"seoul-service", "vm-01-9m4e2mr0ui3e8a215n4g"}
		//
		//     create driverIID: {driverNameID, driverSystemID}   # driverNameID=SP-XID, driverSystemID=csp's ID
		//         ex) driverIID {"vm-01-9m4e2mr0ui3e8a215n4g", "i-0bc7123b7e5cbf79d"}
		spUUID, err = iidm.New(connectionName, rsType, reqInfo.IId.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else { // No Use IID Management
		spUUID = reqInfo.IId.NameId
	}

	// reqIID
	reqIId := cres.IID{NameId: reqInfo.IId.NameId, SystemId: spUUID}
	// driverIID
	driverIId := cres.IID{NameId: spUUID, SystemId: ""}
	reqInfo.IId = driverIId

	providerName, err := ccm.GetProviderNameByConnectionName(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// refine RootDiskType and RootDiskSize of each NodeGroup, as AddNodeGroup does
	for idx := range reqInfo.NodeGroupList {
		if err := translateRootDiskInfo(providerName, &reqInfo.NodeGroupList[idx]); err != nil {
			cblog.Error(err)
			return nil, err
		}
	}

	// Create SP-UUID for NodeGroup list
	ngReqIIdList := []cres.IID{}
	ngInfoList := []cres.NodeGroupInfo{}
	for idx, info := range reqInfo.NodeGroupList {
		nodeGroupUUID := ""
		if providerName == "NHN" && idx == 0 {
			nodeGroupUUID = "default-worker" // fixed name in NHN
		} else {
			if GetID_MGMT(IDTransformMode) == "ON" { // Use IID Management
				nodeGroupUUID, err = iidm.New(connectionName, NODEGROUP, info.IId.NameId)
				if err != nil {
					cblog.Error(err)
					return nil, err
				}
			} else { // No Use IID Management
				nodeGroupUUID = info.IId.NameId
			}
		}

		// reqIID
		ngReqIId := cres.IID{NameId: info.IId.NameId, SystemId: nodeGroupUUID}
		ngReqIIdList = append(ngReqIIdList, ngReqIId)
		// driverIID
		ngDriverIId := cres.IID{NameId: nodeGroupUUID, SystemId: ""}
		info.IId = ngDriverIId
		ngInfoList = append(ngInfoList, info)
	} // end of for _, info
	reqInfo.NodeGroupList = ngInfoList

	// (3) create Resource
	info, err := handler.CreateCluster(reqInfo)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	if hasNCPTemporaryNodeGroupID(providerName, info.NodeGroupList) {
		waitInfoList, waitErr := waitForNCPNodeGroupSystemIDs(handler, providerName, info.IId, info.NodeGroupList)
		if waitErr != nil {
			cblog.Error(waitErr)
			// rollback: the cluster exists in the CSP but is not stored in metadb yet
			cblog.Info("<<ROLLBACK:TRY:CLUSTER-CSP>> " + info.IId.SystemId)
			if _, delErr := handler.DeleteCluster(info.IId); delErr != nil {
				cblog.Error(delErr)
				return nil, fmt.Errorf("%v; failed to roll back the cluster (SystemId=%s) in the CSP, delete it with DeleteCSPCluster: %v",
					waitErr, info.IId.SystemId, delErr)
			}
			return nil, fmt.Errorf("%v; the cluster (SystemId=%s) was rolled back in the CSP", waitErr, info.IId.SystemId)
		}
		info.NodeGroupList = waitInfoList
	}

	// (4) create spiderIID: {reqNameID, "driverNameID:driverSystemID"}
	//     ex) spiderIID {"seoul-service", "vm-01-9m4e2mr0ui3e8a215n4g:i-0bc7123b7e5cbf79d"}
	spiderIId := cres.IID{NameId: reqIId.NameId, SystemId: spUUID + ":" + info.IId.SystemId}

	// (5) insert spiderIID
	iidInfo := ClusterIIDInfo{ConnectionName: connectionName, NameId: spiderIId.NameId, SystemId: spiderIId.SystemId,
		OwnerVPCName: vpcIIDInfo.NameId}
	err = infostore.Insert(&iidInfo)
	if err != nil {
		cblog.Error(err)
		// rollback
		_, err2 := handler.DeleteCluster(info.IId)
		if err2 != nil {
			cblog.Error(err2)
			return nil, errors.New(err.Error() + ", " + err2.Error())
		}
		cblog.Error(err)
		return nil, err
	}

	// insert spiderIID for NodeGroup list
	for _, ngInfo := range info.NodeGroupList {
		// key-value structure: ~/{NGGROUP}/{ConnectionName}/{Cluster-NameId}/{NodeGroup-reqNameId}
		// 			[NodeGroup-driverNameId:nodegroup-driverSystemId]  # Cluster NameId => rsType
		ngReqNameId := getReqNameId(ngReqIIdList, ngInfo.IId.NameId)
		if ngReqNameId == "" {
			cblog.Error(ngInfo.IId.NameId + "is not a requested NodeGroup.")
			continue
		}
		ngSpiderIId := cres.IID{NameId: ngReqNameId, SystemId: ngInfo.IId.NameId + ":" + ngInfo.IId.SystemId}
		err := infostore.Insert(&NodeGroupIIDInfo{ConnectionName: connectionName, NameId: ngSpiderIId.NameId, SystemId: ngSpiderIId.SystemId,
			OwnerClusterName: reqIId.NameId})
		if err != nil {
			cblog.Error(err)
			// rollback
			// (1) for resource
			cblog.Info("<<ROLLBACK:TRY:CLUSTER-CSP>> " + info.IId.SystemId)
			_, err2 := handler.DeleteCluster(info.IId)
			if err2 != nil {
				cblog.Error(err2)
				return nil, errors.New(err.Error() + ", " + err2.Error())
			}
			// (2) for Cluster IID
			cblog.Info("<<ROLLBACK:TRY:CLUSTER-IID>> " + info.IId.NameId)
			_, err3 := infostore.DeleteByConditions(&ClusterIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, iidInfo.NameId)
			if err3 != nil {
				cblog.Error(err3)
				return nil, errors.New(err.Error() + ", " + err3.Error())
			}
			// (3) for NodeGroup IID List
			// delete all nodegroups of target Cluster
			_, err := infostore.DeleteByConditions(&NodeGroupIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName,
				OWNER_CLUSTER_NAME_COLUMN, iidInfo.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}

			cblog.Error(err)
			return nil, err
		}
	}

	// (6) create userIID: {reqNameID, driverSystemID}
	//     ex) userIID {"seoul-service", "i-0bc7123b7e5cbf79d"}
	info.IId = getUserIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})

	// (7) set used Resources's userIID
	err = setResourcesNameId(connectionName, &info)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	return &info, nil
}

// Get reqNameId from reqIIdList whith driver NameId
func getReqNameId(reqIIdList []cres.IID, driverNameId string) string {
	for _, iid := range reqIIdList {
		if iid.SystemId == driverNameId {
			return iid.NameId
		}
	}
	return ""
}

func isNCPTemporaryNodeGroupID(providerName string, systemID string) bool {
	return strings.EqualFold(providerName, "NCP") && strings.TrimSpace(systemID) == "1"
}

func hasNCPTemporaryNodeGroupID(providerName string, nodeGroupList []cres.NodeGroupInfo) bool {
	for _, ngInfo := range nodeGroupList {
		if isNCPTemporaryNodeGroupID(providerName, ngInfo.IId.SystemId) {
			return true
		}
	}
	return false
}

func waitForNCPNodeGroupSystemIDs(handler cres.ClusterHandler, providerName string, clusterDriverIID cres.IID, nodeGroupList []cres.NodeGroupInfo) ([]cres.NodeGroupInfo, error) {
	if !strings.EqualFold(providerName, "NCP") {
		return nodeGroupList, nil
	}

	targetNameIDMap := map[string]struct{}{}
	for _, ngInfo := range nodeGroupList {
		if isNCPTemporaryNodeGroupID(providerName, ngInfo.IId.SystemId) {
			targetNameIDMap[ngInfo.IId.NameId] = struct{}{}
		}
	}
	if len(targetNameIDMap) == 0 {
		return nodeGroupList, nil
	}

	updatedList := make([]cres.NodeGroupInfo, len(nodeGroupList))
	copy(updatedList, nodeGroupList)
	start := time.Now()

	for i := 0; i < ncpNodeGroupIDPollMaxTry; i++ {
		clusterInfo, err := handler.GetCluster(clusterDriverIID)
		if err != nil {
			cblog.Warnf("failed to refresh cluster while waiting NodeGroup instance IDs (try %d/%d): %v", i+1, ncpNodeGroupIDPollMaxTry, err)
			time.Sleep(ncpNodeGroupIDPollInterval)
			continue
		}

		currentByNameID := map[string]cres.NodeGroupInfo{}
		for _, ngInfo := range clusterInfo.NodeGroupList {
			currentByNameID[ngInfo.IId.NameId] = ngInfo
		}

		remaining := 0
		for idx, ngInfo := range updatedList {
			if _, ok := targetNameIDMap[ngInfo.IId.NameId]; !ok {
				continue
			}

			latestInfo, ok := currentByNameID[ngInfo.IId.NameId]
			if !ok || isNCPTemporaryNodeGroupID(providerName, latestInfo.IId.SystemId) {
				remaining++
				continue
			}

			updatedList[idx].IId.SystemId = latestInfo.IId.SystemId
		}

		if remaining == 0 {
			cblog.Infof("NCP NodeGroup instance IDs of cluster %s were assigned after %s", clusterDriverIID.SystemId,
				time.Since(start).Round(time.Second))
			return updatedList, nil
		}

		time.Sleep(ncpNodeGroupIDPollInterval)
	}

	return nil, fmt.Errorf("timed out after %s while waiting for meaningful NodeGroup instance IDs from CSP",
		time.Since(start).Round(time.Second))
}

func setResourcesNameId(connectionName string, info *cres.ClusterInfo) error {
	// NCP: replace temporary NodeGroup IDs in metadb with the IDs the CSP now reports
	refreshNCPNodeGroupIIDs(connectionName, info.IId.NameId, info.NodeGroupList)

	//+++++++++++++++++++++ Set NetworkInfo's NameId
	netInfo := &info.Network
	// (1) VpcIID
	// get spiderIID
	var vpcIIDInfo VPCIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		var iidInfoList []*VPCIIDInfo
		err := getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return err
		}
		castedIIDInfo, err := getAuthIIDInfoBySystemIdContain(&iidInfoList, netInfo.VpcIID.SystemId)
		if err != nil {
			cblog.Error(err)
			return err
		}
		vpcIIDInfo = *castedIIDInfo.(*VPCIIDInfo)
	} else {
		err := infostore.GetByContain(&vpcIIDInfo, CONNECTION_NAME_COLUMN, connectionName, SYSTEM_ID_COLUMN, netInfo.VpcIID.SystemId)
		if err != nil {
			cblog.Error(err)
			return err
		}
	}
	// set NameId
	netInfo.VpcIID.NameId = vpcIIDInfo.NameId

	// (2) SubnetIIDs
	for idx, subnetIID := range netInfo.SubnetIIDs {
		var subnetIIdInfo SubnetIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			err := infostore.GetByConditionsAndContain(&subnetIIdInfo, CONNECTION_NAME_COLUMN, vpcIIDInfo.ConnectionName,
				OWNER_VPC_NAME_COLUMN, vpcIIDInfo.NameId, SYSTEM_ID_COLUMN, subnetIID.SystemId)
			if err != nil {
				cblog.Error(err)
				return err
			}
		} else {
			err := infostore.GetByConditionsAndContain(&subnetIIdInfo, CONNECTION_NAME_COLUMN, connectionName,
				OWNER_VPC_NAME_COLUMN, vpcIIDInfo.NameId, SYSTEM_ID_COLUMN, subnetIID.SystemId)
			if err != nil {
				cblog.Error(err)
				return err
			}
		}
		// set NameId
		netInfo.SubnetIIDs[idx].NameId = subnetIIdInfo.NameId
	}

	// (3) SecurityGroupIIDs
	for idx, sgIID := range netInfo.SecurityGroupIIDs {
		var sgIIdInfo SGIIDInfo
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			var iidInfoList []*SGIIDInfo
			err := getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return err
			}
			castedIIDInfo, err := getAuthIIDInfoBySystemIdContain(&iidInfoList, sgIID.SystemId)
			if err != nil {
				providerName, getErr := ccm.GetProviderNameByConnectionName(connectionName)
				if getErr != nil {
					cblog.Error(getErr)
					return getErr
				}

				// exception processing to Azure or NHN, we create new SG for K8S.
				if strings.Contains(sgIID.SystemId, "/Microsoft.") && strings.Contains(err.Error(), "not exist") {
					sgIIdInfo.NameId = "#" + getMSShortID(sgIID.SystemId)
				} else if strings.EqualFold(providerName, "NHN") && strings.Contains(err.Error(), "not exist") {
					sgIIdInfo.NameId = "#" + sgIID.SystemId
				} else {
					// cblog.Error(err)
					// return err
					continue
				}
			}
			sgIIdInfo = *castedIIDInfo.(*SGIIDInfo)
		} else {
			err := infostore.GetByConditionsAndContain(&sgIIdInfo, CONNECTION_NAME_COLUMN, connectionName,
				OWNER_VPC_NAME_COLUMN, netInfo.VpcIID.NameId, SYSTEM_ID_COLUMN, sgIID.SystemId)
			if err != nil {
				providerName, getErr := ccm.GetProviderNameByConnectionName(connectionName)
				if getErr != nil {
					cblog.Error(getErr)
					return getErr
				}

				// exception processing to Azure or NHN, we create new SG for K8S.
				if strings.Contains(sgIID.SystemId, "/Microsoft.") && strings.Contains(err.Error(), "not exist") {
					sgIIdInfo.NameId = "#" + getMSShortID(sgIID.SystemId)
				} else if strings.EqualFold(providerName, "NHN") && strings.Contains(err.Error(), "not exist") {
					sgIIdInfo.NameId = "#" + sgIID.SystemId
				} else {
					// cblog.Error(err)
					// return err
					continue
				}
			}
		}
		// set NameId
		netInfo.SecurityGroupIIDs[idx].NameId = sgIIdInfo.NameId
	}

	//+++++++++++++++++++++ Set NodeGroupInfo's NameId
	for idx, ngInfo := range info.NodeGroupList {
		// when deleting, MetaDB has no IID.
		// because It deleted asynchronous before deletion.
		if ngInfo.Status == cres.NodeGroupDeleting {
			continue
		}
		// (1) NodeGroup IID
		var ngIIDInfo NodeGroupIIDInfo
		hasNodeGroup := true
		if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
			var iidInfoList []*NodeGroupIIDInfo
			err := getAuthIIDInfoList(connectionName, &iidInfoList)
			if err != nil {
				cblog.Error(err)
				return err
			}
			castedIIDInfo, err := getAuthIIDInfoBySystemIdContain(&iidInfoList, ngInfo.IId.SystemId)
			if err != nil {
				if checkNotFoundError(err) {
					hasNodeGroup = false
				} else {
					cblog.Error(err)
					return err
				}
			}
			ngIIDInfo = *castedIIDInfo.(*NodeGroupIIDInfo)
		} else {
			err := infostore.GetByConditionsAndContain(&ngIIDInfo, CONNECTION_NAME_COLUMN, connectionName,
				OWNER_CLUSTER_NAME_COLUMN, info.IId.NameId, SYSTEM_ID_COLUMN, ngInfo.IId.SystemId)
			if err != nil {
				if checkNotFoundError(err) {
					hasNodeGroup = false
				} else {
					cblog.Error(err)
					return err
				}
			}
		}
		if hasNodeGroup {
			info.NodeGroupList[idx].IId.NameId = ngIIDInfo.NameId
		}

		// (2) ImageIID
		info.NodeGroupList[idx].ImageIID.NameId = ngInfo.ImageIID.SystemId

		// (3) KeyPair
		info.NodeGroupList[idx].KeyPairIID.NameId = getNodeGroupKeyPairNameId(connectionName, ngInfo.KeyPairIID.SystemId)

		// (4) Set Nodes' NameId to SystemId if NameId is empty
		for nodeIdx, nodeInfo := range ngInfo.Nodes {
			if nodeInfo.NameId == "" {
				info.NodeGroupList[idx].Nodes[nodeIdx].NameId = nodeInfo.SystemId
			}
		}
	}

	return nil
}

// (1) get IID:list
// (2) get ClusterInfo:list
// (3) set userIID, and ...
func ListCluster(connectionName string, rsType string, kubeconfigType string) ([]*cres.ClusterInfo, error) {
	cblog.Info("call ListCluster()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return nil, err
	}

	// (1) get IID:list
	var iidInfoList []*ClusterIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else {
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}

	var infoList []*cres.ClusterInfo
	if len(iidInfoList) <= 0 {
		infoList = []*cres.ClusterInfo{}
		return infoList, nil
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (2) Get ClusterInfo-list with IID-list
	infoList2 := []*cres.ClusterInfo{}
	for _, iidInfo := range iidInfoList {

		// No clusterSPLock here (like ListVM/ListNLB): Create/AddNodeGroup/Upgrade/Delete hold the write
		// lock during slow CSP calls (minutes), which would stall the whole list.

		// get resource(SystemId)
		clusterIID := getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})
		info, err := callDriver("GetCluster("+iidInfo.NameId+")", func() (cres.ClusterInfo, error) { return handler.GetCluster(clusterIID) })
		if err != nil {
			if checkNotFoundError(err) {
				cblog.Error(err)
				info = cres.ClusterInfo{IId: cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}}
				infoList2 = append(infoList2, &info)
				continue
			}
			cblog.Error(err)
			return nil, err
		}

		// (3) set ResourceInfo(IID.NameId)
		// set ResourceInfo
		info.IId = getUserIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})

		// Replace placeholders in kubeconfig with actual values
		if info.AccessInfo.Kubeconfig != "" {
			if strings.Contains(info.AccessInfo.Kubeconfig, "CONNECTION_NAME_PLACEHOLDER") {
				info.AccessInfo.Kubeconfig = strings.ReplaceAll(info.AccessInfo.Kubeconfig, "CONNECTION_NAME_PLACEHOLDER", connectionName)
			}
			if strings.Contains(info.AccessInfo.Kubeconfig, "CLUSTER_NAME_PLACEHOLDER") {
				info.AccessInfo.Kubeconfig = strings.ReplaceAll(info.AccessInfo.Kubeconfig, "CLUSTER_NAME_PLACEHOLDER", iidInfo.NameId)
			}
		}

		// Convert to CSP native kubeconfig if requested
		if kubeconfigType == "native" && info.AccessInfo.Kubeconfig != "" {
			nativeKubeconfig, err := convertToNativeKubeConfig(connectionName, &info)
			if err != nil {
				cblog.Warn("Failed to convert to native kubeconfig, using default: " + err.Error())
			} else if nativeKubeconfig != "" {
				info.AccessInfo.Kubeconfig = nativeKubeconfig
			}
		}

		// set used Resources's userIID
		err = setResourcesNameId(connectionName, &info)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}

		infoList2 = append(infoList2, &info)
	}

	return infoList2, nil
}

// (1) get IID(NameId)
// (2) get resource(SystemId)
// (3) set ResourceInfo(IID.NameId)
func GetCluster(connectionName string, rsType string, clusterName string, kubeconfigType string) (*cres.ClusterInfo, error) {
	cblog.Info("call GetCluster()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return nil, err
	}

	clusterName, err = EmptyCheckAndTrim("clusterName", clusterName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	clusterSPLock.RLock(connectionName, clusterName)
	defer clusterSPLock.RUnlock(connectionName, clusterName)

	// (1) get IID(NameId)
	var iidInfoList []*ClusterIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else {
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}
	var iidInfo *ClusterIIDInfo
	var bool_ret = false
	for _, OneIIdInfo := range iidInfoList {
		if OneIIdInfo.NameId == clusterName {
			iidInfo = OneIIdInfo
			bool_ret = true
			break
		}
	}
	if !bool_ret {
		err := fmt.Errorf("%s '%s' does not exist in connection '%s'", RSTypeString(rsType), clusterName, connectionName)
		cblog.Error(err)
		return nil, err
	}

	// (2) get resource(SystemId)
	info, err := handler.GetCluster(getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}))
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (3) set ResourceInfo(IID.NameId)
	// set ResourceInfo
	info.IId = getUserIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})

	// Replace placeholders in kubeconfig with actual values
	if info.AccessInfo.Kubeconfig != "" {
		if strings.Contains(info.AccessInfo.Kubeconfig, "CONNECTION_NAME_PLACEHOLDER") {
			info.AccessInfo.Kubeconfig = strings.ReplaceAll(info.AccessInfo.Kubeconfig, "CONNECTION_NAME_PLACEHOLDER", connectionName)
		}
		if strings.Contains(info.AccessInfo.Kubeconfig, "CLUSTER_NAME_PLACEHOLDER") {
			info.AccessInfo.Kubeconfig = strings.ReplaceAll(info.AccessInfo.Kubeconfig, "CLUSTER_NAME_PLACEHOLDER", clusterName)
		}
	}

	// Convert to CSP native kubeconfig if requested
	if kubeconfigType == "native" && info.AccessInfo.Kubeconfig != "" {
		nativeKubeconfig, err := convertToNativeKubeConfig(connectionName, &info)
		if err != nil {
			cblog.Warn("Failed to convert to native kubeconfig, using default: " + err.Error())
		} else if nativeKubeconfig != "" {
			info.AccessInfo.Kubeconfig = nativeKubeconfig
		}
	}

	// set used Resources's userIID
	err = setResourcesNameId(connectionName, &info)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	return &info, nil
}

// Generate Token for Cluster Authentication
// (1) get IID(NameId)
// (2) generate token using driver
func GenerateClusterToken(connectionName string, clusterName string) (cres.ClusterToken, error) {
	cblog.Info("call GenerateClusterToken()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterToken{}, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return cres.ClusterToken{}, err
	}

	clusterName, err = EmptyCheckAndTrim("clusterName", clusterName)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterToken{}, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterToken{}, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return cres.ClusterToken{}, err
	}

	clusterSPLock.RLock(connectionName, clusterName)
	defer clusterSPLock.RUnlock(connectionName, clusterName)

	// (1) get IID(NameId)
	var iidInfoList []*ClusterIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return cres.ClusterToken{}, err
		}
	} else {
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return cres.ClusterToken{}, err
		}
	}
	var iidInfo *ClusterIIDInfo
	var bool_ret = false
	for _, OneIIdInfo := range iidInfoList {
		if OneIIdInfo.NameId == clusterName {
			iidInfo = OneIIdInfo
			bool_ret = true
			break
		}
	}
	if !bool_ret {
		err := fmt.Errorf("%s '%s' does not exist in connection '%s'", RSTypeString(CLUSTER), clusterName, connectionName)
		cblog.Error(err)
		return cres.ClusterToken{}, err
	}

	// (2) generate token using driver
	token, err := handler.GenerateClusterToken(getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}))
	if err != nil {
		cblog.Error(err)
		return cres.ClusterToken{}, err
	}

	return token, nil
}

// (1) check exist(NameID)
// (2) add NodeGroup
// (3) Get ClusterInfo
// (4) Set ResoureInfo
func AddNodeGroup(connectionName string, rsType string, clusterName string, reqInfo cres.NodeGroupInfo, IDTransformMode string) (*cres.ClusterInfo, error) {
	cblog.Info("call AddNodeGroup()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return nil, err
	}

	clusterName, err = EmptyCheckAndTrim("clusterName", clusterName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	providerName, err := ccm.GetProviderNameByConnectionName(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	//+++++++++++++++++++++ Set NodeGroupInfo's SystemId
	// (1) ImageIID
	reqInfo.ImageIID.SystemId = reqInfo.ImageIID.NameId

	// (2) KeyPair
	// Mark the KeyPair as in use until this NodeGroup add ends (see InUseRegistry.go); its RLock is
	// held only while resolving the IID, not during the long CSP call.
	createRefs := registerCreateRefs(connectionName, createRefTargets{
		OwnerKind: "NodeGroup",
		OwnerName: clusterName + "/" + reqInfo.IId.NameId,
		KeyName:   reqInfo.KeyPairIID.NameId,
	})
	defer createRefs.release()

	var refLocks refRLocks
	defer refLocks.release()
	refLocks.rLock(keySPLock, connectionName, reqInfo.KeyPairIID.NameId)

	var keyIIDInfo KeyIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		var iidInfoList []*KeyIIDInfo
		err := getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, reqInfo.KeyPairIID.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		keyIIDInfo = *castedIIDInfo.(*KeyIIDInfo)
	} else {
		err = infostore.GetByConditions(&keyIIDInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, reqInfo.KeyPairIID.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}
	reqInfo.KeyPairIID = getDriverIID(cres.IID{NameId: keyIIDInfo.NameId, SystemId: keyIIDInfo.SystemId})
	//+++++++++++++++++++++++++++++++++++++++++++
	refLocks.release()

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	clusterSPLock.Lock(connectionName, clusterName)
	defer clusterSPLock.Unlock(connectionName, clusterName)

	if err := checkClusterNotDeleting(connectionName, clusterName); err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (1) check exist(clusterName)
	var iidInfoList []*ClusterIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else {
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}
	var iidInfo *ClusterIIDInfo
	var bool_ret = false
	for _, OneIIdInfo := range iidInfoList {
		if OneIIdInfo.NameId == clusterName {
			iidInfo = OneIIdInfo
			bool_ret = true
			break
		}
	}
	if !bool_ret {
		err := fmt.Errorf("%s '%s' does not exist in connection '%s'", RSTypeString(CLUSTER), clusterName, connectionName)
		cblog.Error(err)
		return nil, err
	}

	// (1) check exist(NameID)
	isExist, err := infostore.HasBy3Conditions(&NodeGroupIIDInfo{}, CONNECTION_NAME_COLUMN, iidInfo.ConnectionName, OWNER_CLUSTER_NAME_COLUMN, clusterName, NAME_ID_COLUMN, reqInfo.IId.NameId)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}
	if isExist {
		err := fmt.Errorf("%s '%s' already exists in connection '%s'", RSTypeString(rsType), reqInfo.IId.NameId, connectionName)
		cblog.Error(err)
		return nil, err
	}

	// refine RootDisk and RootDiskSize in reqInfo(NodeGroupInfo)
	if err := translateRootDiskInfo(providerName, &reqInfo); err != nil {
		cblog.Error(err)
		return nil, err
	}

	nodeGroupUUID := ""
	if GetID_MGMT(IDTransformMode) == "ON" { // Use IID Management
		nodeGroupUUID, err = iidm.New(connectionName, NODEGROUP, reqInfo.IId.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else { // No Use IID Management
		nodeGroupUUID = reqInfo.IId.NameId
	}

	// driverIID
	nodeGroupNameId := reqInfo.IId.NameId
	driverIId := cres.IID{NameId: nodeGroupUUID, SystemId: ""}
	reqInfo.IId = driverIId

	// (2) add a NodeGroup into CSP
	ngInfo, err := handler.AddNodeGroup(getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}), reqInfo)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	if isNCPTemporaryNodeGroupID(providerName, ngInfo.IId.SystemId) {
		waitInfoList, waitErr := waitForNCPNodeGroupSystemIDs(
			handler,
			providerName,
			getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}),
			[]cres.NodeGroupInfo{ngInfo},
		)
		if waitErr != nil {
			// The NodeGroup exists in NCP, but its InstanceNo is not assigned yet, and NCP removes a
			// NodeGroup only by InstanceNo, so it cannot be rolled back. Store it with the temporary ID
			// so that Spider keeps managing it; the ID is refreshed later (see refreshNCPNodeGroupIIDs).
			cblog.Warnf("NodeGroup %s is stored with a temporary ID: %v", nodeGroupNameId, waitErr)
		} else {
			ngInfo = waitInfoList[0]
		}
	}

	ngSpiderIId := cres.IID{NameId: nodeGroupNameId, SystemId: nodeGroupUUID + ":" + ngInfo.IId.SystemId}
	err2 := infostore.Insert(&NodeGroupIIDInfo{ConnectionName: iidInfo.ConnectionName, NameId: ngSpiderIId.NameId, SystemId: ngSpiderIId.SystemId,
		OwnerClusterName: clusterName})
	if err2 != nil {
		cblog.Error(err2)
		// rollback
		// (1) for resource
		cblog.Info("<<ROLLBACK:TRY:NODEGROUP-CSP>> " + ngInfo.IId.SystemId)
		_, err3 := handler.RemoveNodeGroup(getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}), ngInfo.IId)
		if err3 != nil {
			cblog.Error(err3)
			return nil, errors.New(err2.Error() + ", " + err3.Error())
		}
		return nil, err2
	}

	// (3) Get ClusterInfo
	info, err := handler.GetCluster(getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}))
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (4) set ResourceInfo(IID.NameId)
	// set ResourceInfo
	info.IId = getUserIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})

	// set used Resources's userIID
	err = setResourcesNameId(connectionName, &info)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	return &info, nil
}

func translateRootDiskInfo(providerName string, reqInfo *cres.NodeGroupInfo) error {

	// get Provider's Meta Info
	cloudOSMetaInfo, err := cim.GetCloudOSMetaInfo(providerName)
	if err != nil {
		cblog.Error(err)
		return err
	}

	// for Root Disk Type
	switch strings.ToUpper(reqInfo.RootDiskType) {
	case "", "DEFAULT": // bypass
		reqInfo.RootDiskType = ""
	default: // TYPE1, TYPE2, TYPE3, ... or "pd-balanced", check validation, bypass
		// TYPE2, ...
		if strings.Contains(strings.ToUpper(reqInfo.RootDiskType), "TYPE") {
			strType := strings.ToUpper(reqInfo.RootDiskType)
			typeNum, convErr := strconv.Atoi(strings.ReplaceAll(strType, "TYPE", "")) // "TYPE2" => "2" => 2
			if convErr != nil || typeNum < 1 {
				return fmt.Errorf("RootDiskType '%s' is not valid: use TYPE1, TYPE2, ..., DEFAULT or a disk type of the CSP", reqInfo.RootDiskType)
			}
			typeMax := len(cloudOSMetaInfo.RootDiskType)
			if typeMax == 0 {
				return fmt.Errorf("RootDiskType '%s' is not valid: %s has no root disk types; use DEFAULT", reqInfo.RootDiskType, providerName)
			}
			if typeNum > typeMax {
				typeNum = typeMax
			}
			reqInfo.RootDiskType = cloudOSMetaInfo.RootDiskType[typeNum-1]
		}
	}

	// for Root Disk Size
	switch strings.ToUpper(reqInfo.RootDiskSize) {
	case "", "DEFAULT": // bypass
		reqInfo.RootDiskSize = ""
	default: // "100", bypass
		err := validateRootDiskSize(reqInfo.RootDiskSize)
		if err != nil {
			errMSG := reqInfo.RootDiskSize + " is not a valid Root Disk Size: " + err.Error() + "!"
			cblog.Error(errMSG)
			return errors.New(errMSG)
		}
	}
	return nil
}

func SetNodeGroupAutoScaling(connectionName string, clusterName string, nodeGroupName string, on bool) (bool, error) {
	cblog.Info("call SetNodeGroupAutoScaling()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return false, err
	}

	clusterName, err = EmptyCheckAndTrim("clusterName", clusterName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	nodeGroupName, err = EmptyCheckAndTrim("nodeGroupName", nodeGroupName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	clusterSPLock.Lock(connectionName, clusterName)
	defer clusterSPLock.Unlock(connectionName, clusterName)

	if err := checkClusterNotDeleting(connectionName, clusterName); err != nil {
		cblog.Error(err)
		return false, err
	}

	// (1) Check the Cluster existence(clusetName) and Get the Cluster's DriverIID and the NodeGroup's DriverIID
	cluserDriverIID, nodeGroupDriverIID, err := getClusterDriverIIDNodeGroupDriverIID(connectionName, clusterName, nodeGroupName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	// NCP: a NodeGroup stored with a temporary ID gets its real ID first
	nodeGroupDriverIID, err = resolveNCPNodeGroupDriverIID(handler, connectionName, clusterName, cluserDriverIID, nodeGroupDriverIID)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	// (2) Set the NodeGroup AutoScaling On/Off
	boolRet, err := handler.SetNodeGroupAutoScaling(cluserDriverIID, nodeGroupDriverIID, on)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	return boolRet, nil
}

func getClusterDriverIIDNodeGroupDriverIID(connectionName string, clusterName string, nodeGroupName string) (cres.IID, cres.IID, error) {

	// (1) Check the Cluster existence(clusetName) and Get the Cluster's DriverIID
	clusterDriverIID, err := getClusterDriverIID(connectionName, clusterName)
	if err != nil {
		cblog.Error(err)
		return cres.IID{}, cres.IID{}, err
	}

	// (2) Get NodeGroup's DriverIID
	var ngIIdInfoList []*NodeGroupIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		// 1. get Cluster IIDInfo
		var iidInfoList []*ClusterIIDInfo
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return cres.IID{}, cres.IID{}, err
		}
		castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, clusterName)
		if err != nil {
			cblog.Error(err)
			return cres.IID{}, cres.IID{}, err
		}
		clusterIIDInfo := *castedIIDInfo.(*ClusterIIDInfo)

		// 2. get Nodegroup Info List in ConnectionName of Cluster IIDInfo
		err = infostore.ListByConditions(&ngIIdInfoList, CONNECTION_NAME_COLUMN, clusterIIDInfo.ConnectionName, OWNER_CLUSTER_NAME_COLUMN, clusterName)
		if err != nil {
			cblog.Error(err)
			return cres.IID{}, cres.IID{}, err
		}
	} else {
		err = infostore.ListByConditions(&ngIIdInfoList, CONNECTION_NAME_COLUMN, connectionName, OWNER_CLUSTER_NAME_COLUMN, clusterName)
		if err != nil {
			cblog.Error(err)
			return cres.IID{}, cres.IID{}, err
		}
	}
	var ngIIdInfo *NodeGroupIIDInfo
	var bool_ret = false
	for _, OneIIdInfo := range ngIIdInfoList {
		if OneIIdInfo.NameId == nodeGroupName {
			ngIIdInfo = OneIIdInfo
			bool_ret = true
			break
		}
	}
	if !bool_ret {
		err := fmt.Errorf("%s '%s' does not exist in connection '%s'", RSTypeString(NODEGROUP), nodeGroupName, connectionName)
		cblog.Error(err)
		return cres.IID{}, cres.IID{}, err
	}

	return clusterDriverIID, getDriverIID(cres.IID{NameId: ngIIdInfo.NameId, SystemId: ngIIdInfo.SystemId}), nil
}

// Check the Cluster existence(clusetName) and Get the Cluster's DriverIID
func getClusterDriverIID(connectionName string, clusterName string) (cres.IID, error) {

	// (1) Get Cluster's SpiderIID
	var iidInfoList []*ClusterIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		err := getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return cres.IID{}, err
		}
	} else {
		err := infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return cres.IID{}, err
		}
	}
	var iidInfo *ClusterIIDInfo
	var bool_ret = false
	for _, OneIIdInfo := range iidInfoList {
		if OneIIdInfo.NameId == clusterName {
			iidInfo = OneIIdInfo
			bool_ret = true
			break
		}
	}
	if !bool_ret {
		err := fmt.Errorf("%s '%s' does not exist in connection '%s'", RSTypeString(CLUSTER), clusterName, connectionName)
		cblog.Error(err)
		return cres.IID{}, err
	}

	return getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}), nil
}

func ChangeNodeGroupScaling(connectionName string, clusterName string, nodeGroupName string,
	DesiredNodeSize int, MinNodeSize int, MaxNodeSize int) (cres.NodeGroupInfo, error) {
	cblog.Info("call ChangeNodeGroupScaling()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupInfo{}, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return cres.NodeGroupInfo{}, err
	}

	clusterName, err = EmptyCheckAndTrim("clusterName", clusterName)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupInfo{}, err
	}

	nodeGroupName, err = EmptyCheckAndTrim("nodeGroupName", nodeGroupName)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupInfo{}, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupInfo{}, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupInfo{}, err
	}

	clusterSPLock.Lock(connectionName, clusterName)
	defer clusterSPLock.Unlock(connectionName, clusterName)

	if err := checkClusterNotDeleting(connectionName, clusterName); err != nil {
		cblog.Error(err)
		return cres.NodeGroupInfo{}, err
	}

	// (1) Check the Cluster existence(clusetName) and Get the Cluster's DriverIID and the NodeGroup's DriverIID
	cluserDriverIID, nodeGroupDriverIID, err := getClusterDriverIIDNodeGroupDriverIID(connectionName, clusterName, nodeGroupName)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupInfo{}, err
	}

	// NCP: a NodeGroup stored with a temporary ID gets its real ID first
	nodeGroupDriverIID, err = resolveNCPNodeGroupDriverIID(handler, connectionName, clusterName, cluserDriverIID, nodeGroupDriverIID)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupInfo{}, err
	}

	// (2) Change NodeGroup Scaling Size
	ngInfo, err := handler.ChangeNodeGroupScaling(cluserDriverIID, nodeGroupDriverIID, DesiredNodeSize, MinNodeSize, MaxNodeSize)
	if err != nil {
		cblog.Error(err)
		return cres.NodeGroupInfo{}, err
	}

	// ++++++++++++++++++
	// (1) NodeGroup IID
	var ngIIDInfo NodeGroupIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		var iidInfoList []*NodeGroupIIDInfo
		err := getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return cres.NodeGroupInfo{}, err
		}
		castedIIDInfo, err := getAuthIIDInfoBySystemIdContain(&iidInfoList, ngInfo.IId.SystemId)
		if err != nil {
			cblog.Error(err)
			return cres.NodeGroupInfo{}, err
		}
		ngIIDInfo = *castedIIDInfo.(*NodeGroupIIDInfo)
	} else {
		err = infostore.GetByContain(&ngIIDInfo, CONNECTION_NAME_COLUMN, connectionName, SYSTEM_ID_COLUMN, ngInfo.IId.SystemId)
		if err != nil {
			cblog.Error(err)
			return cres.NodeGroupInfo{}, err
		}
	}
	ngInfo.IId.NameId = ngIIDInfo.NameId

	// (2) ImageIID
	ngInfo.ImageIID.NameId = ngInfo.ImageIID.SystemId

	// (3) Get KeyPair NameId with SystemId
	// The scaling change is already applied, so a KeyPair mapping miss must not fail this call.
	ngInfo.KeyPairIID.NameId = getNodeGroupKeyPairNameId(connectionName, ngInfo.KeyPairIID.SystemId)

	return ngInfo, nil
}

// getNodeGroupKeyPairNameId returns the NameId of the node group's KeyPair registered in Spider.
// It returns "" when the KeyPair cannot be resolved, without failing the caller, as the VM KeyPair
// mapping does: some CSPs do not expose the KeyPair of a node group (e.g., IBM IKS), and the KeyPair
// may not be registered in Spider.
func getNodeGroupKeyPairNameId(connectionName string, keySystemId string) string {
	if keySystemId == "" {
		return ""
	}

	var iidInfoList []*KeyIIDInfo
	var err error
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
	} else {
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
	}
	if err != nil {
		cblog.Info(err)
		return ""
	}

	// Azure resource IDs are case-insensitive, and Azure APIs return the resource group name
	// in different cases (e.g., KOREACENTRAL from SSH Public Keys, koreacentral from AKS).
	ignoreCase := false
	providerName, err := ccm.GetProviderNameByConnectionName(connectionName)
	if err != nil {
		cblog.Info(err)
	} else {
		ignoreCase = strings.EqualFold(providerName, "AZURE")
	}

	iidInfo := findKeyIIDInfoBySystemId(iidInfoList, keySystemId, ignoreCase)
	if iidInfo == nil {
		cblog.Infof("KeyPair with SystemId '%s' is not registered in connection '%s'. KeyPair NameId will remain empty.", keySystemId, connectionName)
		return ""
	}
	return iidInfo.NameId
}

// findKeyIIDInfoBySystemId finds the KeyPair whose CSP ID equals keySystemId.
// The stored SystemId is "<driver NameId>:<CSP ID>". If no CSP ID equals keySystemId,
// it falls back to a substring match of the stored SystemId.
func findKeyIIDInfoBySystemId(iidInfoList []*KeyIIDInfo, keySystemId string, ignoreCase bool) *KeyIIDInfo {
	if keySystemId == "" {
		return nil
	}

	normalize := func(s string) string {
		if ignoreCase {
			return strings.ToLower(s)
		}
		return s
	}
	target := normalize(keySystemId)

	for _, iidInfo := range iidInfoList {
		cspId := getDriverSystemId(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})
		if normalize(cspId) == target {
			return iidInfo
		}
	}
	for _, iidInfo := range iidInfoList {
		if strings.Contains(normalize(iidInfo.SystemId), target) {
			return iidInfo
		}
	}
	return nil
}

func RemoveNodeGroup(connectionName string, clusterName string, nodeGroupName string, force string) (bool, error) {
	cblog.Info("call RemoveNodeGroup()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return false, err
	}

	clusterName, err = EmptyCheckAndTrim("clusterName", clusterName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	nodeGroupName, err = EmptyCheckAndTrim("nodeGroupName", nodeGroupName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	// Hold the write lock only while looking up the IIDs and requesting the removal to the CSP.
	// The wait until the NodeGroup disappears runs without the lock, like DeleteCluster.
	clusterSPLock.Lock(connectionName, clusterName)
	locked := true
	unlock := func() {
		if locked {
			clusterSPLock.Unlock(connectionName, clusterName)
			locked = false
		}
	}
	defer unlock()

	if err := checkClusterNotDeleting(connectionName, clusterName); err != nil {
		cblog.Error(err)
		return false, err
	}

	// (1) Check the Cluster existence(clusetName) and Get the Cluster's DriverIID and the NodeGroup's DriverIID
	cluserDriverIID, nodeGroupDriverIID, err := getClusterDriverIIDNodeGroupDriverIID(connectionName, clusterName, nodeGroupName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	// NCP: a NodeGroup stored with a temporary ID gets its real ID first
	nodeGroupDriverIID, err = resolveNCPNodeGroupDriverIID(handler, connectionName, clusterName, cluserDriverIID, nodeGroupDriverIID)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	// (2) Remove the NodeGroup from the Cluster
	result, err := handler.RemoveNodeGroup(cluserDriverIID, nodeGroupDriverIID)
	if err != nil {
		cblog.Error(err)
		if checkNotFoundError(err) {
			// if not found in CSP, continue
			force = "true"
		} else if force != "true" {
			return false, err
		}
	}

	if force != "true" {
		if !result {
			return result, nil
		}
	}

	// Many CSPs remove a NodeGroup asynchronously. Wait until the CSP no longer lists it,
	// so that its metadata is not deleted while the NodeGroup still exists.
	// Release the lock meanwhile, and mark the cluster so that its other changes are rejected.
	if force != "true" {
		markClusterBusy(connectionName, clusterName, fmt.Sprintf("NodeGroup '%s' is being removed from Cluster '%s'", nodeGroupName, clusterName))
		unlock()
		err = waitNodeGroupRemoved(handler, connectionName, cluserDriverIID, nodeGroupDriverIID)
		clusterSPLock.Lock(connectionName, clusterName)
		locked = true
		unmarkClusterDeleting(connectionName, clusterName)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	}

	// (3) delete IID
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		_, err = infostore.DeleteByConditions(&NodeGroupIIDInfo{}, NAME_ID_COLUMN, nodeGroupName, OWNER_CLUSTER_NAME_COLUMN, clusterName)
		if err != nil {
			cblog.Error(err)
			if force != "true" {
				return false, err
			}
		}
	} else {
		_, err = infostore.DeleteBy3Conditions(&NodeGroupIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nodeGroupName,
			OWNER_CLUSTER_NAME_COLUMN, clusterName)
		if err != nil {
			cblog.Error(err)
			if force != "true" {
				return false, err
			}
		}
	}

	return result, nil
}

func RemoveCSPNodeGroup(connectionName string, clusterName string, systemID string) (bool, error) {
	cblog.Info("call RemoveNodeGroup()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return false, err
	}

	clusterName, err = EmptyCheckAndTrim("clusterName", clusterName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	systemID, err = EmptyCheckAndTrim("systemID", systemID)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	// serialize with the other NodeGroup/Cluster changes of this cluster (like RemoveNodeGroup)
	clusterSPLock.Lock(connectionName, clusterName)
	defer clusterSPLock.Unlock(connectionName, clusterName)

	if err := checkClusterNotDeleting(connectionName, clusterName); err != nil {
		cblog.Error(err)
		return false, err
	}

	// Check the Cluster existence(clusetName) and Get the Cluster's DriverIID
	clusterDriverIID, err := getClusterDriverIID(connectionName, clusterName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	iid := cres.IID{NameId: "", SystemId: systemID}

	// delete Resource(SystemId)
	result := false
	result, err = handler.RemoveNodeGroup(clusterDriverIID, iid)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	return result, nil
}

func UpgradeCluster(connectionName string, clusterName string, newVersion string) (cres.ClusterInfo, error) {
	cblog.Info("call UpgradeCluster()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterInfo{}, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return cres.ClusterInfo{}, err
	}

	clusterName, err = EmptyCheckAndTrim("clusterName", clusterName)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterInfo{}, err
	}

	newVersion, err = EmptyCheckAndTrim("newVersion", newVersion)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterInfo{}, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterInfo{}, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return cres.ClusterInfo{}, err
	}

	clusterSPLock.Lock(connectionName, clusterName)
	defer clusterSPLock.Unlock(connectionName, clusterName)

	if err := checkClusterNotDeleting(connectionName, clusterName); err != nil {
		cblog.Error(err)
		return cres.ClusterInfo{}, err
	}

	// (1) Check the Cluster existence(clusetName) and Get the Cluster's DriverIID
	cluserDriverIID, err := getClusterDriverIID(connectionName, clusterName)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterInfo{}, err
	}

	// (2) Upgrade the Cluster
	clusterInfo, err := handler.UpgradeCluster(cluserDriverIID, newVersion)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterInfo{}, err
	}

	// ++++++++++++++++++
	// set ClusterIID
	clusterInfo.IId.NameId = clusterName

	// set used Resources's userIID
	err = setResourcesNameId(connectionName, &clusterInfo)
	if err != nil {
		cblog.Error(err)
		return cres.ClusterInfo{}, err
	}

	return clusterInfo, nil
}

func DeleteCluster(connectionName string, rsType string, nameID string, force string) (bool, error) {
	cblog.Info("call DeleteCluster()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	if err := checkCapability(connectionName, CLUSTER_HANDLER); err != nil {
		return false, err
	}

	nameID, err = EmptyCheckAndTrim("nameID", nameID)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	handler, err := cldConn.CreateClusterHandler()
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	// Hold the write lock only while looking up the IID and requesting the deletion to the CSP.
	// The wait until the cluster disappears is read-only polling, so it runs without the lock,
	// otherwise GET/List of this cluster would be blocked for the whole deletion time.
	clusterSPLock.Lock(connectionName, nameID)
	locked := true
	unlock := func() {
		if locked {
			clusterSPLock.Unlock(connectionName, nameID)
			locked = false
		}
	}
	defer unlock()

	// a delete of this cluster is already waiting for the CSP (it released the lock): reject this one
	if err := checkClusterNotDeleting(connectionName, nameID); err != nil {
		cblog.Error(err)
		return false, err
	}

	// (1) get spiderIID for creating driverIID
	var iidInfo *ClusterIIDInfo
	var iidInfoList []*ClusterIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	} else {
		err = infostore.ListByCondition(&iidInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	}
	var bool_ret = false
	for _, OneIIdInfo := range iidInfoList {
		if OneIIdInfo.NameId == nameID {
			iidInfo = OneIIdInfo
			bool_ret = true
			break
		}
	}
	if !bool_ret {
		err := fmt.Errorf("%s '%s' does not exist in connection '%s'", RSTypeString(rsType), nameID, connectionName)
		cblog.Error(err)
		return false, err
	}

	// (2) delete Resource(SystemId)
	driverIId := getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})
	result := false

	result, err = handler.DeleteCluster(driverIId)
	if err != nil {
		cblog.Error(err)
		if checkNotFoundError(err) {
			// if not found in CSP, continue
			force = "true"
		} else if force != "true" {
			return false, err
		}
	}

	if force != "true" {
		if !result {
			return result, nil
		}
	}

	// Release the lock while waiting for the CSP to finish the deletion. Mark the cluster as being
	// deleted first, so that other changes of it (Delete, AddNodeGroup, Upgrade, Unregister, ...),
	// which would get the lock meanwhile, are rejected right away.
	deleteRequestedAt := time.Now()
	markClusterDeleting(connectionName, nameID)
	defer unmarkClusterDeleting(connectionName, nameID)
	unlock()

	// Wait until the cluster is not found in CSP, like VM deletion flow.
	waiter := NewWaiter(15, 600)
	for {
		var info cres.ClusterInfo
		info, err = handler.GetCluster(driverIId)
		if err != nil {
			if checkNotFoundError(err) {
				break
			}
			cblog.Error(err)
			if force != "true" {
				return false, err
			}
			break
		}

		if progressErr := checkClusterDeleteProgress(info.Status, time.Since(deleteRequestedAt)); progressErr != nil {
			err = fmt.Errorf("[%s] Failed to delete Cluster %s: %v", connectionName, driverIId.NameId, progressErr)
			cblog.Error(err)
			if force != "true" {
				return false, err
			}
			break
		}

		if !waiter.Wait() {
			err = fmt.Errorf("[%s] Failed to delete Cluster %s. (Timeout=%v)", connectionName, driverIId.NameId, waiter.Timeout)
			cblog.Error(err)
			if force != "true" {
				return false, err
			}
			break
		}
	}

	// re-acquire the lock to delete the metadata
	clusterSPLock.Lock(connectionName, nameID)
	locked = true

	// (3) delete IID
	// delete all nodegroups of target Cluster first
	_, err = infostore.DeleteByConditions(&NodeGroupIIDInfo{}, CONNECTION_NAME_COLUMN, iidInfo.ConnectionName,
		OWNER_CLUSTER_NAME_COLUMN, iidInfo.NameId)
	if err != nil {
		cblog.Error(err)
		if force != "true" {
			return false, err
		}
	}

	// delete cluster IID after nodegroup IIDs
	_, err = infostore.DeleteByConditions(&ClusterIIDInfo{}, CONNECTION_NAME_COLUMN, iidInfo.ConnectionName, NAME_ID_COLUMN, nameID)
	if err != nil {
		cblog.Error(err)
		if force != "true" {
			return false, err
		}
	}

	return result, nil
}

// clusterDeleteGracePeriod is how long DeleteCluster's wait accepts a cluster status other than
// Deleting, so that the CSP has time to switch the cluster to its deleting state.
const clusterDeleteGracePeriod = 60 * time.Second

// checkClusterDeleteProgress returns an error if the cluster is still not being deleted after the
// grace period. Then the CSP refused or gave up on the delete (e.g. NHN DELETE_FAILED, Alibaba
// delete_failed or IBM delete_failed, which the drivers report as Inactive), and waiting for the
// timeout would only delay the error.
func checkClusterDeleteProgress(status cres.ClusterStatus, elapsed time.Duration) error {
	if status == cres.ClusterDeleting || elapsed < clusterDeleteGracePeriod {
		return nil
	}
	return fmt.Errorf("the cluster is not being deleted (status: %s)", status)
}

func CountAllClusters() (int64, error) {
	var info ClusterIIDInfo
	count, err := infostore.CountAllNameIDs(&info)
	if err != nil {
		cblog.Error(err)
		return count, err
	}

	return count, nil
}

func CountClustersByConnection(connectionName string) (int64, error) {
	var info ClusterIIDInfo
	count, err := infostore.CountNameIDsByConnection(&info, connectionName)
	if err != nil {
		cblog.Error(err)
		return count, err
	}

	return count, nil
}

// convertToNativeKubeConfig generates CSP native kubeconfig for AWS and GCP.
// AWS: uses aws-iam-authenticator exec plugin
// GCP: uses gke-gcloud-auth-plugin exec plugin
// For other CSPs, returns empty string (no conversion needed, they already use static kubeconfig).
func convertToNativeKubeConfig(connectionName string, info *cres.ClusterInfo) (string, error) {
	providerName, err := ccm.GetProviderNameByConnectionName(connectionName)
	if err != nil {
		return "", fmt.Errorf("failed to get provider name: %w", err)
	}

	providerName = strings.ToUpper(providerName)

	switch providerName {
	case "AWS":
		return generateAWSNativeKubeConfig(info), nil
	case "GCP":
		return generateGCPNativeKubeConfig(info), nil
	default:
		// Other CSPs already use static kubeconfig, no conversion needed
		return "", nil
	}
}

// generateAWSNativeKubeConfig generates kubeconfig using aws-iam-authenticator exec plugin
func generateAWSNativeKubeConfig(info *cres.ClusterInfo) string {
	// Extract cluster name from IId
	clusterName := info.IId.NameId
	if info.IId.SystemId != "" {
		clusterName = info.IId.SystemId
	}

	// Parse CA data and endpoint from existing kubeconfig or AccessInfo
	endpoint := info.AccessInfo.Endpoint
	caData := extractCADataFromKubeconfig(info.AccessInfo.Kubeconfig)

	return fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- cluster:
    server: %s
    certificate-authority-data: %s
  name: %s
contexts:
- context:
    cluster: %s
    user: aws-iam-user
  name: %s
current-context: %s
users:
- name: aws-iam-user
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1beta1
      interactiveMode: Never
      command: aws-iam-authenticator
      args:
      - token
      - -i
      - %s
`, endpoint, caData, clusterName, clusterName, clusterName, clusterName, clusterName)
}

// generateGCPNativeKubeConfig generates kubeconfig using gke-gcloud-auth-plugin exec plugin
func generateGCPNativeKubeConfig(info *cres.ClusterInfo) string {
	// Extract cluster name from IId
	clusterName := info.IId.NameId

	// Parse CA data and endpoint from existing kubeconfig or AccessInfo
	endpoint := info.AccessInfo.Endpoint
	caData := extractCADataFromKubeconfig(info.AccessInfo.Kubeconfig)

	// Ensure endpoint has https:// prefix
	if !strings.HasPrefix(endpoint, "https://") {
		endpoint = "https://" + endpoint
	}

	return fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- cluster:
    server: %s
    certificate-authority-data: %s
  name: %s
contexts:
- context:
    cluster: %s
    user: gcp-gke-user
  name: %s
current-context: %s
users:
- name: gcp-gke-user
  user:
    exec:
      apiVersion: client.authentication.k8s.io/v1beta1
      command: gke-gcloud-auth-plugin
      installHint: Install gke-gcloud-auth-plugin for use with kubectl by following
        https://cloud.google.com/kubernetes-engine/docs/how-to/cluster-access-for-kubectl#install_plugin
      provideClusterInfo: true
`, endpoint, caData, clusterName, clusterName, clusterName, clusterName)
}

// extractCADataFromKubeconfig extracts certificate-authority-data from kubeconfig string
func extractCADataFromKubeconfig(kubeconfig string) string {
	for _, line := range strings.Split(kubeconfig, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "certificate-authority-data:") {
			return strings.TrimSpace(strings.TrimPrefix(trimmed, "certificate-authority-data:"))
		}
	}
	return ""
}

// clusterCreateRefTargets lists the VPC, Subnets, SecurityGroups and KeyPairs a CreateCluster refers to.
func clusterCreateRefTargets(reqInfo cres.ClusterInfo) createRefTargets {
	t := createRefTargets{
		OwnerKind: "Cluster",
		OwnerName: reqInfo.IId.NameId,
		VPCName:   reqInfo.Network.VpcIID.NameId,
	}
	for _, sn := range reqInfo.Network.SubnetIIDs {
		t.SubnetNames = append(t.SubnetNames, sn.NameId)
	}
	for _, sg := range reqInfo.Network.SecurityGroupIIDs {
		t.SGNames = append(t.SGNames, sg.NameId)
	}
	keyNames := []string{}
	for _, ng := range reqInfo.NodeGroupList {
		keyNames = append(keyNames, ng.KeyPairIID.NameId)
	}
	// createRefTargets has one KeyName; register the other KeyPairs through extra targets
	if names := uniqueNames(keyNames); len(names) > 0 {
		t.KeyName = names[0]
		t.extraKeyNames = names[1:]
	}
	return t
}

// clustersDeleting marks the clusters whose DeleteCluster or RemoveNodeGroup released the cluster lock
// while waiting for the CSP to finish. Changes of such a cluster are rejected right away.
var clustersDeleting = struct {
	sync.Mutex
	m map[string]string // "<connection>/<cluster name>" -> reason for the rejection
}{m: map[string]string{}}

func clusterDeletingKey(connectionName, clusterName string) string {
	return inUseConn(connectionName) + "/" + clusterName
}

func markClusterDeleting(connectionName, clusterName string) {
	markClusterBusy(connectionName, clusterName, fmt.Sprintf("Cluster '%s' is being deleted in connection '%s'", clusterName, connectionName))
}

// markClusterBusy marks the cluster with the reason that checkClusterNotDeleting returns.
// The caller should hold the cluster's write lock and have checked checkClusterNotDeleting.
func markClusterBusy(connectionName, clusterName, reason string) {
	clustersDeleting.Lock()
	defer clustersDeleting.Unlock()
	clustersDeleting.m[clusterDeletingKey(connectionName, clusterName)] = reason
}

func unmarkClusterDeleting(connectionName, clusterName string) {
	clustersDeleting.Lock()
	defer clustersDeleting.Unlock()
	delete(clustersDeleting.m, clusterDeletingKey(connectionName, clusterName))
}

// checkClusterNotDeleting returns an error if the cluster is being deleted
// or one of its NodeGroups is being removed.
// The caller should hold the cluster's write lock.
func checkClusterNotDeleting(connectionName, clusterName string) error {
	clustersDeleting.Lock()
	reason, busy := clustersDeleting.m[clusterDeletingKey(connectionName, clusterName)]
	clustersDeleting.Unlock()
	if busy {
		return fmt.Errorf("%s", reason)
	}
	return nil
}

// waitNodeGroupRemoved polls the cluster until the CSP no longer lists the NodeGroup
// (or the cluster itself is not found). Errors may be temporary, so they are retried until the timeout.
func waitNodeGroupRemoved(handler cres.ClusterHandler, connectionName string, clusterIID cres.IID, nodeGroupIID cres.IID) error {
	waiter := NewWaiter(15, 1200) // (sleep, timeout): removing a NodeGroup can take more than 10 minutes
	var lastErr error
	for {
		clusterInfo, err := handler.GetCluster(clusterIID)
		if err != nil {
			if checkNotFoundError(err) {
				return nil
			}
			cblog.Error(err)
			lastErr = err
		} else {
			lastErr = nil
			if !hasNodeGroup(clusterInfo.NodeGroupList, nodeGroupIID) {
				return nil
			}
		}

		if !waiter.Wait() {
			err = fmt.Errorf("[%s] Failed to remove NodeGroup %s from Cluster %s. (Timeout=%v)",
				connectionName, nodeGroupIID.NameId, clusterIID.NameId, waiter.Timeout)
			if lastErr != nil {
				err = fmt.Errorf("%v: last check error: %w", err, lastErr)
			}
			return err
		}
	}
}

// hasNodeGroup reports whether the list has the NodeGroup, matched by SystemId (or NameId if SystemId is empty).
func hasNodeGroup(nodeGroups []cres.NodeGroupInfo, nodeGroupIID cres.IID) bool {
	for _, ng := range nodeGroups {
		if nodeGroupIID.SystemId != "" {
			if ng.IId.SystemId == nodeGroupIID.SystemId {
				return true
			}
		} else if ng.IId.NameId == nodeGroupIID.NameId {
			return true
		}
	}
	return false
}

// deleteNodeGroupIIDInfos deletes the NodeGroup IIDs of a cluster from metadb (used when the cluster IID is removed).
func deleteNodeGroupIIDInfos(connectionName string, clusterName string) error {
	_, err := infostore.DeleteByConditions(&NodeGroupIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName,
		OWNER_CLUSTER_NAME_COLUMN, clusterName)
	if err != nil {
		cblog.Error(err)
	}
	return err
}

// ncpTemporaryNodeGroupSystemIDSuffix marks a NodeGroup SystemId stored before NCP assigned its InstanceNo
// (the stored SystemId is "<driverNameId>:1").
const ncpTemporaryNodeGroupSystemIDSuffix = ":1"

// refreshNCPNodeGroupIIDs replaces the temporary IDs of a cluster's NodeGroups in metadb with the IDs
// in cspNodeGroups (the NodeGroups the CSP returned). It does nothing for other CSPs. Errors are logged only.
func refreshNCPNodeGroupIIDs(connectionName string, clusterName string, cspNodeGroups []cres.NodeGroupInfo) {
	var ngIIDInfoList []*NodeGroupIIDInfo
	if err := infostore.ListByConditions(&ngIIDInfoList, CONNECTION_NAME_COLUMN, connectionName,
		OWNER_CLUSTER_NAME_COLUMN, clusterName); err != nil {
		cblog.Error(err)
		return
	}
	for _, ngIIDInfo := range ngIIDInfoList {
		if !strings.HasSuffix(ngIIDInfo.SystemId, ncpTemporaryNodeGroupSystemIDSuffix) {
			continue
		}
		providerName, err := ccm.GetProviderNameByConnectionName(connectionName)
		if err != nil || !strings.EqualFold(providerName, "NCP") {
			return
		}
		driverNameId := strings.TrimSuffix(ngIIDInfo.SystemId, ncpTemporaryNodeGroupSystemIDSuffix)
		for _, cspNG := range cspNodeGroups {
			if cspNG.IId.NameId != driverNameId || isNCPTemporaryNodeGroupID(providerName, cspNG.IId.SystemId) ||
				strings.TrimSpace(cspNG.IId.SystemId) == "" {
				continue
			}
			newSystemId := driverNameId + ":" + cspNG.IId.SystemId
			ngIIDInfo.SystemId = newSystemId
			// Insert uses gorm Save: it updates the row with the same primary key
			if err := infostore.Insert(ngIIDInfo); err != nil {
				cblog.Error(err)
				break
			}
			cblog.Infof("NodeGroup %s/%s: temporary ID replaced with %s", clusterName, ngIIDInfo.NameId, newSystemId)
			break
		}
	}
}

// resolveNCPNodeGroupDriverIID returns the NodeGroup's driver IID with its real ID. If the ID is still
// temporary (NCP), it gets the cluster from the CSP and refreshes metadb first.
func resolveNCPNodeGroupDriverIID(handler cres.ClusterHandler, connectionName string, clusterName string,
	clusterDriverIID cres.IID, ngDriverIID cres.IID) (cres.IID, error) {
	providerName, err := ccm.GetProviderNameByConnectionName(connectionName)
	if err != nil || !isNCPTemporaryNodeGroupID(providerName, ngDriverIID.SystemId) {
		return ngDriverIID, nil
	}
	clusterInfo, err := handler.GetCluster(clusterDriverIID)
	if err != nil {
		return ngDriverIID, err
	}
	for _, cspNG := range clusterInfo.NodeGroupList {
		if cspNG.IId.NameId == ngDriverIID.NameId && !isNCPTemporaryNodeGroupID(providerName, cspNG.IId.SystemId) &&
			strings.TrimSpace(cspNG.IId.SystemId) != "" {
			refreshNCPNodeGroupIIDs(connectionName, clusterName, clusterInfo.NodeGroupList)
			return cres.IID{NameId: ngDriverIID.NameId, SystemId: cspNG.IId.SystemId}, nil
		}
	}
	return ngDriverIID, fmt.Errorf("NodeGroup '%s' of cluster '%s' has no InstanceNo assigned by NCP yet; retry later",
		ngDriverIID.NameId, clusterName)
}

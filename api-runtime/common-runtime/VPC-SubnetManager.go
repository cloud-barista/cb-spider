// Cloud Control Manager's Rest Runtime of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2020.

package commonruntime

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	ccm "github.com/cloud-barista/cb-spider/cloud-control-manager"
	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	iidm "github.com/cloud-barista/cb-spider/cloud-control-manager/iid-manager"
	infostore "github.com/cloud-barista/cb-spider/info-store"
)

// ====================================================================
// type for GORM
type VPCIIDInfo FirstIIDInfo

func (VPCIIDInfo) TableName() string {
	return "vpc_iid_infos"
}

type SubnetIIDInfo ZoneLevelVPCDependentIIDInfo

func (SubnetIIDInfo) TableName() string {
	return "subnet_iid_infos"
}

//====================================================================

func init() {
	db, err := infostore.Open()
	if err != nil {
		cblog.Error(err)
		return
	}
	db.AutoMigrate(&VPCIIDInfo{})
	db.AutoMigrate(&SubnetIIDInfo{})
	infostore.Close(db)
}

//================ VPC Handler

// UserIID{UserID, CSP-ID} => SpiderIID{UserID, SP-XID:CSP-ID}
// (1) check existence(UserID)
// (2) get resource info(CSP-ID)
// (3) create spiderIID: {UserID, SP-XID:CSP-ID}
// (4) insert spiderIID
func RegisterVPC(connectionName string, userIID cres.IID) (*cres.VPCInfo, error) {
	cblog.Info("call RegisterVPC()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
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

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateVPCHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	vpcSPLock.Lock(connectionName, userIID.NameId)
	defer vpcSPLock.Unlock(connectionName, userIID.NameId)

	// (1) check existence with NameId
	var bool_ret bool
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		bool_ret, err = infostore.HasByCondition(&VPCIIDInfo{}, NAME_ID_COLUMN, userIID.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else {
		bool_ret, err = infostore.HasByConditions(&VPCIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, userIID.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}
	rsType := VPC
	if bool_ret {
		err := fmt.Errorf("%s '%s' already exists in connection '%s'", RSTypeString(rsType), userIID.NameId, connectionName)
		cblog.Error(err)
		return nil, err
	}

	// (2) get resource info(CSP-ID)
	// check existence and get info of this resouce in the CSP
	// Do not use userIID.NameId (user-given alias) for CSP lookup. Azure driver expects the CSP resource's short name in IID.NameId.
	getInfo, err := handler.GetVPC(cres.IID{NameId: getMSShortID(userIID.SystemId), SystemId: userIID.SystemId})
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
	// insert VPC SpiderIID to metadb
	err = infostore.Insert(&VPCIIDInfo{ConnectionName: connectionName, NameId: spiderIId.NameId, SystemId: spiderIId.SystemId})
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// get defaultZoneId
	_, defaultZoneId, err := ccm.GetRegionNameByConnectionName(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// insert subnet's spiderIIDs to metadb and setup subnet IID for return info
	for count, subnetInfo := range getInfo.SubnetInfoList {
		//---------- original code ----------------
		// generate subnet's UserID
		subnetUserId := userIID.NameId + "-subnet-" + strconv.Itoa(count)

		// insert a subnet SpiderIID to metadb
		// Do not user NameId, because Azure driver use it like SystemId
		systemId := getMSShortID(subnetInfo.IId.SystemId)
		//---------- original code ----------------

		/* ---------- new version code ----------------
		// insert a subnet SpiderIID to metadb
		// Do not user NameId, because Azure driver use it like SystemId
		systemId := getMSShortID(subnetInfo.IId.SystemId)

		// generate subnet's UserID
		// subnetUserId := userIID.NameId + "-subnet-" + strconv.Itoa(count)
		// => We use the same SystemId as the Subnet NameId
		// User can redefine the NameId and ZoneId by calling RegisterSubnet
		subnetUserId := systemId
		---------- new version code ---------------- */

		// check and set ZoneId
		if subnetInfo.Zone == "" {
			subnetInfo.Zone = defaultZoneId
		}
		subnetSpiderIId := cres.IID{NameId: subnetUserId, SystemId: systemId + ":" + subnetInfo.IId.SystemId}
		err = infostore.Insert(&SubnetIIDInfo{ConnectionName: connectionName, ZoneId: subnetInfo.Zone, NameId: subnetSpiderIId.NameId, SystemId: subnetSpiderIId.SystemId,
			OwnerVPCName: userIID.NameId})
		if err != nil {
			cblog.Error(err)
			return nil, err
		}

		// setup subnet IID for return info
		subnetInfo.IId = cres.IID{NameId: subnetUserId, SystemId: subnetInfo.IId.SystemId}
		getInfo.SubnetInfoList[count] = subnetInfo
	} // end of for _, info

	// set up VPC User IID for return info
	getInfo.IId = userIID

	return &getInfo, nil
}

// UserIID{UserID, CSP-ID} => SpiderIID{UserID, SP-XID:CSP-ID}
// (1) check existence(UserID)
// (2) get resource info(CSP-ID)
// (3) create spiderIID: {UserID, SP-XID:CSP-ID}
// (4) insert spiderIID
func RegisterSubnet(connectionName string, zoneId string, vpcName string, userIID cres.IID) (*cres.VPCInfo, error) {
	cblog.Info("call RegisterSubnet()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	vpcName, err = EmptyCheckAndTrim("vpcName", vpcName)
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

	// Subnet and Disk can be created in a specific Zone(Zone-Based Control).
	// but, Some CSPs do not support Zone-Based Control.
	// if the Zone info is different from defaultZoneId,
	// check the capability of ZONE_BASED_CONTROL for the CSP
	// (1) get defaultZoneId with ConnectionName
	_, defaultZoneId, err := ccm.GetRegionNameByConnectionName(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (2) check the Zone info and the capability of ZONE_BASED_CONTROL
	if zoneId != "" && zoneId != defaultZoneId {
		err := checkCapability(connectionName, ZONE_BASED_CONTROL)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}

	if zoneId == "" {
		// get defaultZoneId
		_, zoneId, err = ccm.GetRegionNameByConnectionName(connectionName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}

	cldConn, err := ccm.GetZoneLevelCloudConnection(connectionName, zoneId)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateVPCHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// lock by owner VPC name, the same key used by AddSubnet/RemoveSubnet/DeleteVPC
	vpcSPLock.Lock(connectionName, vpcName)
	defer vpcSPLock.Unlock(connectionName, vpcName)

	var iidInfoList []*VPCIIDInfo
	// (1) check existence with NameId
	var bool_ret bool
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		// check permission to vpcName
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		isExist, err := isNameIdExists(&iidInfoList, vpcName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		if !isExist {
			err := fmt.Errorf("%s '%s' does not exist", RSTypeString(VPC), vpcName)
			cblog.Error(err)
			return nil, err
		}

		bool_ret, err = infostore.HasByConditions(&SubnetIIDInfo{}, OWNER_VPC_NAME_COLUMN, vpcName, NAME_ID_COLUMN, userIID.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}

	} else {
		bool_ret, err = infostore.HasBy3Conditions(&SubnetIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, OWNER_VPC_NAME_COLUMN, vpcName, NAME_ID_COLUMN, userIID.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}
	rsType := SUBNET
	if bool_ret {
		err := fmt.Errorf("%s '%s' already exists in connection '%s'", RSTypeString(rsType), userIID.NameId, connectionName)
		cblog.Error(err)
		return nil, err
	}

	// (2) get resource info(CSP-ID)
	var iidInfo VPCIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, vpcName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		iidInfo = *castedIIDInfo.(*VPCIIDInfo)
	} else {
		err = infostore.GetByConditions(&iidInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, vpcName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}

	// (2) get resource(driverIID)
	getInfo, err := handler.GetVPC(getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}))
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (3) create spiderIID: {UserID, SP-XID:CSP-ID}
	//     ex) spiderIID {"subnet-01", "subnet-01-ck9s7jvds1k750hi2kkg:subnet-0daad7e3daa3a30f3"}
	// insert subnet's spiderIIDs to metadb and setup subnet IID for return info
	for count, subnetInfo := range getInfo.SubnetInfoList {
		// generate subnet's UserID
		subnetUserId := userIID.NameId
		// Do not use NameId, because Azure driver use it like SystemId
		systemId := getMSShortID(subnetInfo.IId.SystemId)
		if subnetInfo.IId.SystemId == userIID.SystemId {
			// insert a subnet SpiderIID to metadb
			subnetSpiderIId := cres.IID{NameId: subnetUserId, SystemId: systemId + ":" + subnetInfo.IId.SystemId}
			err = infostore.Insert(&SubnetIIDInfo{ConnectionName: iidInfo.ConnectionName, ZoneId: zoneId, NameId: subnetSpiderIId.NameId, SystemId: subnetSpiderIId.SystemId,
				OwnerVPCName: vpcName})
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
			if subnetInfo.Zone == "" { // GCP has no Zone info
				subnetInfo.Zone = zoneId
			}

			// setup subnet IID for return info
			subnetInfo.IId = cres.IID{NameId: subnetUserId, SystemId: subnetInfo.IId.SystemId}
			getInfo.SubnetInfoList[count] = subnetInfo
		} // end of if subnetInfo.IId.SystemId == userIID.SystemId
	} // end of for _, info

	// set up VPC User IID for return info
	getInfo.IId = makeUserIID(iidInfo.NameId, iidInfo.SystemId)

	return &getInfo, nil
}

func UnregisterSubnet(connectionName string, vpcName string, nameId string) (bool, error) {
	cblog.Info("call UnregisterSubnet()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	vpcName, err = EmptyCheckAndTrim("vpcName", vpcName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	nameId, err = EmptyCheckAndTrim("nameId", nameId)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	// lock by owner VPC name, the same key used by AddSubnet/RemoveSubnet/DeleteVPC
	vpcSPLock.Lock(connectionName, vpcName)
	defer vpcSPLock.Unlock(connectionName, vpcName)

	// reject while a VM being created refers to it (see InUseRegistry.go)
	if err := checkNotInUse(connectionName, inUseSubnet, subnetRefName(vpcName, nameId), nameId); err != nil {
		cblog.Error(err)
		return false, err
	}

	// (1) check existence with NameId
	var bool_ret bool
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		bool_ret, err = infostore.HasByConditions(&SubnetIIDInfo{}, OWNER_VPC_NAME_COLUMN, vpcName, NAME_ID_COLUMN, nameId)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	} else {
		bool_ret, err = infostore.HasBy3Conditions(&SubnetIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, OWNER_VPC_NAME_COLUMN, vpcName, NAME_ID_COLUMN, nameId)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	}
	rsType := SUBNET
	if !bool_ret {
		err := fmt.Errorf("%s '%s' in VPC '%s' does not exist", RSTypeString(rsType), nameId, vpcName)
		cblog.Error(err)
		return false, err
	}

	// (2) delete subnet's spiderIIDs from metadb
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		_, err = infostore.DeleteByConditions(&SubnetIIDInfo{}, OWNER_VPC_NAME_COLUMN, vpcName, NAME_ID_COLUMN, nameId)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	} else {
		_, err = infostore.DeleteBy3Conditions(&SubnetIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, OWNER_VPC_NAME_COLUMN, vpcName, NAME_ID_COLUMN, nameId)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	}
	return true, nil
}

// (1) check exist(NameID)
// (2) generate SP-XID and create reqIID, driverIID
// (3) create Resource
// (4) create spiderIID: {reqNameID, "driverNameID:driverSystemID"}
// (5) insert spiderIID
// (6) create userIID

type SubnetReqZoneInfo struct {
	IId  cres.IID
	Zone string
}

func CreateVPC(connectionName string, rsType string, reqInfo cres.VPCReqInfo, IDTransformMode string) (*cres.VPCInfo, error) {
	cblog.Info("call CreateVPC()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	emptyPermissionList := []string{
		"resources.IID:SystemId",
		"resources.VPCReqInfo:IPv4_CIDR", // because can be unused in some VPC
		"resources.SubnetInfo:Zone",      // because can be unused in some Zone
		"resources.KeyValue:Key",         // because unusing key-value list
		"resources.KeyValue:Value",       // because unusing key-value list
	}

	err = ValidateStruct(reqInfo, emptyPermissionList)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// Subnet and Disk can be created in a specific Zone(Zone-Based Control).
	// but, Some CSPs do not support Zone-Based Control.
	// if the Zone info is different from defaultZoneId,
	// check the capability of ZONE_BASED_CONTROL for the CSP
	// (1) get defaultZoneId with ConnectionName
	_, defaultZoneId, err := ccm.GetRegionNameByConnectionName(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (2) check the Zone info and the capability of ZONE_BASED_CONTROL
	for _, subnetInfo := range reqInfo.SubnetInfoList {
		if subnetInfo.Zone != "" && subnetInfo.Zone != defaultZoneId {
			err := checkCapability(connectionName, ZONE_BASED_CONTROL)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
		}
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateVPCHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	vpcSPLock.Lock(connectionName, reqInfo.IId.NameId)
	defer vpcSPLock.Unlock(connectionName, reqInfo.IId.NameId)

	// (1) check existence with NameId
	bool_ret := false
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		bool_ret, err = infostore.HasByCondition(&VPCIIDInfo{}, NAME_ID_COLUMN, reqInfo.IId.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else {
		bool_ret, err = infostore.HasByConditions(&VPCIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, reqInfo.IId.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}
	if bool_ret {
		err := fmt.Errorf("%s '%s' already exists in connection '%s'", RSTypeString(rsType), reqInfo.IId.NameId, connectionName)
		cblog.Error(err)
		return nil, err
	}

	// check the Cloud Connection has the VPC already, when the CSP supports only 1 VPC.
	drv, err := ccm.GetCloudDriver(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}
	if drv.GetDriverCapability().SINGLE_VPC {
		var vpcIIDInfoList []*VPCIIDInfo
		err := infostore.ListByCondition(&vpcIIDInfoList, CONNECTION_NAME_COLUMN, connectionName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		if len(vpcIIDInfoList) > 0 {
			err := fmt.Errorf("%s", rsType+"-"+connectionName+" can have only 1 VPC, but already have a VPC "+vpcIIDInfoList[0].NameId)
			cblog.Error(err)
			return nil, err
		}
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

	// for subnet list
	subnetReqIIdZoneList := []SubnetReqZoneInfo{}
	subnetInfoList := []cres.SubnetInfo{}
	for _, info := range reqInfo.SubnetInfoList {
		subnetUUID := ""
		if GetID_MGMT(IDTransformMode) == "ON" { // Use IID Management
			subnetUUID, err = iidm.New(connectionName, SUBNET, info.IId.NameId)
			if err != nil {
				cblog.Error(err)
				return nil, err
			}
		} else { // No Use IID Management
			subnetUUID = info.IId.NameId
		}

		// special code for KT CLOUD VPC
		// related Issue: #1105
		//   [KT Cloud VPC] To use NLB, needs to support the subnet management features with a fixed name.
		if providerName == "KT" {
			if info.IId.NameId == "NLB-SUBNET" {
				subnetUUID = "NLB-SUBNET"
			}
		}

		// reqIID
		subnetReqIId := cres.IID{NameId: info.IId.NameId, SystemId: subnetUUID}
		subnetReqInfo := SubnetReqZoneInfo{IId: subnetReqIId, Zone: info.Zone}
		subnetReqIIdZoneList = append(subnetReqIIdZoneList, subnetReqInfo)
		// driverIID
		subnetDriverIId := cres.IID{NameId: subnetUUID, SystemId: ""}
		info.IId = subnetDriverIId
		subnetInfoList = append(subnetInfoList, info)
	} // end of for _, info

	reqInfo.SubnetInfoList = subnetInfoList

	// (3) create Resource
	// VPC: driverIId, Subnet: driverIId List
	info, err := handler.CreateVPC(reqInfo)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (4) create spiderIID: {reqNameID, driverNameID:driverSystemID}
	//     ex) spiderIID {"seoul-service", "vm-01-9m4e2mr0ui3e8a215n4g:i-0bc7123b7e5cbf79d"}
	spiderIId := cres.IID{NameId: reqIId.NameId, SystemId: spUUID + ":" + info.IId.SystemId}

	// (5) insert IID
	// for VPC
	err = infostore.Insert(&VPCIIDInfo{ConnectionName: connectionName, NameId: spiderIId.NameId, SystemId: spiderIId.SystemId})
	if err != nil {
		cblog.Error(err)
		// rollback
		_, err2 := handler.DeleteVPC(info.IId)
		if err2 != nil {
			cblog.Error(err2)
			return nil, fmt.Errorf("%s", err.Error()+", "+err2.Error())
		}
		cblog.Error(err)
		return nil, err
	}
	// for Subnet list
	for _, subnetInfo := range info.SubnetInfoList {
		subnetReqNameId := getSubnetReqNameId(subnetReqIIdZoneList, subnetInfo.IId.NameId)
		if subnetReqNameId == "" {
			cblog.Info(subnetInfo.IId.NameId + "is not requested Subnet.")
			continue
		}
		if subnetInfo.Zone == "" { // GCP has no Zone info
			subnetInfo.Zone = getSubnetReqZoneId(subnetReqIIdZoneList, subnetInfo.IId.NameId)
		}

		subnetSpiderIId := cres.IID{NameId: subnetReqNameId, SystemId: subnetInfo.IId.NameId + ":" + subnetInfo.IId.SystemId}
		err = infostore.Insert(&SubnetIIDInfo{ConnectionName: connectionName, ZoneId: subnetInfo.Zone, NameId: subnetSpiderIId.NameId, SystemId: subnetSpiderIId.SystemId,
			OwnerVPCName: reqIId.NameId})
		if err != nil {
			cblog.Error(err)
			// rollback
			// (1) for resource
			cblog.Info("<<ROLLBACK:TRY:VPC-CSP>> " + info.IId.SystemId)
			_, err2 := handler.DeleteVPC(info.IId)
			if err2 != nil {
				cblog.Error(err2)
				return nil, fmt.Errorf("%s", err.Error()+", "+err2.Error())
			}
			// (2) for VPC IID
			cblog.Info("<<ROLLBACK:TRY:VPC-IID>> " + info.IId.NameId)
			_, err3 := infostore.DeleteByConditions(&VPCIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, spiderIId.NameId)
			if err3 != nil {
				cblog.Error(err3)
				return nil, fmt.Errorf("%s", err.Error()+", "+err3.Error())
			}
			// (3) for Subnet IID
			// delete all subnets of target VPC using requested VPC NameId
			_, err4 := infostore.DeleteByConditions(&SubnetIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName, OWNER_VPC_NAME_COLUMN, reqIId.NameId)
			if err4 != nil {
				cblog.Error(err4)
				return nil, fmt.Errorf("%s, %s", err.Error(), err4.Error())
			}
			cblog.Error(err)
			return nil, err
		}
	}

	// (6) create userIID: {reqNameID, driverSystemID}
	//     ex) userIID {"seoul-service", "i-0bc7123b7e5cbf79d"}
	// for VPC
	userIId := cres.IID{NameId: reqIId.NameId, SystemId: info.IId.SystemId}
	info.IId = userIId

	// for Subnet list
	subnetUserInfoList := []cres.SubnetInfo{}
	for _, subnetInfo := range info.SubnetInfoList {
		subnetReqNameId := getSubnetReqNameId(subnetReqIIdZoneList, subnetInfo.IId.NameId)
		userIId := cres.IID{NameId: subnetReqNameId, SystemId: subnetInfo.IId.SystemId}
		subnetInfo.IId = userIId
		if subnetInfo.Zone == "" { // GCP has no Zone info
			subnetInfo.Zone = getSubnetReqZoneId(subnetReqIIdZoneList, subnetInfo.IId.NameId)
		}
		subnetUserInfoList = append(subnetUserInfoList, subnetInfo)
	}
	info.SubnetInfoList = subnetUserInfoList

	return &info, nil
}

// Get reqNameId from reqIIdZoneList whith driver NameId
func getSubnetReqNameId(reqIIdZoneList []SubnetReqZoneInfo, driverNameId string) string {
	for _, reqInfo := range reqIIdZoneList {
		if reqInfo.IId.SystemId == driverNameId {
			return reqInfo.IId.NameId
		}
	}
	return ""
}

// Get reqZoneId from reqIIdZoneList whith driver NameId
func getSubnetReqZoneId(reqIIdZoneList []SubnetReqZoneInfo, driverNameId string) string {
	for _, reqInfo := range reqIIdZoneList {
		if reqInfo.IId.SystemId == driverNameId {
			return reqInfo.Zone
		}
	}
	return ""
}

type ResultVPCInfo struct {
	vpcInfo cres.VPCInfo
	err     error
}

// (1) get IID:list
// (2) get VPCInfo:list
// (3) set userIID, and...
func ListVPC(connectionName string, rsType string) ([]*cres.VPCInfo, error) {
	cblog.Info("call ListVPC()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateVPCHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (1) get IID:list
	var iidInfoList []*VPCIIDInfo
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

	var infoList []*cres.VPCInfo
	if iidInfoList == nil || len(iidInfoList) <= 0 {
		infoList = []*cres.VPCInfo{}
		return infoList, nil
	}

	// (2) Get VPCInfo-list with IID-list
	// each goroutine reports through its own channel; reading every channel below is the synchronization.
	resultInfoList := []*cres.VPCInfo{}
	var retChanInfos []chan ResultVPCInfo
	for i := 0; i < len(iidInfoList); i++ {
		retChanInfos = append(retChanInfos, make(chan ResultVPCInfo))
	}

	for idx, iidInfo := range iidInfoList {
		go getVPCInfo(iidInfo.ConnectionName, handler, cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}, retChanInfos[idx])
	}

	var errList []string
	for idx, retChanInfo := range retChanInfos {
		chanInfo := <-retChanInfo

		if chanInfo.err != nil {
			if checkNotFoundError(chanInfo.err) {
				cblog.Error(chanInfo.err)
				info := cres.VPCInfo{IId: cres.IID{NameId: iidInfoList[idx].NameId, SystemId: iidInfoList[idx].SystemId}}
				resultInfoList = append(resultInfoList, &info)
			} else {
				errList = append(errList, connectionName+":VPC:"+iidInfoList[idx].NameId+" # "+chanInfo.err.Error())
			}
		} else {
			resultInfoList = append(resultInfoList, &chanInfo.vpcInfo)
		}

		close(retChanInfo)
	}

	if len(errList) > 0 {
		cblog.Error(strings.Join(errList, "\n"))
		return nil, errors.New(strings.Join(errList, "\n"))
	}

	return resultInfoList, nil
}

func getVPCInfo(connectionName string, handler cres.VPCHandler, iid cres.IID, retInfo chan ResultVPCInfo) {
	info, err := fetchVPCInfo(connectionName, handler, iid)
	retInfo <- ResultVPCInfo{info, err}
}

// fetchVPCInfo takes no vpcSPLock on purpose: it only reads (metadb + CSP), and ListVPC reads the
// result channels in order, so one VPC waiting behind a writer would stall the whole list.
// A VPC being created/deleted concurrently just shows up as not-found or partial info.
func fetchVPCInfo(connectionName string, handler cres.VPCHandler, iid cres.IID) (cres.VPCInfo, error) {
	// get resource(SystemId)
	info, err := callDriver("GetVPC("+iid.NameId+")", func() (cres.VPCInfo, error) { return handler.GetVPC(getDriverIID(iid)) })
	if err != nil {
		cblog.Error(err)
		return cres.VPCInfo{}, err
	}

	// set ResourceInfo(IID.NameId)
	info.IId = getUserIID(iid)

	// set NameId for SubnetInfo List
	// create new SubnetInfo List
	subnetInfoList := []cres.SubnetInfo{}
	for _, subnetInfo := range info.SubnetInfoList {
		var subnetIIDInfo SubnetIIDInfo
		err := infostore.GetByConditionsAndContain(&subnetIIDInfo, CONNECTION_NAME_COLUMN, connectionName,
			OWNER_VPC_NAME_COLUMN, iid.NameId, SYSTEM_ID_COLUMN, subnetInfo.IId.SystemId)
		if err != nil {
			// if not found, continue: a CSP subnet that is not registered in Spider (ex: created
			// outside Spider) is normal, so log at Debug to avoid one INFO line per such subnet.
			if checkNotFoundError(err) {
				cblog.Debug(err)
				continue
			}
			cblog.Error(err)
			return cres.VPCInfo{}, err
		}
		if subnetIIDInfo.NameId != "" { // insert only this user created.
			subnetInfo.IId = getUserIID(cres.IID{NameId: subnetIIDInfo.NameId, SystemId: subnetIIDInfo.SystemId})
			if subnetInfo.Zone == "" { // GCP has no Zone info
				subnetInfo.Zone = subnetIIDInfo.ZoneId
			}
			subnetInfoList = append(subnetInfoList, subnetInfo)
		}
	}
	info.SubnetInfoList = subnetInfoList

	return info, nil
}

// (1) get spiderIID(NameId)
// (2) get resource(driverIID)
// (3) set ResourceInfo(userIID)
func GetVPC(connectionName string, rsType string, nameID string) (*cres.VPCInfo, error) {
	cblog.Info("call GetVPC()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	nameID, err = EmptyCheckAndTrim("nameID", nameID)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateVPCHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	vpcSPLock.RLock(connectionName, nameID)
	defer vpcSPLock.RUnlock(connectionName, nameID)
	// (1) get spiderIID(NameId)
	var iidInfo VPCIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		var iidInfoList []*VPCIIDInfo
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, nameID)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		iidInfo = *castedIIDInfo.(*VPCIIDInfo)
	} else {
		err = infostore.GetByConditions(&iidInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}

	// (2) get resource(driverIID)
	info, err := handler.GetVPC(getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}))
	if err != nil {
		cblog.Error(err)
		return nil, err
	}
	// (3) set ResourceInfo(userIID)
	info.IId = getUserIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})

	// set NameId for SubnetInfo List
	// create new SubnetInfo List
	subnetInfoList := []cres.SubnetInfo{}
	for _, subnetInfo := range info.SubnetInfoList {
		var subnetIIDInfo SubnetIIDInfo
		err := infostore.GetByConditionsAndContain(&subnetIIDInfo, CONNECTION_NAME_COLUMN, iidInfo.ConnectionName,
			OWNER_VPC_NAME_COLUMN, info.IId.NameId, SYSTEM_ID_COLUMN, subnetInfo.IId.SystemId)
		if err != nil {
			// if not found, continue
			if checkNotFoundError(err) {
				cblog.Debug(err) // a CSP subnet not registered in Spider: normal, see getVPCInfo()
				continue
			}
			cblog.Error(err)
			return nil, err
		}
		if subnetIIDInfo.NameId != "" { // insert only this user created.
			subnetInfo.IId = getUserIID(cres.IID{NameId: subnetIIDInfo.NameId, SystemId: subnetIIDInfo.SystemId})
			if subnetInfo.Zone == "" { // GCP has no Zone info
				subnetInfo.Zone = subnetIIDInfo.ZoneId
			}
			subnetInfoList = append(subnetInfoList, subnetInfo)
		}
	}
	info.SubnetInfoList = subnetInfoList

	return &info, nil
}

// (1) check exist(NameID)
// (2) create Resource
// (3) insert IID
func AddSubnet(connectionName string, rsType string, vpcName string, reqInfo cres.SubnetInfo, IDTransformMode string) (*cres.VPCInfo, error) {
	cblog.Info("call AddSubnet()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// Subnet and Disk can be created in a specific Zone(Zone-Based Control).
	// but, Some CSPs do not support Zone-Based Control.
	// if the Zone info is different from defaultZoneId,
	// check the capability of ZONE_BASED_CONTROL for the CSP
	// (1) get defaultZoneId with ConnectionName
	_, defaultZoneId, err := ccm.GetRegionNameByConnectionName(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (2) check the Zone info and the capability of ZONE_BASED_CONTROL
	if reqInfo.Zone != "" && reqInfo.Zone != defaultZoneId {
		err := checkCapability(connectionName, ZONE_BASED_CONTROL)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}

	vpcName, err = EmptyCheckAndTrim("vpcName", vpcName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	handler, err := cldConn.CreateVPCHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	vpcSPLock.Lock(connectionName, vpcName)
	defer vpcSPLock.Unlock(connectionName, vpcName)
	// (1) check exist(NameID)
	bool_ret := false
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		// 1. get VPC IIDInfo
		var iidInfoList []*VPCIIDInfo
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, vpcName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		vpcIIDInfo := *castedIIDInfo.(*VPCIIDInfo)

		// 2. check exist(Subnet NameID) in ConnectionName of VPC IIDInfo
		bool_ret, err = infostore.HasBy3Conditions(&SubnetIIDInfo{}, CONNECTION_NAME_COLUMN, vpcIIDInfo.ConnectionName,
			NAME_ID_COLUMN, reqInfo.IId.NameId, OWNER_VPC_NAME_COLUMN, vpcName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else {
		bool_ret, err = infostore.HasBy3Conditions(&SubnetIIDInfo{}, CONNECTION_NAME_COLUMN, connectionName,
			NAME_ID_COLUMN, reqInfo.IId.NameId, OWNER_VPC_NAME_COLUMN, vpcName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}
	if bool_ret {
		err := fmt.Errorf("%s '%s' already exists in connection '%s'", RSTypeString(rsType), reqInfo.IId.NameId, connectionName)
		cblog.Error(err)
		return nil, err
	}
	// (2) create Resource
	var iidVPCInfo VPCIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		// fetch all idlist from metadb without connectionName condition
		var iidInfoList []*VPCIIDInfo
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, vpcName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		iidVPCInfo = *castedIIDInfo.(*VPCIIDInfo)
	} else {
		err = infostore.GetByConditions(&iidVPCInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, vpcName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}

	subnetUUID := ""
	if GetID_MGMT(IDTransformMode) == "ON" { // Use IID Management
		subnetUUID, err = iidm.New(connectionName, rsType, reqInfo.IId.NameId)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	} else { // No Use IID Management
		subnetUUID = reqInfo.IId.NameId
	}

	// special code for KT CLOUD VPC
	// related Issue:
	//   #1105 [KT Cloud VPC] To use NLB, needs to support the subnet management features with a fixed name.
	providerName, err := ccm.GetProviderNameByConnectionName(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}
	if providerName == "KT" {
		if reqInfo.IId.NameId == "NLB-SUBNET" {
			subnetUUID = "NLB-SUBNET"
		}
	}

	// driverIID for driver
	subnetReqNameId := reqInfo.IId.NameId
	reqInfo.IId = cres.IID{NameId: subnetUUID, SystemId: ""}
	info, err := handler.AddSubnet(getDriverIID(cres.IID{NameId: iidVPCInfo.NameId, SystemId: iidVPCInfo.SystemId}), reqInfo)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (3) insert IID
	// for Subnet list
	for _, subnetInfo := range info.SubnetInfoList {
		if subnetInfo.IId.NameId == reqInfo.IId.NameId { // NameId => SS-UUID
			subnetSpiderIId := cres.IID{NameId: subnetReqNameId, SystemId: subnetInfo.IId.NameId + ":" + subnetInfo.IId.SystemId}
			err = infostore.Insert(&SubnetIIDInfo{ConnectionName: iidVPCInfo.ConnectionName, ZoneId: reqInfo.Zone, NameId: subnetSpiderIId.NameId, SystemId: subnetSpiderIId.SystemId,
				OwnerVPCName: vpcName})
			if err != nil {
				cblog.Error(err)
				// rollback
				// (1) for resource
				cblog.Info("<<ROLLBACK:TRY:VPC-SUBNET-CSP>> " + subnetInfo.IId.SystemId)
				_, err2 := handler.RemoveSubnet(getDriverIID(cres.IID{NameId: iidVPCInfo.NameId, SystemId: iidVPCInfo.SystemId}), subnetInfo.IId)
				if err2 != nil {
					cblog.Error(err2)
					return nil, fmt.Errorf("%s", err.Error()+", "+err2.Error())
				}
				// (2) for Subnet IID
				cblog.Info("<<ROLLBACK:TRY:VPC-SUBNET-IID>> " + subnetInfo.IId.NameId)
				_, err3 := infostore.DeleteBy3Conditions(&SubnetIIDInfo{}, CONNECTION_NAME_COLUMN, iidVPCInfo.ConnectionName, NAME_ID_COLUMN, subnetSpiderIId.NameId,
					OWNER_VPC_NAME_COLUMN, vpcName)
				if err3 != nil {
					cblog.Error(err3)
					return nil, fmt.Errorf("%s", err.Error()+", "+err3.Error())
				}
				cblog.Error(err)
				return nil, err
			}
		}
	}

	// (3) set ResourceInfo(userIID)
	info.IId = getUserIID(cres.IID{NameId: iidVPCInfo.NameId, SystemId: iidVPCInfo.SystemId})

	// set NameId for SubnetInfo List
	// create new SubnetInfo List
	subnetInfoList := []cres.SubnetInfo{}
	for _, subnetInfo := range info.SubnetInfoList {
		var subnetIIDInfo SubnetIIDInfo
		err := infostore.GetByConditionsAndContain(&subnetIIDInfo, CONNECTION_NAME_COLUMN, iidVPCInfo.ConnectionName,
			OWNER_VPC_NAME_COLUMN, vpcName, SYSTEM_ID_COLUMN, subnetInfo.IId.SystemId)
		if err != nil {
			// if not found, continue
			if checkNotFoundError(err) {
				cblog.Debug(err) // a CSP subnet not registered in Spider: normal, see getVPCInfo()
				continue
			}
			cblog.Error(err)
			return nil, err
		}
		if subnetIIDInfo.NameId != "" { // insert only this user created.
			subnetInfo.IId = getUserIID(cres.IID{NameId: subnetIIDInfo.NameId, SystemId: subnetInfo.IId.SystemId})
			if subnetInfo.Zone == "" { // GCP has no Zone info
				subnetInfo.Zone = subnetIIDInfo.ZoneId
			}
			subnetInfoList = append(subnetInfoList, subnetInfo)
		}
	}
	info.SubnetInfoList = subnetInfoList

	return &info, nil
}

// (1) get spiderIID(NameId)
// (2) get resource(driverIID)
// (3) set ResourceInfo(userIID)
func GetSubnet(connectionName string, vpcName string, nameID string) (*cres.SubnetInfo, error) {
	cblog.Info("call GetSubnet()")

	// (1) check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	vpcName, err = EmptyCheckAndTrim("vpcName", vpcName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	nameID, err = EmptyCheckAndTrim("nameID", nameID)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (2) Get Cloud Connection
	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (3) Get VPC Handler
	handler, err := cldConn.CreateVPCHandler()
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (4) Use vpcSPLock for locking based on VPC and Subnet nameID
	vpcSPLock.RLock(connectionName, vpcName)
	defer vpcSPLock.RUnlock(connectionName, vpcName)

	// (5) Get VPC IID Info from infostore
	var iidInfo VPCIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		var iidInfoList []*VPCIIDInfo
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, vpcName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
		iidInfo = *castedIIDInfo.(*VPCIIDInfo)
	} else {
		err = infostore.GetByConditions(&iidInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, vpcName)
		if err != nil {
			cblog.Error(err)
			return nil, err
		}
	}

	// (6) Get VPC Info using handler.GetVPC() and driverIID
	vpcInfo, err := handler.GetVPC(getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId}))
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	// (7) Set user IID (NameId) for the VPC resource
	vpcInfo.IId = getUserIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})

	// (8) Search for the subnet by nameID within the VPC's SubnetInfoList
	for _, subnetInfo := range vpcInfo.SubnetInfoList {

		// (9) Get Subnet IID Info from infostore
		var subnetIIDInfo SubnetIIDInfo
		err := infostore.GetByConditionsAndContain(&subnetIIDInfo, CONNECTION_NAME_COLUMN, iidInfo.ConnectionName,
			OWNER_VPC_NAME_COLUMN, vpcInfo.IId.NameId, SYSTEM_ID_COLUMN, subnetInfo.IId.SystemId)
		if err != nil {
			if checkNotFoundError(err) {
				cblog.Info("Subnet not found in infostore:", err)
				continue
			}
			cblog.Error(err)
			return nil, err
		}

		if subnetIIDInfo.NameId == nameID {
			subnetInfo.IId = getUserIID(cres.IID{NameId: subnetIIDInfo.NameId, SystemId: subnetIIDInfo.SystemId})
			if subnetInfo.Zone == "" {
				subnetInfo.Zone = subnetIIDInfo.ZoneId
			}

			return &subnetInfo, nil
		}
	}

	// If no matching subnet was found
	return nil, fmt.Errorf("Subnet with nameID %s not found in VPC %s", nameID, vpcName)
}

// (1) get spiderIID
// (2) delete Resource(SystemId)
// (3) delete IID
func RemoveSubnet(connectionName string, vpcName string, nameID string, force string) (bool, error) {
	cblog.Info("call RemoveSubnet()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	vpcName, err = EmptyCheckAndTrim("vpcName", vpcName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	nameID, err = EmptyCheckAndTrim("nameID", nameID)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	vpcSPLock.Lock(connectionName, vpcName)
	defer vpcSPLock.Unlock(connectionName, vpcName)

	// reject while a VM being created refers to it (see InUseRegistry.go)
	if err := checkNotInUse(connectionName, inUseSubnet, subnetRefName(vpcName, nameID), nameID); err != nil {
		cblog.Error(err)
		return false, err
	}

	// (1) get spiderIID for creating driverIID
	var iidInfo SubnetIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		// 1. get VPC IIDInfo
		var iidInfoList []*VPCIIDInfo
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
		castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, vpcName)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
		vpcIIDInfo := *castedIIDInfo.(*VPCIIDInfo)

		// 2. get Subnet IIDInfo
		err = infostore.GetBy3Conditions(&iidInfo, CONNECTION_NAME_COLUMN, vpcIIDInfo.ConnectionName, NAME_ID_COLUMN, nameID, OWNER_VPC_NAME_COLUMN, vpcName)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	} else {
		err = infostore.GetBy3Conditions(&iidInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID, OWNER_VPC_NAME_COLUMN, vpcName)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	}

	// (2) delete Resource(SystemId)
	driverIId := getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})
	result := false

	cldConn, err := ccm.GetZoneLevelCloudConnection(connectionName, iidInfo.ZoneId)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	handler, err := cldConn.CreateVPCHandler()
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	var iidVPCInfo VPCIIDInfo
	err = infostore.GetByConditions(&iidVPCInfo, CONNECTION_NAME_COLUMN, iidInfo.ConnectionName, NAME_ID_COLUMN, vpcName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}
	result, err = handler.(cres.VPCHandler).RemoveSubnet(getDriverIID(cres.IID{NameId: iidVPCInfo.NameId, SystemId: iidVPCInfo.SystemId}), driverIId)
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

	// (3) delete IID
	_, err = infostore.DeleteBy3Conditions(&SubnetIIDInfo{}, CONNECTION_NAME_COLUMN, iidInfo.ConnectionName, NAME_ID_COLUMN, nameID,
		OWNER_VPC_NAME_COLUMN, vpcName)
	if err != nil {
		cblog.Error(err)
		if force != "true" {
			return false, err
		}
	}

	return result, nil
}

// remove CSP's Subnet(SystemId)
func RemoveCSPSubnet(connectionName string, vpcName string, systemID string) (bool, error) {
	cblog.Info("call DeleteCSPSubnet()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	vpcName, err = EmptyCheckAndTrim("vpcName", vpcName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	systemID, err = EmptyCheckAndTrim("systemID", systemID)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	cldConn, err := ccm.GetCloudConnection(connectionName)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	handler, err := cldConn.CreateVPCHandler()
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	iid := cres.IID{NameId: "", SystemId: systemID}

	// serialize with other subnet changes and DeleteVPC on the owner VPC
	vpcSPLock.Lock(connectionName, vpcName)
	defer vpcSPLock.Unlock(connectionName, vpcName)

	// delete Resource(SystemId)
	result := false
	// get owner vpc IIDInfo
	var iidVPCInfo VPCIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		var iidInfoList []*VPCIIDInfo
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
		castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, vpcName)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
		iidVPCInfo = *castedIIDInfo.(*VPCIIDInfo)
	} else {
		err = infostore.GetByConditions(&iidVPCInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, vpcName)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	}
	result, err = handler.(cres.VPCHandler).RemoveSubnet(getDriverIID(cres.IID{NameId: iidVPCInfo.NameId, SystemId: iidVPCInfo.SystemId}), iid)
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	return result, nil
}

// (1) get spiderIID
// (2) delete Resource(SystemId)
// (3) delete IID
func DeleteVPC(connectionName string, rsType string, nameID string, force string) (bool, error) {
	cblog.Info("call DeleteeVPC()")

	// check empty and trim user inputs
	connectionName, err := EmptyCheckAndTrim("connectionName", connectionName)
	if err != nil {
		cblog.Error(err)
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

	handler, err := cldConn.CreateVPCHandler()
	if err != nil {
		cblog.Error(err)
		return false, err
	}

	vpcSPLock.Lock(connectionName, nameID)
	defer vpcSPLock.Unlock(connectionName, nameID)

	// reject while a VM being created refers to it (see InUseRegistry.go)
	if err := checkNotInUse(connectionName, inUseVPC, nameID, nameID); err != nil {
		cblog.Error(err)
		return false, err
	}

	// (1) get spiderIID for creating driverIID
	var iidInfo VPCIIDInfo
	if os.Getenv("PERMISSION_BASED_CONTROL_MODE") != "" {
		var iidInfoList []*VPCIIDInfo
		err = getAuthIIDInfoList(connectionName, &iidInfoList)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
		castedIIDInfo, err := getAuthIIDInfo(&iidInfoList, nameID)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
		iidInfo = *castedIIDInfo.(*VPCIIDInfo)
	} else {
		err = infostore.GetByConditions(&iidInfo, CONNECTION_NAME_COLUMN, connectionName, NAME_ID_COLUMN, nameID)
		if err != nil {
			cblog.Error(err)
			return false, err
		}
	}

	// (2) delete Resource(SystemId)
	driverIId := getDriverIID(cres.IID{NameId: iidInfo.NameId, SystemId: iidInfo.SystemId})

	// KT VPC is metadata-only and subnets are zone-wide; pre-delete only this Spider's subnets to avoid touching other Spider instances' tiers.
	if providerName, pErr := ccm.GetProviderNameByConnectionName(connectionName); pErr == nil && providerName == "KT" {
		var subnetIIDInfoList []*SubnetIIDInfo
		if listErr := infostore.ListByConditions(&subnetIIDInfoList, CONNECTION_NAME_COLUMN, iidInfo.ConnectionName, OWNER_VPC_NAME_COLUMN, iidInfo.NameId); listErr == nil {
			for _, subnetInfo := range subnetIIDInfoList {
				subnetDriverIId := getDriverIID(cres.IID{NameId: subnetInfo.NameId, SystemId: subnetInfo.SystemId})
				if _, removeErr := handler.(cres.VPCHandler).RemoveSubnet(driverIId, subnetDriverIId); removeErr != nil {
					// Do not delete the VPC from metadb while a subnet (KT tier) remains in the CSP:
					// it used to continue and leave an orphan tier that blocks re-creating the same CIDR (409).
					if checkNotFoundError(removeErr) || force == "true" {
						cblog.Warnf("DeleteVPC: failed to remove subnet %s (continuing): %v", subnetInfo.NameId, removeErr)
					} else {
						cblog.Error(removeErr)
						return false, fmt.Errorf("failed to remove the subnet '%s' of VPC '%s': %w", subnetInfo.NameId, iidInfo.NameId, removeErr)
					}
				}
			}
		}
	}

	result := false
	result, err = handler.(cres.VPCHandler).DeleteVPC(driverIId)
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

	// (3) delete IID
	// for vPC
	_, err = infostore.DeleteByConditions(&VPCIIDInfo{}, CONNECTION_NAME_COLUMN, iidInfo.ConnectionName, NAME_ID_COLUMN, iidInfo.NameId)
	if err != nil {
		cblog.Error(err)
		if force != "true" {
			return false, err
		}
	}
	// for Subnet list
	_, err2 := infostore.DeleteByConditions(&SubnetIIDInfo{}, CONNECTION_NAME_COLUMN, iidInfo.ConnectionName, OWNER_VPC_NAME_COLUMN, iidInfo.NameId)
	if err2 != nil {
		cblog.Error(err2)
		if force != "true" {
			return false, err2
		}
	}
	return result, nil
}

func CountAllVPCs() (int64, error) {
	var info VPCIIDInfo
	count, err := infostore.CountAllNameIDs(&info)
	if err != nil {
		cblog.Error(err)
		return count, err
	}

	return count, nil
}

func CountVPCsByConnection(connectionName string) (int64, error) {
	var info VPCIIDInfo
	count, err := infostore.CountNameIDsByConnection(&info, connectionName)
	if err != nil {
		cblog.Error(err)
		return count, err
	}

	return count, nil
}

func CountAllSubnets() (int64, error) {
	var info SubnetIIDInfo
	count, err := infostore.CountAllNameIDs(&info)
	if err != nil {
		cblog.Error(err)
		return count, err
	}

	return count, nil
}

func CountSubnetsByConnection(connectionName string) (int64, error) {
	var info SubnetIIDInfo
	count, err := infostore.CountNameIDsByConnection(&info, connectionName)
	if err != nil {
		cblog.Error(err)
		return count, err
	}

	return count, nil
}

func inc(i int) int {
	return i + 1
}

// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// program by ysjeon@mz.co.kr, 2019.07.
// modify by devunet@mz.co.kr, 2019.11.

package resources

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/googleapi"

	"time"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type GCPVPCHandler struct {
	Region     idrv.RegionInfo
	Ctx        context.Context
	Client     *compute.Service
	Credential idrv.CredentialInfo
}

// TODO: subnets are created in the background, so VPC creation should wait until all of them are visible (otherwise some info is missing)
// #1067 GCP does not use a zone when creating a subnet
func (vVPCHandler *GCPVPCHandler) CreateVPC(vpcReqInfo irs.VPCReqInfo) (irs.VPCInfo, error) {
	cblogger.Debug(vpcReqInfo)

	if vpcReqInfo.IId.NameId == "" {
		cblogger.Infof("The VPC name [%s] to be created does not exist.", vpcReqInfo.IId.NameId)
		return irs.VPCInfo{}, errors.New("Invalid Request - VPC NameId is required.")
	}

	if vpcReqInfo.SubnetInfoList == nil {
		cblogger.Info("There is no subnet information for the VPC to be created.")
		return irs.VPCInfo{}, errors.New("Invalid Request - Subnet information is required.")
	}

	cblogger.Infof("Checking if the [%s] VPC has been created.", vpcReqInfo.IId.NameId)
	_, errChkVpc := vVPCHandler.GetVPC(irs.IID{SystemId: vpcReqInfo.IId.NameId})
	if errChkVpc == nil {
		cblogger.Infof("The [%s] VPCs already exist.", vpcReqInfo.IId.NameId)
		return irs.VPCInfo{}, errors.New("Already Exist - " + vpcReqInfo.IId.NameId)
	}

	projectID := vVPCHandler.Credential.ProjectID
	region := vVPCHandler.Region.Region
	name := vpcReqInfo.IId.NameId

	autoCreateSubnetworks := false // Do not auto-create subnets in the VPC

	network := &compute.Network{
		Name: name,
		//Name:                  GetCBDefaultVNetName(),
		AutoCreateSubnetworks: autoCreateSubnetworks,
		ForceSendFields:       []string{"AutoCreateSubnetworks"},
	}

	cblogger.Infof("[%s] VPC creation initiated.", name)
	cblogger.Debug(network)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vVPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcReqInfo.IId.NameId,
		CloudOSAPI:   "Insert()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	req, err := vVPCHandler.Client.Networks.Insert(projectID, network).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		cblogger.Errorf("[%s] VPC creation failed.", name)
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()

		callogger.Info(call.String(callLogInfo))
		return irs.VPCInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	rollbackVPC := func() {
		if _, delErr := vVPCHandler.DeleteVPC(irs.IID{SystemId: name}); delErr != nil {
			cblogger.Warnf("rollback CreateVPC: failed to delete VPC %s: %v", name, delErr)
		}
	}

	cblogger.Infof("[%s] VPC is being created successfully - Resource ID: [%d]", name, req.Id)
	errWait := vVPCHandler.WaitUntilComplete(strconv.FormatUint(req.Id, 10), true)
	if errWait != nil {
		cblogger.Errorf("Failed to wait for [%s] VPC creation completion.", name)
		cblogger.Error(errWait)
		rollbackVPC()
		return irs.VPCInfo{}, errWait
	}

	// Create subnets
	vpcNetworkUrl := "https://www.googleapis.com/compute/v1/projects/" + projectID + "/global/networks/" + vpcReqInfo.IId.NameId
	for _, item := range vpcReqInfo.SubnetInfoList {
		subnetName := item.IId.NameId
		cblogger.Infof("Checking if the [%s] subnet to be created already exists.", subnetName)
		checkInfo, err := vVPCHandler.Client.Subnetworks.Get(projectID, region, subnetName).Do()
		if err == nil {
			cblogger.Errorf("The [%s] subnet already exists.", subnetName)
			rollbackVPC()
			return irs.VPCInfo{}, errors.New("Already Exist - " + subnetName + " Subnet is exist")
		}
		cblogger.Info(" Subnet info : ", checkInfo)

		// Create the subnet
		subnetWork := &compute.Subnetwork{
			Name:        subnetName,
			IpCidrRange: item.IPv4_CIDR,
			Network:     vpcNetworkUrl,
		}
		cblogger.Infof("[%s] Subnet creation started.", subnetName)
		cblogger.Debug(subnetWork)

		infoSubnet, errSubnet := vVPCHandler.Client.Subnetworks.Insert(projectID, region, subnetWork).Do()
		if errSubnet != nil {
			cblogger.Error(errSubnet)
			rollbackVPC()
			return irs.VPCInfo{}, errors.New("Making Subnet Error - " + subnetName)
		}

		cblogger.Infof("[%s] Subnet creation successful - Resource ID: [%d]", subnetName, infoSubnet.Id)
		errWait := vVPCHandler.WaitUntilComplete(strconv.FormatUint(infoSubnet.Id, 10), false)
		if errWait != nil {
			cblogger.Errorf("Failed to wait for [%s] Subnet creation completion.", subnetName)
			cblogger.Error(errWait)
			rollbackVPC()
			return irs.VPCInfo{}, errWait
		}

		cblogger.Infof("[%s] Subnet creation completed.", subnetName)
		cblogger.Debug(infoSubnet)
	}

	// Return the latest info
	vpcInfo, errVPC := vVPCHandler.GetVPC(irs.IID{SystemId: vpcReqInfo.IId.NameId})
	if errVPC != nil {
		cblogger.Errorf("Failed to retrieve the final information of the [%s] VPC created.", vpcReqInfo.IId.NameId)
		cblogger.Error(errVPC)
		rollbackVPC()
		return irs.VPCInfo{}, errVPC
	}
	vpcInfo.IId.NameId = vpcReqInfo.IId.NameId

	return vpcInfo, nil
}

// Wait until the VPC info can (or can no longer) be retrieved
// waitFound: true waits until the info is found (create) / false waits until it is gone (delete)
func (vVPCHandler *GCPVPCHandler) WaitForRunVpc(name string, waitFound bool) error {
	cblogger.Info("======> Waiting for the VPC information to be retrieved.")

	before_time := time.Now()
	max_time := 300 // Check for at most 300 seconds

	cblogger.Infof("Checking every 1 second until VPC information retrieval is %v.", waitFound)
	for {
		cblogger.Infof("==> Retrieving [%s] VPC information", name)
		vpcInfo, errVnet := vVPCHandler.Client.Networks.Get(vVPCHandler.Credential.ProjectID, name).Do()

		//============================
		// Wait until the info is found
		//============================
		if waitFound {
			if errVnet != nil {
				cblogger.Errorf("==> Failed to retrieve [%s] VPC information", name)
				cblogger.Error(errVnet)

				time.Sleep(time.Second * 1)
				after_time := time.Now()
				diff := after_time.Sub(before_time)
				if int(diff.Seconds()) > max_time {
					cblogger.Errorf("Forcibly ending after [%d] seconds as [%s] VPC information has not been retrieved.", max_time, name)
					return errVnet
				}
			} else {
				cblogger.Infof("==> [%s] VPC information retrieval complete", name)
				cblogger.Debug(vpcInfo)
				return nil
			}
		} else {
			//============================
			// Wait until the info is gone
			//============================
			if errVnet == nil {
				cblogger.Errorf("==> [%s] VPC information retrieval successful", name)
				cblogger.Debug(vpcInfo)

				time.Sleep(time.Second * 1)
				after_time := time.Now()
				diff := after_time.Sub(before_time)
				if int(diff.Seconds()) > max_time {
					cblogger.Errorf("[%d] seconds waited, but [%s] VPC information is still being retrieved, so the wait was forcibly terminated.", max_time, name)
					return errors.New("Wait was forcibly terminated after waiting 300 seconds because the information for the created VPC named " + name + " is still being retrieved.")
				}
			} else {
				cblogger.Infof("==> [%s] VPC information has disappeared", name)
				return nil
			}
		} // end of waitFound
	}

	return nil
}

// Wait until the subnet info can (or can no longer) be retrieved
// waitFound: true waits until the info is found (create) / false waits until it is gone (delete)
func (vVPCHandler *GCPVPCHandler) WaitForRunSubnet(subnetName string, waitFound bool) error {
	cblogger.Info("======> Waiting for Subnet information to be retrieved.")

	before_time := time.Now()
	max_time := 300 // Check for at most 300 seconds

	cblogger.Infof("Checking every 1 second until Subnet information retrieval is %v.", waitFound)
	for {
		cblogger.Infof("--> Checking if the created [%s] Subnet exists.", subnetName)
		chkInfo, err := vVPCHandler.Client.Subnetworks.Get(vVPCHandler.Credential.ProjectID, vVPCHandler.Region.Region, subnetName).Do()
		//============================
		// Wait until the info is found
		//============================
		if waitFound {
			if err != nil {
				cblogger.Errorf("==> [%s] Failed to retrieve Subnet information.", subnetName)
				cblogger.Debug(err)

				time.Sleep(time.Second * 1)
				after_time := time.Now()
				diff := after_time.Sub(before_time)
				if int(diff.Seconds()) > max_time {
					cblogger.Errorf("After waiting for [%d] seconds, the [%s] Subnet information was not retrieved, so the process was forcibly terminated.", max_time, subnetName)
					return errors.New("the retrieval of the created Subnet information took too long, so it was forcibly terminated")
				}
			} else {
				cblogger.Infof("==> [%s] Subnet information retrieval complete", subnetName)
				cblogger.Debug(chkInfo)
				return nil
			}
		} else {
			//============================
			// Wait until the info is gone
			//============================
			if err == nil {
				cblogger.Errorf("==> [%s] Subnet information retrieval complete", subnetName)
				cblogger.Debug(chkInfo)

				time.Sleep(time.Second * 1)
				after_time := time.Now()
				diff := after_time.Sub(before_time)
				if int(diff.Seconds()) > max_time {
					cblogger.Errorf("After waiting for [%d] seconds, the [%s] Subnet information is still being retrieved, so the wait was forcibly terminated.", max_time, subnetName)
					return errors.New("After waiting for 300 seconds, the created " + subnetName + " Subnet information is still being retrieved, so the wait was forcibly terminated.")
				}
			} else {
				cblogger.Debug(err)
				cblogger.Infof("==> [%s] Subnet information has disappeared", subnetName)
				return nil
			}
		} // end of waitFound
	}

	return nil
}

//https://cloud.google.com/compute/docs/reference/rest/v1/globalOperations/list
//GET https://compute.googleapis.com/compute/v1/projects/{project}/global/operations
//https://godoc.org/google.golang.org/api/compute/v1#GlobalOperationsGetCall.Do
//https://cloud.google.com/compute/docs/reference/rest/v1/globalOperations/list

// https://cloud.google.com/compute/docs/reference/rest/v1/globalOperations/get
//
// resourceId: the resource value returned by the API call
// VPC: global
// https://www.googleapis.com/compute/v1/projects/mcloud-barista2020/global/networks/cb-vpc-load-test
// Subnet : Regions
// https://www.googleapis.com/compute/v1/projects/mcloud-barista2020/regions/asia-northeast3/operations/operation-1590139586815-5a6393937274c-71aebdca-1574e4d7
// TODO: the 404 error could be used to pick global or regional automatically; move to a common util if needed
func (vVPCHandler *GCPVPCHandler) WaitUntilComplete(resourceId string, isGlobalAction bool) error {
	return vVPCHandler.waitUntilCompleteInRegion(vVPCHandler.Region.Region, resourceId, isGlobalAction, nil)
}

// waitUntilCompleteInRegion waits for an operation; a regional operation is looked up in the given region.
// The region must be the one the operation belongs to (e.g. a subnet's own region): a lookup in another
// region returns 404.
// A 404 on the operation is taken as completed only when gone is nil. For a delete, gone reports whether
// the deleted resource is really gone: a 404 on the operation then ends the wait only once gone returns
// true, and the wait goes on (until the timeout) while the resource still exists. Up to 3 consecutive
// gone lookup errors are tolerated.
func (vVPCHandler *GCPVPCHandler) waitUntilCompleteInRegion(region string, resourceId string, isGlobalAction bool, gone func() (bool, error)) error {
	//project string, operation string
	project := vVPCHandler.Credential.ProjectID

	before_time := time.Now()
	max_time := 300 // Check for at most 300 seconds

	var opSatus *compute.Operation
	var err error
	goneErrCount := 0

	for {
		//opSatus, err := vVPCHandler.Client.GlobalOperations.Get(project, resourceId).Do()
		if isGlobalAction {
			opSatus, err = vVPCHandler.Client.GlobalOperations.Get(project, resourceId).Do()
		} else {
			opSatus, err = vVPCHandler.Client.RegionOperations.Get(project, region, resourceId).Do()
		}
		if err != nil {
			// Only a 404 on the operation is handled here (a real GCP 404: a substring match on
			// "404" could also hit another error's text); any other lookup error is returned.
			var gErr *googleapi.Error
			if !errors.As(err, &gErr) || gErr.Code != 404 {
				return err
			}
			if gone == nil {
				cblogger.Infof("Operation %s not found, assuming it has already completed successfully.", resourceId)
				return nil
			}
			// the operation is not found: done only when the deleted resource is really gone
			isGone, goneErr := gone()
			switch {
			case goneErr != nil:
				goneErrCount++
				cblogger.Warnf("Operation %s not found and the resource lookup failed (%d/3): %v", resourceId, goneErrCount, goneErr)
				if goneErrCount >= 3 {
					return fmt.Errorf("operation %s not found and the resource lookup failed 3 times in a row: %w", resourceId, goneErr)
				}
			case isGone:
				cblogger.Infof("Operation %s not found and the resource is gone, so the delete has completed.", resourceId)
				return nil
			default:
				goneErrCount = 0
				cblogger.Infof("Operation %s not found but the resource still exists, so keep waiting.", resourceId)
			}
		} else {
			cblogger.Infof("==> Status : Progress : [%d] / [%s]", opSatus.Progress, opSatus.Status)
		}

		//PENDING, RUNNING, or DONE.
		if opSatus != nil && opSatus.Status == "DONE" {
			// Check if the operation completed with errors
			if opSatus.Error != nil {
				if opSatus.Error.Errors != nil {
					for _, errDetail := range opSatus.Error.Errors {
						// Check for CIDR conflict-related errors
						errMsg := strings.ToLower(errDetail.Message)
						if strings.Contains(errMsg, "overlap") || strings.Contains(errMsg, "conflict") ||
							strings.Contains(errMsg, "range") || strings.Contains(errMsg, "cidr") ||
							strings.Contains(errMsg, "address") || strings.Contains(errMsg, "invalid") {
							return fmt.Errorf("CIDR conflict detected in operation: %s - %s", errDetail.Code, errDetail.Message)
						}
					}
				}
				// Return general operation error
				return fmt.Errorf("operation failed: %v", opSatus.Error)
			}
			cblogger.Info("The request has been processed successfully, so the wait is terminated.")
			return nil
		}

		time.Sleep(time.Second * 1)
		after_time := time.Now()
		diff := after_time.Sub(before_time)
		if int(diff.Seconds()) > max_time {
			cblogger.Errorf("After waiting for [%d] seconds, the status of resource [%s] has not been completed, so the wait was forcibly terminated.", max_time, resourceId)
			return errors.New("The wait was forcibly terminated as the request operation took too long to complete.")
		}
	}

	return nil
}

// subnetGoneFunc returns a gone check for waitUntilCompleteInRegion: the subnet is gone on a 404.
func (vVPCHandler *GCPVPCHandler) subnetGoneFunc(region string, subnetName string) func() (bool, error) {
	return func() (bool, error) {
		_, err := vVPCHandler.Client.Subnetworks.Get(vVPCHandler.Credential.ProjectID, region, subnetName).Do()
		return gcpResourceGone(err)
	}
}

// networkGoneFunc returns a gone check for waitUntilCompleteInRegion: the network is gone on a 404.
func (vVPCHandler *GCPVPCHandler) networkGoneFunc(networkName string) func() (bool, error) {
	return func() (bool, error) {
		_, err := vVPCHandler.Client.Networks.Get(vVPCHandler.Credential.ProjectID, networkName).Do()
		return gcpResourceGone(err)
	}
}

// gcpResourceGone maps the error of a resource Get to (gone, lookup error): a 404 means gone,
// no error means the resource still exists, and any other error is a lookup error.
func gcpResourceGone(err error) (bool, error) {
	if err == nil {
		return false, nil
	}
	var gErr *googleapi.Error
	if errors.As(err, &gErr) && gErr.Code == 404 {
		return true, nil
	}
	return false, err
}

func (vVPCHandler *GCPVPCHandler) ListVPC() ([]*irs.VPCInfo, error) {
	projectID := vVPCHandler.Credential.ProjectID
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vVPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: "",
		CloudOSAPI:   "List()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	vpcInfo := []*irs.VPCInfo{}

	err := vVPCHandler.Client.Networks.List(projectID).Pages(vVPCHandler.Ctx, func(vpcList *compute.NetworkList) error {
		for _, item := range vpcList.Items {
			// Use Networks.List() result directly instead of calling GetVPC()
			subnetInfoList := []irs.SubnetInfo{}
			var subnetErrs []string

			// Get subnet information if subnets exist. A subnet deleted after the list call is
			// skipped; any other subnet error keeps the VPC and is reported in its KeyValueList,
			// instead of failing the whole list.
			if item == nil {
				continue
			}
			for _, subnetURL := range item.Subnetworks {
				str := strings.Split(subnetURL, "/")
				if len(str) < 3 {
					continue
				}
				region := str[len(str)-3]
				subnet := str[len(str)-1]
				infoSubnet, err := vVPCHandler.Client.Subnetworks.Get(projectID, region, subnet).Do()
				if err != nil {
					cblogger.Error(err)
					if isGCPNotFoundError(err) {
						continue
					}
					subnetErrs = append(subnetErrs, fmt.Sprintf("failed to get the subnet %s: %v", subnet, err))
					continue
				}
				subnetInfoList = append(subnetInfoList, mappingSubnet(infoSubnet))
			}

			networkInfo := irs.VPCInfo{
				IId: irs.IID{
					NameId:   item.Name,
					SystemId: item.Name,
				},
				IPv4_CIDR:      "GCP VPC does not support IPv4_CIDR",
				SubnetInfoList: subnetInfoList,
			}
			// Use StructToKeyValueList for VPC metadata
			networkInfo.KeyValueList = irs.StructToKeyValueList(item)
			if len(subnetErrs) > 0 {
				networkInfo.KeyValueList = append(networkInfo.KeyValueList, irs.KeyValue{Key: "LookupError", Value: strings.Join(subnetErrs, "; ")})
			}

			vpcInfo = append(vpcInfo, &networkInfo)
		}
		return nil
	})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()

		callogger.Info(call.String(callLogInfo))

		return nil, err
	}
	callogger.Info(call.String(callLogInfo))

	return vpcInfo, nil
}

func (vVPCHandler *GCPVPCHandler) GetVPC(vpcIID irs.IID) (irs.VPCInfo, error) {

	projectID := vVPCHandler.Credential.ProjectID
	region := vVPCHandler.Region.Region
	systemId := vpcIID.SystemId

	cblogger.Infof("SystemID : [%s]", systemId)
	subnetInfoList := []irs.SubnetInfo{}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vVPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcIID.SystemId,
		CloudOSAPI:   "Get()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	infoVPC, err := vVPCHandler.Client.Networks.Get(projectID, systemId).Do()
	//infoVPC, err := vVPCHandler.Client.Networks.Get(projectID, name).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()

		callogger.Info(call.String(callLogInfo))
		return irs.VPCInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Debug(infoVPC)
	if infoVPC.Subnetworks != nil {
		for _, item := range infoVPC.Subnetworks {
			str := strings.Split(item, "/")
			region = str[len(str)-3]
			subnet := str[len(str)-1]
			infoSubnet, err := vVPCHandler.Client.Subnetworks.Get(projectID, region, subnet).Do()
			if err != nil {
				// a subnet being deleted can vanish between the network and the subnet lookups: skip it
				var gErr *googleapi.Error
				if errors.As(err, &gErr) && gErr.Code == 404 {
					cblogger.Infof("The subnet [%s] no longer exists, so it is skipped", subnet)
					continue
				}
				cblogger.Error(err)
				return irs.VPCInfo{}, err
			}
			subnetInfoList = append(subnetInfoList, mappingSubnet(infoSubnet))
		}

	}

	networkInfo := irs.VPCInfo{
		IId: irs.IID{
			NameId: infoVPC.Name,
			//SystemId: strconv.FormatUint(infoVPC.Id, 10),
			SystemId: infoVPC.Name,
		},
		IPv4_CIDR:      "GCP VPC does not support IPv4_CIDR",
		SubnetInfoList: subnetInfoList,
	}
	networkInfo.KeyValueList = irs.StructToKeyValueList(infoVPC)
	return networkInfo, nil
}

func mappingSubnet(subnet *compute.Subnetwork) irs.SubnetInfo {
	regionStr := strings.Split(subnet.Region, "/")
	region := regionStr[len(regionStr)-1]
	subnetInfo := irs.SubnetInfo{
		IId: irs.IID{
			NameId: subnet.Name,
			//SystemId: strconv.FormatUint(subnet.Id, 10),
			SystemId: subnet.Name,
		},
		IPv4_CIDR: subnet.IpCidrRange,
	}

	subnetInfo.KeyValueList = irs.StructToKeyValueList(subnet)

	// Add region and subnet information for DeleteVPC functionality
	subnetInfo.KeyValueList = append(subnetInfo.KeyValueList, irs.KeyValue{Key: "region", Value: region})
	subnetInfo.KeyValueList = append(subnetInfo.KeyValueList, irs.KeyValue{Key: "subnet", Value: subnet.Name})

	return subnetInfo
}

func (vVPCHandler *GCPVPCHandler) DeleteVPC(vpcID irs.IID) (bool, error) {
	projectID := vVPCHandler.Credential.ProjectID
	name := vpcID.SystemId
	cblogger.Infof("Name : [%s]", name)
	subnetInfo, subErr := vVPCHandler.GetVPC(vpcID)
	if subErr != nil {
		cblogger.Error(subErr)
		return false, subErr
	}
	if subnetInfo.SubnetInfoList != nil {
		for _, item := range subnetInfo.SubnetInfoList {
			for _, si := range item.KeyValueList {
				if si.Key == "region" {
					region := si.Value
					infoSubnet, infoSubErr := vVPCHandler.Client.Subnetworks.Delete(projectID, region, item.IId.NameId).Do()
					if infoSubErr != nil {
						return false, infoSubErr
					}
					cblogger.Info("Delete subnet result :", infoSubnet)

					// Wait until the subnet is fully deleted
					/*
						errChkSubnetStatus := vVPCHandler.WaitForRunSubnet(item.IId.NameId, false)
						if errChkSubnetStatus != nil {
							return false, errChkSubnetStatus
						}
					*/

					cblogger.Infof("[%s] Subnet deletion successful - Resource ID: [%d]", item.IId.NameId, infoSubnet.Id)
					// wait in the subnet's own region: the handler's region returned 404 for a subnet
					// in another region, and that 404 was taken as "deletion completed"
					opRegion := region
					if infoSubnet.Region != "" {
						opRegion = extractGCPRegionFromSelfLink(infoSubnet.Region)
					}
					errWait := vVPCHandler.waitUntilCompleteInRegion(opRegion, strconv.FormatUint(infoSubnet.Id, 10), false,
						vVPCHandler.subnetGoneFunc(region, item.IId.NameId))
					if errWait != nil {
						cblogger.Errorf("[%s] Subnet deletion completion wait failed", item.IId.NameId)
						cblogger.Error(errWait)
						return false, errWait
					}

				}
			}
		}
	}
	cblogger.Info("[NOW Delete VPC]")
	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vVPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: vpcID.SystemId,
		CloudOSAPI:   "Delete()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	info, err := vVPCHandler.Client.Networks.Delete(projectID, name).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	cblogger.Debug(info)
	if err != nil {
		cblogger.Error(err)
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		return false, err
	}

	// Wait until it is deleted
	/*
		errChkVpcStatus := vVPCHandler.WaitForRunVpc(name, false)
		if errChkVpcStatus != nil {
			return false, errChkVpcStatus
		}
	*/

	cblogger.Infof("Waiting for [%s] VPC to be finally deleted - Resource ID: [%d]", name, info.Id)
	errChkVpcStatus := vVPCHandler.waitUntilCompleteInRegion(vVPCHandler.Region.Region, strconv.FormatUint(info.Id, 10), true,
		vVPCHandler.networkGoneFunc(name))
	callogger.Info(call.String(callLogInfo))
	if errChkVpcStatus != nil {
		callLogInfo.ErrorMSG = errChkVpcStatus.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Errorf("[%s] VPC deletion completion wait failed", name)
		cblogger.Error(errChkVpcStatus)
		return false, errChkVpcStatus
	}

	return true, nil
}

func (VPCHandler *GCPVPCHandler) AddSubnet(vpcIID irs.IID, subnetInfo irs.SubnetInfo) (irs.VPCInfo, error) {
	_, errSubnet := VPCHandler.CreateSubnet(vpcIID.SystemId, subnetInfo)
	if errSubnet != nil {
		return irs.VPCInfo{}, errSubnet
	}

	return VPCHandler.GetVPC(vpcIID)
}

// Returns an empty SubnetInfo and nil: the result is not used anywhere yet
func (vVPCHandler *GCPVPCHandler) CreateSubnet(vpcId string, reqSubnetInfo irs.SubnetInfo) (irs.SubnetInfo, error) {
	cblogger.Debug(reqSubnetInfo)

	projectID := vVPCHandler.Credential.ProjectID
	region := vVPCHandler.Region.Region

	// Create the subnet
	vpcNetworkUrl := "https://www.googleapis.com/compute/v1/projects/" + projectID + "/global/networks/" + vpcId
	subnetName := reqSubnetInfo.IId.NameId
	cblogger.Infof("Checking if the [%s] Subnet to be created exists.", subnetName)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vVPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: reqSubnetInfo.IId.NameId,
		CloudOSAPI:   "CreateSubnet()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	checkInfo, err := vVPCHandler.Client.Subnetworks.Get(projectID, region, subnetName).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err == nil {
		callLogInfo.ErrorMSG = "Subnet already exists"
		cblogger.Errorf("[%s] Subnet already exists ", subnetName)
		callogger.Info(call.String(callLogInfo))
		return irs.SubnetInfo{}, errors.New("Already Exist - " + subnetName + " Subnet is exist")
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Info("Subnet info : ", checkInfo)

	// Create the subnet
	subnetWork := &compute.Subnetwork{
		Name:        subnetName,
		IpCidrRange: reqSubnetInfo.IPv4_CIDR,
		Network:     vpcNetworkUrl,
	}
	cblogger.Infof("[%s] Starting Subnet Creation ", subnetName)
	cblogger.Debug(subnetWork)

	infoSubnet, errSubnet := vVPCHandler.Client.Subnetworks.Insert(projectID, region, subnetWork).Do()
	if errSubnet != nil {
		cblogger.Error(errSubnet)
		return irs.SubnetInfo{}, errors.New("Making Subnet Error - " + subnetName)
	}

	cblogger.Debug(infoSubnet)
	// Subnet creation takes time to become visible, so wait
	cblogger.Infof("[%s] Subnet creation successful - Resource ID: [%d]", subnetName, infoSubnet.Id)
	errWait := vVPCHandler.WaitUntilComplete(strconv.FormatUint(infoSubnet.Id, 10), false)
	if errWait != nil {
		cblogger.Errorf("[%s] Subnet creation completion wait failed", subnetName)
		cblogger.Error(errWait)
		return irs.SubnetInfo{}, errWait
	}

	cblogger.Infof("[%s] Subnet creation complete", subnetName)
	cblogger.Debug(infoSubnet)

	return irs.SubnetInfo{}, nil
}

func (vVPCHandler *GCPVPCHandler) RemoveSubnet(vpcIID irs.IID, subnetIID irs.IID) (bool, error) {
	cblogger.Infof("Deleting [%s] Subnet of [%s] VPC", vpcIID.SystemId, subnetIID.SystemId)

	projectID := vVPCHandler.Credential.ProjectID
	region := vVPCHandler.Region.Region

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   vVPCHandler.Region.Zone,
		ResourceType: call.VPCSUBNET,
		ResourceName: subnetIID.SystemId,
		CloudOSAPI:   "CreateVpc()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	infoSubnet, infoSubErr := vVPCHandler.Client.Subnetworks.Delete(projectID, region, subnetIID.SystemId).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if infoSubErr != nil {
		callLogInfo.ErrorMSG = infoSubErr.Error()

		callogger.Info(call.String(callLogInfo))
		cblogger.Error(infoSubErr)
		return false, infoSubErr
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Info("Delete subnet result :", infoSubnet)

	// Wait until the subnet is fully deleted
	cblogger.Infof("[%s] Subnet deletion successful - Resource ID: [%d]", subnetIID.SystemId, infoSubnet.Id)
	errWait := vVPCHandler.waitUntilCompleteInRegion(region, strconv.FormatUint(infoSubnet.Id, 10), false,
		vVPCHandler.subnetGoneFunc(region, subnetIID.SystemId))
	if errWait != nil {
		cblogger.Errorf("[%s] Subnet deletion completion wait failed", subnetIID.SystemId)
		cblogger.Error(errWait)
		return false, errWait
	}

	return true, nil
}

func (vpcHandler *GCPVPCHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(vpcHandler.Region, call.VPCSUBNET, string(call.VPCSUBNET), "ListIID()")
	start := call.Start()

	projectID := vpcHandler.Credential.ProjectID

	var iidList []*irs.IID

	err := vpcHandler.Client.Networks.List(projectID).Pages(vpcHandler.Ctx, func(vpcList *compute.NetworkList) error {
		for _, item := range vpcList.Items {
			iid := irs.IID{
				NameId:   item.Name,
				SystemId: item.Name,
			}

			iidList = append(iidList, &iid)
		}
		return nil
	})
	hiscallInfo.ElapsedTime = call.Elapsed(start)

	if err != nil {
		LoggingError(hiscallInfo, err)
		cblogger.Error(err)
		return nil, err
	}
	calllogger.Info(call.String(hiscallInfo))

	return iidList, nil
}

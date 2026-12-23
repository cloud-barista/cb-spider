package resources

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"time"

	"github.com/IBM/platform-services-go-sdk/globalsearchv2"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/globaltaggingv1"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ibm/utils/kubernetesserviceapiv1"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const (
	IBM_VPC_LIST_MAX_ATTEMPTS   = 3
	IBM_VPC_LIST_TIMEOUT        = time.Minute
	IBM_VPC_LIST_RETRY_INTERVAL = 2 * time.Second
)

type IbmVPCHandler struct {
	Region         idrv.RegionInfo
	CredentialInfo idrv.CredentialInfo
	VpcService     *vpcv1.VpcV1
	Ctx            context.Context
	TaggingService *globaltaggingv1.GlobalTaggingV1
	SearchService  *globalsearchv2.GlobalSearchV2
	// ClusterService is used by DeleteVPC to find the IKS leftovers it may delete; nil skips that cleanup.
	ClusterService *kubernetesserviceapiv1.KubernetesServiceApiV1
}

func checkValidVpcReqInfo(vpcReqInfo irs.VPCReqInfo) error {
	if vpcReqInfo.IId.NameId == "" {
		return errors.New("invalid VPCReqInfo NameId")
	}
	if vpcReqInfo.IPv4_CIDR == "" {
		return errors.New("invalid VPCReqInfo IPv4_CIDR")
	}
	if vpcReqInfo.SubnetInfoList != nil {
		for _, subnetInfo := range vpcReqInfo.SubnetInfoList {
			if subnetInfo.IPv4_CIDR == "" || subnetInfo.IId.NameId == "" {
				return errors.New("invalid subnetInfo")
			}
		}
	}
	return nil
}

func (vpcHandler *IbmVPCHandler) CreateVPC(vpcReqInfo irs.VPCReqInfo) (irs.VPCInfo, error) {
	hiscallInfo := GetCallLogScheme(vpcHandler.Region, call.VPCSUBNET, "VPC", "CreateVPC()")
	start := call.Start()
	err := checkValidVpcReqInfo(vpcReqInfo)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create VPC err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VPCInfo{}, createErr
	}

	if vpcHandler.Region.Zone == "" {
		createErr := errors.New(fmt.Sprintf("Failed to Create VPC err = Zone is not provided"))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VPCInfo{}, createErr
	}

	exist, err := existVpc(vpcReqInfo.IId, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create VPC err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VPCInfo{}, createErr
	}
	if exist {
		createErr := errors.New(fmt.Sprintf("Failed to Create VPC err = VPC is already exist"))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VPCInfo{}, createErr
	}

	if len(vpcReqInfo.SubnetInfoList) == 0 {
		createErr := errors.New("Failed to Create VPC err = Subnet info list is not provided")
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VPCInfo{}, createErr
	}

	// Create VPC
	createVPCOptions := &vpcv1.CreateVPCOptions{}
	createVPCOptions.SetAddressPrefixManagement("manual")
	createVPCOptions.SetName(vpcReqInfo.IId.NameId)
	vpc, _, err := vpcHandler.VpcService.CreateVPCWithContext(vpcHandler.Ctx, createVPCOptions)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Create VPC err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VPCInfo{}, createErr
	}
	newVpcIId := irs.IID{
		NameId:   *vpc.Name,
		SystemId: *vpc.ID,
	}

	// If the zone is not specified in the subnet, use the zone of the connection.
	for i, subnetInfo := range vpcReqInfo.SubnetInfoList {
		if subnetInfo.Zone == "" {
			vpcReqInfo.SubnetInfoList[i].Zone = vpcHandler.Region.Zone
		}
	}

	for _, si := range vpcReqInfo.SubnetInfoList {

		opt := &vpcv1.CreateVPCAddressPrefixOptions{}
		opt.SetVPCID(newVpcIId.SystemId)
		opt.SetCIDR(si.IPv4_CIDR)
		opt.SetName(fmt.Sprintf("%s", si.IId.NameId))
		opt.SetZone(&vpcv1.ZoneIdentity{Name: core.StringPtr(si.Zone)})

		_, _, err := vpcHandler.VpcService.
			CreateVPCAddressPrefixWithContext(vpcHandler.Ctx, opt)
		if err != nil {
			createErr := vpcHandler.rollbackCreatedVPC(newVpcIId, fmt.Errorf("failed to create the address prefix in zone %s: %w", si.Zone, err))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VPCInfo{}, createErr
		}
	}

	if vpcReqInfo.SubnetInfoList != nil && len(vpcReqInfo.SubnetInfoList) > 0 {
		for _, subnetInfo := range vpcReqInfo.SubnetInfoList {
			err = attachSubnet(*vpc, subnetInfo, vpcHandler.VpcService, vpcHandler.Ctx)
			if err != nil {
				_, delErr := vpcHandler.DeleteVPC(newVpcIId)
				if delErr != nil {
					err = errors.New(err.Error() + delErr.Error())
				}
				createErr := errors.New(fmt.Sprintf("Failed to Create VPC err = %s", err.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
				return irs.VPCInfo{}, createErr
			}

			// Attach Tag
			if subnetInfo.TagList != nil && len(subnetInfo.TagList) > 0 {
				for _, tag := range subnetInfo.TagList {
					subnet, err := getRawSubnet(subnetInfo.IId, vpcHandler.VpcService, vpcHandler.Ctx)
					if err != nil {
						createErr := vpcHandler.rollbackCreatedVPC(newVpcIId, fmt.Errorf("failed to get the created subnet: %w", err))
						cblogger.Error(createErr.Error())
						LoggingError(hiscallInfo, createErr)
						return irs.VPCInfo{}, createErr
					}

					if subnet.CRN == nil {
						createErr := vpcHandler.rollbackCreatedVPC(newVpcIId, errors.New("failed to get the CRN of the created subnet"))
						cblogger.Error(createErr.Error())
						LoggingError(hiscallInfo, createErr)
						return irs.VPCInfo{}, createErr
					}

					err = addTag(vpcHandler.TaggingService, tag, *subnet.CRN)
					if err != nil {
						createErr := errors.New(fmt.Sprintf("Failed to Attach Tag on Subnet err = %s", err.Error()))
						cblogger.Error(createErr.Error())
						LoggingError(hiscallInfo, createErr)
					}
				}
			}
		}
	}
	//// default SecurityGroup modify
	options := &vpcv1.GetSecurityGroupOptions{}
	options.SetID(*vpc.DefaultSecurityGroup.ID)
	sg, _, err := vpcHandler.VpcService.GetSecurityGroupWithContext(vpcHandler.Ctx, options)

	if err != nil {
		_, delErr := vpcHandler.DeleteVPC(newVpcIId)
		if delErr != nil {
			err = errors.New(err.Error() + delErr.Error())
		}
		createErr := errors.New(fmt.Sprintf("Failed to Create VPC err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VPCInfo{}, createErr
	}

	err = ModifyVPCDefaultRule(sg.Rules, irs.IID{NameId: *sg.Name, SystemId: *sg.ID}, vpcHandler.VpcService, vpcHandler.Ctx)

	if err != nil {
		_, delErr := vpcHandler.DeleteVPC(newVpcIId)
		if delErr != nil {
			err = errors.New(err.Error() + delErr.Error())
		}
		createErr := errors.New(fmt.Sprintf("Failed to Create VPC err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VPCInfo{}, createErr
	}

	// Attach Tag
	if vpcReqInfo.TagList != nil && len(vpcReqInfo.TagList) > 0 {
		if vpc.CRN == nil {
			createErr := errors.New(fmt.Sprintf("Failed to get created VPC's CRN"))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.VPCInfo{}, createErr
		}

		for _, tag := range vpcReqInfo.TagList {
			err = addTag(vpcHandler.TaggingService, tag, *vpc.CRN)
			if err != nil {
				createErr := errors.New(fmt.Sprintf("Failed to Attach Tag to VPC err = %s", err.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
			}
		}
	}

	vpcInfo, err := vpcHandler.setVPCInfo(*vpc, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		_, delErr := vpcHandler.DeleteVPC(newVpcIId)
		if delErr != nil {
			err = errors.New(err.Error() + delErr.Error())
		}
		createErr := errors.New(fmt.Sprintf("Failed to Create VPC err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.VPCInfo{}, createErr
	}

	LoggingInfo(hiscallInfo, start)

	return vpcInfo, nil
}
func (vpcHandler *IbmVPCHandler) ListVPC() ([]*irs.VPCInfo, error) {
	hiscallInfo := GetCallLogScheme(vpcHandler.Region, call.VPCSUBNET, "VPC", "ListVPC()")
	listVpcsOptions := &vpcv1.ListVpcsOptions{}
	var vpcInfos []*irs.VPCInfo
	start := call.Start()
	vpcs, _, err := listVPCsWithRetry(vpcHandler.Ctx, vpcHandler.VpcService, listVpcsOptions)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List VPC err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}
	// Next Check
	for {
		for _, vpc := range vpcs.Vpcs {
			vpcInfo, err := vpcHandler.setVPCInfo(vpc, vpcHandler.VpcService, vpcHandler.Ctx)
			if err != nil {
				// Keep the VPC with the fields of the list response, and report the failed lookup.
				cblogger.Error(err)
				vpcInfo.KeyValueList = append(vpcInfo.KeyValueList, irs.KeyValue{Key: vpcLookupErrorKey, Value: err.Error()})
			}
			vpcInfos = append(vpcInfos, &vpcInfo)
		}
		nextstr, _ := getVPCNextHref(vpcs.Next)
		if nextstr != "" {
			listVpcsOptions2 := &vpcv1.ListVpcsOptions{
				Start: core.StringPtr(nextstr),
			}
			vpcs, _, err = listVPCsWithRetry(vpcHandler.Ctx, vpcHandler.VpcService, listVpcsOptions2)
			if err != nil {
				getErr := errors.New(fmt.Sprintf("Failed to List VPC err = %s", err.Error()))
				cblogger.Error(getErr.Error())
				LoggingError(hiscallInfo, getErr)
				return nil, getErr
			}
		} else {
			break
		}
	}
	LoggingInfo(hiscallInfo, start)
	return vpcInfos, nil
}
func (vpcHandler *IbmVPCHandler) GetVPC(vpcIID irs.IID) (irs.VPCInfo, error) {
	hiscallInfo := GetCallLogScheme(vpcHandler.Region, call.VPCSUBNET, "VPC", "GetVPC()")
	start := call.Start()
	vpc, err := GetRawVPC(vpcIID, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VPC err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.VPCInfo{}, getErr
	}
	// No default SecurityGroup modification here (ModifyVPCDefaultRule is done once in CreateVPC):
	// a Get must not change the cloud. Doing it here deleted the default SG rules of any VPC that was
	// only read (e.g. a VPC registered into Spider), and concurrent GetVPC/ListVPC calls raced on
	// deleting the same rule (the loser failed with 404).
	vpcInfo, err := vpcHandler.setVPCInfo(vpc, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get VPC err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.VPCInfo{}, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return vpcInfo, nil
}

// rollbackCreatedVPC deletes the VPC that CreateVPC made before cause, and returns cause.
// When the delete fails too, the returned error also reports the VPC left behind.
func (vpcHandler *IbmVPCHandler) rollbackCreatedVPC(vpcIID irs.IID, cause error) error {
	if _, delErr := vpcHandler.DeleteVPC(vpcIID); delErr != nil {
		return fmt.Errorf("%w; failed to roll back the created VPC %s: %v", cause, vpcIID.SystemId, delErr)
	}
	return cause
}

func (vpcHandler *IbmVPCHandler) DeleteVPC(vpcIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(vpcHandler.Region, call.VPCSUBNET, vpcIID.NameId, "DeleteVPC()")
	start := call.Start()
	vpc, err := GetRawVPC(vpcIID, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		delErr := errors.New(fmt.Sprintf("Failed to Delete VPC err = %s", err.Error()))
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}

	// Remove all Subnet
	rawSubnets, err := getVPCRawSubnets(vpc, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		delErr := errors.New(fmt.Sprintf("Failed to Delete VPC err = %s", err.Error()))
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}
	// IKS may leave load balancers, endpoint gateways and security groups behind after a cluster is
	// deleted; they keep the subnets and the VPC from being deleted.
	subnetIDs := map[string]bool{}
	for _, subnet := range rawSubnets {
		if subnet.ID != nil {
			subnetIDs[*subnet.ID] = true
		}
	}
	if err := vpcHandler.cleanupIKSLeftovers(*vpc.ID, subnetIDs); err != nil {
		delErr := fmt.Errorf("failed to delete VPC: %w", err)
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}

	if rawSubnets != nil {
		for _, subnet := range rawSubnets {
			// Clean up public gateway before deleting subnet
			err := vpcHandler.cleanupSubnetPublicGateway(*subnet.ID)
			if err != nil {
				delErr := fmt.Errorf("failed to delete VPC: failed to cleanup public gateway for subnet %s: %w", *subnet.ID, err)
				cblogger.Error(delErr.Error())
				LoggingError(hiscallInfo, delErr)
				return false, delErr
			}

			options := &vpcv1.DeleteSubnetOptions{}
			options.SetID(*subnet.ID)
			_, err = vpcHandler.VpcService.DeleteSubnetWithContext(vpcHandler.Ctx, options)
			if err != nil {
				delErr := errors.New(fmt.Sprintf("Failed to Delete VPC err = %s", err.Error()))
				cblogger.Error(delErr.Error())
				LoggingError(hiscallInfo, delErr)
				return false, delErr
			}
		}
	}
	// Subnets are deleted asynchronously ('deleting'); wait until none of this VPC is listed,
	// because IBM refuses to delete a VPC that still has subnets.
	if err := waitVPCSubnetsDeleted(vpc, vpcHandler.VpcService, vpcHandler.Ctx); err != nil {
		delErr := fmt.Errorf("failed to delete VPC: %w", err)
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}

	// Delete all Prefix Addresses related to this VPC
	listPrefixOpt := &vpcv1.ListVPCAddressPrefixesOptions{}
	listPrefixOpt.SetVPCID(*vpc.ID)
	prefixes, _, err := vpcHandler.VpcService.ListVPCAddressPrefixesWithContext(vpcHandler.Ctx, listPrefixOpt)
	if err == nil && prefixes.AddressPrefixes != nil {
		for _, p := range prefixes.AddressPrefixes {
			delOpt := &vpcv1.DeleteVPCAddressPrefixOptions{}
			delOpt.SetVPCID(*vpc.ID)
			delOpt.SetID(*p.ID)
			_, err := vpcHandler.VpcService.DeleteVPCAddressPrefixWithContext(vpcHandler.Ctx, delOpt)
			if err != nil {
				cblogger.Warnf("Failed to delete prefix address %s: %v", *p.ID, err)
			} else {
				cblogger.Infof("Deleted prefix address %s (zone %s)", *p.ID, *p.Zone.Name)
			}
		}
	} else if err != nil {
		cblogger.Warnf("Failed to list prefix addresses for cleanup: %v", err)
	}

	// Clean up any detached public gateways left in this VPC before deleting it.
	if pgws, listErr := getAllPublicGateways(vpcHandler.VpcService, vpcHandler.Ctx); listErr == nil {
		for _, gw := range pgws {
			if gw.ID != nil && gw.VPC != nil && gw.VPC.ID != nil && *gw.VPC.ID == *vpc.ID {
				if cleanErr := vpcHandler.cleanupUnusedPublicGateway(*gw.ID, *vpc.ID); cleanErr != nil {
					cblogger.Warnf("Failed to delete public gateway %s for VPC %s: %v", *gw.ID, *vpc.ID, cleanErr)
				}
			}
		}
	} else {
		cblogger.Warnf("Failed to list public gateways for VPC %s cleanup: %v", *vpc.ID, listErr)
	}

	// Delete VPC
	deleteVpcOptions := &vpcv1.DeleteVPCOptions{}
	deleteVpcOptions.SetID(*vpc.ID)
	_, err = vpcHandler.VpcService.DeleteVPCWithContext(vpcHandler.Ctx, deleteVpcOptions)
	if err != nil {
		delErr := errors.New(fmt.Sprintf("Failed to Delete VPC err = %s", err.Error()))
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}
	// The VPC is deleted asynchronously ('deleting'); wait until it is gone (404).
	if err := waitUntilIbmResourceGone("VPC", *vpc.ID, ibmDeleteWaitTimeout, ibmWaitInterval,
		func() (string, *core.DetailedResponse, error) {
			rawVPC, res, err := vpcHandler.VpcService.GetVPCWithContext(vpcHandler.Ctx, &vpcv1.GetVPCOptions{ID: vpc.ID})
			if err != nil {
				return "", res, err
			}
			return core.StringNilMapper(rawVPC.Status), res, nil
		}); err != nil {
		delErr := fmt.Errorf("failed to delete VPC: %w", err)
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}
	LoggingInfo(hiscallInfo, start)

	deleteUnusedTags(vpcHandler.TaggingService)

	return true, nil
}

// waitVPCSubnetsDeleted waits until no subnet of the VPC is listed.
func waitVPCSubnetsDeleted(vpc vpcv1.VPC, vpcService *vpcv1.VpcV1, ctx context.Context) error {
	remaining := 0
	err := waitUntil(ibmDeleteWaitTimeout, ibmWaitInterval, func() (bool, error) {
		subnets, err := getVPCRawSubnets(vpc, vpcService, ctx)
		if err != nil {
			return false, err
		}
		remaining = len(subnets)
		return remaining == 0, nil
	})
	if err != nil {
		return fmt.Errorf("failed to wait for the subnets of the VPC to be deleted (%d remaining): %w", remaining, err)
	}
	return nil
}

// waitSubnetDeleted waits until the subnet is gone (404).
func waitSubnetDeleted(subnetID string, vpcService *vpcv1.VpcV1, ctx context.Context) error {
	return waitUntilIbmResourceGone("subnet", subnetID, ibmDeleteWaitTimeout, ibmWaitInterval,
		func() (string, *core.DetailedResponse, error) {
			subnet, res, err := vpcService.GetSubnetWithContext(ctx, &vpcv1.GetSubnetOptions{ID: core.StringPtr(subnetID)})
			if err != nil {
				return "", res, err
			}
			return core.StringNilMapper(subnet.Status), res, nil
		})
}

func (vpcHandler *IbmVPCHandler) AddSubnet(vpcIID irs.IID, subnetInfo irs.SubnetInfo) (irs.VPCInfo, error) {
	hiscallInfo := GetCallLogScheme(vpcHandler.Region, call.VPCSUBNET, subnetInfo.IId.NameId, "AddSubnet()")
	start := call.Start()

	if subnetInfo.Zone == "" {
		subnetInfo.Zone = vpcHandler.Region.Zone
	}

	vpc, err := GetRawVPC(vpcIID, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		addSubnetErr := errors.New(fmt.Sprintf("Failed to Add Subnet err = %s", err.Error()))
		cblogger.Error(addSubnetErr.Error())
		LoggingError(hiscallInfo, addSubnetErr)
		return irs.VPCInfo{}, addSubnetErr
	}

	if subnetInfo.Zone == "" {
		subnetInfo.Zone = vpcHandler.Region.Zone
	}

	// [NEW] Step 1: Create Prefix Address with the same CIDR and zone before subnet creation
	prefixOpt := &vpcv1.CreateVPCAddressPrefixOptions{}
	prefixOpt.SetVPCID(*vpc.ID)
	prefixOpt.SetCIDR(subnetInfo.IPv4_CIDR)
	prefixOpt.SetName(fmt.Sprintf("%s", subnetInfo.IId.NameId))
	prefixOpt.SetZone(&vpcv1.ZoneIdentity{Name: core.StringPtr(subnetInfo.Zone)})

	_, _, err = vpcHandler.VpcService.CreateVPCAddressPrefixWithContext(vpcHandler.Ctx, prefixOpt)
	if err != nil {
		addSubnetErr := fmt.Errorf("failed to create address prefix for zone %s: %w", subnetInfo.Zone, err)
		cblogger.Error(addSubnetErr.Error())
		LoggingError(hiscallInfo, addSubnetErr)
		return irs.VPCInfo{}, addSubnetErr
	}

	// Step 2: Create the subnet after prefix creation
	err = attachSubnet(vpc, subnetInfo, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		addSubnetErr := fmt.Errorf("failed to create subnet: %v", err)
		cblogger.Error(addSubnetErr.Error())
		LoggingError(hiscallInfo, addSubnetErr)
		return irs.VPCInfo{}, addSubnetErr
	}

	LoggingInfo(hiscallInfo, start)
	vpc, err = GetRawVPC(vpcIID, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		addSubnetErr := errors.New(fmt.Sprintf("Failed to Add Subnet err = %s", err.Error()))
		cblogger.Error(addSubnetErr.Error())
		LoggingError(hiscallInfo, addSubnetErr)
		return irs.VPCInfo{}, addSubnetErr
	}
	vpcInfo, err := vpcHandler.setVPCInfo(vpc, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		addSubnetErr := errors.New(fmt.Sprintf("Failed to Add Subnet err = %s", err.Error()))
		cblogger.Error(addSubnetErr.Error())
		LoggingError(hiscallInfo, addSubnetErr)
		return irs.VPCInfo{}, addSubnetErr
	}
	return vpcInfo, nil
}

func (vpcHandler *IbmVPCHandler) RemoveSubnet(vpcIID irs.IID, subnetIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(vpcHandler.Region, call.VPCSUBNET, subnetIID.NameId, "RemoveSubnet()")
	start := call.Start()

	vpc, err := GetRawVPC(vpcIID, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		delErr := fmt.Errorf("failed to get VPC: %v", err)
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}

	// Ensure VPCID is properly set
	if vpc.ID != nil {
		vpcIID.SystemId = *vpc.ID
	} else {
		cblogger.Warn("[DEBUG] VPC.ID is nil after GetRawVPC()")
	}

	rawSubnets, err := getVPCRawSubnets(vpc, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		delErr := fmt.Errorf("failed to get subnets: %v", err)
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}

	for _, subnet := range rawSubnets {
		if *subnet.Name == subnetIID.NameId || *subnet.ID == subnetIID.SystemId {

			// Step 1: Delete the subnet first
			err = vpcHandler.cleanupSubnetPublicGateway(*subnet.ID)
			if err != nil {
				delErr := fmt.Errorf("failed to delete subnet: failed to cleanup public gateway for subnet %s: %w", *subnet.ID, err)
				cblogger.Error(delErr.Error())
				LoggingError(hiscallInfo, delErr)
				return false, delErr
			}

			options := &vpcv1.DeleteSubnetOptions{}
			options.SetID(*subnet.ID)
			_, err = vpcHandler.VpcService.DeleteSubnetWithContext(vpcHandler.Ctx, options)
			if err != nil {
				delErr := fmt.Errorf("failed to delete subnet: %v", err)
				cblogger.Error(delErr.Error())
				LoggingError(hiscallInfo, delErr)
				return false, delErr
			}
			cblogger.Infof("[DEBUG] Requested deletion for subnet %s", *subnet.ID)

			// Step 2: Wait until the subnet is gone (404); only then can its address prefix be deleted
			if err := waitSubnetDeleted(*subnet.ID, vpcHandler.VpcService, vpcHandler.Ctx); err != nil {
				delErr := fmt.Errorf("failed to delete subnet: %w", err)
				cblogger.Error(delErr.Error())
				LoggingError(hiscallInfo, delErr)
				return false, delErr
			}
			cblogger.Infof("Subnet %s deletion confirmed", *subnet.ID)

			// Step 3: Delete corresponding Prefix Address after subnet deletion
			listOpt := &vpcv1.ListVPCAddressPrefixesOptions{}
			listOpt.SetVPCID(vpcIID.SystemId)
			prefixes, _, err := vpcHandler.VpcService.ListVPCAddressPrefixesWithContext(vpcHandler.Ctx, listOpt)
			if err == nil {
				for _, p := range prefixes.AddressPrefixes {
					if p.CIDR != nil && p.Zone != nil && *p.CIDR == *subnet.Ipv4CIDRBlock && *p.Zone.Name == *subnet.Zone.Name {
						cblogger.Infof("[DEBUG] Targeting Prefix delete: ID=%s CIDR=%s Zone=%s", *p.ID, *p.CIDR, *p.Zone.Name)

						delOpt := &vpcv1.DeleteVPCAddressPrefixOptions{}
						delOpt.SetVPCID(*vpc.ID)
						delOpt.SetID(*p.ID)

						resp, err := vpcHandler.VpcService.DeleteVPCAddressPrefixWithContext(vpcHandler.Ctx, delOpt)

						if resp != nil {
							cblogger.Infof("[DEBUG] DeleteVPCAddressPrefix Response: StatusCode=%d, RequestID=%s",
								resp.GetStatusCode(),
								resp.GetHeaders().Get("X-Request-Id"),
							)
						} else {
							cblogger.Warn("[DEBUG] DeleteVPCAddressPrefix Response is nil")
						}

						if err != nil {
							cblogger.Warnf("Failed to delete address prefix %s: %v", *p.ID, err)
						} else {
							cblogger.Infof("[DEBUG] Successfully requested deletion for prefix %s (zone %s)", *p.ID, *p.Zone.Name)
						}
					}
				}
			} else {
				cblogger.Warnf("[DEBUG] Failed to list address prefixes: %v", err)
			}

			LoggingInfo(hiscallInfo, start)
			return true, nil
		}
	}

	err = fmt.Errorf("subnet %s not found", subnetIID.NameId)
	delErr := fmt.Errorf("failed to remove subnet: %v", err)
	cblogger.Error(delErr.Error())
	LoggingError(hiscallInfo, delErr)
	return false, delErr
}

// listTagWithKnownCRN lists the tags of a VPC or subnet whose CRN is already in hand.
// ListTag() first looks the resource up again (getCRN) only to get its CRN, which costs one more
// IBM API call per VPC and per subnet; the VPC and subnet objects already carry their CRN, so the
// tags are searched by that CRN directly. Falls back to ListTag() when the CRN is missing.
func listTagWithKnownCRN(tagHandler *IbmTagHandler, resType irs.RSType, resIID irs.IID, crn *string) ([]irs.KeyValue, error) {
	if crn == nil || *crn == "" {
		return tagHandler.ListTag(resType, resIID)
	}
	return tagHandler.listTagByCRN(*crn, GetCallLogScheme(tagHandler.Region, call.TAG, resIID.NameId, "ListTag()"), call.Start())
}

// vpcLookupErrorKey is the KeyValueList key that ListVPC sets on a VPC whose details could not be read.
const vpcLookupErrorKey = "LookupError"

func (vpcHandler *IbmVPCHandler) setVPCInfo(vpc vpcv1.VPC, vpcService *vpcv1.VpcV1, ctx context.Context) (irs.VPCInfo, error) {
	vpcInfo := irs.VPCInfo{
		IId: irs.IID{
			NameId:   ibmStringValue(vpc.Name),
			SystemId: ibmStringValue(vpc.ID),
		},
	}

	vpcInfo.IPv4_CIDR = "IBM VPC does not support IPv4_CIDR"

	tagHandler := IbmTagHandler{
		Region:         vpcHandler.Region,
		CredentialInfo: vpcHandler.CredentialInfo,
		VpcService:     vpcHandler.VpcService,
		Ctx:            vpcHandler.Ctx,
		SearchService:  vpcHandler.SearchService,
	}

	tags, err := listTagWithKnownCRN(&tagHandler, irs.VPC, vpcInfo.IId, vpc.CRN)
	if err != nil {
		cblogger.Warn("Failed to get tags of the VPC (" + vpcInfo.IId.NameId + "). err = " + err.Error())
	}
	vpcInfo.TagList = tags

	vpcInfo.KeyValueList = irs.StructToKeyValueList(vpc)
	if err != nil {
		vpcInfo.KeyValueList = appendLookupError(vpcInfo.KeyValueList, vpcLookupErrorKey, "failed to get the tags: "+err.Error())
	}

	rawSubnets, err := getVPCRawSubnets(vpc, vpcService, ctx)
	if err != nil {
		// Return the VPC fields read so far with the error: ListVPC keeps the VPC, the others fail.
		return vpcInfo, fmt.Errorf("failed to list the subnets: %w", err)
	}
	if len(rawSubnets) > 0 {
		var newSubnetInfos []irs.SubnetInfo
		var subnetTagErrs []string
		for _, subnet := range rawSubnets {
			subnetInfo := irs.SubnetInfo{
				IId: irs.IID{
					NameId:   *subnet.Name,
					SystemId: *subnet.ID,
				},
				Zone:      *subnet.Zone.Name,
				IPv4_CIDR: *subnet.Ipv4CIDRBlock,
			}

			subnetInfo.KeyValueList = irs.StructToKeyValueList(subnet)

			tags, err := listTagWithKnownCRN(&tagHandler, irs.SUBNET, subnetInfo.IId, subnet.CRN)
			if err != nil {
				cblogger.Warn("failed to get tags of the subnet (" + subnetInfo.IId.NameId + ")")
				subnetTagErrs = append(subnetTagErrs, "failed to get the tags of the subnet "+subnetInfo.IId.NameId+": "+err.Error())
			}
			subnetInfo.TagList = tags

			newSubnetInfos = append(newSubnetInfos, subnetInfo)
		}
		vpcInfo.SubnetInfoList = newSubnetInfos

		var subnetKeyValueList []irs.KeyValue
		for _, subnetInfo := range newSubnetInfos {
			subnetKeyValueList = append(subnetKeyValueList, subnetInfo.KeyValueList...)
		}

		vpcInfo.KeyValueList = append(vpcInfo.KeyValueList, subnetKeyValueList...)
		for _, msg := range subnetTagErrs {
			vpcInfo.KeyValueList = appendLookupError(vpcInfo.KeyValueList, vpcLookupErrorKey, msg)
		}
	}

	return vpcInfo, nil
}

func attachSubnet(vpc vpcv1.VPC, subnetInfo irs.SubnetInfo, vpcService *vpcv1.VpcV1, ctx context.Context) error {
	if subnetInfo.IPv4_CIDR == "" || subnetInfo.IId.NameId == "" {
		return errors.New("invalid subnetInfo")
	}
	exist, err := existSubnet(subnetInfo.IId, vpc, vpcService, ctx)
	if err != nil {
		return err
	} else if exist {
		err = errors.New(fmt.Sprintf("already exist %s", subnetInfo.IId.NameId))
		return err
	}

	options := &vpcv1.CreateSubnetOptions{}
	options.SetSubnetPrototype(&vpcv1.SubnetPrototype{
		Ipv4CIDRBlock: core.StringPtr(subnetInfo.IPv4_CIDR),
		Name:          core.StringPtr(subnetInfo.IId.NameId),
		VPC: &vpcv1.VPCIdentity{
			ID: vpc.ID,
		},
		Zone: &vpcv1.ZoneIdentity{
			Name: &subnetInfo.Zone,
		},
	})
	_, _, err = vpcService.CreateSubnetWithContext(ctx, options)
	return err
}
func getVPCNextHref(next *vpcv1.PageLink) (string, error) {
	if next != nil {
		href := *next.Href
		u, err := url.Parse(href)
		if err != nil {
			return "", err
		}
		paramMap, _ := url.ParseQuery(u.RawQuery)
		if paramMap != nil {
			safe := paramMap["start"]
			if safe != nil && len(safe) > 0 {
				return safe[0], nil
			}
		}
	}
	return "", errors.New("NOT NEXT")
}
func getSubnetNextHref(next *vpcv1.PageLink) (string, error) {
	if next != nil {
		href := *next.Href
		u, err := url.Parse(href)
		if err != nil {
			return "", err
		}
		paramMap, _ := url.ParseQuery(u.RawQuery)
		if paramMap != nil {
			safe := paramMap["start"]
			if safe != nil && len(safe) > 0 {
				return safe[0], nil
			}
		}
	}
	return "", errors.New("NOT NEXT")
}

func existSubnet(subnetIID irs.IID, vpc vpcv1.VPC, vpcService *vpcv1.VpcV1, ctx context.Context) (bool, error) {
	options := &vpcv1.ListSubnetsOptions{}
	subnets, _, err := vpcService.ListSubnetsWithContext(ctx, options)
	if err != nil {
		return false, err
	}
	for {
		if *subnets.TotalCount > 0 {
			for _, subnet := range subnets.Subnets {
				if *subnet.VPC.ID == *vpc.ID {
					if subnetIID.NameId == *subnet.Name || *subnet.ID == subnetIID.SystemId {
						return true, nil
					}
				}
			}
		}
		nextstr, _ := getSubnetNextHref(subnets.Next)
		if nextstr != "" {
			options := &vpcv1.ListSubnetsOptions{
				Start: core.StringPtr(nextstr),
			}
			subnets, _, err = vpcService.ListSubnetsWithContext(ctx, options)
			if err != nil {
				return false, fmt.Errorf("failed Get SubnetList: %w", err)
			}
		} else {
			break
		}
	}
	return false, nil
}

func listVPCsWithRetry(ctx context.Context, service *vpcv1.VpcV1, options *vpcv1.ListVpcsOptions) (*vpcv1.VPCCollection, *core.DetailedResponse, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, IBM_VPC_LIST_TIMEOUT)
	defer cancel()
	retryInterval := IBM_VPC_LIST_RETRY_INTERVAL
	for attempt := 1; attempt <= IBM_VPC_LIST_MAX_ATTEMPTS; attempt++ {
		if err := lookupCtx.Err(); err != nil {
			return nil, nil, fmt.Errorf("IBM VPC list cancelled: %w", err)
		}
		vpcs, response, err := service.ListVpcsWithContext(lookupCtx, options)
		if err == nil {
			return vpcs, response, nil
		}
		if ctxErr := lookupCtx.Err(); ctxErr != nil {
			return nil, response, fmt.Errorf("IBM VPC list cancelled: %w", ctxErr)
		}
		var networkErr net.Error
		if attempt == IBM_VPC_LIST_MAX_ATTEMPTS || !errors.As(err, &networkErr) || (!networkErr.Timeout() && !networkErr.Temporary()) {
			return nil, response, fmt.Errorf("failed to list IBM VPCs: %w", err)
		}
		cblogger.Warnf("IBM VPC list attempt %d/%d failed with a transient network error; retrying", attempt, IBM_VPC_LIST_MAX_ATTEMPTS)
		timer := time.NewTimer(retryInterval)
		select {
		case <-lookupCtx.Done():
			timer.Stop()
			return nil, response, fmt.Errorf("IBM VPC list cancelled: %w", lookupCtx.Err())
		case <-timer.C:
		}
		retryInterval *= 2
	}
	return nil, nil, fmt.Errorf("IBM VPC list retry limit reached")
}

func existVpc(vpcIID irs.IID, vpcService *vpcv1.VpcV1, ctx context.Context) (bool, error) {
	if vpcIID.NameId == "" {
		return false, errors.New("inValid Name")
	} else {
		listVpcsOptions := &vpcv1.ListVpcsOptions{}
		vpcs, _, err := listVPCsWithRetry(ctx, vpcService, listVpcsOptions)
		if err != nil {
			return false, err
		}
		for {
			if vpcs.Vpcs != nil {
				for _, vpc := range vpcs.Vpcs {
					if *vpc.Name == vpcIID.NameId {
						return true, nil
					}
				}
			}
			nextstr, _ := getVPCNextHref(vpcs.Next)
			if nextstr != "" {
				listVpcsOptions2 := &vpcv1.ListVpcsOptions{
					Start: core.StringPtr(nextstr),
				}
				vpcs, _, err = listVPCsWithRetry(ctx, vpcService, listVpcsOptions2)
				if err != nil {
					return false, fmt.Errorf("failed Get VPCList: %w", err)
				}
			} else {
				break
			}
		}
		return false, nil
	}
}
func GetRawVPC(vpcIID irs.IID, vpcService *vpcv1.VpcV1, ctx context.Context) (vpcv1.VPC, error) {
	if vpcIID.SystemId == "" {
		listVpcsOptions := &vpcv1.ListVpcsOptions{}
		vpcs, _, err := listVPCsWithRetry(ctx, vpcService, listVpcsOptions)
		if err != nil {
			return vpcv1.VPC{}, err
		}
		for {
			if vpcs.Vpcs != nil {
				for _, vpc := range vpcs.Vpcs {
					if *vpc.Name == vpcIID.NameId {
						return vpc, nil
					}
				}
			}
			nextstr, _ := getVPCNextHref(vpcs.Next)
			if nextstr != "" {
				listVpcsOptions2 := &vpcv1.ListVpcsOptions{
					Start: core.StringPtr(nextstr),
				}
				vpcs, _, err = listVPCsWithRetry(ctx, vpcService, listVpcsOptions2)
				if err != nil {
					break
				}
			} else {
				break
			}
		}
		// NOT EXIST!
		if vpcIID.NameId != "" {
			err = errors.New(fmt.Sprintf("VPC not found %s", vpcIID.NameId))
		} else {
			err = errors.New("VPC not found")
		}
		return vpcv1.VPC{}, err
	} else {
		getVpcOptions := &vpcv1.GetVPCOptions{
			ID: &vpcIID.SystemId,
		}
		vpc, _, err := vpcService.GetVPCWithContext(ctx, getVpcOptions)
		if err != nil {
			return vpcv1.VPC{}, err
		}
		return *vpc, nil
	}
}

func getVPCRawSubnets(vpc vpcv1.VPC, vpcService *vpcv1.VpcV1, ctx context.Context) ([]vpcv1.Subnet, error) {
	options := &vpcv1.ListSubnetsOptions{}
	subnets, _, err := vpcService.ListSubnetsWithContext(ctx, options)
	if err != nil {
		return nil, err
	}
	var newSubnetInfos []vpcv1.Subnet
	for {
		if *subnets.TotalCount > 0 {
			for _, subnet := range subnets.Subnets {
				if *subnet.VPC.ID == *vpc.ID {
					newSubnetInfos = append(newSubnetInfos, subnet)
				}
			}
		}
		nextstr, _ := getSubnetNextHref(subnets.Next)
		if nextstr != "" {
			options := &vpcv1.ListSubnetsOptions{
				Start: core.StringPtr(nextstr),
			}
			subnets, _, err = vpcService.ListSubnetsWithContext(ctx, options)
			if err != nil {
				return nil, fmt.Errorf("failed to list subnets during pagination: %w", err)
			}
		} else {
			break
		}
	}
	return newSubnetInfos, nil
}

func getRawSubnet(subnetIID irs.IID, vpcService *vpcv1.VpcV1, ctx context.Context) (vpcv1.Subnet, error) {
	options := &vpcv1.ListSubnetsOptions{}
	subnets, _, err := vpcService.ListSubnetsWithContext(ctx, options)
	if err != nil {
		return vpcv1.Subnet{}, err
	}
	var subnetFoundByName bool
	var foundedSubnetByName vpcv1.Subnet
	for {
		if *subnets.TotalCount > 0 {
			for _, subnet := range subnets.Subnets {
				if subnetIID.SystemId != "" && *subnet.ID == subnetIID.SystemId {
					return subnet, nil
				}
				if subnetIID.NameId == *subnet.Name {
					if subnetFoundByName {
						return vpcv1.Subnet{}, errors.New("found multiple subnets")
					}
					subnetFoundByName = true
					foundedSubnetByName = subnet
				}
			}
		}
		nextstr, _ := getSubnetNextHref(subnets.Next)
		if nextstr != "" {
			options := &vpcv1.ListSubnetsOptions{
				Start: core.StringPtr(nextstr),
			}
			subnets, _, err = vpcService.ListSubnetsWithContext(ctx, options)
			if err != nil {
				return vpcv1.Subnet{}, fmt.Errorf("failed to list subnets during pagination: %w", err)
			}
		} else {
			break
		}
	}

	if subnetFoundByName {
		return foundedSubnetByName, nil
	}

	return vpcv1.Subnet{}, err
}

func getVPCRawSubnet(vpc vpcv1.VPC, subnetIID irs.IID, vpcService *vpcv1.VpcV1, ctx context.Context) (vpcv1.Subnet, error) {
	options := &vpcv1.ListSubnetsOptions{}
	subnets, _, err := vpcService.ListSubnetsWithContext(ctx, options)
	if err != nil {
		return vpcv1.Subnet{}, err
	}
	for {
		if *subnets.TotalCount > 0 {
			for _, subnet := range subnets.Subnets {
				if *subnet.VPC.ID == *vpc.ID {
					if subnetIID.NameId == *subnet.Name || *subnet.ID == subnetIID.SystemId {
						return subnet, nil
					}
				}
			}
		}
		nextstr, _ := getSubnetNextHref(subnets.Next)
		if nextstr != "" {
			options := &vpcv1.ListSubnetsOptions{
				Start: core.StringPtr(nextstr),
			}
			subnets, _, err = vpcService.ListSubnetsWithContext(ctx, options)
			if err != nil {
				break
			}
		} else {
			break
		}
	}
	return vpcv1.Subnet{}, err
}

func (vpcHandler *IbmVPCHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(vpcHandler.Region, call.VPCSUBNET, "VPC", "ListIID()")
	listVpcsOptions := &vpcv1.ListVpcsOptions{}

	var iidList []*irs.IID

	start := call.Start()
	vpcs, _, err := listVPCsWithRetry(vpcHandler.Ctx, vpcHandler.VpcService, listVpcsOptions)
	if err != nil {
		err = errors.New(fmt.Sprintf("Failed to List VPC err = %s", err.Error()))
		cblogger.Error(err.Error())
		LoggingError(hiscallInfo, err)
		return make([]*irs.IID, 0), err

	}
	// Next Check
	for {
		for _, vpc := range vpcs.Vpcs {
			var iid irs.IID

			if vpc.ID != nil {
				iid.SystemId = *vpc.ID
			}
			if vpc.Name != nil {
				iid.NameId = *vpc.Name
			}

			iidList = append(iidList, &iid)
		}
		nextstr, _ := getVPCNextHref(vpcs.Next)
		if nextstr != "" {
			listVpcsOptions2 := &vpcv1.ListVpcsOptions{
				Start: core.StringPtr(nextstr),
			}
			vpcs, _, err = listVPCsWithRetry(vpcHandler.Ctx, vpcHandler.VpcService, listVpcsOptions2)
			if err != nil {
				err = errors.New(fmt.Sprintf("Failed to List VPC err = %s", err.Error()))
				cblogger.Error(err.Error())
				LoggingError(hiscallInfo, err)
				return make([]*irs.IID, 0), err
			}
		} else {
			break
		}
	}

	LoggingInfo(hiscallInfo, start)

	return iidList, nil
}

// cleanupSubnetPublicGateway detaches public gateway from subnet and cleans up unused gateway
func (vpcHandler *IbmVPCHandler) cleanupSubnetPublicGateway(subnetId string) error {
	// Check if subnet has a public gateway attached
	getSubnetPublicGatewayOptions := vpcHandler.VpcService.NewGetSubnetPublicGatewayOptions(subnetId)
	publicGateway, response, err := vpcHandler.VpcService.GetSubnetPublicGatewayWithContext(vpcHandler.Ctx, getSubnetPublicGatewayOptions)

	// If no public gateway is attached, nothing to clean up
	if err != nil {
		if response != nil && response.StatusCode == 404 {
			cblogger.Infof("Subnet %s has no public gateway attached", subnetId)
			return nil
		}
		cblogger.Errorf("Failed to check subnet public gateway: %v", err)
		return err
	}

	cblogger.Infof("Detaching public gateway %s from subnet %s", *publicGateway.ID, subnetId)

	// Detach the public gateway from the subnet
	unsetSubnetPublicGatewayOptions := vpcHandler.VpcService.NewUnsetSubnetPublicGatewayOptions(subnetId)
	_, err = vpcHandler.VpcService.UnsetSubnetPublicGatewayWithContext(vpcHandler.Ctx, unsetSubnetPublicGatewayOptions)
	if err != nil {
		cblogger.Errorf("Failed to detach public gateway from subnet: %v", err)
		return fmt.Errorf("failed to detach public gateway from subnet: %w", err)
	}

	cblogger.Infof("Successfully detached public gateway %s from subnet %s", *publicGateway.ID, subnetId)

	// Check if the public gateway is used by other subnets
	// A failure here is returned: otherwise the detached gateway could be left behind silently.
	err = vpcHandler.cleanupUnusedPublicGateway(*publicGateway.ID, *publicGateway.VPC.ID)
	if err != nil {
		cblogger.Errorf("Failed to cleanup unused public gateway: %v", err)
		return fmt.Errorf("failed to cleanup unused public gateway %s: %w", *publicGateway.ID, err)
	}

	return nil
}

// cleanupUnusedPublicGateway deletes public gateway if it's not used by any subnets
func (vpcHandler *IbmVPCHandler) cleanupUnusedPublicGateway(publicGatewayId, vpcId string) error {
	// List all subnets in the VPC (all pages) to check if any still use this public gateway
	subnets, err := getVPCRawSubnets(vpcv1.VPC{ID: core.StringPtr(vpcId)}, vpcHandler.VpcService, vpcHandler.Ctx)
	if err != nil {
		return fmt.Errorf("failed to list subnets: %w", err)
	}

	// Check if any subnet in the same VPC is still using this public gateway
	for _, subnet := range subnets {
		if subnet.VPC != nil && subnet.VPC.ID != nil && *subnet.VPC.ID == vpcId {
			getSubnetPublicGatewayOptions := vpcHandler.VpcService.NewGetSubnetPublicGatewayOptions(*subnet.ID)
			subnetPublicGateway, response, err := vpcHandler.VpcService.GetSubnetPublicGatewayWithContext(vpcHandler.Ctx, getSubnetPublicGatewayOptions)
			if err == nil && subnetPublicGateway.ID != nil && *subnetPublicGateway.ID == publicGatewayId {
				cblogger.Infof("Public gateway %s is still used by subnet %s, not deleting", publicGatewayId, *subnet.ID)
				return nil
			} else if err != nil && (response == nil || response.StatusCode != 404) {
				cblogger.Warnf("Failed to check subnet %s public gateway: %v", *subnet.ID, err)
			}
		}
	}

	// If no subnet is using this public gateway, delete it
	cblogger.Infof("Public gateway %s is no longer used, deleting it", publicGatewayId)
	deletePublicGatewayOptions := vpcHandler.VpcService.NewDeletePublicGatewayOptions(publicGatewayId)
	_, err = vpcHandler.VpcService.DeletePublicGatewayWithContext(vpcHandler.Ctx, deletePublicGatewayOptions)
	if err != nil {
		return fmt.Errorf("failed to delete unused public gateway: %w", err)
	}
	// The public gateway is deleted asynchronously; wait until it is gone, because IBM refuses to
	// delete a VPC that still has a public gateway.
	err = waitUntilIbmResourceGone("public gateway", publicGatewayId, ibmDeleteWaitTimeout, ibmWaitInterval,
		func() (string, *core.DetailedResponse, error) {
			pgw, res, err := vpcHandler.VpcService.GetPublicGatewayWithContext(vpcHandler.Ctx, &vpcv1.GetPublicGatewayOptions{ID: core.StringPtr(publicGatewayId)})
			if err != nil {
				return "", res, err
			}
			return core.StringNilMapper(pgw.Status), res, nil
		})
	if err != nil {
		return err
	}

	cblogger.Infof("Successfully deleted unused public gateway %s", publicGatewayId)
	return nil
}

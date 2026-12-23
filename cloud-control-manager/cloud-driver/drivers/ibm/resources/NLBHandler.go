package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/globalsearchv2"
	"github.com/IBM/platform-services-go-sdk/globaltaggingv1"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type NLBType string
type NLBScope string
type NLBVMStatus string

const (
	NLBPublicType      NLBType     = "PUBLIC"
	NLBInternalType    NLBType     = "INTERNAL"
	NLBGlobalType      NLBScope    = "GLOBAL"
	NLBRegionType      NLBScope    = "REGION"
	NLBVMStatusFault   NLBVMStatus = "faulted"
	NLBVMStatusOK      NLBVMStatus = "ok"
	NLBVMStatusUnknown NLBVMStatus = "unknown"
)

type IbmNLBHandler struct {
	CredentialInfo idrv.CredentialInfo
	Region         idrv.RegionInfo
	VpcService     *vpcv1.VpcV1
	Ctx            context.Context
	TaggingService *globaltaggingv1.GlobalTaggingV1
	SearchService  *globalsearchv2.GlobalSearchV2
}

// ------ NLB Management
func (nlbHandler *IbmNLBHandler) CreateNLB(nlbReqInfo irs.NLBInfo) (irs.NLBInfo, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", nlbReqInfo.IId.NameId, "CreateNLB()")
	start := call.Start()
	rawNLB, err := nlbHandler.createNLB(nlbReqInfo)
	if err != nil {
		// Roll back what this call made, but never an NLB that existed before it:
		// cleanerNLB deletes by name, so it would delete that NLB and its security group.
		if !errors.Is(err, errNLBAlreadyExists) {
			_, _ = nlbHandler.cleanerNLB(nlbReqInfo.IId)
		}
		createErr := errors.New(fmt.Sprintf("Failed to Create NLB. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.NLBInfo{}, createErr
	}
	info, err := nlbHandler.setterNLB(rawNLB)
	if err != nil {
		_, _ = nlbHandler.cleanerNLB(nlbReqInfo.IId)
		createErr := errors.New(fmt.Sprintf("Failed to Create NLB. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.NLBInfo{}, createErr
	}

	// Attach Tag
	if nlbReqInfo.TagList != nil && len(nlbReqInfo.TagList) > 0 {
		if rawNLB.CRN == nil {
			createErr := errors.New(fmt.Sprintf("Failed to get created NLB's CRN"))
			cblogger.Error(createErr.Error())
			LoggingError(hiscallInfo, createErr)
			return irs.NLBInfo{}, createErr
		}

		for _, tag := range nlbReqInfo.TagList {
			err = addTag(nlbHandler.TaggingService, tag, *rawNLB.CRN)
			if err != nil {
				createErr := errors.New(fmt.Sprintf("Failed to Attach Tag to NLB err = %s", err.Error()))
				cblogger.Error(createErr.Error())
				LoggingError(hiscallInfo, createErr)
			}
		}
	}

	LoggingInfo(hiscallInfo, start)

	return *info, nil
}
func (nlbHandler *IbmNLBHandler) ListNLB() ([]*irs.NLBInfo, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", "NLB", "ListNLB()")
	start := call.Start()

	nlbList, err := nlbHandler.getRawNLBList()
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to List NLB. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return nil, getErr
	}

	// A load balancer whose details cannot be read (e.g. one being deleted or one another
	// service is still provisioning) must not fail the whole list: keep it with the fields
	// from the list response and report the failure in its KeyValueList (key nlbLookupErrorKey).
	infos := make([]*irs.NLBInfo, len(*nlbList))

	var wait sync.WaitGroup
	wait.Add(len(*nlbList))

	for i, nlb := range *nlbList {
		go func() {
			defer wait.Done()
			info, getErr := nlbHandler.setterNLB(nlb)
			if getErr != nil && isIbmNotFoundError(getErr) && nlbHandler.isNLBGone(ibmStringValue(nlb.ID)) {
				// The load balancer was deleted after the list (a re-read returns 404): leave it out.
				cblogger.Infof("ListNLB: NLB %s is gone, so it is left out: %v", ibmStringValue(nlb.Name), getErr)
				return
			}
			if getErr != nil {
				cblogger.Warn(fmt.Sprintf("ListNLB: failed to get details for NLB %s; using the list fields only: %v", ibmStringValue(nlb.Name), getErr))
				LoggingError(hiscallInfo, getErr)
				info = ibmNLBBaseInfo(nlb)
				info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: nlbLookupErrorKey, Value: getErr.Error()})
			}
			infos[i] = info
		}()
	}
	wait.Wait()
	LoggingInfo(hiscallInfo, start)

	nlbInfoList := make([]*irs.NLBInfo, 0, len(infos))
	for _, info := range infos {
		if info != nil {
			nlbInfoList = append(nlbInfoList, info)
		}
	}

	return nlbInfoList, nil
}
func (nlbHandler *IbmNLBHandler) GetNLB(nlbIID irs.IID) (irs.NLBInfo, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", nlbIID.NameId, "GetNLB()")
	start := call.Start()
	rawNLB, err := nlbHandler.getRawNLBByName(nlbIID.NameId)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get NLB. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.NLBInfo{}, getErr
	}
	info, err := nlbHandler.setterNLB(rawNLB)
	if err != nil {
		getErr := errors.New(fmt.Sprintf("Failed to Get NLB. err = %s", err.Error()))
		cblogger.Error(getErr.Error())
		LoggingError(hiscallInfo, getErr)
		return irs.NLBInfo{}, getErr
	}
	LoggingInfo(hiscallInfo, start)
	return *info, err
}
func (nlbHandler *IbmNLBHandler) DeleteNLB(nlbIID irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", nlbIID.NameId, "DeleteNLB()")
	start := call.Start()

	if nlbIID.NameId != "" {
		allNLBList, err := nlbHandler.getRawNLBList()
		if err != nil {
			return false, err
		}
		for _, rawNLB := range *allNLBList {
			if strings.EqualFold(nlbIID.NameId, *rawNLB.Name) {
				nlbIID.SystemId = *rawNLB.ID
				break
			}
		}
	}

	_, err := nlbHandler.cleanerNLB(nlbIID)
	if err != nil {
		delErr := errors.New(fmt.Sprintf("Failed to Delete NLB. err = %s", err.Error()))
		cblogger.Error(delErr.Error())
		LoggingError(hiscallInfo, delErr)
		return false, delErr
	}

	LoggingInfo(hiscallInfo, start)

	deleteUnusedTags(nlbHandler.TaggingService)

	return true, nil
}

// ------ Frontend Control
func (nlbHandler *IbmNLBHandler) ChangeListener(nlbIID irs.IID, listener irs.ListenerInfo) (irs.ListenerInfo, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", nlbIID.NameId, "ChangeListener()")
	start := call.Start()

	rawNLB, err := nlbHandler.getRawNLBByName(nlbIID.NameId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.ListenerInfo{}, changeErr
	}

	info, err := nlbHandler.setterNLB(rawNLB)
	if err != nil {
		createErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = %s", err.Error()))
		cblogger.Error(createErr.Error())
		LoggingError(hiscallInfo, createErr)
		return irs.ListenerInfo{}, createErr
	}

	nlbId := *rawNLB.ID
	if rawNLB.Listeners == nil || len(rawNLB.Listeners) < 1 {
		changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = listener does not exist within that NLB"))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.ListenerInfo{}, changeErr
	}
	ListenerOption := vpcv1.GetLoadBalancerListenerOptions{}
	ListenerOption.SetLoadBalancerID(*rawNLB.ID)
	ListenerOption.SetID(*rawNLB.Listeners[0].ID)
	rawListener, _, err := nlbHandler.VpcService.GetLoadBalancerListenerWithContext(nlbHandler.Ctx, &ListenerOption)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.ListenerInfo{}, changeErr
	}
	if listener.Protocol != "" && !strings.EqualFold(strings.ToUpper(listener.Protocol), strings.ToUpper(*rawListener.Protocol)) {
		changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = changing the protocol of the Listener is not supported."))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.ListenerInfo{}, changeErr
	}
	oldListenerPort := int(*rawListener.Port)
	listenerPort, err := strconv.Atoi(listener.Port)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.ListenerInfo{}, changeErr
	}
	if oldListenerPort != listenerPort {
		if listenerPort > 65535 || listenerPort < 1 {
			return irs.ListenerInfo{}, errors.New("ibm-NLB Listener provides an port of between 1 and 65535")
		}

		listenerPort64 := int64(listenerPort)

		updateMaps := make(map[string]interface{})
		updateMaps["port"] = core.Int64Ptr(listenerPort64)

		updateOption := vpcv1.UpdateLoadBalancerListenerOptions{}
		updateOption.SetID(*rawListener.ID)
		updateOption.SetLoadBalancerID(nlbId)
		updateOption.SetLoadBalancerListenerPatch(updateMaps)

		_, _, err = nlbHandler.VpcService.UpdateLoadBalancerListenerWithContext(nlbHandler.Ctx, &updateOption)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.ListenerInfo{}, changeErr
		}
	}

	securityHandler := IbmSecurityHandler{
		CredentialInfo: nlbHandler.CredentialInfo,
		Region:         nlbHandler.Region,
		VpcService:     nlbHandler.VpcService,
		Ctx:            nlbHandler.Ctx,
		TaggingService: nlbHandler.TaggingService,
		SearchService:  nlbHandler.SearchService,
	}

	_, err = securityHandler.RemoveRules(irs.IID{
		NameId: generateSGNameForNLB(nlbIID.NameId),
	}, &[]irs.SecurityRuleInfo{
		{
			Direction:  "inbound",
			IPProtocol: info.Listener.Protocol,
			FromPort:   info.Listener.Port,
			ToPort:     info.Listener.Port,
			CIDR:       "0.0.0.0/0",
		},
	})
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.ListenerInfo{}, changeErr
	}

	_, err = securityHandler.AddRules(irs.IID{
		NameId: generateSGNameForNLB(nlbIID.NameId),
	}, &[]irs.SecurityRuleInfo{
		{
			Direction:  "inbound",
			IPProtocol: listener.Protocol,
			FromPort:   listener.Port,
			ToPort:     listener.Port,
			CIDR:       "0.0.0.0/0",
		},
	})
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.ListenerInfo{}, changeErr
	}

	updatedRawNLB, err := nlbHandler.checkUpdatableNLB(nlbId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.ListenerInfo{}, changeErr
	}

	info, err = nlbHandler.setterNLB(updatedRawNLB)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.ListenerInfo{}, changeErr
	}

	LoggingInfo(hiscallInfo, start)
	return info.Listener, err
}

// ------ Backend Control
func (nlbHandler *IbmNLBHandler) ChangeVMGroupInfo(nlbIID irs.IID, vmGroup irs.VMGroupInfo) (irs.VMGroupInfo, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", nlbIID.NameId, "ChangeVMGroupInfo()")
	start := call.Start()
	rawNLB, err := nlbHandler.getRawNLBByName(nlbIID.NameId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}
	if rawNLB.Pools == nil || len(rawNLB.Pools) < 1 {
		changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = VMGroup does not exist within that NLB"))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}

	updatePoolId := *rawNLB.Pools[0].ID
	updateNLBId := *rawNLB.ID

	poolOption := vpcv1.GetLoadBalancerPoolOptions{}
	poolOption.SetLoadBalancerID(updateNLBId)
	poolOption.SetID(updatePoolId)

	rawPool, _, err := nlbHandler.VpcService.GetLoadBalancerPoolWithContext(nlbHandler.Ctx, &poolOption)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}

	vmGroupPort, err := nlbHandler.getPoolPort(updateNLBId, updatePoolId)

	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}

	if vmGroup.Protocol != "" && !strings.EqualFold(strings.ToUpper(vmGroup.Protocol), strings.ToUpper(*rawPool.Protocol)) {
		changeErr := errors.New(fmt.Sprintf("Failed to Change Listener. err = changing the protocol of the Listener is not supported."))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}

	// Update only when changed
	if !strings.EqualFold(vmGroup.Port, strconv.Itoa(vmGroupPort)) {
		memberPort, err := strconv.Atoi(vmGroup.Port)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.VMGroupInfo{}, changeErr
		}
		if memberPort > 65535 || memberPort < 1 {
			changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = ibm-NLB vmGroup Port provides an port of between 1 and 65535"))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.VMGroupInfo{}, changeErr
		}

		updateMaps := make(map[string]interface{})
		updateMaps["name"] = generatePoolName(vmGroup.Port)

		updatePoolOption := vpcv1.UpdateLoadBalancerPoolOptions{}
		updatePoolOption.SetID(updatePoolId)
		updatePoolOption.SetLoadBalancerID(updateNLBId)
		updatePoolOption.SetLoadBalancerPoolPatch(updateMaps)

		_, err = nlbHandler.checkUpdatableNLB(updateNLBId)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.VMGroupInfo{}, changeErr
		}

		_, _, err = nlbHandler.VpcService.UpdateLoadBalancerPoolWithContext(nlbHandler.Ctx, &updatePoolOption)

		_, err = nlbHandler.checkUpdatableNLB(updateNLBId)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.VMGroupInfo{}, changeErr
		}

		poolMemberListOptions := vpcv1.ListLoadBalancerPoolMembersOptions{}
		poolMemberListOptions.SetLoadBalancerID(updateNLBId)
		poolMemberListOptions.SetPoolID(updatePoolId)

		poolAllMembers, _, err := nlbHandler.VpcService.ListLoadBalancerPoolMembersWithContext(nlbHandler.Ctx, &poolMemberListOptions)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.VMGroupInfo{}, changeErr
		}
		vmIIDs, err := nlbHandler.getAllVMIIDsByMembers(poolAllMembers.Members)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.VMGroupInfo{}, changeErr
		}
		vmGroup.VMs = &vmIIDs

		memberArrayOption, err := nlbHandler.convertCBVMGroupToIbmPoolMember(vmGroup)
		updateMemberOption := vpcv1.ReplaceLoadBalancerPoolMembersOptions{}
		updateMemberOption.SetPoolID(updatePoolId)
		updateMemberOption.SetLoadBalancerID(updateNLBId)
		updateMemberOption.SetMembers(memberArrayOption)

		_, _, err = nlbHandler.VpcService.ReplaceLoadBalancerPoolMembersWithContext(nlbHandler.Ctx, &updateMemberOption)

		_, err = nlbHandler.checkUpdatableNLB(updateNLBId)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.VMGroupInfo{}, changeErr
		}
	}
	rawNLB, err = nlbHandler.getRawNLBByName(nlbIID.NameId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}
	info, err := nlbHandler.setterNLB(rawNLB)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change VMGroupInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}
	LoggingInfo(hiscallInfo, start)
	return info.VMGroup, nil
}

func (nlbHandler *IbmNLBHandler) AddVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (irs.VMGroupInfo, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", nlbIID.NameId, "AddVMs()")
	start := call.Start()
	rawNLB, err := nlbHandler.getRawNLBByName(nlbIID.NameId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Add VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}

	if rawNLB.Pools == nil || len(rawNLB.Pools) < 1 {
		changeErr := errors.New(fmt.Sprintf("Failed to Add VMs. err = vmGroup does not exist within that NLB"))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}

	updatePoolId := *rawNLB.Pools[0].ID
	updateNLBId := *rawNLB.ID

	// Current vmGroup
	vmGroup, err := nlbHandler.getVMGroup(rawNLB)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Add VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}

	currentVMIIDs := *vmGroup.VMs
	addedVm := *vmIIDs
	for _, addVMIId := range addedVm {
		for _, currentIId := range currentVMIIDs {
			if strings.EqualFold(addVMIId.NameId, currentIId.NameId) {
				changeErr := errors.New(fmt.Sprintf("Failed to Add VMs. err = can't add already exist vm"))
				cblogger.Error(changeErr.Error())
				LoggingError(hiscallInfo, changeErr)
				return irs.VMGroupInfo{}, changeErr
			}
		}
	}

	addedVm = append(currentVMIIDs, addedVm...)
	vmGroup.VMs = &addedVm

	memberArrayOption, err := nlbHandler.convertCBVMGroupToIbmPoolMember(vmGroup)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Add VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}

	updateMemberOption := vpcv1.ReplaceLoadBalancerPoolMembersOptions{}
	updateMemberOption.SetPoolID(updatePoolId)
	updateMemberOption.SetLoadBalancerID(updateNLBId)
	updateMemberOption.SetMembers(memberArrayOption)

	_, _, err = nlbHandler.VpcService.ReplaceLoadBalancerPoolMembersWithContext(nlbHandler.Ctx, &updateMemberOption)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Add VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}
	updatedNLB, err := nlbHandler.checkUpdatableNLB(updateNLBId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Add VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}
	info, err := nlbHandler.setterNLB(updatedNLB)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Add VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.VMGroupInfo{}, changeErr
	}
	LoggingInfo(hiscallInfo, start)
	return info.VMGroup, nil
}
func (nlbHandler *IbmNLBHandler) RemoveVMs(nlbIID irs.IID, vmIIDs *[]irs.IID) (bool, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", nlbIID.NameId, "RemoveVMs()")
	start := call.Start()
	rawNLB, err := nlbHandler.getRawNLBByName(nlbIID.NameId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Remove VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return false, changeErr
	}
	if rawNLB.Pools == nil || len(rawNLB.Pools) < 1 {
		changeErr := errors.New(fmt.Sprintf("Failed to Remove VMs. err = vmGroup does not exist within that NLB"))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return false, changeErr
	}

	updatePoolId := *rawNLB.Pools[0].ID
	updateNLBId := *rawNLB.ID

	// Current vmGroup
	vmGroup, err := nlbHandler.getVMGroup(rawNLB)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Remove VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return false, changeErr
	}

	currentVMIIDs := *vmGroup.VMs

	removedIIDs := *vmIIDs
	for _, removedVMIId := range removedIIDs {
		existCheck := false
		for _, currentIId := range currentVMIIDs {
			if strings.EqualFold(removedVMIId.NameId, currentIId.NameId) {
				existCheck = true
				break
			}
		}
		if !existCheck {
			changeErr := errors.New(fmt.Sprintf("Failed to Remove VMs. err = can't remove a vm that does not exist"))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return false, changeErr
		}

	}
	var updatevmIId []irs.IID
	for _, currentIId := range currentVMIIDs {
		removeCheck := false
		for _, removedVMIId := range removedIIDs {
			if strings.EqualFold(removedVMIId.NameId, currentIId.NameId) {
				removeCheck = true
				break
			}
		}
		if !removeCheck {
			updatevmIId = append(updatevmIId, currentIId)
		}
	}

	vmGroup.VMs = &updatevmIId

	updateMemberArrayOption, err := nlbHandler.convertCBVMGroupToIbmPoolMember(vmGroup)

	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Remove VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return false, changeErr
	}
	updateMemberOption := vpcv1.ReplaceLoadBalancerPoolMembersOptions{}
	updateMemberOption.SetPoolID(updatePoolId)
	updateMemberOption.SetLoadBalancerID(updateNLBId)
	updateMemberOption.SetMembers(updateMemberArrayOption)

	_, _, err = nlbHandler.VpcService.ReplaceLoadBalancerPoolMembersWithContext(nlbHandler.Ctx, &updateMemberOption)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Remove VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return false, changeErr
	}
	_, err = nlbHandler.checkUpdatableNLB(updateNLBId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Remove VMs. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return false, changeErr
	}
	LoggingInfo(hiscallInfo, start)
	return true, nil
}
func (nlbHandler *IbmNLBHandler) GetVMGroupHealthInfo(nlbIID irs.IID) (irs.HealthInfo, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", nlbIID.NameId, "GetVMGroupHealthInfo()")
	start := call.Start()

	rawNLB, err := nlbHandler.getRawNLBByName(nlbIID.NameId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Get VMGroupHealthInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthInfo{}, changeErr
	}
	if rawNLB.Pools == nil || len(rawNLB.Pools) < 1 {
		changeErr := errors.New(fmt.Sprintf("Failed to Get VMGroupHealthInfo. err = VMGroup does not exist within that NLB"))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthInfo{}, changeErr
	}

	updatePoolId := *rawNLB.Pools[0].ID
	updateNLBId := *rawNLB.ID

	poolOption := vpcv1.GetLoadBalancerPoolOptions{}
	poolOption.SetLoadBalancerID(updateNLBId)
	poolOption.SetID(updatePoolId)

	rawPool, _, err := nlbHandler.VpcService.GetLoadBalancerPoolWithContext(nlbHandler.Ctx, &poolOption)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Get VMGroupHealthInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthInfo{}, changeErr
	}
	if rawPool.Members == nil || len(rawPool.Members) < 1 {
		// not exist
		return irs.HealthInfo{}, nil
	}

	poolMemberListOptions := vpcv1.ListLoadBalancerPoolMembersOptions{}
	poolMemberListOptions.SetLoadBalancerID(updateNLBId)
	poolMemberListOptions.SetPoolID(updatePoolId)

	members, _, err := nlbHandler.VpcService.ListLoadBalancerPoolMembersWithContext(nlbHandler.Ctx, &poolMemberListOptions)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Get VMGroupHealthInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthInfo{}, changeErr
	}
	info, err := nlbHandler.getHealthInfoByMembers(members.Members)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Get VMGroupHealthInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthInfo{}, changeErr
	}
	LoggingInfo(hiscallInfo, start)
	return info, nil
}
func (nlbHandler *IbmNLBHandler) ChangeHealthCheckerInfo(nlbIID irs.IID, healthChecker irs.HealthCheckerInfo) (irs.HealthCheckerInfo, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", nlbIID.NameId, "ChangeHealthCheckerInfo()")
	start := call.Start()
	rawNLB, err := nlbHandler.getRawNLBByName(nlbIID.NameId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthCheckerInfo{}, changeErr
	}
	if rawNLB.Pools == nil || len(rawNLB.Pools) < 1 {
		changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = VMGroup does not exist within that NLB"))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthCheckerInfo{}, changeErr
	}
	updatePoolId := *rawNLB.Pools[0].ID
	updateNLBId := *rawNLB.ID

	poolOption := vpcv1.GetLoadBalancerPoolOptions{}
	poolOption.SetLoadBalancerID(updateNLBId)
	poolOption.SetID(updatePoolId)

	rawPool, _, err := nlbHandler.VpcService.GetLoadBalancerPoolWithContext(nlbHandler.Ctx, &poolOption)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthCheckerInfo{}, changeErr
	}

	currentHealthCheckerInfo, err := convertHealthMonitorToHealthCheckerInfo(rawPool.HealthMonitor)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthCheckerInfo{}, changeErr
	}
	if reflect.DeepEqual(healthChecker, currentHealthCheckerInfo) {
		rawNLB, err := nlbHandler.getRawNLBByName(nlbIID.NameId)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.HealthCheckerInfo{}, changeErr
		}
		info, err := nlbHandler.setterNLB(rawNLB)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.HealthCheckerInfo{}, changeErr
		}
		// not Update
		return info.HealthChecker, nil
	} else {
		poolHealthOption, err := convertCBHealthToIbmHealth(healthChecker)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.HealthCheckerInfo{}, changeErr
		}
		updateMaps := make(map[string]interface{})
		updateMaps["health_monitor"] = &poolHealthOption

		updatePoolOption := vpcv1.UpdateLoadBalancerPoolOptions{}
		updatePoolOption.SetID(updatePoolId)
		updatePoolOption.SetLoadBalancerID(updateNLBId)
		updatePoolOption.SetLoadBalancerPoolPatch(updateMaps)

		_, err = nlbHandler.checkUpdatableNLB(updateNLBId)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.HealthCheckerInfo{}, changeErr
		}
		_, _, err = nlbHandler.VpcService.UpdateLoadBalancerPoolWithContext(nlbHandler.Ctx, &updatePoolOption)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.HealthCheckerInfo{}, changeErr
		}
		_, err = nlbHandler.checkUpdatableNLB(updateNLBId)
		if err != nil {
			changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
			cblogger.Error(changeErr.Error())
			LoggingError(hiscallInfo, changeErr)
			return irs.HealthCheckerInfo{}, changeErr
		}
	}
	rawNLB, err = nlbHandler.getRawNLBByName(nlbIID.NameId)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthCheckerInfo{}, changeErr
	}
	info, err := nlbHandler.setterNLB(rawNLB)
	if err != nil {
		changeErr := errors.New(fmt.Sprintf("Failed to Change HealthCheckerInfo. err = %s", err.Error()))
		cblogger.Error(changeErr.Error())
		LoggingError(hiscallInfo, changeErr)
		return irs.HealthCheckerInfo{}, changeErr
	}
	LoggingInfo(hiscallInfo, start)
	return info.HealthChecker, nil
}

func checkVmGroupHealth(health string) bool {
	if health == "" {
		return false
	}
	if NLBVMStatus(health) == NLBVMStatusOK {
		return true
	}
	return false
}

// nlbLookupErrorKey is the KeyValueList key that ListNLB sets on an NLB whose details
// could not be read. Its value is the error message.
const nlbLookupErrorKey = "LookupError"

func ibmStringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ibmNLBBaseInfo builds the NLB fields that the load balancer list returns by itself.
func ibmNLBBaseInfo(nlb vpcv1.LoadBalancer) *irs.NLBInfo {
	nlbInfo := irs.NLBInfo{
		IId: irs.IID{
			NameId:   ibmStringValue(nlb.Name),
			SystemId: ibmStringValue(nlb.ID),
		},
		Scope:        string(NLBRegionType),
		Type:         string(NLBPublicType),
		KeyValueList: irs.StructToKeyValueList(nlb),
	}
	if nlb.IsPublic != nil && !*nlb.IsPublic {
		nlbInfo.Type = string(NLBInternalType)
	}
	if nlb.CreatedAt != nil {
		nlbInfo.CreatedTime = time.Time(*nlb.CreatedAt)
	}
	return &nlbInfo
}

func (nlbHandler *IbmNLBHandler) setterNLB(nlb vpcv1.LoadBalancer) (*irs.NLBInfo, error) {
	nlbInfo := irs.NLBInfo{
		IId: irs.IID{
			NameId:   *nlb.Name,
			SystemId: *nlb.ID,
		},
		Scope: string(NLBRegionType),
		Type:  string(NLBPublicType),
	}

	if !*nlb.IsPublic {
		nlbInfo.Type = string(NLBInternalType)
	}

	var apiCallFunctions []func(rawNlb vpcv1.LoadBalancer, irsNlb *irs.NLBInfo) error
	// define and register get VPC IID
	apiCallFunctions = append(apiCallFunctions, func(nlbInner vpcv1.LoadBalancer, nlbInfoInner *irs.NLBInfo) error {
		vpcIId, err := nlbHandler.getVPCIID(nlbInner)
		if err != nil {
			return fmt.Errorf("failed to get the VPC of NLB %s: %w", ibmStringValue(nlbInner.Name), err)
		}
		nlbInfoInner.VpcIID = vpcIId
		return nil
	})
	// define and register get VM Group
	apiCallFunctions = append(apiCallFunctions, func(nlbInner vpcv1.LoadBalancer, nlbInfoInner *irs.NLBInfo) error {
		vmGroup, err := nlbHandler.getVMGroup(nlb)
		if err != nil {
			return fmt.Errorf("failed to get the VM group (pool members) of NLB %s: %w", ibmStringValue(nlb.Name), err)
		}
		nlbInfo.VMGroup = vmGroup
		return nil
	})
	// define and register get Listener
	apiCallFunctions = append(apiCallFunctions, func(nlbInner vpcv1.LoadBalancer, nlbInfoInner *irs.NLBInfo) error {
		listenerInfo, err := nlbHandler.getListenerInfo(nlb)
		if err != nil {
			return fmt.Errorf("failed to get the listener of NLB %s: %w", ibmStringValue(nlb.Name), err)
		}
		nlbInfo.Listener = listenerInfo
		return nil
	})
	// define and register get HealthChecker
	apiCallFunctions = append(apiCallFunctions, func(nlbInner vpcv1.LoadBalancer, nlbInfoInner *irs.NLBInfo) error {
		healthCheckerInfo, err := nlbHandler.getHealthCheckerInfo(nlb)
		if err != nil {
			return fmt.Errorf("failed to get the health checker of NLB %s: %w", ibmStringValue(nlb.Name), err)
		}
		nlbInfo.HealthChecker = healthCheckerInfo
		return nil
	})

	// prepare api call
	var wait sync.WaitGroup
	wait.Add(len(apiCallFunctions))
	var errList []string
	var errMutex sync.Mutex

	// define api call done behaviour
	callAndWaitGroup := func(call func(rawNlb vpcv1.LoadBalancer, irsNlb *irs.NLBInfo) error) {
		defer wait.Done()
		if err := call(nlb, &nlbInfo); err != nil {
			errMutex.Lock()
			errList = append(errList, err.Error())
			errMutex.Unlock()
		}
	}

	// asynchronously call registered apis
	for _, apiCallFunction := range apiCallFunctions {
		go callAndWaitGroup(apiCallFunction)
	}

	// wait for all registered api call is done
	wait.Wait()

	// return all errors if occurs
	if len(errList) > 0 {
		return &irs.NLBInfo{}, errors.New(strings.Join(errList, "; "))
	}

	nlbInfo.CreatedTime = time.Time(*nlb.CreatedAt)

	tagHandler := IbmTagHandler{
		Region:         nlbHandler.Region,
		CredentialInfo: nlbHandler.CredentialInfo,
		VpcService:     nlbHandler.VpcService,
		Ctx:            nlbHandler.Ctx,
		SearchService:  nlbHandler.SearchService,
	}

	tags, err := listTagWithKnownCRN(&tagHandler, irs.NLB, irs.IID{SystemId: *nlb.ID}, nlb.CRN) // CRN is in hand: skips re-reading the resource
	if err != nil {
		cblogger.Warn("Failed to get tags of the NLB (" + *nlb.Name + "). err = " + err.Error())
	}

	nlbInfo.TagList = tags

	nlbInfo.KeyValueList = irs.StructToKeyValueList(nlb)
	if err != nil {
		nlbInfo.KeyValueList = appendLookupError(nlbInfo.KeyValueList, nlbLookupErrorKey, "failed to get the tags: "+err.Error())
	}

	return &nlbInfo, nil
}

func (nlbHandler *IbmNLBHandler) getRawNLBById(nlbID string) (vpcv1.LoadBalancer, error) {
	if nlbID == "" {
		return vpcv1.LoadBalancer{}, errors.New("id cannot be an empty value")
	}
	options := &vpcv1.GetLoadBalancerOptions{}
	options.SetID(nlbID)
	lb, _, err := nlbHandler.VpcService.GetLoadBalancer(options)
	if err != nil {
		return vpcv1.LoadBalancer{}, err
	}
	return *lb, nil
}
func (nlbHandler *IbmNLBHandler) getListenerInfo(nlb vpcv1.LoadBalancer) (irs.ListenerInfo, error) {
	listenerInfo := irs.ListenerInfo{}
	if len(nlb.PublicIps) > 0 && nlb.PublicIps[0].Address != nil {
		listenerInfo.IP = *nlb.PublicIps[0].Address
	}
	// IBM assigns a fully qualified domain name (hostname) to the load balancer,
	// which is used as the NLB's DNS name.
	if nlb.Hostname != nil {
		listenerInfo.DNSName = *nlb.Hostname
	}
	if len(nlb.Listeners) > 0 {
		listeners := nlb.Listeners
		listenerOptions := vpcv1.GetLoadBalancerListenerOptions{}
		listenerOptions.SetID(*listeners[0].ID)
		listenerOptions.SetLoadBalancerID(*nlb.ID)
		listener, _, err := nlbHandler.VpcService.GetLoadBalancerListenerWithContext(nlbHandler.Ctx, &listenerOptions)
		if err != nil {
			return irs.ListenerInfo{}, err
		}
		listenerInfo.CspID = *listener.ID
		listenerInfo.Protocol = strings.ToUpper(*listener.Protocol)
		listenerInfo.Port = strconv.Itoa(int(*listener.Port))
	}

	listenerInfo.KeyValueList = irs.StructToKeyValueList(listenerInfo)
	return listenerInfo, nil
}

// getVPCIID returns the VPC of the NLB's first subnet. A missing subnet or VPC leaves the IID
// empty without an error; any other lookup error is returned with its cause.
func (nlbHandler *IbmNLBHandler) getVPCIID(nlb vpcv1.LoadBalancer) (irs.IID, error) {
	if len(nlb.Subnets) < 1 || nlb.Subnets[0].ID == nil {
		return irs.IID{}, nil
	}
	subnetID := *nlb.Subnets[0].ID

	getSubnetOptions := vpcv1.GetSubnetOptions{}
	getSubnetOptions.SetID(subnetID)
	rawSubnet, res, err := nlbHandler.VpcService.GetSubnetWithContext(nlbHandler.Ctx, &getSubnetOptions)
	if err != nil {
		if isIbmHTTPNotFound(res) {
			return irs.IID{}, nil
		}
		return irs.IID{}, fmt.Errorf("failed to get the subnet %s: %w", subnetID, err)
	}
	if rawSubnet == nil || rawSubnet.VPC == nil {
		return irs.IID{}, nil
	}
	return irs.IID{
		NameId:   ibmStringValue(rawSubnet.VPC.Name),
		SystemId: ibmStringValue(rawSubnet.VPC.ID),
	}, nil
}

// isNLBGone reports whether the load balancer no longer exists (HTTP 404).
func (nlbHandler *IbmNLBHandler) isNLBGone(nlbID string) bool {
	_, res, err := nlbHandler.VpcService.GetLoadBalancerWithContext(nlbHandler.Ctx, &vpcv1.GetLoadBalancerOptions{ID: core.StringPtr(nlbID)})
	return err != nil && isIbmHTTPNotFound(res)
}

func (nlbHandler *IbmNLBHandler) getHealthCheckerInfo(nlb vpcv1.LoadBalancer) (irs.HealthCheckerInfo, error) {
	healthCheckerInfo := irs.HealthCheckerInfo{}
	if len(nlb.Pools) > 0 {
		backendPools := nlb.Pools
		getPoolOption := vpcv1.GetLoadBalancerPoolOptions{}
		getPoolOption.SetID(*backendPools[0].ID)
		getPoolOption.SetLoadBalancerID(*nlb.ID)
		cbOnlyOneBackendPool, _, err := nlbHandler.VpcService.GetLoadBalancerPoolWithContext(nlbHandler.Ctx, &getPoolOption)
		if err != nil {
			return irs.HealthCheckerInfo{}, err
		}
		healthCheckerInfo, err = convertHealthMonitorToHealthCheckerInfo(cbOnlyOneBackendPool.HealthMonitor)
		if err != nil {
			return irs.HealthCheckerInfo{}, err
		}
	} else {
		return healthCheckerInfo, errors.New("VMGroup does not exist within that NLB")
	}

	healthCheckerInfo.KeyValueList = irs.StructToKeyValueList(healthCheckerInfo)
	return healthCheckerInfo, nil
}

func convertHealthMonitorToHealthCheckerInfo(rawHealthMonitor vpcv1.LoadBalancerPoolHealthMonitorIntf) (irs.HealthCheckerInfo, error) {
	healthCheckerInfo := irs.HealthCheckerInfo{}
	if rawHealthMonitor != nil {
		var healthMonitor *vpcv1.LoadBalancerPoolHealthMonitor

		healthMonitorBytes, err := json.Marshal(rawHealthMonitor)
		if err != nil {
			return healthCheckerInfo, errors.New("failed to marshal health monitor")
		}

		err = json.Unmarshal(healthMonitorBytes, &healthMonitor)
		if err != nil {
			return healthCheckerInfo, errors.New("failed to unmarshal health monitor")
		}

		port := "-1"
		if healthMonitor.Port != nil {
			port = strconv.Itoa(int(*healthMonitor.Port))
		}
		healthCheckerInfo.Port = port
		healthCheckerInfo.Protocol = strings.ToUpper(*healthMonitor.Type)
		healthCheckerInfo.Interval = int(*healthMonitor.Delay)
		healthCheckerInfo.Threshold = int(*healthMonitor.MaxRetries)
		healthCheckerInfo.Timeout = int(*healthMonitor.Timeout)
		return healthCheckerInfo, nil
	}
	return healthCheckerInfo, errors.New("not exist HealthMonitor")
}

func getCreateListenerOptions(nlbReqInfo irs.NLBInfo, poolName *string) ([]vpcv1.LoadBalancerListenerPrototypeLoadBalancerContext, error) {
	if poolName == nil || *poolName == "" {
		return nil, errors.New("invalid PoolName")
	}
	listenerDefaultPoolName := *poolName
	listenerPort, err := strconv.Atoi(nlbReqInfo.Listener.Port)
	if err != nil {
		return nil, err
	}
	if listenerPort > 65535 || listenerPort < 1 {
		return nil, errors.New("ibm-NLB Listener provides an port of between 1 and 65535")
	}

	listenerPort64 := int64(listenerPort)

	listenerProtocol := ""
	switch strings.ToLower(nlbReqInfo.Listener.Protocol) {
	case "tcp", "udp":
		listenerProtocol = strings.ToLower(nlbReqInfo.Listener.Protocol)
	default:
		return nil, errors.New("ibm-NLB Listener provides only TCP and UDP protocols")
	}

	listener := vpcv1.LoadBalancerListenerPrototypeLoadBalancerContext{
		Port:     &listenerPort64,
		Protocol: &listenerProtocol,
		DefaultPool: &vpcv1.LoadBalancerPoolIdentityByName{
			Name: &listenerDefaultPoolName,
		},
	}

	var listenerArray = []vpcv1.LoadBalancerListenerPrototypeLoadBalancerContext{
		listener,
	}
	return listenerArray, nil
}

func (nlbHandler *IbmNLBHandler) getCreatePoolOptions(nlbReqInfo irs.NLBInfo) ([]vpcv1.LoadBalancerPoolPrototypeLoadBalancerContext, error) {
	var poolArray []vpcv1.LoadBalancerPoolPrototypeLoadBalancerContext

	memberArrayOption, err := nlbHandler.convertCBVMGroupToIbmPoolMember(nlbReqInfo.VMGroup)
	if err != nil {
		return nil, err
	}

	poolHealthOption, err := convertCBHealthToIbmHealth(nlbReqInfo.HealthChecker)
	if err != nil {
		return nil, err
	}

	poolAlgorithm := "round_robin"
	poolProtocol := ""
	switch strings.ToLower(nlbReqInfo.VMGroup.Protocol) {
	case "tcp", "udp":
		poolProtocol = strings.ToLower(nlbReqInfo.VMGroup.Protocol)
	default:
		return nil, errors.New("ibm-NLB VMGroup provides only TCP and UDP protocols")
	}

	poolName := generatePoolName(nlbReqInfo.VMGroup.Port)

	poolOption := vpcv1.LoadBalancerPoolPrototypeLoadBalancerContext{
		Algorithm:     core.StringPtr(poolAlgorithm),
		Protocol:      core.StringPtr(poolProtocol),
		Name:          core.StringPtr(poolName),
		HealthMonitor: &poolHealthOption,
		Members:       memberArrayOption,
	}
	poolArray = append(poolArray, poolOption)
	return poolArray, nil
}

func (nlbHandler *IbmNLBHandler) convertCBVMGroupToIbmPoolMember(vmGroup irs.VMGroupInfo) ([]vpcv1.LoadBalancerPoolMemberPrototype, error) {
	// IBM NLB can be created without VMs
	// If no VMs are provided, return empty pool members
	if vmGroup.VMs == nil || len(*vmGroup.VMs) == 0 {
		return []vpcv1.LoadBalancerPoolMemberPrototype{}, nil
	}

	vms := *vmGroup.VMs
	memberPort, err := strconv.Atoi(vmGroup.Port)
	if err != nil {
		return nil, err
	}
	if memberPort > 65535 || memberPort < 1 {
		return nil, errors.New("ibm-NLB vmGroup Port provides an port of between 1 and 65535")
	}
	memberArrayOption := make([]vpcv1.LoadBalancerPoolMemberPrototype, len(vms))
	memberPort64 := int64(memberPort)
	var allVMS *[]vpcv1.Instance
	for i, vmIID := range vms {
		vmSystemId := vmIID.SystemId
		if vmSystemId == "" {
			if allVMS == nil {
				allVMS, err = nlbHandler.getRawVMList()
				if err != nil {
					return nil, err
				}
			}
			for _, rawVM := range *allVMS {
				if strings.EqualFold(*rawVM.Name, vmIID.NameId) {
					vmSystemId = *rawVM.ID
				}
			}
			if vmSystemId == "" {
				return nil, errors.New(fmt.Sprintf("not found VM %s", vmIID.NameId))
			}
		}
		memberArrayOption[i] = vpcv1.LoadBalancerPoolMemberPrototype{
			Port: core.Int64Ptr(memberPort64),
			Target: &vpcv1.LoadBalancerPoolMemberTargetPrototype{
				ID: core.StringPtr(vmSystemId),
			},
		}
	}
	return memberArrayOption, nil
}

func convertCBHealthToIbmHealth(healthChecker irs.HealthCheckerInfo) (vpcv1.LoadBalancerPoolHealthMonitorPrototype, error) {
	HealthProtocol := ""
	switch strings.ToLower(healthChecker.Protocol) {
	case "tcp", "http":
		HealthProtocol = strings.ToLower(healthChecker.Protocol)
	default:
		return vpcv1.LoadBalancerPoolHealthMonitorPrototype{}, errors.New("ibm-NLB healthCheck provides only HTTP and TCP protocols")
	}

	HealthDelay := int64(healthChecker.Interval)
	if HealthDelay > 60 || HealthDelay < 2 {
		return vpcv1.LoadBalancerPoolHealthMonitorPrototype{}, errors.New("ibm-NLB healthCheck provides an interval of between 2 and 60 seconds")
	}
	HealthMaxRetries := int64(healthChecker.Threshold)
	if HealthMaxRetries > 10 || HealthMaxRetries < 1 {
		return vpcv1.LoadBalancerPoolHealthMonitorPrototype{}, errors.New("ibm-NLB healthCheck provides an Threshold of between 1 and 10")
	}
	HealthTimeOut := int64(healthChecker.Timeout)
	if HealthTimeOut > 59 || HealthTimeOut < 1 {
		return vpcv1.LoadBalancerPoolHealthMonitorPrototype{}, errors.New("ibm-NLB healthCheck provides an Timeout of between 1 and 59 seconds")
	}
	HealthPort, err := strconv.Atoi(healthChecker.Port)
	if err != nil {
		return vpcv1.LoadBalancerPoolHealthMonitorPrototype{}, err
	}
	if HealthPort > 65535 || HealthPort < 1 {
		return vpcv1.LoadBalancerPoolHealthMonitorPrototype{}, errors.New("ibm-NLB healthCheck provides an port of between 1 and 65535")
	}

	HealthPort64 := int64(HealthPort)
	opts := vpcv1.LoadBalancerPoolHealthMonitorPrototype{
		Type:       core.StringPtr(HealthProtocol),
		Delay:      core.Int64Ptr(HealthDelay),
		MaxRetries: core.Int64Ptr(HealthMaxRetries),
		Timeout:    core.Int64Ptr(HealthTimeOut),
		Port:       core.Int64Ptr(HealthPort64),
	}
	if HealthProtocol == "http" {
		opts.URLPath = core.StringPtr("/")
	}
	return opts, nil
}

func (nlbHandler *IbmNLBHandler) getMatchedResourceIds(vmIIDs *[]irs.IID, vpcIID irs.IID) ([]irs.IID, string, error) {
	// If VMs are provided, use the first VM's subnet for NLB placement
	// If no VMs are provided, use the first subnet of the VPC
	if vmIIDs == nil || len(*vmIIDs) == 0 {
		// No VMs provided - get first subnet from VPC
		if vpcIID.SystemId == "" {
			return []irs.IID{}, "", errors.New("VPC information is required to create NLB without VMs")
		}

		// Get VPC subnets
		vpc, err := GetRawVPC(vpcIID, nlbHandler.VpcService, nlbHandler.Ctx)
		if err != nil {
			return []irs.IID{}, "", errors.New(fmt.Sprintf("Failed to get VPC: %s", err.Error()))
		}
		subnets, err := getVPCRawSubnets(vpc, nlbHandler.VpcService, nlbHandler.Ctx)
		if err != nil {
			return []irs.IID{}, "", errors.New(fmt.Sprintf("Failed to get VPC subnets: %s", err.Error()))
		}

		// Find first subnet in the specified VPC
		if len(subnets) > 0 {
			return []irs.IID{}, *subnets[0].ID, nil
		}

		return []irs.IID{}, "", errors.New(fmt.Sprintf("No subnets found in VPC %s. Please create at least one subnet in the VPC before creating NLB", vpcIID.NameId))
	}

	// VMs are provided - validate and get subnet from first VM
	allVMS, err := nlbHandler.getRawVMList()
	if err != nil {
		return nil, "", err
	}

	// Get subnet ID from the first VM for NLB placement
	// This determines the zone where the NLB itself will be placed
	subnetId := ""
	vms := *vmIIDs
	for i, vmIID := range vms {
		errCheck := true
		for _, rawVM := range *allVMS {
			if strings.EqualFold(vmIID.NameId, *rawVM.Name) {
				// Use the first VM's subnet for NLB placement
				// Pool members can be in different subnets/zones
				if subnetId == "" {
					subnetId = *rawVM.PrimaryNetworkInterface.Subnet.ID
				}

				vms[i].SystemId = *rawVM.ID
				errCheck = false
				break
			}
		}
		if errCheck {
			return nil, "", errors.New(fmt.Sprintf("VM not found: %s", vmIID.NameId))
		}
	}
	return vms, subnetId, nil
}

// errNLBAlreadyExists is returned by createNLB when an NLB with the requested name already exists.
var errNLBAlreadyExists = errors.New("already exist NLB")

func (nlbHandler *IbmNLBHandler) createNLB(nlbReqInfo irs.NLBInfo) (vpcv1.LoadBalancer, error) {
	exist, err := nlbHandler.existNLBByName(nlbReqInfo.IId.NameId)
	if err != nil {
		return vpcv1.LoadBalancer{}, err
	}
	if exist {
		return vpcv1.LoadBalancer{}, fmt.Errorf("%w : %s", errNLBAlreadyExists, nlbReqInfo.IId.NameId)
	}

	vms, subnetId, err := nlbHandler.getMatchedResourceIds(nlbReqInfo.VMGroup.VMs, nlbReqInfo.VpcIID)
	if err != nil {
		return vpcv1.LoadBalancer{}, err
	}

	nlbReqInfo.VMGroup.VMs = &vms

	createNLBOptions := vpcv1.CreateLoadBalancerOptions{}
	createNLBOptions.SetIsPublic(true)
	createNLBOptions.SetName(nlbReqInfo.IId.NameId)
	LoadBalancerProfileName := "network-fixed"
	createNLBOptions.SetProfile(&vpcv1.LoadBalancerProfileIdentity{
		Name: &LoadBalancerProfileName,
	})

	var subnetArray = []vpcv1.SubnetIdentityIntf{
		&vpcv1.SubnetIdentity{
			ID: &subnetId,
		},
	}

	poolArray, err := nlbHandler.getCreatePoolOptions(nlbReqInfo)
	if err != nil {
		return vpcv1.LoadBalancer{}, err
	}
	poolName := poolArray[0].Name

	listenerArray, err := getCreateListenerOptions(nlbReqInfo, poolName)
	if err != nil {
		return vpcv1.LoadBalancer{}, err
	}

	createNLBOptions.SetSubnets(subnetArray)
	createNLBOptions.SetPools(poolArray)
	createNLBOptions.SetListeners(listenerArray)

	securityHandler := IbmSecurityHandler{
		CredentialInfo: nlbHandler.CredentialInfo,
		Region:         nlbHandler.Region,
		VpcService:     nlbHandler.VpcService,
		Ctx:            nlbHandler.Ctx,
		TaggingService: nlbHandler.TaggingService,
		SearchService:  nlbHandler.SearchService,
	}

	var sgTagList []irs.KeyValue

	if nlbReqInfo.IId.NameId != "" {
		sgTagList = append(sgTagList, irs.KeyValue{
			Key:   "nlb_name",
			Value: nlbReqInfo.IId.NameId,
		})
	}
	if nlbReqInfo.IId.SystemId != "" {
		sgTagList = append(sgTagList, irs.KeyValue{
			Key:   "nlb_id",
			Value: nlbReqInfo.IId.SystemId,
		})
	}

	sg, err := securityHandler.CreateSecurity(irs.SecurityReqInfo{
		IId: irs.IID{
			NameId: generateSGNameForNLB(nlbReqInfo.IId.NameId),
		},
		VpcIID: nlbReqInfo.VpcIID,
		SecurityRules: &[]irs.SecurityRuleInfo{
			{
				Direction:  "inbound",
				IPProtocol: nlbReqInfo.Listener.Protocol,
				FromPort:   nlbReqInfo.Listener.Port,
				ToPort:     nlbReqInfo.Listener.Port,
				CIDR:       "0.0.0.0/0",
			},
		},
		TagList: sgTagList,
	})
	if err != nil {
		return vpcv1.LoadBalancer{}, err
	}

	securityGroupIdentityModel := new(vpcv1.SecurityGroupIdentityByID)
	securityGroupIdentityModel.ID = core.StringPtr(sg.IId.SystemId)

	createNLBOptions.SetSecurityGroups([]vpcv1.SecurityGroupIdentityIntf{securityGroupIdentityModel})

	nlb, _, err := nlbHandler.VpcService.CreateLoadBalancerWithContext(nlbHandler.Ctx, &createNLBOptions)
	if err != nil {
		return vpcv1.LoadBalancer{}, err
	}
	// checkUpdatableNLB waits until the NLB reaches the "active" state and returns
	// the up-to-date load balancer. The object returned by CreateLoadBalancer is still
	// in "create_pending" state and has no public IPs assigned yet, so we must use the
	// refreshed one to populate the Listener's IP/DNSName.
	activeNLB, err := nlbHandler.checkUpdatableNLB(*nlb.ID)
	if err != nil {
		return vpcv1.LoadBalancer{}, err
	}
	return activeNLB, nil
}

func (nlbHandler *IbmNLBHandler) getVMGroup(nlb vpcv1.LoadBalancer) (irs.VMGroupInfo, error) {
	vmGroup := irs.VMGroupInfo{}
	if len(nlb.Pools) > 0 {
		backendPools := nlb.Pools
		getPoolOption := vpcv1.GetLoadBalancerPoolOptions{}
		getPoolOption.SetID(*backendPools[0].ID)
		getPoolOption.SetLoadBalancerID(*nlb.ID)
		cbOnlyOneBackendPool, _, err := nlbHandler.VpcService.GetLoadBalancerPoolWithContext(nlbHandler.Ctx, &getPoolOption)
		if err != nil {
			return irs.VMGroupInfo{}, err
		}
		vmGroup.CspID = *cbOnlyOneBackendPool.ID
		vmGroup.Protocol = strings.ToUpper(*cbOnlyOneBackendPool.Protocol)

		poolMemberListOptions := vpcv1.ListLoadBalancerPoolMembersOptions{}
		poolMemberListOptions.SetLoadBalancerID(*nlb.ID)
		poolMemberListOptions.SetPoolID(*cbOnlyOneBackendPool.ID)

		poolAllMembers, _, err := nlbHandler.VpcService.ListLoadBalancerPoolMembersWithContext(nlbHandler.Ctx, &poolMemberListOptions)
		if err != nil {
			return irs.VMGroupInfo{}, err
		}
		vmIIDs, err := nlbHandler.getAllVMIIDsByMembers(poolAllMembers.Members)
		if err != nil {
			return irs.VMGroupInfo{}, err
		}
		vmGroup.VMs = &vmIIDs
		portInt, err := nlbHandler.getPoolPort(*nlb.ID, *cbOnlyOneBackendPool.ID)
		if err != nil {
			return irs.VMGroupInfo{}, err
		}
		vmGroup.Port = strconv.Itoa(portInt)
	}

	vmGroup.KeyValueList = irs.StructToKeyValueList(vmGroup)
	return vmGroup, nil
}

func getMemberTarget(member vpcv1.LoadBalancerPoolMember) (vpcv1.LoadBalancerPoolMemberTarget, error) {
	target := member.Target

	targetJsonBytes, err := json.Marshal(target)
	if err != nil {
		return vpcv1.LoadBalancerPoolMemberTarget{}, err
	}
	var targetMember vpcv1.LoadBalancerPoolMemberTarget
	err = json.Unmarshal(targetJsonBytes, &targetMember)
	if err != nil {
		return vpcv1.LoadBalancerPoolMemberTarget{}, err
	}
	return targetMember, nil
}

func (nlbHandler *IbmNLBHandler) existNLBByName(nlbName string) (bool, error) {
	if nlbName == "" {
		return false, errors.New("name cannot be an empty value")
	}
	allNLBList, err := nlbHandler.getRawNLBList()
	if err != nil {
		return false, err
	}
	for _, rawNLB := range *allNLBList {
		if strings.EqualFold(nlbName, *rawNLB.Name) {
			return true, nil
		}
	}
	return false, nil
}

func (nlbHandler *IbmNLBHandler) getRawNLBByName(nlbName string) (vpcv1.LoadBalancer, error) {
	if nlbName == "" {
		return vpcv1.LoadBalancer{}, errors.New("name cannot be an empty value")
	}
	allNLBList, err := nlbHandler.getRawNLBList()
	if err != nil {
		return vpcv1.LoadBalancer{}, err
	}
	for _, rawNLB := range *allNLBList {
		if strings.EqualFold(nlbName, *rawNLB.Name) {
			return rawNLB, nil
		}
	}
	return vpcv1.LoadBalancer{}, errors.New(fmt.Sprintf("not found NLB : %s", nlbName))
}

func (nlbHandler *IbmNLBHandler) getRawVMList() (*[]vpcv1.Instance, error) {
	options := &vpcv1.ListInstancesOptions{}
	var list []vpcv1.Instance
	res, _, err := nlbHandler.VpcService.ListInstancesWithContext(nlbHandler.Ctx, options)
	if err != nil {
		return nil, err
	}

	for {
		if len(res.Instances) > 0 {
			list = append(list, res.Instances...)
		} else {
			break
		}
		nextStr := ""
		if res.Next != nil && res.Next.Href != nil {
			nextStr, _ = getNextHref(*res.Next.Href)
		}
		if nextStr != "" {
			options2 := &vpcv1.ListInstancesOptions{
				Start: core.StringPtr(nextStr),
			}
			res, _, err = nlbHandler.VpcService.ListInstancesWithContext(nlbHandler.Ctx, options2)
			if err != nil {
				return nil, err
			}
		} else {
			break
		}
	}
	return &list, nil
}

func (nlbHandler *IbmNLBHandler) checkUpdatableNLB(nlbId string) (vpcv1.LoadBalancer, error) {
	if nlbId == "" {
		return vpcv1.LoadBalancer{}, errors.New("")
	}
	updatableCheckNLBOptions := vpcv1.GetLoadBalancerOptions{}
	updatableCheckNLBOptions.SetID(nlbId)
	var updatableCheckNLB *vpcv1.LoadBalancer
	var err error

	// Wait up to 15 minutes (450 x 2s) for the "active" state. Provisioning a new IBM load balancer
	// takes several minutes (about 7 minutes was measured in us-south), and the previous limit of
	// 8 minutes was too close: on a timeout, CreateNLB deletes the NLB it was creating.
	// After an update (listener, VM group, ...) the NLB becomes active much sooner, so this limit only
	// matters for a new NLB.
	curRetryCnt := 0
	maxRetryCnt := 450
	for {
		updatableCheckNLB, _, err = nlbHandler.VpcService.GetLoadBalancerWithContext(nlbHandler.Ctx, &updatableCheckNLBOptions)
		if err == nil && *updatableCheckNLB.ProvisioningStatus == "active" {
			return *updatableCheckNLB, nil
		}
		time.Sleep(2 * time.Second)
		curRetryCnt++
		if curRetryCnt > maxRetryCnt {
			return vpcv1.LoadBalancer{}, errors.New(fmt.Sprintf("Failed to wait for the NLB to become active. err = exceeded maximum retry count %d (%d seconds)", maxRetryCnt, maxRetryCnt*2))
		}
	}
}

func (nlbHandler *IbmNLBHandler) getRawNLBList() (*[]vpcv1.LoadBalancer, error) {
	options := &vpcv1.ListLoadBalancersOptions{}
	var list []vpcv1.LoadBalancer
	res, _, err := nlbHandler.VpcService.ListLoadBalancersWithContext(nlbHandler.Ctx, options)
	if err != nil {
		return nil, err
	}

	for {
		if len(res.LoadBalancers) > 0 {
			list = append(list, res.LoadBalancers...)
		} else {
			break
		}
		nextStr := ""
		if res.Next != nil && res.Next.Href != nil {
			nextStr, _ = getNextHref(*res.Next.Href)
		}
		if nextStr != "" {
			listNLBOptions2 := &vpcv1.ListLoadBalancersOptions{
				Start: core.StringPtr(nextStr),
			}
			res, _, err = nlbHandler.VpcService.ListLoadBalancersWithContext(nlbHandler.Ctx, listNLBOptions2)
			if err != nil {
				return nil, err
			}
		} else {
			break
		}
	}
	return &list, nil
}

func (nlbHandler *IbmNLBHandler) cleanerNLB(nlbIID irs.IID) (bool, error) {
	securityHandler := IbmSecurityHandler{
		CredentialInfo: nlbHandler.CredentialInfo,
		Region:         nlbHandler.Region,
		VpcService:     nlbHandler.VpcService,
		Ctx:            nlbHandler.Ctx,
		TaggingService: nlbHandler.TaggingService,
		SearchService:  nlbHandler.SearchService,
	}

	sgName := generateSGNameForNLB(nlbIID.NameId)

	rawNLB, err := nlbHandler.getRawNLBByName(nlbIID.NameId)
	if err != nil {
		if !isIbmNotFoundError(err) {
			return false, err
		}
		// The NLB is already gone, e.g. an earlier delete that timed out has finished since.
		// Its security group may still be left, so clean it up before reporting "not found".
		// One attempt is enough: nothing is attached to it any more.
		if sgErr := deleteNLBSecurityGroup(securityHandler, sgName, 1); sgErr != nil {
			return false, fmt.Errorf("NLB %s is already deleted, but its security group could not be deleted: %w", nlbIID.NameId, sgErr)
		}
		return false, errors.New("not found nlb")
	}

	// A load balancer in delete_pending refuses another delete (409 load_balancer_delete_conflict),
	// so only wait for the earlier delete to finish.
	nlbId := *rawNLB.ID
	if rawNLB.ProvisioningStatus == nil || *rawNLB.ProvisioningStatus != vpcv1.LoadBalancerProvisioningStatusDeletePendingConst {
		nlbDeleteOption := vpcv1.DeleteLoadBalancerOptions{}
		nlbDeleteOption.SetID(nlbId)
		_, err = nlbHandler.VpcService.DeleteLoadBalancerWithContext(nlbHandler.Ctx, &nlbDeleteOption)
		if err != nil {
			return false, err
		}
	}
	_, err = nlbHandler.waitDeletedNLB(nlbId)
	if err != nil {
		return false, err
	}

	// Wait a bit more for IBM Cloud to fully release the security group from NLB
	time.Sleep(5 * time.Second)

	// Delete the security group created for this NLB. IBM may still report it as associated
	// with the deleted load balancer for a while, so retry up to 200 * 3s = 10 minutes.
	if err = deleteNLBSecurityGroup(securityHandler, sgName, 200); err != nil {
		delErr := fmt.Errorf("failed to delete security group %s for NLB %s: %w", sgName, nlbIID.NameId, err)
		cblogger.Error(delErr.Error())
		return false, delErr
	}

	return true, nil
}

// deleteNLBSecurityGroup deletes the security group made for an NLB. A missing security group
// counts as deleted. It retries, up to maxTries times, only while IBM still reports the security
// group as associated with a resource; any other error ends it right away.
func deleteNLBSecurityGroup(securityHandler IbmSecurityHandler, sgName string, maxTries int) error {
	const retryInterval = 3 * time.Second
	for i := 1; ; i++ {
		_, err := securityHandler.DeleteSecurity(irs.IID{NameId: sgName})
		if err == nil {
			cblogger.Infof("Successfully deleted security group %s", sgName)
			return nil
		}
		if isIbmNotFoundError(err) {
			cblogger.Infof("Security group %s is already deleted", sgName)
			return nil
		}
		// e.g. 409 conflict_field: "This security group is still associated to one or more
		// network interfaces and load balancers. ..."
		if !strings.Contains(strings.ToLower(err.Error()), "still associated") || i >= maxTries {
			return err
		}
		if i%10 == 0 {
			cblogger.Infof("Retrying security group deletion (%d/%d) for %s", i, maxTries, sgName)
		}
		time.Sleep(retryInterval)
	}
}

// isIbmNotFoundError reports whether err says that an IBM VPC resource does not exist, e.g.
// "not found SecurityGroup ...", "Security group not found" or
// "The load balancer with ID '...' cannot be found."
func isIbmNotFoundError(err error) bool {
	msg := strings.ToLower(strings.ReplaceAll(err.Error(), " ", ""))
	return strings.Contains(msg, "notfound") || strings.Contains(msg, "cannotbefound")
}

// waitDeletedNLB waits until the load balancer is gone (404). It reads only this load balancer,
// and gives up at once if IBM reports it as failed.
func (nlbHandler *IbmNLBHandler) waitDeletedNLB(nlbId string) (bool, error) {
	const maxRetryCnt = 120
	const retryInterval = 5 * time.Second // 120 * 5s = 10 minutes
	for curRetryCnt := 1; ; curRetryCnt++ {
		rawNLB, res, err := nlbHandler.VpcService.GetLoadBalancerWithContext(nlbHandler.Ctx, &vpcv1.GetLoadBalancerOptions{
			ID: core.StringPtr(nlbId),
		})
		if err != nil {
			if res != nil && res.StatusCode == http.StatusNotFound {
				return true, nil
			}
			return false, err
		}
		if rawNLB.ProvisioningStatus != nil && *rawNLB.ProvisioningStatus == vpcv1.LoadBalancerProvisioningStatusFailedConst {
			return false, fmt.Errorf("failed to delete NLB %s: its provisioning status is '%s'", nlbId, *rawNLB.ProvisioningStatus)
		}
		if curRetryCnt >= maxRetryCnt {
			return false, fmt.Errorf("failed to delete NLB %s: it still exists after %d checks (%v), last provisioning status '%s'",
				nlbId, maxRetryCnt, maxRetryCnt*retryInterval, core.StringNilMapper(rawNLB.ProvisioningStatus))
		}
		time.Sleep(retryInterval)
	}
}

func (nlbHandler *IbmNLBHandler) getHealthInfoByMembers(members []vpcv1.LoadBalancerPoolMember) (irs.HealthInfo, error) {
	var allVMS *[]vpcv1.Instance
	healthyVMs := make([]irs.IID, 0)
	unHealthyVMs := make([]irs.IID, 0)
	vmIIDs := make([]irs.IID, len(members))
	for i, member := range members {
		memberTarget, err := getMemberTarget(member)
		if err != nil {
			return irs.HealthInfo{}, err
		}
		// targetMember.ID = instanceID
		if memberTarget.ID != nil {
			instanceOptions := &vpcv1.GetInstanceOptions{}
			instanceOptions.SetID(*memberTarget.ID)
			rawVM, _, err := nlbHandler.VpcService.GetInstance(instanceOptions)
			if err != nil {
				// The member VM can be gone while still registered in the pool (e.g. just deleted):
				// keep its ID instead of failing the whole NLB query.
				cblogger.Infof("Failed to get the member VM [%s] of the NLB, so its ID is used : %v", *memberTarget.ID, err)
				vmIIDs[i] = irs.IID{NameId: *memberTarget.ID, SystemId: *memberTarget.ID}
			} else {
				vmIIDs[i] = irs.IID{
					NameId:   *rawVM.Name,
					SystemId: *rawVM.ID,
				}
			}
		} else if memberTarget.Address != nil {
			if allVMS == nil {
				allVMS, err = nlbHandler.getRawVMList()
				if err != nil {
					return irs.HealthInfo{}, err
				}
			}
			for _, rawVM := range *allVMS {
				if strings.EqualFold(*rawVM.PrimaryNetworkInterface.PrimaryIP.Address, *memberTarget.Address) {
					vmIIDs[i] = irs.IID{
						NameId:   *rawVM.Name,
						SystemId: *rawVM.ID,
					}
				}
			}
		}
		if member.Health != nil && checkVmGroupHealth(*member.Health) {
			healthyVMs = append(healthyVMs, vmIIDs[i])
		} else {
			unHealthyVMs = append(unHealthyVMs, vmIIDs[i])
		}
	}
	return irs.HealthInfo{
		AllVMs:       &vmIIDs,
		HealthyVMs:   &healthyVMs,
		UnHealthyVMs: &unHealthyVMs,
	}, nil
}

func (nlbHandler *IbmNLBHandler) getPoolPort(nlbId string, poolId string) (int, error) {
	poolOption := vpcv1.GetLoadBalancerPoolOptions{}
	poolOption.SetLoadBalancerID(nlbId)
	poolOption.SetID(poolId)

	rawPool, _, err := nlbHandler.VpcService.GetLoadBalancerPoolWithContext(nlbHandler.Ctx, &poolOption)
	if err != nil {
		return 0, err
	}
	vmGroupPort, err := getPoolPortByPoolName(*rawPool.Name)
	if err != nil {
		poolMemberListOptions := vpcv1.ListLoadBalancerPoolMembersOptions{}
		poolMemberListOptions.SetLoadBalancerID(nlbId)
		poolMemberListOptions.SetPoolID(poolId)
		poolAllMembers, _, err := nlbHandler.VpcService.ListLoadBalancerPoolMembersWithContext(nlbHandler.Ctx, &poolMemberListOptions)
		if err != nil {
			return 0, err
		}
		if len(poolAllMembers.Members) > 0 {
			vmGroupPort = int(*poolAllMembers.Members[0].Port)
		} else {
			return 0, err
		}
	}
	return vmGroupPort, nil
}

func (nlbHandler *IbmNLBHandler) getAllVMIIDsByMembers(members []vpcv1.LoadBalancerPoolMember) ([]irs.IID, error) {
	var allVMS *[]vpcv1.Instance
	vmIIDs := make([]irs.IID, len(members))
	for i, member := range members {
		memberTarget, err := getMemberTarget(member)
		if err != nil {
			return nil, err
		}
		// targetMember.ID = instanceID
		if memberTarget.ID != nil {
			instanceOptions := &vpcv1.GetInstanceOptions{}
			instanceOptions.SetID(*memberTarget.ID)
			rawVM, _, err := nlbHandler.VpcService.GetInstance(instanceOptions)
			if err != nil {
				// The member VM can be gone while still registered in the pool (e.g. just deleted):
				// keep its ID instead of failing the whole NLB query.
				cblogger.Infof("Failed to get the member VM [%s] of the NLB, so its ID is used : %v", *memberTarget.ID, err)
				vmIIDs[i] = irs.IID{NameId: *memberTarget.ID, SystemId: *memberTarget.ID}
			} else {
				vmIIDs[i] = irs.IID{
					NameId:   *rawVM.Name,
					SystemId: *rawVM.ID,
				}
			}
		} else if memberTarget.Address != nil {
			if allVMS == nil {
				allVMS, err = nlbHandler.getRawVMList()
				if err != nil {
					return nil, err
				}
			}
			for _, rawVM := range *allVMS {
				if strings.EqualFold(*rawVM.PrimaryNetworkInterface.PrimaryIP.Address, *memberTarget.Address) {
					vmIIDs[i] = irs.IID{
						NameId:   *rawVM.Name,
						SystemId: *rawVM.ID,
					}
				}
			}
		}
	}
	return vmIIDs, nil
}

func getPoolPortByPoolName(poolName string) (int, error) {
	splits := strings.Split(poolName, "-")
	if len(splits) != 3 {
		return 0, errors.New("unable to get port information for vmGroup")
	}
	return strconv.Atoi(splits[1])
}

func generatePoolName(port string) string {
	prefix := fmt.Sprintf("backend-%s", port)
	return generateRandName(prefix)
}

// generateSGNameForNLB generates a security group name for NLB
// IBM Cloud requires SG names to be:
// - Maximum 63 characters
// - Lowercase only
// - Only hyphens allowed as special characters
func generateSGNameForNLB(nlbName string) string {
	prefix := "sg-"
	maxLength := 63

	// Calculate available length for NLB name
	availableLength := maxLength - len(prefix)

	// If nlbName fits within the limit, use it as is
	if len(nlbName) <= availableLength {
		return prefix + nlbName
	}

	// If nlbName is too long, truncate it
	// Keep the first part of the name for readability
	truncatedName := nlbName[:availableLength]
	return prefix + truncatedName
}

func getNextHref(str string) (string, error) {
	href := str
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
	return "", errors.New("NOT NEXT")
}

func (nlbHandler *IbmNLBHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(nlbHandler.Region, "NETWORKLOADBALANCE", "NLB", "ListIID()")
	start := call.Start()

	var iidList []*irs.IID

	nlbList, err := nlbHandler.getRawNLBList()
	if err != nil {
		err = errors.New(fmt.Sprintf("Failed to List NLB. err = %s", err.Error()))
		cblogger.Error(err.Error())
		LoggingError(hiscallInfo, err)
		return make([]*irs.IID, 0), err
	}

	for _, nlb := range *nlbList {
		var iid irs.IID

		if nlb.ID != nil {
			iid.SystemId = *nlb.ID
		}
		if nlb.Name != nil {
			iid.NameId = *nlb.Name
		}

		iidList = append(iidList, &iid)
	}

	LoggingInfo(hiscallInfo, start)

	return iidList, nil
}

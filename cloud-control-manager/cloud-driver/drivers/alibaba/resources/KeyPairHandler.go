// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by devunet@mz.co.kr, 2019.09.

package resources

import (
	"errors"
	"os"

	"github.com/aliyun/alibaba-cloud-sdk-go/sdk/requests"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AlibabaKeyPairHandler struct {
	Region idrv.RegionInfo
	Client *ecs.Client
}

func (keyPairHandler *AlibabaKeyPairHandler) ListKey() ([]*irs.KeyPairInfo, error) {
	cblogger.Debug("Start ListKey()")
	var keyPairList []*irs.KeyPairInfo
	cblogger.Debug(keyPairHandler)

	request := ecs.CreateDescribeKeyPairsRequest()
	request.Scheme = "https"
	request.PageNumber = requests.NewInteger(1)
	request.PageSize = requests.NewInteger(50) // up to 50 key pairs

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: "ListKey()",
		CloudOSAPI:   "DescribeKeyPairs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	var totalCount = 0
	curPage := 1
	for {
		//  Returns a list of key pairs
		result, err := keyPairHandler.Client.DescribeKeyPairs(request)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Errorf("Unable to get key pairs, %v", err)
			return keyPairList, err
		}
		callogger.Info(call.String(callLogInfo))
		cblogger.Debug(result)

		for _, pair := range result.KeyPairs.KeyPair {
			keyPairInfo, errKeyPair := ExtractKeyPairDescribeInfo(&pair)

			if errKeyPair != nil {
				cblogger.Error(errKeyPair.Error())
			} else {
				keyPairList = append(keyPairList, &keyPairInfo)
			}
		}

		totalCount = len(keyPairList)
		cblogger.Infof("Total number of key pairs across CSP: [%d] - Current page: [%d] - Accumulated result count: [%d]", result.TotalCount, curPage, totalCount)
		if totalCount >= result.TotalCount {
			break
		}
		curPage++
		request.PageNumber = requests.NewInteger(curPage)
	}
	cblogger.Debug(keyPairList)
	return keyPairList, nil
}

func (keyPairHandler *AlibabaKeyPairHandler) CreateKey(keyPairReqInfo irs.KeyPairReqInfo) (irs.KeyPairInfo, error) {
	cblogger.Info("Start CreateKey() : ", keyPairReqInfo)

	request := ecs.CreateCreateKeyPairRequest()
	request.Scheme = "https"

	request.KeyPairName = keyPairReqInfo.IId.NameId

	if keyPairReqInfo.TagList != nil && len(keyPairReqInfo.TagList) > 0 {
		keyPairTags := []ecs.CreateKeyPairTag{}
		for _, keyPairTag := range keyPairReqInfo.TagList {
			tag0 := ecs.CreateKeyPairTag{
				Key:   keyPairTag.Key,
				Value: keyPairTag.Value,
			}
			keyPairTags = append(keyPairTags, tag0)

		}
		request.Tag = &keyPairTags
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: keyPairReqInfo.IId.NameId,
		CloudOSAPI:   "CreateKeyPair()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	// Creates a new  key pair with the given name
	result, err := keyPairHandler.Client.CreateKeyPair(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Errorf("Unable to create key pair: %s, %v.", keyPairReqInfo.IId.NameId, err)
		return irs.KeyPairInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("Created key pair %q %s\n%s\n", result.KeyPairName, result.KeyPairFingerPrint, result.PrivateKeyBody)
	cblogger.Debug(result)


	// GetKey is used instead of setting keyPairInfo directly
	keyPairInfo, err := keyPairHandler.GetKey(irs.IID{NameId: keyPairReqInfo.IId.NameId, SystemId: result.KeyPairName})
	keyPairInfo.PrivateKey = result.PrivateKeyBody // need to set PrivateKey here, because GetKey() does not return PrivateKey

	return keyPairInfo, nil
}

// keyPairName is used instead of keyPairID to avoid confusion
func (keyPairHandler *AlibabaKeyPairHandler) GetKey(keyIID irs.IID) (irs.KeyPairInfo, error) {
	cblogger.Infof("GetKey(keyPairName) : [%s]", keyIID.SystemId)


	request := ecs.CreateDescribeKeyPairsRequest()
	request.Scheme = "https"
	request.KeyPairName = keyIID.SystemId

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: keyIID.NameId,
		CloudOSAPI:   "DescribeKeyPairs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	result, err := keyPairHandler.Client.DescribeKeyPairs(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		// if aerr, ok := err.(errors.Error); ok {
		cblogger.Errorf("Unable to get key pair: %s, %v.", keyIID.SystemId, err)
		return irs.KeyPairInfo{}, nil
	}
	callogger.Debug(call.String(callLogInfo))

	cblogger.Debug("result : ", result)
	if result.TotalCount < 1 {
		return irs.KeyPairInfo{}, errors.New("Notfound: '" + keyIID.SystemId + "' KeyPair Not found")
	}

	keyPairInfo, errKeyPair := ExtractKeyPairDescribeInfo(&result.KeyPairs.KeyPair[0])
	if errKeyPair != nil {
		cblogger.Error(errKeyPair.Error())
		return irs.KeyPairInfo{}, errKeyPair
	}

	return keyPairInfo, nil
}

// Extract the KeyPair info
func ExtractKeyPairDescribeInfo(keyPair *ecs.KeyPair) (irs.KeyPairInfo, error) {

	keyPairInfo := irs.KeyPairInfo{
		IId:         irs.IID{NameId: keyPair.KeyPairName, SystemId: keyPair.KeyPairName},
		Fingerprint: keyPair.KeyPairFingerPrint,
	}

	tagList := []irs.KeyValue{}
	for _, aliTag := range keyPair.Tags.Tag {
		kTag := irs.KeyValue{}
		kTag.Key = aliTag.TagKey
		kTag.Value = aliTag.TagValue

		tagList = append(tagList, kTag)
	}
	keyPairInfo.TagList = tagList

	keyPairInfo.KeyValueList = irs.StructToKeyValueList(keyPair)

	return keyPairInfo, nil
}

func (keyPairHandler *AlibabaKeyPairHandler) DeleteKey(keyIID irs.IID) (bool, error) {
	cblogger.Infof("DeleteKey(KeyPairName) : [%s]", keyIID.SystemId)
	// Delete the key pair by name

	// Look it up first because deleting a non-existent key also succeeds
	_, errKey := keyPairHandler.GetKey(keyIID)
	if errKey != nil {
		cblogger.Errorf("[%s] KeyPair Delete fail", keyIID.SystemId)
		cblogger.Error(errKey)
		return false, errKey
	}

	request := ecs.CreateDeleteKeyPairsRequest()
	request.Scheme = "https"
	request.KeyPairNames = "[" + "\"" + keyIID.SystemId + "\"]"

	cblogger.Debug(request)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: keyIID.NameId,
		CloudOSAPI:   "DeleteKeyPairs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()
	result, err := keyPairHandler.Client.DeleteKeyPairs(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Errorf("Unable to delete key pair: %s, %v.", keyIID.SystemId, err)
		return false, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Debug(result)
	cblogger.Infof("Successfully deleted %q Alibaba Cloud key pair\n", keyIID.SystemId)

	return true, nil
}

func (keyPairHandler *AlibabaKeyPairHandler) CheckKeyPairFolder(keyPairPath string) error {
	// Create the folder if it does not exist
	_, errChkDir := os.Stat(keyPairPath)
	if os.IsNotExist(errChkDir) {
		cblogger.Errorf("[%s] The path does not exist, so we are creating it.", keyPairPath)

		errDir := os.MkdirAll(keyPairPath, 0700)
		if errDir != nil {
			cblogger.Errorf("[%s] Path creation failed.", keyPairPath)
			cblogger.Error(errDir)
			return errDir
		}
	}
	return nil
}

func (keyPairHandler *AlibabaKeyPairHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID
	cblogger.Debug(keyPairHandler)

	request := ecs.CreateDescribeKeyPairsRequest()
	request.Scheme = "https"
	request.PageNumber = requests.NewInteger(1)
	request.PageSize = requests.NewInteger(50) // up to 50 key pairs

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.ALIBABA,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: "ListKey()",
		CloudOSAPI:   "DescribeKeyPairs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	callLogStart := call.Start()

	var totalCount = 0
	curPage := 1
	for {
		//  Returns a list of key pairs
		result, err := keyPairHandler.Client.DescribeKeyPairs(request)
		callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

		if err != nil {
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Errorf("Unable to get key pairs, %v", err)
			return iidList, err
		}
		callogger.Info(call.String(callLogInfo))
		cblogger.Debug(result)

		for _, pair := range result.KeyPairs.KeyPair {
			iid := irs.IID{SystemId: pair.KeyPairName}
			iidList = append(iidList, &iid)
		}

		totalCount = len(iidList)
		cblogger.Infof("Total number of key pairs across CSP: [%d] - Current page: [%d] - Accumulated result count: [%d]", result.TotalCount, curPage, totalCount)
		if totalCount >= result.TotalCount {
			break
		}
		curPage++
		request.PageNumber = requests.NewInteger(curPage)
	}

	return iidList, nil
}

package resources

import (
	"errors"
	"fmt"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	_ "github.com/davecgh/go-spew/spew"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	cvm "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cvm/v20170312"
)

type TencentKeyPairHandler struct {
	Region idrv.RegionInfo
	Client *cvm.Client
}

func (keyPairHandler *TencentKeyPairHandler) ListKey() ([]*irs.KeyPairInfo, error) {
	var keyPairList []*irs.KeyPairInfo
	cblogger.Debug("Start ListKey()")

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: "ListKey()",
		CloudOSAPI:   "DescribeKeyPairs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	var keyPairSet []*cvm.KeyPair
	var offset int64 = 0
	limit := int64(100)

	callLogStart := call.Start()
	for {
		request := cvm.NewDescribeKeyPairsRequest()
		request.Offset = &offset
		request.Limit = &limit

		response, err := keyPairHandler.Client.DescribeKeyPairs(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
			callLogInfo.ErrorMSG = err.Error()
			callogger.Error(call.String(callLogInfo))

			cblogger.Error(err)
			return nil, err
		}
		cblogger.Debug(response.ToJsonString())

		keyPairSet = append(keyPairSet, response.Response.KeyPairSet...)
		if response.Response.TotalCount == nil || int64(len(keyPairSet)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	callogger.Info(call.String(callLogInfo))

	for _, pair := range keyPairSet {
		keyPairInfo, errKeyPair := ExtractKeyPairDescribeInfo(pair)
		if errKeyPair != nil {
			cblogger.Error(errKeyPair.Error())
			//return nil, errKeyPair
		} else {
			keyPairList = append(keyPairList, &keyPairInfo)
		}
	}

	return keyPairList, nil
}

// Extract the KeyPair info
func ExtractKeyPairDescribeInfo(keyPair *cvm.KeyPair) (irs.KeyPairInfo, error) {
	cblogger.Debug(keyPair)
	keyPairInfo := irs.KeyPairInfo{
		IId: irs.IID{NameId: *keyPair.KeyName, SystemId: *keyPair.KeyId},
		//PublicKey: *keyPair.PublicKey,
	}
	if keyPair.PrivateKey != nil {
		keyPairInfo.PrivateKey = *keyPair.PrivateKey
	}

	cblogger.Debug(" keyPair.Tags", keyPair.Tags)
	if keyPair.Tags != nil {
		var tagList []irs.KeyValue
		for _, tag := range keyPair.Tags {
			tagList = append(tagList, irs.KeyValue{
				Key:   *tag.Key,
				Value: *tag.Value,
			})
		}
		keyPairInfo.TagList = tagList
	}

	keyPairInfo.KeyValueList = irs.StructToKeyValueList(keyPair)

	// keyPairInfo.KeyValueList = keyValueList

	return keyPairInfo, nil
}

// KeyPair names support only letters, digits and underscores ("_")
func (keyPairHandler *TencentKeyPairHandler) CreateKey(keyPairReqInfo irs.KeyPairReqInfo) (irs.KeyPairInfo, error) {
	cblogger.Info(keyPairReqInfo)

	//=================================================
	// Prevent duplicate names (required by cb-spider)
	//=================================================
	isExist, errExist := keyPairHandler.isExist(keyPairReqInfo.IId.NameId)
	if errExist != nil {
		cblogger.Error(errExist)
		return irs.KeyPairInfo{}, errExist
	}
	if isExist {
		return irs.KeyPairInfo{}, errors.New("A keyPair with the name " + keyPairReqInfo.IId.NameId + " already exists.")
	}


	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: keyPairReqInfo.IId.NameId,
		CloudOSAPI:   "CreateKeyPair()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := cvm.NewCreateKeyPairRequest()
	request.KeyName = common.StringPtr(keyPairReqInfo.IId.NameId)
	request.ProjectId = common.Int64Ptr(0)

	var tags []*cvm.Tag
	for _, inputTag := range keyPairReqInfo.TagList {
		tags = append(tags, &cvm.Tag{
			Key:   common.StringPtr(inputTag.Key),
			Value: common.StringPtr(inputTag.Value),
		})
	}

	if len(tags) > 0 {
		request.TagSpecification = []*cvm.TagSpecification{
			{
				ResourceType: common.StringPtr(string(irs.KEY)),
				Tags:         tags,
			},
		}
	}

	callLogStart := call.Start()
	response, err := keyPairHandler.Client.CreateKeyPair(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		return irs.KeyPairInfo{}, err
	}
	cblogger.Debug(response.ToJsonString())
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("Created key pair", *response.Response.KeyPair)
	keyPairInfo, errKeyPair := ExtractKeyPairDescribeInfo(response.Response.KeyPair)
	if errKeyPair != nil {
		cblogger.Error(errKeyPair.Error())
		return irs.KeyPairInfo{}, errKeyPair
	}

	// //

	return keyPairInfo, nil
}

// cb-spider policy: block duplicate creation by name
func (keyPairHandler *TencentKeyPairHandler) isExist(chkName string) (bool, error) {
	cblogger.Debugf("chkName : %s", chkName)

	request := cvm.NewDescribeKeyPairsRequest()
	request.Filters = []*cvm.Filter{
		&cvm.Filter{
			Name:   common.StringPtr("key-name"),
			Values: common.StringPtrs([]string{chkName}),
		},
	}

	response, err := keyPairHandler.Client.DescribeKeyPairs(request)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	if *response.Response.TotalCount < 1 {
		return false, nil
	}

	cblogger.Infof("SSH Key - KeyId:[%s] / KeyName:[%s]", *response.Response.KeyPairSet[0].KeyId, *response.Response.KeyPairSet[0].KeyName)
	return true, nil
}

func (keyPairHandler *TencentKeyPairHandler) GetKey(keyIID irs.IID) (irs.KeyPairInfo, error) {
	//keyPairID := keyName
	cblogger.Infof("keyName : [%s]", keyIID.SystemId)


	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: keyIID.NameId,
		CloudOSAPI:   "DescribeKeyPairs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := cvm.NewDescribeKeyPairsRequest()
	request.KeyIds = common.StringPtrs([]string{keyIID.SystemId})

	callLogStart := call.Start()
	response, err := keyPairHandler.Client.DescribeKeyPairs(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		return irs.KeyPairInfo{}, err
	}
	cblogger.Debug(response.ToJsonString())
	callogger.Info(call.String(callLogInfo))

	if *response.Response.TotalCount > 0 {
		keyPairInfo, errKeyPair := ExtractKeyPairDescribeInfo(response.Response.KeyPairSet[0])
		if errKeyPair != nil {
			cblogger.Error(errKeyPair.Error())
			return irs.KeyPairInfo{}, errKeyPair
		}

		return keyPairInfo, nil
	} else {
		return irs.KeyPairInfo{}, fmt.Errorf("The KeyPair [%s] not found", keyIID.SystemId)
	}
}

func (keyPairHandler *TencentKeyPairHandler) DeleteKey(keyIID irs.IID) (bool, error) {
	cblogger.Infof("Key pair requested for deletion: [%s]", keyIID.SystemId)

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: keyIID.NameId,
		CloudOSAPI:   "DeleteKeyPairs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}

	request := cvm.NewDeleteKeyPairsRequest()
	request.KeyIds = common.StringPtrs([]string{keyIID.SystemId})

	callLogStart := call.Start()
	response, err := keyPairHandler.Client.DeleteKeyPairs(request)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))

		cblogger.Error(err)
		return false, err
	}
	cblogger.Debug(response.ToJsonString())
	callogger.Info(call.String(callLogInfo))


	return true, nil
}

func (keyPairHandler *TencentKeyPairHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID

	callLogInfo := GetCallLogScheme(keyPairHandler.Region, call.VMKEYPAIR, "ListIID", "DescribeKeyPairs()")

	var offset int64 = 0
	limit := int64(100)

	start := call.Start()
	for {
		request := cvm.NewDescribeKeyPairsRequest()
		request.Offset = &offset
		request.Limit = &limit

		response, err := keyPairHandler.Client.DescribeKeyPairs(request)
		if err != nil {
			callLogInfo.ElapsedTime = call.Elapsed(start)
			callLogInfo.ErrorMSG = err.Error()
			calllogger.Error(call.String(callLogInfo))
			cblogger.Error(err)
			return nil, err
		}
		cblogger.Debug("keyPair Count : ", *response.Response.TotalCount)

		for _, pair := range response.Response.KeyPairSet {
			iid := irs.IID{SystemId: *pair.KeyId}
			iidList = append(iidList, &iid)
		}

		if response.Response.TotalCount == nil || int64(len(iidList)) >= *response.Response.TotalCount {
			break
		}
		offset += limit
	}
	callLogInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Debug(call.String(callLogInfo))

	return iidList, nil
}

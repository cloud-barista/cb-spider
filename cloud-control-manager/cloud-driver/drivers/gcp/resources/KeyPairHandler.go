// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// program by ysjeon@mz.co.kr, 2019.07.
// modify by devunet@mz.co.kr, 2019.11.

package resources

import (
	"errors"
	"fmt"
	"strings"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	keypair "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type GCPKeyPairHandler struct {
	CredentialInfo idrv.CredentialInfo
	Region         idrv.RegionInfo
}

func (keyPairHandler *GCPKeyPairHandler) CreateKey(keyPairReqInfo irs.KeyPairReqInfo) (irs.KeyPairInfo, error) {
	keyPairName := strings.ToLower(keyPairReqInfo.IId.NameId)
	cblogger.Infof("keyPairName [%s] --> [%s]", keyPairReqInfo.IId.NameId, keyPairName)

	hashString, err := CreateHashString(keyPairHandler.CredentialInfo)
	if err != nil {
		cblogger.Error(err)
		return irs.KeyPairInfo{}, err
	}

	// Check for a duplicate
	keyValue, err := keypair.GetKey(CBKeyPairProvider, hashString, keyPairName)
	cblogger.Debug(keyValue)
	if err != nil {
		if strings.Contains(err.Error(), "does not exist") {
			// Key does not exist, proceed to create
		} else {
			cblogger.Error(err)
			return irs.KeyPairInfo{}, err
		}
	} else {
		errMsg := fmt.Sprintf("KeyPair with name %s already exist", keyPairName)
		createErr := errors.New(errMsg)
		cblogger.Error(err)
		return irs.KeyPairInfo{}, createErr
	}


	privateKeyBytes, publicKeyBytes, err := keypair.GenKeyPair()
	if err != nil {
		cblogger.Error(err)
		return irs.KeyPairInfo{}, err
	}

	err = keypair.AddKey(CBKeyPairProvider, hashString, keyPairName, string(privateKeyBytes))
	if err != nil {
		cblogger.Error(err)
		return irs.KeyPairInfo{}, err
	}

	publicKeyString := string(publicKeyBytes)
	publicKeyString = strings.TrimSpace(publicKeyString) + " " + "cb-user"

	keyPairInfo, err := keyPairHandler.GetKey(irs.IID{SystemId: keyPairName})
	if err != nil {
		cblogger.Error("Fail GetKey")
		cblogger.Error(err)
		cblogger.Infof("publicKeyString : [%s]", publicKeyString)
		return irs.KeyPairInfo{}, err
	}
	return keyPairInfo, nil
}

func (keyPairHandler *GCPKeyPairHandler) ListKey() ([]*irs.KeyPairInfo, error) {
	hashString, err := CreateHashString(keyPairHandler.CredentialInfo)
	if err != nil {
		cblogger.Error("Fail CreateHashString")
		cblogger.Error(err)
		return nil, err
	}

	keyPairInfoList := []*irs.KeyPairInfo{}
	keyValueList, err := keypair.ListKey(CBKeyPairProvider, hashString)
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}

	// Build each item from the listed key-value instead of a GetKey call per key: a key deleted
	// after the list call failed the whole list.
	for _, keyValue := range keyValueList {
		if keyValue == nil {
			continue
		}
		keyPairName := strings.ToLower(keyValue.Key)
		keyPairInfoList = append(keyPairInfoList, &irs.KeyPairInfo{
			IId:        irs.IID{NameId: keyPairName, SystemId: keyPairName},
			PublicKey:  "",
			PrivateKey: keyValue.Value,
		})
	}

	return keyPairInfoList, nil
}

func (keyPairHandler *GCPKeyPairHandler) GetKey(keyIID irs.IID) (irs.KeyPairInfo, error) {
	cblogger.Infof("keyPairName : [%s]", keyIID.SystemId)
	keyPairName := strings.ToLower(keyIID.SystemId)
	cblogger.Debugf("Replace keyPairName with lowercase: [%s]", keyPairName)

	hashString, err := CreateHashString(keyPairHandler.CredentialInfo)
	if err != nil {
		cblogger.Error("Fail CreateHashString")
		cblogger.Error(err)
		return irs.KeyPairInfo{}, err
	}

	keyValue, err := keypair.GetKey(CBKeyPairProvider, hashString, keyPairName)
	cblogger.Debug(keyValue)
	if err != nil {
		cblogger.Error(err)
		return irs.KeyPairInfo{}, err
	}

	keypairInfo := irs.KeyPairInfo{
		IId: irs.IID{
			NameId:   keyPairName,
			SystemId: keyPairName,
		},
		PublicKey:  "",
		PrivateKey: keyValue.Value,
	}
	return keypairInfo, nil
}

func (keyPairHandler *GCPKeyPairHandler) DeleteKey(keyIID irs.IID) (bool, error) {
	cblogger.Infof("keyPairName : [%s]", keyIID.SystemId)
	keyPairName := strings.ToLower(keyIID.SystemId)
	cblogger.Infof("Replace keyPairName with lowercase: [%s]", keyPairName)

	hashString, err := CreateHashString(keyPairHandler.CredentialInfo)
	if err != nil {
		cblogger.Error("Fail CreateHashString")
		cblogger.Error(err)
		return false, err
	}

	// Check that the key pair exists
	if _, err := keyPairHandler.GetKey(keyIID); err != nil {
		cblogger.Error(err)
		return false, errors.New("Not Found : [" + keyIID.SystemId + "] KeyPair Not Found.")
	}

	err = keypair.DelKey(CBKeyPairProvider, hashString, keyPairName)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	return true, nil
}

func (keyPairHandler *GCPKeyPairHandler) ListIID() ([]*irs.IID, error) {
	hiscallInfo := GetCallLogScheme(keyPairHandler.Region, call.VMKEYPAIR, string(call.VMKEYPAIR), "ListIID()")
	start := call.Start()

	hashString, err := CreateHashString(keyPairHandler.CredentialInfo)
	if err != nil {
		cblogger.Error("Fail CreateHashString")
		cblogger.Error(err)
		return nil, err
	}

	keyValueList, err := keypair.ListKey(CBKeyPairProvider, hashString)
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		cblogger.Error(err)
		LoggingError(hiscallInfo, err)
		return nil, err
	}
	calllogger.Info(call.String(hiscallInfo))

	var iidList []*irs.IID

	for _, keyValue := range keyValueList {
		iid := irs.IID{SystemId: keyValue.Key}

		iidList = append(iidList, &iid)
	}

	return iidList, nil
}

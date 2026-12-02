// MetaDB-backed local key store of CB-Spider's Cloud Drivers.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This package holds the KeyPair private key store that used to live in cloud-driver/common.
// Importing it registers the store (common.RegisterKeyStore), so the CB-Spider server keeps
// the same table (local_key_infos), the same encryption and the same behavior.
// SpiderLib does not import it: drivers then get common.ErrKeyStoreNotRegistered.
//
// by CB-Spider Team, 2021.08.
// Moved from cloud-driver/common by CB-Spider Team, 2026.12.

package infostorekeystore

import (
	cblogger "github.com/cloud-barista/cb-log"
	cdcom "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	enc "github.com/cloud-barista/cb-spider/cloud-info-manager/credential-info-manager"
	infostore "github.com/cloud-barista/cb-spider/info-store"
	"github.com/sirupsen/logrus"
)

// ex)
//	privateKey, publicKey, err := cdcom.GenKeyPair()
//
//	srcList[0] = credentialInfo.IdentityEndpoint
//	srcList[1] = credentialInfo.AuthToken
//	srcList[2] = credentialInfo.TenantId
// 	strHash, err := cdcom.GenHash(srcList)
//
//      cdcom.AddKey("CLOUDIT", strHash, keyPairReqInfo.IId.NameId, privateKey)

type LocalKeyInfo struct {
	ProviderName string `gorm:"primaryKey"`
	HashString   string `gorm:"primaryKey"`
	NameId       string `gorm:"primaryKey"`
	PrivateKey   string
}

func (LocalKeyInfo) TableName() string {
	return "local_key_infos"
}

//====================================================================

var cblog *logrus.Logger

func init() {
	cblog = cblogger.GetLogger("CLOUD-BARISTA")
	db, err := infostore.Open()
	if err != nil {
		cblog.Error(err)
	} else {
		db.AutoMigrate(&LocalKeyInfo{})
		infostore.Close(db)
	}
	cdcom.RegisterKeyStore(KeyStore{})
}

// KeyStore is the MetaDB-backed implementation of common.KeyStore.
type KeyStore struct{}

func (KeyStore) AddKey(providerName string, hashString string, keyPairNameId string, privateKey string) error {

	encPrivateKey, err := enc.Encrypt(enc.SPIDER_KEY, []byte(privateKey))
	if err != nil {
		return err
	}

	err = infostore.Insert(&LocalKeyInfo{ProviderName: providerName, HashString: hashString, NameId: keyPairNameId, PrivateKey: encPrivateKey})
	if err != nil {
		cblog.Error(err)
		return err
	}
	return nil
}

// return: []KeyValue{Key:KeyPairNameId, Value:PrivateKey}
func (KeyStore) ListKey(providerName string, hashString string) ([]*irs.KeyValue, error) {

	var iidInfoList []*LocalKeyInfo
	err := infostore.ListByConditions(&iidInfoList, "provider_name", providerName, "hash_string", hashString)
	if err != nil {
		cblog.Error(err)
		return nil, err
	}

	var keyValueList []*irs.KeyValue
	for _, iidInfo := range iidInfoList {

		decPrivateKey, err := enc.Decrypt(enc.SPIDER_KEY, []byte(iidInfo.PrivateKey))
		if err != nil {
			return nil, err
		}

		keyValue := &irs.KeyValue{
			Key:   iidInfo.NameId,
			Value: decPrivateKey,
		}
		keyValueList = append(keyValueList, keyValue)
	}

	return keyValueList, nil
}

// return: KeyValue{Key:KeyPairNameId, Value:PrivateKey}
func (KeyStore) GetKey(providerName string, hashString string, keyPairNameId string) (*irs.KeyValue, error) {

	var localKeyInfo LocalKeyInfo
	err := infostore.GetBy3Conditions(&localKeyInfo, "provider_name", providerName, "hash_string", hashString, "name_id", keyPairNameId)
	if err != nil {
		// cblog.Error(err) // Call GetKey during creation to check if the Key already exists. This situation is not an error.
		return nil, err
	}

	decPrivateKey, err := enc.Decrypt(enc.SPIDER_KEY, []byte(localKeyInfo.PrivateKey))
	if err != nil {
		return nil, err
	}

	keyValue := &irs.KeyValue{
		Key:   localKeyInfo.NameId,
		Value: decPrivateKey,
	}

	return keyValue, nil
}

func (KeyStore) DelKey(providerName string, hashString string, keyPairNameId string) error {

	_, err := infostore.DeleteBy3Conditions(&LocalKeyInfo{}, "provider_name", providerName, "hash_string", hashString, "name_id", keyPairNameId)
	if err != nil {
		cblog.Error(err)
		return err
	}
	return nil
}

// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by ETRI, 2024.05.

package nlbinfomanager

import (
	"fmt"
	"strings"

	"github.com/sirupsen/logrus"

	store "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/kt/resources/info_manager/store"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	cblog "github.com/cloud-barista/cb-log"
)

const KEY_COLUMN_NAME = "nlb_id"

type NlbInfo struct {
	NlbID            string       `gorm:"primaryKey"`
	ProviderName     string       // ex) "KT"
	KeyValueInfoList store.KVList `gorm:"type:text"`
}

var cblogger *logrus.Logger

func init() {
	cblogger = cblog.GetLogger("CB-SPIDER")
	// table migration is done by the registered store (info_manager/infostore-store)
}

// store access: the storage is registered by the caller (see info_manager/store).
func dbInsert(info interface{}) error {
	s, err := store.Get()
	if err != nil {
		return err
	}
	return s.Insert(info)
}

func dbList(infoList interface{}) error {
	s, err := store.Get()
	if err != nil {
		return err
	}
	return s.List(infoList)
}

func dbGet(info interface{}, columnName string, columnValue string) error {
	s, err := store.Get()
	if err != nil {
		return err
	}
	return s.Get(info, columnName, columnValue)
}

func dbDelete(info interface{}, columnName string, columnValue string) (bool, error) {
	s, err := store.Get()
	if err != nil {
		return false, err
	}
	return s.Delete(info, columnName, columnValue)
}

func RegisterNlbInfo(nlbInfo NlbInfo) (*NlbInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called RegisterNlbInfo()")

	cblogger.Debug("check params")
	err := checkParams(nlbInfo.NlbID, nlbInfo.ProviderName, nlbInfo.KeyValueInfoList)
	if err != nil {
		return nil, err
	}

	// trim user inputs
	nlbInfo.NlbID = strings.TrimSpace(nlbInfo.NlbID)
	nlbInfo.ProviderName = strings.ToUpper(strings.TrimSpace(nlbInfo.ProviderName))

	cblogger.Debug("insert metainfo into store")

	err = dbInsert(&nlbInfo)
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}

	return &nlbInfo, nil
}

// Register GetNlbInfo to info-store (DB)
func RegisterNlb(nlbID string, providereName string, keyValueInfoList []idrv.KeyValue) (*NlbInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called RegisterNlb()")

	return RegisterNlbInfo(NlbInfo{nlbID, providereName, keyValueInfoList})
}

func checkParams(nlbID string, providerName string, keyValueInfoList []idrv.KeyValue) error {
	if nlbID == "" {
		return fmt.Errorf("NlbID is empty!")
	}
	if providerName == "" {
		return fmt.Errorf("providerName is empty!")
	}
	if keyValueInfoList == nil {
		return fmt.Errorf("KeyValue List is nil!")
	}

	return nil
}

// Get GetNlbInfo from info-store (DB)
func GetNlb(nlbID string) (*NlbInfo, error) {
	cblogger.Info("KT Cloud VPC Driver: called GetNlb()")

	if nlbID == "" {
		return nil, fmt.Errorf("NlbID is empty!")
	}

	var nlbInfo NlbInfo
	err := dbGet(&nlbInfo, KEY_COLUMN_NAME, nlbID)
	if err != nil {
		cblogger.Debug(err)
		// return nil, err
	}

	return &nlbInfo, err
}

func UnRegisterNlb(nlbID string) (bool, error) {
	cblogger.Info("KT Cloud VPC Driver: called UnRegisterNlb()")

	if nlbID == "" {
		return false, fmt.Errorf("NlbID is empty!")
	}

	result, err := dbDelete(&NlbInfo{}, KEY_COLUMN_NAME, nlbID)
	if err != nil {
		cblogger.Error(err)
		return false, err
	}

	return result, nil
}

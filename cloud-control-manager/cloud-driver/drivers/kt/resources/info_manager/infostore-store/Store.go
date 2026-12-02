// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// MetaDB-backed store of the KT Cloud VPC driver's info managers (SecurityGroup, NLB).
// Importing it migrates the same tables and registers the store (store.Register), so the
// CB-Spider server keeps the same behavior. SpiderLib does not import it.
//
// by CB-Spider Team, 2026.12.

package infostorestore

import (
	"fmt"

	nlbim "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/kt/resources/info_manager/nlb_info_manager"
	sgim "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/kt/resources/info_manager/security_group_info_manager"
	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/kt/resources/info_manager/store"
	infostore "github.com/cloud-barista/cb-spider/info-store"
)

func init() {
	db, err := infostore.Open()
	if err != nil {
		panic(fmt.Sprintf("failed to connect database: %v", err))
	}
	db.AutoMigrate(&sgim.SecurityGroupInfo{}, &sgim.KTCloudSecurityGroupDef{})
	db.AutoMigrate(&nlbim.NlbInfo{})
	infostore.Close(db)

	store.Register(Store{})
}

// Store is the MetaDB-backed implementation of store.Store.
type Store struct{}

func (Store) Insert(info interface{}) error { return infostore.Insert(info) }

func (Store) List(infoList interface{}) error { return infostore.List(infoList) }

func (Store) Get(info interface{}, columnName string, columnValue string) error {
	return infostore.Get(info, columnName, columnValue)
}

func (Store) Delete(info interface{}, columnName string, columnValue string) (bool, error) {
	return infostore.Delete(info, columnName, columnValue)
}

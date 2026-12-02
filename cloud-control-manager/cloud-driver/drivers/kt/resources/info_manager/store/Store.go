// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// Store abstraction of the KT Cloud VPC driver's info managers (SecurityGroup, NLB).
// The storage itself is registered at startup: the CB-Spider server registers the
// MetaDB-backed one (info_manager/infostore-store), so its behavior is unchanged.
// SpiderLib registers none: the info managers then return ErrStoreNotRegistered and the
// KT driver does not link the MetaDB (info-store).
//
// by CB-Spider Team, 2026.12.

package store

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// Store is the subset of info-store operations used by the KT Cloud info managers.
type Store interface {
	Insert(info interface{}) error
	List(infoList interface{}) error
	Get(info interface{}, columnName string, columnValue string) error
	Delete(info interface{}, columnName string, columnValue string) (bool, error)
}

// ErrStoreNotRegistered is returned when no Store is registered (e.g. SpiderLib library mode).
var ErrStoreNotRegistered = errors.New("KT Cloud info store is not available: no Store is registered")

var (
	mu    sync.RWMutex
	store Store
)

// Register sets the Store used by the KT Cloud info managers.
func Register(s Store) {
	mu.Lock()
	defer mu.Unlock()
	store = s
}

// Get returns the registered Store or ErrStoreNotRegistered.
func Get() (Store, error) {
	mu.RLock()
	defer mu.RUnlock()
	if store == nil {
		return nil, ErrStoreNotRegistered
	}
	return store, nil
}

// KVList is a list of key-value pairs stored as JSON text.
// It is serialized exactly like info-store's KVList, so stored rows are unchanged.
type KVList []idrv.KeyValue

func (o *KVList) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		return nil
	case string:
		if strings.TrimSpace(v) == "" {
			return nil
		}
		return json.Unmarshal([]byte(v), o)
	case []byte:
		if len(v) == 0 {
			return nil
		}
		return json.Unmarshal(v, o)
	default:
		return fmt.Errorf("unsupported JSON source type: %T", src)
	}
}

func (o KVList) Value() (driver.Value, error) {
	if len(o) == 0 {
		return nil, nil
	}
	jsonData, err := json.Marshal(o)
	if err != nil {
		return nil, err
	}
	return string(jsonData), nil
}

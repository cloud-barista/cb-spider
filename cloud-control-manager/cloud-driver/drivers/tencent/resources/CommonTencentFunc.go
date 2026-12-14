// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by CB-Spider Team, 2019.06.

package resources

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	cblog "github.com/cloud-barista/cb-log"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
)

const CBDefaultVNetName string = "CB-VNet"          // CB Default Virtual Network Name
const CBDefaultSubnetName string = "CB-VNet-Subnet" // CB Default Subnet Name
const CBDefaultCidrBlock string = "192.168.0.0/16"  // CB Default CidrBlock

// const CBKeyPairPath string = "/meta_db/.ssh-tencent/"
const CBCloudInitFilePath string = "/cloud-driver-libs/.cloud-init-tencent/cloud-init"
const CBDefaultVmUserName string = "cb-user" // default VM User Name

type TencentCBNetworkInfo struct {
	VpcName   string
	VpcId     string
	CidrBlock string
	IsDefault bool
	State     string

	SubnetName string
	SubnetId   string
}

const CUSTOM_ERR_CODE_TOOMANY string = "600"  // "more than n xxxx found"
const CUSTOM_ERR_CODE_NOTFOUND string = "404" // "XXX not found"

var once sync.Once
var cblogger *logrus.Logger
var calllogger *logrus.Logger

func InitLog() {
	once.Do(func() {
		// cblog is a global variable.
		cblogger = cblog.GetLogger("CB-SPIDER")
		calllogger = call.GetLogger("HISCALL")
	})
}

func LoggingError(hiscallInfo call.CLOUDLOGSCHEMA, err error) {
	hiscallInfo.ErrorMSG = err.Error()
	calllogger.Error(call.String(hiscallInfo))
}

func LoggingInfo(hiscallInfo call.CLOUDLOGSCHEMA, start time.Time) {
	hiscallInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Info(call.String(hiscallInfo))
}

func GetCallLogScheme(region idrv.RegionInfo, resourceType call.RES_TYPE, resourceName string, apiName string) call.CLOUDLOGSCHEMA {
	cblogger.Info(fmt.Sprintf("Call %s %s", call.TENCENT, apiName))
	return call.CLOUDLOGSCHEMA{
		CloudOS:      call.TENCENT,
		RegionZone:   region.Region,
		ResourceType: resourceType,
		ResourceName: resourceName,
		CloudOSAPI:   apiName,
	}
}

// VPC
func GetCBDefaultVNetName() string {
	return CBDefaultVNetName
}

// Subnet
func GetCBDefaultSubnetName() string {
	return CBDefaultSubnetName
}

func GetCBDefaultCidrBlock() string {
	return CBDefaultCidrBlock
}

func JSONMarshal(t interface{}) ([]byte, error) {
	buffer := &bytes.Buffer{}
	encoder := json.NewEncoder(buffer)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(t)
	return buffer.Bytes(), err
}

// Convert a cloud object to a JSON string
func ConvertJsonStringNoEscape(v interface{}) (string, error) {
	//jsonBytes, errJson := json.Marshal(v)

	buffer := &bytes.Buffer{}
	encoder := json.NewEncoder(buffer)
	encoder.SetEscapeHTML(false)
	errJson := encoder.Encode(v)
	if errJson != nil {
		cblogger.Error("JSON conversion failed")
		cblogger.Error(errJson)
		return "", errJson
	}

	jsonString := string(buffer.Bytes())
	//jsonString = strings.Replace(jsonString, "\n", "", -1)
	jsonString = strings.Replace(jsonString, "\"", "", -1)

	return jsonString, nil
}

// Convert a cloud object to a JSON string
func ConvertJsonString(v interface{}) (string, error) {
	jsonBytes, errJson := json.Marshal(v)

	if errJson != nil {
		cblogger.Error("JSON conversion failed")
		cblogger.Error(errJson)
		return "", errJson
	}

	jsonString := string(jsonBytes)

	return jsonString, nil
}

// Convert to a string, e.g. for CB-KeyValue
func ConvertToString(value interface{}) (string, error) {
	if value == nil {
		cblogger.Debugf("Nil Value")
		return "", errors.New("Nil. Value")
	}

	var result string
	t := reflect.ValueOf(value)
	cblogger.Debug("==>ValueOf : ", t)

	switch value.(type) {
	case float32:
		result = strconv.FormatFloat(t.Float(), 'f', -1, 32) // f, fmt, prec, bitSize
	case float64:
		result = strconv.FormatFloat(t.Float(), 'f', -1, 64) // f, fmt, prec, bitSize
		//strconv.FormatFloat(instanceTypeInfo.MemorySize, 'f', 0, 64)

	default:
		cblogger.Debug("--> default type:", reflect.ValueOf(value).Type())
		result = fmt.Sprint(value)
	}

	return result, nil
}

// Use when a cloud object must be converted to CB-KeyValue form
func ConvertKeyValueList(v interface{}) ([]irs.KeyValue, error) {
	var keyValueList []irs.KeyValue
	var i map[string]interface{}

	jsonBytes, errJson := json.Marshal(v)
	if errJson != nil {
		cblogger.Error("KeyValue conversion failed")
		cblogger.Error(errJson)
		return nil, errJson
	}

	json.Unmarshal(jsonBytes, &i)

	for k, v := range i {
		cblogger.Debugf("K:[%s]====>", k)
		value, errString := ConvertToString(v)
		if errString != nil {
			cblogger.Debugf("Key[%s] values are not convertible - [%s]", k, errString) // log level lowered from Error on request
			continue
		}
		keyValueList = append(keyValueList, irs.KeyValue{k, value})
	}
	cblogger.Debug("getKeyValueList : ", keyValueList)

	return keyValueList, nil
}

// Check whether the array contains the given string
func ContainString(s []string, str string) bool {
	for _, v := range s {
		cblogger.Debug(v + " : " + str)
		cblogger.Debug(v == str)
		if v == str {
			return true
		}
	}
	return false
}

// Normalize the zone status
func GetZoneStatus(status string) irs.ZoneStatus {
	if status == "AVAILABLE" {
		return irs.ZoneAvailable
	} else {
		return irs.ZoneUnavailable
	}
}

func strPtrNilCheck(t *string) string {
	if t != nil {
		return *t
	}
	return "NA"
}

func intPtrNilCheck(t *int64) string {
	if t != nil {
		return strconv.FormatInt(*t, 10)
	}
	return "NA"
}

func uintPtrNilCheck(t *uint64) string {
	if t != nil {
		return strconv.FormatUint(*t, 10)
	}
	return "NA"
}

func floatPtrNilCheck(t *float64) string {
	if t != nil {
		return strconv.FormatFloat(*t, 'f', -1, 64)
	}
	return "NA"
}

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

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
	cblog "github.com/cloud-barista/cb-log"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
)

const KEY_VALUE_CONVERT_DEBUG_INFO bool = false     // print debug logs while converting to JSON / KeyValue (ConvertToString, ConvertKeyValueList)
const CBDefaultVNetName string = "CB-VNet"          // CB Default Virtual Network Name
const CBDefaultSubnetName string = "CB-VNet-Subnet" // CB Default Subnet Name
const CBDefaultCidrBlock string = "192.168.0.0/16"  // CB Default CidrBlock

const CBCloudInitWindowsFilePath string = "/cloud-driver-libs/.cloud-init-aws/cloud-init-windows" // template that sets the user password on Windows
const CBCloudInitFilePath string = "/cloud-driver-libs/.cloud-init-aws/cloud-init-ubuntu"
const CBDefaultVmUserName string = "cb-user" // default VM User Name

const CUSTOM_ERR_CODE_TOOMANY string = "600"            // too many results
const CUSTOM_ERR_CODE_BAD_REQUEST string = "400"        // bad request
const CUSTOM_ERR_CODE_NOTFOUND string = "404"           // not found
const CUSTOM_ERR_CODE_METHOD_NOT_ALLOWED string = "405" // not supported
const CUSTOM_ERR_CODE_NOT_IMPLEMENTED string = "501"    // not implemented

type AwsCBNetworkInfo struct {
	VpcName   string
	VpcId     string
	CidrBlock string
	IsDefault bool
	State     string

	SubnetName string
	SubnetId   string
}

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
	cblogger.Info(fmt.Sprintf("Call %s %s", call.AWS, apiName))
	return call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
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

// SetNameTag sets the Name tag of a resource.
func SetNameTag(Client *ec2.EC2, Id string, value string) bool {
	cblogger.Infof("Name Tage Set - ResourceId : [%s]  Value : [%s] ", Id, value)
	_, errtag := Client.CreateTags(&ec2.CreateTagsInput{
		Resources: []*string{&Id},
		Tags: []*ec2.Tag{
			{
				Key:   aws.String("Name"),
				Value: aws.String(value),
			},
		},
	})
	if errtag != nil {
		cblogger.Error("Failed to set Name Tag: ")
		cblogger.Error(errtag)
		return false
	}

	return true
}

func JSONMarshal(t interface{}) ([]byte, error) {
	buffer := &bytes.Buffer{}
	encoder := json.NewEncoder(buffer)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(t)
	return buffer.Bytes(), err
}

// ConvertJsonStringNoEscape converts a cloud object to a JSON string without HTML escaping.
func ConvertJsonStringNoEscape(v interface{}) (string, error) {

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
	jsonString = strings.Replace(jsonString, "\"", "", -1)

	return jsonString, nil
}

// ConvertJsonString converts a cloud object to a JSON string.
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

// ConvertToString converts a value to a string, e.g. for KeyValue
func ConvertToString(value interface{}) (string, error) {
	if value == nil {
		if KEY_VALUE_CONVERT_DEBUG_INFO {
			cblogger.Debugf("Nil Value")
		}
		return "", errors.New("Nil. Value")
	}

	var result string
	t := reflect.ValueOf(value)
	if KEY_VALUE_CONVERT_DEBUG_INFO {
		cblogger.Debug("==>ValueOf : ", t)
	}

	switch value.(type) {
	case float32:
		result = strconv.FormatFloat(t.Float(), 'f', -1, 32) // f, fmt, prec, bitSize
	case float64:
		result = strconv.FormatFloat(t.Float(), 'f', -1, 64) // f, fmt, prec, bitSize

	default:
		if KEY_VALUE_CONVERT_DEBUG_INFO {
			cblogger.Debug("--> default type:", reflect.ValueOf(value).Type())
		}
		result = fmt.Sprint(value)
	}

	return result, nil
}

// ConvertKeyValueList converts a cloud object to a KeyValue list.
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
		if KEY_VALUE_CONVERT_DEBUG_INFO {
			cblogger.Debugf("K:[%s]====>", k)
		}
		value, errString := ConvertToString(v)
		if errString != nil {
			continue
		}
		keyValueList = append(keyValueList, irs.KeyValue{Key: k, Value: value})
	}
	cblogger.Debug("getKeyValueList : ", keyValueList)

	return keyValueList, nil
}

// ContainString reports whether s contains str.
func ContainString(s []string, str string) bool {
	for _, v := range s {
		if v == str {
			return true
		}
	}
	return false
}

// PrintToJson logs the object as JSON.
func PrintToJson(class interface{}) {
	e, err := json.Marshal(class)
	if err != nil {
		cblogger.Error(err)
	}
	cblogger.Debug(string(e))
}

// GetZoneStatus maps an AWS zone state to a ZoneStatus.
func GetZoneStatus(status string) irs.ZoneStatus {
	if status == "available" {
		return irs.ZoneAvailable
	} else {
		return irs.ZoneUnavailable
	}
}

// ReplaceEmptyWithNA replaces empty or nil struct fields with "NA".
func ReplaceEmptyWithNA(obj interface{}) {
	val := reflect.ValueOf(obj).Elem()

	for i := 0; i < val.NumField(); i++ {
		field := val.Field(i)

		switch field.Kind() {
		case reflect.String:
			if field.String() == "" {
				field.SetString("NA")
			}
		case reflect.Ptr:
			if field.IsNil() {
				// If the field is a pointer and is nil, set it to "NA"
				field.Set(reflect.New(field.Type().Elem()))
				field.Elem().SetString("NA")
			}
		}
	}
}

// ReplaceEmptyWithNAforComputeInstance applies the replacement to the Compute Instance fields of ProductInfo only.
func ReplaceEmptyWithNAforComputeInstance(obj interface{}) {
	val := reflect.ValueOf(obj).Elem()
	for _, fieldName := range []string{"InstanceType", "Vcpu", "Memory", "Storage", "Gpu", "GpuMemory", "OperatingSystem", "PreInstalledSw"} {
		field := val.FieldByName(fieldName)
		switch field.Kind() {
		case reflect.String:
			if field.String() == "" {
				field.SetString("NA")
			}
		case reflect.Ptr:
			if field.IsNil() {
				// If the field is a pointer and is nil, set it to "NA"
				field.Set(reflect.New(field.Type().Elem()))
				field.Elem().SetString("NA")
			}
		}
	}
}

// ReplaceEmptyWithNAforStorage applies the replacement to the Storage fields of ProductInfo only.
func ReplaceEmptyWithNAforStorage(obj interface{}) {
	val := reflect.ValueOf(obj).Elem()
	for _, fieldName := range []string{"VolumeType", "StorageMedia", "MaxVolumeSize", "MaxIOPSVolume", "MaxThroughputVolume"} {
		field := val.FieldByName(fieldName)
		switch field.Kind() {
		case reflect.String:
			if field.String() == "" {
				field.SetString("NA")
			}
		case reflect.Ptr:
			if field.IsNil() {
				// If the field is a pointer and is nil, set it to "NA"
				field.Set(reflect.New(field.Type().Elem()))
				field.Elem().SetString("NA")
			}
		}
	}
}

// ReplaceEmptyWithNAforLoadBalancerNetwork applies the replacement to the Load Balancer-Network fields of ProductInfo only.
func ReplaceEmptyWithNAforLoadBalancerNetwork(obj interface{}) {
	val := reflect.ValueOf(obj).Elem()
	for i := 0; i < val.NumField(); i++ {
		field := val.Field(i)

		if field.Kind() == reflect.String {
			// ignore empty string fields
		}
	}
}

// Function to convert tag list to tag specifications
// nameValue : Automatically adds the "Name" Tag when there is no "Name" Tag in the tagList, and specifies the value you want to use for the "Name" Tag.
func ConvertTagListToTagSpecifications(resourceType string, tagList []irs.KeyValue, nameValue ...string) ([]*ec2.TagSpecification, error) {
	// Convert KeyValue list to ec2.Tag list
	var ec2Tags []*ec2.Tag
	for _, kv := range tagList {
		ec2Tags = append(ec2Tags, &ec2.Tag{
			Key:   aws.String(kv.Key),
			Value: aws.String(kv.Value),
		})
	}

	// Add a "Name" tag if nameValue is provided using a variable argument
	if len(nameValue) > 0 && nameValue[0] != "" {
		nameTagExists := false
		for _, tag := range ec2Tags {
			if *tag.Key == "Name" {
				nameTagExists = true
				break
			}
		}
		if !nameTagExists {
			ec2Tags = append(ec2Tags, &ec2.Tag{
				Key:   aws.String("Name"),
				Value: aws.String(nameValue[0]),
			})
		}
	}

	// If no tags are provided, return an empty slice
	if len(ec2Tags) == 0 {
		return []*ec2.TagSpecification{}, nil
	}

	// Create TagSpecifications
	tagSpecifications := []*ec2.TagSpecification{
		{
			ResourceType: aws.String(resourceType),
			Tags:         ec2Tags,
		},
	}

	return tagSpecifications, nil
}

// Function to ConvertTagListToTagsMap
// nameValue : Automatically adds the "Name" Tag when there is no "Name" Tag in the tagList, and specifies the value you want to use for the "Name" Tag.
func ConvertTagListToTagsMap(tagList []irs.KeyValue, nameValue ...string) (map[string]*string, error) {
	tagsMap := make(map[string]*string)

	// tagList Convert a list of tags to tagsMap
	for _, kv := range tagList {
		tagsMap[kv.Key] = aws.String(kv.Value)
	}

	// If nameValue is provided using a variable argument, add a "Name" Tag if it doesn't already exist
	if len(nameValue) > 0 && nameValue[0] != "" {
		if _, exists := tagsMap["Name"]; !exists {
			tagsMap["Name"] = aws.String(nameValue[0])
		}
	}

	return tagsMap, nil
}

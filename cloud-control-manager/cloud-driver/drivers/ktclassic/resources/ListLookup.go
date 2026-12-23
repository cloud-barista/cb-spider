// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista

package resources

import (
	"encoding/base64"
	"strings"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// listLookupErrorKey is the KeyValueList key that a List function sets on an item whose details could not be read.
const listLookupErrorKey = "LookupError"

// lookupErrorKV returns the KeyValue that marks a list item whose details could not be read.
func lookupErrorKV(err error) irs.KeyValue {
	return irs.KeyValue{Key: listLookupErrorKey, Value: err.Error()}
}

// errKTProductTypeNotFoundMsg is the message of the error that getKTProductType returns for an image ID it cannot find.
const errKTProductTypeNotFoundMsg = "Failed to Find any ProductType with the Image ID!!"

// appendLookupError adds err to the LookupError of kvs, joining it to an existing one with "; ",
// so that an item carries a single LookupError.
func appendLookupError(kvs []irs.KeyValue, err error) []irs.KeyValue {
	for i := range kvs {
		if kvs[i].Key == listLookupErrorKey {
			kvs[i].Value += "; " + err.Error()
			return kvs
		}
	}
	return append(kvs, lookupErrorKV(err))
}

// decodeSGFileName returns the S/G name stored in a local S/G file name.
// It returns false for a file that was not written by the S/G handler (no ".json" suffix or not base64).
func decodeSGFileName(fileName string) (string, bool) {
	if !strings.HasSuffix(fileName, ".json") {
		return "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(fileName, ".json"))
	if err != nil || len(decoded) == 0 {
		return "", false
	}
	return string(decoded), true
}

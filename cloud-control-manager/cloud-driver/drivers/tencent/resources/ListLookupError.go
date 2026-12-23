package resources

import (
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// listLookupErrorKey is the KeyValueList key that marks an item whose details could not all be read.
const listLookupErrorKey = "LookupError"

// addLookupError reports a failed sub-lookup in kvs. An item has one LookupError entry:
// a new message is appended to an existing entry, separated by "; ".
func addLookupError(kvs []irs.KeyValue, msg string) []irs.KeyValue {
	for i := range kvs {
		if kvs[i].Key == listLookupErrorKey {
			kvs[i].Value += "; " + msg
			return kvs
		}
	}
	return append(kvs, irs.KeyValue{Key: listLookupErrorKey, Value: msg})
}

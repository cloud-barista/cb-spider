// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista

package resources

import (
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go/aws/awserr"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// listLookupErrorKey is the KeyValueList key that reports a failed sub-lookup of a listed item.
const listLookupErrorKey = "LookupError"

// appendLookupError adds msg to the LookupError entry of kvList. An item keeps one LookupError
// entry: a new message is joined to an existing one with "; ".
func appendLookupError(kvList []irs.KeyValue, msg string) []irs.KeyValue {
	for i := range kvList {
		if kvList[i].Key == listLookupErrorKey {
			kvList[i].Value += "; " + msg
			return kvList
		}
	}
	return append(kvList, irs.KeyValue{Key: listLookupErrorKey, Value: msg})
}

// isAwsNotFoundCode reports whether err is an AWS error whose code says the resource was not found
// (e.g. LoadBalancerNotFound, ResourceNotFoundException, DBInstanceNotFound).
func isAwsNotFoundCode(err error) bool {
	var aerr awserr.Error
	return errors.As(err, &aerr) && strings.Contains(aerr.Code(), "NotFound")
}

// itemTags returns the tags of a resource for its info. A tag lookup that fails for a reason
// other than not found is reported in kvList, and the tags are left empty.
func itemTags(tagHandler *AwsTagHandler, resType irs.RSType, resIID irs.IID, kvList *[]irs.KeyValue) []irs.KeyValue {
	if tagHandler == nil {
		return nil
	}
	tags, err := tagHandler.ListTag(resType, resIID)
	if err != nil && !isAwsNotFoundCode(err) {
		*kvList = appendLookupError(*kvList, fmt.Sprintf("failed to list the tags: %v", err))
	}
	return tags
}

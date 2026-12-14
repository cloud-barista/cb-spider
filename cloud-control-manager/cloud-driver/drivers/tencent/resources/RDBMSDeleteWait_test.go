package resources

import (
	"testing"

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

func TestUsedIpsHaveResource(t *testing.T) {
	states := []*vpc.IpAddressStates{
		nil,
		{IpAddress: common.StringPtr("10.0.1.5"), ResourceType: common.StringPtr("CVM"), ResourceId: common.StringPtr("ins-abc")},
		{IpAddress: common.StringPtr("10.0.1.12"), ResourceType: common.StringPtr("CDB"), ResourceId: common.StringPtr("cdb-rdfsr96w")},
		{IpAddress: common.StringPtr("10.0.1.13"), ResourceType: common.StringPtr("CDB")},
	}
	if !usedIpsHaveResource(states, "cdb-rdfsr96w") {
		t.Error("the CDB entry was not found")
	}
	if usedIpsHaveResource(states, "cdb-other") {
		t.Error("an entry of another CDB was reported")
	}
	if usedIpsHaveResource(nil, "cdb-rdfsr96w") {
		t.Error("an empty list reported an entry")
	}
}

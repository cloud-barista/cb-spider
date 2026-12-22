package resources

import (
	"testing"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/go-openapi/strfmt"
)

func TestIbmNLBBaseInfo(t *testing.T) {
	dt := strfmt.DateTime(time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC))
	created := &dt
	info := ibmNLBBaseInfo(vpcv1.LoadBalancer{
		Name:      core.StringPtr("nlb-1"),
		ID:        core.StringPtr("r001-1"),
		IsPublic:  core.BoolPtr(false),
		CreatedAt: created,
	})
	if info.IId.NameId != "nlb-1" || info.IId.SystemId != "r001-1" {
		t.Errorf("IId: got %+v", info.IId)
	}
	if info.Type != string(NLBInternalType) || info.Scope != string(NLBRegionType) {
		t.Errorf("Type/Scope: got %s/%s", info.Type, info.Scope)
	}
	if !info.CreatedTime.Equal(time.Time(*created)) {
		t.Errorf("CreatedTime: got %v", info.CreatedTime)
	}

	// A load balancer from the list may miss fields; the base info must not panic.
	empty := ibmNLBBaseInfo(vpcv1.LoadBalancer{})
	if empty.IId.NameId != "" || empty.Type != string(NLBPublicType) {
		t.Errorf("empty: got %+v", empty)
	}
}

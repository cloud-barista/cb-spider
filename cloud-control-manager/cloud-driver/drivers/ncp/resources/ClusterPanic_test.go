package resources

import (
	"context"
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// A handler without a cluster client panics on the first API call. The recover in each method must
// turn the panic into an error instead of returning zero values with a nil error.
func TestNcpClusterMethodsReturnPanicAsError(t *testing.T) {
	h := &NcpVpcClusterHandler{Ctx: context.Background()}
	iid := irs.IID{NameId: "c1", SystemId: "uuid-1"}

	if _, err := h.GetCluster(iid); err == nil {
		t.Error("GetCluster() error = nil after a panic")
	}
	if _, err := h.ListCluster(); err == nil {
		t.Error("ListCluster() error = nil after a panic")
	}
	if _, err := h.ListIID(); err == nil {
		t.Error("ListIID() error = nil after a panic")
	}
}

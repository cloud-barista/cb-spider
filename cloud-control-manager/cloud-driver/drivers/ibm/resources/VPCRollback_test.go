package resources

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// When the rollback delete of a half-created VPC fails, the error must report both the original
// failure and the VPC that was left behind.
func TestRollbackCreatedVPCReportsFailedDelete(t *testing.T) {
	vpcService, searchService := newFakeIbmServices(t, func(w http.ResponseWriter, r *http.Request) {
		writeIbmJSON(w, http.StatusInternalServerError, `{"errors":[{"code":"internal_error","message":"temporary failure"}]}`)
	})
	handler := &IbmVPCHandler{
		Region:        idrv.RegionInfo{Region: "us-east"},
		VpcService:    vpcService,
		SearchService: searchService,
		Ctx:           context.Background(),
	}
	cause := errors.New("failed to create the address prefix")

	err := handler.rollbackCreatedVPC(irs.IID{NameId: "vpc-1", SystemId: "r006-vpc-1"}, cause)
	if !errors.Is(err, cause) {
		t.Fatalf("rollbackCreatedVPC() = %v, want it to wrap the original error", err)
	}
	if !strings.Contains(err.Error(), "failed to roll back the created VPC r006-vpc-1") {
		t.Fatalf("rollbackCreatedVPC() = %v, want the failed rollback reported", err)
	}
}

package resources

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	nhnsdk "github.com/cloud-barista/nhncloud-sdk-go"
)

// newFakeNhnVMHandler returns a VM handler whose compute client talks to a fake server
// that answers GET /servers/{id} with the given NHN server status.
func newFakeNhnVMHandler(t *testing.T, status string) *NhnCloudVMHandler {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"server":{"id":"vm-id","name":"vm","status":"` + status + `"}}`))
	}))
	t.Cleanup(srv.Close)
	client := &nhnsdk.ServiceClient{
		ProviderClient: &nhnsdk.ProviderClient{HTTPClient: *srv.Client()},
		Endpoint:       srv.URL + "/",
	}
	return &NhnCloudVMHandler{VMClient: client}
}

func TestWaitToGetVMInfoErrorStatusFails(t *testing.T) {
	h := newFakeNhnVMHandler(t, "ERROR")
	status, err := h.waitToGetVMInfo(irs.IID{NameId: "vm", SystemId: "vm-id"})
	if !errors.Is(err, errNhnVMErrorState) || status != irs.Failed {
		t.Fatalf("got (%q, %v), want (%q, errNhnVMErrorState)", status, err, irs.Failed)
	}
}

func TestWaitToGetVMInfoActiveStatusSucceeds(t *testing.T) {
	h := newFakeNhnVMHandler(t, "ACTIVE")
	status, err := h.waitToGetVMInfo(irs.IID{NameId: "vm", SystemId: "vm-id"})
	if err != nil || status != irs.Running {
		t.Fatalf("got (%q, %v), want (%q, nil)", status, err, irs.Running)
	}
}

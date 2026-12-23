package resources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/option"
)

// TestAddLookupErrorKeepsOneEntry checks that a second failed sub-lookup is joined into the
// existing LookupError entry instead of adding another one.
func TestAddLookupErrorKeepsOneEntry(t *testing.T) {
	kvs := []irs.KeyValue{{Key: "a", Value: "b"}}
	kvs = addLookupError(kvs, "failed to get x")
	kvs = addLookupError(kvs, "failed to get y")
	if len(kvs) != 2 {
		t.Fatalf("got %d entries, want 2: %+v", len(kvs), kvs)
	}
	if kvs[1].Key != listLookupErrorKey || kvs[1].Value != "failed to get x; failed to get y" {
		t.Errorf("LookupError entry = %+v", kvs[1])
	}
}

// TestNLBVPCLookupFailureIsReported checks that an NLB whose VPC cannot be read from any member
// VM reports the failure, while a member VM that is gone (404) is not reported.
func TestNLBVPCLookupFailureIsReported(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body := `{"error":{"code":404,"message":"not found"}}`
		status := http.StatusNotFound
		if strings.HasSuffix(r.URL.Path, "/zones/r-a/instances/vm-a") {
			body = `{"error":{"code":500,"message":"backend error"}}`
			status = http.StatusInternalServerError
		}
		w.WriteHeader(status)
		if _, err := w.Write([]byte(body)); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(srv.Close)
	svc, err := compute.NewService(context.Background(), option.WithEndpoint(srv.URL+"/"), option.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	handler := &GCPNLBHandler{
		Region:     idrv.RegionInfo{Region: "r", Zone: "r-a"},
		Ctx:        context.Background(),
		Client:     svc,
		Credential: idrv.CredentialInfo{ProjectID: "p"},
	}

	lookupErrOf := func(kvs []irs.KeyValue) string {
		for _, kv := range kvs {
			if kv.Key == listLookupErrorKey {
				return kv.Value
			}
		}
		return ""
	}

	// One member fails with 500 and the other is gone: the 500 is reported.
	pool := &compute.TargetPool{Name: "nlb-1", Instances: []string{
		"https://x/projects/p/zones/r-a/instances/vm-a",
		"https://x/projects/p/zones/r-a/instances/vm-b",
	}}
	nlbInfo := irs.NLBInfo{}
	if err := handler.convertTargetPoolToNLBInfo(pool, &nlbInfo); err != nil {
		t.Fatalf("convertTargetPoolToNLBInfo failed: %v", err)
	}
	if got := lookupErrOf(nlbInfo.KeyValueList); !strings.Contains(got, "failed to get the VPC from the member VMs") || !strings.Contains(got, "vm-a") || strings.Contains(got, "vm-b") {
		t.Errorf("LookupError = %q, want the vm-a failure only", got)
	}

	// Every member is gone: the VPC is left empty without a LookupError.
	pool = &compute.TargetPool{Name: "nlb-2", Instances: []string{"https://x/projects/p/zones/r-a/instances/vm-b"}}
	nlbInfo = irs.NLBInfo{}
	if err := handler.convertTargetPoolToNLBInfo(pool, &nlbInfo); err != nil {
		t.Fatalf("convertTargetPoolToNLBInfo failed: %v", err)
	}
	if got := lookupErrOf(nlbInfo.KeyValueList); got != "" {
		t.Errorf("LookupError = %q, want none when the member VMs are gone", got)
	}
}

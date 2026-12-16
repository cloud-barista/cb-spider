package resources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	"github.com/sirupsen/logrus"
	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

func TestIsGCPNotFoundError(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"googleapi 404", &googleapi.Error{Code: 404}, true},
		{"wrapped googleapi 404", fmt.Errorf("wrap: %w", &googleapi.Error{Code: 404}), true},
		{"forwarding rule marker", fmt.Errorf("error 404: x: %w", errGCPNLBForwardingRuleNotFound), true},
		{"googleapi 400 (being deleted)", &googleapi.Error{Code: 400}, false},
		{"googleapi 503", &googleapi.Error{Code: 503}, false},
		{"network error", errors.New("dial tcp: lookup compute.googleapis.com: no such host"), false},
		{"context error", context.DeadlineExceeded, false},
		{"operation failure", errors.New("the GCP operation op-1 (delete) failed: RESOURCE_IN_USE: in use"), false},
	}
	for _, c := range cases {
		if got := isGCPNotFoundError(c.err); got != c.want {
			t.Errorf("%s: isGCPNotFoundError() = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestSummarizeNLBDeleteResults(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	notFound := &googleapi.Error{Code: 404, Message: "not found"}
	frNotFound := fmt.Errorf("error 404: none: %w", errGCPNLBForwardingRuleNotFound)
	timeout := errors.New("operation wait timed out")

	// all components deleted
	if ok, err := summarizeNLBDeleteResults("nlb", map[string]error{}); !ok || err != nil {
		t.Errorf("no errors: got (%v, %v), want (true, nil)", ok, err)
	}
	// all components already gone: not found (Spider may drop the metadata)
	ok, err := summarizeNLBDeleteResults("nlb", map[string]error{
		NLB_Component_FORWARDINGRULE: frNotFound,
		NLB_Component_TARGETPOOL:     notFound,
		NLB_Component_HEALTHCHECKER:  notFound,
	})
	if ok || err == nil || !strings.Contains(strings.ReplaceAll(strings.ToLower(err.Error()), " ", ""), "notfound") {
		t.Errorf("all 404: got (%v, %v), want (false, not found error)", ok, err)
	}
	// a non-googleapi error used to be counted as 404 and the delete reported as success
	ok, err = summarizeNLBDeleteResults("nlb", map[string]error{
		NLB_Component_TARGETPOOL: timeout,
	})
	if ok || err == nil {
		t.Errorf("timeout: got (%v, %v), want (false, error)", ok, err)
	}
	// ... or, with the other components gone, as not found
	ok, err = summarizeNLBDeleteResults("nlb", map[string]error{
		NLB_Component_FORWARDINGRULE: frNotFound,
		NLB_Component_TARGETPOOL:     errors.New("dial tcp: i/o timeout"),
		NLB_Component_HEALTHCHECKER:  notFound,
	})
	if ok || err == nil || strings.HasPrefix(err.Error(), "the resource NLB") {
		t.Errorf("network error with 404s: got (%v, %v), want (false, non-not-found error)", ok, err)
	}
	// a 400 (target in use or being deleted) is a failure
	ok, err = summarizeNLBDeleteResults("nlb", map[string]error{
		NLB_Component_TARGETPOOL: &googleapi.Error{Code: 400, Message: "resourceInUseByAnotherResource"},
	})
	if ok || err == nil {
		t.Errorf("400: got (%v, %v), want (false, error)", ok, err)
	}
}

// TestVPCWaitUsesSubnetRegion checks that a regional operation is looked up in the region passed in,
// not in the handler's region (where an operation of another region returns 404 = "done").
func TestVPCWaitUsesSubnetRegion(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if !strings.Contains(r.URL.Path, "/regions/other-region/") {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":404,"message":"not found"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"name":"op-1","status":"DONE","error":{"errors":[{"code":"RESOURCE_IN_USE","message":"subnet in use"}]}}`))
	}))
	defer srv.Close()
	svc, err := compute.NewService(context.Background(), option.WithEndpoint(srv.URL+"/"), option.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	h := &GCPVPCHandler{
		Client:     svc,
		Region:     idrv.RegionInfo{Region: "home-region"},
		Credential: idrv.CredentialInfo{ProjectID: "p"},
	}
	// in the subnet's region the failed operation is seen and reported
	if err := h.waitUntilCompleteInRegion("other-region", "123", false, nil); err == nil {
		t.Fatalf("waitUntilCompleteInRegion() = nil, want the operation's error (paths: %v)", paths)
	}
	if len(paths) == 0 || !strings.Contains(paths[len(paths)-1], "/regions/other-region/operations/123") {
		t.Errorf("operation looked up at %v, want .../regions/other-region/operations/123", paths)
	}
}

func TestGCPResourceGone(t *testing.T) {
	if gone, err := gcpResourceGone(nil); gone || err != nil {
		t.Errorf("nil: got (%v, %v), want (false, nil)", gone, err)
	}
	if gone, err := gcpResourceGone(fmt.Errorf("wrap: %w", &googleapi.Error{Code: 404})); !gone || err != nil {
		t.Errorf("404: got (%v, %v), want (true, nil)", gone, err)
	}
	if gone, err := gcpResourceGone(&googleapi.Error{Code: 503}); gone || err == nil {
		t.Errorf("503: got (%v, %v), want (false, error)", gone, err)
	}
}

// TestVPCDeleteWaitConfirmsGoneOn404 checks that a 404 on a delete operation ends the wait only
// once the resource is really gone, and that repeated lookup errors are returned.
func TestVPCDeleteWaitConfirmsGoneOn404(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":404,"message":"not found"}}`))
	}))
	defer srv.Close()
	svc, err := compute.NewService(context.Background(), option.WithEndpoint(srv.URL+"/"), option.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	h := &GCPVPCHandler{Client: svc, Region: idrv.RegionInfo{Region: "r"}, Credential: idrv.CredentialInfo{ProjectID: "p"}}

	calls := 0
	err = h.waitUntilCompleteInRegion("r", "1", false, func() (bool, error) {
		calls++
		return calls >= 2, nil // still exists once, then gone
	})
	if err != nil || calls != 2 {
		t.Fatalf("still exists then gone: got (err=%v, calls=%d), want (nil, 2)", err, calls)
	}

	calls = 0
	errLookup := errors.New("lookup failed")
	err = h.waitUntilCompleteInRegion("r", "1", true, func() (bool, error) {
		calls++
		return false, errLookup
	})
	if !errors.Is(err, errLookup) || calls != 3 {
		t.Fatalf("lookup errors: got (err=%v, calls=%d), want (lookup error, 3)", err, calls)
	}
}

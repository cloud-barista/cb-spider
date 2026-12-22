package resources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	"github.com/sirupsen/logrus"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/option"
)

// TestListNLBKeepsNLBWhoseTargetPoolFails checks that ListNLB keeps an NLB whose target pool
// cannot be read, with the forwarding rule fields and a LookupError, and skips a forwarding rule
// without a target pool.
func TestListNLBKeepsNLBWhoseTargetPoolFails(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	const nlbRule = `{"name":"nlb-1","IPAddress":"10.0.0.9","IPProtocol":"TCP","portRange":"80-80",` +
		`"loadBalancingScheme":"EXTERNAL","creationTimestamp":"2026-12-22T01:02:03.000-08:00",` +
		`"target":"https://x/projects/p/regions/r/targetPools/nlb-1"}`
	const proxyRule = `{"name":"ingress-1","IPAddress":"10.0.0.8","IPProtocol":"TCP","portRange":"443-443",` +
		`"loadBalancingScheme":"EXTERNAL","target":"https://x/projects/p/global/targetHttpsProxies/proxy-1"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/regions/r/forwardingRules"):
			_, _ = w.Write([]byte(`{"items":[` + nlbRule + `,` + proxyRule + `]}`))
		case strings.HasSuffix(p, "/regions/r/forwardingRules/nlb-1"):
			_, _ = w.Write([]byte(nlbRule))
		case strings.HasSuffix(p, "/regions/r/targetPools/nlb-1"):
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"code":500,"message":"backend error"}}`))
		default:
			t.Errorf("unexpected request %s", p)
			w.WriteHeader(http.StatusNotFound)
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

	list, err := handler.ListNLB()
	if err != nil {
		t.Fatalf("ListNLB failed: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d NLBs, want 1 (the target pool NLB only)", len(list))
	}
	nlb := list[0]
	if nlb.IId.SystemId != "nlb-1" || nlb.Type != "PUBLIC" || nlb.Scope != SCOPE_REGION || nlb.CreatedTime.IsZero() {
		t.Errorf("base fields = %+v, %q, %q, %v", nlb.IId, nlb.Type, nlb.Scope, nlb.CreatedTime)
	}
	if nlb.Listener.IP != "10.0.0.9" || nlb.Listener.Port != "80" {
		t.Errorf("listener = %s:%s, want 10.0.0.9:80", nlb.Listener.IP, nlb.Listener.Port)
	}
	lookupErr := ""
	for _, kv := range nlb.KeyValueList {
		if kv.Key == nlbLookupErrorKey {
			lookupErr = kv.Value
		}
	}
	if !strings.Contains(lookupErr, "failed to get the target pool (VM group) of NLB nlb-1") || !strings.Contains(lookupErr, "backend error") {
		t.Errorf("%s = %q, want the target pool error", nlbLookupErrorKey, lookupErr)
	}
}

// TestListNLBLeavesOutNLBBeingDeleted checks that ListNLB leaves out an NLB whose target pool
// is already gone (404), as DeleteNLB is removing it.
func TestListNLBLeavesOutNLBBeingDeleted(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	const nlbRule = `{"name":"nlb-1","IPAddress":"10.0.0.9","IPProtocol":"TCP","portRange":"80-80",` +
		`"loadBalancingScheme":"EXTERNAL","target":"https://x/projects/p/regions/r/targetPools/nlb-1"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/regions/r/forwardingRules"):
			_, _ = w.Write([]byte(`{"items":[` + nlbRule + `]}`))
		case strings.HasSuffix(p, "/regions/r/forwardingRules/nlb-1"):
			_, _ = w.Write([]byte(nlbRule))
		case strings.HasSuffix(p, "/regions/r/targetPools/nlb-1"):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":404,"message":"The resource 'targetPools/nlb-1' was not found"}}`))
		default:
			t.Errorf("unexpected request %s", p)
			w.WriteHeader(http.StatusNotFound)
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

	list, err := handler.ListNLB()
	if err != nil {
		t.Fatalf("ListNLB failed: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("got %d NLBs, want 0 (the NLB being deleted is left out)", len(list))
	}
}

// TestListNLBKeepsNLBWithDifferentlyNamedRule checks that ListNLB keeps an NLB whose forwarding
// rule is not named after its target pool: the forwarding rule lookup by the target pool name
// returns 404, but the target pool still exists, so the NLB is kept with a LookupError.
func TestListNLBKeepsNLBWithDifferentlyNamedRule(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	const rule = `{"name":"fr-other","IPAddress":"10.0.0.7","IPProtocol":"TCP","portRange":"80-80",` +
		`"loadBalancingScheme":"EXTERNAL","target":"https://x/projects/p/regions/r/targetPools/nlb-2"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/regions/r/forwardingRules"):
			_, _ = w.Write([]byte(`{"items":[` + rule + `]}`))
		case strings.HasSuffix(p, "/regions/r/targetPools/nlb-2"):
			_, _ = w.Write([]byte(`{"name":"nlb-2"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":404,"message":"not found"}}`))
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

	list, err := handler.ListNLB()
	if err != nil {
		t.Fatalf("ListNLB failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "nlb-2" {
		t.Fatalf("got %d NLBs, want nlb-2 kept", len(list))
	}
	hasLookupErr := false
	for _, kv := range list[0].KeyValueList {
		if kv.Key == nlbLookupErrorKey {
			hasLookupErr = true
		}
	}
	if !hasLookupErr {
		t.Errorf("want a %s on nlb-2", nlbLookupErrorKey)
	}
}

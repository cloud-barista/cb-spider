package resources

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	nhnsdk "github.com/cloud-barista/nhncloud-sdk-go"
)

// fakeNhnResponse is the answer of the fake NHN API for one request.
type fakeNhnResponse struct {
	status int
	body   string
}

// newFakeNhnClient returns a client whose requests are answered by route, which gets
// the request path with its query (e.g. "/vpcsubnets?vpc_id=vpc-1"). Unknown requests get 500.
func newFakeNhnClient(t *testing.T, route func(pathAndQuery string) (fakeNhnResponse, bool)) *nhnsdk.ServiceClient {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Path
		if r.URL.RawQuery != "" {
			key += "?" + r.URL.RawQuery
		}
		resp, ok := route(key)
		if !ok {
			resp = fakeNhnResponse{status: http.StatusInternalServerError, body: `{"error":"unexpected request"}`}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.status)
		if _, err := w.Write([]byte(resp.body)); err != nil {
			t.Errorf("failed to write the fake response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return &nhnsdk.ServiceClient{
		ProviderClient: &nhnsdk.ProviderClient{HTTPClient: *srv.Client()},
		Endpoint:       srv.URL + "/",
	}
}

func init() {
	InitLog() // the handlers write call logs
}

func lookupErrorOf(kvList []irs.KeyValue) string {
	for _, kv := range kvList {
		if kv.Key == "LookupError" {
			return kv.Value
		}
	}
	return ""
}

func TestListVPCKeepsVPCWhoseSubnetsFail(t *testing.T) {
	client := newFakeNhnClient(t, func(key string) (fakeNhnResponse, bool) {
		switch {
		case key == "/vpcs" || strings.HasPrefix(key, "/vpcs?"):
			return fakeNhnResponse{http.StatusOK, `{"vpcs":[{"id":"vpc-ok","name":"ok","cidrv4":"10.0.0.0/16"},{"id":"vpc-fail","name":"fail","cidrv4":"10.1.0.0/16"}]}`}, true
		case strings.Contains(key, "vpc-ok"):
			return fakeNhnResponse{http.StatusOK, `{"vpcsubnets":[{"id":"subnet-1","name":"subnet-1","cidr":"10.0.1.0/24"}]}`}, true
		}
		return fakeNhnResponse{}, false // the subnets of vpc-fail: 500
	})
	handler := &NhnCloudVPCHandler{
		RegionInfo:     idrv.RegionInfo{Region: "KR1"},
		CredentialInfo: idrv.CredentialInfo{TenantId: "tenant"},
		NetworkClient:  client,
	}

	list, err := handler.ListVPC()
	if err != nil {
		t.Fatalf("ListVPC failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d VPCs, want 2", len(list))
	}
	if list[0].IId.SystemId != "vpc-ok" || len(list[0].SubnetInfoList) != 1 || lookupErrorOf(list[0].KeyValueList) != "" {
		t.Errorf("vpc-ok: got %+v", list[0])
	}
	if list[1].IId.SystemId != "vpc-fail" || list[1].IId.NameId != "fail" || lookupErrorOf(list[1].KeyValueList) == "" {
		t.Errorf("vpc-fail: want it kept with LookupError, got %+v", list[1])
	}
}

func TestListSecurityKeepsFailedAndDropsGone(t *testing.T) {
	client := newFakeNhnClient(t, func(key string) (fakeNhnResponse, bool) {
		switch {
		case key == "/os-security-groups":
			return fakeNhnResponse{http.StatusOK, `{"security_groups":[{"id":"sg-ok","name":"ok"},{"id":"sg-fail","name":"fail"},{"id":"sg-gone","name":"gone"}]}`}, true
		case key == "/os-security-groups/sg-gone":
			return fakeNhnResponse{http.StatusNotFound, `{"itemNotFound":{"code":404}}`}, true
		case key == "/os-security-groups/sg-fail":
			return fakeNhnResponse{http.StatusOK, `{"security_group":{"id":"sg-fail","name":"fail"}}`}, true
		case strings.HasPrefix(key, "/security-group-rules") && strings.Contains(key, "sg-ok"):
			return fakeNhnResponse{http.StatusOK, `{"security_group_rules":[]}`}, true
		}
		return fakeNhnResponse{}, false // the rules of sg-fail and sg-gone: 500
	})
	handler := &NhnCloudSecurityHandler{RegionInfo: idrv.RegionInfo{Region: "KR1"}, VMClient: client, NetworkClient: client}

	list, err := handler.ListSecurity()
	if err != nil {
		t.Fatalf("ListSecurity failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d S/Gs, want 2 (sg-gone left out)", len(list))
	}
	if list[0].IId.SystemId != "sg-ok" || lookupErrorOf(list[0].KeyValueList) != "" {
		t.Errorf("sg-ok: got %+v", list[0])
	}
	if list[1].IId.SystemId != "sg-fail" || lookupErrorOf(list[1].KeyValueList) == "" {
		t.Errorf("sg-fail: want it kept with LookupError, got %+v", list[1])
	}
}

func TestListNLBDropsOnlyGoneNLB(t *testing.T) {
	client := newFakeNhnClient(t, func(key string) (fakeNhnResponse, bool) {
		switch key {
		case "/lbaas/loadbalancers":
			return fakeNhnResponse{http.StatusOK, `{"loadbalancers":[{"id":"lb-live","name":"live","vip_subnet_id":"subnet-x"},{"id":"lb-gone","name":"gone","vip_subnet_id":"subnet-x"}]}`}, true
		case "/lbaas/loadbalancers/lb-live":
			return fakeNhnResponse{http.StatusOK, `{"loadbalancer":{"id":"lb-live","name":"live","provisioning_status":"ACTIVE"}}`}, true
		case "/lbaas/loadbalancers/lb-gone":
			return fakeNhnResponse{http.StatusNotFound, `{"NeutronError":{"message":"not found"}}`}, true
		}
		return fakeNhnResponse{}, false // the VIP subnet and the rest: 500
	})
	handler := &NhnCloudNLBHandler{RegionInfo: idrv.RegionInfo{Region: "KR1"}, NetworkClient: client, VMClient: client}

	list, err := handler.ListNLB()
	if err != nil {
		t.Fatalf("ListNLB failed: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d NLBs, want 1 (lb-gone left out)", len(list))
	}
	if list[0].IId.SystemId != "lb-live" || lookupErrorOf(list[0].KeyValueList) == "" {
		t.Errorf("lb-live: want it kept with LookupError, got %+v", list[0])
	}
}

// A part lookup that fails for a reason other than not found is reported on the NLB as one
// LookupError entry; an NLB without a listener only has the listener parts empty.
func TestListNLBReportsFailedPartLookups(t *testing.T) {
	client := newFakeNhnClient(t, func(key string) (fakeNhnResponse, bool) {
		switch {
		case key == "/lbaas/loadbalancers":
			return fakeNhnResponse{http.StatusOK, `{"loadbalancers":[{"id":"lb-a","name":"a","vip_subnet_id":"subnet-x","listeners":[{"id":"lis-1"}]},{"id":"lb-b","name":"b","vip_subnet_id":"subnet-x"}]}`}, true
		case key == "/lbaas/loadbalancers/lb-a":
			return fakeNhnResponse{http.StatusOK, `{"loadbalancer":{"id":"lb-a","name":"a","provisioning_status":"ACTIVE","listeners":[{"id":"lis-1"}]}}`}, true
		case key == "/lbaas/loadbalancers/lb-b":
			return fakeNhnResponse{http.StatusOK, `{"loadbalancer":{"id":"lb-b","name":"b","provisioning_status":"ACTIVE"}}`}, true
		case strings.Contains(key, "subnet"):
			return fakeNhnResponse{http.StatusNotFound, `{"NeutronError":{"message":"not found"}}`}, true
		}
		return fakeNhnResponse{}, false // the listener lis-1: 500
	})
	handler := &NhnCloudNLBHandler{RegionInfo: idrv.RegionInfo{Region: "KR1"}, NetworkClient: client, VMClient: client}

	list, err := handler.ListNLB()
	if err != nil {
		t.Fatalf("ListNLB failed: %v", err)
	}
	got := map[string]*irs.NLBInfo{}
	for _, info := range list {
		got[info.IId.SystemId] = info
	}
	a, b := got["lb-a"], got["lb-b"]
	if a == nil || b == nil {
		t.Fatalf("want lb-a and lb-b listed, got %+v", list)
	}
	count := 0
	for _, kv := range a.KeyValueList {
		if kv.Key == "LookupError" {
			count++
		}
	}
	if count != 1 || !strings.Contains(lookupErrorOf(a.KeyValueList), "failed to get the listener") {
		t.Errorf("lb-a: want one LookupError naming the listener, got %+v", a.KeyValueList)
	}
	if msg := lookupErrorOf(b.KeyValueList); msg != "" {
		t.Errorf("lb-b has no listener: want no LookupError, got %q", msg)
	}
}

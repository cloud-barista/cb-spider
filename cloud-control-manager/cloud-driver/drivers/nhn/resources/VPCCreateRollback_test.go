package resources

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	nhnsdk "github.com/cloud-barista/nhncloud-sdk-go"
)

// fakeNhnVPCAPI is a stateful fake of the NHN network API calls that CreateVPC and its rollback make.
type fakeNhnVPCAPI struct {
	attachStatus      int  // status of PUT .../attach_gateway
	attachTakesEffect bool // the gateway is attached even when attachStatus is an error
	subnetCreateOK    int  // number of subnet creates that succeed; the next ones fail
	vpcDeleteStatus   int  // status of DELETE /vpcs/vpc-new

	mu         sync.Mutex
	calls      map[string]int // "METHOD /path" -> count
	vpcExists  bool
	igwExists  bool
	attachedGW string // the gateway attached to the default routing table rt-1
	subnets    []string
}

func (f *fakeNhnVPCAPI) count(call string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[call]
}

func (f *fakeNhnVPCAPI) vpcJSON() string {
	return fmt.Sprintf(`{"vpc":{"id":"vpc-new","name":"vpc1","cidrv4":"10.0.0.0/16","state":"available",`+
		`"routingtables":[{"id":"rt-1","default_table":true,"gateway_id":%q}]}}`, f.attachedGW)
}

func (f *fakeNhnVPCAPI) igwJSON() string {
	rtID := "null"
	if f.attachedGW != "" {
		rtID = `"rt-1"`
	}
	return fmt.Sprintf(`{"internetgateway":{"id":"igw-new","name":"GW_for_Default_RT","state":"unavailable",`+
		`"migrate_status":"none","routingtable_id":%s}}`, rtID)
}

func (f *fakeNhnVPCAPI) rtJSON() string {
	return fmt.Sprintf(`{"routingtable":{"id":"rt-1","name":"rt-1","default_table":true,"gateway_id":%q}}`, f.attachedGW)
}

func (f *fakeNhnVPCAPI) serve(r *http.Request) (int, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[r.Method+" "+r.URL.Path]++

	notFound := `{"error":"not found"}`
	switch r.Method + " " + r.URL.Path {
	case "POST /vpcs":
		f.vpcExists = true
		return http.StatusCreated, `{"vpc":{"id":"vpc-new","name":"vpc1","cidrv4":"10.0.0.0/16","state":"available"}}`
	case "GET /vpcs": // the external network
		return http.StatusOK, `{"vpcs":[{"id":"ext-net","name":"Public Network","router:external":true}]}`
	case "GET /vpcs/vpc-new":
		if !f.vpcExists {
			return http.StatusNotFound, notFound
		}
		return http.StatusOK, f.vpcJSON()
	case "DELETE /vpcs/vpc-new":
		if f.vpcDeleteStatus != http.StatusNoContent {
			return f.vpcDeleteStatus, `{"error":"vpc delete refused"}`
		}
		f.vpcExists = false
		return http.StatusNoContent, ""
	case "GET /vpcsubnets":
		var items []string
		for _, id := range f.subnets {
			items = append(items, fmt.Sprintf(`{"id":%q,"name":%q,"vpc_id":"vpc-new"}`, id, id))
		}
		return http.StatusOK, `{"vpcsubnets":[` + strings.Join(items, ",") + `]}`
	case "POST /vpcsubnets":
		if len(f.subnets) >= f.subnetCreateOK {
			return http.StatusBadRequest, `{"error":"subnet create refused"}`
		}
		id := fmt.Sprintf("sub-%d", len(f.subnets)+1)
		f.subnets = append(f.subnets, id)
		return http.StatusCreated, fmt.Sprintf(`{"vpcsubnet":{"id":%q,"name":%q,"vpc_id":"vpc-new","cidr":"10.0.1.0/24"}}`, id, id)
	case "GET /internetgateways": // the gateways of rt-1
		if f.attachedGW == "" {
			return http.StatusOK, `{"internetgateways":[]}`
		}
		return http.StatusOK, `{"internetgateways":[` + strings.TrimSuffix(strings.TrimPrefix(f.igwJSON(), `{"internetgateway":`), "}") + `]}`
	case "POST /internetgateways":
		f.igwExists = true
		return http.StatusCreated, `{"internetgateway":{"id":"igw-new","name":"GW_for_Default_RT","state":"creating","migrate_status":"none"}}`
	case "GET /internetgateways/igw-new":
		if !f.igwExists {
			return http.StatusNotFound, notFound
		}
		return http.StatusOK, f.igwJSON()
	case "DELETE /internetgateways/igw-new":
		if f.attachedGW != "" {
			return http.StatusConflict, `{"error":"gateway in use"}`
		}
		f.igwExists = false
		return http.StatusNoContent, ""
	case "GET /routingtables/rt-1":
		return http.StatusOK, f.rtJSON()
	case "PUT /routingtables/rt-1/attach_gateway":
		if f.attachStatus == http.StatusOK || f.attachTakesEffect {
			f.attachedGW = "igw-new"
		}
		if f.attachStatus != http.StatusOK {
			return f.attachStatus, `{"error":"internal server error"}`
		}
		return http.StatusOK, f.rtJSON()
	case "PUT /routingtables/rt-1/detach_gateway":
		f.attachedGW = ""
		return http.StatusOK, f.rtJSON()
	}
	if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/vpcsubnets/") {
		id := strings.TrimPrefix(r.URL.Path, "/vpcsubnets/")
		return http.StatusOK, fmt.Sprintf(`{"vpcsubnet":{"id":%q,"name":%q,"vpc_id":"vpc-new","cidr":"10.0.1.0/24"}}`, id, id)
	}
	if r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/vpcsubnets/") {
		id := strings.TrimPrefix(r.URL.Path, "/vpcsubnets/")
		for i, s := range f.subnets {
			if s == id {
				f.subnets = append(f.subnets[:i], f.subnets[i+1:]...)
				return http.StatusNoContent, ""
			}
		}
		return http.StatusNotFound, notFound
	}
	return http.StatusInternalServerError, `{"error":"unexpected request"}`
}

func newFakeNhnVPCHandler(t *testing.T, f *fakeNhnVPCAPI) *NhnCloudVPCHandler {
	f.calls = map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status, body := f.serve(r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if _, err := w.Write([]byte(body)); err != nil {
			t.Errorf("failed to write the fake response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	client := &nhnsdk.ServiceClient{
		ProviderClient: &nhnsdk.ProviderClient{HTTPClient: *srv.Client()},
		Endpoint:       srv.URL + "/",
	}
	return &NhnCloudVPCHandler{
		RegionInfo:     idrv.RegionInfo{Region: "KR1"},
		CredentialInfo: idrv.CredentialInfo{TenantId: "tenant"},
		NetworkClient:  client,
	}
}

// A failure after the VPC was created must delete the created Internet Gateway, subnets and VPC,
// and return the original error, with any rollback failure added.
func TestCreateVPCRollsBackOnFailure(t *testing.T) {
	saved := vpcRollbackSubnetDeleteInterval
	vpcRollbackSubnetDeleteInterval = 0
	defer func() { vpcRollbackSubnetDeleteInterval = saved }()

	twoSubnets := []irs.SubnetInfo{
		{IId: irs.IID{NameId: "subnet1"}, IPv4_CIDR: "10.0.1.0/24"},
		{IId: irs.IID{NameId: "subnet2"}, IPv4_CIDR: "10.0.2.0/24"},
	}
	for _, tc := range []struct {
		name           string
		api            *fakeNhnVPCAPI
		subnets        []irs.SubnetInfo
		wantErr        string // part of the original error
		wantRollback   bool   // a rollback failure is reported
		wantDetach     int
		wantIGWDelete  int
		wantSubnetDel  int
		wantVPCDelete  int
		wantVPCRemains bool
	}{
		{
			name:          "attach fails",
			api:           &fakeNhnVPCAPI{attachStatus: http.StatusInternalServerError, subnetCreateOK: 2, vpcDeleteStatus: http.StatusNoContent},
			subnets:       twoSubnets,
			wantErr:       "Failed to Attache the Internet Gateway",
			wantIGWDelete: 1,
			wantVPCDelete: 1,
		},
		{
			name:          "attach fails but takes effect",
			api:           &fakeNhnVPCAPI{attachStatus: http.StatusInternalServerError, attachTakesEffect: true, subnetCreateOK: 2, vpcDeleteStatus: http.StatusNoContent},
			subnets:       twoSubnets,
			wantErr:       "Failed to Attache the Internet Gateway",
			wantDetach:    1,
			wantIGWDelete: 1, // left while attached, then deleted by the VPC rollback
			wantVPCDelete: 1,
		},
		{
			name:          "subnet create fails",
			api:           &fakeNhnVPCAPI{attachStatus: http.StatusOK, subnetCreateOK: 1, vpcDeleteStatus: http.StatusNoContent},
			subnets:       twoSubnets,
			wantErr:       "Failed to Createt New Subnet",
			wantDetach:    1,
			wantIGWDelete: 1,
			wantSubnetDel: 1,
			wantVPCDelete: 1,
		},
		{
			name:           "VPC delete fails",
			api:            &fakeNhnVPCAPI{attachStatus: http.StatusInternalServerError, subnetCreateOK: 2, vpcDeleteStatus: http.StatusConflict},
			subnets:        twoSubnets,
			wantErr:        "Failed to Attache the Internet Gateway",
			wantRollback:   true,
			wantIGWDelete:  1,
			wantVPCDelete:  1,
			wantVPCRemains: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := tc.api
			handler := newFakeNhnVPCHandler(t, api)

			_, err := handler.CreateVPC(irs.VPCReqInfo{IId: irs.IID{NameId: "vpc1"}, IPv4_CIDR: "10.0.0.0/16", SubnetInfoList: tc.subnets})
			if err == nil {
				t.Fatal("CreateVPC succeeded, want an error")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not keep the original error %q", err, tc.wantErr)
			}
			if got := strings.Contains(err.Error(), "rollback failed"); got != tc.wantRollback {
				t.Errorf("error %q: rollback failure reported = %v, want %v", err, got, tc.wantRollback)
			}
			for call, want := range map[string]int{
				"PUT /routingtables/rt-1/detach_gateway": tc.wantDetach,
				"DELETE /internetgateways/igw-new":       tc.wantIGWDelete,
				"DELETE /vpcs/vpc-new":                   tc.wantVPCDelete,
			} {
				if got := api.count(call); got != want {
					t.Errorf("%s called %d times, want %d", call, got, want)
				}
			}
			api.mu.Lock()
			defer api.mu.Unlock()
			subnetDeletes := 0
			for call, n := range api.calls {
				if strings.HasPrefix(call, "DELETE /vpcsubnets/") {
					subnetDeletes += n
				}
			}
			if subnetDeletes != tc.wantSubnetDel {
				t.Errorf("subnets deleted %d times, want %d", subnetDeletes, tc.wantSubnetDel)
			}
			if api.igwExists || api.attachedGW != "" || len(api.subnets) != 0 || api.vpcExists != tc.wantVPCRemains {
				t.Errorf("left over: igw=%v attached=%q subnets=%v vpc=%v (want vpc=%v)",
					api.igwExists, api.attachedGW, api.subnets, api.vpcExists, tc.wantVPCRemains)
			}
		})
	}
}

// A successful CreateVPC must not delete anything.
func TestCreateVPCSucceedsWithoutRollback(t *testing.T) {
	api := fakeNhnVPCAPI{attachStatus: http.StatusOK, subnetCreateOK: 1, vpcDeleteStatus: http.StatusNoContent}
	handler := newFakeNhnVPCHandler(t, &api)

	info, err := handler.CreateVPC(irs.VPCReqInfo{
		IId:            irs.IID{NameId: "vpc1"},
		IPv4_CIDR:      "10.0.0.0/16",
		SubnetInfoList: []irs.SubnetInfo{{IId: irs.IID{NameId: "subnet1"}, IPv4_CIDR: "10.0.1.0/24"}},
	})
	if err != nil {
		t.Fatalf("CreateVPC failed: %v", err)
	}
	if info.IId.SystemId != "vpc-new" || len(info.SubnetInfoList) != 1 {
		t.Errorf("got %+v", info)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	for call, n := range api.calls {
		if strings.HasPrefix(call, "DELETE ") || strings.Contains(call, "detach_gateway") {
			t.Errorf("unexpected %s (%d times)", call, n)
		}
	}
	if !api.igwExists || api.attachedGW != "igw-new" {
		t.Errorf("gateway igw=%v attached=%q, want created and attached", api.igwExists, api.attachedGW)
	}
}

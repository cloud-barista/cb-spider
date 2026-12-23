package resources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/globalsearchv2"
	"github.com/IBM/platform-services-go-sdk/resourcecontrollerv2"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ibm/utils/kubernetesserviceapiv1"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// newFakeIbmServices returns VPC and Global Search clients that talk to the given handler.
func newFakeIbmServices(t *testing.T, handler http.HandlerFunc) (*vpcv1.VpcV1, *globalsearchv2.GlobalSearchV2) {
	t.Helper()
	InitLog()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	vpcService, err := vpcv1.NewVpcV1(&vpcv1.VpcV1Options{URL: server.URL, Authenticator: &core.NoAuthAuthenticator{}})
	if err != nil {
		t.Fatal(err)
	}
	searchService, err := globalsearchv2.NewGlobalSearchV2(&globalsearchv2.GlobalSearchV2Options{URL: server.URL, Authenticator: &core.NoAuthAuthenticator{}})
	if err != nil {
		t.Fatal(err)
	}
	return vpcService, searchService
}

func writeIbmJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write([]byte(body)); err != nil {
		return
	}
}

func lookupErrorOf(kvs []irs.KeyValue) string {
	for _, kv := range kvs {
		if kv.Key == "LookupError" {
			return kv.Value
		}
	}
	return ""
}

func TestListVPCKeepsVPCWhoseSubnetsFail(t *testing.T) {
	vpcService, searchService := newFakeIbmServices(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/vpcs"):
			writeIbmJSON(w, http.StatusOK, `{"vpcs":[{"id":"r006-vpc-1","name":"vpc-1","crn":"crn:v1:vpc-1"}],"limit":50}`)
		case strings.HasSuffix(r.URL.Path, "/subnets"):
			writeIbmJSON(w, http.StatusInternalServerError, `{"errors":[{"code":"internal_error","message":"temporary failure"}]}`)
		case strings.HasSuffix(r.URL.Path, "/resources/search"):
			writeIbmJSON(w, http.StatusOK, `{"items":[]}`)
		default:
			http.NotFound(w, r)
		}
	})
	handler := &IbmVPCHandler{
		Region:        idrv.RegionInfo{Region: "us-east"},
		VpcService:    vpcService,
		SearchService: searchService,
		Ctx:           context.Background(),
	}

	list, err := handler.ListVPC()
	if err != nil {
		t.Fatalf("ListVPC() error = %v, want the VPC kept", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "r006-vpc-1" || list[0].IId.NameId != "vpc-1" {
		t.Fatalf("ListVPC() = %+v, want vpc-1", list)
	}
	if lookupErrorOf(list[0].KeyValueList) == "" {
		t.Errorf("ListVPC() item has no LookupError: %+v", list[0].KeyValueList)
	}
}

func TestSetSecurityGroupInfoKeepsBaseFieldsWhenRulesFail(t *testing.T) {
	InitLog()
	handler := &IbmSecurityHandler{Region: idrv.RegionInfo{Region: "us-east"}, Ctx: context.Background()}
	// A rule without a protocol cannot be converted. ListSecurity keeps the group with these
	// base fields and the error as its LookupError.
	info, err := handler.setSecurityGroupInfo(vpcv1.SecurityGroup{
		ID:    core.StringPtr("r006-sg-2"),
		Name:  core.StringPtr("sg-2"),
		VPC:   &vpcv1.VPCReference{ID: core.StringPtr("r006-vpc-1"), Name: core.StringPtr("vpc-1")},
		Rules: []vpcv1.SecurityGroupRuleIntf{&vpcv1.SecurityGroupRule{ID: core.StringPtr("rule-1"), Direction: core.StringPtr("inbound")}},
	})
	if err == nil {
		t.Fatal("setSecurityGroupInfo() error = nil, want the rule conversion error")
	}
	if info.IId.NameId != "sg-2" || info.IId.SystemId != "r006-sg-2" || info.VpcIID.SystemId != "r006-vpc-1" {
		t.Errorf("base fields: got %+v / %+v", info.IId, info.VpcIID)
	}
	if len(info.KeyValueList) == 0 {
		t.Error("KeyValueList is empty, want the fields of the list response")
	}

	// A group from the list may miss its VPC reference; it must not panic.
	if _, err := handler.setSecurityGroupInfo(vpcv1.SecurityGroup{
		ID:    core.StringPtr("r006-sg-3"),
		Rules: []vpcv1.SecurityGroupRuleIntf{&vpcv1.SecurityGroupRule{ID: core.StringPtr("rule-2")}},
	}); err == nil {
		t.Error("setSecurityGroupInfo() without a VPC: error = nil, want the rule conversion error")
	}
}

func TestListMyImageSkipsGroupWithoutBootSnapshot(t *testing.T) {
	vpcService, searchService := newFakeIbmServices(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/snapshots"):
			// img-2 has only a data snapshot: its boot snapshot is gone.
			writeIbmJSON(w, http.StatusOK, `{"snapshots":[
				{"id":"r006-snap-1","name":"img-1-dev-vda","crn":"crn:v1:snap-1","bootable":true,"lifecycle_state":"stable",
				 "created_at":"2026-12-23T00:00:00Z","user_tags":["cb-source-vm-id:vm-1"],"source_volume":{"id":"vol-1"}},
				{"id":"r006-snap-2","name":"img-2-dev-vdb","crn":"crn:v1:snap-2","bootable":false,"lifecycle_state":"stable",
				 "created_at":"2026-12-23T00:00:00Z","source_volume":{"id":"vol-2"}}
			],"limit":100}`)
		case strings.HasSuffix(r.URL.Path, "/resources/search"):
			writeIbmJSON(w, http.StatusOK, `{"items":[]}`)
		default:
			http.NotFound(w, r)
		}
	})
	handler := &IbmMyImageHandler{
		Region:        idrv.RegionInfo{Region: "us-east"},
		VpcService:    vpcService,
		SearchService: searchService,
		Ctx:           context.Background(),
	}

	list, err := handler.ListMyImage()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "r006-snap-1" {
		t.Errorf("ListMyImage() = %+v, want only img-1", list)
	}

	iids, err := handler.ListIID()
	if err != nil {
		t.Fatal(err)
	}
	if len(iids) != 1 || iids[0].SystemId != "r006-snap-1" {
		t.Errorf("ListIID() = %+v, want only img-1", iids)
	}
}

func TestListRDBMSKeepsFailedAndDropsGone(t *testing.T) {
	InitLog()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/resource_instances") && r.URL.Query().Get("resource_id") == ibmServiceIDMySQL:
			// No CRN, so reading the Cloud Databases details fails for both instances.
			writeIbmJSON(w, http.StatusOK, `{"rows_count":2,"resources":[
				{"guid":"db-gone","name":"db-gone","state":"active"},
				{"guid":"db-live","name":"db-live","state":"active"}
			]}`)
		case strings.HasSuffix(r.URL.Path, "/resource_instances"):
			writeIbmJSON(w, http.StatusOK, `{"rows_count":0,"resources":[]}`)
		case strings.HasSuffix(r.URL.Path, "/resource_instances/db-gone"):
			writeIbmJSON(w, http.StatusNotFound, `{"message":"not found"}`)
		case strings.HasSuffix(r.URL.Path, "/resource_instances/db-live"):
			writeIbmJSON(w, http.StatusOK, `{"guid":"db-live","name":"db-live","state":"active"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	controller, err := resourcecontrollerv2.NewResourceControllerV2(&resourcecontrollerv2.ResourceControllerV2Options{URL: server.URL, Authenticator: &core.NoAuthAuthenticator{}})
	if err != nil {
		t.Fatal(err)
	}
	handler := &IbmRDBMSHandler{Region: idrv.RegionInfo{Region: "us-east"}, Ctx: context.Background(), ResourceController: controller}

	list, err := handler.ListRDBMS()
	if err != nil {
		t.Fatalf("ListRDBMS() error = %v, want the live instance kept", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "db-live" {
		t.Fatalf("ListRDBMS() = %+v, want only db-live", list)
	}
	if lookupErrorOf(list[0].KeyValueList) == "" {
		t.Errorf("db-live has no LookupError: %+v", list[0].KeyValueList)
	}
}

func TestClusterListIIDSkipsDeletedCluster(t *testing.T) {
	InitLog()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/v2/vpc/getClusters") {
			writeIbmJSON(w, http.StatusOK, `[
				{"id":"c-live","name":"live","state":"normal"},
				{"id":"c-deleting","name":"deleting","state":"deleting"},
				{"id":"c-deleted","name":"deleted","state":"deleted"}
			]`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	clusterService, err := kubernetesserviceapiv1.NewKubernetesServiceApiV1(&kubernetesserviceapiv1.KubernetesServiceApiV1Options{URL: server.URL, Authenticator: &core.NoAuthAuthenticator{}})
	if err != nil {
		t.Fatal(err)
	}
	savedGroupID := defaultResourceGroupId
	defaultResourceGroupId = "rg-test"
	t.Cleanup(func() { defaultResourceGroupId = savedGroupID })
	handler := &IbmClusterHandler{Region: idrv.RegionInfo{Region: "us-east"}, Ctx: context.Background(), ClusterService: clusterService}

	iids, err := handler.ListIID()
	if err != nil {
		t.Fatal(err)
	}
	// A deleting cluster still exists and is kept; a deleted one is left out.
	if len(iids) != 2 || iids[0].SystemId != "c-live" || iids[1].SystemId != "c-deleting" {
		t.Errorf("ListIID() = %+v, want c-live and c-deleting", iids)
	}
}

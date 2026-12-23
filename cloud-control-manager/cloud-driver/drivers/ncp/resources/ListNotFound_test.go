package resources

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ncloud "github.com/NaverCloudPlatform/ncloud-sdk-go-v2/ncloud"
	vlb "github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vloadbalancer"
	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vserver"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// fakeNcpAPI answers NCP API calls by the last path element. The handler gets the request
// text (query and body), so that a lookup by ID can be told apart from a full list.
func fakeNcpAPI(t *testing.T, routes map[string]func(req string) (int, string)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		op := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		route, ok := routes[op]
		if !ok {
			t.Errorf("unexpected call: %s", op)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		code, resp := route(r.URL.RawQuery + "&" + string(body))
		// The SDK cuts the outer wrapper object one byte early and so expects a blank after
		// the wrapper key, as NCP sends it.
		resp = strings.Replace(resp, `":{`, `": {`, 1)
		w.WriteHeader(code)
		if _, err := io.WriteString(w, resp); err != nil {
			t.Errorf("failed to write the response: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func fakeNcpConfig(basePath string) *ncloud.Configuration {
	return &ncloud.Configuration{
		BasePath:      basePath,
		DefaultHeader: map[string]string{},
		APIKey:        &ncloud.APIKey{AccessKey: "test", SecretKey: "test"},
	}
}

func kvValue(kvs []irs.KeyValue, key string) string {
	for _, kv := range kvs {
		if kv.Key == key {
			return kv.Value
		}
	}
	return ""
}

const ncpTestServerError = `{"responseError":{"returnCode":"500","returnMessage":"internal error"}}`

func TestNcpListVMKeepsFailedAndCreatingAndDropsGone(t *testing.T) {
	srv := fakeNcpAPI(t, map[string]func(string) (int, string){
		"getServerInstanceList": func(req string) (int, string) {
			if strings.Contains(req, "vm-gone") {
				return 200, `{"getServerInstanceListResponse":{"totalRows":0,"serverInstanceList":[]}}`
			}
			if strings.Contains(req, "vm-bad") {
				return 200, `{"getServerInstanceListResponse":{"totalRows":1,"serverInstanceList":[{"serverInstanceNo":"vm-bad","serverName":"bad","createDate":"x"}]}}`
			}
			return 200, `{"getServerInstanceListResponse":{"totalRows":3,"serverInstanceList":[
				{"serverInstanceNo":"vm-new","serverName":"new","serverInstanceStatusName":"init","createDate":"2026-01-02T03:04:05+0900","regionCode":"KR","zoneCode":"KR-1","vpcNo":"v1","subnetNo":"s1"},
				{"serverInstanceNo":"vm-bad","serverName":"bad","createDate":"x","vpcNo":"v1","subnetNo":"s1"},
				{"serverInstanceNo":"vm-gone","serverName":"gone","createDate":"x"}]}}`
		},
		"getNetworkInterfaceList": func(string) (int, string) {
			return 200, `{"getNetworkInterfaceListResponse":{"totalRows":0,"networkInterfaceList":[]}}`
		},
		"getBlockStorageInstanceList": func(string) (int, string) {
			return 200, `{"getBlockStorageInstanceListResponse":{"totalRows":0,"blockStorageInstanceList":[]}}`
		},
	})
	handler := NcpVpcVMHandler{
		RegionInfo: idrv.RegionInfo{Region: "KR", Zone: "KR-1"},
		VMClient:   vserver.NewAPIClient(fakeNcpConfig(srv.URL)),
	}

	list, err := handler.ListVM()
	if err != nil {
		t.Fatalf("ListVM failed: %v", err)
	}
	got := map[string]*irs.VMInfo{}
	for _, vm := range list {
		got[vm.IId.SystemId] = vm
	}
	if len(got) != 2 || got["vm-new"] == nil || got["vm-bad"] == nil {
		t.Fatalf("expected vm-new and vm-bad, got %v", got)
	}
	if kvValue(got["vm-new"].KeyValueList, vmLookupErrorKey) != "" {
		t.Errorf("vm-new should have no LookupError: %v", got["vm-new"].KeyValueList)
	}
	bad := got["vm-bad"]
	if bad.IId.NameId != "bad" || bad.VpcIID.SystemId != "v1" || kvValue(bad.KeyValueList, vmLookupErrorKey) == "" {
		t.Errorf("vm-bad should keep base fields and a LookupError: %+v", bad)
	}
}

func TestNcpListSecurityKeepsGroupWhoseRulesFail(t *testing.T) {
	srv := fakeNcpAPI(t, map[string]func(string) (int, string){
		"getAccessControlGroupList": func(req string) (int, string) {
			if strings.Contains(req, "sg-gone") {
				return 200, `{"getAccessControlGroupListResponse":{"totalRows":0,"accessControlGroupList":[]}}`
			}
			if strings.Contains(req, "sg-fail") {
				return 200, `{"getAccessControlGroupListResponse":{"totalRows":1,"accessControlGroupList":[{"accessControlGroupNo":"sg-fail"}]}}`
			}
			return 200, `{"getAccessControlGroupListResponse":{"totalRows":3,"accessControlGroupList":[
				{"accessControlGroupNo":"sg-ok","accessControlGroupName":"ok","vpcNo":"v1"},
				{"accessControlGroupNo":"sg-fail","accessControlGroupName":"fail","vpcNo":"v1"},
				{"accessControlGroupNo":"sg-gone","accessControlGroupName":"gone","vpcNo":"v1"}]}}`
		},
		"getAccessControlGroupRuleList": func(req string) (int, string) {
			if strings.Contains(req, "sg-ok") {
				return 200, `{"getAccessControlGroupRuleListResponse":{"totalRows":0,"accessControlGroupRuleList":[]}}`
			}
			return 500, ncpTestServerError
		},
	})
	handler := NcpVpcSecurityHandler{
		RegionInfo: idrv.RegionInfo{Region: "KR"},
		VMClient:   vserver.NewAPIClient(fakeNcpConfig(srv.URL)),
	}

	list, err := handler.ListSecurity()
	if err != nil {
		t.Fatalf("ListSecurity failed: %v", err)
	}
	got := map[string]*irs.SecurityInfo{}
	for _, sg := range list {
		got[sg.IId.SystemId] = sg
	}
	if len(got) != 2 || got["sg-ok"] == nil || got["sg-fail"] == nil {
		t.Fatalf("expected sg-ok and sg-fail, got %v", got)
	}
	fail := got["sg-fail"]
	if fail.IId.NameId != "fail" || fail.VpcIID.SystemId != "v1" || kvValue(fail.KeyValueList, securityLookupErrorKey) == "" {
		t.Errorf("sg-fail should keep base fields and a LookupError: %+v", fail)
	}
}

func TestNcpListNLBKeepsFailedAndDropsGone(t *testing.T) {
	srv := fakeNcpAPI(t, map[string]func(string) (int, string){
		"getLoadBalancerInstanceList": func(string) (int, string) {
			return 200, `{"getLoadBalancerInstanceListResponse":{"totalRows":2,"loadBalancerInstanceList":[
				{"loadBalancerInstanceNo":"lb-fail","loadBalancerName":"fail","vpcNo":"v1","createDate":"x","loadBalancerNetworkType":{"code":"PRIVATE","codeName":"PRIVATE"}},
				{"loadBalancerInstanceNo":"lb-gone","loadBalancerName":"gone","vpcNo":"v1","createDate":"x"}]}}`
		},
		"getLoadBalancerInstanceDetail": func(req string) (int, string) {
			if strings.Contains(req, "lb-gone") {
				return 200, `{"getLoadBalancerInstanceDetailResponse":{"totalRows":0,"loadBalancerInstanceList":[]}}`
			}
			return 200, `{"getLoadBalancerInstanceDetailResponse":{"totalRows":1,"loadBalancerInstanceList":[{"loadBalancerInstanceNo":"lb-fail"}]}}`
		},
	})
	handler := NcpVpcNLBHandler{
		RegionInfo: idrv.RegionInfo{Region: "KR"},
		VLBClient:  vlb.NewAPIClient(fakeNcpConfig(srv.URL)),
	}

	list, err := handler.ListNLB()
	if err != nil {
		t.Fatalf("ListNLB failed: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected only lb-fail, got %d items", len(list))
	}
	nlb := list[0]
	if nlb.IId.SystemId != "lb-fail" || nlb.IId.NameId != "fail" || nlb.VpcIID.SystemId != "v1" || nlb.Type != "INTERNAL" {
		t.Errorf("lb-fail should keep its base fields: %+v", nlb)
	}
	if kvValue(nlb.KeyValueList, nlbLookupErrorKey) == "" {
		t.Errorf("lb-fail should have a LookupError: %v", nlb.KeyValueList)
	}
}

func TestNcpListDiskKeepsDiskWithoutSize(t *testing.T) {
	srv := fakeNcpAPI(t, map[string]func(string) (int, string){
		"getBlockStorageInstanceList": func(string) (int, string) {
			return 200, `{"getBlockStorageInstanceListResponse":{"totalRows":1,"blockStorageInstanceList":[
				{"blockStorageInstanceNo":"d1","blockStorageName":"disk1","zoneCode":"KR-1","blockStorageInstanceStatusName":"creating","createDate":"2026-01-02T03:04:05+0900"}]}}`
		},
	})
	handler := NcpVpcDiskHandler{
		RegionInfo: idrv.RegionInfo{Region: "KR"},
		VMClient:   vserver.NewAPIClient(fakeNcpConfig(srv.URL)),
	}

	list, err := handler.ListDisk()
	if err != nil {
		t.Fatalf("ListDisk failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.NameId != "disk1" || list[0].Status != irs.DiskCreating {
		t.Fatalf("expected disk1 in the Creating status, got %+v", list)
	}
	if kvValue(list[0].KeyValueList, diskLookupErrorKey) == "" {
		t.Errorf("disk1 should have a LookupError: %v", list[0].KeyValueList)
	}
}

// A failed NIC lookup is reported in the LookupError entry instead of leaving the NICs and
// security groups silently empty.
func TestNcpListVMReportsFailedNICLookup(t *testing.T) {
	srv := fakeNcpAPI(t, map[string]func(string) (int, string){
		"getServerInstanceList": func(string) (int, string) {
			return 200, `{"getServerInstanceListResponse":{"totalRows":1,"serverInstanceList":[
				{"serverInstanceNo":"vm-1","serverName":"vm1","serverInstanceStatusName":"running","createDate":"2026-01-02T03:04:05+0900","regionCode":"KR","zoneCode":"KR-1","vpcNo":"v1","subnetNo":"s1"}]}}`
		},
		"getNetworkInterfaceList": func(string) (int, string) {
			return 500, ncpTestServerError
		},
		"getBlockStorageInstanceList": func(string) (int, string) {
			return 200, `{"getBlockStorageInstanceListResponse":{"totalRows":0,"blockStorageInstanceList":[]}}`
		},
	})
	handler := NcpVpcVMHandler{
		RegionInfo: idrv.RegionInfo{Region: "KR", Zone: "KR-1"},
		VMClient:   vserver.NewAPIClient(fakeNcpConfig(srv.URL)),
	}

	list, err := handler.ListVM()
	if err != nil {
		t.Fatalf("ListVM failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "vm-1" {
		t.Fatalf("expected vm-1, got %+v", list)
	}
	if msg := kvValue(list[0].KeyValueList, vmLookupErrorKey); !strings.Contains(msg, "network interfaces") {
		t.Errorf("LookupError = %q, want the failed NIC lookup", msg)
	}
}

// During a size change NCP reports 'changingSpec': the disk info keeps its previous status, while
// convertDiskStatus still reports Unknown so that waitForDiskResize keeps waiting.
func TestNcpDiskStatusDuringResize(t *testing.T) {
	attached := &vserver.BlockStorageInstance{BlockStorageInstanceStatusName: ncloud.String("changingSpec"), ServerInstanceNo: ncloud.String("1001")}
	detached := &vserver.BlockStorageInstance{BlockStorageInstanceStatusName: ncloud.String("changingSpec")}
	if got := ncpDiskStatusOf(attached); got != irs.DiskAttached {
		t.Errorf("attached disk during resize = %s, want %s", got, irs.DiskAttached)
	}
	if got := ncpDiskStatusOf(detached); got != irs.DiskAvailable {
		t.Errorf("detached disk during resize = %s, want %s", got, irs.DiskAvailable)
	}
	if got := convertDiskStatus("changingSpec"); got != "Unknown" {
		t.Errorf("convertDiskStatus(changingSpec) = %s, want Unknown for the resize wait", got)
	}
}

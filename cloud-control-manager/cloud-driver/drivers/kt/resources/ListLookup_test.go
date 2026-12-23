package resources

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	ktvpcsdk "github.com/cloud-barista/ktcloudvpc-sdk-go"
	images "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/imageservice/v2/images"
	"github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/networking/v2/ports"
)

func TestDecodeSGFileName(t *testing.T) {
	name := base64.StdEncoding.EncodeToString([]byte("sg-01")) + ".json"
	if got, ok := decodeSGFileName(name); !ok || got != "sg-01" {
		t.Fatalf("decodeSGFileName(%q) = %q, %v", name, got, ok)
	}
	for _, stray := range []string{".DS_Store", "not-base64!.json", base64.StdEncoding.EncodeToString([]byte("sg-01"))} {
		if _, ok := decodeSGFileName(stray); ok {
			t.Fatalf("decodeSGFileName(%q) accepted a file that is not a S/G file", stray)
		}
	}
}

func TestListSecurityKeepsBrokenAndSkipsStrayFiles(t *testing.T) {
	initTestLogger()
	root := t.TempDir()
	t.Setenv("CBSPIDER_ROOT", root)
	zone := "test-zone"
	dir := filepath.Join(root, sgDir, zone)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	sgFile := func(name string) string { return base64.StdEncoding.EncodeToString([]byte(name)) + ".json" }
	write(sgFile("sg-ok"), `{"IId":{"NameId":"sg-ok","SystemId":"sg-ok"},"SecurityRules":[{"FromPort":"22","ToPort":"22","IPProtocol":"tcp","Direction":"inbound","CIDR":"0.0.0.0/0"}]}`)
	write(sgFile("sg-broken"), `{not json`)
	write(".DS_Store", "x")

	handler := KTVpcSecurityHandler{RegionInfo: idrv.RegionInfo{Zone: zone}}
	list, err := handler.ListSecurity()
	if err != nil {
		t.Fatalf("ListSecurity failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 S/Gs, got %d", len(list))
	}
	found := map[string]bool{}
	for _, sg := range list {
		hasLookupError := false
		for _, kv := range sg.KeyValueList {
			if kv.Key == listLookupErrorKey {
				hasLookupError = true
			}
		}
		switch sg.IId.SystemId {
		case "sg-ok":
			if hasLookupError || sg.SecurityRules == nil || len(*sg.SecurityRules) != 1 {
				t.Fatalf("sg-ok should be read with its rule: %+v", sg)
			}
		case "sg-broken":
			if !hasLookupError {
				t.Fatalf("sg-broken should carry a LookupError: %+v", sg)
			}
		default:
			t.Fatalf("unexpected S/G %q", sg.IId.SystemId)
		}
		found[sg.IId.SystemId] = true
	}
	if !found["sg-ok"] || !found["sg-broken"] {
		t.Fatalf("missing S/G in %v", found)
	}

	iids, err := handler.ListIID()
	if err != nil || len(iids) != 2 {
		t.Fatalf("ListIID should skip the stray file: %d, %v", len(iids), err)
	}
}

func TestAppendLookupErrorKeepsOneEntry(t *testing.T) {
	kvs := appendLookupError(nil, errors.New("first"))
	kvs = appendLookupError(kvs, errors.New("second"))
	if len(kvs) != 1 || kvs[0].Value != "first; second" {
		t.Fatalf("expected one joined LookupError, got %+v", kvs)
	}
}

// A NIC whose subnet lookup fails for a reason other than 'not found' carries a LookupError;
// a subnet that is gone (404) only leaves the subnet name empty.
func TestMappingNICInfoReportsFailedSubnetLookup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.String(), "sub-500") {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	handler := KTVpcNICHandler{NetworkClient: &ktvpcsdk.ServiceClient{ProviderClient: &ktvpcsdk.ProviderClient{}, Endpoint: srv.URL + "/"}}

	for _, tc := range []struct {
		subnetID string
		wantErr  bool
	}{{"sub-500", true}, {"sub-404", false}} {
		port := ports.Port{ID: "port-1", FixedIPs: []ports.IP{{SubnetID: tc.subnetID, IPAddress: "10.0.0.5"}}}
		info, err := handler.mappingNICInfo(&port)
		if err != nil {
			t.Fatalf("mappingNICInfo(%s) failed: %v", tc.subnetID, err)
		}
		got := false
		for _, kv := range info.KeyValueList {
			if kv.Key == listLookupErrorKey {
				got = true
			}
		}
		if got != tc.wantErr {
			t.Fatalf("subnet %s: LookupError present = %v, want %v (%+v)", tc.subnetID, got, tc.wantErr, info.KeyValueList)
		}
		if info.PrivateIP != "10.0.0.5" || info.SubnetIID.SystemId != tc.subnetID {
			t.Fatalf("subnet %s: base fields lost: %+v", tc.subnetID, info)
		}
	}
}

// The image's root disk size comes from its minimum disk size; "-1" when KT does not report it.
func TestMappingImageInfoUsesMinDiskSize(t *testing.T) {
	handler := &KTVpcImageHandler{}
	for _, tc := range []struct {
		minDisk int
		want    string
	}{{50, "50"}, {0, "-1"}} {
		info, err := handler.mappingImageInfo(&images.Image{ID: "img-1", Name: "ubuntu-22.04", Status: "active", MinDiskGigabytes: tc.minDisk})
		if err != nil {
			t.Fatalf("mappingImageInfo() error = %v", err)
		}
		if info.OSDiskSizeGB != tc.want {
			t.Errorf("MinDiskGigabytes %d: OSDiskSizeGB = %q, want %q", tc.minDisk, info.OSDiskSizeGB, tc.want)
		}
	}
}

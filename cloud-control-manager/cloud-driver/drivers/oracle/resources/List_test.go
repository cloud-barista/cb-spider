package resources

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/oracle/oci-go-sdk/v65/common"
	"github.com/oracle/oci-go-sdk/v65/core"
)

// fakeOCIProvider returns a configuration provider with a throwaway key, so the SDK can sign
// requests sent to a test server.
func fakeOCIProvider(t *testing.T) common.ConfigurationProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	return common.NewRawConfigurationProvider("ocid1.tenancy.oc1..test", "ocid1.user.oc1..test", "us-ashburn-1", "aa:bb", string(keyPEM), nil)
}

func newFakeOCIServer(t *testing.T, routes map[string]string, errors map[string]int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/20160918")
		w.Header().Set("Content-Type", "application/json")
		if code, ok := errors[path]; ok {
			w.WriteHeader(code)
			writeFakeBody(t, w, fmt.Sprintf(`{"code":"Fake%d","message":"fake error %d"}`, code, code))
			return
		}
		body, ok := routes[path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			writeFakeBody(t, w, `{"code":"NotAuthorizedOrNotFound","message":"not found"}`)
			return
		}
		writeFakeBody(t, w, body)
	}))
}

// writeFakeBody writes a fake API response body and reports a failed write.
func writeFakeBody(t *testing.T, w http.ResponseWriter, body string) {
	if _, err := fmt.Fprint(w, body); err != nil {
		t.Error(err)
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

func TestListVMSkipsTerminatedAndKeepsVMsWithoutVnic(t *testing.T) {
	ts := newFakeOCIServer(t, map[string]string{
		"/instances": `[
			{"id":"vm-run","displayName":"run","lifecycleState":"RUNNING"},
			{"id":"vm-term","displayName":"term","lifecycleState":"TERMINATING"},
			{"id":"vm-gone","displayName":"gone","lifecycleState":"TERMINATED"}]`,
		"/vnicAttachments":   `[]`,
		"/volumeAttachments": `[]`,
	}, nil)
	defer ts.Close()

	compute, err := core.NewComputeClientWithConfigurationProvider(fakeOCIProvider(t))
	if err != nil {
		t.Fatal(err)
	}
	compute.Host = ts.URL
	network, err := core.NewVirtualNetworkClientWithConfigurationProvider(fakeOCIProvider(t))
	if err != nil {
		t.Fatal(err)
	}
	network.Host = ts.URL

	handler := &OracleVMHandler{CompartmentID: "c", ComputeClient: compute, VirtualNetworkClient: network, Ctx: context.Background()}
	list, err := handler.ListVM()
	if err != nil {
		t.Fatalf("ListVM failed: %v", err)
	}
	got := map[string]*irs.VMInfo{}
	for _, info := range list {
		got[info.IId.SystemId] = info
	}
	if _, ok := got["vm-gone"]; ok {
		t.Errorf("a TERMINATED VM must not be listed")
	}
	// A VM without a primary VNIC (being created or terminated) is listed at once, without NICs.
	for _, id := range []string{"vm-run", "vm-term"} {
		info, ok := got[id]
		if !ok {
			t.Fatalf("%s is missing from the list", id)
		}
		if len(info.NICs) != 0 || lookupErrorOf(info.KeyValueList) != "" {
			t.Errorf("%s: want no NICs and no LookupError, got %+v", id, info)
		}
	}
}

func TestListVMReportsVnicLookupError(t *testing.T) {
	ts := newFakeOCIServer(t, map[string]string{
		"/instances":         `[{"id":"vm-1","displayName":"one","lifecycleState":"RUNNING"}]`,
		"/volumeAttachments": `[]`,
	}, map[string]int{"/vnicAttachments": http.StatusBadRequest})
	defer ts.Close()

	compute, err := core.NewComputeClientWithConfigurationProvider(fakeOCIProvider(t))
	if err != nil {
		t.Fatal(err)
	}
	compute.Host = ts.URL
	handler := &OracleVMHandler{CompartmentID: "c", ComputeClient: compute, Ctx: context.Background()}
	list, err := handler.ListVM()
	if err != nil {
		t.Fatalf("ListVM failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.NameId != "one" || !strings.Contains(lookupErrorOf(list[0].KeyValueList), "VNIC") {
		t.Fatalf("want vm-1 with a VNIC LookupError, got %+v", list)
	}
}

func TestListDiskSkipsTerminatedAndKeepsFailedVolumes(t *testing.T) {
	ts := newFakeOCIServer(t, map[string]string{
		"/volumes": `[
			{"id":"vol-1","displayName":"one","lifecycleState":"AVAILABLE","sizeInGBs":50},
			{"id":"vol-2","displayName":"two","lifecycleState":"TERMINATED","sizeInGBs":50}]`,
	}, map[string]int{"/volumeAttachments": http.StatusBadRequest})
	defer ts.Close()

	block, err := core.NewBlockstorageClientWithConfigurationProvider(fakeOCIProvider(t))
	if err != nil {
		t.Fatal(err)
	}
	block.Host = ts.URL
	compute, err := core.NewComputeClientWithConfigurationProvider(fakeOCIProvider(t))
	if err != nil {
		t.Fatal(err)
	}
	compute.Host = ts.URL
	handler := &OracleDiskHandler{CompartmentID: "c", BlockstorageClient: block, ComputeClient: compute, Ctx: context.Background()}
	list, err := handler.ListDisk()
	if err != nil {
		t.Fatalf("ListDisk failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "vol-1" || list[0].DiskSize != "50" || lookupErrorOf(list[0].KeyValueList) == "" {
		t.Fatalf("want only vol-1 with a LookupError, got %+v", list)
	}
}

func TestListSecurityKeepsFailedAndDropsGoneNSGs(t *testing.T) {
	ts := newFakeOCIServer(t, map[string]string{
		"/networkSecurityGroups": `[
			{"id":"nsg-ok","displayName":"ok","vcnId":"vcn","lifecycleState":"AVAILABLE"},
			{"id":"nsg-err","displayName":"err","vcnId":"vcn","lifecycleState":"AVAILABLE"},
			{"id":"nsg-gone","displayName":"gone","vcnId":"vcn","lifecycleState":"AVAILABLE"},
			{"id":"nsg-del","displayName":"del","vcnId":"vcn","lifecycleState":"TERMINATED"}]`,
		"/networkSecurityGroups/nsg-ok/securityRules": `[]`,
		"/networkSecurityGroups/nsg-err":              `{"id":"nsg-err","lifecycleState":"AVAILABLE"}`,
	}, map[string]int{"/networkSecurityGroups/nsg-err/securityRules": http.StatusBadRequest})
	defer ts.Close()

	network, err := core.NewVirtualNetworkClientWithConfigurationProvider(fakeOCIProvider(t))
	if err != nil {
		t.Fatal(err)
	}
	network.Host = ts.URL
	handler := &OracleSecurityHandler{CompartmentID: "c", Client: network, Ctx: context.Background()}
	list, err := handler.ListSecurity()
	if err != nil {
		t.Fatalf("ListSecurity failed: %v", err)
	}
	got := map[string]*irs.SecurityInfo{}
	for _, info := range list {
		got[info.IId.SystemId] = info
	}
	if len(got) != 2 {
		t.Fatalf("want nsg-ok and nsg-err, got %+v", got)
	}
	if got["nsg-ok"] == nil || lookupErrorOf(got["nsg-ok"].KeyValueList) != "" {
		t.Errorf("nsg-ok: want no LookupError, got %+v", got["nsg-ok"])
	}
	if got["nsg-err"] == nil || lookupErrorOf(got["nsg-err"].KeyValueList) == "" {
		t.Errorf("nsg-err: want a LookupError, got %+v", got["nsg-err"])
	}
}

// A failed volume attachment listing is reported on the VM, while a deleted image only
// makes the image type PublicImage.
func TestListVMReportsFailedDataDiskLookup(t *testing.T) {
	ts := newFakeOCIServer(t, map[string]string{
		"/instances":       `[{"id":"vm-1","displayName":"one","lifecycleState":"RUNNING","imageId":"img-gone"}]`,
		"/vnicAttachments": `[]`,
	}, map[string]int{"/volumeAttachments": http.StatusInternalServerError})
	defer ts.Close()

	compute, err := core.NewComputeClientWithConfigurationProvider(fakeOCIProvider(t))
	if err != nil {
		t.Fatal(err)
	}
	compute.Host = ts.URL
	handler := &OracleVMHandler{CompartmentID: "c", ComputeClient: compute, Ctx: context.Background()}
	list, err := handler.ListVM()
	if err != nil {
		t.Fatalf("ListVM failed: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d VMs, want 1", len(list))
	}
	msg := lookupErrorOf(list[0].KeyValueList)
	if !strings.Contains(msg, "volume attachments") || strings.Contains(msg, "img-gone") {
		t.Errorf("want a LookupError for the volume attachments only, got %q", msg)
	}
	if list[0].ImageType != irs.PublicImage {
		t.Errorf("want PublicImage for a deleted image, got %s", list[0].ImageType)
	}
}

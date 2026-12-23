package resources

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gophercloud/gophercloud/v2/openstack/blockstorage/v3/volumes"
)

// A failed owner VM lookup keeps the VM ID from the attachment and is reported in the
// KeyValueList; a deleted owner VM (404) is not an error.
func TestSetterDiskReportsFailedOwnerVMLookup(t *testing.T) {
	InitLog()
	mux := http.NewServeMux()
	mux.HandleFunc("/servers/vm-fail", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/servers/vm-gone", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()
	handler := &OpenstackDiskHandler{ComputeClient: newFakeServiceClient(ts.URL)}

	info, err := handler.setterDisk(volumes.Volume{ID: "vol-1", Status: "in-use", Attachments: []volumes.Attachment{{ServerID: "vm-fail"}}})
	if err != nil {
		t.Fatalf("setterDisk failed: %v", err)
	}
	var lookupErr string
	for _, kv := range info.KeyValueList {
		if kv.Key == diskLookupErrorKey {
			lookupErr = kv.Value
		}
	}
	if info.OwnerVM.SystemId != "vm-fail" || !strings.Contains(lookupErr, "owner VM vm-fail") {
		t.Errorf("want the owner VM ID kept with a LookupError, got %+v / %q", info.OwnerVM, lookupErr)
	}

	info, err = handler.setterDisk(volumes.Volume{ID: "vol-2", Status: "in-use", Attachments: []volumes.Attachment{{ServerID: "vm-gone"}}})
	if err != nil {
		t.Fatalf("setterDisk failed: %v", err)
	}
	for _, kv := range info.KeyValueList {
		if kv.Key == diskLookupErrorKey {
			t.Errorf("a deleted owner VM must not be reported, got %q", kv.Value)
		}
	}
}

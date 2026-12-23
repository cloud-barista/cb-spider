package resources

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack/image/v2/images"
)

func newFakeServiceClient(url string) *gophercloud.ServiceClient {
	return &gophercloud.ServiceClient{
		ProviderClient: &gophercloud.ProviderClient{HTTPClient: http.Client{}},
		Endpoint:       url + "/",
	}
}

func rdbmsLookupError(info *irs.RDBMSInfo) string {
	for _, kv := range info.KeyValueList {
		if kv.Key == rdbmsLookupErrorKey {
			return kv.Value
		}
	}
	return ""
}

// One instance whose flavor lookup fails must not fail ListRDBMS, and a flavor that is no
// longer in the catalog only leaves DBSpec empty.
func TestListRDBMSKeepsInstanceWhoseFlavorLookupFails(t *testing.T) {
	InitLog()
	flavorsFail := true
	mux := http.NewServeMux()
	mux.HandleFunc("/instances", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := fmt.Fprint(w, `{"instances":[{"id":"db-1","name":"db1","status":"ACTIVE","flavor":{"id":"f-1"},"datastore":{"type":"mysql","version":"8.0"},"volume":{"size":10}}]}`); err != nil {
			t.Error(err)
		}
	})
	mux.HandleFunc("/flavors/detail", func(w http.ResponseWriter, r *http.Request) {
		if flavorsFail {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := fmt.Fprint(w, `{"flavors":[{"id":"f-2","name":"m1.small"}]}`); err != nil {
			t.Error(err)
		}
	})
	ts := httptest.NewServer(mux)
	defer ts.Close()

	handler := &OpenStackRDBMSHandler{DBClient: newFakeServiceClient(ts.URL), ComputeClient: newFakeServiceClient(ts.URL)}

	list, err := handler.ListRDBMS()
	if err != nil {
		t.Fatalf("ListRDBMS failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "db-1" {
		t.Fatalf("want db-1 in the list, got %+v", list)
	}
	if !strings.Contains(rdbmsLookupError(list[0]), "flavor") {
		t.Errorf("want a LookupError about the flavor, got %+v", list[0].KeyValueList)
	}

	flavorsFail = false
	list, err = handler.ListRDBMS()
	if err != nil {
		t.Fatalf("ListRDBMS failed: %v", err)
	}
	if len(list) != 1 || list[0].DBSpec != "" || rdbmsLookupError(list[0]) != "" {
		t.Errorf("want db-1 with an empty DBSpec and no LookupError, got %+v", list)
	}
}

func TestCheckSnapshotToleratesUnexpectedProperties(t *testing.T) {
	InitLog()
	tests := []struct {
		name  string
		props map[string]any
		want  bool
	}{
		{"snapshot with a string delete_on_termination", map[string]any{"image_type": "snapshot", "delete_on_termination": "True"}, true},
		{"image with a string delete_on_termination", map[string]any{"delete_on_termination": "True"}, false},
		{"plain snapshot", map[string]any{"image_type": "snapshot"}, true},
	}
	for _, tc := range tests {
		got, err := CheckSnapshot(images.Image{ID: "img", Properties: tc.props})
		if err != nil || got != tc.want {
			t.Errorf("%s: got (%v, %v), want (%v, nil)", tc.name, got, err, tc.want)
		}
	}
}

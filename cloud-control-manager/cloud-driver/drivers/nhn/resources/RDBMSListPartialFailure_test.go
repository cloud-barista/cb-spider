package resources

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
)

// One lookup failure must not drop the instance or fail the list, and the failure
// is reported in the instance's KeyValueList:
//   - db-ok:       details and network-info succeed
//   - db-netfail:  details succeed, network-info returns resultCode 500 (seen while deleting)
//   - db-gone:     details return HTTP 500
func TestBuildRDBMSInfoListKeepsInstancesOnLookupFailure(t *testing.T) {
	okHeader := `"header":{"resultCode":0,"resultMessage":"SUCCESS","isSuccessful":true}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3.0/db-instances/db-ok", "/v3.0/db-instances/db-netfail":
			id := r.URL.Path[len("/v3.0/db-instances/"):]
			_, _ = fmt.Fprintf(w, `{%s,"dbInstanceId":"%s","dbInstanceName":"%s","dbInstanceStatus":"AVAILABLE","dbVersion":"MYSQL_V8408"}`, okHeader, id, id)
		case "/v3.0/db-instances/db-ok/network-info":
			_, _ = fmt.Fprintf(w, `{%s,"subnet":{"subnetId":"subnet-1"},"endPoints":[]}`, okHeader)
		case "/v3.0/db-instances/db-netfail/network-info":
			_, _ = fmt.Fprint(w, `{"header":{"resultCode":500,"resultMessage":"Internal Server Error","isSuccessful":false}}`)
		case "/v3.0/db-instances/db-gone":
			http.Error(w, "internal error", http.StatusInternalServerError)
		default:
			// storage-info, backup-info, db-flavors: not needed for this test
			_, _ = fmt.Fprintf(w, `{%s}`, okHeader)
		}
	}))
	defer srv.Close()

	handler := &NhnCloudRDBMSHandler{RegionInfo: idrv.RegionInfo{Region: "KR1"}}
	endpointFn := func() (string, error) { return srv.URL, nil }
	instances := []nhnRDSDBInstance{
		{DBInstanceId: "db-ok", DBInstanceName: "db-ok", DBInstanceStatus: "AVAILABLE"},
		{DBInstanceId: "db-netfail", DBInstanceName: "db-netfail", DBInstanceStatus: "DELETING"},
		{DBInstanceId: "db-gone", DBInstanceName: "db-gone", DBInstanceStatus: "DELETING"},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list := handler.buildRDBMSInfoList(ctx, endpointFn, instances)

	if len(list) != len(instances) {
		t.Fatalf("got %d instances, want %d", len(list), len(instances))
	}
	wantLookupError := map[string]string{
		"db-ok":      "",
		"db-netfail": "network-info response error",
		"db-gone":    "failed to get instance details",
	}
	for i, info := range list {
		id := instances[i].DBInstanceId
		if info.IId.SystemId != id {
			t.Errorf("instance %d: SystemId = %q, want %q", i, info.IId.SystemId, id)
		}
		got := ""
		for _, kv := range info.KeyValueList {
			if kv.Key == rdbmsLookupErrorKey {
				got = kv.Value
			}
		}
		want := wantLookupError[id]
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %s = %q, want it to contain %q", id, rdbmsLookupErrorKey, got, want)
		}
	}
	if list[0].IId.NameId != "db-ok" || list[1].IId.NameId != "db-netfail" || list[2].IId.NameId != "db-gone" {
		t.Errorf("names not kept: %q, %q, %q", list[0].IId.NameId, list[1].IId.NameId, list[2].IId.NameId)
	}
}

// An instance that is already deleted is left out: listed with the status DELETED,
// or listed but its details return HTTP 404. A detail failure other than 404 keeps it.
func TestBuildRDBMSInfoListDropsDeletedInstances(t *testing.T) {
	okHeader := `"header":{"resultCode":0,"resultMessage":"SUCCESS","isSuccessful":true}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reply := func(body string) {
			if _, err := fmt.Fprint(w, body); err != nil {
				t.Errorf("failed to write the fake response: %v", err)
			}
		}
		switch r.URL.Path {
		case "/v3.0/db-instances/db-ok":
			reply(`{` + okHeader + `,"dbInstanceId":"db-ok","dbInstanceName":"db-ok","dbInstanceStatus":"AVAILABLE"}`)
		case "/v3.0/db-instances/db-404":
			http.Error(w, "not found", http.StatusNotFound)
		case "/v3.0/db-instances/db-deleted":
			t.Errorf("a DELETED instance must not be looked up")
		default:
			reply(`{` + okHeader + `}`)
		}
	}))
	defer srv.Close()

	handler := &NhnCloudRDBMSHandler{RegionInfo: idrv.RegionInfo{Region: "KR1"}}
	endpointFn := func() (string, error) { return srv.URL, nil }
	instances := []nhnRDSDBInstance{
		{DBInstanceId: "db-ok", DBInstanceName: "db-ok", DBInstanceStatus: "AVAILABLE"},
		{DBInstanceId: "db-404", DBInstanceName: "db-404", DBInstanceStatus: "DELETING"},
		{DBInstanceId: "db-deleted", DBInstanceName: "db-deleted", DBInstanceStatus: "DELETED"},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	list := handler.buildRDBMSInfoList(ctx, endpointFn, instances)

	if len(list) != 1 || list[0].IId.SystemId != "db-ok" {
		ids := make([]string, 0, len(list))
		for _, info := range list {
			ids = append(ids, info.IId.SystemId)
		}
		t.Fatalf("got %v, want only db-ok", ids)
	}
}

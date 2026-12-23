package resources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/resourcecontrollerv2"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
)

func TestListRDBMSIIDKeepsConnectionRegion(t *testing.T) {
	InitLog()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/resource_instances") && r.URL.Query().Get("resource_id") == ibmServiceIDMySQL:
			writeIbmJSON(w, http.StatusOK, `{"rows_count":3,"resources":[
				{"guid":"db-east","name":"db-east","state":"active","region_id":"us-east"},
				{"guid":"db-south","name":"db-south","state":"active","region_id":"us-south"},
				{"guid":"db-noregion","name":"db-noregion","state":"active"}
			]}`)
		case strings.HasSuffix(r.URL.Path, "/resource_instances"):
			writeIbmJSON(w, http.StatusOK, `{"rows_count":0,"resources":[]}`)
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

	iids, err := handler.ListIID()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, iid := range iids {
		got[iid.SystemId] = true
	}
	if len(iids) != 2 || !got["db-east"] || !got["db-noregion"] {
		t.Errorf("ListIID() = %+v, want db-east and db-noregion only", iids)
	}
}

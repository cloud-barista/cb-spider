package resources

import (
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	sqladmin "google.golang.org/api/sqladmin/v1beta4"
)

func TestRDBMSInConnectionRegion(t *testing.T) {
	handler := &GCPRDBMSHandler{Region: idrv.RegionInfo{Region: "asia-northeast3"}}
	cases := map[string]bool{"asia-northeast3": true, "us-central1": false, "": true}
	for region, want := range cases {
		if got := handler.inConnectionRegion(&sqladmin.DatabaseInstance{Name: "db", Region: region}); got != want {
			t.Errorf("instance region %q: inConnectionRegion = %v, want %v", region, got, want)
		}
	}
}

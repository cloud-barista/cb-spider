package resources

import (
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// A panic inside a cluster function must come back as an error, not as zero values with a nil
// error that look like success. A handler without clients panics on its first API call.
func TestClusterFunctionsReturnPanicAsError(t *testing.T) {
	nch := &NhnCloudClusterHandler{RegionInfo: idrv.RegionInfo{Region: "KR1", Zone: "kr-pub-a"}}
	iid := irs.IID{NameId: "cluster-1", SystemId: "cluster-1"}
	ngIID := irs.IID{NameId: "ng-1", SystemId: "ng-1"}

	checks := map[string]func() error{
		"GetCluster": func() error { _, err := nch.GetCluster(iid); return err },
		"DeleteCluster": func() error {
			ok, err := nch.DeleteCluster(iid)
			if ok {
				t.Error("DeleteCluster reported success after a panic")
			}
			return err
		},
		"UpgradeCluster":          func() error { _, err := nch.UpgradeCluster(iid, "v1.30.0"); return err },
		"SetNodeGroupAutoScaling": func() error { _, err := nch.SetNodeGroupAutoScaling(iid, ngIID, true); return err },
		"ChangeNodeGroupScaling":  func() error { _, err := nch.ChangeNodeGroupScaling(iid, ngIID, 1, 1, 2); return err },
		"RemoveNodeGroup":         func() error { _, err := nch.RemoveNodeGroup(iid, ngIID); return err },
		"ListStorageDriver":       func() error { _, err := nch.ListStorageDriver(iid); return err },
	}
	for name, call := range checks {
		if err := call(); err == nil {
			t.Errorf("%s: got a nil error after a panic", name)
		}
	}
}

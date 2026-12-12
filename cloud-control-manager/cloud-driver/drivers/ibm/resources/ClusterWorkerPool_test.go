package resources

import (
	"testing"

	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ibm/utils/kubernetesserviceapiv1"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func TestFindIbmWorkerPool(t *testing.T) {
	pools := []kubernetesserviceapiv1.GetWorkerPoolsDetailResponse{
		{Id: "pool-a", PoolName: "ng-a"},
		{Id: "pool-b", PoolName: "ng-b"},
	}
	cases := []struct {
		name string
		iid  irs.IID
		want string // pool ID, "" for nil
	}{
		{"by SystemId", irs.IID{SystemId: "pool-b"}, "pool-b"},
		{"SystemId wins over NameId", irs.IID{NameId: "ng-a", SystemId: "pool-b"}, "pool-b"},
		{"by NameId", irs.IID{NameId: "ng-a"}, "pool-a"},
		{"unknown SystemId", irs.IID{NameId: "ng-a", SystemId: "pool-x"}, ""},
		{"unknown NameId", irs.IID{NameId: "ng-x"}, ""},
	}
	for _, c := range cases {
		got := findIbmWorkerPool(&pools, c.iid)
		gotID := ""
		if got != nil {
			gotID = got.Id
		}
		if gotID != c.want {
			t.Errorf("%s: findIbmWorkerPool() = %q, want %q", c.name, gotID, c.want)
		}
	}
	if findIbmWorkerPool(nil, irs.IID{SystemId: "pool-a"}) != nil {
		t.Error("findIbmWorkerPool(nil) != nil")
	}
}

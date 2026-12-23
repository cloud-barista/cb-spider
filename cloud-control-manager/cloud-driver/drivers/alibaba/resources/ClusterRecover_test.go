package resources

import (
	"strings"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// TestAddNodeGroupReturnsPanicAsError checks that a panic (here from nil clients) is returned as an error.
func TestAddNodeGroupReturnsPanicAsError(t *testing.T) {
	InitLog()
	ach := &AlibabaClusterHandler{RegionInfo: idrv.RegionInfo{Region: "ap-northeast-1", Zone: "ap-northeast-1a"}}
	_, err := ach.AddNodeGroup(irs.IID{NameId: "cluster-1", SystemId: "cluster-1"}, irs.NodeGroupInfo{IId: irs.IID{NameId: "ng-1"}, VMSpecName: "ecs.g6.large", DesiredNodeSize: 1})
	if err == nil {
		t.Fatal("AddNodeGroup() returned no error after a panic")
	}
	if !strings.Contains(err.Error(), "unexpected panic") {
		t.Fatalf("AddNodeGroup() error = %v, want the panic error", err)
	}
}

package resources

import (
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func TestNodeGroupsWithAutoScaling(t *testing.T) {
	in := []irs.NodeGroupInfo{
		{IId: irs.IID{NameId: "ng-a"}, OnAutoScaling: true, MinNodeSize: 1, MaxNodeSize: 3},
		{IId: irs.IID{NameId: "ng-b"}, OnAutoScaling: false},
		{IId: irs.IID{NameId: "ng-c"}, OnAutoScaling: true, MinNodeSize: 2, MaxNodeSize: 5},
	}
	got := nodeGroupsWithAutoScaling(in)
	if len(got) != 2 || got[0].IId.NameId != "ng-a" || got[1].IId.NameId != "ng-c" {
		t.Fatalf("got %+v, want ng-a and ng-c", got)
	}
	if len(nodeGroupsWithAutoScaling(nil)) != 0 {
		t.Fatal("nil input must return no node groups")
	}
}

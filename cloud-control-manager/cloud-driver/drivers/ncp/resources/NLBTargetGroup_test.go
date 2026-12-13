package resources

import (
	"reflect"
	"testing"

	ncloud "github.com/NaverCloudPlatform/ncloud-sdk-go-v2/ncloud"
	vlb "github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vloadbalancer"
)

func testTargetGroups() []*vlb.TargetGroup {
	return []*vlb.TargetGroup{
		{TargetGroupNo: ncloud.String("tg-other"), LoadBalancerInstanceNo: ncloud.String("lb-other")},
		nil,
		{TargetGroupNo: ncloud.String("tg-free")},
		{TargetGroupNo: ncloud.String("tg-mine"), LoadBalancerInstanceNo: ncloud.String("lb-mine")},
	}
}

func TestTargetGroupNosOfNlb(t *testing.T) {
	tgList := testTargetGroups()
	if got := targetGroupNosOfNlb(tgList, "lb-mine"); !reflect.DeepEqual(got, []string{"tg-mine"}) {
		t.Errorf("lb-mine: got %v", got)
	}
	if got := targetGroupNosOfNlb(tgList, "lb-none"); len(got) != 0 {
		t.Errorf("lb-none: got %v", got)
	}
	// An empty NLB number must not match the target groups that are applied to no NLB.
	if got := targetGroupNosOfNlb(tgList, ""); len(got) != 0 {
		t.Errorf("empty NLB number: got %v", got)
	}
}

func TestTargetGroupOfNlb(t *testing.T) {
	tgList := testTargetGroups()
	if tg := targetGroupOfNlb(tgList, "lb-mine"); tg == nil || ncloud.StringValue(tg.TargetGroupNo) != "tg-mine" {
		t.Errorf("lb-mine: got %v", tg)
	}
	if tg := targetGroupOfNlb(tgList, "lb-none"); tg != nil {
		t.Errorf("lb-none: got %v", tg)
	}
}

func TestRemainingTargetGroupNos(t *testing.T) {
	tgList := testTargetGroups()
	got := remainingTargetGroupNos(tgList, []string{"tg-mine", "tg-gone"})
	if !reflect.DeepEqual(got, []string{"tg-mine"}) {
		t.Errorf("got %v", got)
	}
}

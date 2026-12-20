package tencent

import (
	"testing"
)

func TestClusterLoadBalancerFilters(t *testing.T) {
	filters := clusterLoadBalancerFilters("cls-abc")
	got := map[string]string{}
	for _, f := range filters {
		if f.Name == nil || len(f.Values) != 1 || f.Values[0] == nil {
			t.Fatalf("clusterLoadBalancerFilters() has a malformed filter: %+v", f)
		}
		got[*f.Name] = *f.Values[0]
	}
	want := map[string]string{"tag:tke-clusterId": "cls-abc", "tag:tke-lifecycle-owner": "tke"}
	if len(got) != len(want) || got["tag:tke-clusterId"] != want["tag:tke-clusterId"] ||
		got["tag:tke-lifecycle-owner"] != want["tag:tke-lifecycle-owner"] {
		t.Fatalf("clusterLoadBalancerFilters() = %v, want %v", got, want)
	}
}

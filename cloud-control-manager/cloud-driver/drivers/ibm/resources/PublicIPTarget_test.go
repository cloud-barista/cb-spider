package resources

import (
	"testing"

	"github.com/IBM/vpc-go-sdk/vpcv1"
)

func TestFindVNIIDByName(t *testing.T) {
	str := func(s string) *string { return &s }
	vnis := []vpcv1.VirtualNetworkInterface{
		{ID: str("0757-aaa"), Name: str("vni-a")},
		{ID: nil, Name: str("vni-noid")},
		{ID: str("0757-bbb"), Name: str("vni-b")},
	}
	tests := []struct {
		names []string
		want  string
	}{
		{[]string{"vni-b"}, "0757-bbb"},
		{[]string{"", "vni-a"}, "0757-aaa"},
		{[]string{"vni-noid"}, ""},
		{[]string{"missing"}, ""},
		{[]string{""}, ""},
	}
	for _, tc := range tests {
		if got := findVNIIDByName(vnis, tc.names); got != tc.want {
			t.Errorf("findVNIIDByName(%v) = %q, want %q", tc.names, got, tc.want)
		}
	}
}

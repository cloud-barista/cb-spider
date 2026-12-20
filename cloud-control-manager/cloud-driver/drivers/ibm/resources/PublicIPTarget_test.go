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

func TestOwnedVMFromHref(t *testing.T) {
	tests := []struct {
		href string
		want string
	}{
		{"https://us-east.iaas.cloud.ibm.com/v1/instances/0757_aaa/network_attachments/0757-bbb", "0757_aaa"},
		{"https://us-east.iaas.cloud.ibm.com/v1/instances/0757_aaa/network_interfaces/0757-ccc", "0757_aaa"},
		{"https://us-east.iaas.cloud.ibm.com/v1/shares/r014-x/mount_targets/r014-y", ""},
		{"", ""},
	}
	for _, tc := range tests {
		got := ownedVMFromHref(tc.href)
		if got.SystemId != tc.want || got.NameId != tc.want {
			t.Errorf("ownedVMFromHref(%q) = %+v, want %q", tc.href, got, tc.want)
		}
	}
}

func TestExtractIbmPublicIPInfoPublicGatewayTarget(t *testing.T) {
	str := func(s string) *string { return &s }
	fip := &vpcv1.FloatingIP{
		ID: str("r014-fip"), Name: str("fip-1"), Address: str("192.0.2.10"),
		Target: &vpcv1.FloatingIPTargetPublicGatewayReference{ID: str("r014-pgw"), Name: str("pgw-1"), ResourceType: str("public_gateway")},
	}
	info := extractIbmPublicIPInfo(fip)
	if info.OwnedVM.SystemId != "" || info.OwnedNIC.SystemId != "" {
		t.Fatalf("a public gateway must not be reported as VM or NIC: VM=%+v NIC=%+v", info.OwnedVM, info.OwnedNIC)
	}
	kv := map[string]string{}
	for _, k := range info.KeyValueList {
		kv[k.Key] = k.Value
	}
	if kv["TargetResourceType"] != "public_gateway" || kv["TargetName"] != "pgw-1" || kv["TargetId"] != "r014-pgw" {
		t.Fatalf("gateway target not in KeyValueList: %v", kv)
	}
}

package commonruntime

import (
	"errors"
	"testing"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// AWS rootdisktype in cloudos_meta.yaml: standard / gp2 / gp3
func TestTranslateRootDiskSetupInfo(t *testing.T) {
	cases := []struct {
		diskType, diskSize string
		wantType           string
		wantInvalid        bool
	}{
		{"", "", "", false},
		{"default", "default", "", false},
		{"TYPE2", "100", "gp2", false},
		{"type9", "", "gp3", false}, // capped at the last type
		{"gp3", "", "gp3", false},   // CSP disk type name passes through
		{"TYPE0", "", "", true},
		{"TYPE", "", "", true},
		{"TYPEX", "", "", true},
		{"TYPE-1", "", "", true},
		{"", "abc", "", true},
	}
	for _, tc := range cases {
		req := cres.VMReqInfo{RootDiskType: tc.diskType, RootDiskSize: tc.diskSize}
		err := translateRootDiskSetupInfo("AWS", &req)
		if tc.wantInvalid {
			if !errors.Is(err, ErrInvalidVMRequest) {
				t.Errorf("(%q, %q): err = %v, want ErrInvalidVMRequest", tc.diskType, tc.diskSize, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("(%q, %q): unexpected error %v", tc.diskType, tc.diskSize, err)
			continue
		}
		if req.RootDiskType != tc.wantType {
			t.Errorf("(%q, %q): RootDiskType = %q, want %q", tc.diskType, tc.diskSize, req.RootDiskType, tc.wantType)
		}
	}
}

func TestIsTagKeyNotFoundError(t *testing.T) {
	cases := []struct {
		msg  string
		want bool
	}{
		{"tag not found", true},                                          // Azure, IBM, OpenStack
		{"tag with key env not found", true},                             // Tencent
		{"env tag key does not exist", true},                             // AWS
		{"tag not found: no tag with the resource ID and the key", true}, // KTClassic
		{"failed to get tags: RequestLimitExceeded", false},
		{"Failed to get tag. err = connection reset", false},
	}
	for _, tc := range cases {
		if got := isTagKeyNotFoundError(errors.New(tc.msg)); got != tc.want {
			t.Errorf("isTagKeyNotFoundError(%q) = %v, want %v", tc.msg, got, tc.want)
		}
	}
}

func TestFilterSubnetsOfVPCs(t *testing.T) {
	vpcs := []*VPCIIDInfo{
		{ConnectionName: "conn-a", NameId: "vpc-1"},
		{ConnectionName: "conn-b", NameId: "vpc-2"},
	}
	subnets := []*SubnetIIDInfo{
		{ConnectionName: "conn-a", NameId: "subnet-01", OwnerVPCName: "vpc-1"}, // accessible VPC
		{ConnectionName: "conn-b", NameId: "subnet-01", OwnerVPCName: "vpc-2"}, // accessible VPC of another connection
		{ConnectionName: "conn-b", NameId: "subnet-01", OwnerVPCName: "vpc-1"}, // same VPC name, other connection
		{ConnectionName: "conn-c", NameId: "subnet-01", OwnerVPCName: "vpc-3"}, // not accessible
	}

	got := filterSubnetsOfVPCs(subnets, vpcs)
	if len(got) != 2 {
		t.Fatalf("filterSubnetsOfVPCs() returned %d subnets, want 2: %+v", len(got), got)
	}
	if got[0].ConnectionName != "conn-a" || got[0].OwnerVPCName != "vpc-1" ||
		got[1].ConnectionName != "conn-b" || got[1].OwnerVPCName != "vpc-2" {
		t.Fatalf("filterSubnetsOfVPCs() = %+v, want subnets of conn-a/vpc-1 and conn-b/vpc-2", got)
	}

	if got := filterSubnetsOfVPCs(subnets, nil); len(got) != 0 {
		t.Fatalf("filterSubnetsOfVPCs() with no accessible VPC returned %d subnets, want 0", len(got))
	}
}

func TestTranslateRootDiskSizeGiB(t *testing.T) {
	cases := []struct {
		gib, legacy string
		want        string
		wantInvalid bool
	}{
		{"", "", "", false},
		{"50", "", "50", false},
		{"", "50", "50", false},   // legacy alias only
		{"50", "50", "50", false}, // both equal
		{"default", "", "", false},
		{"", "DEFAULT", "", false},
		{"50", "60", "", true}, // both set and different
		{"abc", "", "", true},
	}
	for _, tc := range cases {
		req := cres.VMReqInfo{RootDiskSizeGiB: tc.gib, RootDiskSize: tc.legacy}
		err := translateRootDiskSetupInfo("AWS", &req)
		if tc.wantInvalid {
			if !errors.Is(err, ErrInvalidVMRequest) {
				t.Errorf("(%q, %q): err = %v, want ErrInvalidVMRequest", tc.gib, tc.legacy, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("(%q, %q): unexpected error %v", tc.gib, tc.legacy, err)
			continue
		}
		if req.RootDiskSizeGiB != tc.want || req.RootDiskSize != tc.want {
			t.Errorf("(%q, %q): RootDiskSizeGiB = %q, RootDiskSize = %q, want both %q", tc.gib, tc.legacy, req.RootDiskSizeGiB, req.RootDiskSize, tc.want)
		}
	}
}

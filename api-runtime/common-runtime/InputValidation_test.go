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

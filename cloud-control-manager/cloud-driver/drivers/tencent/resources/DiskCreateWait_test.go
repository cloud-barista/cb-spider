package resources

import (
	"testing"

	cbs "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cbs/v20170312"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
)

func TestIsDiskCreated(t *testing.T) {
	disk := func(id, state string) *cbs.Disk {
		return &cbs.Disk{DiskId: common.StringPtr(id), DiskState: common.StringPtr(state)}
	}
	tests := []struct {
		name     string
		disks    []*cbs.Disk
		wantDone bool
		wantErr  bool
	}{
		{"not listed yet", nil, false, false},
		{"other disk only", []*cbs.Disk{disk("disk-other", Disk_Status_Unattached)}, false, false},
		{"no state yet", []*cbs.Disk{{DiskId: common.StringPtr("disk-1")}}, false, false},
		{"transitional state", []*cbs.Disk{disk("disk-1", "ATTACHING")}, false, false},
		{"unattached", []*cbs.Disk{disk("disk-1", Disk_Status_Unattached)}, true, false},
		{"attached", []*cbs.Disk{disk("disk-1", Disk_Status_Attached)}, true, false},
		{"in recycle bin", []*cbs.Disk{disk("disk-1", Disk_Status_ToRecycle)}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			done, err := isDiskCreated(tt.disks, "disk-1")
			if done != tt.wantDone || (err != nil) != tt.wantErr {
				t.Fatalf("isDiskCreated() = (%v, %v), want done=%v err=%v", done, err, tt.wantDone, tt.wantErr)
			}
		})
	}
}

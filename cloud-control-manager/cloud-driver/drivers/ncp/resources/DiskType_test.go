package resources

import (
	"testing"

	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/ncloud"
	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vserver"
)

func TestNcpKvmVolumeType(t *testing.T) {
	tests := []struct {
		diskType string
		root     bool
		want     string
		wantErr  bool
	}{
		{"", false, "FB1", false},
		{"default", false, "FB1", false},
		{"SSD", false, "CB1", false},
		{"hdd", false, "FB1", false},
		{"CB2", false, "CB2", false},
		{"", true, "CB1", false},
		{"Default", true, "CB1", false},
		{"SSD", true, "CB1", false},
		{"HDD", true, "", true}, // FB1/FB2 cannot be a boot disk
	}
	for _, tt := range tests {
		got, err := ncpKvmVolumeType(tt.diskType, tt.root)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("ncpKvmVolumeType(%q, root=%v) = %q, %v; want %q, error %v", tt.diskType, tt.root, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestNcpDiskType(t *testing.T) {
	code := func(c string) *vserver.CommonCode { return &vserver.CommonCode{Code: ncloud.String(c)} }
	tests := []struct {
		name       string
		volumeType *vserver.CommonCode
		detailType *vserver.CommonCode
		want       string
	}{
		// observed on NCP: FB1 reports detail type HDD and CB1 reports SSD
		{"FB1", code("FB1"), code("HDD"), "HDD"},
		{"CB1", code("CB1"), code("SSD"), "SSD"},
		{"FB2", code("FB2"), nil, "HDD"},
		{"CB2", code("CB2"), nil, "SSD"},
		{"XEN SSD", nil, code("SSD"), "SSD"},
		{"XEN HDD", nil, code("HDD"), "HDD"},
		{"XEN volume type SSD", code("SSD"), nil, "SSD"},
		{"unknown", nil, nil, ""},
	}
	for _, tt := range tests {
		if got := ncpDiskType(tt.volumeType, tt.detailType); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

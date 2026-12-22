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
		{"FB1", false, "FB1", false},
		{"fb2", false, "FB2", false},
		{"CB1", false, "CB1", false},
		{"CB2", false, "CB2", false},
		{"gp3", false, "", true},
		{"", true, "CB1", false},
		{"Default", true, "CB1", false},
		{"SSD", true, "CB1", false},
		{"cb2", true, "CB2", false},
		{"HDD", true, "", true}, // FB1/FB2 cannot be a boot disk
		{"FB1", true, "", true},
		{"FB2", true, "", true},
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
		// observed on NCP: FB1 reports detail type HDD and CB1 reports SSD; the volume type is reported
		{"FB1", code("FB1"), code("HDD"), "FB1"},
		{"CB1", code("CB1"), code("SSD"), "CB1"},
		{"FB2", code("FB2"), nil, "FB2"},
		{"CB2", code("CB2"), nil, "CB2"},
		// existing XEN storage has no volume type
		{"XEN SSD", nil, code("SSD"), "SSD"},
		{"XEN HDD", nil, code("HDD"), "HDD"},
		{"unknown", nil, nil, ""},
	}
	for _, tt := range tests {
		if got := ncpDiskType(tt.volumeType, tt.detailType); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestIsKvmImage(t *testing.T) {
	code := func(c string) *vserver.CommonCode { return &vserver.CommonCode{Code: ncloud.String(c)} }
	tests := []struct {
		name  string
		image *vserver.ServerImage
		want  bool
	}{
		{"KVM", &vserver.ServerImage{HypervisorType: code("KVM")}, true},
		{"XEN", &vserver.ServerImage{HypervisorType: code("XEN")}, false},
		{"bare metal", &vserver.ServerImage{HypervisorType: code("NONE")}, false},
		{"no hypervisor", &vserver.ServerImage{}, false},
		{"nil", nil, false},
	}
	for _, tt := range tests {
		if got := isKvmImage(tt.image); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestHypervisorHelpers(t *testing.T) {
	code := func(c string) *vserver.CommonCode { return &vserver.CommonCode{Code: ncloud.String(c)} }
	if got := ncpServerHypervisor(&vserver.ServerInstance{HypervisorType: code("xen")}); got != "XEN" {
		t.Errorf("ncpServerHypervisor(xen) = %q, want XEN", got)
	}
	if got := ncpServerHypervisor(&vserver.ServerInstance{}); got != "" {
		t.Errorf("ncpServerHypervisor(none) = %q, want empty", got)
	}
	if got := ncpImageHypervisor(&vserver.ServerImage{HypervisorType: code("KVM")}); got != "KVM" {
		t.Errorf("ncpImageHypervisor(KVM) = %q, want KVM", got)
	}
	if got := hypervisorName(""); got != "non-KVM" {
		t.Errorf("hypervisorName(\"\") = %q, want non-KVM", got)
	}
	if got := hypervisorName("XEN"); got != "XEN" {
		t.Errorf("hypervisorName(XEN) = %q, want XEN", got)
	}
}

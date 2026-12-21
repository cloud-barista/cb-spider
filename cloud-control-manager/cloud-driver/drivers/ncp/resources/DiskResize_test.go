package resources

import (
	"testing"

	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/ncloud"
	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vserver"
)

func TestIsKvmBlockStorage(t *testing.T) {
	code := func(c string) *vserver.CommonCode { return &vserver.CommonCode{Code: ncloud.String(c)} }
	tests := []struct {
		name string
		disk *vserver.BlockStorageInstance
		want bool
	}{
		{"nil disk", nil, false},
		{"KVM hypervisor", &vserver.BlockStorageInstance{HypervisorType: code("KVM"), BlockStorageVolumeType: code("FB1")}, true},
		{"XEN hypervisor", &vserver.BlockStorageInstance{HypervisorType: code("XEN")}, false},
		{"no hypervisor, volume type", &vserver.BlockStorageInstance{BlockStorageVolumeType: code("CB1")}, true},
		{"no hypervisor, no volume type", &vserver.BlockStorageInstance{}, false},
	}
	for _, tt := range tests {
		if got := isKvmBlockStorage(tt.disk); got != tt.want {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

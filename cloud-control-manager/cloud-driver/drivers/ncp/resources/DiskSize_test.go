package resources

import (
	"testing"

	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vserver"
)

func TestImageRootDiskSizeGiB(t *testing.T) {
	order := func(v int32) *int32 { return &v }
	size := func(v int64) *int64 { return &v }
	for _, tc := range []struct {
		name     string
		mappings []*vserver.BlockStorageMapping
		want     string
	}{
		{"root order 0", []*vserver.BlockStorageMapping{
			{Order: order(1), BlockStorageSize: size(107374182400)},
			{Order: order(0), BlockStorageSize: size(10737418240)},
		}, "10"},
		{"no order, first mapping", []*vserver.BlockStorageMapping{{BlockStorageSize: size(53687091200)}}, "50"},
		{"partial GiB rounds up", []*vserver.BlockStorageMapping{{Order: order(0), BlockStorageSize: size(10737418241)}}, "11"},
		{"no size", []*vserver.BlockStorageMapping{{Order: order(0)}}, "0"},
		{"no mapping", nil, "0"},
	} {
		if got := imageRootDiskSizeGiB(tc.mappings); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

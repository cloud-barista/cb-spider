package resources

import (
	"testing"

	"github.com/cloud-barista/nhncloud-sdk-go/openstack/imageservice/v2/images"
)

// TestNhnImagePropertyMissingOrWrongType checks that a missing property, or one of another
// type, gives an empty string instead of a panic.
func TestNhnImagePropertyMissingOrWrongType(t *testing.T) {
	image := images.Image{Properties: map[string]interface{}{"os_type": "linux", "os_version": 22}}
	if got := nhnImageProperty(image, "os_type"); got != "linux" {
		t.Errorf("os_type = %q, want linux", got)
	}
	if got := nhnImageProperty(image, "os_version"); got != "" {
		t.Errorf("os_version = %q, want empty", got)
	}
	if got := nhnImageProperty(image, "os_distro"); got != "" {
		t.Errorf("os_distro = %q, want empty", got)
	}
	if got := nhnImageProperty(images.Image{}, "os_type"); got != "" {
		t.Errorf("nil properties gave %q, want empty", got)
	}
}

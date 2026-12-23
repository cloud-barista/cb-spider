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

// TestMappingImageInfoReportsOSType checks that the OS platform comes from the os_type property.
func TestMappingImageInfoReportsOSType(t *testing.T) {
	InitLog()
	handler := &NhnCloudImageHandler{}
	cases := map[string]string{"windows": "Windows", "linux": "Linux/UNIX", "": "NA"}
	for osType, want := range cases {
		image := images.Image{ID: "img-1", Name: "img-1", Status: "active", Properties: map[string]interface{}{}}
		if osType != "" {
			image.Properties["os_type"] = osType
		}
		if got := string(handler.mappingImageInfo(image).OSPlatform); got != want {
			t.Errorf("os_type %q: OSPlatform = %q, want %q", osType, got, want)
		}
	}
}

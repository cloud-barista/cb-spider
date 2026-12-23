package resources

import (
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
)

// The root disk mapping must use the image's own root device name.
func TestImageRootDeviceName(t *testing.T) {
	cases := []struct {
		name    string
		images  []*ec2.Image
		want    string
		wantErr bool
	}{
		{"xvda image", []*ec2.Image{{RootDeviceName: aws.String("/dev/xvda")}}, "/dev/xvda", false},
		{"sda1 image", []*ec2.Image{{RootDeviceName: aws.String("/dev/sda1")}}, "/dev/sda1", false},
		{"no image", nil, "", true},
		{"no root device name", []*ec2.Image{{}}, "", true},
		{"empty root device name", []*ec2.Image{{RootDeviceName: aws.String("")}}, "", true},
	}
	for _, c := range cases {
		got, err := imageRootDeviceName("ami-test", c.images)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("%s: got (%q, %v), want (%q, error=%v)", c.name, got, err, c.want, c.wantErr)
		}
	}
}

package resources

import (
	"testing"

	typesv2 "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
)

func TestExtractRootDiskSizeGiB(t *testing.T) {
	root := aws.String("/dev/sda1")
	for _, tc := range []struct {
		name  string
		image *ec2.Image
		want  string
	}{
		{"root snapshot size", &ec2.Image{RootDeviceName: root, BlockDeviceMappings: []*ec2.BlockDeviceMapping{
			{DeviceName: aws.String("/dev/sdb"), Ebs: &ec2.EbsBlockDevice{VolumeSize: aws.Int64(100)}},
			{DeviceName: root, Ebs: &ec2.EbsBlockDevice{VolumeSize: aws.Int64(8)}},
		}}, "8"},
		{"instance store root", &ec2.Image{RootDeviceName: root, BlockDeviceMappings: []*ec2.BlockDeviceMapping{
			{DeviceName: root, VirtualName: aws.String("ephemeral0")},
		}}, "0"},
		{"no root mapping", &ec2.Image{RootDeviceName: root}, "0"},
		{"no root device name", &ec2.Image{}, "0"},
	} {
		if got := extractRootDiskSizeGiB(tc.image); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAwsInstanceStorageSizeGiB(t *testing.T) {
	total := int64(75)
	if got := awsInstanceStorageSizeGiB(&typesv2.InstanceStorageInfo{TotalSizeInGB: &total}); got != "70" {
		t.Errorf("75 GB: got %q, want 70", got)
	}
	if got := awsInstanceStorageSizeGiB(nil); got != "0" {
		t.Errorf("no instance store: got %q, want 0", got)
	}
}

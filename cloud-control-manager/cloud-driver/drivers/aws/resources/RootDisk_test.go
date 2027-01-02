package resources

import (
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
)

func awsTestMapping(device, volumeId string) *ec2.InstanceBlockDeviceMapping {
	return &ec2.InstanceBlockDeviceMapping{
		DeviceName: aws.String(device),
		Ebs:        &ec2.EbsInstanceBlockDevice{VolumeId: aws.String(volumeId)},
	}
}

func TestFindAwsRootDiskIndex(t *testing.T) {
	tests := []struct {
		name     string
		mappings []*ec2.InstanceBlockDeviceMapping
		rootName string
		want     int
	}{
		{"root listed first", []*ec2.InstanceBlockDeviceMapping{awsTestMapping("/dev/xvda", "vol-root"), awsTestMapping("/dev/sdf", "vol-data")}, "/dev/xvda", 0},
		{"root listed after data disk", []*ec2.InstanceBlockDeviceMapping{awsTestMapping("/dev/sdf", "vol-data"), awsTestMapping("/dev/sda1", "vol-root")}, "/dev/sda1", 1},
		{"unknown root name falls back to first", []*ec2.InstanceBlockDeviceMapping{awsTestMapping("/dev/sdf", "vol-a"), awsTestMapping("/dev/sdg", "vol-b")}, "", 0},
		{"no match falls back to first usable", []*ec2.InstanceBlockDeviceMapping{{DeviceName: aws.String("/dev/sdx")}, awsTestMapping("/dev/sdf", "vol-a")}, "/dev/xvda", 1},
		{"skips nil and unusable mappings", []*ec2.InstanceBlockDeviceMapping{nil, {DeviceName: aws.String("/dev/xvda")}, awsTestMapping("/dev/sdf", "vol-a")}, "/dev/xvda", 2},
		{"no usable mapping", []*ec2.InstanceBlockDeviceMapping{{DeviceName: aws.String("/dev/xvda")}}, "/dev/xvda", -1},
		{"empty list", nil, "/dev/xvda", -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := findAwsRootDiskIndex(tt.mappings, tt.rootName); got != tt.want {
				t.Errorf("findAwsRootDiskIndex() = %d, want %d", got, tt.want)
			}
		})
	}
}

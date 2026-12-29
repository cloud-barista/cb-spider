package resources

import (
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
)

// The image Name is the AMI ID, the same as the IId.
func TestExtractImageDescribeInfoName(t *testing.T) {
	info := ExtractImageDescribeInfo(&ec2.Image{
		ImageId:         aws.String("ami-05235a8b272ee7f7e"),
		Name:            aws.String("Deep Learning Base Neuron AMI (Ubuntu 22.04) 20260511"),
		Architecture:    aws.String("x86_64"),
		PlatformDetails: aws.String("Linux/UNIX"),
		State:           aws.String("available"),
	})
	if info.Name != "ami-05235a8b272ee7f7e" || info.IId.SystemId != info.Name || info.IId.NameId != info.Name {
		t.Errorf("Name = %q, IId = %+v, want the AMI ID", info.Name, info.IId)
	}
}

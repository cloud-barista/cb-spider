package resources

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/request"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/ec2"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
)

// fakeEC2 returns an EC2 client whose requests never leave the process:
// handle fills the output (r.Data) or sets r.Error for each operation.
func fakeEC2(t *testing.T, handle func(r *request.Request)) *ec2.EC2 {
	t.Helper()
	sess, err := session.NewSession(&aws.Config{
		Region:      aws.String("us-east-1"),
		Credentials: credentials.NewStaticCredentials("test", "test", ""),
		MaxRetries:  aws.Int(0),
	})
	if err != nil {
		t.Fatal(err)
	}
	client := ec2.New(sess)
	client.Handlers.Send.Clear()
	client.Handlers.Unmarshal.Clear()
	client.Handlers.UnmarshalMeta.Clear()
	client.Handlers.UnmarshalError.Clear()
	client.Handlers.ValidateResponse.Clear()
	client.Handlers.Retry.Clear()
	client.Handlers.Send.PushBack(func(r *request.Request) {
		r.HTTPResponse = &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(nil))}
		handle(r)
	})
	return client
}

// TestListVPCKeepsVPCWhoseSubnetsFail checks that ListVPC builds its items from the DescribeVpcs
// result (no per-VPC DescribeVpcs that a deleted VPC would fail, #2027) and keeps a VPC whose
// subnet lookup fails, with a LookupError.
func TestListVPCKeepsVPCWhoseSubnetsFail(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	describeVpcsCalls := 0
	client := fakeEC2(t, func(r *request.Request) {
		switch out := r.Data.(type) {
		case *ec2.DescribeVpcsOutput:
			describeVpcsCalls++
			out.Vpcs = []*ec2.Vpc{
				{VpcId: aws.String("vpc-1"), CidrBlock: aws.String("10.0.0.0/16"), Tags: []*ec2.Tag{{Key: aws.String("Name"), Value: aws.String("one")}}},
				{VpcId: aws.String("vpc-2"), CidrBlock: aws.String("10.1.0.0/16")},
			}
		case *ec2.DescribeSubnetsOutput:
			if strings.Contains(r.Params.(*ec2.DescribeSubnetsInput).GoString(), "vpc-2") {
				r.Error = awserr.New("InternalError", "subnet backend error", nil)
				return
			}
			out.Subnets = []*ec2.Subnet{{SubnetId: aws.String("subnet-1"), VpcId: aws.String("vpc-1"), CidrBlock: aws.String("10.0.1.0/24"), AvailabilityZone: aws.String("us-east-1a")}}
		case *ec2.DescribeTagsOutput:
		default:
			t.Errorf("unexpected operation %s", r.Operation.Name)
		}
	})
	handler := &AwsVPCHandler{Client: client, TagHandler: &AwsTagHandler{Client: client}}

	list, err := handler.ListVPC()
	if err != nil {
		t.Fatalf("ListVPC failed: %v", err)
	}
	if describeVpcsCalls != 1 {
		t.Errorf("DescribeVpcs called %d times, want 1", describeVpcsCalls)
	}
	if len(list) != 2 {
		t.Fatalf("got %d VPCs, want 2", len(list))
	}
	if list[0].IId.NameId != "one" || len(list[0].SubnetInfoList) != 1 {
		t.Errorf("vpc-1 = %+v with %d subnets, want name one and 1 subnet", list[0].IId, len(list[0].SubnetInfoList))
	}
	lookupErr := ""
	for _, kv := range list[1].KeyValueList {
		if kv.Key == vpcLookupErrorKey {
			lookupErr = kv.Value
		}
	}
	if !strings.Contains(lookupErr, "failed to list the subnets") || !strings.Contains(lookupErr, "subnet backend error") {
		t.Errorf("vpc-2 %s = %q, want the subnet error", vpcLookupErrorKey, lookupErr)
	}
}

// TestListVPCReportsTagLookupError checks that ListVPC reports a failed tag lookup in the VPC's
// LookupError (joined with a subnet failure into one entry) instead of returning it without tags.
func TestListVPCReportsTagLookupError(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	client := fakeEC2(t, func(r *request.Request) {
		switch out := r.Data.(type) {
		case *ec2.DescribeVpcsOutput:
			out.Vpcs = []*ec2.Vpc{
				{VpcId: aws.String("vpc-1"), CidrBlock: aws.String("10.0.0.0/16")},
				{VpcId: aws.String("vpc-2"), CidrBlock: aws.String("10.1.0.0/16")},
			}
		case *ec2.DescribeSubnetsOutput:
			if strings.Contains(r.Params.(*ec2.DescribeSubnetsInput).GoString(), "vpc-2") {
				r.Error = awserr.New("InternalError", "subnet backend error", nil)
			}
		case *ec2.DescribeTagsOutput:
			r.Error = awserr.New("RequestLimitExceeded", "tag backend error", nil)
		default:
			t.Errorf("unexpected operation %s", r.Operation.Name)
		}
	})
	handler := &AwsVPCHandler{Client: client, TagHandler: &AwsTagHandler{Client: client}}

	list, err := handler.ListVPC()
	if err != nil {
		t.Fatalf("ListVPC failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d VPCs, want 2", len(list))
	}
	for i, wants := range [][]string{
		{"failed to list the tags", "tag backend error"},
		{"failed to list the subnets", "subnet backend error", "; failed to list the tags"},
	} {
		var values []string
		for _, kv := range list[i].KeyValueList {
			if kv.Key == listLookupErrorKey {
				values = append(values, kv.Value)
			}
		}
		if len(values) != 1 {
			t.Fatalf("%s has %d LookupError entries, want 1: %v", list[i].IId.SystemId, len(values), values)
		}
		for _, want := range wants {
			if !strings.Contains(values[0], want) {
				t.Errorf("%s LookupError = %q, want it to contain %q", list[i].IId.SystemId, values[0], want)
			}
		}
	}
}

// TestItemTagsIgnoresNotFound checks that a tag lookup of a resource that is gone leaves the
// tags empty without a LookupError.
func TestItemTagsIgnoresNotFound(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	client := fakeEC2(t, func(r *request.Request) {
		r.Error = awserr.New("InvalidVpcID.NotFound", "the vpc does not exist", nil)
	})
	var kvList []irs.KeyValue
	tags := itemTags(&AwsTagHandler{Client: client}, irs.VPC, irs.IID{SystemId: "vpc-gone"}, &kvList)
	if len(tags) != 0 || len(kvList) != 0 {
		t.Errorf("tags = %v, KeyValueList = %v; want both empty for a not-found tag lookup", tags, kvList)
	}
}

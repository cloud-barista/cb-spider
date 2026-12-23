package resources

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/request"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/elbv2"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
)

// fakeELBV2 returns an ELBV2 client whose requests never leave the process:
// handle fills the output (r.Data) or sets r.Error for each operation.
func fakeELBV2(t *testing.T, handle func(r *request.Request)) *elbv2.ELBV2 {
	t.Helper()
	sess, err := session.NewSession(&aws.Config{
		Region:      aws.String("us-east-1"),
		Credentials: credentials.NewStaticCredentials("test", "test", ""),
		MaxRetries:  aws.Int(0),
	})
	if err != nil {
		t.Fatal(err)
	}
	client := elbv2.New(sess)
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

func TestListNLBKeepsNLBWhoseDetailsFail(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	created := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	lb := func(name string) *elbv2.LoadBalancer {
		return &elbv2.LoadBalancer{
			LoadBalancerName: aws.String(name),
			LoadBalancerArn:  aws.String("arn:" + name),
			VpcId:            aws.String("vpc-1"),
			Type:             aws.String("network"),
			CreatedTime:      aws.Time(created),
			DNSName:          aws.String(name + ".elb"),
		}
	}
	client := fakeELBV2(t, func(r *request.Request) {
		switch out := r.Data.(type) {
		case *elbv2.DescribeLoadBalancersOutput:
			out.LoadBalancers = []*elbv2.LoadBalancer{lb("ok-nlb"), lb("bad-nlb"),
				{LoadBalancerName: aws.String("alb"), LoadBalancerArn: aws.String("arn:alb"), Type: aws.String("application")}}
		case *elbv2.DescribeTargetGroupsOutput:
			if aws.StringValue(r.Params.(*elbv2.DescribeTargetGroupsInput).Names[0]) == "bad-nlb" {
				r.Error = awserr.New("Throttling", "Rate exceeded", nil)
			}
		case *elbv2.DescribeListenersOutput:
			// no listener
		case *elbv2.DescribeTagsOutput:
			// AWS returns one tag description per requested load balancer, also when it has no tags.
			for _, arn := range r.Params.(*elbv2.DescribeTagsInput).ResourceArns {
				out.TagDescriptions = append(out.TagDescriptions, &elbv2.TagDescription{ResourceArn: arn})
			}
		default:
			t.Errorf("unexpected operation %s", r.Operation.Name)
		}
	})
	handler := &AwsNLBHandler{Client: client, TagHandler: &AwsTagHandler{NLBClient: client}}

	list, err := handler.ListNLB()
	if err != nil {
		t.Fatalf("ListNLB failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d NLBs, want 2 (the application LB is skipped)", len(list))
	}
	lookupErr := func(info *irs.NLBInfo) string {
		for _, kv := range info.KeyValueList {
			if kv.Key == nlbLookupErrorKey {
				return kv.Value
			}
		}
		return ""
	}
	if list[0].IId.NameId != "ok-nlb" || lookupErr(list[0]) != "" {
		t.Errorf("ok-nlb: got %+v, want no %s", list[0].IId, nlbLookupErrorKey)
	}
	bad := list[1]
	if bad.IId.NameId != "bad-nlb" || bad.IId.SystemId != "arn:bad-nlb" || bad.VpcIID.SystemId != "vpc-1" || !bad.CreatedTime.Equal(created) {
		t.Errorf("bad-nlb base fields: got %+v", bad)
	}
	if got := lookupErr(bad); !strings.Contains(got, "failed to get the target group of NLB bad-nlb") || !strings.Contains(got, "Rate exceeded") {
		t.Errorf("bad-nlb: %s = %q, want the target group error", nlbLookupErrorKey, got)
	}
}

func TestAwsNLBBaseInfoNilFields(t *testing.T) {
	info := awsNLBBaseInfo(&elbv2.LoadBalancer{})
	if info.IId.NameId != "" || info.Type != "PUBLIC" || info.Scope != "REGION" {
		t.Errorf("got %+v", info)
	}
}

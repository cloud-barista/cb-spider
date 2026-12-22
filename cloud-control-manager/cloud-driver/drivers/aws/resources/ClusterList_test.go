package resources

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/request"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/eks"
	"github.com/aws/aws-sdk-go/service/elbv2"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
)

// fakeEKS returns an EKS client whose requests never leave the process:
// handle fills the output (r.Data) or sets r.Error for each operation.
func fakeEKS(t *testing.T, handle func(r *request.Request)) *eks.EKS {
	t.Helper()
	sess, err := session.NewSession(&aws.Config{
		Region:      aws.String("us-east-1"),
		Credentials: credentials.NewStaticCredentials("test", "test", ""),
		MaxRetries:  aws.Int(0),
	})
	if err != nil {
		t.Fatal(err)
	}
	client := eks.New(sess)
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

// TestListClusterReadsEveryPageAndKeepsFailedClusters checks that ListCluster reads
// every ListClusters page, and keeps a cluster whose DescribeCluster fails, with a LookupError.
func TestListClusterReadsEveryPageAndKeepsFailedClusters(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	client := fakeEKS(t, func(r *request.Request) {
		switch out := r.Data.(type) {
		case *eks.ListClustersOutput:
			if r.Params.(*eks.ListClustersInput).NextToken == nil {
				out.Clusters = aws.StringSlice([]string{"c1", "c2"})
				out.NextToken = aws.String("page2")
			} else {
				out.Clusters = aws.StringSlice([]string{"c3"})
			}
		case *eks.DescribeClusterOutput:
			r.Error = awserr.New("Throttling", "Rate exceeded", nil)
		default:
			t.Errorf("unexpected operation %s", r.Operation.Name)
		}
	})
	handler := &AwsClusterHandler{Client: client}

	list, err := handler.ListCluster()
	if err != nil {
		t.Fatalf("ListCluster failed: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("got %d clusters, want 3 (both pages, failed lookups kept)", len(list))
	}
	for i, want := range []string{"c1", "c2", "c3"} {
		got := list[i]
		if got.IId.SystemId != want {
			t.Errorf("cluster %d: SystemId = %q, want %q", i, got.IId.SystemId, want)
		}
		lookupErr := ""
		for _, kv := range got.KeyValueList {
			if kv.Key == clusterLookupErrorKey {
				lookupErr = kv.Value
			}
		}
		if !strings.Contains(lookupErr, "failed to describe cluster "+want) || !strings.Contains(lookupErr, "Rate exceeded") {
			t.Errorf("cluster %s: %s = %q, want the DescribeCluster error", want, clusterLookupErrorKey, lookupErr)
		}
	}
}

// TestListClusterLeavesOutDeletedCluster checks that ListCluster leaves out a cluster that was
// deleted after ListClusters (ResourceNotFoundException), and keeps one whose lookup fails otherwise.
func TestListClusterLeavesOutDeletedCluster(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	client := fakeEKS(t, func(r *request.Request) {
		switch out := r.Data.(type) {
		case *eks.ListClustersOutput:
			out.Clusters = aws.StringSlice([]string{"gone", "busy"})
		case *eks.DescribeClusterOutput:
			if aws.StringValue(r.Params.(*eks.DescribeClusterInput).Name) == "gone" {
				r.Error = awserr.New(eks.ErrCodeResourceNotFoundException, "No cluster found for name: gone.", nil)
			} else {
				r.Error = awserr.New("Throttling", "Rate exceeded", nil)
			}
		default:
			t.Errorf("unexpected operation %s", r.Operation.Name)
		}
	})
	handler := &AwsClusterHandler{Client: client}

	list, err := handler.ListCluster()
	if err != nil {
		t.Fatalf("ListCluster failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "busy" {
		t.Fatalf("got %+v, want only the busy cluster", list)
	}
}

func TestAwsNotFoundHelpers(t *testing.T) {
	if !isAwsVolumeNotFound(awserr.New("404", "[vol-1] Volume Not Found", nil)) ||
		!isAwsVolumeNotFound(fmt.Errorf("wrapped: %w", awserr.New("InvalidVolume.NotFound", "gone", nil))) {
		t.Error("isAwsVolumeNotFound missed a not-found error")
	}
	if isAwsVolumeNotFound(awserr.New("Throttling", "Rate exceeded", nil)) {
		t.Error("isAwsVolumeNotFound matched a throttling error")
	}
	if !isAwsLoadBalancerNotFound(fmt.Errorf("failed to get the listener of NLB a: %w",
		awserr.New(elbv2.ErrCodeLoadBalancerNotFoundException, "gone", nil))) {
		t.Error("isAwsLoadBalancerNotFound missed a wrapped LoadBalancerNotFound error")
	}
	if isAwsLoadBalancerNotFound(awserr.New(elbv2.ErrCodeTargetGroupNotFoundException, "gone", nil)) {
		t.Error("isAwsLoadBalancerNotFound matched a target group error")
	}
}

// TestConvertNodeGroupWithoutInstanceTypes checks that a node group whose launch template sets the
// instance type (instanceTypes is null) and whose Auto Scaling group list is still empty does not panic.
func TestConvertNodeGroupWithoutInstanceTypes(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	handler := &AwsClusterHandler{}
	info, err := handler.convertNodeGroup(&eks.DescribeNodegroupOutput{Nodegroup: &eks.Nodegroup{
		NodegroupName: aws.String("ng-1"),
		Status:        aws.String("CREATING"),
		Resources:     &eks.NodegroupResources{AutoScalingGroups: []*eks.AutoScalingGroup{}},
		ScalingConfig: &eks.NodegroupScalingConfig{DesiredSize: aws.Int64(1), MinSize: aws.Int64(1), MaxSize: aws.Int64(2)},
	}})
	if err != nil {
		t.Fatalf("convertNodeGroup failed: %v", err)
	}
	if info.IId.SystemId != "ng-1" || info.VMSpecName != "" || info.MaxNodeSize != 2 {
		t.Errorf("got IID %+v, spec %q, max %d", info.IId, info.VMSpecName, info.MaxNodeSize)
	}
}

// TestClusterListIIDReadsEveryPage checks that ListIID reads every ListClusters page.
func TestClusterListIIDReadsEveryPage(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	client := fakeEKS(t, func(r *request.Request) {
		out, ok := r.Data.(*eks.ListClustersOutput)
		if !ok {
			t.Errorf("unexpected operation %s", r.Operation.Name)
			return
		}
		if r.Params.(*eks.ListClustersInput).NextToken == nil {
			out.Clusters = aws.StringSlice([]string{"c1"})
			out.NextToken = aws.String("page2")
		} else {
			out.Clusters = aws.StringSlice([]string{"c2"})
		}
	})
	iids, err := (&AwsClusterHandler{Client: client}).ListIID()
	if err != nil {
		t.Fatalf("ListIID failed: %v", err)
	}
	if len(iids) != 2 || iids[1].SystemId != "c2" {
		t.Fatalf("got %d IIDs, want c1 and c2", len(iids))
	}
}

// TestListNodeGroupKeepsFailedAndDropsGone checks that ListNodeGroup leaves out a node group
// deleted after the list call (404) and keeps one whose lookup fails otherwise, with a LookupError.
func TestListNodeGroupKeepsFailedAndDropsGone(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	client := fakeEKS(t, func(r *request.Request) {
		switch out := r.Data.(type) {
		case *eks.ListNodegroupsOutput:
			out.Nodegroups = aws.StringSlice([]string{"ng-gone", "ng-bad"})
		case *eks.DescribeNodegroupOutput:
			if aws.StringValue(r.Params.(*eks.DescribeNodegroupInput).NodegroupName) == "ng-gone" {
				r.Error = awserr.New(eks.ErrCodeResourceNotFoundException, "no node group", nil)
			} else {
				r.Error = awserr.New(eks.ErrCodeServerException, "eks backend error", nil)
			}
		default:
			t.Errorf("unexpected operation %s", r.Operation.Name)
		}
	})
	list, err := (&AwsClusterHandler{Client: client}).ListNodeGroup(irs.IID{SystemId: "c1"})
	if err != nil {
		t.Fatalf("ListNodeGroup failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "ng-bad" || !hasLookupError(list[0].KeyValueList) {
		t.Fatalf("got %d node groups, want only ng-bad with a LookupError", len(list))
	}
}

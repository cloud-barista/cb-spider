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
	"github.com/aws/aws-sdk-go/service/eks"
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
		if !strings.Contains(lookupErr, "Rate exceeded") {
			t.Errorf("cluster %s: %s = %q, want the DescribeCluster error", want, clusterLookupErrorKey, lookupErr)
		}
	}
}

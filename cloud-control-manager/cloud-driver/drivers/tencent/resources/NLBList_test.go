package resources

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	clb "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/clb/v20180317"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"
	cvm "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cvm/v20170312"
	tencentvpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

// fakeTencentProfile points a Tencent client at a local test server.
func fakeTencentProfile(srv *httptest.Server) *profile.ClientProfile {
	cpf := profile.NewClientProfile()
	cpf.HttpProfile.Scheme = "HTTP"
	cpf.HttpProfile.Endpoint = strings.TrimPrefix(srv.URL, "http://")
	return cpf
}

// TestListNLBKeepsNLBWhoseDetailsFail checks that ListNLB keeps an NLB whose VPC lookup
// fails, with the fields of the DescribeLoadBalancers item and a LookupError.
func TestListNLBKeepsNLBWhoseDetailsFail(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch action := r.Header.Get("X-TC-Action"); action {
		case "DescribeLoadBalancers":
			_, _ = w.Write([]byte(`{"Response":{"TotalCount":1,"RequestId":"r1","LoadBalancerSet":[{` +
				`"LoadBalancerId":"lb-1","LoadBalancerName":"nlb-1","LoadBalancerType":"OPEN","VpcId":"vpc-1",` +
				`"CreateTime":"2026-12-22 01:02:03","Tags":[{"TagKey":"k","TagValue":"v"}]}]}}`))
		case "DescribeVpcs":
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InternalError","Message":"vpc backend error"},"RequestId":"r2"}}`))
		default:
			t.Errorf("unexpected action %s", action)
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InvalidAction","Message":"unexpected"},"RequestId":"r3"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	cred := common.NewCredential("id", "key")
	clbClient, err := clb.NewClient(cred, "ap-test", fakeTencentProfile(srv))
	if err != nil {
		t.Fatal(err)
	}
	vpcClient, err := tencentvpc.NewClient(cred, "ap-test", fakeTencentProfile(srv))
	if err != nil {
		t.Fatal(err)
	}
	handler := &TencentNLBHandler{Client: clbClient, VpcClient: vpcClient}

	list, err := handler.ListNLB()
	if err != nil {
		t.Fatalf("ListNLB failed: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d NLBs, want 1", len(list))
	}
	nlb := list[0]
	if nlb.IId.SystemId != "lb-1" || nlb.IId.NameId != "nlb-1" || nlb.VpcIID.SystemId != "vpc-1" ||
		nlb.Type != Spider_LoadBalancerType_PUBLIC || nlb.CreatedTime.IsZero() {
		t.Errorf("base fields = %+v, %+v, %q, %v", nlb.IId, nlb.VpcIID, nlb.Type, nlb.CreatedTime)
	}
	if len(nlb.TagList) != 1 || nlb.TagList[0].Key != "k" {
		t.Errorf("TagList = %+v, want the k tag", nlb.TagList)
	}
	lookupErr := ""
	for _, kv := range nlb.KeyValueList {
		if kv.Key == nlbLookupErrorKey {
			lookupErr = kv.Value
		}
	}
	if !strings.Contains(lookupErr, "failed to get the VPC vpc-1 of NLB lb-1") || !strings.Contains(lookupErr, "vpc backend error") {
		t.Errorf("%s = %q, want the VPC error", nlbLookupErrorKey, lookupErr)
	}
}

// TestListNLBHandlesNotFound checks that ListNLB keeps an NLB whose VPC is gone without
// reporting the VPC as a lookup failure, and leaves out an NLB deleted after the list.
func TestListNLBHandlesNotFound(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		switch action := r.Header.Get("X-TC-Action"); action {
		case "DescribeLoadBalancers":
			switch {
			case strings.Contains(string(body), `"lb-2"`):
				// lb-2 was deleted after the list call: a lookup by its ID returns nothing.
				_, _ = w.Write([]byte(`{"Response":{"TotalCount":0,"LoadBalancerSet":[],"RequestId":"r6"}}`))
			case strings.Contains(string(body), `"lb-1"`):
				_, _ = w.Write([]byte(`{"Response":{"TotalCount":1,"RequestId":"r7","LoadBalancerSet":[` +
					`{"LoadBalancerId":"lb-1","LoadBalancerName":"nlb-1","LoadBalancerType":"OPEN","VpcId":"vpc-gone","CreateTime":"2026-12-22 01:02:03"}]}}`))
			default:
				_, _ = w.Write([]byte(`{"Response":{"TotalCount":2,"RequestId":"r1","LoadBalancerSet":[` +
					`{"LoadBalancerId":"lb-1","LoadBalancerName":"nlb-1","LoadBalancerType":"OPEN","VpcId":"vpc-gone","CreateTime":"2026-12-22 01:02:03"},` +
					`{"LoadBalancerId":"lb-2","LoadBalancerName":"nlb-2","LoadBalancerType":"OPEN","VpcId":"vpc-gone","CreateTime":"2026-12-22 01:02:03"}]}}`))
			}
		case "DescribeVpcs":
			_, _ = w.Write([]byte(`{"Response":{"TotalCount":0,"VpcSet":[],"RequestId":"r2"}}`))
		case "DescribeListeners":
			if strings.Contains(string(body), `"lb-2"`) {
				_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InvalidParameter.LBIdNotFound","Message":"LB id not found"},"RequestId":"r3"}}`))
			} else {
				_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InternalError","Message":"listener backend error"},"RequestId":"r4"}}`))
			}
		default:
			t.Errorf("unexpected action %s", action)
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InvalidAction","Message":"unexpected"},"RequestId":"r5"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	cred := common.NewCredential("id", "key")
	clbClient, err := clb.NewClient(cred, "ap-test", fakeTencentProfile(srv))
	if err != nil {
		t.Fatal(err)
	}
	vpcClient, err := tencentvpc.NewClient(cred, "ap-test", fakeTencentProfile(srv))
	if err != nil {
		t.Fatal(err)
	}
	handler := &TencentNLBHandler{Client: clbClient, VpcClient: vpcClient}

	list, err := handler.ListNLB()
	if err != nil {
		t.Fatalf("ListNLB failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "lb-1" {
		t.Fatalf("got %+v, want only lb-1 (lb-2 is gone)", list)
	}
	lookupErr := ""
	for _, kv := range list[0].KeyValueList {
		if kv.Key == nlbLookupErrorKey {
			lookupErr = kv.Value
		}
	}
	// The gone VPC is not a lookup failure: the reported error is the next lookup's (the listener).
	if strings.Contains(lookupErr, "VPC") || !strings.Contains(lookupErr, "failed to get the listener of NLB lb-1") {
		t.Errorf("%s = %q, want the listener error only", nlbLookupErrorKey, lookupErr)
	}
}

// TestConvertImageKeepsImageWithoutTags checks that a private image made outside Spider
// (no tags) is converted, and that the source VM comes from the source VM tag.
func TestConvertImageKeepsImageWithoutTags(t *testing.T) {
	untagged := convertImageSetToMyImageInfo(&cvm.Image{
		ImageId:     common.StringPtr("img-1"),
		ImageName:   common.StringPtr("console-image"),
		CreatedTime: common.StringPtr("2026-12-22T01:02:03Z"),
		ImageState:  common.StringPtr("NORMAL"),
	})
	if untagged.IId.SystemId != "img-1" || untagged.SourceVM.SystemId != "" {
		t.Errorf("untagged image = %+v, source VM %+v", untagged.IId, untagged.SourceVM)
	}

	tagged := convertImageSetToMyImageInfo(&cvm.Image{
		ImageId:     common.StringPtr("img-2"),
		ImageName:   common.StringPtr("spider-image"),
		CreatedTime: common.StringPtr("2026-12-22T01:02:03Z"),
		ImageState:  common.StringPtr("NORMAL"),
		Tags: []*cvm.Tag{
			{Key: common.StringPtr("owner"), Value: common.StringPtr("me")},
			{Key: common.StringPtr(IMAGE_TAG_SOURCE_VM), Value: common.StringPtr("ins-1")},
		},
	})
	if tagged.SourceVM.SystemId != "ins-1" {
		t.Errorf("SourceVM = %q, want ins-1 (the source VM tag, not the first tag)", tagged.SourceVM.SystemId)
	}
	if len(tagged.TagList) != 1 || tagged.TagList[0].Key != "owner" {
		t.Errorf("TagList = %+v, want only the owner tag", tagged.TagList)
	}
}

// TestDescribeImagesReadsEveryPage checks that DescribeImages reads every page instead of
// returning only the first 20 images.
func TestDescribeImagesReadsEveryPage(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		calls++
		if strings.Contains(string(body), `"Offset":0`) {
			_, _ = w.Write([]byte(`{"Response":{"TotalCount":2,"RequestId":"r1","ImageSet":[{"ImageId":"img-1"}]}}`))
		} else {
			_, _ = w.Write([]byte(`{"Response":{"TotalCount":2,"RequestId":"r2","ImageSet":[{"ImageId":"img-2"}]}}`))
		}
	}))
	t.Cleanup(srv.Close)
	client, err := cvm.NewClient(common.NewCredential("id", "key"), "ap-test", fakeTencentProfile(srv))
	if err != nil {
		t.Fatal(err)
	}
	images, err := DescribeImages(client, nil, []string{"PUBLIC_IMAGE"})
	if err != nil {
		t.Fatalf("DescribeImages failed: %v", err)
	}
	if len(images) != 2 || calls != 2 || *images[1].ImageId != "img-2" {
		t.Fatalf("got %d images in %d calls, want img-1 and img-2 in 2 calls", len(images), calls)
	}
}

// TestListSecurityKeepsGroupWhoseRulesFail checks that ListSecurity builds items from the list
// result, leaves out a group deleted after the list call and keeps one whose rules fail otherwise.
func TestListSecurityKeepsGroupWhoseRulesFail(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body, _ := io.ReadAll(r.Body)
		switch action := r.Header.Get("X-TC-Action"); action {
		case "DescribeSecurityGroups":
			_, _ = w.Write([]byte(`{"Response":{"TotalCount":3,"RequestId":"r1","SecurityGroupSet":[` +
				`{"SecurityGroupId":"sg-ok","SecurityGroupName":"ok"},` +
				`{"SecurityGroupId":"sg-gone","SecurityGroupName":"gone"},` +
				`{"SecurityGroupId":"sg-bad","SecurityGroupName":"bad"}]}}`))
		case "DescribeSecurityGroupPolicies":
			switch {
			case strings.Contains(string(body), `"sg-gone"`):
				_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"ResourceNotFound","Message":"sg not found"},"RequestId":"r2"}}`))
			case strings.Contains(string(body), `"sg-bad"`):
				_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InternalError","Message":"policy backend error"},"RequestId":"r3"}}`))
			default:
				_, _ = w.Write([]byte(`{"Response":{"SecurityGroupPolicySet":{"Ingress":[],"Egress":[]},"RequestId":"r4"}}`))
			}
		default:
			t.Errorf("unexpected action %s", action)
			_, _ = w.Write([]byte(`{"Response":{"Error":{"Code":"InvalidAction","Message":"unexpected"},"RequestId":"r5"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	vpcClient, err := tencentvpc.NewClient(common.NewCredential("id", "key"), "ap-test", fakeTencentProfile(srv))
	if err != nil {
		t.Fatal(err)
	}
	list, err := (&TencentSecurityHandler{Client: vpcClient}).ListSecurity()
	if err != nil {
		t.Fatalf("ListSecurity failed: %v", err)
	}
	if len(list) != 2 || list[0].IId.SystemId != "sg-ok" || list[1].IId.SystemId != "sg-bad" {
		t.Fatalf("got %d groups, want sg-ok and sg-bad", len(list))
	}
	lookupErr := ""
	for _, kv := range list[1].KeyValueList {
		if kv.Key == "LookupError" {
			lookupErr = kv.Value
		}
	}
	if !strings.Contains(lookupErr, "policy backend error") {
		t.Errorf("sg-bad LookupError = %q, want the policy error", lookupErr)
	}
}

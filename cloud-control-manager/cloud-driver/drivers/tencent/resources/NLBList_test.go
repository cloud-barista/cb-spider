package resources

import (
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
	if !strings.Contains(lookupErr, "vpc backend error") {
		t.Errorf("%s = %q, want the VPC error", nlbLookupErrorKey, lookupErr)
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

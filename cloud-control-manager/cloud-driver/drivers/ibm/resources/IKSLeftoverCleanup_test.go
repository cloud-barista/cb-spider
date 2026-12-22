package resources

import (
	"testing"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
)

const (
	testIKSClusterID = "dcgfjg6w016ob2etl2o0"
	testIKSVPCID     = "r014-108ea969-ad40-44f9-8e59-953c84242fdb"
)

func TestIKSClusterIDOfLoadBalancer(t *testing.T) {
	cases := []struct {
		name   string
		wantID string
		wantOK bool
	}{
		{"kube-" + testIKSClusterID + "-ingress-public", testIKSClusterID, true},
		{"kube-" + testIKSClusterID + "-5f2c1d", testIKSClusterID, true},
		{"kube-" + testIKSClusterID, "", false},
		{"kube-short-ingress-public", "", false},
		{"my-nlb", "", false},
		{"kube-vpegw-" + testIKSVPCID, "", false},
	}
	for _, c := range cases {
		id, ok := iksClusterIDOfLoadBalancer(c.name)
		if id != c.wantID || ok != c.wantOK {
			t.Errorf("iksClusterIDOfLoadBalancer(%q) = (%q, %v), want (%q, %v)", c.name, id, ok, c.wantID, c.wantOK)
		}
	}
}

func TestIKSClusterIDOfSecurityGroup(t *testing.T) {
	cases := []struct {
		name   string
		wantID string
		wantOK bool
	}{
		{"kube-lbaas-" + testIKSClusterID, testIKSClusterID, true},
		{"kube-" + testIKSClusterID, testIKSClusterID, true},
		{"kube-vpegw-" + testIKSVPCID, "", false},
		{"kube-lbaas-" + testIKSClusterID + "-x", "", false},
		{"washtub-ovary-synergy-monitor", "", false},
	}
	for _, c := range cases {
		id, ok := iksClusterIDOfSecurityGroup(c.name)
		if id != c.wantID || ok != c.wantOK {
			t.Errorf("iksClusterIDOfSecurityGroup(%q) = (%q, %v), want (%q, %v)", c.name, id, ok, c.wantID, c.wantOK)
		}
	}
}

func TestIsIKSEndpointGateway(t *testing.T) {
	cases := []struct {
		name  string
		vpcID string
		want  bool
	}{
		{"iks-api-" + testIKSVPCID, testIKSVPCID, true},
		{"iks-cos-config-" + testIKSVPCID, testIKSVPCID, true},
		{"iks-api-r014-other-vpc", testIKSVPCID, false},
		{"iks--" + testIKSVPCID, testIKSVPCID, false},
		{"iks-" + testIKSVPCID, testIKSVPCID, false},
		{"my-vpe", testIKSVPCID, false},
		{"iks-api-", "", false},
	}
	for _, c := range cases {
		if got := isIKSEndpointGateway(c.name, c.vpcID); got != c.want {
			t.Errorf("isIKSEndpointGateway(%q, %q) = %v, want %v", c.name, c.vpcID, got, c.want)
		}
	}
	if !isIKSEndpointGatewaySecurityGroup("kube-vpegw-"+testIKSVPCID, testIKSVPCID) {
		t.Error("kube-vpegw-<vpcID> must be the IKS endpoint gateway security group")
	}
	if isIKSEndpointGatewaySecurityGroup("kube-vpegw-r014-other", testIKSVPCID) {
		t.Error("kube-vpegw of another VPC must not match")
	}
}

func TestIKSClusterIDOfEndpointGateway(t *testing.T) {
	cases := []struct {
		name   string
		wantID string
		wantOK bool
	}{
		{"iks-" + testIKSClusterID, testIKSClusterID, true},
		{"iks-api-" + testIKSVPCID, "", false},
		{"iks-short", "", false},
		{"my-vpe", "", false},
	}
	for _, c := range cases {
		id, ok := iksClusterIDOfEndpointGateway(c.name)
		if id != c.wantID || ok != c.wantOK {
			t.Errorf("iksClusterIDOfEndpointGateway(%q) = (%q, %v), want (%q, %v)", c.name, id, ok, c.wantID, c.wantOK)
		}
	}
}

func TestLoadBalancerInSubnets(t *testing.T) {
	lb := vpcv1.LoadBalancer{Subnets: []vpcv1.SubnetReference{{ID: core.StringPtr("s1")}}}
	if !loadBalancerInSubnets(lb, map[string]bool{"s1": true}) {
		t.Error("load balancer in s1 must be found in {s1}")
	}
	if loadBalancerInSubnets(lb, map[string]bool{"s2": true}) {
		t.Error("load balancer in s1 must not be found in {s2}")
	}
}

func testIKSLeftovers() iksLeftovers {
	return iksLeftovers{
		loadBalancers: []vpcv1.LoadBalancer{
			{ID: core.StringPtr("lb-gone"), Name: core.StringPtr("kube-" + testIKSClusterID + "-ingress-public")},
			{ID: core.StringPtr("lb-live"), Name: core.StringPtr("kube-aaaaaaaaaaaaaaaaaaaa-ingress-public")},
		},
		endpointGateways: []vpcv1.EndpointGateway{
			{ID: core.StringPtr("vpe"), Name: core.StringPtr("iks-api-" + testIKSVPCID)},
			{ID: core.StringPtr("vpe-cluster-gone"), Name: core.StringPtr("iks-" + testIKSClusterID)},
			{ID: core.StringPtr("vpe-cluster-live"), Name: core.StringPtr("iks-aaaaaaaaaaaaaaaaaaaa")},
		},
		securityGroups: []vpcv1.SecurityGroup{
			{ID: core.StringPtr("sg-lbaas-gone"), Name: core.StringPtr("kube-lbaas-" + testIKSClusterID)},
			{ID: core.StringPtr("sg-lbaas-live"), Name: core.StringPtr("kube-lbaas-aaaaaaaaaaaaaaaaaaaa")},
			{ID: core.StringPtr("sg-vpegw"), Name: core.StringPtr("kube-vpegw-" + testIKSVPCID)},
		},
	}
}

func iksLeftoverIDs(l iksLeftovers) []string {
	var out []string
	for _, lb := range l.loadBalancers {
		out = append(out, *lb.ID)
	}
	for _, gw := range l.endpointGateways {
		out = append(out, *gw.ID)
	}
	for _, sg := range l.securityGroups {
		out = append(out, *sg.ID)
	}
	return out
}

func equalIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSelectDeletableIKSLeftovers(t *testing.T) {
	liveCluster := map[string]bool{"aaaaaaaaaaaaaaaaaaaa": true}

	// No cluster uses the VPC: everything of the deleted cluster and the VPC-wide leftovers go.
	got := iksLeftoverIDs(selectDeletableIKSLeftovers(testIKSLeftovers(), testIKSVPCID, liveCluster, func() bool { return false }))
	want := []string{"lb-gone", "vpe", "vpe-cluster-gone", "sg-lbaas-gone", "sg-vpegw"}
	if !equalIDs(got, want) {
		t.Errorf("VPC not in use: got %v, want %v", got, want)
	}

	// A cluster still uses the VPC: VPC-wide leftovers stay, deleted cluster's VPE still goes.
	got = iksLeftoverIDs(selectDeletableIKSLeftovers(testIKSLeftovers(), testIKSVPCID, liveCluster, func() bool { return true }))
	want = []string{"lb-gone", "vpe-cluster-gone", "sg-lbaas-gone"}
	if !equalIDs(got, want) {
		t.Errorf("VPC in use: got %v, want %v", got, want)
	}

	// The VPC usage is checked once, and not at all without a VPC-wide leftover.
	calls := 0
	selectDeletableIKSLeftovers(testIKSLeftovers(), testIKSVPCID, liveCluster, func() bool { calls++; return false })
	if calls != 1 {
		t.Errorf("vpcInUse called %d times, want 1", calls)
	}
	calls = 0
	onlyLB := iksLeftovers{loadBalancers: testIKSLeftovers().loadBalancers}
	selectDeletableIKSLeftovers(onlyLB, testIKSVPCID, liveCluster, func() bool { calls++; return false })
	if calls != 0 {
		t.Errorf("vpcInUse called %d times without a VPC-wide leftover, want 0", calls)
	}
}

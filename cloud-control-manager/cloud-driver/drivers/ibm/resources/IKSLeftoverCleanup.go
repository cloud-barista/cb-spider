// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// Cleanup of the VPC resources that IKS leaves behind after a cluster is deleted
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ibm/utils/kubernetesserviceapiv1"
)

// IKS creates these VPC resources for a cluster and normally removes them after the cluster is deleted:
//   - load balancers "kube-<clusterID>-<suffix>" (the public ingress, LoadBalancer services) and their
//     security group "kube-lbaas-<clusterID>"; the worker security group "kube-<clusterID>"
//   - per VPC, while any cluster uses it: virtual private endpoint gateways "iks-<service>-<vpcID>" and
//     their security group "kube-vpegw-<vpcID>"
//
// IKS does not always remove them (they were seen still present two hours after a cluster delete
// finished), and while they exist the subnets and the VPC cannot be deleted.
var (
	iksLoadBalancerNamePattern    = regexp.MustCompile(`^kube-([a-z0-9]{20})-.+$`)
	iksClusterSecurityGroupNames  = regexp.MustCompile(`^kube-(?:lbaas-)?([a-z0-9]{20})$`)
	iksClusterEndpointGatewayName = regexp.MustCompile(`^iks-([a-z0-9]{20})$`)
)

const (
	// iksLeftoverDeleteTimeout bounds the deletion of each leftover; a load balancer takes minutes.
	iksLeftoverDeleteTimeout = 15 * time.Minute
	// iksLeftoverDeleteInterval is the polling interval while a leftover is deleted.
	iksLeftoverDeleteInterval = 10 * time.Second
)

// iksClusterIDOfLoadBalancer returns the ID of the cluster an IKS load balancer was created for.
func iksClusterIDOfLoadBalancer(name string) (string, bool) {
	m := iksLoadBalancerNamePattern.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// iksClusterIDOfSecurityGroup returns the ID of the cluster an IKS security group was created for
// ("kube-<clusterID>" or "kube-lbaas-<clusterID>").
func iksClusterIDOfSecurityGroup(name string) (string, bool) {
	m := iksClusterSecurityGroupNames.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// iksClusterIDOfEndpointGateway returns the cluster ID for per-cluster "iks-<clusterID>" VPEs.
func iksClusterIDOfEndpointGateway(name string) (string, bool) {
	m := iksClusterEndpointGatewayName.FindStringSubmatch(name)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// isIKSEndpointGateway reports whether an endpoint gateway is one IKS creates in the VPC.
func isIKSEndpointGateway(name, vpcID string) bool {
	return vpcID != "" && strings.HasPrefix(name, "iks-") && strings.HasSuffix(name, "-"+vpcID) &&
		len(name) > len("iks-")+len("-"+vpcID)
}

// isIKSEndpointGatewaySecurityGroup reports whether a security group is the one IKS creates for its
// endpoint gateways in the VPC.
func isIKSEndpointGatewaySecurityGroup(name, vpcID string) bool {
	return vpcID != "" && name == "kube-vpegw-"+vpcID
}

// loadBalancerInSubnets reports whether the load balancer is placed in any of the subnets.
func loadBalancerInSubnets(lb vpcv1.LoadBalancer, subnetIDs map[string]bool) bool {
	for _, s := range lb.Subnets {
		if s.ID != nil && subnetIDs[*s.ID] {
			return true
		}
	}
	return false
}

// iksLeftovers are the IKS resources found in a VPC, before deciding which of them may be deleted.
type iksLeftovers struct {
	loadBalancers    []vpcv1.LoadBalancer
	endpointGateways []vpcv1.EndpointGateway
	securityGroups   []vpcv1.SecurityGroup
}

func (l iksLeftovers) empty() bool {
	return len(l.loadBalancers) == 0 && len(l.endpointGateways) == 0 && len(l.securityGroups) == 0
}

// selectDeletableIKSLeftovers keeps the leftovers that no cluster still owns: cluster resources whose
// cluster is not in clusterExists, and the VPC-wide ones only when vpcInUse reports false.
// vpcInUse is called only when there is a VPC-wide leftover.
func selectDeletableIKSLeftovers(found iksLeftovers, vpcID string, clusterExists map[string]bool,
	vpcInUse func() bool) iksLeftovers {
	var out iksLeftovers
	for _, lb := range found.loadBalancers {
		if id, ok := iksClusterIDOfLoadBalancer(core.StringNilMapper(lb.Name)); ok && !clusterExists[id] {
			out.loadBalancers = append(out.loadBalancers, lb)
		}
	}
	vpcWideChecked, vpcWideDeletable := false, false
	vpcWide := func() bool {
		if !vpcWideChecked {
			vpcWideChecked = true
			vpcWideDeletable = !vpcInUse()
		}
		return vpcWideDeletable
	}
	for _, gw := range found.endpointGateways {
		name := core.StringNilMapper(gw.Name)
		if id, ok := iksClusterIDOfEndpointGateway(name); ok {
			if !clusterExists[id] {
				out.endpointGateways = append(out.endpointGateways, gw)
			}
		} else if isIKSEndpointGateway(name, vpcID) && vpcWide() {
			out.endpointGateways = append(out.endpointGateways, gw)
		}
	}
	for _, sg := range found.securityGroups {
		name := core.StringNilMapper(sg.Name)
		if id, ok := iksClusterIDOfSecurityGroup(name); ok {
			if !clusterExists[id] {
				out.securityGroups = append(out.securityGroups, sg)
			}
		} else if isIKSEndpointGatewaySecurityGroup(name, vpcID) && vpcWide() {
			out.securityGroups = append(out.securityGroups, sg)
		}
	}
	return out
}

// cleanupIKSLeftovers deletes the IKS leftovers of a VPC that is being deleted (see the comment on
// iksLoadBalancerNamePattern), so that its subnets and the VPC itself can be deleted.
// It deletes only what no IKS cluster owns any more: clusters of every resource group are considered,
// and nothing is deleted when the clusters cannot be listed.
func (vpcHandler *IbmVPCHandler) cleanupIKSLeftovers(vpcID string, subnetIDs map[string]bool) error {
	if vpcHandler.ClusterService == nil {
		return nil
	}
	found, err := vpcHandler.findIKSLeftovers(vpcID, subnetIDs)
	if err != nil {
		cblogger.Warnf("skip the IKS leftover cleanup of VPC %s: %v", vpcID, err)
		return nil
	}
	if found.empty() {
		return nil
	}

	clusters, _, err := vpcHandler.ClusterService.VpcGetClustersWithContext(vpcHandler.Ctx, &kubernetesserviceapiv1.VpcGetClustersOptions{
		Provider: core.StringPtr("vpc-gen2"),
	})
	if err != nil {
		cblogger.Warnf("skip the IKS leftover cleanup of VPC %s: failed to list the IKS clusters: %v", vpcID, err)
		return nil
	}
	clusterExists := map[string]bool{}
	for _, c := range clusters {
		if c.ID != nil {
			clusterExists[*c.ID] = true
		}
	}

	targets := selectDeletableIKSLeftovers(found, vpcID, clusterExists, func() bool {
		return vpcHandler.iksClustersUseVPC(clusters, vpcID)
	})
	if targets.empty() {
		return nil
	}

	// Load balancers and endpoint gateways first: their security groups cannot be deleted while
	// they are attached to them.
	var deletions []func() error
	for _, lb := range targets.loadBalancers {
		deletions = append(deletions, func() error { return vpcHandler.deleteIKSLoadBalancer(*lb.ID, core.StringNilMapper(lb.Name)) })
	}
	for _, gw := range targets.endpointGateways {
		deletions = append(deletions, func() error {
			return vpcHandler.deleteIKSEndpointGateway(*gw.ID, core.StringNilMapper(gw.Name))
		})
	}
	if err := runIKSLeftoverDeletions(deletions); err != nil {
		return fmt.Errorf("failed to delete the IKS leftovers in VPC %s: %w", vpcID, err)
	}

	deletions = nil
	for _, sg := range targets.securityGroups {
		deletions = append(deletions, func() error {
			return vpcHandler.deleteIKSSecurityGroup(*sg.ID, core.StringNilMapper(sg.Name))
		})
	}
	if err := runIKSLeftoverDeletions(deletions); err != nil {
		return fmt.Errorf("failed to delete the IKS leftovers in VPC %s: %w", vpcID, err)
	}
	return nil
}

// runIKSLeftoverDeletions runs the deletions concurrently and joins their errors.
func runIKSLeftoverDeletions(deletions []func() error) error {
	errs := make([]error, len(deletions))
	var wg sync.WaitGroup
	for i, del := range deletions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = del()
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// findIKSLeftovers lists the load balancers in the subnets, and the endpoint gateways and security
// groups of the VPC, whose names are those IKS gives them.
func (vpcHandler *IbmVPCHandler) findIKSLeftovers(vpcID string, subnetIDs map[string]bool) (iksLeftovers, error) {
	var found iksLeftovers

	lbPager, err := vpcHandler.VpcService.NewLoadBalancersPager(&vpcv1.ListLoadBalancersOptions{})
	if err != nil {
		return found, err
	}
	lbs, err := lbPager.GetAllWithContext(vpcHandler.Ctx)
	if err != nil {
		return found, fmt.Errorf("failed to list the load balancers: %w", err)
	}
	for _, lb := range lbs {
		if _, ok := iksClusterIDOfLoadBalancer(core.StringNilMapper(lb.Name)); ok && loadBalancerInSubnets(lb, subnetIDs) {
			found.loadBalancers = append(found.loadBalancers, lb)
		}
	}

	gwPager, err := vpcHandler.VpcService.NewEndpointGatewaysPager(&vpcv1.ListEndpointGatewaysOptions{VPCID: core.StringPtr(vpcID)})
	if err != nil {
		return found, err
	}
	gws, err := gwPager.GetAllWithContext(vpcHandler.Ctx)
	if err != nil {
		return found, fmt.Errorf("failed to list the endpoint gateways: %w", err)
	}
	for _, gw := range gws {
		name := core.StringNilMapper(gw.Name)
		if _, ok := iksClusterIDOfEndpointGateway(name); ok || isIKSEndpointGateway(name, vpcID) {
			found.endpointGateways = append(found.endpointGateways, gw)
		}
	}

	sgPager, err := vpcHandler.VpcService.NewSecurityGroupsPager(&vpcv1.ListSecurityGroupsOptions{VPCID: core.StringPtr(vpcID)})
	if err != nil {
		return found, err
	}
	sgs, err := sgPager.GetAllWithContext(vpcHandler.Ctx)
	if err != nil {
		return found, fmt.Errorf("failed to list the security groups: %w", err)
	}
	for _, sg := range sgs {
		name := core.StringNilMapper(sg.Name)
		if _, ok := iksClusterIDOfSecurityGroup(name); ok || isIKSEndpointGatewaySecurityGroup(name, vpcID) {
			found.securityGroups = append(found.securityGroups, sg)
		}
	}
	return found, nil
}

// iksClustersUseVPC reports whether any of the clusters uses the VPC. A cluster whose VPCs cannot be
// read counts as using it, so that nothing it may need is deleted.
func (vpcHandler *IbmVPCHandler) iksClustersUseVPC(clusters []kubernetesserviceapiv1.GetClustersResponse, vpcID string) bool {
	for _, c := range clusters {
		if c.ID == nil {
			return true
		}
		details, _, err := vpcHandler.ClusterService.VpcGetClusterWithContext(vpcHandler.Ctx, &kubernetesserviceapiv1.VpcGetClusterOptions{
			Cluster:            c.ID,
			XAuthResourceGroup: c.ResourceGroup,
			ShowResources:      core.StringPtr("false"),
		})
		if err != nil || details == nil || len(*details) == 0 {
			cblogger.Warnf("cannot read the VPCs of IKS cluster %s; keeping the IKS endpoint gateways of VPC %s: %v", *c.ID, vpcID, err)
			return true
		}
		for _, d := range *details {
			if len(d.Vpcs) == 0 {
				return true
			}
			for _, v := range d.Vpcs {
				if v == vpcID {
					return true
				}
			}
		}
	}
	return false
}

// deleteIBMResourceUntilGone deletes a resource and waits until it is gone (HTTP 404). get returns the
// resource's state; del is issued whenever deletable reports that state accepts a delete, so a delete
// rejected while the resource is still being changed (for example by IKS) is tried again.
func deleteIBMResourceUntilGone(kind, name string, get func() (string, *core.DetailedResponse, error),
	deletable func(state string) bool, del func() (*core.DetailedResponse, error)) error {
	lastState := ""
	var lastDeleteErr error
	err := waitUntil(iksLeftoverDeleteTimeout, iksLeftoverDeleteInterval, func() (bool, error) {
		state, res, err := get()
		if err != nil {
			if isIbmHTTPNotFound(res) {
				return true, nil
			}
			return false, err
		}
		lastState = state
		if deletable(state) {
			res, err := del()
			if err != nil && !isIbmHTTPNotFound(res) {
				if lastDeleteErr == nil || lastDeleteErr.Error() != err.Error() {
					cblogger.Infof("the delete of the IKS leftover %s %s was rejected (state '%s'); retrying: %v", kind, name, state, err)
				}
				lastDeleteErr = err
			}
		}
		return false, nil
	})
	if err == nil {
		cblogger.Infof("deleted the IKS leftover %s %s", kind, name)
		return nil
	}
	if errors.Is(err, errIbmWaitTimeout) && lastDeleteErr != nil {
		return fmt.Errorf("%s %s still exists (last state '%s', last delete error: %v): %w", kind, name, lastState, lastDeleteErr, err)
	}
	return fmt.Errorf("%s %s still exists (last state '%s'): %w", kind, name, lastState, err)
}

func (vpcHandler *IbmVPCHandler) deleteIKSLoadBalancer(id, name string) error {
	cblogger.Infof("deleting the IKS leftover load balancer %s (%s): its cluster no longer exists", name, id)
	return deleteIBMResourceUntilGone("load balancer", name,
		func() (string, *core.DetailedResponse, error) {
			lb, res, err := vpcHandler.VpcService.GetLoadBalancerWithContext(vpcHandler.Ctx, &vpcv1.GetLoadBalancerOptions{ID: core.StringPtr(id)})
			if err != nil {
				return "", res, err
			}
			return core.StringNilMapper(lb.ProvisioningStatus), res, nil
		},
		func(state string) bool { return state == "active" || state == "failed" },
		func() (*core.DetailedResponse, error) {
			return vpcHandler.VpcService.DeleteLoadBalancerWithContext(vpcHandler.Ctx, &vpcv1.DeleteLoadBalancerOptions{ID: core.StringPtr(id)})
		})
}

func (vpcHandler *IbmVPCHandler) deleteIKSEndpointGateway(id, name string) error {
	cblogger.Infof("deleting the IKS leftover endpoint gateway %s (%s): no IKS cluster uses the VPC", name, id)
	return deleteIBMResourceUntilGone("endpoint gateway", name,
		func() (string, *core.DetailedResponse, error) {
			gw, res, err := vpcHandler.VpcService.GetEndpointGatewayWithContext(vpcHandler.Ctx, &vpcv1.GetEndpointGatewayOptions{ID: core.StringPtr(id)})
			if err != nil {
				return "", res, err
			}
			return core.StringNilMapper(gw.LifecycleState), res, nil
		},
		func(state string) bool { return state == "stable" || state == "failed" || state == "suspended" },
		func() (*core.DetailedResponse, error) {
			return vpcHandler.VpcService.DeleteEndpointGatewayWithContext(vpcHandler.Ctx, &vpcv1.DeleteEndpointGatewayOptions{ID: core.StringPtr(id)})
		})
}

func (vpcHandler *IbmVPCHandler) deleteIKSSecurityGroup(id, name string) error {
	cblogger.Infof("deleting the IKS leftover security group %s (%s)", name, id)
	return deleteIBMResourceUntilGone("security group", name,
		func() (string, *core.DetailedResponse, error) {
			_, res, err := vpcHandler.VpcService.GetSecurityGroupWithContext(vpcHandler.Ctx, &vpcv1.GetSecurityGroupOptions{ID: core.StringPtr(id)})
			return "exists", res, err
		},
		func(string) bool { return true },
		func() (*core.DetailedResponse, error) {
			return vpcHandler.VpcService.DeleteSecurityGroupWithContext(vpcHandler.Ctx, &vpcv1.DeleteSecurityGroupOptions{ID: core.StringPtr(id)})
		})
}

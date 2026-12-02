package spiderlib

import (
	"context"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// VPCClient manages VPCs and subnets. Get one with [Client.VPC].
type VPCClient struct{ c *Client }

// VPC returns the VPC client.
func (c *Client) VPC() *VPCClient { return &VPCClient{c} }

func (v *VPCClient) handler(ctx context.Context) (cres.VPCHandler, error) {
	if err := checkEmulated(emulatedVPC, v.c.provider, "VPC"); err != nil {
		return nil, err
	}
	return call(ctx, v.c.conn.CreateVPCHandler)
}

// Create creates a VPC with its subnets. IId.NameId is the requested name.
func (v *VPCClient) Create(ctx context.Context, req VPCReqInfo) (VPCInfo, error) {
	h, err := v.handler(ctx)
	if err != nil {
		return VPCInfo{}, err
	}
	return call(ctx, func() (VPCInfo, error) { return h.CreateVPC(req) })
}

// List lists every VPC visible in the region, read from the CSP.
func (v *VPCClient) List(ctx context.Context) ([]*VPCInfo, error) {
	h, err := v.handler(ctx)
	if err != nil {
		return nil, err
	}
	return call(ctx, h.ListVPC)
}

// ListIID lists the IIDs of every VPC visible in the region.
func (v *VPCClient) ListIID(ctx context.Context) ([]*IID, error) {
	h, err := v.handler(ctx)
	if err != nil {
		return nil, err
	}
	return call(ctx, h.ListIID)
}

// Get returns one VPC. Set iid.SystemId to the CSP-native ID.
func (v *VPCClient) Get(ctx context.Context, iid IID) (VPCInfo, error) {
	h, err := v.handler(ctx)
	if err != nil {
		return VPCInfo{}, err
	}
	return call(ctx, func() (VPCInfo, error) { return h.GetVPC(iid) })
}

// Delete deletes a VPC.
func (v *VPCClient) Delete(ctx context.Context, iid IID) (bool, error) {
	h, err := v.handler(ctx)
	if err != nil {
		return false, err
	}
	return call(ctx, func() (bool, error) { return h.DeleteVPC(iid) })
}

// AddSubnet adds a subnet to a VPC and returns the updated VPC.
func (v *VPCClient) AddSubnet(ctx context.Context, vpc IID, subnet SubnetInfo) (VPCInfo, error) {
	h, err := v.handler(ctx)
	if err != nil {
		return VPCInfo{}, err
	}
	return call(ctx, func() (VPCInfo, error) { return h.AddSubnet(vpc, subnet) })
}

// RemoveSubnet removes a subnet from a VPC.
func (v *VPCClient) RemoveSubnet(ctx context.Context, vpc IID, subnet IID) (bool, error) {
	h, err := v.handler(ctx)
	if err != nil {
		return false, err
	}
	return call(ctx, func() (bool, error) { return h.RemoveSubnet(vpc, subnet) })
}

package spiderlib

import (
	"context"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// SecurityGroupClient manages security groups. Get one with [Client.SecurityGroup].
type SecurityGroupClient struct{ c *Client }

// SecurityGroup returns the security group client.
func (c *Client) SecurityGroup() *SecurityGroupClient { return &SecurityGroupClient{c} }

func (s *SecurityGroupClient) mk() (cres.SecurityHandler, error) {
	if err := checkEmulated(emulatedSG, s.c.provider, "SecurityGroup"); err != nil {
		return nil, err
	}
	return s.c.conn.CreateSecurityHandler()
}

// Create creates a security group in req.VpcIID with its rules.
func (s *SecurityGroupClient) Create(ctx context.Context, req SecurityReqInfo) (SecurityInfo, error) {
	return withHandler(ctx, s.mk, func(h cres.SecurityHandler) (SecurityInfo, error) { return h.CreateSecurity(req) })
}

// List lists every security group visible in the region.
func (s *SecurityGroupClient) List(ctx context.Context) ([]*SecurityInfo, error) {
	return withHandler(ctx, s.mk, func(h cres.SecurityHandler) ([]*SecurityInfo, error) { return h.ListSecurity() })
}

// ListIID lists the IIDs of every security group visible in the region.
func (s *SecurityGroupClient) ListIID(ctx context.Context) ([]*IID, error) {
	return withHandler(ctx, s.mk, func(h cres.SecurityHandler) ([]*IID, error) { return h.ListIID() })
}

// Get returns one security group.
func (s *SecurityGroupClient) Get(ctx context.Context, iid IID) (SecurityInfo, error) {
	return withHandler(ctx, s.mk, func(h cres.SecurityHandler) (SecurityInfo, error) { return h.GetSecurity(iid) })
}

// Delete deletes a security group.
func (s *SecurityGroupClient) Delete(ctx context.Context, iid IID) (bool, error) {
	return withHandler(ctx, s.mk, func(h cres.SecurityHandler) (bool, error) { return h.DeleteSecurity(iid) })
}

// AddRules adds rules to a security group and returns the updated group.
func (s *SecurityGroupClient) AddRules(ctx context.Context, sg IID, rules []SecurityRuleInfo) (SecurityInfo, error) {
	return withHandler(ctx, s.mk, func(h cres.SecurityHandler) (SecurityInfo, error) { return h.AddRules(sg, &rules) })
}

// RemoveRules removes rules from a security group.
func (s *SecurityGroupClient) RemoveRules(ctx context.Context, sg IID, rules []SecurityRuleInfo) (bool, error) {
	return withHandler(ctx, s.mk, func(h cres.SecurityHandler) (bool, error) { return h.RemoveRules(sg, &rules) })
}

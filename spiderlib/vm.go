package spiderlib

import (
	"context"
	"fmt"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// VMClient manages virtual machines. Get one with [Client.VM].
type VMClient struct{ c *Client }

// VM returns the VM client.
func (c *Client) VM() *VMClient { return &VMClient{c} }

func (v *VMClient) mk() (cres.VMHandler, error) { return v.c.conn.CreateVMHandler() }

// startSupported lists the providers whose driver honors SkipDefaultUserSetup (no CB-Spider
// script, CSP-native account). Others are added as their drivers are updated and verified.
var startSupported = map[string]bool{
	"MOCK":      true,
	"AWS":       true, // native KeyName injection; Windows password via GetPasswordData
	"AZURE":     true, // account and key set natively through osProfile; no script injected
	"ALIBABA":   true, // native KeyPairName; Windows password is a native API parameter
	"TENCENT":   true, // native KeyIds; Windows password is a native API parameter
	"IBM":       true, // native key injection; no Windows password script
	"OPENSTACK": true, // native key_name; Windows admin_pass metadata (not a script)
	"NHN":       true, // native KeyName
	"NCP":       true, // native LoginKeyName; user UserData registered as an NCP init script
	"GCP":       true, // no native key pair: req.PublicKey + req.VMUserId through ssh-keys metadata
	"ORACLE":    true, // no native key pair: req.PublicKey through ssh_authorized_keys metadata
	"KT":        true, // without SGs and Public IP (both emulated with a local store); see Start
	"KTCLASSIC": true, // without SGs and Public IP (SGs emulated with local files); see Start
}

// noEmulatedNetwork lists providers whose security groups (and, for KT, the VM-PublicIP link)
// exist only in CB-Spider's local store. SpiderLib creates their VMs without security groups
// and without a Public IP; configure exposure with the CSP's own firewall / Public IP features.
var noEmulatedNetwork = map[string]bool{"KT": true, "KTCLASSIC": true}

// publicKeyRequired lists providers without a native key pair resource.
var publicKeyRequired = map[string]bool{"GCP": true, "ORACLE": true}

// Start creates and starts a VM with the CSP-native account: SpiderLib never injects
// CB-Spider's cb-user script. req.UserData, if any, is passed to the CSP as-is.
// Use [VMClient.AccessInfo] to learn the account to log in with.
//
// Provider notes:
//   - GCP, Oracle have no native key pair resource: set req.PublicKey (OpenSSH format) instead
//     of req.KeyPairIID; GCP also needs req.VMUserId, the account its guest agent creates.
//   - KT, KT Classic emulate security groups (and KT the VM-PublicIP link) with a local store:
//     the VM is created without security groups and without a Public IP (AssignPublicIP must be
//     nil or false). Expose it with the CSP's own Public IP / firewall features.
//
// Providers whose driver is not updated yet return ErrNotSupportedInLibrary.
func (v *VMClient) Start(ctx context.Context, req VMReqInfo) (VMInfo, error) {
	p := v.c.provider
	if !startSupported[p] {
		return VMInfo{}, fmt.Errorf("%w: VM.Start is not available for %s yet (driver must support SkipDefaultUserSetup)", ErrNotSupportedInLibrary, p)
	}
	if publicKeyRequired[p] && req.PublicKey == "" {
		return VMInfo{}, fmt.Errorf("spiderlib: %s has no native key pair; set VMReqInfo.PublicKey", p)
	}
	if noEmulatedNetwork[p] {
		if len(req.SecurityGroupIIDs) > 0 || (req.AssignPublicIP != nil && *req.AssignPublicIP) {
			return VMInfo{}, fmt.Errorf("%w: %s security groups and Public IP are emulated with a local store; create the VM without them", ErrNotSupportedInLibrary, p)
		}
		noPublicIP := false
		req.AssignPublicIP = &noPublicIP
	}
	if err := normalizeRootDisk(p, &req); err != nil {
		return VMInfo{}, err
	}
	req.SkipDefaultUserSetup = true
	return withHandler(ctx, v.mk, func(h cres.VMHandler) (VMInfo, error) {
		info, err := h.StartVM(req)
		cres.FillVMRootDiskSize(&info)
		return info, err
	})
}

// List lists every VM visible in the region.
func (v *VMClient) List(ctx context.Context) ([]*VMInfo, error) {
	return withHandler(ctx, v.mk, func(h cres.VMHandler) ([]*VMInfo, error) {
		list, err := h.ListVM()
		for _, info := range list {
			cres.FillVMRootDiskSize(info)
		}
		return list, err
	})
}

// ListIID lists the IIDs of every VM visible in the region.
func (v *VMClient) ListIID(ctx context.Context) ([]*IID, error) {
	return withHandler(ctx, v.mk, func(h cres.VMHandler) ([]*IID, error) { return h.ListIID() })
}

// Get returns one VM.
func (v *VMClient) Get(ctx context.Context, iid IID) (VMInfo, error) {
	return withHandler(ctx, v.mk, func(h cres.VMHandler) (VMInfo, error) {
		info, err := h.GetVM(iid)
		cres.FillVMRootDiskSize(&info)
		return info, err
	})
}

// ListStatus returns the status of every VM visible in the region.
func (v *VMClient) ListStatus(ctx context.Context) ([]*VMStatusInfo, error) {
	return withHandler(ctx, v.mk, func(h cres.VMHandler) ([]*VMStatusInfo, error) { return h.ListVMStatus() })
}

// Status returns the status of one VM.
func (v *VMClient) Status(ctx context.Context, iid IID) (VMStatus, error) {
	return withHandler(ctx, v.mk, func(h cres.VMHandler) (VMStatus, error) { return h.GetVMStatus(iid) })
}

// Suspend suspends (stops) a VM.
func (v *VMClient) Suspend(ctx context.Context, iid IID) (VMStatus, error) {
	return withHandler(ctx, v.mk, func(h cres.VMHandler) (VMStatus, error) { return h.SuspendVM(iid) })
}

// Resume resumes a suspended VM.
func (v *VMClient) Resume(ctx context.Context, iid IID) (VMStatus, error) {
	return withHandler(ctx, v.mk, func(h cres.VMHandler) (VMStatus, error) { return h.ResumeVM(iid) })
}

// Reboot reboots a VM.
func (v *VMClient) Reboot(ctx context.Context, iid IID) (VMStatus, error) {
	return withHandler(ctx, v.mk, func(h cres.VMHandler) (VMStatus, error) { return h.RebootVM(iid) })
}

// Terminate terminates (deletes) a VM.
func (v *VMClient) Terminate(ctx context.Context, iid IID) (VMStatus, error) {
	return withHandler(ctx, v.mk, func(h cres.VMHandler) (VMStatus, error) { return h.TerminateVM(iid) })
}

// In-use registry of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2026.11.

package commonruntime

import (
	"fmt"
	"os"
	"sort"
	"sync"

	splock "github.com/cloud-barista/cb-spider/api-runtime/common-runtime/sp-lock"
	infostore "github.com/cloud-barista/cb-spider/info-store"
)

// The in-use registry marks the VPC, Subnet, SecurityGroups and KeyPair that a resource being created
// (VM, RDBMS, Cluster, NodeGroup) refers to, so that deleting (or unregistering) them is rejected right away until the create ends.
//
// Why not hold RLocks for the whole create:
//   - sync.RWMutex blocks new readers once a writer waits, so a single waiting DeleteSG would block
//     GetSecurity, ListSecurity (it RLocks each SG), GetVPC and other creates on the same
//     resources for minutes (an RDBMS create takes 5-20 minutes).
//   - AddSubnet and AddRules/RemoveRules take the write lock, so they would also wait.
//
// Only delete-type operations break a resource being created, so only they check this registry.
// A reference is added while holding the resource's RLock and is checked while holding its
// write Lock, so there is no window between the two.
// Once the create ends, protection is left to the CSP, which rejects deleting in-use resources.

const (
	inUseVPC    = "VPC"
	inUseSubnet = "Subnet"
	inUseSG     = "SecurityGroup"
	inUseKey    = "KeyPair"
)

type inUseRefKey struct {
	connectionName string
	kind           string
	name           string // Subnet: "<vpcName>/<subnetName>"
}

var inUseRegistry = struct {
	sync.Mutex
	refs map[inUseRefKey]map[string]int // ref key -> owner ("VM:<name>", "RDBMS:<name>") -> count
}{refs: map[inUseRefKey]map[string]int{}}

// same connection key rule as splock (PERMISSION_BASED_CONTROL_MODE shares resources across connections)
func inUseConn(connectionName string) string {
	if mode := os.Getenv("PERMISSION_BASED_CONTROL_MODE"); mode != "" {
		return mode
	}
	return connectionName
}

func subnetRefName(vpcName, subnetName string) string {
	return vpcName + "/" + subnetName
}

func addInUseRef(connectionName, kind, name, owner string) {
	k := inUseRefKey{inUseConn(connectionName), kind, name}
	inUseRegistry.Lock()
	defer inUseRegistry.Unlock()
	vms := inUseRegistry.refs[k]
	if vms == nil {
		vms = map[string]int{}
		inUseRegistry.refs[k] = vms
	}
	vms[owner]++
}

func removeInUseRef(connectionName, kind, name, owner string) {
	k := inUseRefKey{inUseConn(connectionName), kind, name}
	inUseRegistry.Lock()
	defer inUseRegistry.Unlock()
	vms := inUseRegistry.refs[k]
	if vms == nil {
		return
	}
	vms[owner]--
	if vms[owner] <= 0 {
		delete(vms, owner)
	}
	if len(vms) == 0 {
		delete(inUseRegistry.refs, k)
	}
}

// checkNotInUse returns an error if a resource being created refers to the resource.
// The caller must hold the resource's write lock.
func checkNotInUse(connectionName, kind, name, displayName string) error {
	k := inUseRefKey{inUseConn(connectionName), kind, name}
	inUseRegistry.Lock()
	vms := make([]string, 0, len(inUseRegistry.refs[k]))
	for vm := range inUseRegistry.refs[k] {
		vms = append(vms, vm)
	}
	inUseRegistry.Unlock()
	if len(vms) == 0 {
		return nil
	}
	sort.Strings(vms)
	return fmt.Errorf("%s '%s' is in use by %v being created in connection '%s'; retry after the creation ends",
		kind, displayName, vms, connectionName)
}

// createRefs holds the references of one resource create.
type createRefs struct {
	connectionName string
	owner          string        // "<kind>:<name>", e.g. "VM:vm-01", "Cluster:k8s-01", "NodeGroup:k8s-01/ng-01"
	added          []inUseRefKey // keys with the original connectionName (removeInUseRef applies inUseConn)
}

// createRefTargets lists the resources that a create refers to. Empty names are skipped.
type createRefTargets struct {
	OwnerKind   string // "VM", "RDBMS", "Cluster", "NodeGroup"
	OwnerName   string
	VPCName     string
	SubnetNames []string
	SGNames     []string
	KeyName     string

	// AllVPCSubnets marks every Subnet of the VPC as in use, in addition to SubnetNames: for a CSP
	// that may place the resource in any Subnet of the VPC (DriverCapabilityInfo.RDBMS_VPC_SCOPED).
	AllVPCSubnets bool

	extraKeyNames []string // more KeyPairs (a Cluster's NodeGroups may use different KeyPairs)
}

// registerCreateRefs marks the VPC, Subnets, SecurityGroups and KeyPair of a create as in use.
// Each mark is added under the resource's RLock, held only briefly, so a delete that already holds the
// write lock finishes first (and the create then fails on the missing resource).
// Call release() when the create ends, whether it succeeded or not.
func registerCreateRefs(connectionName string, t createRefTargets) *createRefs {
	r := &createRefs{connectionName: connectionName, owner: t.OwnerKind + ":" + t.OwnerName}

	if t.VPCName != "" {
		vpcSPLock.RLock(connectionName, t.VPCName)
		r.add(inUseVPC, t.VPCName)
		subnetNames := t.SubnetNames
		if t.AllVPCSubnets {
			// listed under the VPC RLock, so no AddSubnet/RemoveSubnet of this VPC runs in between
			subnetNames = append(subnetNames, listVPCSubnetNames(connectionName, t.VPCName)...)
		}
		for _, sn := range uniqueNames(subnetNames) {
			r.add(inUseSubnet, subnetRefName(t.VPCName, sn))
		}
		vpcSPLock.RUnlock(connectionName, t.VPCName)
	}

	for _, sg := range uniqueNames(t.SGNames) {
		rLockAdd(sgSPLock, connectionName, func() { r.add(inUseSG, sg) }, sg)
	}

	for _, key := range uniqueNames(append([]string{t.KeyName}, t.extraKeyNames...)) {
		rLockAdd(keySPLock, connectionName, func() { r.add(inUseKey, key) }, key)
	}
	return r
}

// listVPCSubnetNames returns the names of the Subnets of the VPC in the metadb (nil on an error).
func listVPCSubnetNames(connectionName, vpcName string) []string {
	var subnetIIDInfoList []*SubnetIIDInfo
	if err := infostore.ListByConditions(&subnetIIDInfoList, CONNECTION_NAME_COLUMN, connectionName, OWNER_VPC_NAME_COLUMN, vpcName); err != nil {
		cblog.Error(err)
		return nil
	}
	names := make([]string, 0, len(subnetIIDInfoList))
	for _, info := range subnetIIDInfoList {
		names = append(names, info.NameId)
	}
	return names
}

// uniqueNames returns the non-empty names without duplicates, in their first order.
func uniqueNames(names []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

func rLockAdd(lock *splock.SPLOCK, connectionName string, add func(), name string) {
	lock.RLock(connectionName, name)
	defer lock.RUnlock(connectionName, name)
	add()
}

func (r *createRefs) add(kind, name string) {
	addInUseRef(r.connectionName, kind, name, r.owner)
	r.added = append(r.added, inUseRefKey{r.connectionName, kind, name})
}

func (r *createRefs) release() {
	if r == nil {
		return
	}
	for _, k := range r.added {
		removeInUseRef(k.connectionName, k.kind, k.name, r.owner)
	}
	r.added = nil
}

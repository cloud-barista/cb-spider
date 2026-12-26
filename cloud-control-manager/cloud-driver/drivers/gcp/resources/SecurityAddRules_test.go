package resources

import (
	"testing"

	"github.com/sirupsen/logrus"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	compute "google.golang.org/api/compute/v1"
)

// existing firewalls of a security group without the all-deny outbound rule (e.g. a registered one)
func sgFirewallsWithoutDeny(sg string) []compute.FirewallList {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	return []compute.FirewallList{{Items: []*compute.Firewall{
		{Name: sg + "-i-001", Direction: Const_GCP_Direction_INGRESS},
		{Name: sg + "-o-001", Direction: Const_GCP_Direction_EGRESS},
	}}}
}

func TestNewAddRuleFirewallsDenySequenceAfterAddedEgress(t *testing.T) {
	sg := "sg01"
	rules := []irs.SecurityRuleInfo{
		{Direction: "outbound", IPProtocol: "tcp", FromPort: "80", ToPort: "80", CIDR: "0.0.0.0/0"},
		{Direction: "inbound", IPProtocol: "tcp", FromPort: "22", ToPort: "22", CIDR: "0.0.0.0/0"},
		{Direction: "outbound", IPProtocol: "tcp", FromPort: "443", ToPort: "443", CIDR: "0.0.0.0/0"},
	}

	firewalls, nextEgress, err := newAddRuleFirewalls(rules, "proj", "vpc", sg, sgFirewallsWithoutDeny(sg))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantNames := []string{sg + "-o-002", sg + "-i-002", sg + "-o-003"}
	if len(firewalls) != len(wantNames) {
		t.Fatalf("got %d firewalls, want %d", len(firewalls), len(wantNames))
	}
	names := map[string]bool{sg + "-i-001": true, sg + "-o-001": true}
	for i, fw := range firewalls {
		if fw.Name != wantNames[i] {
			t.Errorf("firewall %d name = %s, want %s", i, fw.Name, wantNames[i])
		}
		names[fw.Name] = true
	}

	if nextEgress != 4 {
		t.Errorf("next egress sequence = %d, want 4", nextEgress)
	}
	deny, err := setNewFirewall(irs.SecurityRuleInfo{IPProtocol: "ALL", Direction: "EGRESS", CIDR: "0.0.0.0/0"}, "proj", "vpc", sg, nextEgress, Const_Firewall_Deny)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if names[deny.Name] {
		t.Errorf("deny rule name %s collides with an existing or added firewall", deny.Name)
	}
}

func TestNewAddRuleFirewallsIngressOnly(t *testing.T) {
	sg := "sg01"
	rules := []irs.SecurityRuleInfo{
		{Direction: "inbound", IPProtocol: "tcp", FromPort: "22", ToPort: "22", CIDR: "0.0.0.0/0"},
	}

	firewalls, nextEgress, err := newAddRuleFirewalls(rules, "proj", "vpc", sg, sgFirewallsWithoutDeny(sg))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(firewalls) != 1 || firewalls[0].Name != sg+"-i-002" {
		t.Fatalf("unexpected firewalls: %+v", firewalls)
	}
	if nextEgress != 2 {
		t.Errorf("next egress sequence = %d, want 2", nextEgress)
	}
}

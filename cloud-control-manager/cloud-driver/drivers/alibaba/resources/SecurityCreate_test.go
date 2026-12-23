package resources

import (
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func TestIsOutboundAllOpenRule(t *testing.T) {
	cases := []struct {
		rule irs.SecurityRuleInfo
		want bool
	}{
		{irs.SecurityRuleInfo{Direction: "outbound", IPProtocol: "ALL", FromPort: "-1", ToPort: "-1", CIDR: "0.0.0.0/0"}, true},
		{irs.SecurityRuleInfo{Direction: "Outbound", IPProtocol: "all", FromPort: "-1", ToPort: "-1", CIDR: "0.0.0.0/0"}, true},
		{irs.SecurityRuleInfo{Direction: "inbound", IPProtocol: "ALL", FromPort: "-1", ToPort: "-1", CIDR: "0.0.0.0/0"}, false},
		{irs.SecurityRuleInfo{Direction: "outbound", IPProtocol: "TCP", FromPort: "-1", ToPort: "-1", CIDR: "0.0.0.0/0"}, false},
		{irs.SecurityRuleInfo{Direction: "outbound", IPProtocol: "ALL", FromPort: "-1", ToPort: "-1", CIDR: "10.0.0.0/8"}, false},
		{irs.SecurityRuleInfo{Direction: "outbound", IPProtocol: "TCP", FromPort: "1", ToPort: "65535", CIDR: "0.0.0.0/0"}, false},
	}
	for _, c := range cases {
		if got := isOutboundAllOpenRule(c.rule); got != c.want {
			t.Errorf("isOutboundAllOpenRule(%+v) = %v, want %v", c.rule, got, c.want)
		}
	}
}

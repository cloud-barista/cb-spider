package resources

import "testing"

// TestIbmSubnetIDFromReservedIPHref checks that the subnet ID is read from the "subnets" segment
// and that an unexpected href gives an empty ID instead of an index panic.
func TestIbmSubnetIDFromReservedIPHref(t *testing.T) {
	cases := map[string]string{
		"https://us-south.iaas.cloud.ibm.com/v1/subnets/0717-abc/reserved_ips/0717-ip": "0717-abc",
		"https://us-south.iaas.cloud.ibm.com/v1/subnets/0717-abc":                      "0717-abc",
		"https://us-south.iaas.cloud.ibm.com/v1/subnets":                               "",
		"": "",
	}
	for href, want := range cases {
		if got := ibmSubnetIDFromReservedIPHref(href); got != want {
			t.Errorf("href %q: got %q, want %q", href, got, want)
		}
	}
}

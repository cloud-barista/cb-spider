package resources

import "testing"

// TestKtFixedIP checks that the fixed IP is read from a server's Addresses entry, and that an
// unexpected entry shape gives "" instead of a panic.
func TestKtFixedIP(t *testing.T) {
	entry := []interface{}{
		map[string]interface{}{"OS-EXT-IPS:type": "floating", "addr": "1.2.3.4"},
		map[string]interface{}{"OS-EXT-IPS:type": "fixed", "addr": "10.0.0.5"},
	}
	if got := ktFixedIP(entry); got != "10.0.0.5" {
		t.Errorf("ktFixedIP = %q, want 10.0.0.5", got)
	}
	for _, bad := range []interface{}{
		nil,
		"not a list",
		[]interface{}{"not a map", map[string]interface{}{"OS-EXT-IPS:type": "fixed", "addr": 5}},
	} {
		if got := ktFixedIP(bad); got != "" {
			t.Errorf("ktFixedIP(%v) = %q, want empty", bad, got)
		}
	}
}

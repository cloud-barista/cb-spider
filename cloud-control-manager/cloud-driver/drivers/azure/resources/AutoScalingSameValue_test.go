package resources

import (
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"
)

func TestAutoScalingAlreadySet(t *testing.T) {
	on, off := true, false
	pool := func(v *bool) *armcontainerservice.AgentPool {
		return &armcontainerservice.AgentPool{Properties: &armcontainerservice.ManagedClusterAgentPoolProfileProperties{EnableAutoScaling: v}}
	}
	cases := []struct {
		name string
		pool *armcontainerservice.AgentPool
		set  bool
		want bool
	}{
		{"on, request on", pool(&on), true, true},
		{"off, request off", pool(&off), false, true},
		{"unset, request off", pool(nil), false, true},
		{"on, request off", pool(&on), false, false},
		{"off, request on", pool(&off), true, false},
		{"unset, request on", pool(nil), true, false},
		{"nil properties, request off", &armcontainerservice.AgentPool{}, false, true},
	}
	for _, c := range cases {
		if got := autoScalingAlreadySet(c.pool, c.set); got != c.want {
			t.Errorf("%s: got %t, want %t", c.name, got, c.want)
		}
	}
}

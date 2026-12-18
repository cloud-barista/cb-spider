package resources

import (
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func TestConvertNodePoolLifeState(t *testing.T) {
	cases := map[string]irs.NodeGroupStatus{
		"normal":   irs.NodeGroupActive,
		"Normal":   irs.NodeGroupActive,
		"creating": irs.NodeGroupCreating,
		"updating": irs.NodeGroupUpdating,
		"removing": irs.NodeGroupUpdating,
		"deleting": irs.NodeGroupDeleting,
		"deleted":  irs.NodeGroupDeleting,
		"abnormal": irs.NodeGroupInactive,
		"":         irs.NodeGroupInactive,
	}
	for state, want := range cases {
		if got := convertNodePoolLifeState(state); got != want {
			t.Errorf("convertNodePoolLifeState(%q) = %q, want %q", state, got, want)
		}
	}
}

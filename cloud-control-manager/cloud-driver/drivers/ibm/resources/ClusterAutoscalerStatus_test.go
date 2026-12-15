package resources

import (
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func TestHoldActiveUntilAutoscalerReady(t *testing.T) {
	tests := []struct {
		name             string
		status           irs.ClusterStatus
		autoscalerExpect bool
		configMapMissing bool
		want             irs.ClusterStatus
	}{
		{"active, autoscaler expected, config map missing", irs.ClusterActive, true, true, irs.ClusterCreating},
		{"active, autoscaler expected, config map present", irs.ClusterActive, true, false, irs.ClusterActive},
		{"active, no autoscaler, config map missing", irs.ClusterActive, false, true, irs.ClusterActive},
		{"creating stays creating", irs.ClusterCreating, true, true, irs.ClusterCreating},
		{"updating is not changed", irs.ClusterUpdating, true, true, irs.ClusterUpdating},
		{"deleting is not changed", irs.ClusterDeleting, true, true, irs.ClusterDeleting},
	}
	for _, tt := range tests {
		if got := holdActiveUntilAutoscalerReady(tt.status, tt.autoscalerExpect, tt.configMapMissing); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestAutoscalerInstallPending(t *testing.T) {
	tests := []struct {
		tag  string
		want bool
	}{
		{"cb-spider-pmks-autoscaler-status:waiting", true}, // IBM stores tag names in lower case
		{"CB-SPIDER-PMKS-AUTOSCALER-STATUS:DEPLOYING", true},
		{"cb-spider-pmks-autoscaler-status:upgrade-deploying", true},
		{"cb-spider-pmks-autoscaler-status:active", false},
		{"cb-spider-pmks-autoscaler-status:failed", false},
		{"cb-spider-pmks-securitygroup-status:initializing", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := autoscalerInstallPending(tt.tag); got != tt.want {
			t.Errorf("autoscalerInstallPending(%q) = %v, want %v", tt.tag, got, tt.want)
		}
	}
}

func TestClusterStatusFromStringCreatingStates(t *testing.T) {
	ic := &IbmClusterHandler{}
	for _, state := range []string{"requested", "deploying", "deployed", "pending"} {
		if got := ic.getClusterStatusFromString(state); got != irs.ClusterCreating {
			t.Errorf("state %q: got %s, want %s", state, got, irs.ClusterCreating)
		}
	}
	if got := ic.getClusterStatusFromString("normal"); got != irs.ClusterActive {
		t.Errorf("state normal: got %s, want %s", got, irs.ClusterActive)
	}
}

func TestHasClusterAddon(t *testing.T) {
	addons := irs.AddonsInfo{KeyValueList: []irs.KeyValue{
		{Key: "vpc-block-csi-driver", Value: "{}"},
		{Key: AutoscalerAddon, Value: `{"healthState":"normal"}`},
	}}
	if !hasClusterAddon(addons, AutoscalerAddon) {
		t.Error("the autoscaler addon was not found")
	}
	if hasClusterAddon(addons, "istio") {
		t.Error("a missing addon was reported")
	}
	if hasClusterAddon(irs.AddonsInfo{}, AutoscalerAddon) {
		t.Error("an empty addon list reported an addon")
	}
}

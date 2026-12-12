package resources

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/containerservice/armcontainerservice/v9"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func TestClusterStatusFromStates(t *testing.T) {
	cases := []struct {
		provisioning string
		power        armcontainerservice.Code
		want         irs.ClusterStatus
	}{
		{"Succeeded", armcontainerservice.CodeRunning, irs.ClusterActive},
		{"Succeeded", armcontainerservice.CodeStopped, irs.ClusterInactive},
		{"Succeeded", "", irs.ClusterInactive},
		{"Creating", "", irs.ClusterCreating},
		{"Deleting", armcontainerservice.CodeRunning, irs.ClusterDeleting},
		{"Deleting", "", irs.ClusterDeleting},
		{"Upgrading", armcontainerservice.CodeRunning, irs.ClusterUpdating},
		{"Stopping", armcontainerservice.CodeRunning, irs.ClusterUpdating},
		{"Failed", armcontainerservice.CodeRunning, irs.ClusterInactive},
	}
	for _, c := range cases {
		if got := clusterStatusFromStates(c.provisioning, c.power); got != c.want {
			t.Errorf("clusterStatusFromStates(%q, %q) = %s, want %s", c.provisioning, c.power, got, c.want)
		}
	}
}

func TestGetClusterStatusWithoutPowerState(t *testing.T) {
	deleting := "Deleting"
	cluster := &armcontainerservice.ManagedCluster{Properties: &armcontainerservice.ManagedClusterProperties{ProvisioningState: &deleting}}
	if got := getClusterStatus(cluster); got != irs.ClusterDeleting {
		t.Errorf("getClusterStatus() = %s, want %s", got, irs.ClusterDeleting)
	}
	if got := getClusterStatus(&armcontainerservice.ManagedCluster{}); got != irs.ClusterInactive {
		t.Errorf("getClusterStatus(no properties) = %s, want %s", got, irs.ClusterInactive)
	}
}

func TestClusterNameFromIID(t *testing.T) {
	id := "/subscriptions/s/resourceGroups/koreacentral/providers/Microsoft.ContainerService/managedClusters/aks-1"
	cases := []struct {
		iid     irs.IID
		want    string
		wantErr bool
	}{
		{irs.IID{SystemId: id}, "aks-1", false},
		{irs.IID{NameId: "aks-1", SystemId: id}, "aks-1", false},
		{irs.IID{NameId: "user-name", SystemId: id}, "aks-1", false},
		{irs.IID{NameId: "aks-2"}, "aks-2", false},
		{irs.IID{}, "", true},
		{irs.IID{SystemId: "invalid"}, "", true},
	}
	for _, c := range cases {
		got, err := clusterNameFromIID(c.iid)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("clusterNameFromIID(%+v) = (%q, %v), want (%q, error %v)", c.iid, got, err, c.want, c.wantErr)
		}
	}
}

func TestIsAzureNotFound(t *testing.T) {
	notFound := fmt.Errorf("wrapped: %w", &azcore.ResponseError{StatusCode: http.StatusNotFound})
	if !isAzureNotFound(notFound) {
		t.Error("isAzureNotFound(404) = false")
	}
	if isAzureNotFound(&azcore.ResponseError{StatusCode: http.StatusConflict}) {
		t.Error("isAzureNotFound(409) = true")
	}
	if isAzureNotFound(errors.New("not found")) {
		t.Error("isAzureNotFound(plain error) = true")
	}
}

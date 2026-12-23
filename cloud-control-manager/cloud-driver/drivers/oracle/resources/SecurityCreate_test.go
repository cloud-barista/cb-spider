package resources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/oracle/oci-go-sdk/v65/core"
)

// newFakeNSGCreateServer serves an NSG create whose rule add fails. It records the DELETE calls
// and answers them with deleteStatus.
func newFakeNSGCreateServer(t *testing.T, deleteStatus int, deletes *[]string, mu *sync.Mutex) *httptest.Server {
	t.Helper()
	nsg := `{"id":"nsg-new","displayName":"sg1","vcnId":"vcn","lifecycleState":"AVAILABLE"}`
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/20160918")
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && path == "/networkSecurityGroups":
			writeFakeBody(t, w, nsg)
		case r.Method == http.MethodGet && path == "/networkSecurityGroups/nsg-new":
			writeFakeBody(t, w, nsg)
		case r.Method == http.MethodPost && path == "/networkSecurityGroups/nsg-new/actions/addSecurityRules":
			w.WriteHeader(http.StatusBadRequest)
			writeFakeBody(t, w, `{"code":"InvalidParameter","message":"bad rule"}`)
		case r.Method == http.MethodDelete && path == "/networkSecurityGroups/nsg-new":
			mu.Lock()
			*deletes = append(*deletes, path)
			mu.Unlock()
			w.WriteHeader(deleteStatus)
			if deleteStatus != http.StatusNoContent {
				writeFakeBody(t, w, `{"code":"Conflict","message":"delete refused"}`)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
			writeFakeBody(t, w, `{"code":"NotAuthorizedOrNotFound","message":"not found"}`)
		}
	}))
}

// A rule add that fails after the NSG was created must delete the NSG, and a failed delete
// must be reported with the original error.
func TestCreateSecurityRollsBackWhenRulesFail(t *testing.T) {
	for _, tc := range []struct {
		name         string
		deleteStatus int
		wantRollback bool
	}{
		{"rollback succeeds", http.StatusNoContent, false},
		{"rollback fails", http.StatusConflict, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var deletes []string
			var mu sync.Mutex
			ts := newFakeNSGCreateServer(t, tc.deleteStatus, &deletes, &mu)
			defer ts.Close()

			network, err := core.NewVirtualNetworkClientWithConfigurationProvider(fakeOCIProvider(t))
			if err != nil {
				t.Fatal(err)
			}
			network.Host = ts.URL
			handler := &OracleSecurityHandler{CompartmentID: "c", Client: network, Ctx: context.Background()}
			rules := []irs.SecurityRuleInfo{{Direction: "inbound", IPProtocol: "tcp", FromPort: "22", ToPort: "22", CIDR: "0.0.0.0/0"}}
			_, err = handler.CreateSecurity(irs.SecurityReqInfo{IId: irs.IID{NameId: "sg1"}, VpcIID: irs.IID{SystemId: "vcn"}, SecurityRules: &rules})
			if err == nil {
				t.Fatal("CreateSecurity succeeded, want the rule add error")
			}
			mu.Lock()
			deleteCount := len(deletes)
			mu.Unlock()
			if deleteCount == 0 {
				t.Fatal("the created NSG was not deleted")
			}
			if got := strings.Contains(err.Error(), "rollback failed"); got != tc.wantRollback {
				t.Fatalf("error %q: rollback failure reported = %v, want %v", err, got, tc.wantRollback)
			}
		})
	}
}

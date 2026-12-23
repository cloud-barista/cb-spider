package resources

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	nhnsdk "github.com/cloud-barista/nhncloud-sdk-go"
)

// A rule that fails after the S/G was created must delete the S/G, and a failed delete must be
// reported with the original error.
func TestCreateSecurityRollsBackWhenRulesFail(t *testing.T) {
	for _, tc := range []struct {
		name         string
		deleteStatus int
		wantRollback bool
	}{
		{"rollback succeeds", http.StatusAccepted, false},
		{"rollback fails", http.StatusConflict, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			deleted := 0
			sg := `{"security_group":{"id":"sg-new","name":"sg1","rules":[]}}`
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				status, body := http.StatusOK, ""
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/os-security-groups":
					body = `{"security_groups":[]}`
				case r.Method == http.MethodPost && r.URL.Path == "/os-security-groups":
					body = sg
				case r.Method == http.MethodGet && r.URL.Path == "/os-security-groups/sg-new":
					body = sg
				case r.Method == http.MethodDelete && r.URL.Path == "/os-security-groups/sg-new":
					mu.Lock()
					deleted++
					mu.Unlock()
					status = tc.deleteStatus
				default:
					status, body = http.StatusInternalServerError, `{"error":"unexpected request"}`
				}
				w.WriteHeader(status)
				if _, err := w.Write([]byte(body)); err != nil {
					t.Errorf("failed to write the fake response: %v", err)
				}
			}))
			defer srv.Close()
			client := &nhnsdk.ServiceClient{
				ProviderClient: &nhnsdk.ProviderClient{HTTPClient: *srv.Client()},
				Endpoint:       srv.URL + "/",
			}
			handler := &NhnCloudSecurityHandler{RegionInfo: idrv.RegionInfo{Region: "KR1"}, VMClient: client, NetworkClient: client}

			// A rule without a direction makes AddRules fail after the S/G was created.
			rules := []irs.SecurityRuleInfo{{IPProtocol: "tcp", FromPort: "22", ToPort: "22", CIDR: "0.0.0.0/0"}}
			_, err := handler.CreateSecurity(irs.SecurityReqInfo{IId: irs.IID{NameId: "sg1"}, SecurityRules: &rules})
			if err == nil {
				t.Fatal("CreateSecurity succeeded, want the rule error")
			}
			mu.Lock()
			deleteCount := deleted
			mu.Unlock()
			if deleteCount != 1 {
				t.Fatalf("the created S/G was deleted %d times, want 1", deleteCount)
			}
			if got := strings.Contains(err.Error(), "rollback failed"); got != tc.wantRollback {
				t.Fatalf("error %q: rollback failure reported = %v, want %v", err, got, tc.wantRollback)
			}
		})
	}
}

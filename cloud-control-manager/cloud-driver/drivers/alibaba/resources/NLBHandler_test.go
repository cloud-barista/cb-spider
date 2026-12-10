package resources

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/aliyun/alibaba-cloud-sdk-go/services/slb"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const testCLBID = "lb-test-0001"

func TestMain(m *testing.M) {
	// The loggers read their configuration from $CBSPIDER_ROOT/conf.
	if os.Getenv("CBSPIDER_ROOT") == "" {
		root, err := filepath.Abs("../../../../..")
		if err != nil {
			panic(err)
		}
		if err := os.Setenv("CBSPIDER_ROOT", root); err != nil {
			panic(err)
		}
	}
	InitLog()
	nlbRetryInterval = 0 // do not wait between retries in tests
	os.Exit(m.Run())
}

// fakeSLB answers SLB API calls by their Action and records the calls in order,
// so that the real SDK client and handler code run without network access.
type fakeSLB struct {
	failOn  map[string]string // Action -> error code to return
	failN   map[string]int    // Action -> number of first calls to fail (temporary error)
	panicOn string            // Action to panic on
	actions []string
	deleted []string // LoadBalancerIds passed to DeleteLoadBalancer
}

func (f *fakeSLB) RoundTrip(req *http.Request) (*http.Response, error) {
	query := req.URL.Query()
	action := query.Get("Action")
	f.actions = append(f.actions, action)
	if action == "DeleteLoadBalancer" {
		f.deleted = append(f.deleted, query.Get("LoadBalancerId"))
	}

	if action == f.panicOn {
		panic("injected panic in " + action)
	}

	status, body := http.StatusOK, `{"RequestId":"req"}`
	if code, ok := f.failOn[action]; ok {
		status, body = http.StatusBadRequest, `{"RequestId":"req","Code":"`+code+`","Message":"injected"}`
	} else if f.failN[action] > 0 {
		f.failN[action]--
		status, body = http.StatusBadRequest, `{"RequestId":"req","Code":"Throttling","Message":"injected"}`
	} else {
		switch action {
		case "CreateLoadBalancer":
			body = `{"RequestId":"req","LoadBalancerId":"` + testCLBID + `"}`
		case "DescribeLoadBalancerAttribute":
			body = `{"RequestId":"req","LoadBalancerId":"` + testCLBID + `","LoadBalancerName":"nlb-01","AddressType":"internet",` +
				`"ListenerPortsAndProtocol":{"ListenerPortAndProtocol":[{"ListenerPort":80,"ListenerProtocol":"tcp"}]}}`
		}
	}
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func newTestNLBHandler(t *testing.T, fake *fakeSLB) *AlibabaNLBHandler {
	t.Helper()
	client, err := slb.NewClientWithAccessKey("ap-northeast-2", "test-id", "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	client.Domain = "slb.test.invalid"
	client.SetTransport(fake)
	return &AlibabaNLBHandler{Region: idrv.RegionInfo{Region: "ap-northeast-2"}, Client: client}
}

func testNLBReq() irs.NLBInfo {
	return irs.NLBInfo{
		IId:           irs.IID{NameId: "nlb-01"},
		VpcIID:        irs.IID{SystemId: "vpc-1"},
		Type:          "PUBLIC",
		Listener:      irs.ListenerInfo{Protocol: "TCP", Port: "80"},
		VMGroup:       irs.VMGroupInfo{Protocol: "TCP", Port: "80", VMs: &[]irs.IID{{NameId: "vm-01", SystemId: "i-1"}}},
		HealthChecker: irs.HealthCheckerInfo{Protocol: "TCP", Port: "80", Interval: 10, Timeout: 9, Threshold: 3},
	}
}

func assertRolledBackOnce(t *testing.T, fake *fakeSLB) {
	t.Helper()
	assertDeleteCalls(t, fake, 1)
}

func assertDeleteCalls(t *testing.T, fake *fakeSLB, want int) {
	t.Helper()
	if !slices.Equal(fake.deleted, slices.Repeat([]string{testCLBID}, want)) {
		t.Errorf("DeleteLoadBalancer calls = %v, want %d for %s (API calls: %v)", fake.deleted, want, testCLBID, fake.actions)
	}
}

func assertErrorContains(t *testing.T, err error, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("CreateNLB() error = nil, want an error")
	}
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("CreateNLB() error = %q, want it to contain %q", err, want)
		}
	}
}

func TestCreateNLBSuccessKeepsCLB(t *testing.T) {
	fake := &fakeSLB{}
	info, err := newTestNLBHandler(t, fake).CreateNLB(testNLBReq())
	if err != nil {
		t.Fatalf("CreateNLB() error = %v", err)
	}
	if info.IId.SystemId != testCLBID {
		t.Errorf("SystemId = %q, want %q", info.IId.SystemId, testCLBID)
	}
	if len(fake.deleted) != 0 {
		t.Errorf("CLB deleted after a successful create: %v", fake.deleted)
	}
}

func TestCreateNLBDoesNotDeleteWhenCLBWasNotCreated(t *testing.T) {
	fake := &fakeSLB{failOn: map[string]string{"CreateLoadBalancer": "Injected.Create"}}
	_, err := newTestNLBHandler(t, fake).CreateNLB(testNLBReq())
	assertErrorContains(t, err, "Injected.Create")
	if len(fake.deleted) != 0 {
		t.Errorf("DeleteLoadBalancer called although no CLB was created: %v", fake.deleted)
	}
}

func TestCreateNLBRollsBackOnError(t *testing.T) {
	for _, action := range []string{
		"CreateLoadBalancerTCPListener",
		"StartLoadBalancerListener",
		"AddBackendServers",
		"DescribeLoadBalancerAttribute",
		"DescribeLoadBalancerTCPListenerAttribute",
	} {
		t.Run(action, func(t *testing.T) {
			fake := &fakeSLB{failOn: map[string]string{action: "Injected.Step"}}
			_, err := newTestNLBHandler(t, fake).CreateNLB(testNLBReq())
			assertErrorContains(t, err, "Injected.Step")
			assertRolledBackOnce(t, fake)
		})
	}
}

func TestCreateNLBReportsCLBIDWhenRollbackFails(t *testing.T) {
	for _, action := range []string{
		"CreateLoadBalancerTCPListener",
		"AddBackendServers",
		"DescribeLoadBalancerAttribute",
	} {
		t.Run(action, func(t *testing.T) {
			fake := &fakeSLB{failOn: map[string]string{action: "Injected.Step", "DeleteLoadBalancer": "Injected.Delete"}}
			_, err := newTestNLBHandler(t, fake).CreateNLB(testNLBReq())
			assertErrorContains(t, err, "Injected.Step", "Injected.Delete", testCLBID)
			assertDeleteCalls(t, fake, nlbRollbackDeleteAttempts)
		})
	}
}

func TestCreateNLBRollsBackOnPanic(t *testing.T) {
	for _, tc := range []struct {
		name   string
		failOn map[string]string
	}{
		{name: "rollback succeeds"},
		{name: "rollback fails", failOn: map[string]string{"DeleteLoadBalancer": "Injected.Delete"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			out := cblogger.Out
			cblogger.SetOutput(&logs)
			defer cblogger.SetOutput(out)

			fake := &fakeSLB{panicOn: "AddBackendServers", failOn: tc.failOn}
			handler := newTestNLBHandler(t, fake)
			var recovered any
			func() {
				defer func() { recovered = recover() }()
				_, _ = handler.CreateNLB(testNLBReq())
			}()

			if recovered != "injected panic in AddBackendServers" {
				t.Errorf("recovered = %v, want the original panic to propagate", recovered)
			}
			if tc.failOn != nil {
				assertDeleteCalls(t, fake, nlbRollbackDeleteAttempts)
			} else {
				assertRolledBackOnce(t, fake)
			}
			if tc.failOn != nil {
				for _, want := range []string{testCLBID, "Injected.Delete"} {
					if !strings.Contains(logs.String(), want) {
						t.Errorf("log does not contain %q:\n%s", want, logs.String())
					}
				}
			}
		})
	}
}

func TestCreateNLBRetriesGetNLBBeforeRollback(t *testing.T) {
	// GetNLB fails with a temporary error on all but the last attempt.
	fake := &fakeSLB{failN: map[string]int{"DescribeLoadBalancerAttribute": nlbCreateGetAttempts - 1}}
	info, err := newTestNLBHandler(t, fake).CreateNLB(testNLBReq())
	if err != nil {
		t.Fatalf("CreateNLB() error = %v", err)
	}
	if info.IId.SystemId != testCLBID {
		t.Errorf("SystemId = %q, want %q", info.IId.SystemId, testCLBID)
	}
	if len(fake.deleted) != 0 {
		t.Errorf("CLB deleted although GetNLB succeeded on retry: %v", fake.deleted)
	}
}

func TestCreateNLBRetriesRollbackDelete(t *testing.T) {
	// The first DeleteLoadBalancer call fails with a temporary error; the retry succeeds.
	fake := &fakeSLB{
		failOn: map[string]string{"AddBackendServers": "Injected.Step"},
		failN:  map[string]int{"DeleteLoadBalancer": 1},
	}
	_, err := newTestNLBHandler(t, fake).CreateNLB(testNLBReq())
	assertErrorContains(t, err, "Injected.Step")
	if strings.Contains(err.Error(), "roll back") {
		t.Errorf("CreateNLB() error = %q, want no rollback failure after a successful retry", err)
	}
	assertDeleteCalls(t, fake, 2)
}

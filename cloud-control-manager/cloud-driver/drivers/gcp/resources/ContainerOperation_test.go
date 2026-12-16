package resources

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	container "google.golang.org/api/container/v1"
	"google.golang.org/api/option"
)

func TestContainerOperationResult(t *testing.T) {
	tests := []struct {
		name     string
		op       *container.Operation
		wantDone bool
		wantErr  bool
	}{
		{"running", &container.Operation{Status: "RUNNING"}, false, false},
		{"pending", &container.Operation{Status: "PENDING"}, false, false},
		{"done", &container.Operation{Status: "DONE"}, true, false},
		{"done with empty error", &container.Operation{Status: "DONE", Error: &container.Status{}}, true, false},
		{"done with error", &container.Operation{Status: "DONE", Error: &container.Status{Code: 9, Message: "node pool is being updated"}}, true, true},
		{"aborting", &container.Operation{Status: "ABORTING", StatusMessage: "aborted"}, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			done, err := containerOperationResult(tt.op)
			if done != tt.wantDone || (err != nil) != tt.wantErr {
				t.Fatalf("containerOperationResult() = (%v, %v), want (%v, err=%v)", done, err, tt.wantDone, tt.wantErr)
			}
		})
	}
}

// newFakeContainer returns a container client whose operation lookups answer with body.
func newFakeContainer(t *testing.T, body string) *container.Service {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	svc, err := container.NewService(context.Background(), option.WithEndpoint(srv.URL+"/"), option.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestWaitContainerOperationsReturnOperationError(t *testing.T) {
	InitLog()
	failed := newFakeContainer(t, `{"name":"op-1","operationType":"DELETE_CLUSTER","status":"DONE","error":{"code":9,"message":"cluster is busy"}}`)

	start := time.Now()
	err := WaitContainerOperationFail(failed, "p", "r", "z", "op-1", GCP_CONTAINER_OPERATION_DELETE_CLUSTER)
	if err == nil || !strings.Contains(err.Error(), "cluster is busy") {
		t.Fatalf("WaitContainerOperationFail() error = %v, want the operation's error", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("WaitContainerOperationFail() took %v, want it to return as soon as the operation failed", time.Since(start))
	}

	if err := WaitContainerOperationDone(failed, "p", "r", "z", "op-1", GCP_CONTAINER_OPERATION_DELETE_NODE_POOL, 60); err == nil {
		t.Fatal("WaitContainerOperationDone() error = nil, want the operation's error")
	}
	if err := WaitContainerOperationComplete(failed, "p", "r", "z", "op-1", GCP_CONTAINER_OPERATION_DELETE_NODE_POOL); err == nil {
		t.Fatal("WaitContainerOperationComplete() error = nil, want the operation's error")
	}

	succeeded := newFakeContainer(t, `{"name":"op-2","status":"DONE"}`)
	if err := WaitContainerOperationFail(succeeded, "p", "r", "z", "op-2", GCP_CONTAINER_OPERATION_DELETE_CLUSTER); err != nil {
		t.Fatalf("WaitContainerOperationFail() error = %v, want nil for a successful operation", err)
	}
}

func TestWaitContainerOperationDoneTimeoutIsError(t *testing.T) {
	InitLog()
	running := newFakeContainer(t, `{"name":"op-3","status":"RUNNING"}`)
	err := WaitContainerOperationDone(running, "p", "r", "z", "op-3", GCP_CONTAINER_OPERATION_DELETE_NODE_POOL, 0)
	if !errors.Is(err, errContainerOperationTimeout) {
		t.Fatalf("WaitContainerOperationDone() error = %v, want a timeout error", err)
	}
}

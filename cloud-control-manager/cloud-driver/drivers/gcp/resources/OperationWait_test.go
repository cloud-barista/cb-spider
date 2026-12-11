package resources

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/option"
)

// newFakeCompute returns a compute client whose operation lookups answer with status,
// switching to DONE after doneAfter calls (never if doneAfter < 0).
func newFakeCompute(t *testing.T, doneAfter int32, calls *atomic.Int32) *compute.Service {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		status := "RUNNING"
		if doneAfter >= 0 && n > doneAfter {
			status = "DONE"
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"op-1","status":"` + status + `"}`))
	}))
	t.Cleanup(srv.Close)
	svc, err := compute.NewService(context.Background(), option.WithEndpoint(srv.URL+"/"), option.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestWaitForGCPOperationsReturnWhenDone(t *testing.T) {
	var calls atomic.Int32
	svc := newFakeCompute(t, 1, &calls)
	if err := WaitForGCPZoneOperation(svc, context.Background(), "p", "z", "op-1"); err != nil {
		t.Fatalf("WaitForGCPZoneOperation() error = %v", err)
	}
	calls.Store(0)
	if err := WaitForGCPRegionOperation(svc, context.Background(), "p", "r", "op-1"); err != nil {
		t.Fatalf("WaitForGCPRegionOperation() error = %v", err)
	}
}

func TestWaitForGCPOperationsStopAtDeadline(t *testing.T) {
	saved := []time.Duration{gcpPublicIPOperationTimeout, gcpGlobalOperationTimeout, gcpZoneOperationTimeout}
	gcpPublicIPOperationTimeout, gcpGlobalOperationTimeout, gcpZoneOperationTimeout =
		300*time.Millisecond, 300*time.Millisecond, 300*time.Millisecond
	defer func() {
		gcpPublicIPOperationTimeout, gcpGlobalOperationTimeout, gcpZoneOperationTimeout = saved[0], saved[1], saved[2]
	}()
	for name, wait := range map[string]func(context.Context, *compute.Service) error{
		"zone": func(ctx context.Context, svc *compute.Service) error {
			return WaitForGCPZoneOperation(svc, ctx, "p", "z", "op-1")
		},
		"region": func(ctx context.Context, svc *compute.Service) error {
			return WaitForGCPRegionOperation(svc, ctx, "p", "r", "op-1")
		},
		"global (AnyCall)": func(ctx context.Context, svc *compute.Service) error {
			return waitForGlobalOperation(ctx, svc, "p", "op-1")
		},
		"zone (AnyCall)": func(ctx context.Context, svc *compute.Service) error {
			return waitForOperation(ctx, svc, "p", "z", "op-1")
		},
	} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			svc := newFakeCompute(t, -1, &calls) // never DONE
			// The caller's context has no deadline: only the built-in limit can stop the wait.
			start := time.Now()
			err := wait(context.Background(), svc)
			if err == nil {
				t.Fatal("wait returned nil for an operation that never finishes")
			}
			if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "deadline exceeded") {
				t.Errorf("error = %v, want a deadline error", err)
			}
			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Errorf("wait took %v after the deadline", elapsed)
			}
		})
	}
}

func TestSleepCtx(t *testing.T) {
	if err := sleepCtx(context.Background(), time.Millisecond); err != nil {
		t.Errorf("sleepCtx() = %v, want nil", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sleepCtx(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Errorf("sleepCtx() = %v, want context.Canceled", err)
	}
}

package resources

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	"github.com/sirupsen/logrus"
)

func TestWaitUntilDone(t *testing.T) {
	calls := 0
	err := waitUntil(time.Second, time.Millisecond, func() (bool, error) {
		calls++
		return calls == 3, nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("waitUntil() = %v after %d calls, want nil after 3", err, calls)
	}
}

func TestWaitUntilTimeout(t *testing.T) {
	err := waitUntil(20*time.Millisecond, time.Millisecond, func() (bool, error) { return false, nil })
	if !errors.Is(err, errIbmWaitTimeout) {
		t.Fatalf("waitUntil() = %v, want a timeout error", err)
	}
}

func TestWaitUntilToleratesTransientErrors(t *testing.T) {
	calls := 0
	transient := errors.New("temporary failure")
	err := waitUntil(time.Second, time.Millisecond, func() (bool, error) {
		calls++
		switch calls {
		case 1, 2, 4, 5: // never ibmWaitMaxConsecutiveErrors in a row
			return false, transient
		case 3:
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		t.Fatalf("waitUntil() = %v, want nil", err)
	}
}

func TestWaitUntilGivesUpOnConsecutiveErrors(t *testing.T) {
	calls := 0
	transient := errors.New("temporary failure")
	err := waitUntil(time.Second, time.Millisecond, func() (bool, error) {
		calls++
		return false, transient
	})
	if !errors.Is(err, transient) || calls != ibmWaitMaxConsecutiveErrors {
		t.Fatalf("waitUntil() = %v after %d calls, want the transient error after %d", err, calls, ibmWaitMaxConsecutiveErrors)
	}
}

func TestWaitUntilAbort(t *testing.T) {
	calls := 0
	terminal := errors.New("terminal failure")
	err := waitUntil(time.Second, time.Millisecond, func() (bool, error) {
		calls++
		return false, abortWait(terminal)
	})
	if err != terminal || calls != 1 {
		t.Fatalf("waitUntil() = %v after %d calls, want the terminal error after 1", err, calls)
	}
}

func TestWaitUntilIbmResourceGone(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	notFound := &core.DetailedResponse{StatusCode: http.StatusNotFound}
	serverErr := &core.DetailedResponse{StatusCode: http.StatusInternalServerError}

	// 'deleting' twice, then 404: gone
	calls := 0
	err := waitUntilIbmResourceGone("disk", "d-1", time.Second, time.Millisecond,
		func() (string, *core.DetailedResponse, error) {
			calls++
			if calls < 3 {
				return "deleting", nil, nil
			}
			return "", notFound, errors.New("volume not found")
		})
	if err != nil {
		t.Fatalf("gone after 404: got %v", err)
	}

	// a non-404 error is not "gone"
	err = waitUntilIbmResourceGone("disk", "d-1", time.Second, time.Millisecond,
		func() (string, *core.DetailedResponse, error) {
			return "", serverErr, errors.New("internal error")
		})
	if err == nil || errors.Is(err, errIbmWaitTimeout) {
		t.Fatalf("non-404 errors: got %v, want a non-timeout error", err)
	}

	// an error without a response is not "gone" either
	err = waitUntilIbmResourceGone("disk", "d-1", time.Second, time.Millisecond,
		func() (string, *core.DetailedResponse, error) {
			return "", nil, errors.New("connection reset")
		})
	if err == nil {
		t.Fatal("errors without response: got nil, want an error")
	}

	// still there after the timeout: error with the last status, and no "not found" wording
	// (Spider would treat that as already deleted)
	err = waitUntilIbmResourceGone("disk", "d-1", 20*time.Millisecond, time.Millisecond,
		func() (string, *core.DetailedResponse, error) {
			return "pending_deletion", nil, nil
		})
	if !errors.Is(err, errIbmWaitTimeout) || !strings.Contains(err.Error(), "pending_deletion") {
		t.Fatalf("timeout: got %v, want a timeout error with the last status", err)
	}
	if msg := strings.ToLower(strings.ReplaceAll(err.Error(), " ", "")); strings.Contains(msg, "notfound") || strings.Contains(msg, "notexist") {
		t.Fatalf("timeout error looks like a not-found error: %v", err)
	}

	// a 'failed' status (any case) stops the wait at once with an error
	for _, failed := range []string{"failed", "FAILED"} {
		calls = 0
		err = waitUntilIbmResourceGone("disk", "d-1", time.Second, time.Millisecond,
			func() (string, *core.DetailedResponse, error) {
				calls++
				return failed, nil, nil
			})
		if err == nil || errors.Is(err, errIbmWaitTimeout) || calls != 1 || !strings.Contains(err.Error(), failed) {
			t.Fatalf("status %q: got %v after %d calls, want a non-timeout error after 1", failed, err, calls)
		}
	}
}

func TestIsIbmFailedStatus(t *testing.T) {
	for status, want := range map[string]bool{"failed": true, "Failed": true, "deleting": false, "stable": false, "": false} {
		if got := isIbmFailedStatus(status); got != want {
			t.Errorf("isIbmFailedStatus(%q) = %v, want %v", status, got, want)
		}
	}
}

func TestIsIbmHTTPNotFound(t *testing.T) {
	if isIbmHTTPNotFound(nil) {
		t.Error("isIbmHTTPNotFound(nil) = true")
	}
	if !isIbmHTTPNotFound(&core.DetailedResponse{StatusCode: http.StatusNotFound}) {
		t.Error("isIbmHTTPNotFound(404) = false")
	}
	if isIbmHTTPNotFound(&core.DetailedResponse{StatusCode: http.StatusConflict}) {
		t.Error("isIbmHTTPNotFound(409) = true")
	}
}

func TestIsVNIDetached(t *testing.T) {
	stable := core.StringPtr(vpcv1.VirtualNetworkInterfaceLifecycleStateStableConst)
	updating := core.StringPtr(vpcv1.VirtualNetworkInterfaceLifecycleStateUpdatingConst)
	target := &vpcv1.VirtualNetworkInterfaceTarget{}
	cases := []struct {
		name string
		vni  *vpcv1.VirtualNetworkInterface
		want bool
	}{
		{"nil", nil, false},
		{"attached", &vpcv1.VirtualNetworkInterface{Target: target, LifecycleState: stable}, false},
		{"no target, updating", &vpcv1.VirtualNetworkInterface{LifecycleState: updating}, false},
		{"no target, stable", &vpcv1.VirtualNetworkInterface{LifecycleState: stable}, true},
		{"no target, no state", &vpcv1.VirtualNetworkInterface{}, true},
	}
	for _, c := range cases {
		if got := isVNIDetached(c.vni); got != c.want {
			t.Errorf("%s: isVNIDetached() = %v, want %v", c.name, got, c.want)
		}
	}
}

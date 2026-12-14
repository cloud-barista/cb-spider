package resources

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

func TestWaitUntil(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	transient := errors.New("transient")
	failed := errors.New("failed state")

	type step struct {
		done bool
		err  error
	}
	tests := []struct {
		name      string
		steps     []step
		timeout   time.Duration
		wantErr   bool
		wantIs    error
		wantCalls int
	}{
		{name: "done at once", steps: []step{{done: true}}, timeout: time.Second, wantCalls: 1},
		{name: "done after polls", steps: []step{{}, {}, {done: true}}, timeout: time.Second, wantCalls: 3},
		{name: "tolerates transient errors", steps: []step{{err: transient}, {err: transient}, {err: transient}, {done: true}}, timeout: time.Second, wantCalls: 4},
		{name: "error count resets after success", steps: []step{{err: transient}, {err: transient}, {err: transient}, {}, {err: transient}, {err: transient}, {err: transient}, {done: true}}, timeout: time.Second, wantCalls: 8},
		{name: "too many errors in a row", steps: []step{{err: transient}, {err: transient}, {err: transient}, {err: transient}, {done: true}}, timeout: time.Second, wantErr: true, wantIs: transient, wantCalls: 4},
		{name: "terminal error stops at once", steps: []step{{}, {err: stopWaiting(failed)}, {done: true}}, timeout: time.Second, wantErr: true, wantIs: failed, wantCalls: 2},
		{name: "timeout is an error", steps: nil, timeout: 20 * time.Millisecond, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := waitUntil("test", tc.timeout, time.Millisecond, func() (bool, error) {
				calls++
				if calls > len(tc.steps) {
					return false, nil // never done
				}
				s := tc.steps[calls-1]
				return s.done, s.err
			})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
				t.Fatalf("err = %v, want it to wrap %v", err, tc.wantIs)
			}
			if tc.steps == nil {
				if err == nil || !strings.Contains(err.Error(), "timed out") {
					t.Fatalf("err = %v, want a timeout error", err)
				}
				return
			}
			if calls != tc.wantCalls {
				t.Fatalf("calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}

func TestWaitUntilTimeoutKeepsLastError(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	transient := errors.New("transient")
	calls := 0
	err := waitUntil("test", 0, time.Millisecond, func() (bool, error) {
		calls++
		return false, transient
	})
	if !errors.Is(err, transient) || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v, want a timeout error wrapping the last probe error", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}

package resources

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNcpWaitUntilDone(t *testing.T) {
	calls := 0
	err := ncpWaitUntil("x", time.Second, time.Millisecond, func() (ncpWaitState, error) {
		calls++
		return ncpWaitState{done: calls == 3, status: "TERMTING"}, nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("got err=%v calls=%d, want nil and 3", err, calls)
	}
}

func TestNcpWaitUntilFailedStopsAtOnce(t *testing.T) {
	calls := 0
	err := ncpWaitUntil("x", time.Second, time.Millisecond, func() (ncpWaitState, error) {
		calls++
		return ncpWaitState{failed: true, status: "error"}, nil
	})
	if err == nil || calls != 1 || !strings.Contains(err.Error(), "error") {
		t.Fatalf("got err=%v calls=%d, want an error after 1 call", err, calls)
	}
}

func TestNcpWaitUntilToleratesFewErrors(t *testing.T) {
	calls := 0
	err := ncpWaitUntil("x", time.Second, time.Millisecond, func() (ncpWaitState, error) {
		calls++
		if calls <= ncpWaitMaxConsecutiveErrors-1 {
			return ncpWaitState{}, errors.New("throttled")
		}
		return ncpWaitState{done: true}, nil
	})
	if err != nil {
		t.Fatalf("got %v, want nil after %d transient errors", err, ncpWaitMaxConsecutiveErrors-1)
	}

	calls = 0
	err = ncpWaitUntil("x", time.Second, time.Millisecond, func() (ncpWaitState, error) {
		calls++
		return ncpWaitState{}, errors.New("throttled")
	})
	if err == nil || calls != ncpWaitMaxConsecutiveErrors {
		t.Fatalf("got err=%v calls=%d, want an error after %d calls", err, calls, ncpWaitMaxConsecutiveErrors)
	}
}

func TestNcpWaitUntilTimeout(t *testing.T) {
	err := ncpWaitUntil("x", 5*time.Millisecond, time.Millisecond, func() (ncpWaitState, error) {
		return ncpWaitState{status: "RUN"}, nil
	})
	if !errors.Is(err, errNcpWaitTimeout) {
		t.Fatalf("got %v, want a timeout error", err)
	}
}

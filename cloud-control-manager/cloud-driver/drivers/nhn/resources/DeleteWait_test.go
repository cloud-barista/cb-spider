package resources

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	nhnsdk "github.com/cloud-barista/nhncloud-sdk-go"
	"github.com/sirupsen/logrus"
)

func init() {
	if cblogger == nil {
		cblogger = logrus.New()
	}
}

func TestNhnWaitUntilDone(t *testing.T) {
	calls := 0
	err := nhnWaitUntil("x", time.Second, time.Millisecond, func() (nhnWaitState, error) {
		calls++
		return nhnWaitState{done: calls == 3, status: "deleting"}, nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("got err=%v calls=%d, want nil and 3", err, calls)
	}
}

func TestNhnWaitUntilFailedStopsAtOnce(t *testing.T) {
	calls := 0
	err := nhnWaitUntil("x", time.Second, time.Millisecond, func() (nhnWaitState, error) {
		calls++
		return nhnWaitState{failed: true, status: "error_deleting"}, nil
	})
	if err == nil || calls != 1 || !strings.Contains(err.Error(), "error_deleting") {
		t.Fatalf("got err=%v calls=%d, want an error after 1 call", err, calls)
	}
}

func TestNhnWaitUntilToleratesFewErrors(t *testing.T) {
	calls := 0
	err := nhnWaitUntil("x", time.Second, time.Millisecond, func() (nhnWaitState, error) {
		calls++
		if calls <= nhnWaitMaxConsecutiveErrors-1 {
			return nhnWaitState{}, errors.New("throttled")
		}
		return nhnWaitState{done: true}, nil
	})
	if err != nil {
		t.Fatalf("got %v, want nil after %d transient errors", err, nhnWaitMaxConsecutiveErrors-1)
	}

	// errors that are not in a row are not summed up
	calls = 0
	err = nhnWaitUntil("x", time.Second, time.Millisecond, func() (nhnWaitState, error) {
		calls++
		switch {
		case calls == 5:
			return nhnWaitState{done: true}, nil
		case calls%2 == 1:
			return nhnWaitState{}, errors.New("throttled")
		}
		return nhnWaitState{status: "deleting"}, nil
	})
	if err != nil {
		t.Fatalf("got %v, want nil when errors are not in a row", err)
	}

	calls = 0
	err = nhnWaitUntil("x", time.Second, time.Millisecond, func() (nhnWaitState, error) {
		calls++
		return nhnWaitState{}, errors.New("throttled")
	})
	if err == nil || calls != nhnWaitMaxConsecutiveErrors {
		t.Fatalf("got err=%v calls=%d, want an error after %d calls", err, calls, nhnWaitMaxConsecutiveErrors)
	}
}

func TestNhnWaitUntilTimeout(t *testing.T) {
	err := nhnWaitUntil("x", 5*time.Millisecond, time.Millisecond, func() (nhnWaitState, error) {
		return nhnWaitState{status: "deleting"}, nil
	})
	if !errors.Is(err, errNhnWaitTimeout) {
		t.Fatalf("got %v, want a timeout error", err)
	}
}

func TestNhnIsNotFound(t *testing.T) {
	notFound := nhnsdk.ErrDefault404{ErrUnexpectedResponseCode: nhnsdk.ErrUnexpectedResponseCode{Actual: 404}}
	if !nhnIsNotFound(notFound) {
		t.Fatalf("ErrDefault404 not detected")
	}
	if !nhnIsNotFound(fmt.Errorf("wrapped: %w", notFound)) {
		t.Fatalf("wrapped ErrDefault404 not detected")
	}
	if nhnIsNotFound(nhnsdk.ErrDefault500{ErrUnexpectedResponseCode: nhnsdk.ErrUnexpectedResponseCode{Actual: 500}}) {
		t.Fatalf("500 detected as not found")
	}
	if nhnIsNotFound(errors.New("boom")) || nhnIsNotFound(nil) {
		t.Fatalf("plain error or nil detected as not found")
	}
}

func TestNhnDeleteStates(t *testing.T) {
	cases := []struct {
		name         string
		got          nhnWaitState
		done, failed bool
	}{
		{"volume deleting", nhnVolumeDeleteState("deleting"), false, false},
		{"volume deleted", nhnVolumeDeleteState("deleted"), true, false},
		{"volume error", nhnVolumeDeleteState("error"), false, true},
		{"volume error_deleting", nhnVolumeDeleteState("error_deleting"), false, true},
		{"lb pending", nhnLBDeleteState("PENDING_DELETE"), false, false},
		{"lb deleted", nhnLBDeleteState("DELETED"), true, false},
		{"lb error", nhnLBDeleteState("ERROR"), false, true},
		{"gateway available", nhnGatewayDeleteState("available"), false, false},
		{"gateway error", nhnGatewayDeleteState("error"), false, true},
	}
	for _, c := range cases {
		if c.got.done != c.done || c.got.failed != c.failed {
			t.Errorf("%s: got done=%v failed=%v, want done=%v failed=%v", c.name, c.got.done, c.got.failed, c.done, c.failed)
		}
	}
}

func TestNhnRDSDeleteState(t *testing.T) {
	list := []nhnRDSDBInstance{{DBInstanceId: "other", DBInstanceStatus: "AVAILABLE"}}
	if s := nhnRDSDeleteState(list, "db-1"); !s.done {
		t.Fatalf("not listed: got %+v, want done", s)
	}
	for status, want := range map[string]nhnWaitState{
		"DELETING":       {},
		"DELETED":        {done: true},
		"FAIL_TO_DELETE": {failed: true},
	} {
		s := nhnRDSDeleteState(append(list, nhnRDSDBInstance{DBInstanceId: "db-1", DBInstanceStatus: status}), "db-1")
		if s.done != want.done || s.failed != want.failed {
			t.Errorf("%s: got %+v, want done=%v failed=%v", status, s, want.done, want.failed)
		}
	}
}

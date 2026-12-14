package resources

import (
	"errors"
	"fmt"
	"testing"
	"time"

	ktvpclb "github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/loadbalancer/v1/loadbalancers"
	"github.com/cloud-barista/ktcloudvpc-sdk-go/openstack/networking/v2/ports"
	"github.com/sirupsen/logrus"
)

func initTestLogger() {
	if cblogger == nil {
		cblogger = logrus.New()
	}
}

func TestWaitUntilGoneSucceedsWhenGone(t *testing.T) {
	initTestLogger()
	calls := 0
	err := waitUntilGone(time.Second, time.Millisecond, func() (bool, error) {
		calls++
		return calls >= 3, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 3 {
		t.Fatalf("expected 3 probes, got %d", calls)
	}
}

func TestWaitUntilGoneTimesOut(t *testing.T) {
	initTestLogger()
	err := waitUntilGone(20*time.Millisecond, 5*time.Millisecond, func() (bool, error) {
		return false, nil
	})
	if err == nil {
		t.Fatal("expected a timeout error")
	}
}

func TestWaitUntilGoneToleratesTransientErrors(t *testing.T) {
	initTestLogger()
	calls := 0
	err := waitUntilGone(time.Second, time.Millisecond, func() (bool, error) {
		calls++
		switch calls {
		case 1, 2, 4, 5:
			return false, errors.New("transient")
		case 3:
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestWaitUntilGoneFailsAfterConsecutiveErrors(t *testing.T) {
	initTestLogger()
	calls := 0
	probeErr := errors.New("api down")
	err := waitUntilGone(time.Second, time.Millisecond, func() (bool, error) {
		calls++
		return true, probeErr // an error must never be read as gone
	})
	if !errors.Is(err, probeErr) {
		t.Fatalf("expected the probe error, got %v", err)
	}
	if calls != maxConsecutiveWaitErrors {
		t.Fatalf("expected %d probes, got %d", maxConsecutiveWaitErrors, calls)
	}
}

func TestWaitUntilGoneFailsFastOnTerminalState(t *testing.T) {
	initTestLogger()
	calls := 0
	err := waitUntilGone(time.Second, time.Millisecond, func() (bool, error) {
		calls++
		return false, fmt.Errorf("error_deleting: %w", errTerminalState)
	})
	if !errors.Is(err, errTerminalState) || calls != 1 {
		t.Fatalf("expected an immediate terminal error, got %v after %d probes", err, calls)
	}
}

func TestDiskDeletionDone(t *testing.T) {
	cases := []struct {
		status   string
		done     bool
		terminal bool
	}{
		{"deleting", false, false},
		{"available", false, false},
		{"deleted", true, false},
		{"error_deleting", false, true},
	}
	for _, c := range cases {
		done, err := diskDeletionDone(c.status)
		if done != c.done || errors.Is(err, errTerminalState) != c.terminal {
			t.Errorf("status %q: got done=%v err=%v", c.status, done, err)
		}
	}
}

func TestContainsNlbID(t *testing.T) {
	list := []ktvpclb.LoadBalancer{{NlbID: "111"}, {NlbID: "222"}}
	if !containsNlbID(list, "222") {
		t.Error("expected 222 to be found")
	}
	if containsNlbID(list, "333") {
		t.Error("expected 333 not to be found")
	}
	if containsNlbID(nil, "111") {
		t.Error("expected an empty list not to contain any NLB")
	}
}

func TestIsPortAttachedToVM(t *testing.T) {
	if !isPortAttachedToVM(&ports.Port{DeviceOwner: "compute:nova", DeviceID: "vm-1"}) {
		t.Error("expected a compute-owned port to be attached")
	}
	if isPortAttachedToVM(&ports.Port{DeviceOwner: "", DeviceID: ""}) {
		t.Error("expected an unbound port to be detached")
	}
}

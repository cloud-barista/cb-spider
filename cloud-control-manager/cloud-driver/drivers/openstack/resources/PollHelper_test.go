package resources

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/sirupsen/logrus"
)

func init() {
	if cblogger == nil {
		cblogger = logrus.New()
	}
}

func err404() error {
	return gophercloud.ErrUnexpectedResponseCode{Actual: http.StatusNotFound}
}

func err500() error {
	return gophercloud.ErrUnexpectedResponseCode{Actual: http.StatusInternalServerError}
}

func TestPollUntilDone(t *testing.T) {
	calls := 0
	err := pollUntil(time.Second, time.Millisecond, 3, func() (bool, error) {
		calls++
		return calls == 3, nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestPollUntilTimeout(t *testing.T) {
	err := pollUntil(20*time.Millisecond, 5*time.Millisecond, 3, func() (bool, error) {
		return false, nil
	})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout, got %v", err)
	}
}

func TestPollUntilStopError(t *testing.T) {
	cause := errors.New("terminal")
	calls := 0
	err := pollUntil(time.Second, time.Millisecond, 3, func() (bool, error) {
		calls++
		return false, stopPolling(cause)
	})
	if !errors.Is(err, cause) || calls != 1 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestPollUntilConsecutiveErrors(t *testing.T) {
	calls := 0
	err := pollUntil(time.Second, time.Millisecond, 3, func() (bool, error) {
		calls++
		return false, err500()
	})
	if err == nil || calls != 3 || !strings.Contains(err.Error(), "consecutive") {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestPollUntilErrorCountResets(t *testing.T) {
	calls := 0
	err := pollUntil(time.Second, time.Millisecond, 2, func() (bool, error) {
		calls++
		switch calls {
		case 1, 3:
			return false, err500()
		case 5:
			return true, nil
		}
		return false, nil
	})
	if err != nil || calls != 5 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
}

func TestIsNotFoundErr(t *testing.T) {
	if !isNotFoundErr(err404()) {
		t.Fatal("404 must be not found")
	}
	if isNotFoundErr(err500()) || isNotFoundErr(errors.New("not found")) || isNotFoundErr(nil) {
		t.Fatal("only a 404 response is not found")
	}
}

func isStop(err error) bool {
	var stop *pollStopError
	return errors.As(err, &stop)
}

func TestNLBActiveProbeResult(t *testing.T) {
	if done, err := nlbActiveProbeResult("NLB", "ACTIVE", nil); !done || err != nil {
		t.Fatalf("ACTIVE: done=%v err=%v", done, err)
	}
	if done, err := nlbActiveProbeResult("NLB", "PENDING_CREATE", nil); done || err != nil {
		t.Fatalf("PENDING_CREATE: done=%v err=%v", done, err)
	}
	if _, err := nlbActiveProbeResult("NLB", "ERROR", nil); !isStop(err) {
		t.Fatalf("ERROR must stop, got %v", err)
	}
	if _, err := nlbActiveProbeResult("NLB", "", err404()); !isStop(err) {
		t.Fatalf("404 must stop, got %v", err)
	}
	if _, err := nlbActiveProbeResult("NLB", "", err500()); err == nil || isStop(err) {
		t.Fatalf("500 must be retried, got %v", err)
	}
}

func TestNLBDeleteProbeResult(t *testing.T) {
	if done, err := nlbDeleteProbeResult("", err404()); !done || err != nil {
		t.Fatalf("404: done=%v err=%v", done, err)
	}
	if done, err := nlbDeleteProbeResult("DELETED", nil); !done || err != nil {
		t.Fatalf("DELETED: done=%v err=%v", done, err)
	}
	if done, err := nlbDeleteProbeResult("PENDING_DELETE", nil); done || err != nil {
		t.Fatalf("PENDING_DELETE: done=%v err=%v", done, err)
	}
	if _, err := nlbDeleteProbeResult("ERROR", nil); !isStop(err) {
		t.Fatalf("ERROR must stop, got %v", err)
	}
	if _, err := nlbDeleteProbeResult("", err500()); err == nil || isStop(err) {
		t.Fatalf("500 must be retried, got %v", err)
	}
}

func TestNICDetachProbeResult(t *testing.T) {
	if done, err := nicDetachProbeResult("", nil); !done || err != nil {
		t.Fatalf("empty device: done=%v err=%v", done, err)
	}
	if done, err := nicDetachProbeResult("vm-1", nil); done || err != nil {
		t.Fatalf("bound device: done=%v err=%v", done, err)
	}
	if done, err := nicDetachProbeResult("", err404()); !done || err != nil {
		t.Fatalf("404: done=%v err=%v", done, err)
	}
	if _, err := nicDetachProbeResult("", err500()); err == nil || isStop(err) {
		t.Fatalf("500 must be retried, got %v", err)
	}
}

func TestDiskDetachProbeResult(t *testing.T) {
	if done, err := diskDetachProbeResult("available"); !done || err != nil {
		t.Fatalf("available: done=%v err=%v", done, err)
	}
	for _, s := range []string{"in-use", "detaching"} {
		if done, err := diskDetachProbeResult(s); done || err != nil {
			t.Fatalf("%s: done=%v err=%v", s, done, err)
		}
	}
	for _, s := range []string{"error", "error_detaching"} {
		if _, err := diskDetachProbeResult(s); !isStop(err) {
			t.Fatalf("%s must stop, got %v", s, err)
		}
	}
}

func TestDiskDeleteProbeResult(t *testing.T) {
	if done, err := diskDeleteProbeResult("", err404()); !done || err != nil {
		t.Fatalf("404: done=%v err=%v", done, err)
	}
	if done, err := diskDeleteProbeResult("deleting", nil); done || err != nil {
		t.Fatalf("deleting: done=%v err=%v", done, err)
	}
	if _, err := diskDeleteProbeResult("error_deleting", nil); !isStop(err) {
		t.Fatalf("error_deleting must stop, got %v", err)
	}
	if _, err := diskDeleteProbeResult("", err500()); err == nil || isStop(err) {
		t.Fatalf("500 must be retried, got %v", err)
	}
}

// TestDiskDetachWaitsThroughInUse checks that a detach wait keeps polling while
// the volume is still in-use and succeeds once it becomes available.
func TestDiskDetachWaitsThroughInUse(t *testing.T) {
	statuses := []string{"in-use", "in-use", "detaching", "available"}
	i := 0
	err := pollUntil(time.Second, time.Millisecond, 3, func() (bool, error) {
		s := statuses[i]
		i++
		return diskDetachProbeResult(s)
	})
	if err != nil || i != len(statuses) {
		t.Fatalf("err=%v polls=%d", err, i)
	}
}

package resources

import (
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/sirupsen/logrus"
)

func TestWaitUntilGone(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	errTransient := errors.New("throttled")
	errFatal := errors.New("access denied")

	tests := []struct {
		name    string
		results []error // nil = not done yet, errDone = done
		timeout time.Duration
		wantErr error
		wantOK  bool
		calls   int
	}{
		{name: "done at once", results: []error{errDone}, timeout: time.Second, wantOK: true, calls: 1},
		{name: "done after polling", results: []error{nil, nil, errDone}, timeout: time.Second, wantOK: true, calls: 3},
		{name: "transient errors tolerated", results: []error{errTransient, errTransient, nil, errDone}, timeout: time.Second, wantOK: true, calls: 4},
		{name: "too many errors in a row", results: []error{errTransient, errTransient, errTransient, errDone}, timeout: time.Second, wantErr: errTransient, calls: 3},
		{name: "error counter resets", results: []error{errTransient, errTransient, nil, errTransient, errTransient, errDone}, timeout: time.Second, wantOK: true, calls: 6},
		{name: "permanent error fails at once", results: []error{stopWaiting(errFatal), errDone}, timeout: time.Second, wantErr: errFatal, calls: 1},
		{name: "timeout is an error", results: nil, timeout: 20 * time.Millisecond},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := waitUntilGone("test resource", tc.timeout, time.Millisecond, func() (bool, error) {
				calls++
				if calls > len(tc.results) {
					return false, nil
				}
				r := tc.results[calls-1]
				if r == errDone {
					return true, nil
				}
				return false, r
			})
			if tc.wantOK {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
			} else {
				if err == nil {
					t.Fatal("expected an error")
				}
				if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
					t.Fatalf("error %v does not wrap %v", err, tc.wantErr)
				}
			}
			if tc.calls > 0 && calls != tc.calls {
				t.Fatalf("probe called %d times, want %d", calls, tc.calls)
			}
		})
	}
}

var errDone = errors.New("done")

func TestAwsErrCode(t *testing.T) {
	if got := awsErrCode(awserr.New("InvalidSnapshot.InUse", "in use", nil)); got != "InvalidSnapshot.InUse" {
		t.Fatalf("got %q", got)
	}
	if got := awsErrCode(stopWaiting(awserr.New("X", "x", nil))); got != "X" {
		t.Fatalf("wrapped: got %q", got)
	}
	if got := awsErrCode(errors.New("plain")); got != "" {
		t.Fatalf("plain: got %q", got)
	}
}

func TestNlbENIDescription(t *testing.T) {
	got, err := nlbENIDescription("arn:aws:elasticloadbalancing:us-east-2:635484366616:loadbalancer/net/spider-nlb-01/1dee7370037afd6d")
	if err != nil || got != "ELB net/spider-nlb-01/1dee7370037afd6d" {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{"", "spider-nlb-01", "arn:aws:elasticloadbalancing:us-east-2:1:targetgroup/tg/abc", "arn:aws:elasticloadbalancing:us-east-2:1:loadbalancer/net/x"} {
		if _, err := nlbENIDescription(bad); err == nil {
			t.Fatalf("expected an error for %q", bad)
		}
	}
}

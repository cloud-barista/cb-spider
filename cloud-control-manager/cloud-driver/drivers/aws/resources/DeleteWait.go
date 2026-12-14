package resources

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go/aws/awserr"
)

// maxTransientWaitErrors is how many probe errors in a row waitUntilGone tolerates before it fails.
const maxTransientWaitErrors = 3

// permanentWaitError marks a probe error that must stop waitUntilGone at once instead of being retried.
type permanentWaitError struct{ err error }

func (e *permanentWaitError) Error() string { return e.err.Error() }
func (e *permanentWaitError) Unwrap() error { return e.err }

// stopWaiting wraps err so that waitUntilGone returns it without retrying.
func stopWaiting(err error) error {
	if err == nil {
		return nil
	}
	return &permanentWaitError{err: err}
}

// waitUntilGone calls probe every interval until it reports done. It tolerates up to
// maxTransientWaitErrors probe errors in a row, fails at once on an error wrapped with
// stopWaiting, and fails after timeout. It never reports success on timeout or on an error.
func waitUntilGone(what string, timeout, interval time.Duration, probe func() (bool, error)) error {
	deadline := time.Now().Add(timeout)
	errCount := 0
	for {
		done, err := probe()
		if err != nil {
			var perm *permanentWaitError
			if errors.As(err, &perm) {
				return fmt.Errorf("failed while waiting for %s: %w", what, perm.err)
			}
			errCount++
			if errCount >= maxTransientWaitErrors {
				return fmt.Errorf("failed while waiting for %s after %d errors in a row: %w", what, errCount, err)
			}
		} else {
			errCount = 0
			if done {
				return nil
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("timed out after %v waiting for %s: %w", timeout, what, err)
			}
			return fmt.Errorf("timed out after %v waiting for %s", timeout, what)
		}
		time.Sleep(interval)
	}
}

// awsErrCode returns the AWS error code of err, or "" if err is not an awserr.Error.
func awsErrCode(err error) string {
	var aerr awserr.Error
	if errors.As(err, &aerr) {
		return aerr.Code()
	}
	return ""
}

// nlbENIDescription returns the description AWS gives the network interfaces of a network load
// balancer ("ELB net/<name>/<id>"), derived from its ARN
// (arn:aws:elasticloadbalancing:<region>:<account>:loadbalancer/net/<name>/<id>).
func nlbENIDescription(nlbArn string) (string, error) {
	const marker = ":loadbalancer/"
	idx := strings.Index(nlbArn, marker)
	if idx < 0 {
		return "", fmt.Errorf("unexpected NLB ARN format: %s", nlbArn)
	}
	suffix := nlbArn[idx+len(marker):]
	if strings.Count(suffix, "/") != 2 {
		return "", fmt.Errorf("unexpected NLB ARN format: %s", nlbArn)
	}
	return "ELB " + suffix, nil
}

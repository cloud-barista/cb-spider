// Cloud Driver of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is the polling helper used by the Alibaba delete paths.

package resources

import (
	"errors"
	"fmt"
	"time"
)

// deleteWaitMaxConsecutiveErrors is the number of probe errors in a row that waitUntil tolerates.
const deleteWaitMaxConsecutiveErrors = 3

// Timeouts and intervals of the delete waits; variables so that tests can shorten them.
var (
	nicDeleteWaitTimeout      = 5 * time.Minute
	nicDeleteWaitInterval     = 5 * time.Second
	myImageDeleteWaitTimeout  = 10 * time.Minute
	myImageDeleteWaitInterval = 5 * time.Second
	snapshotDeleteAttempts    = 5
	snapshotDeleteInterval    = 5 * time.Second
	natDeleteWaitTimeout      = 10 * time.Minute
	natDeleteWaitInterval     = 5 * time.Second
	eipReleaseWaitTimeout     = 2 * time.Minute
	eipReleaseWaitInterval    = 3 * time.Second
	nlbDeleteWaitTimeout      = 5 * time.Minute
	nlbDeleteWaitInterval     = 5 * time.Second
	vpcDeleteWaitTimeout      = 5 * time.Minute
	vpcDeleteWaitInterval     = 3 * time.Second
)

// waitTerminalError marks a probe error that must stop the wait at once (e.g. a failure state).
type waitTerminalError struct{ err error }

func (e *waitTerminalError) Error() string { return e.err.Error() }
func (e *waitTerminalError) Unwrap() error { return e.err }

// stopWaiting wraps err so that waitUntil returns it at once instead of retrying.
func stopWaiting(err error) error { return &waitTerminalError{err: err} }

// waitUntil calls probe every interval until it reports done, and returns nil then.
// It returns an error when the timeout expires, when probe fails more than
// deleteWaitMaxConsecutiveErrors times in a row, or at once when probe returns an error
// wrapped by stopWaiting. It never returns nil unless probe reported done.
func waitUntil(what string, timeout, interval time.Duration, probe func() (done bool, err error)) error {
	deadline := time.Now().Add(timeout)
	consecutiveErrs := 0
	for {
		done, err := probe()
		if err != nil {
			var terminal *waitTerminalError
			if errors.As(err, &terminal) {
				return fmt.Errorf("failed while waiting until %s: %w", what, terminal.err)
			}
			consecutiveErrs++
			if consecutiveErrs > deleteWaitMaxConsecutiveErrors {
				return fmt.Errorf("failed while waiting until %s: %w", what, err)
			}
			cblogger.Warnf("probe failed while waiting until %s (%d/%d): %v", what, consecutiveErrs, deleteWaitMaxConsecutiveErrors, err)
		} else {
			consecutiveErrs = 0
			if done {
				return nil
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("timed out after %v waiting until %s: %w", timeout, what, err)
			}
			return fmt.Errorf("timed out after %v waiting until %s", timeout, what)
		}
		time.Sleep(interval)
	}
}

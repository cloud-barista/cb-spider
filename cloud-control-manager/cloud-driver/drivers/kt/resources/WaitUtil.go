// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista

package resources

import (
	"errors"
	"fmt"
	"time"
)

// errTerminalState marks a probe error that must stop waiting at once (e.g. 'error_deleting').
// A probe wraps it with %w; any other probe error is treated as transient.
var errTerminalState = errors.New("terminal state")

// maxConsecutiveWaitErrors is how many transient probe errors in a row waitUntilGone tolerates.
const maxConsecutiveWaitErrors = 3

// waitUntilGone polls probe every interval until it reports gone, up to timeout.
// It fails on timeout, on a probe error wrapping errTerminalState, and after
// maxConsecutiveWaitErrors transient probe errors in a row. It never returns nil unless probe reported gone.
func waitUntilGone(timeout, interval time.Duration, probe func() (bool, error)) error {
	deadline := time.Now().Add(timeout)
	consecutiveErrs := 0
	for {
		gone, err := probe()
		if err != nil {
			if errors.Is(err, errTerminalState) {
				return err
			}
			consecutiveErrs++
			if consecutiveErrs >= maxConsecutiveWaitErrors {
				return fmt.Errorf("failed to check the resource status %d times in a row: %w", consecutiveErrs, err)
			}
			if cblogger != nil {
				cblogger.Warnf("Failed to check the resource status (%d/%d): %v", consecutiveErrs, maxConsecutiveWaitErrors, err)
			}
		} else {
			consecutiveErrs = 0
			if gone {
				return nil
			}
		}
		if time.Now().Add(interval).After(deadline) {
			if err != nil {
				return fmt.Errorf("timed out after %v waiting for the resource to be gone: %w", timeout, err)
			}
			return fmt.Errorf("timed out after %v waiting for the resource to be gone", timeout)
		}
		time.Sleep(interval)
	}
}

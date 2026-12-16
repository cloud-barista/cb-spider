// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// NCP delete/detach wait helpers
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"errors"
	"fmt"
	"time"
)

const (
	// ncpDeleteWaitTimeout bounds the wait for an NCP resource to be gone after its delete request.
	ncpDeleteWaitTimeout = 10 * time.Minute
	// ncpDetachWaitTimeout bounds the wait for a detach/disassociate to complete.
	ncpDetachWaitTimeout = 5 * time.Minute
	// ncpWaitInterval is the polling interval of the delete/detach waits.
	ncpWaitInterval = 3 * time.Second
	// ncpWaitMaxConsecutiveErrors is the number of lookup errors in a row after which a wait gives up.
	ncpWaitMaxConsecutiveErrors = 3
)

// errNcpWaitTimeout is wrapped by the error ncpWaitUntil returns when the timeout expires.
var errNcpWaitTimeout = errors.New("wait timed out")

// ncpWaitState is what a probe of ncpWaitUntil reports about the resource it waits for.
type ncpWaitState struct {
	done   bool   // the awaited state is reached (e.g. the resource is gone)
	failed bool   // the resource is in a state it will not leave by itself (e.g. 'error')
	status string // the current status, for the log and the error message
}

// ncpWaitUntil polls probe every interval until it reports done, reports failed (returned as an
// error at once), or the timeout expires (an error). Probe errors are transient: up to
// ncpWaitMaxConsecutiveErrors in a row are tolerated, then the last one is returned.
func ncpWaitUntil(what string, timeout, interval time.Duration, probe func() (ncpWaitState, error)) error {
	deadline := time.Now().Add(timeout)
	consecutiveErrs := 0
	lastStatus := ""
	for {
		state, err := probe()
		if err != nil {
			consecutiveErrs++
			if consecutiveErrs >= ncpWaitMaxConsecutiveErrors {
				return fmt.Errorf("failed to check %s after %d errors in a row: %w", what, consecutiveErrs, err)
			}
		} else {
			consecutiveErrs = 0
			lastStatus = state.status
			if state.done {
				return nil
			}
			if state.failed {
				return fmt.Errorf("%s: the resource is in status '%s'", what, state.status)
			}
			cblogger.Infof("waiting for %s (status '%s')", what, state.status)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: still not done after %v (last status '%s'): %w", what, timeout, lastStatus, errNcpWaitTimeout)
		}
		time.Sleep(interval)
	}
}

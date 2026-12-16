// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// IBM VPC delete/detach wait helpers
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/IBM/go-sdk-core/v5/core"
)

const (
	// ibmDeleteWaitTimeout bounds the wait for an IBM VPC resource to be gone after its delete request.
	ibmDeleteWaitTimeout = 10 * time.Minute
	// ibmDetachWaitTimeout bounds the wait for a detach/disassociate to complete.
	ibmDetachWaitTimeout = 5 * time.Minute
	// ibmWaitInterval is the polling interval of the delete/detach waits.
	ibmWaitInterval = 5 * time.Second
	// ibmWaitMaxConsecutiveErrors is the number of probe errors in a row after which a wait gives up.
	ibmWaitMaxConsecutiveErrors = 3
)

// errIbmWaitTimeout is wrapped by the error waitUntil returns when the timeout expires.
var errIbmWaitTimeout = errors.New("wait timed out")

// ibmWaitAbortError makes waitUntil stop at once with the wrapped error (a terminal failure).
type ibmWaitAbortError struct{ err error }

func (e *ibmWaitAbortError) Error() string { return e.err.Error() }
func (e *ibmWaitAbortError) Unwrap() error { return e.err }

// abortWait wraps err so that waitUntil stops polling and returns err instead of retrying.
func abortWait(err error) error { return &ibmWaitAbortError{err: err} }

// waitUntil calls probe every interval until it reports done or the timeout expires.
// A probe error is treated as transient: up to ibmWaitMaxConsecutiveErrors errors in a row are tolerated,
// then the last one is returned. An error wrapped by abortWait is returned at once.
// On timeout it returns an error wrapping errIbmWaitTimeout. It never reports success unless probe did.
func waitUntil(timeout, interval time.Duration, probe func() (done bool, err error)) error {
	deadline := time.Now().Add(timeout)
	consecutiveErrs := 0
	for {
		done, err := probe()
		if err != nil {
			var abortErr *ibmWaitAbortError
			if errors.As(err, &abortErr) {
				return abortErr.err
			}
			consecutiveErrs++
			if consecutiveErrs >= ibmWaitMaxConsecutiveErrors {
				return fmt.Errorf("gave up after %d consecutive errors: %w", consecutiveErrs, err)
			}
		} else {
			consecutiveErrs = 0
			if done {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%w after %v", errIbmWaitTimeout, timeout)
		}
		time.Sleep(interval)
	}
}

// isIbmHTTPNotFound reports whether an IBM SDK response is an HTTP 404.
func isIbmHTTPNotFound(res *core.DetailedResponse) bool {
	return res != nil && res.StatusCode == http.StatusNotFound
}

// isIbmFailedStatus reports whether an IBM VPC lifecycle state/status is the terminal 'failed'.
func isIbmFailedStatus(status string) bool {
	return strings.EqualFold(status, "failed")
}

// waitUntilIbmResourceGone waits until get reports the resource as deleted (HTTP 404).
// get returns the resource's current status (for the error message), the SDK response and the error.
// Only a 404 means gone: other errors are transient (see waitUntil), a resource in the terminal
// 'failed' status stops the wait at once with an error, and a resource that still exists after the
// timeout is an error.
func waitUntilIbmResourceGone(kind, id string, timeout, interval time.Duration,
	get func() (status string, res *core.DetailedResponse, err error)) error {
	lastStatus := ""
	err := waitUntil(timeout, interval, func() (bool, error) {
		status, res, err := get()
		if err != nil {
			if isIbmHTTPNotFound(res) {
				return true, nil
			}
			return false, err
		}
		lastStatus = status
		if isIbmFailedStatus(status) {
			return false, abortWait(fmt.Errorf("%s %s is in the '%s' status", kind, id, status))
		}
		return false, nil
	})
	if err == nil {
		return nil
	}
	if errors.Is(err, errIbmWaitTimeout) {
		return fmt.Errorf("%s %s still exists after the delete request (last status '%s'): %w", kind, id, lastStatus, err)
	}
	return fmt.Errorf("failed to check the deletion of %s %s: %w", kind, id, err)
}

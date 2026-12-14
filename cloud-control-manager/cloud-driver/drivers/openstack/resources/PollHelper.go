package resources

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gophercloud/gophercloud/v2"
)

// pollMaxConsecutiveErrors is the number of transient probe errors in a row
// tolerated by pollUntil before it gives up.
const pollMaxConsecutiveErrors = 5

// pollStopError marks a probe error as permanent: pollUntil returns it at once
// without retrying (e.g. a terminal ERROR status).
type pollStopError struct {
	err error
}

func (e *pollStopError) Error() string { return e.err.Error() }
func (e *pollStopError) Unwrap() error { return e.err }

// stopPolling wraps err so that pollUntil stops and returns it immediately.
func stopPolling(err error) error {
	return &pollStopError{err: err}
}

// isNotFoundErr reports whether err is an HTTP 404 response from an OpenStack API.
func isNotFoundErr(err error) bool {
	return err != nil && gophercloud.ResponseCodeIs(err, http.StatusNotFound)
}

// pollUntil calls probe every interval until it reports done, returns a
// permanent error (see stopPolling), fails maxErrs times in a row, or the
// timeout expires. It never returns nil unless probe reported done.
func pollUntil(timeout, interval time.Duration, maxErrs int, probe func() (done bool, err error)) error {
	if maxErrs < 1 {
		maxErrs = 1
	}
	deadline := time.Now().Add(timeout)
	errCnt := 0
	for {
		done, err := probe()
		if err != nil {
			var stop *pollStopError
			if errors.As(err, &stop) {
				return stop.err
			}
			errCnt++
			if errCnt >= maxErrs {
				return fmt.Errorf("giving up after %d consecutive errors: %w", errCnt, err)
			}
		} else {
			errCnt = 0
			if done {
				return nil
			}
		}
		if !time.Now().Add(interval).Before(deadline) {
			if err != nil {
				return fmt.Errorf("timed out after %s: %w", timeout, err)
			}
			return fmt.Errorf("timed out after %s", timeout)
		}
		time.Sleep(interval)
	}
}

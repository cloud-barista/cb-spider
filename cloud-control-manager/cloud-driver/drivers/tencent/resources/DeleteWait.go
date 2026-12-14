// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// Polling helpers for asynchronous Tencent operations (deletes, detaches).

package resources

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tencentError "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
)

// maxConsecutiveWaitErrors is how many probe errors in a row waitUntil tolerates.
const maxConsecutiveWaitErrors = 3

// Timeouts and intervals of the delete waits (variables so that tests can shorten them).
var (
	deleteWaitTimeout  = 5 * time.Minute
	deleteWaitInterval = 5 * time.Second
	detachWaitTimeout  = 3 * time.Minute
	detachWaitInterval = 3 * time.Second
)

// terminalWaitError marks a probe error that ends the wait at once (e.g. a failed task).
type terminalWaitError struct{ err error }

func (e terminalWaitError) Error() string { return e.err.Error() }
func (e terminalWaitError) Unwrap() error { return e.err }

// stopWaiting wraps err so that waitUntil returns it at once instead of retrying.
func stopWaiting(err error) error { return terminalWaitError{err: err} }

// waitUntil calls probe every interval until it reports done, until it returns a terminal error
// (see stopWaiting), until it fails maxConsecutiveWaitErrors times in a row, or until the timeout.
// It returns nil only when probe reported done.
func waitUntil(what string, timeout, interval time.Duration, probe func() (bool, error)) error {
	deadline := time.Now().Add(timeout)
	errCount := 0
	for {
		done, err := probe()
		if err != nil {
			var terminal terminalWaitError
			if errors.As(err, &terminal) {
				return fmt.Errorf("failed while waiting for %s: %w", what, terminal.err)
			}
			errCount++
			if errCount >= maxConsecutiveWaitErrors {
				return fmt.Errorf("failed to check %s %d times in a row: %w", what, errCount, err)
			}
			cblogger.Warnf("failed to check %s, retrying: %v", what, err)
		} else {
			errCount = 0
			if done {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s did not happen within %v", what, timeout)
		}
		time.Sleep(interval)
	}
}

// isTencentNotFoundError reports whether err is a Tencent API error saying that the resource does
// not exist (e.g. ResourceNotFound, InvalidImageId.NotFound, InvalidParameter.LBIdNotFound).
func isTencentNotFoundError(err error) bool {
	var sdkErr *tencentError.TencentCloudSDKError
	if !errors.As(err, &sdkErr) {
		return false
	}
	return strings.Contains(sdkErr.GetCode(), "NotFound") || strings.Contains(sdkErr.GetMessage(), "NotFound")
}

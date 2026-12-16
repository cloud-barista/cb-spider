// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// NHN Cloud delete/detach wait helpers
//
// by CB-Spider Team, 2026.12.

package resources

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	nhnstack "github.com/cloud-barista/nhncloud-sdk-go/openstack"
)

const (
	// nhnDeleteWaitTimeout bounds the wait for an NHN Cloud resource to be gone after its delete request.
	nhnDeleteWaitTimeout = 10 * time.Minute
	// nhnWaitInterval is the polling interval of the delete/detach waits.
	nhnWaitInterval = 3 * time.Second
	// nhnWaitMaxConsecutiveErrors is the number of lookup errors in a row after which a wait gives up.
	nhnWaitMaxConsecutiveErrors = 3
)

// errNhnWaitTimeout is wrapped by the error nhnWaitUntil returns when the timeout expires.
var errNhnWaitTimeout = errors.New("wait timed out")

// nhnWaitState is what a probe of nhnWaitUntil reports about the resource it waits for.
type nhnWaitState struct {
	done   bool   // the awaited state is reached (e.g. the resource is gone)
	failed bool   // the resource is in a state it will not leave by itself (e.g. 'error')
	status string // the current status, for the log and the error message
}

// nhnWaitUntil polls probe every interval until it reports done, reports failed (returned as an
// error at once), or the timeout expires (an error). Probe errors are transient: up to
// nhnWaitMaxConsecutiveErrors in a row are tolerated, then the last one is returned.
func nhnWaitUntil(what string, timeout, interval time.Duration, probe func() (nhnWaitState, error)) error {
	deadline := time.Now().Add(timeout)
	consecutiveErrs := 0
	lastStatus := ""
	for {
		state, err := probe()
		if err != nil {
			consecutiveErrs++
			if consecutiveErrs >= nhnWaitMaxConsecutiveErrors {
				return fmt.Errorf("failed to check %s after %d errors in a row: %w", what, consecutiveErrs, err)
			}
			cblogger.Warnf("failed to check %s (%d/%d): %v", what, consecutiveErrs, nhnWaitMaxConsecutiveErrors, err)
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
			return fmt.Errorf("%s: still not done after %v (last status '%s'): %w", what, timeout, lastStatus, errNhnWaitTimeout)
		}
		time.Sleep(interval)
	}
}

// nhnIsNotFound reports whether err is an HTTP 404 response from an NHN Cloud (OpenStack) API.
// The SDK returns the root package's ErrDefault404 (which nhnstack.ResponseCodeIs does not
// recognize, as it checks another type), so the status code is read through GetStatusCode().
func nhnIsNotFound(err error) bool {
	if err == nil {
		return false
	}
	var coder interface{ GetStatusCode() int }
	if errors.As(err, &coder) && coder.GetStatusCode() == http.StatusNotFound {
		return true
	}
	return nhnstack.ResponseCodeIs(err, http.StatusNotFound)
}

// nhnVolumeDeleteState maps a volume status seen while waiting for its delete.
func nhnVolumeDeleteState(status string) nhnWaitState {
	switch strings.ToLower(status) {
	case "deleted":
		return nhnWaitState{done: true, status: status}
	case "error", "error_deleting":
		return nhnWaitState{failed: true, status: status}
	}
	return nhnWaitState{status: status}
}

// nhnLBDeleteState maps a load balancer provisioning status seen while waiting for its delete.
func nhnLBDeleteState(provisioningStatus string) nhnWaitState {
	switch strings.ToUpper(provisioningStatus) {
	case "DELETED":
		return nhnWaitState{done: true, status: provisioningStatus}
	case "ERROR":
		return nhnWaitState{failed: true, status: provisioningStatus}
	}
	return nhnWaitState{status: provisioningStatus}
}

// nhnGatewayDeleteState maps an internet gateway state seen while waiting for its delete.
func nhnGatewayDeleteState(state string) nhnWaitState {
	if strings.EqualFold(state, "error") {
		return nhnWaitState{failed: true, status: state}
	}
	return nhnWaitState{status: state}
}

// nhnRDSDeleteState maps the RDS instance list seen while waiting for the delete of instanceId:
// done when it is no longer listed (or listed as DELETED), failed on FAIL_TO_DELETE.
func nhnRDSDeleteState(instances []nhnRDSDBInstance, instanceId string) nhnWaitState {
	for _, inst := range instances {
		if inst.DBInstanceId != instanceId {
			continue
		}
		switch strings.ToUpper(inst.DBInstanceStatus) {
		case "DELETED":
			return nhnWaitState{done: true, status: inst.DBInstanceStatus}
		case "FAIL_TO_DELETE":
			return nhnWaitState{failed: true, status: inst.DBInstanceStatus}
		}
		return nhnWaitState{status: inst.DBInstanceStatus}
	}
	return nhnWaitState{done: true, status: "not listed"}
}

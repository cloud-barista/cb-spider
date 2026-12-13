package resources

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestWaitUntilInstancesGone(t *testing.T) {
	ids := []string{"ins-1", "ins-2"}
	cases := []struct {
		name    string
		counts  []int // count per call; the last value repeats
		errs    []error
		timeout time.Duration
		wantErr string
	}{
		{"already gone", []int{0}, nil, time.Minute, ""},
		{"terminating then gone", []int{2, 1, 0}, nil, time.Minute, ""},
		{"lookup error then gone", []int{0, 0}, []error{errors.New("throttled"), nil}, time.Minute, ""},
		{"still there at the timeout", []int{1}, nil, 0, "still exist"},
		{"lookup keeps failing", []int{0}, []error{errors.New("throttled")}, 0, "throttled"},
	}
	for _, c := range cases {
		calls := 0
		err := waitUntilInstancesGone(ids, c.timeout, time.Millisecond, func([]string) (int, error) {
			i := calls
			calls++
			var callErr error
			if len(c.errs) > 0 {
				callErr = c.errs[min(i, len(c.errs)-1)]
			}
			return c.counts[min(i, len(c.counts)-1)], callErr
		})
		if c.wantErr == "" && err != nil {
			t.Errorf("%s: error = %v, want nil", c.name, err)
		}
		if c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
			t.Errorf("%s: error = %v, want one containing %q", c.name, err, c.wantErr)
		}
	}
}

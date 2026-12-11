package resources

import (
	"errors"
	"testing"
)

func TestRetryWhileIncorrectInstanceStatus(t *testing.T) {
	busy := errors.New("SDK.ServerError ErrorCode: IncorrectInstanceStatus")
	other := errors.New("SDK.ServerError ErrorCode: InvalidInstanceId.NotFound")

	tests := []struct {
		name      string
		results   []error
		wantErr   error
		wantCalls int
	}{
		{"success first", []error{nil}, nil, 1},
		{"success after busy", []error{busy, busy, nil}, nil, 3},
		{"other error stops", []error{busy, other}, other, 2},
		{"busy until max returns last error", []error{busy, busy, busy, busy}, busy, 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := retryWhileIncorrectInstanceStatus(3, 0, func() error {
				r := tc.results[calls]
				calls++
				return r
			})
			if err != tc.wantErr {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if calls != tc.wantCalls {
				t.Fatalf("calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}

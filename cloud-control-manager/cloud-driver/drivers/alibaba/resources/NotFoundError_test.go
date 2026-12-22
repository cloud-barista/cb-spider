package resources

import (
	"errors"
	"fmt"
	"testing"

	"github.com/alibabacloud-go/tea/tea"
)

// TestIsAlibabaNotFoundError checks the not-found detection for both SDK error types.
func TestIsAlibabaNotFoundError(t *testing.T) {
	teaNotFound := tea.NewSDKError(map[string]interface{}{"code": "ErrorClusterNotFound", "statusCode": 404, "message": "cluster not found"})
	teaOther := tea.NewSDKError(map[string]interface{}{"code": "Throttling", "statusCode": 400, "message": "too many requests"})
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{teaNotFound, true},
		{fmt.Errorf("failed to get the VPC: %w", teaNotFound), true},
		{teaOther, false},
		{errors.New("server error, ErrorCode: InvalidSecurityGroupId.NotFound"), true},
		{errors.New("server error, ErrorCode: InternalError"), false},
	}
	for i, c := range cases {
		if got := isAlibabaNotFoundError(c.err); got != c.want {
			t.Errorf("case %d (%v): got %v, want %v", i, c.err, got, c.want)
		}
	}
}

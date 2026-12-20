package resources

import (
	"testing"
	"time"

	"github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	tencentvpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

func TestIsEipCreatedByRequest(t *testing.T) {
	requestedAt := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	skew := 2 * time.Minute
	eip := func(status, created string) *tencentvpc.Address {
		return &tencentvpc.Address{AddressStatus: common.StringPtr(status), CreatedTime: common.StringPtr(created)}
	}
	cases := []struct {
		name string
		eip  *tencentvpc.Address
		want bool
	}{
		{"creating, after request", eip("CREATING", "2026-12-20T10:00:05Z"), true},
		{"unbind, within clock skew", eip("UNBIND", "2026-12-20T09:59:00Z"), true},
		{"unbind, long before request", eip("UNBIND", "2026-12-20T09:50:00Z"), false},
		{"bound to a VM", eip("BIND", "2026-12-20T10:00:05Z"), false},
		{"bound to an ENI", eip("BIND_ENI", "2026-12-20T10:00:05Z"), false},
		{"binding", eip("BINDING", "2026-12-20T10:00:05Z"), false},
		{"no creation time", &tencentvpc.Address{AddressStatus: common.StringPtr("UNBIND")}, false},
		{"bad creation time", eip("UNBIND", "yesterday"), false},
	}
	for _, tc := range cases {
		if got := isEipCreatedByRequest(tc.eip, requestedAt, skew); got != tc.want {
			t.Errorf("%s: isEipCreatedByRequest = %v, want %v", tc.name, got, tc.want)
		}
	}
}

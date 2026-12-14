package resources

import (
	"errors"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	cbs "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cbs/v20170312"
	tencentError "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/errors"
	tencentvpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func TestWaitUntil(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	errTransient := errors.New("transient")
	errFailed := errors.New("task failed")

	type step struct {
		done bool
		err  error
	}
	cases := []struct {
		name      string
		steps     []step // the last step repeats
		timeout   time.Duration
		wantErr   error // nil = success; errAny = any error
		wantCalls int
	}{
		{"done at once", []step{{true, nil}}, time.Minute, nil, 1},
		{"done after polling", []step{{false, nil}, {false, nil}, {true, nil}}, time.Minute, nil, 3},
		{"tolerates a few transient errors", []step{{false, errTransient}, {false, errTransient}, {true, nil}}, time.Minute, nil, 3},
		{"error count resets after a good probe", []step{{false, errTransient}, {false, errTransient}, {false, nil}, {false, errTransient}, {false, errTransient}, {true, nil}}, time.Minute, nil, 6},
		{"fails on repeated errors", []step{{false, errTransient}}, time.Minute, errTransient, maxConsecutiveWaitErrors},
		{"fails fast on a terminal error", []step{{false, nil}, {false, stopWaiting(errFailed)}}, time.Minute, errFailed, 2},
		{"fails on timeout", []step{{false, nil}}, 0, errAny, 1},
	}
	for _, c := range cases {
		calls := 0
		err := waitUntil("test", c.timeout, time.Millisecond, func() (bool, error) {
			s := c.steps[len(c.steps)-1]
			if calls < len(c.steps) {
				s = c.steps[calls]
			}
			calls++
			return s.done, s.err
		})
		switch {
		case c.wantErr == nil && err != nil:
			t.Errorf("%s: error = %v, want nil", c.name, err)
		case c.wantErr != nil && err == nil:
			t.Errorf("%s: error = nil, want an error", c.name)
		case c.wantErr != nil && c.wantErr != errAny && !errors.Is(err, c.wantErr):
			t.Errorf("%s: error = %v, want %v", c.name, err, c.wantErr)
		}
		if calls != c.wantCalls {
			t.Errorf("%s: probes = %d, want %d", c.name, calls, c.wantCalls)
		}
	}
}

var errAny = errors.New("any error")

func TestIsTencentNotFoundError(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{tencentError.NewTencentCloudSDKError("ResourceNotFound", "the resource does not exist", ""), true},
		{tencentError.NewTencentCloudSDKError("InvalidImageId.NotFound", "image not found", ""), true},
		{tencentError.NewTencentCloudSDKError("InvalidParameter", "LBIdNotFound", ""), true},
		{tencentError.NewTencentCloudSDKError("RequestLimitExceeded", "too many requests", ""), false},
		{errors.New("dial tcp: NotFound"), false},
		{nil, false},
	}
	for _, c := range cases {
		if got := isTencentNotFoundError(c.err); got != c.want {
			t.Errorf("isTencentNotFoundError(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

func TestConvertTenStatusToDiskStatus(t *testing.T) {
	str := func(s string) *string { return &s }
	boolp := func(b bool) *bool { return &b }
	cases := []struct {
		state    *string
		attached *bool
		want     irs.DiskStatus
	}{
		{str("UNATTACHED"), boolp(false), irs.DiskAvailable},
		{str("ATTACHED"), boolp(true), irs.DiskAttached},
		{str("TORECYCLE"), boolp(false), irs.DiskDeleting},
		{str("DETACHING"), boolp(true), irs.DiskAttached},
		{str("EXPANDING"), boolp(false), irs.DiskAvailable},
		{nil, nil, irs.DiskAvailable},
	}
	for _, c := range cases {
		got := convertTenStatusToDiskStatus(&cbs.Disk{DiskState: c.state, Attached: c.attached})
		if got != c.want {
			t.Errorf("state %v: status = %s, want %s", c.state, got, c.want)
		}
	}
}

func TestIsNICDetached(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		name string
		nic  *tencentvpc.NetworkInterface
		want bool
	}{
		{"available without attachment", &tencentvpc.NetworkInterface{State: str("AVAILABLE")}, true},
		{"available with empty attachment", &tencentvpc.NetworkInterface{State: str("AVAILABLE"), Attachment: &tencentvpc.NetworkInterfaceAttachment{}}, true},
		{"available but still bound", &tencentvpc.NetworkInterface{State: str("AVAILABLE"), Attachment: &tencentvpc.NetworkInterfaceAttachment{InstanceId: str("ins-1")}}, false},
		{"detaching", &tencentvpc.NetworkInterface{State: str("DETACHING")}, false},
		{"no state", &tencentvpc.NetworkInterface{}, false},
	}
	for _, c := range cases {
		if got := isNICDetached(c.nic); got != c.want {
			t.Errorf("%s: isNICDetached = %v, want %v", c.name, got, c.want)
		}
	}
}

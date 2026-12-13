package resources

import (
	"errors"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
	vpc "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/vpc/v20170312"
)

var errUsedIp = errors.New("[TencentCloudSDKError] Code=ResourceInUse, Message=The specified resource `UsedIp` is already in use.")

func TestRetryWhileVpcIpsReleasing(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New() // InitLog needs $CBSPIDER_ROOT
	}
	releasing := func(error) (bool, error) { return true, nil }
	notReleasing := func(error) (bool, error) { return false, nil }
	checkFails := func(error) (bool, error) { return false, errors.New("describe failed") }

	cases := []struct {
		name      string
		failures  int // attempts that fail before one succeeds; -1 = always fail
		releasing func(error) (bool, error)
		deadline  time.Duration
		wantErr   bool
		wantCalls int
	}{
		{"succeeds at once", 0, releasing, time.Minute, false, 1},
		{"retries while IPs are being released", 2, releasing, time.Minute, false, 3},
		{"stops when something still holds an IP", -1, notReleasing, time.Minute, true, 1},
		{"stops when the check fails", -1, checkFails, time.Minute, true, 1},
		{"stops at the deadline", -1, releasing, 0, true, 1},
	}
	for _, c := range cases {
		calls := 0
		err := retryWhileVpcIpsReleasing(time.Now().Add(c.deadline), time.Millisecond, func() error {
			calls++
			if c.failures < 0 || calls <= c.failures {
				return errUsedIp
			}
			return nil
		}, c.releasing)
		if (err != nil) != c.wantErr {
			t.Errorf("%s: error = %v, want error %v", c.name, err, c.wantErr)
		}
		if err != nil && !errors.Is(err, errUsedIp) {
			t.Errorf("%s: error = %v, want the last attempt error", c.name, err)
		}
		if calls != c.wantCalls {
			t.Errorf("%s: attempts = %d, want %d", c.name, calls, c.wantCalls)
		}
	}
}

func TestIsTencentUsedIpInUse(t *testing.T) {
	if !isTencentUsedIpInUse(errUsedIp) {
		t.Error("isTencentUsedIpInUse(UsedIp) = false")
	}
	if isTencentUsedIpInUse(errors.New("Code=ResourceInUse, Message=The specified resource `Subnet` is in use")) {
		t.Error("isTencentUsedIpInUse(other ResourceInUse) = true")
	}
	if isTencentUsedIpInUse(nil) {
		t.Error("isTencentUsedIpInUse(nil) = true")
	}
}

func TestActiveIpHolders(t *testing.T) {
	str := func(s string) *string { return &s }
	states := []*vpc.IpAddressStates{
		{IpAddress: str("192.168.1.10"), ResourceId: str("ins-abc"), ResourceType: str("CVM")},
		{IpAddress: str("192.168.1.11"), ResourceId: str("eni-abc"), ResourceType: str("ENI")},
		nil,
	}
	if got := activeIpHolders(states); len(got) != 0 {
		t.Errorf("activeIpHolders(CVM and ENI only) = %v, want none", got)
	}
	states = append(states, &vpc.IpAddressStates{IpAddress: str("192.168.1.12"), ResourceId: str("lb-xyz"), ResourceType: str("CLB")})
	got := activeIpHolders(states)
	if len(got) != 1 || got[0] != "lb-xyz(CLB)" {
		t.Errorf("activeIpHolders(with a CLB) = %v, want [lb-xyz(CLB)]", got)
	}
}

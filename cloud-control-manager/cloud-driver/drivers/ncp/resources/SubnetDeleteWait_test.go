package resources

import (
	"errors"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

func TestWaitUntilSubnetsGone(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	interval := time.Millisecond

	t.Run("waits while a deleted subnet is still listed, even as RUN", func(t *testing.T) {
		calls := 0
		err := waitUntilSubnetsGone([]string{"s1", "s2"}, time.Second, interval, func() (map[string]string, error) {
			calls++
			switch calls {
			case 1:
				return map[string]string{"s1": "RUN", "s2": "TERMTING", "other": "RUN"}, nil
			case 2:
				return map[string]string{"s1": "TERMTING", "other": "RUN"}, nil
			default:
				return map[string]string{"other": "RUN"}, nil
			}
		})
		if err != nil || calls != 3 {
			t.Errorf("err=%v calls=%d", err, calls)
		}
	})

	t.Run("tolerates a transient list error", func(t *testing.T) {
		calls := 0
		err := waitUntilSubnetsGone([]string{"s1"}, time.Second, interval, func() (map[string]string, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("temporary")
			}
			return map[string]string{}, nil
		})
		if err != nil || calls != 2 {
			t.Errorf("err=%v calls=%d", err, calls)
		}
	})

	t.Run("fails after repeated list errors", func(t *testing.T) {
		err := waitUntilSubnetsGone([]string{"s1"}, time.Second, interval, func() (map[string]string, error) {
			return nil, errors.New("down")
		})
		if err == nil {
			t.Error("expected an error")
		}
	})

	t.Run("times out while a subnet stays", func(t *testing.T) {
		err := waitUntilSubnetsGone([]string{"s1"}, 5*time.Millisecond, interval, func() (map[string]string, error) {
			return map[string]string{"s1": "TERMTING"}, nil
		})
		if err == nil {
			t.Error("expected a timeout error")
		}
	})

	t.Run("no subnet", func(t *testing.T) {
		if err := waitUntilSubnetsGone(nil, time.Second, interval, func() (map[string]string, error) {
			t.Fatal("list must not be called")
			return nil, nil
		}); err != nil {
			t.Error(err)
		}
	})
}

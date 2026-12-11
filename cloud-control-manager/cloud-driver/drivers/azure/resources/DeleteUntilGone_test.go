package resources

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sirupsen/logrus"
)

func TestDeleteUntilGoneReturnsWhenDeleted(t *testing.T) {
	deletes := 0
	err := deleteUntilGone("nic (n1)", time.Now().Add(time.Minute),
		func() (bool, error) { return deletes == 0, nil },
		func() error { deletes++; return nil })
	if err != nil {
		t.Fatalf("deleteUntilGone() error = %v", err)
	}
	if deletes != 1 {
		t.Errorf("delete calls = %d, want 1 (no wait before the first delete)", deletes)
	}
}

func TestDeleteUntilGoneStopsAtDeadline(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New() // deleteUntilGone logs a warning; InitLog needs $CBSPIDER_ROOT
	}
	deleteErr := errors.New("InUseNicCannotBeDeleted")
	start := time.Now()
	// The resource never goes away and the deadline has already passed: one attempt, then an error.
	err := deleteUntilGone("nic (n1)", time.Now(),
		func() (bool, error) { return true, nil },
		func() error { return deleteErr })
	if err == nil {
		t.Fatal("deleteUntilGone() = nil for a resource that is never deleted")
	}
	if !errors.Is(err, deleteErr) || !strings.Contains(err.Error(), "nic (n1)") {
		t.Errorf("error = %v, want the resource name and the last delete error", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("deleteUntilGone() took %v after the deadline", time.Since(start))
	}
}

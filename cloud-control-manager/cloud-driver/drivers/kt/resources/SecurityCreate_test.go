package resources

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// removeCreatedSGFile removes the file written by a failed CreateSecurity and keeps the original error.
func TestRemoveCreatedSGFile(t *testing.T) {
	cause := errors.New("get failed")
	sgFile := filepath.Join(t.TempDir(), "c2cx.json")
	if err := os.WriteFile(sgFile, []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := removeCreatedSGFile(sgFile, cause); !errors.Is(err, cause) || strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("got %v, want the original error only", err)
	}
	if _, err := os.Stat(sgFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the S/G file still exists: %v", err)
	}
	// A file that is already gone is not a rollback failure.
	if err := removeCreatedSGFile(sgFile, cause); strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("got %v for a missing file", err)
	}
	// A path that cannot be removed (a non-empty directory) is reported with the original error.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := removeCreatedSGFile(dir, cause); !errors.Is(err, cause) || !strings.Contains(err.Error(), "rollback failed") {
		t.Fatalf("got %v, want the original error with the rollback failure", err)
	}
}

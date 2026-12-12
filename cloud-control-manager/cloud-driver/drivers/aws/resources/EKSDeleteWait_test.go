package resources

import (
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/eks"
)

func TestWaitUntilEKSResourceGone(t *testing.T) {
	notFound := awserr.New(eks.ErrCodeResourceNotFoundException, "No cluster found", nil)
	tests := []struct {
		name    string
		results []struct {
			status string
			err    error
		}
		wantErr bool
	}{
		{"gone right away", []struct {
			status string
			err    error
		}{{"", notFound}}, false},
		{"deleting then gone", []struct {
			status string
			err    error
		}{{"DELETING", nil}, {"DELETING", nil}, {"", notFound}}, false},
		{"node group delete failed", []struct {
			status string
			err    error
		}{{"DELETING", nil}, {eks.NodegroupStatusDeleteFailed, nil}}, true},
		{"cluster failed", []struct {
			status string
			err    error
		}{{eks.ClusterStatusFailed, nil}}, true},
		{"other lookup error", []struct {
			status string
			err    error
		}{{"", errors.New("throttled")}}, true},
		{"still deleting at timeout", []struct {
			status string
			err    error
		}{{"DELETING", nil}}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			err := waitUntilEKSResourceGone("test", 30*time.Millisecond, 5*time.Millisecond, func() (string, error) {
				r := tt.results[len(tt.results)-1]
				if calls < len(tt.results) {
					r = tt.results[calls]
				}
				calls++
				return r.status, r.err
			})
			if (err != nil) != tt.wantErr {
				t.Fatalf("waitUntilEKSResourceGone() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestIsEKSErrorCodes(t *testing.T) {
	if !isEKSNotFound(awserr.New(eks.ErrCodeResourceNotFoundException, "x", nil)) {
		t.Fatal("isEKSNotFound(ResourceNotFoundException) = false")
	}
	if isEKSNotFound(awserr.New(eks.ErrCodeResourceInUseException, "x", nil)) || isEKSNotFound(errors.New("x")) {
		t.Fatal("isEKSNotFound() = true for another error")
	}
	if !isEKSResourceInUse(awserr.New(eks.ErrCodeResourceInUseException, "x", nil)) {
		t.Fatal("isEKSResourceInUse(ResourceInUseException) = false")
	}
}

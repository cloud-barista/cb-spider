package resources

import (
	"errors"
	"testing"

	"github.com/gophercloud/gophercloud/v2"
)

func TestSourceVMState(t *testing.T) {
	notFound := gophercloud.ErrUnexpectedResponseCode{Actual: 404}
	tests := []struct {
		name   string
		err    error
		status string
		gone   bool
		wait   bool
	}{
		{"404 means gone", notFound, "", true, false},
		{"other error keeps the volume", errors.New("timeout"), "", false, false},
		{"DELETED is still being removed", nil, "DELETED", false, true},
		{"SOFT_DELETED can be restored", nil, "SOFT_DELETED", false, false},
		{"ACTIVE keeps the volume", nil, "ACTIVE", false, false},
	}
	for _, tc := range tests {
		gone, wait := sourceVMState(tc.err, tc.status)
		if gone != tc.gone || wait != tc.wait {
			t.Errorf("%s: got (gone=%v, wait=%v), want (%v, %v)", tc.name, gone, wait, tc.gone, tc.wait)
		}
	}
}

func TestLeftoverVolumeState(t *testing.T) {
	tests := []struct {
		name     string
		vol      leftoverVolume
		deleteIt bool
		wait     bool
	}{
		{"unnamed available", leftoverVolume{Status: "available"}, true, false},
		{"named volume is never deleted", leftoverVolume{Name: "data", Status: "available"}, false, false},
		{"in-use is waited for", leftoverVolume{Status: "in-use", Attachments: 1}, false, true},
		{"detaching is waited for", leftoverVolume{Status: "detaching", Attachments: 1}, false, true},
		{"error keeps the volume", leftoverVolume{Status: "error"}, false, false},
	}
	for _, tc := range tests {
		deleteIt, wait := leftoverVolumeState(tc.vol)
		if deleteIt != tc.deleteIt || wait != tc.wait {
			t.Errorf("%s: got (delete=%v, wait=%v), want (%v, %v)", tc.name, deleteIt, wait, tc.deleteIt, tc.wait)
		}
	}
}

package resources

import (
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func TestConvertNhnRDSStatusUsesProgressStatus(t *testing.T) {
	cases := []struct {
		status, progress string
		want             irs.RDBMSStatus
	}{
		{"BEFORE_CREATE", "CREATING", irs.RDBMSCreating},
		{"BEFORE_CREATE", "", irs.RDBMSCreating},
		{"AVAILABLE", "NONE", irs.RDBMSAvailable},
		{"AVAILABLE", "BACKING_UP", irs.RDBMSAvailable},
		{"AVAILABLE", "DELETING", irs.RDBMSDeleting},
		{"SHUTDOWN", "NONE", irs.RDBMSStopped},
		{"FAIL_TO_CREATE", "NONE", irs.RDBMSError},
	}
	for _, c := range cases {
		if got := convertNhnRDSStatusToRDBMSStatus(c.status, c.progress); got != c.want {
			t.Errorf("convertNhnRDSStatusToRDBMSStatus(%q, %q) = %q, want %q", c.status, c.progress, got, c.want)
		}
	}
}

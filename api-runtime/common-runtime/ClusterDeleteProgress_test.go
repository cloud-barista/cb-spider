package commonruntime

import (
	"testing"
	"time"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func TestCheckClusterDeleteProgress(t *testing.T) {
	tests := []struct {
		name    string
		status  cres.ClusterStatus
		elapsed time.Duration
		wantErr bool
	}{
		{"deleting within grace period", cres.ClusterDeleting, 10 * time.Second, false},
		{"deleting after grace period", cres.ClusterDeleting, 5 * time.Minute, false},
		{"active within grace period", cres.ClusterActive, 30 * time.Second, false},
		{"active after grace period", cres.ClusterActive, clusterDeleteGracePeriod, true},
		{"inactive (delete failed) after grace period", cres.ClusterInactive, 2 * time.Minute, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkClusterDeleteProgress(tt.status, tt.elapsed)
			if (err != nil) != tt.wantErr {
				t.Fatalf("checkClusterDeleteProgress(%s, %v) error = %v, wantErr %v", tt.status, tt.elapsed, err, tt.wantErr)
			}
			if err != nil && checkNotFoundError(err) {
				t.Fatalf("error %q must not be taken as not found", err)
			}
		})
	}
}

package resources

import "testing"

func TestNormalizeVMRootDiskSizeRequest(t *testing.T) {
	tests := []struct {
		name, gib, legacy, want string
		wantErr                 bool
	}{
		{"both empty", "", "", "", false},
		{"only GiB", "50", "", "50", false},
		{"only legacy", "", "50", "50", false},
		{"both equal", "50", "50", "50", false},
		{"both equal as numbers", "050", "50", "050", false},
		{"default in GiB", "default", "", "default", false},
		{"default in legacy", "", "DEFAULT", "DEFAULT", false},
		{"default in both, any case", "Default", "default", "Default", false},
		{"trimmed", " 60 ", "", "60", false},
		{"differ", "50", "60", "", true},
		{"number and default differ", "50", "default", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := VMReqInfo{RootDiskSizeGiB: tt.gib, RootDiskSize: tt.legacy}
			err := NormalizeVMRootDiskSizeRequest(&info)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got nil (GiB %q, legacy %q)", info.RootDiskSizeGiB, info.RootDiskSize)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if info.RootDiskSizeGiB != tt.want || info.RootDiskSize != tt.want {
				t.Errorf("got GiB %q, legacy %q; want both %q", info.RootDiskSizeGiB, info.RootDiskSize, tt.want)
			}
		})
	}
	if err := NormalizeVMRootDiskSizeRequest(nil); err != nil {
		t.Errorf("nil request: unexpected error %v", err)
	}
}

func TestFillVMRootDiskSize(t *testing.T) {
	tests := []struct {
		name, gib, legacy, wantGiB, wantGB string
	}{
		{"driver sets GiB", "30", "", "30", "32"},
		{"driver sets only legacy", "", "50", "50", "54"},
		{"GiB wins over legacy", "100", "8", "100", "107"},
		{"not reported", "", "", "", ""},
		{"zero kept", "0", "", "0", "0"},
		{"not a number copied", "default", "", "default", "default"},
		{"negative copied", "-1", "", "-1", "-1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := VMInfo{RootDiskSizeGiB: tt.gib, RootDiskSize: tt.legacy}
			FillVMRootDiskSize(&info)
			if info.RootDiskSizeGiB != tt.wantGiB || info.RootDiskSize != tt.wantGiB || info.RootDiskSizeGB != tt.wantGB {
				t.Errorf("got GiB %q, legacy %q, GB %q; want GiB/legacy %q, GB %q", info.RootDiskSizeGiB, info.RootDiskSize, info.RootDiskSizeGB, tt.wantGiB, tt.wantGB)
			}
		})
	}
	FillVMRootDiskSize(nil)
}

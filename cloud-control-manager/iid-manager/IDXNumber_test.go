package iidmanager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// idMaxLengthColumns maps each column of "# idmaxlength:" in cloudos_meta.yaml to its rsType.
var idMaxLengthColumns = []struct {
	column string
	rsType string
}{
	{"VPC", "vpc"},
	{"Subnet", "subnet"},
	{"SecurityGroup", "sg"},
	{"KeyPair", "keypair"},
	{"VM", "vm"},
	{"NIC", "nic"},
	{"PublicIP", "publicip"},
	{"Disk", "disk"},
	{"NLB", "nlb"},
	{"MyImage", "myimage"},
	{"Cluster", "cluster"},
	{"NodeGroup", "nodegroup"},
	{"FileSystem", "filesystem"},
	{"RDBMS", "rdbms"},
}

func TestGetIDXNumberMatchesColumns(t *testing.T) {
	for i, c := range idMaxLengthColumns {
		if got := getIDXNumber(c.rsType); got != i {
			t.Errorf("getIDXNumber(%q) = %d, want %d (%s column)", c.rsType, got, i, c.column)
		}
	}
	for _, rsType := range []string{"dns", "windowsvm", ""} {
		if got := getIDXNumber(rsType); got != -1 {
			t.Errorf("getIDXNumber(%q) = %d, want -1", rsType, got)
		}
	}
}

func TestCloudOSMetaIdMaxLengthColumns(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "cloud-driver-libs", "cloudos_meta.yaml"))
	if err != nil {
		t.Fatalf("read cloudos_meta.yaml: %v", err)
	}

	names := make([]string, len(idMaxLengthColumns))
	for i, c := range idMaxLengthColumns {
		names[i] = c.column
	}
	wantHeader := strings.Join(names, " / ")

	headers, rows := 0, 0
	for n, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "# idmaxlength:"):
			headers++
			if got := strings.TrimSpace(strings.TrimPrefix(trimmed, "# idmaxlength:")); got != wantHeader {
				t.Errorf("line %d: header = %q, want %q", n+1, got, wantHeader)
			}
		case strings.HasPrefix(trimmed, "idmaxlength:"):
			rows++
			values := strings.Split(strings.TrimPrefix(trimmed, "idmaxlength:"), "/")
			if len(values) != len(idMaxLengthColumns) {
				t.Errorf("line %d: %d values, want %d", n+1, len(values), len(idMaxLengthColumns))
			}
		}
	}
	if rows == 0 || headers != rows {
		t.Errorf("found %d idmaxlength rows and %d headers, want the same non-zero count", rows, headers)
	}
}

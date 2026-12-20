package resources

import (
	"errors"
	"strings"
	"testing"
)

func TestWrapRDSDependencyError(t *testing.T) {
	if wrapRDSDependencyError("VPC", "vpc-1", nil) != nil {
		t.Fatal("nil error must stay nil")
	}

	other := errors.New("SDK.ServerError\nErrorCode: DependencyViolation.Instance")
	if got := wrapRDSDependencyError("VPC", "vpc-1", other); got != other {
		t.Fatalf("other error changed: %v", got)
	}

	rds := errors.New("SDK.ServerError\nErrorCode: DependencyViolation.Rds\nRecommend: ...")
	got := wrapRDSDependencyError("Subnet(VSwitch)", "vsw-1", rds)
	if !errors.Is(got, rds) {
		t.Fatal("wrapped error must keep the original error")
	}
	for _, want := range []string{"Subnet(VSwitch) vsw-1", "still in use by an RDS instance", "retry the delete"} {
		if !strings.Contains(got.Error(), want) {
			t.Fatalf("message %q does not contain %q", got.Error(), want)
		}
	}
}

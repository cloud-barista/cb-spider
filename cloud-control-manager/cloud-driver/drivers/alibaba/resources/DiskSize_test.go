package resources

import "testing"

func TestAlibabaLocalStorageSizeGiB(t *testing.T) {
	for _, tc := range []struct {
		capacity int64
		amount   int
		want     string
	}{{894, 2, "1788"}, {40, 0, "40"}, {0, 0, "0"}} {
		if got := alibabaLocalStorageSizeGiB(tc.capacity, tc.amount); got != tc.want {
			t.Errorf("%d x %d: got %q, want %q", tc.capacity, tc.amount, got, tc.want)
		}
	}
}

package resources

import "testing"

func TestAzureResourceDiskSizeGiB(t *testing.T) {
	i32 := func(v int32) *int32 { return &v }
	for _, tc := range []struct {
		size *int32
		want string
	}{{i32(76800), "75"}, {i32(4096), "4"}, {i32(0), "0"}, {nil, "0"}} {
		if got := azureResourceDiskSizeGiB(tc.size); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.size, got, tc.want)
		}
	}
}

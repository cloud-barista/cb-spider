package resources

import "testing"

// The image MinDisk raises the default size, but a requested size below MinDisk is an error.
func TestRootDiskSizeForImage(t *testing.T) {
	cases := []struct {
		name      string
		size      int
		minDisk   int
		requested bool
		want      int
		wantErr   bool
	}{
		{"default raised to MinDisk", 20, 30, false, 30, false},
		{"default above MinDisk", 20, 10, false, 20, false},
		{"requested above MinDisk", 50, 30, true, 50, false},
		{"requested equal to MinDisk", 30, 30, true, 30, false},
		{"requested below MinDisk", 20, 30, true, 0, true},
	}
	for _, c := range cases {
		got, err := rootDiskSizeForImage(c.size, c.minDisk, c.requested)
		if (err != nil) != c.wantErr || got != c.want {
			t.Errorf("%s: got (%d, %v), want (%d, error=%v)", c.name, got, err, c.want, c.wantErr)
		}
	}
}

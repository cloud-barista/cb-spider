package resources

import "testing"

// A requested boot size below the MyImage minimum capacity is an error, not silently raised.
func TestMyImageBootCapacity(t *testing.T) {
	min := int64(100)
	cases := []struct {
		name    string
		req     string
		want    int64
		wantErr bool
	}{
		{"empty uses minimum", "", 100, false},
		{"default uses minimum", "DEFAULT", 100, false},
		{"equal to minimum", "100", 100, false},
		{"larger than minimum", "150", 150, false},
		{"smaller than minimum", "50", 0, true},
		{"not a number", "abc", 0, true},
		{"zero", "0", 0, true},
	}
	for _, c := range cases {
		got, err := myImageBootCapacity(c.req, &min)
		if (err != nil) != c.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", c.name, err, c.wantErr)
			continue
		}
		if !c.wantErr && (got == nil || *got != c.want) {
			t.Errorf("%s: got %v, want %d", c.name, got, c.want)
		}
	}
	if got, err := myImageBootCapacity("50", nil); err != nil || got == nil || *got != 50 {
		t.Errorf("no minimum: got (%v, %v), want 50", got, err)
	}
}

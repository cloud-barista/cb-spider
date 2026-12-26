package resources

import "testing"

func TestMyImageRootVolumeType(t *testing.T) {
	for _, in := range []string{"", "default", "DEFAULT", " "} {
		got, err := myImageRootVolumeType(in)
		if err != nil || got != nil {
			t.Errorf("myImageRootVolumeType(%q) = %v, %v; want nil, nil (keep the MyImage volume type)", in, got, err)
		}
	}

	for in, want := range map[string]string{"CB1": "CB1", "cb2": "CB2", "SSD": "CB1"} {
		got, err := myImageRootVolumeType(in)
		if err != nil || got == nil || *got != want {
			t.Errorf("myImageRootVolumeType(%q) = %v, %v; want %s", in, got, err, want)
		}
	}

	for _, in := range []string{"FB1", "FB2", "HDD", "XYZ"} {
		if got, err := myImageRootVolumeType(in); err == nil {
			t.Errorf("myImageRootVolumeType(%q) = %v; want an error (not a root volume type)", in, *got)
		}
	}
}

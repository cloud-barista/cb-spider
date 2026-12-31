package resources

import "testing"

func TestNormalizeRDBMSStorageSizeRequest(t *testing.T) {
	cases := []struct {
		name, gib, legacy, want string
		wantErr                 bool
	}{
		{"GiB only", "100", "", "100", false},
		{"legacy only", "", "100", "100", false},
		{"both equal", "100", "100", "100", false},
		{"both equal numerically", "100", " 0100 ", "100", false},
		{"both differ", "100", "200", "", true},
		{"neither", "", "", "", false},
	}
	for _, tc := range cases {
		info := RDBMSInfo{StorageSizeGiB: tc.gib, StorageSize: tc.legacy}
		err := NormalizeRDBMSStorageSizeRequest(&info)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
			continue
		}
		if tc.wantErr {
			continue
		}
		if info.StorageSizeGiB != tc.want || info.StorageSize != tc.want {
			t.Errorf("%s: got StorageSizeGiB=%q StorageSize=%q, want both %q", tc.name, info.StorageSizeGiB, info.StorageSize, tc.want)
		}
	}
}

func TestFillRDBMSStorageSize(t *testing.T) {
	cases := []struct{ gib, legacy, want string }{
		{"100", "", "100"},
		{"", "100", "100"},
		{"NA", "", "NA"},
		{"", "", ""},
	}
	for _, tc := range cases {
		info := RDBMSInfo{StorageSizeGiB: tc.gib, StorageSize: tc.legacy}
		FillRDBMSStorageSize(&info)
		if info.StorageSizeGiB != tc.want || info.StorageSize != tc.want {
			t.Errorf("(%q,%q): got StorageSizeGiB=%q StorageSize=%q, want both %q", tc.gib, tc.legacy, info.StorageSizeGiB, info.StorageSize, tc.want)
		}
	}
}

func TestFillRDBMSMetaStorageSizeRangeGB(t *testing.T) {
	info := RDBMSMetaInfo{StorageSizeRangeGiB: StorageSizeRange{Min: 20, Max: 65536}}
	info.MarkStatic("StorageSizeRangeGiB.Min", "fixed")
	FillRDBMSMetaStorageSizeRangeGB(&info)
	if info.StorageSizeRangeGB != (StorageSizeRange{Min: 21, Max: 70369}) {
		t.Errorf("StorageSizeRangeGB = %+v, want {21 70369}", info.StorageSizeRangeGB)
	}
	if info.DataSource["StorageSizeRangeGB.Min"] != DataSourceStatic {
		t.Errorf("DataSource[StorageSizeRangeGB.Min] = %q, want Static", info.DataSource["StorageSizeRangeGB.Min"])
	}
	if _, ok := info.DataSourceNotes["StorageSizeRangeGB.Min"]; ok {
		t.Errorf("DataSourceNotes must stay on the GiB field only")
	}
}

func TestFillDBSpecStorageSizeRangeGB(t *testing.T) {
	info := DBSpecInfo{StorageSizeRangeGiB: StorageSizeRange{Min: -1, Max: -1}}
	FillDBSpecStorageSizeRangeGB(&info)
	if info.StorageSizeRangeGB != (StorageSizeRange{Min: -1, Max: -1}) {
		t.Errorf("StorageSizeRangeGB = %+v, want {-1 -1}", info.StorageSizeRangeGB)
	}
	if info.DataSource != nil {
		t.Errorf("DataSource = %v, want nil", info.DataSource)
	}
}

func TestBytesToGiB(t *testing.T) {
	cases := []struct{ bytes, want int64 }{
		{10737418240, 10},
		{3298534883328, 3072},
		{0, 0},
		{-1, -1},
	}
	for _, tc := range cases {
		if got := BytesToGiB(tc.bytes); got != tc.want {
			t.Errorf("BytesToGiB(%d) = %d, want %d", tc.bytes, got, tc.want)
		}
	}
}

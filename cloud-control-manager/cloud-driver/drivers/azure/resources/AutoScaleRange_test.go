package resources

import "testing"

func TestSaveAndRestoreAutoScaleRange(t *testing.T) {
	userTag := "v"
	tags := map[string]*string{"user": &userTag}
	min, max := int32(1), int32(3)

	saved := saveAutoScaleRange(tags, &min, &max)
	if len(tags) != 1 {
		t.Fatalf("the input tags were modified: %v", tags)
	}
	gotMin, gotMax, gotCount := autoScaleRangeForEnable(saved, 2)
	if gotMin != 1 || gotMax != 3 || gotCount != 2 {
		t.Errorf("restored range = %d/%d count %d, want 1/3 count 2", gotMin, gotMax, gotCount)
	}

	cleaned := removeAutoScaleRange(saved)
	if _, ok := cleaned[autoScaleMinTagKey]; ok {
		t.Error("the saved min was not removed")
	}
	if _, ok := cleaned[autoScaleMaxTagKey]; ok {
		t.Error("the saved max was not removed")
	}
	if cleaned["user"] == nil || *cleaned["user"] != "v" {
		t.Error("a user tag was removed")
	}
}

func TestAutoScaleRangeForEnable(t *testing.T) {
	s := func(v string) *string { return &v }
	tests := []struct {
		name                    string
		tags                    map[string]*string
		count                   int32
		wantMin, wantMax, wantC int32
	}{
		{"no saved range: 1 to count", nil, 2, 1, 2, 2},
		{"no saved range, zero nodes", nil, 0, 1, 1, 1},
		{"saved range", map[string]*string{autoScaleMinTagKey: s("1"), autoScaleMaxTagKey: s("3")}, 1, 1, 3, 1},
		{"count above saved max is lowered", map[string]*string{autoScaleMinTagKey: s("1"), autoScaleMaxTagKey: s("3")}, 5, 1, 3, 3},
		{"count below saved min is raised", map[string]*string{autoScaleMinTagKey: s("2"), autoScaleMaxTagKey: s("4")}, 1, 2, 4, 2},
		{"invalid saved range is ignored", map[string]*string{autoScaleMinTagKey: s("5"), autoScaleMaxTagKey: s("3")}, 2, 1, 2, 2},
		{"non-numeric saved range is ignored", map[string]*string{autoScaleMinTagKey: s("a"), autoScaleMaxTagKey: s("3")}, 2, 1, 2, 2},
	}
	for _, tt := range tests {
		gotMin, gotMax, gotC := autoScaleRangeForEnable(tt.tags, tt.count)
		if gotMin != tt.wantMin || gotMax != tt.wantMax || gotC != tt.wantC {
			t.Errorf("%s: got %d/%d count %d, want %d/%d count %d", tt.name, gotMin, gotMax, gotC, tt.wantMin, tt.wantMax, tt.wantC)
		}
	}
}

func TestSaveAutoScaleRangeInvalid(t *testing.T) {
	min, max := int32(3), int32(1)
	if got := saveAutoScaleRange(nil, &min, &max); got != nil {
		t.Errorf("an invalid range was saved: %v", got)
	}
	if got := saveAutoScaleRange(nil, nil, nil); got != nil {
		t.Errorf("an empty range was saved: %v", got)
	}
}

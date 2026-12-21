package resources

import (
	"testing"

	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/ncloud"
	"github.com/NaverCloudPlatform/ncloud-sdk-go-v2/services/vnks"
)

func label(key, value string) *vnks.NodePoolLabel {
	return &vnks.NodePoolLabel{Key: ncloud.String(key), Value: ncloud.String(value)}
}

func TestNcpAutoscaleRangeLabels(t *testing.T) {
	user := []*vnks.NodePoolLabel{label("team", "a")}

	saved, ok := ncpLabelsWithAutoscaleRange(user, 1, 3)
	if !ok {
		t.Fatal("a valid range was not saved")
	}
	if len(user) != 1 {
		t.Fatalf("the input labels were modified: %d", len(user))
	}
	min, max, ok := ncpSavedAutoscaleRange(saved)
	if !ok || min != 1 || max != 3 {
		t.Errorf("restored range = %d/%d (%v), want 1/3", min, max, ok)
	}

	// saving again replaces the old range instead of adding a second one
	saved, _ = ncpLabelsWithAutoscaleRange(saved, 2, 5)
	if len(saved) != 3 {
		t.Errorf("labels after saving twice = %d, want 3", len(saved))
	}
	if min, max, _ := ncpSavedAutoscaleRange(saved); min != 2 || max != 5 {
		t.Errorf("restored range = %d/%d, want 2/5", min, max)
	}

	cleaned := ncpLabelsWithoutAutoscaleRange(saved)
	if len(cleaned) != 1 || ncloud.StringValue(cleaned[0].Key) != "team" {
		t.Errorf("labels after removal = %v, want only the user label", cleaned)
	}
	if _, _, ok := ncpSavedAutoscaleRange(cleaned); ok {
		t.Error("a range was found after removal")
	}
}

func TestNcpAutoscaleRangeInvalid(t *testing.T) {
	for _, r := range [][2]int32{{0, 3}, {3, 1}, {1, 251}} {
		if _, ok := ncpLabelsWithAutoscaleRange(nil, r[0], r[1]); ok {
			t.Errorf("range %d/%d was saved", r[0], r[1])
		}
	}
	bad := [][]*vnks.NodePoolLabel{
		nil,
		{label(ncpAutoscaleMinLabel, "1")},
		{label(ncpAutoscaleMinLabel, "a"), label(ncpAutoscaleMaxLabel, "3")},
		{label(ncpAutoscaleMinLabel, "4"), label(ncpAutoscaleMaxLabel, "3")},
		{nil},
	}
	for i, labels := range bad {
		if _, _, ok := ncpSavedAutoscaleRange(labels); ok {
			t.Errorf("case %d: an invalid saved range was accepted", i)
		}
	}
}

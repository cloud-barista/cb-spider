package adminweb

import (
	"encoding/json"
	"testing"
)

func TestLatestDatedImage(t *testing.T) {
	images := []string{
		"ubuntu_24_04_x64_20G_alibase_20261123.vhd",
		"ubuntu_24_04_arm64_20G_alibase_20261123.vhd",
		"ubuntu_24_04_x64_20G_alibase_20260907.vhd",
		"ubuntu_24_04_x64_20G_alibase_gpu_20261201.vhd",
		"ubuntu_22_04_x64_20G_alibase_20261130.vhd",
		"aliyun_3_x64_20G_alibase_20261120.vhd",
	}
	tests := []struct {
		name, image, want string
	}{
		{"rotated image → latest of the same prefix", "ubuntu_24_04_x64_20G_alibase_20261016.vhd", "ubuntu_24_04_x64_20G_alibase_20261123.vhd"},
		{"already the latest", "ubuntu_24_04_x64_20G_alibase_20261123.vhd", "ubuntu_24_04_x64_20G_alibase_20261123.vhd"},
		{"other arch is not mixed", "ubuntu_24_04_arm64_20G_alibase_20260101.vhd", "ubuntu_24_04_arm64_20G_alibase_20261123.vhd"},
		{"other OS version is not mixed", "ubuntu_22_04_x64_20G_alibase_20250101.vhd", "ubuntu_22_04_x64_20G_alibase_20261130.vhd"},
		{"no image of the prefix: unchanged", "debian_12_x64_20G_alibase_20260101.vhd", "debian_12_x64_20G_alibase_20260101.vhd"},
		{"no date: unchanged", "ubuntu-22.04", "ubuntu-22.04"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := latestDatedImage(tt.image, images); got != tt.want {
				t.Errorf("latestDatedImage(%q) = %q, want %q", tt.image, got, tt.want)
			}
		})
	}
}

func TestReplaceDatedRecentImages(t *testing.T) {
	recents := json.RawMessage(`[
		{"ImageName":"ubuntu_24_04_x64_20G_alibase_20261016.vhd","SpecName":"ecs.c9i.large","Zone":"ap-northeast-1a"},
		{"ImageName":"ubuntu_24_04_x64_20G_alibase_20260907.vhd","SpecName":"ecs.c9i.large","Zone":"ap-northeast-1b"},
		{"ImageName":"ubuntu_24_04_x64_20G_alibase_20261016.vhd","SpecName":"ecs.g8i.large","Zone":"ap-northeast-1a"}
	]`)
	images := []string{"ubuntu_24_04_x64_20G_alibase_20261123.vhd", "ubuntu_24_04_x64_20G_alibase_20260907.vhd"}

	var got []map[string]any
	if err := json.Unmarshal(replaceDatedRecentImages(recents, images), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d recents, want 2 (the repeated Image/Spec pair dropped): %v", len(got), got)
	}
	want := []struct{ image, spec, zone string }{
		{"ubuntu_24_04_x64_20G_alibase_20261123.vhd", "ecs.c9i.large", "ap-northeast-1a"},
		{"ubuntu_24_04_x64_20G_alibase_20261123.vhd", "ecs.g8i.large", "ap-northeast-1a"},
	}
	for i, w := range want {
		if got[i]["ImageName"] != w.image || got[i]["SpecName"] != w.spec || got[i]["Zone"] != w.zone {
			t.Errorf("recent %d = %v, want %v", i, got[i], w)
		}
	}

	if out := replaceDatedRecentImages(json.RawMessage(`[]`), images); string(out) != `[]` {
		t.Errorf("empty list = %s, want []", out)
	}
}

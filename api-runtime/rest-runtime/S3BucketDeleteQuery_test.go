package restruntime

import (
	"net/url"
	"testing"
)

func TestUnsupportedBucketDeleteQuery(t *testing.T) {
	cases := []struct {
		query   string
		wantKey string
		wantOK  bool
	}{
		{"ConnectionName=aws", "", true},
		{"force&ConnectionName=aws", "", true},
		{"force=true&ConnectionName=aws", "", true},
		{"empty&ConnectionName=aws", "", true},
		{"cors&ConnectionName=aws", "", true},
		{"format=json&ConnectionName=aws", "", true},
		{"X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Signature=abc", "", true},
		{"policy&ConnectionName=aws", "policy", false},
		{"tagging&ConnectionName=aws", "tagging", false},
		{"lifecycle", "lifecycle", false},
		{"website", "website", false},
		{"encryption&force", "encryption", false},
	}
	for _, tc := range cases {
		q, err := url.ParseQuery(tc.query)
		if err != nil {
			t.Fatalf("ParseQuery(%q): %v", tc.query, err)
		}
		key, ok := unsupportedBucketDeleteQuery(q)
		if key != tc.wantKey || ok != tc.wantOK {
			t.Errorf("unsupportedBucketDeleteQuery(%q) = (%q, %v), want (%q, %v)", tc.query, key, ok, tc.wantKey, tc.wantOK)
		}
	}
}

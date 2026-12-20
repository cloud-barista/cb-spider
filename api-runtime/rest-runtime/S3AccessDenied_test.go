package restruntime

import "testing"

func TestIsS3AccessDenied(t *testing.T) {
	cases := []struct {
		msg  string
		want bool
	}{
		{"Access Denied.", true},
		{"access denied", true},
		{"AccessDenied: request was denied", true},
		{"The specified bucket does not exist", false},
		{"S3 Bucket 'b' already exists in connection 'c'", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isS3AccessDenied(tc.msg); got != tc.want {
			t.Errorf("isS3AccessDenied(%q) = %v, want %v", tc.msg, got, tc.want)
		}
	}
}

func TestIsS3NoSuchBucket(t *testing.T) {
	cases := []struct {
		msg  string
		want bool
	}{
		{"Resource 'b' does not exist in connection 'c'", true},
		{"bucket not found", true},
		{"NoSuchBucket: The specified bucket does not exist", true},
		{"Access Denied.", false},
		{"connection refused", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isS3NoSuchBucket(tc.msg); got != tc.want {
			t.Errorf("isS3NoSuchBucket(%q) = %v, want %v", tc.msg, got, tc.want)
		}
	}
}

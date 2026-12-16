package resources

import (
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/ec2"
)

func TestIgnoreIGWGoneError(t *testing.T) {
	for _, code := range []string{"Gateway.NotAttached", "InvalidInternetGatewayID.NotFound"} {
		if err := ignoreIGWGoneError(awserr.New(code, "gone", nil)); err != nil {
			t.Errorf("%s: got %v, want nil", code, err)
		}
	}
	if err := ignoreIGWGoneError(nil); err != nil {
		t.Errorf("nil: got %v, want nil", err)
	}
	for _, e := range []error{awserr.New("DependencyViolation", "in use", nil), errors.New("network error")} {
		if err := ignoreIGWGoneError(e); err == nil {
			t.Errorf("%v: got nil, want the error", e)
		}
	}
}

func TestVolumeDetachedFrom(t *testing.T) {
	attached := []*ec2.Volume{{Attachments: []*ec2.VolumeAttachment{{InstanceId: aws.String("i-1"), State: aws.String("detaching")}}}}
	if ok, state := volumeDetachedFrom(attached, "i-1"); ok || state != "detaching" {
		t.Errorf("attached to i-1: got (%v, %q), want (false, detaching)", ok, state)
	}
	if ok, _ := volumeDetachedFrom(attached, "i-2"); !ok {
		t.Error("attached to another instance: got false, want true")
	}
	if ok, _ := volumeDetachedFrom(attached, ""); ok {
		t.Error("any instance: got true, want false")
	}
	if ok, _ := volumeDetachedFrom([]*ec2.Volume{{}}, "i-1"); !ok {
		t.Error("no attachment: got false, want true")
	}
	if ok, _ := volumeDetachedFrom(nil, "i-1"); !ok {
		t.Error("volume gone: got false, want true")
	}
}

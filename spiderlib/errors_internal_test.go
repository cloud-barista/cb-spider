package spiderlib

import (
	"errors"
	"fmt"
	"testing"

	cdcom "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	ktstore "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/kt/resources/info_manager/store"
)

func TestWrapErrMapsStoreErrors(t *testing.T) {
	cases := []error{
		cdcom.ErrKeyStoreNotRegistered,
		fmt.Errorf("create key: %w", cdcom.ErrKeyStoreNotRegistered),
		fmt.Errorf("Failed to Get the Public Key from DB : [%v]", cdcom.ErrKeyStoreNotRegistered), // re-formatted by a driver
		fmt.Errorf("sg: %v", ktstore.ErrStoreNotRegistered),
	}
	for _, in := range cases {
		if out := wrapErr(in); !errors.Is(out, ErrNotSupportedInLibrary) {
			t.Errorf("wrapErr(%v) = %v, want ErrNotSupportedInLibrary", in, out)
		}
	}
	other := errors.New("AuthFailure")
	if out := wrapErr(other); out != other {
		t.Errorf("unrelated error changed: %v", out)
	}
}

func TestUnescapePEM(t *testing.T) {
	esc := `-----BEGIN PRIVATE KEY-----\nAAA\n-----END PRIVATE KEY-----\n`
	if got := unescapePEM(esc); got != "-----BEGIN PRIVATE KEY-----\nAAA\n-----END PRIVATE KEY-----\n" {
		t.Fatalf("got %q", got)
	}
	real := "-----BEGIN-----\nA\\nB\n-----END-----\n" // already has real newlines: unchanged
	if unescapePEM(real) != real {
		t.Fatal("key with real newlines changed")
	}
}

func TestEmulatedResourcesBlocked(t *testing.T) {
	if err := checkEmulated(emulatedSG, "KT", "SecurityGroup"); !errors.Is(err, ErrNotSupportedInLibrary) {
		t.Fatal(err)
	}
	if err := checkEmulated(emulatedVPC, "KTCLASSIC", "VPC"); !errors.Is(err, ErrNotSupportedInLibrary) {
		t.Fatal(err)
	}
	if err := checkEmulated(emulatedVPC, "AWS", "VPC"); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeRootDisk(t *testing.T) {
	req := VMReqInfo{RootDiskType: "default", RootDiskSize: "default"}
	if err := normalizeRootDisk("AWS", &req); err != nil || req.RootDiskType != "" || req.RootDiskSize != "" {
		t.Fatalf("default: %+v %v", req, err)
	}
	req = VMReqInfo{RootDiskType: "TYPE2", RootDiskSize: "50"}
	if err := normalizeRootDisk("AWS", &req); err != nil || req.RootDiskType != "gp2" || req.RootDiskSize != "50" {
		t.Fatalf("TYPE2: %+v %v", req, err)
	}
	req = VMReqInfo{RootDiskSizeGiB: "40"}
	if err := normalizeRootDisk("AWS", &req); err != nil || req.RootDiskSizeGiB != "40" || req.RootDiskSize != "40" {
		t.Fatalf("GiB size: %v %+v", err, req)
	}
	if err := normalizeRootDisk("AWS", &VMReqInfo{RootDiskSizeGiB: "40", RootDiskSize: "50"}); err == nil {
		t.Fatal("different RootDiskSizeGiB and RootDiskSize must fail")
	}
	if err := normalizeRootDisk("AWS", &VMReqInfo{RootDiskSize: "big"}); err == nil {
		t.Fatal("non-numeric size accepted")
	}
}

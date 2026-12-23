package resources

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
)

func initListTestLogger() {
	if cblogger == nil {
		cblogger = logrus.New()
	}
}

func TestListSecuritySkipsStrayFiles(t *testing.T) {
	initListTestLogger()
	root := t.TempDir()
	t.Setenv("CBSPIDER_ROOT", root)
	zone := "test-zone"
	dir := filepath.Join(root, sgDir, zone)
	if err := os.MkdirAll(filepath.Join(dir, "subdir"), 0755); err != nil {
		t.Fatal(err)
	}
	sgFile := base64.StdEncoding.EncodeToString([]byte("sg-ok")) + ".json"
	if err := os.WriteFile(filepath.Join(dir, sgFile), []byte(`{"IId":{"NameId":"sg-ok","SystemId":"sg-ok"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".DS_Store"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	handler := KtCloudSecurityHandler{RegionInfo: idrv.RegionInfo{Zone: zone}}
	list, err := handler.ListSecurity()
	if err != nil {
		t.Fatalf("ListSecurity failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "sg-ok" {
		t.Fatalf("expected only sg-ok, got %+v", list)
	}
	iids, err := handler.ListIID()
	if err != nil || len(iids) != 1 {
		t.Fatalf("ListIID should skip the stray file: %d, %v", len(iids), err)
	}
}

func TestListVPCSkipsFilesThatAreNotVPCs(t *testing.T) {
	initListTestLogger()
	root := t.TempDir()
	t.Setenv("CBSPIDER_ROOT", root)
	zone := "test-zone"
	dir := filepath.Join(root, vpcDir, zone)
	if err := os.MkdirAll(filepath.Join(dir, "subdir"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vpc-01.json"), []byte(`{"IId":{"NameId":"vpc-01","SystemId":"vpc-01"},"IPv4_CIDR":"10.0.0.0/16"}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".DS_Store"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	handler := KtCloudVPCHandler{RegionInfo: idrv.RegionInfo{Zone: zone}}
	list, err := handler.ListVPC()
	if err != nil {
		t.Fatalf("ListVPC failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.NameId != "vpc-01" {
		t.Fatalf("expected only vpc-01, got %+v", list)
	}
	for _, kv := range list[0].KeyValueList {
		if kv.Key == listLookupErrorKey {
			t.Fatalf("vpc-01 should not carry a LookupError: %+v", list[0])
		}
	}
}

// A S/G or VPC file that cannot be decoded is kept in the list with a LookupError,
// and an empty directory gives an empty (non-nil) list.
func TestListKeepsUndecodableFilesAndReturnsEmptyLists(t *testing.T) {
	initListTestLogger()
	root := t.TempDir()
	t.Setenv("CBSPIDER_ROOT", root)
	zone := "test-zone"

	sgHandler := KtCloudSecurityHandler{RegionInfo: idrv.RegionInfo{Zone: zone}}
	vpcHandler := KtCloudVPCHandler{RegionInfo: idrv.RegionInfo{Zone: zone}}
	for _, d := range []string{sgDir, vpcDir} {
		if err := os.MkdirAll(filepath.Join(root, d, zone), 0755); err != nil {
			t.Fatal(err)
		}
	}
	sgs, err := sgHandler.ListSecurity()
	if err != nil || sgs == nil || len(sgs) != 0 {
		t.Fatalf("expected an empty S/G list, got %v, %v", sgs, err)
	}
	vpcs, err := vpcHandler.ListVPC()
	if err != nil || vpcs == nil || len(vpcs) != 0 {
		t.Fatalf("expected an empty VPC list, got %v, %v", vpcs, err)
	}

	sgFile := base64.StdEncoding.EncodeToString([]byte("sg-broken")) + ".json"
	if err := os.WriteFile(filepath.Join(root, sgDir, zone, sgFile), []byte(`{broken`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, vpcDir, zone, "vpc-broken.json"), []byte(`{broken`), 0644); err != nil {
		t.Fatal(err)
	}
	sgs, err = sgHandler.ListSecurity()
	if err != nil || len(sgs) != 1 || !hasListLookupError(sgs[0].KeyValueList) {
		t.Fatalf("expected sg-broken with a LookupError, got %+v, %v", sgs, err)
	}
	vpcs, err = vpcHandler.ListVPC()
	if err != nil || len(vpcs) != 1 || !hasListLookupError(vpcs[0].KeyValueList) {
		t.Fatalf("expected vpc-broken with a LookupError, got %+v, %v", vpcs, err)
	}
}

func hasListLookupError(kvs []irs.KeyValue) bool {
	for _, kv := range kvs {
		if kv.Key == listLookupErrorKey {
			return true
		}
	}
	return false
}

func TestAppendLookupErrorKeepsOneEntry(t *testing.T) {
	kvs := appendLookupError(nil, errors.New("first"))
	kvs = appendLookupError(kvs, errors.New("second"))
	if len(kvs) != 1 || kvs[0].Value != "first; second" {
		t.Fatalf("expected one joined LookupError, got %+v", kvs)
	}
}

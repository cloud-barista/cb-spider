package resources

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
)

func TestDecodeSGFileName(t *testing.T) {
	name := base64.StdEncoding.EncodeToString([]byte("sg-01")) + ".json"
	if got, ok := decodeSGFileName(name); !ok || got != "sg-01" {
		t.Fatalf("decodeSGFileName(%q) = %q, %v", name, got, ok)
	}
	for _, stray := range []string{".DS_Store", "not-base64!.json", base64.StdEncoding.EncodeToString([]byte("sg-01"))} {
		if _, ok := decodeSGFileName(stray); ok {
			t.Fatalf("decodeSGFileName(%q) accepted a file that is not a S/G file", stray)
		}
	}
}

func TestListSecurityKeepsBrokenAndSkipsStrayFiles(t *testing.T) {
	initTestLogger()
	root := t.TempDir()
	t.Setenv("CBSPIDER_ROOT", root)
	zone := "test-zone"
	dir := filepath.Join(root, sgDir, zone)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	sgFile := func(name string) string { return base64.StdEncoding.EncodeToString([]byte(name)) + ".json" }
	write(sgFile("sg-ok"), `{"IId":{"NameId":"sg-ok","SystemId":"sg-ok"},"SecurityRules":[{"FromPort":"22","ToPort":"22","IPProtocol":"tcp","Direction":"inbound","CIDR":"0.0.0.0/0"}]}`)
	write(sgFile("sg-broken"), `{not json`)
	write(".DS_Store", "x")

	handler := KTVpcSecurityHandler{RegionInfo: idrv.RegionInfo{Zone: zone}}
	list, err := handler.ListSecurity()
	if err != nil {
		t.Fatalf("ListSecurity failed: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 S/Gs, got %d", len(list))
	}
	found := map[string]bool{}
	for _, sg := range list {
		hasLookupError := false
		for _, kv := range sg.KeyValueList {
			if kv.Key == listLookupErrorKey {
				hasLookupError = true
			}
		}
		switch sg.IId.SystemId {
		case "sg-ok":
			if hasLookupError || sg.SecurityRules == nil || len(*sg.SecurityRules) != 1 {
				t.Fatalf("sg-ok should be read with its rule: %+v", sg)
			}
		case "sg-broken":
			if !hasLookupError {
				t.Fatalf("sg-broken should carry a LookupError: %+v", sg)
			}
		default:
			t.Fatalf("unexpected S/G %q", sg.IId.SystemId)
		}
		found[sg.IId.SystemId] = true
	}
	if !found["sg-ok"] || !found["sg-broken"] {
		t.Fatalf("missing S/G in %v", found)
	}

	iids, err := handler.ListIID()
	if err != nil || len(iids) != 2 {
		t.Fatalf("ListIID should skip the stray file: %d, %v", len(iids), err)
	}
}

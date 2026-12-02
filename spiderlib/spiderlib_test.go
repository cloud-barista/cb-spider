package spiderlib_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"testing"

	cloudos "github.com/cloud-barista/cb-spider/cloud-info-manager"
	"github.com/cloud-barista/cb-spider/spiderlib"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/mock"
)

func newMock(t *testing.T, name string) *spiderlib.Client {
	t.Helper()
	cli, err := spiderlib.New(context.Background(), "mock",
		spiderlib.WithCredential(spiderlib.Credential{MockName: name}),
		spiderlib.WithRegion("r1", "z1"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Close() })
	return cli
}

func TestProviderNotRegistered(t *testing.T) {
	_, err := spiderlib.New(context.Background(), "AWS")
	if !errors.Is(err, spiderlib.ErrProviderNotRegistered) {
		t.Fatalf("want ErrProviderNotRegistered, got %v", err)
	}
}

func TestCanceledContext(t *testing.T) {
	cli := newMock(t, "ctx")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cli.VPC().List(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
}

func TestSetLogger(t *testing.T) {
	var buf bytes.Buffer
	spiderlib.SetLogger(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer spiderlib.SetLogger(nil)
	cli := newMock(t, "log")
	if _, err := cli.VPC().List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "ListVPC") {
		t.Fatalf("driver log not routed to slog: %q", buf.String())
	}
}

// Principle guard: using SpiderLib must not create files (no MetaDB, no log files) and
// must not need $CBSPIDER_ROOT.
func TestNoFilesWritten(t *testing.T) {
	t.Setenv("CBSPIDER_ROOT", "")
	dir := t.TempDir()
	wd, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(wd)

	cli := newMock(t, "nofile")
	ctx := context.Background()
	vpc, err := cli.VPC().Create(ctx, spiderlib.VPCReqInfo{IId: spiderlib.IID{NameId: "v"}, IPv4_CIDR: "10.0.0.0/16"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.VPC().Delete(ctx, vpc.IId); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("files were written: %v", entries)
	}
}

// Principle guard: SpiderLib and its providers must not link the MetaDB.
func TestNoMetaDBDependency(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go tool not found")
	}
	out, err := exec.Command("go", "list", "-deps", "./...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasSuffix(line, "cb-spider/info-store") || strings.HasPrefix(line, "gorm.io/") ||
			strings.Contains(line, "infostore-keystore") || strings.Contains(line, "info_manager/infostore-store") {
			t.Errorf("forbidden dependency linked: %s", line)
		}
	}
}

// Driver configuration (cloudos_meta.yaml) is embedded: available without $CBSPIDER_ROOT.
func TestCloudOSMetaEmbedded(t *testing.T) {
	t.Setenv("CBSPIDER_ROOT", "")
	meta, err := cloudos.GetCloudOSMetaInfo("AWS")
	if err != nil || len(meta.IdMaxLength) == 0 || len(meta.DiskType) == 0 {
		t.Fatalf("embedded cloudos meta: %+v %v", meta, err)
	}
}

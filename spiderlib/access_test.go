package spiderlib_test

import (
	"context"
	"testing"

	mockdrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/mock"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	"github.com/cloud-barista/cb-spider/spiderlib"
)

// startOnMock creates a VM from image #imgIdx with the mock driver registered as provider.
func startOnMock(t *testing.T, provider string, imgIdx int) (*spiderlib.Client, spiderlib.IID) {
	t.Helper()
	ctx := context.Background()
	spiderlib.Register(provider, func() idrv.CloudDriver { return new(mockdrv.MockDriver) })
	cli, err := spiderlib.New(ctx, provider, spiderlib.WithCredential(spiderlib.Credential{MockName: "access-" + provider}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.Close() })
	vpc, _ := cli.VPC().Create(ctx, spiderlib.VPCReqInfo{IId: spiderlib.IID{NameId: "v"}, IPv4_CIDR: "10.0.0.0/16",
		SubnetInfoList: []spiderlib.SubnetInfo{{IId: spiderlib.IID{NameId: "s"}, IPv4_CIDR: "10.0.1.0/24"}}})
	kp, _ := cli.KeyPair().Create(ctx, spiderlib.KeyPairReqInfo{IId: spiderlib.IID{NameId: "kp"}})
	imgs, _ := cli.Image().List(ctx)
	specs, _ := cli.VMSpec().List(ctx)
	vm, err := cli.VM().Start(ctx, spiderlib.VMReqInfo{IId: spiderlib.IID{NameId: "vm"}, ImageType: "PublicImage", ImageIID: imgs[imgIdx].IId,
		VMSpecName: specs[0].Name, VpcIID: vpc.IId, SubnetIID: vpc.SubnetInfoList[0].IId, KeyPairIID: kp.IId})
	if err != nil {
		t.Fatal(err)
	}
	return cli, vm.IId
}

func TestAccessInfoImageInferred(t *testing.T) {
	cli, vm := startOnMock(t, "OPENSTACK", 1) // mock image #1 is CentOS 8
	info, err := cli.VM().AccessInfo(context.Background(), vm)
	if err != nil {
		t.Fatal(err)
	}
	if info.User != "centos" || info.Source != spiderlib.SourceImageInferred || info.AuthType != "ssh-key" {
		t.Fatalf("got %+v", info)
	}

	// local configuration overrides the default rules
	spiderlib.SetImageAccountRules("OPENSTACK", []spiderlib.AccountRule{{Match: "centos", User: "cloud-user"}})
	info, _ = cli.VM().AccessInfo(context.Background(), vm)
	if info.User != "cloud-user" {
		t.Fatalf("override: got %+v", info)
	}
}

func TestAccessInfoFixedDefault(t *testing.T) {
	cli, vm := startOnMock(t, "NCP", 0)
	info, err := cli.VM().AccessInfo(context.Background(), vm)
	if err != nil {
		t.Fatal(err)
	}
	if info.User != "root" || info.Source != spiderlib.SourceCSPDefault || info.AuthType != "password" || info.Note == "" {
		t.Fatalf("got %+v", info)
	}
}

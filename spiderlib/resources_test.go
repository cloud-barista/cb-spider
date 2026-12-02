package spiderlib_test

import (
	"context"
	"errors"
	"testing"

	mockdrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/mock"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"

	"github.com/cloud-barista/cb-spider/spiderlib"
)

func TestResourceLifecycleOnMock(t *testing.T) {
	ctx := context.Background()
	cli := newMock(t, "lifecycle")

	vpc, err := cli.VPC().Create(ctx, spiderlib.VPCReqInfo{
		IId: spiderlib.IID{NameId: "vpc"}, IPv4_CIDR: "10.0.0.0/16",
		SubnetInfoList: []spiderlib.SubnetInfo{{IId: spiderlib.IID{NameId: "sn"}, IPv4_CIDR: "10.0.1.0/24"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	sg, err := cli.SecurityGroup().Create(ctx, spiderlib.SecurityReqInfo{
		IId: spiderlib.IID{NameId: "sg"}, VpcIID: vpc.IId,
		SecurityRules: &[]spiderlib.SecurityRuleInfo{{Direction: "inbound", IPProtocol: "TCP", FromPort: "22", ToPort: "22", CIDR: "0.0.0.0/0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sg, err = cli.SecurityGroup().AddRules(ctx, sg.IId, []spiderlib.SecurityRuleInfo{{Direction: "inbound", IPProtocol: "TCP", FromPort: "80", ToPort: "80", CIDR: "0.0.0.0/0"}})
	if err != nil || sg.SecurityRules == nil || len(*sg.SecurityRules) != 2 {
		t.Fatalf("AddRules: %v %+v", err, sg.SecurityRules)
	}

	kp, err := cli.KeyPair().Create(ctx, spiderlib.KeyPairReqInfo{IId: spiderlib.IID{NameId: "kp"}})
	if err != nil {
		t.Fatal(err)
	}
	if kps, err := cli.KeyPair().List(ctx); err != nil || len(kps) != 1 {
		t.Fatalf("KeyPair List: %v %d", err, len(kps))
	}

	disk, err := cli.Disk().Create(ctx, spiderlib.DiskInfo{IId: spiderlib.IID{NameId: "disk"}, DiskType: "default", DiskSize: "100"})
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := cli.Disk().ChangeSize(ctx, disk.IId, "200"); err != nil || !ok {
		t.Fatalf("ChangeSize: %v", err)
	}

	if imgs, err := cli.Image().List(ctx); err != nil || len(imgs) == 0 {
		t.Fatalf("Image List: %v %d", err, len(imgs))
	}
	if specs, err := cli.VMSpec().List(ctx); err != nil || len(specs) == 0 {
		t.Fatalf("VMSpec List: %v %d", err, len(specs))
	}
	if rz, err := cli.RegionZone().List(ctx); err != nil || len(rz) == 0 {
		t.Fatalf("RegionZone List: %v %d", err, len(rz))
	}

	imgs, _ := cli.Image().List(ctx)
	specs, _ := cli.VMSpec().List(ctx)
	vm, err := cli.VM().Start(ctx, spiderlib.VMReqInfo{
		IId: spiderlib.IID{NameId: "vm"}, ImageIID: imgs[0].IId, VMSpecName: specs[0].Name,
		VpcIID: vpc.IId, SubnetIID: vpc.SubnetInfoList[0].IId,
		SecurityGroupIIDs: []spiderlib.IID{sg.IId}, KeyPairIID: kp.IId,
	})
	if err != nil {
		t.Fatalf("VM.Start: %v", err)
	}
	if vms, err := cli.VM().List(ctx); err != nil || len(vms) != 1 {
		t.Fatalf("VM List: %v %d", err, len(vms))
	}
	if _, err := cli.VM().Terminate(ctx, vm.IId); err != nil {
		t.Fatalf("VM Terminate: %v", err)
	}

	for name, del := range map[string]func() (bool, error){
		"disk": func() (bool, error) { return cli.Disk().Delete(ctx, disk.IId) },
		"kp":   func() (bool, error) { return cli.KeyPair().Delete(ctx, kp.IId) },
	} {
		if ok, err := del(); err != nil || !ok {
			t.Fatalf("delete %s: %v", name, err)
		}
	}
	if ok, err := cli.SecurityGroup().Delete(ctx, sg.IId); err != nil || !ok {
		t.Fatalf("delete sg: %v", err)
	}
	if ok, err := cli.VPC().Delete(ctx, vpc.IId); err != nil || !ok {
		t.Fatalf("delete vpc: %v", err)
	}
}

func TestDiskInZone(t *testing.T) {
	ctx := context.Background()
	cli := newMock(t, "zone")
	if _, err := cli.DiskInZone("z2").List(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestVMStartBlockedForUnsupportedProvider(t *testing.T) {
	// a provider whose driver does not support SkipDefaultUserSetup yet (mock driver under another name)
	spiderlib.Register("NOTYET", func() idrv.CloudDriver { return new(mockdrv.MockDriver) })
	cli, err := spiderlib.New(context.Background(), "NOTYET", spiderlib.WithCredential(spiderlib.Credential{MockName: "notyet"}))
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if _, err := cli.VM().Start(context.Background(), spiderlib.VMReqInfo{}); !errors.Is(err, spiderlib.ErrNotSupportedInLibrary) {
		t.Fatalf("want ErrNotSupportedInLibrary, got %v", err)
	}
}

// Provider rules of VM.Start, checked with the mock driver registered under real provider names.
func TestVMStartProviderRules(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"GCP", "KT"} {
		spiderlib.Register(name, func() idrv.CloudDriver { return new(mockdrv.MockDriver) })
	}
	setup := func(provider string) (*spiderlib.Client, spiderlib.VMReqInfo) {
		cli, err := spiderlib.New(ctx, provider, spiderlib.WithCredential(spiderlib.Credential{MockName: "rules-" + provider}))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cli.Close() })
		vpc, _ := cli.VPC().Create(ctx, spiderlib.VPCReqInfo{IId: spiderlib.IID{NameId: "v"}, IPv4_CIDR: "10.0.0.0/16",
			SubnetInfoList: []spiderlib.SubnetInfo{{IId: spiderlib.IID{NameId: "s"}, IPv4_CIDR: "10.0.1.0/24"}}})
		imgs, _ := cli.Image().List(ctx)
		specs, _ := cli.VMSpec().List(ctx)
		kp, _ := cli.KeyPair().Create(ctx, spiderlib.KeyPairReqInfo{IId: spiderlib.IID{NameId: "kp"}}) // the mock driver checks it exists
		return cli, spiderlib.VMReqInfo{IId: spiderlib.IID{NameId: "vm"}, ImageIID: imgs[0].IId, VMSpecName: specs[0].Name,
			VpcIID: vpc.IId, SubnetIID: vpc.SubnetInfoList[0].IId, KeyPairIID: kp.IId}
	}

	// GCP: no native key pair → PublicKey required
	gcp, req := setup("GCP")
	if _, err := gcp.VM().Start(ctx, req); err == nil {
		t.Fatal("GCP without PublicKey: want error")
	}
	req.PublicKey, req.VMUserId = "ssh-ed25519 AAAAC3Nza test", "alice"
	if _, err := gcp.VM().Start(ctx, req); err != nil {
		t.Fatalf("GCP with PublicKey: %v", err)
	}

	// KT: no emulated SGs / Public IP
	kt, req := setup("KT")
	withSG := req
	withSG.SecurityGroupIIDs = []spiderlib.IID{{NameId: "sg", SystemId: "sg"}}
	if _, err := kt.VM().Start(ctx, withSG); !errors.Is(err, spiderlib.ErrNotSupportedInLibrary) {
		t.Fatalf("KT with SG: want ErrNotSupportedInLibrary, got %v", err)
	}
	yes := true
	withIP := req
	withIP.AssignPublicIP = &yes
	if _, err := kt.VM().Start(ctx, withIP); !errors.Is(err, spiderlib.ErrNotSupportedInLibrary) {
		t.Fatalf("KT with Public IP: want ErrNotSupportedInLibrary, got %v", err)
	}
	if _, err := kt.VM().Start(ctx, req); err != nil {
		t.Fatalf("KT without SG/Public IP: %v", err)
	}
}

// Command csp-verify checks SpiderLib against real CSP accounts (see README.md).
//
// Credentials come only from SL_* environment variables (set by run.sh from the CB-Spider
// credential files); they are never printed or written. Every resource it creates is named
// "slv..." and is deleted at the end, even on failure (phase "cleanup" removes leftovers).
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/cloud-barista/cb-spider/spiderlib"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/all"
)

func credential() spiderlib.Credential {
	g := os.Getenv
	return spiderlib.Credential{
		ClientId: g("SL_ClientId"), ClientSecret: g("SL_ClientSecret"), TenantId: g("SL_TenantId"),
		SubscriptionId: g("SL_SubscriptionId"), PrivateKey: g("SL_PrivateKey"), ProjectID: g("SL_ProjectID"),
		ClientEmail: g("SL_ClientEmail"), ApiKey: g("SL_ApiKey"), IdentityEndpoint: g("SL_IdentityEndpoint"),
		Username: g("SL_Username"), Password: g("SL_Password"), DomainName: g("SL_DomainName"),
	}
}

func step(name string, f func() error) error {
	start := time.Now()
	err := f()
	status := "OK"
	if err != nil {
		status = "FAIL: " + firstLine(err.Error())
	}
	fmt.Printf("  %-34s %-6s %s\n", name, time.Since(start).Round(time.Second), status)
	return err
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 220 {
		s = s[:220] + "..."
	}
	return s
}

func main() {
	cspFlag := flag.String("csp", "", "csp")
	phase := flag.String("phase", "read", "read | keypair | vm | cleanup | images")
	allImages := flag.Bool("all", false, "images phase: list every image, not only Ubuntu")
	flag.Parse()
	c, ok := confs[*cspFlag]
	if !ok {
		fmt.Println("unknown csp")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	fmt.Printf("== %s [%s] %s/%s\n", c.provider, *phase, c.region, c.zone)

	var cli *spiderlib.Client
	if err := step("connect", func() (err error) {
		cli, err = spiderlib.New(ctx, c.provider, spiderlib.WithCredential(credential()), spiderlib.WithRegion(c.region, c.zone))
		return err
	}); err != nil {
		os.Exit(1)
	}
	defer cli.Close()

	var failed bool
	switch *phase {
	case "read":
		failed = phaseRead(ctx, cli, c)
	case "images":
		imgs, err := cli.Image().List(ctx)
		if err != nil {
			fmt.Println("  Image.List FAIL:", firstLine(err.Error()))
			os.Exit(1)
		}
		for _, i := range imgs {
			d := strings.ToLower(i.Name + " " + i.OSDistribution)
			if strings.Contains(d, "ubuntu") || *allImages {
				fmt.Printf("  %s | %s | %s\n", i.IId.SystemId, i.Name, i.OSDistribution)
			}
		}
	case "keypair":
		failed = phaseKeyPair(ctx, cli)
	case "cleanup":
		failed = phaseCleanup(ctx, cli)
	case "vm":
		failed = phaseVM(ctx, cli, c, *cspFlag)
	}
	if failed {
		os.Exit(1)
	}
}

func phaseRead(ctx context.Context, cli *spiderlib.Client, c conf) bool {
	f := false
	f = step("VPC.List", func() error {
		if c.provider == "KTCLASSIC" {
			_, err := cli.VPC().List(ctx)
			if errors.Is(err, spiderlib.ErrNotSupportedInLibrary) {
				fmt.Println("    (ErrNotSupportedInLibrary as designed)")
				return nil
			}
			return fmt.Errorf("want ErrNotSupportedInLibrary, got %v", err)
		}
		l, err := cli.VPC().List(ctx)
		if err == nil {
			fmt.Printf("    (%d VPCs)\n", len(l))
		}
		return err
	}) != nil || f
	f = step("VMSpec.Get "+c.spec, func() error { _, err := cli.VMSpec().Get(ctx, c.spec); return err }) != nil || f
	if !strings.HasPrefix(c.image, "__prefix:") {
		f = step("Image.Get", func() error {
			img, err := cli.Image().Get(ctx, spiderlib.IID{NameId: c.image, SystemId: c.image})
			if err == nil {
				fmt.Printf("    (%s / %s)\n", img.Name, img.OSDistribution)
			}
			return err
		}) != nil || f
	}
	return f
}

func phaseKeyPair(ctx context.Context, cli *spiderlib.Client) bool {
	name := fmt.Sprintf("slv-kp-%d", time.Now().Unix()%100000)
	var kp spiderlib.KeyPairInfo
	if err := step("KeyPair.Create (no local store)", func() (err error) {
		kp, err = cli.KeyPair().Create(ctx, spiderlib.KeyPairReqInfo{IId: spiderlib.IID{NameId: name}})
		if err == nil && kp.PrivateKey == "" {
			err = errors.New("private key not returned")
		}
		return err
	}); err != nil {
		return true
	}
	f := step("KeyPair.Get", func() error { _, err := cli.KeyPair().Get(ctx, kp.IId); return err }) != nil
	f = step("KeyPair.Delete", func() error { _, err := cli.KeyPair().Delete(ctx, kp.IId); return err }) != nil || f
	return f
}

func resolveImage(ctx context.Context, cli *spiderlib.Client, image string) (spiderlib.IID, error) {
	if !strings.HasPrefix(image, "__prefix:") {
		return spiderlib.IID{NameId: image, SystemId: image}, nil
	}
	prefix := strings.TrimPrefix(image, "__prefix:")
	imgs, err := cli.Image().List(ctx)
	if err != nil {
		return spiderlib.IID{}, err
	}
	for _, i := range imgs {
		if strings.HasPrefix(i.IId.NameId, prefix) {
			return i.IId, nil
		}
	}
	return spiderlib.IID{}, fmt.Errorf("no image with prefix %s", prefix)
}

func phaseVM(ctx context.Context, cli *spiderlib.Client, c conf, csp string) bool {
	tag := fmt.Sprintf("slv%d", time.Now().Unix()%100000)
	noSG := c.provider == "KT" || c.provider == "KTCLASSIC"
	noVPC := c.provider == "KTCLASSIC" // VPC is emulated; KT Classic VMs need no VPC
	usePubKey := c.provider == "GCP"
	var (
		vpc      spiderlib.VPCInfo
		sg       spiderlib.SecurityInfo
		kp       spiderlib.KeyPairInfo
		vm       spiderlib.VMInfo
		signer   ssh.Signer
		pubKey   string
		failed   bool
		haveVPC  bool
		haveSG   bool
		haveKP   bool
		haveVM   bool
		imageIID spiderlib.IID
		subnet   spiderlib.IID
	)

	// ---- cleanup always runs
	defer func() {
		fmt.Println("  -- cleanup")
		if haveVM {
			step("VM.Terminate", func() error {
				return retry(ctx, func() error { _, err := cli.VM().Terminate(ctx, vm.IId); return err })
			}) // retried: e.g. "vm is deploying"
			step("wait VM gone", func() error { return waitGone(ctx, cli, vm.IId) })
		}
		if haveKP {
			step("KeyPair.Delete", func() error {
				return retry(ctx, func() error { _, err := cli.KeyPair().Delete(ctx, kp.IId); return err })
			})
		}
		if haveSG {
			step("SecurityGroup.Delete", func() error {
				return retry(ctx, func() error { _, err := cli.SecurityGroup().Delete(ctx, sg.IId); return err })
			})
		}
		if haveVPC {
			step("VPC.Delete", func() error { return retry(ctx, func() error { _, err := cli.VPC().Delete(ctx, vpc.IId); return err }) })
		}
		phaseCleanup(ctx, cli) // leftovers of partial failures
	}()

	if err := step("resolve image", func() (err error) { imageIID, err = resolveImage(ctx, cli, c.image); return err }); err != nil {
		return true
	}
	if noVPC {
		fmt.Println("  VPC.Create                         skipped (emulated on this CSP)")
	} else if err := step("VPC.Create", func() (err error) {
		vpc, err = cli.VPC().Create(ctx, spiderlib.VPCReqInfo{IId: spiderlib.IID{NameId: tag + "-vpc"}, IPv4_CIDR: "10.77.0.0/16",
			SubnetInfoList: []spiderlib.SubnetInfo{{IId: spiderlib.IID{NameId: tag + "-sn"}, IPv4_CIDR: "10.77.1.0/24", Zone: c.zone}}})
		return err
	}); err != nil {
		return true
	} else {
		haveVPC = true
		// pick our subnet by name: single-VPC CSPs (KT) return every subnet of the account VPC
		for _, sn := range vpc.SubnetInfoList {
			if sn.IId.NameId == tag+"-sn" {
				subnet = sn.IId
			}
		}
		fmt.Printf("    vpc=%v subnet=%v\n", vpc.IId, subnet)
	}
	if !noSG {
		if err := step("SecurityGroup.Create (tcp/22)", func() (err error) {
			sg, err = cli.SecurityGroup().Create(ctx, spiderlib.SecurityReqInfo{IId: spiderlib.IID{NameId: tag + "-sg"}, VpcIID: vpc.IId,
				SecurityRules: &[]spiderlib.SecurityRuleInfo{
					{Direction: "inbound", IPProtocol: "TCP", FromPort: "22", ToPort: "22", CIDR: "0.0.0.0/0"},
				}})
			return err
		}); err != nil {
			return true
		}
		haveSG = true
	}
	if usePubKey {
		pub, priv, _ := ed25519.GenerateKey(rand.Reader)
		sshPub, _ := ssh.NewPublicKey(pub)
		pubKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
		signer, _ = ssh.NewSignerFromKey(priv)
	} else {
		if err := step("KeyPair.Create", func() (err error) {
			kp, err = cli.KeyPair().Create(ctx, spiderlib.KeyPairReqInfo{IId: spiderlib.IID{NameId: tag + "kp"}})
			if err == nil && kp.PrivateKey != "" {
				signer, err = ssh.ParsePrivateKey([]byte(kp.PrivateKey))
				if err != nil {
					err = fmt.Errorf("parse private key: %w", err)
				}
			}
			return err
		}); err != nil {
			return true
		}
		haveKP = true
	}

	req := spiderlib.VMReqInfo{IId: spiderlib.IID{NameId: tag + "-vm"}, ImageType: "PublicImage", ImageIID: imageIID,
		VMSpecName: c.spec, KeyPairIID: kp.IId, RootDiskType: "default", RootDiskSizeGiB: "default"}
	if !noVPC {
		req.VpcIID, req.SubnetIID = vpc.IId, subnet
	}
	if !noSG {
		req.SecurityGroupIIDs = []spiderlib.IID{sg.IId}
	}
	if usePubKey {
		req.PublicKey, req.VMUserId = pubKey, "slverify"
	}
	var lastErr error
	if err := step("VM.Start (SkipDefaultUserSetup)", func() (err error) {
		vm, err = cli.VM().Start(ctx, req)
		lastErr = err
		if err == nil || vm.IId.SystemId != "" {
			haveVM = true
		}
		return err
	}); err != nil {
		// a VM may exist even on error: try to find it for cleanup
		if l, lerr := cli.VM().ListIID(ctx); lerr == nil {
			for _, i := range l {
				if i.NameId == req.IId.NameId || strings.HasPrefix(i.NameId, tag) {
					vm.IId, haveVM = *i, true
				}
			}
		}
		fmt.Printf("    full error: %v\n", lastErr)
		return true
	}
	fmt.Printf("    VM %s publicIP=%s privateIP=%s driverVMUserId=%s\n", vm.IId.SystemId, vm.PublicIP, vm.PrivateIP, vm.VMUserId)

	var info spiderlib.AccessInfo
	failed = step("VM.AccessInfo", func() (err error) {
		info, err = cli.VM().AccessInfo(ctx, vm.IId)
		if err == nil {
			fmt.Printf("    user=%q source=%s auth=%s note=%q\n", info.User, info.Source, info.AuthType, info.Note)
		}
		return err
	}) != nil

	user := info.User
	if usePubKey {
		user = "slverify"
	}
	switch {
	case noSG:
		fmt.Println("    (no Public IP by design: SSH check skipped)")
	case info.AuthType == "password":
		fmt.Println("    (password-based login: SSH key check skipped)")
	case vm.PublicIP == "" || user == "":
		fmt.Println("    (no public IP or user: SSH check skipped)")
		failed = true
	default:
		failed = step("SSH as native account ("+user+")", func() error {
			out, err := sshRun(ctx, vm.PublicIP, user, signer, "whoami; id cb-user >/dev/null 2>&1 && echo CBUSER_EXISTS || echo NO_CBUSER")
			if err != nil {
				// find the real account to correct the account table
				for _, cand := range []string{"ubuntu", "root", "ec2-user", "rocky", "cloud-user", "centos"} {
					if cand == user {
						continue
					}
					if o, e := sshRunOnce(vm.PublicIP, cand, signer, "whoami"); e == nil {
						return fmt.Errorf("AccessInfo said %q but the native account is %q (%s)", user, cand, strings.TrimSpace(o))
					}
				}
				return err
			}
			fmt.Printf("    ssh output: %s\n", strings.ReplaceAll(strings.TrimSpace(out), "\n", " | "))
			if !strings.Contains(out, user) {
				return fmt.Errorf("whoami mismatch")
			}
			if strings.Contains(out, "CBUSER_EXISTS") && user != "cb-user" { // Azure: cb-user is the native osProfile admin
				return fmt.Errorf("cb-user exists: Spider script was injected")
			}
			return nil
		}) != nil || failed
	}
	return failed
}

func sshRun(ctx context.Context, ip, user string, signer ssh.Signer, cmd string) (string, error) {
	cfg := &ssh.ClientConfig{User: user, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 15 * time.Second}
	var last error
	authFails := 0
	for i := 0; i < 30; i++ { // up to ~7.5 min for boot / cloud-init
		conn, err := net.DialTimeout("tcp", ip+":22", 10*time.Second)
		if err == nil {
			c, chans, reqs, err2 := ssh.NewClientConn(conn, ip+":22", cfg)
			if err2 == nil {
				client := ssh.NewClient(c, chans, reqs)
				s, err3 := client.NewSession()
				if err3 == nil {
					out, err4 := s.CombinedOutput(cmd)
					client.Close()
					return string(out), err4
				}
				client.Close()
				err = err3
			} else {
				conn.Close()
				err = err2
			}
		}
		last = err
		if err != nil && strings.Contains(err.Error(), "unable to authenticate") {
			authFails++
			if authFails >= 4 { // sshd is up and rejects this account: stop waiting
				return "", err
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(15 * time.Second):
		}
	}
	return "", last
}

func waitGone(ctx context.Context, cli *spiderlib.Client, iid spiderlib.IID) error {
	for i := 0; i < 60; i++ {
		st, err := cli.VM().Status(ctx, iid)
		if err != nil || st == "Terminated" || st == "NotExist" {
			return nil
		}
		time.Sleep(10 * time.Second)
	}
	return errors.New("VM still exists after 10 min")
}

func retry(ctx context.Context, f func() error) error {
	var err error
	for i := 0; i < 18; i++ { // up to 3 min
		if err = f(); err == nil {
			return nil
		}
		time.Sleep(10 * time.Second)
	}
	return err
}

// phaseCleanup deletes every verifier resource (names starting with "slv").
func phaseCleanup(ctx context.Context, cli *spiderlib.Client) bool {
	isMine := func(n string) bool { return strings.HasPrefix(strings.ToLower(n), "slv") }
	f := false
	if l, err := cli.VM().ListIID(ctx); err == nil {
		for _, i := range l {
			if isMine(i.NameId) {
				iid := *i
				step("VM.Terminate "+iid.NameId, func() error { return retry(ctx, func() error { _, err := cli.VM().Terminate(ctx, iid); return err }) })
				step("wait VM gone", func() error { return waitGone(ctx, cli, iid) })
			}
		}
	}
	if l, err := cli.SecurityGroup().List(ctx); err == nil {
		for _, i := range l {
			if isMine(i.IId.NameId) {
				iid := i.IId
				f = step("SecurityGroup.Delete "+iid.NameId, func() error {
					return retry(ctx, func() error { _, err := cli.SecurityGroup().Delete(ctx, iid); return err })
				}) != nil || f
			}
		}
	}
	if l, err := cli.KeyPair().ListIID(ctx); err == nil {
		for _, i := range l {
			if isMine(i.NameId) {
				iid := *i
				f = step("KeyPair.Delete "+iid.NameId, func() error { _, err := cli.KeyPair().Delete(ctx, iid); return err }) != nil || f
			}
		}
	}
	if l, err := cli.VPC().List(ctx); err == nil {
		for _, i := range l {
			// single-VPC CSPs (e.g. KT) create "VPCs" as subnets of the account VPC
			for _, sn := range i.SubnetInfoList {
				if isMine(sn.IId.NameId) && !isMine(i.IId.NameId) {
					vpcIID, snIID := i.IId, sn.IId
					f = step("VPC.RemoveSubnet "+snIID.NameId+" ("+sn.IPv4_CIDR+")", func() error {
						return retry(ctx, func() error { _, err := cli.VPC().RemoveSubnet(ctx, vpcIID, snIID); return err })
					}) != nil || f
				}
			}
			if isMine(i.IId.NameId) {
				iid := i.IId
				f = step("VPC.Delete "+iid.NameId, func() error { return retry(ctx, func() error { _, err := cli.VPC().Delete(ctx, iid); return err }) }) != nil || f
			}
		}
	}
	fmt.Println("  cleanup scan done")
	return f
}

func sshRunOnce(ip, user string, signer ssh.Signer, cmd string) (string, error) {
	cfg := &ssh.ClientConfig{User: user, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 15 * time.Second}
	c, err := ssh.Dial("tcp", ip+":22", cfg)
	if err != nil {
		return "", err
	}
	defer c.Close()
	sess, err := c.NewSession()
	if err != nil {
		return "", err
	}
	out, err := sess.CombinedOutput(cmd)
	return string(out), err
}

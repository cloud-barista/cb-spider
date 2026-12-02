# VM access

SpiderLib does not run CB-Spider common-runtime's default user-setup script. The driver configures
the **CSP-native account** and injects its key pair (or public key) through the CSP's native
mechanism. A native account may still be named `cb-user` (Azure uses that name in `osProfile`).
Your `UserData`, if any, is passed to the CSP as-is.

## Starting a VM

```go
vm, err := cli.VM().Start(ctx, spiderlib.VMReqInfo{
	IId:        spiderlib.IID{NameId: "vm-01"},
	ImageIID:   spiderlib.IID{SystemId: imageID},
	VMSpecName: "t3.small",
	VpcIID:     vpc.IId, SubnetIID: vpc.SubnetInfoList[0].IId,
	SecurityGroupIIDs: []spiderlib.IID{sg.IId},
	KeyPairIID: kp.IId,
})
info, err := cli.VM().AccessInfo(ctx, vm.IId)
// ssh -i key.pem <info.User>@<info.PublicIP>
```

Provider rules:

| Provider | Key | Notes |
|---|---|---|
| AWS, Azure, Alibaba, Tencent, IBM, OpenStack, NHN, NCP | `KeyPairIID` (CSP-native key pair) | |
| GCP | `PublicKey` + `VMUserId` | no native key pair; the guest agent creates `VMUserId` from the ssh-keys metadata |
| Oracle | `PublicKey` | no native key pair; injected through `ssh_authorized_keys` |
| KT, KT Classic | `KeyPairIID` | created **without security groups and without a Public IP** (both emulated by CB-Spider with a local store); expose the VM with the CSP's own Public IP / firewall features. KT Classic VPCs are emulated too: leave `VpcIID` / `SubnetIID` empty |

## AccessInfo

`VM.AccessInfo` derives the login account; nothing is stored. `Source` tells how it was derived:

| Source | Providers | Account (Linux) |
|---|---|---|
| `csp-default` | Alibaba, NCP, KT, KT Classic | `root` (NCP: password from `getRootPassword`, decrypted with the login key) |
| `image-inferred` | AWS, OpenStack, NHN, Tencent, Oracle, IBM | from the image name / distribution, e.g. Ubuntu → `ubuntu` (also on IBM), Amazon Linux → `ec2-user`, Oracle Linux → `opc` |
| `driver` | Azure | the account the driver sets in `osProfile` |
| `request` | GCP | `AccessInfo.User` is empty; use the `VMUserId` passed to `Start` |

For GCP, SpiderLib cannot infer the request-supplied username from the VM returned by the driver.
`AccessInfo` reports `SourceRequest` and explains this in `Note`, but does not populate `User`.

Windows VMs generally report `Administrator` with a note on how to obtain the password (AWS
`GetPasswordData`, NCP `getRootPassword`, or the `VMUserPasswd` passed to `Start`). Azure reports
the account configured by its driver, while GCP reports an unknown Windows account; use GCP's
native password reset flow.

The account tables are a **draft** to be verified per CSP. They are SpiderLib configuration and
can be overridden:

```go
spiderlib.SetImageAccountRules("OPENSTACK", []spiderlib.AccountRule{{Match: "centos", User: "cloud-user"}})
spiderlib.SetDefaultAccount("IBM", "root")
```

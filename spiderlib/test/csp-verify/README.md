# csp-verify: SpiderLib on real CSPs

`csp-verify` exercises SpiderLib against real CSP accounts, the way a user program does: it is a
Go program that imports only SpiderLib's public API (`spiderlib` + `spiderlib/provider/all`).

> It creates real resources (a small VM for a few minutes) and may incur charges.
> Resources use the `slv...` prefix. Cleanup is attempted on exit and can also be run separately;
> cleanup targets every matching resource it finds in the configured account and region, including
> resources from earlier runs. Verify the CSP account if cleanup fails or the process is interrupted.

## Files

| File | Content |
|---|---|
| `main.go` | the verifier: phases below |
| `conf.go` | per-CSP region, zone, Linux image and VM spec — adjust to your accounts |
| `run.sh` | loads a credential file into the verifier's environment and runs it |

## Credentials

`run.sh` sources `$CRED_DIR/.<csp>-credential` (default `CRED_DIR=~/.cb-spider`) in a subshell and
passes the values as `SL_*` environment variables to the verifier process only. Nothing is
written or printed. The files use the CB-Spider test format (`aws_access_key_id="..."`, ...).

## Usage

```sh
spiderlib/test/csp-verify/run.sh <csp> <phase> [flags]
#   csp:   aws azure gcp alibaba tencent ibm openstack ncp nhn kt ktclassic
#   phase: read | keypair | vm | cleanup | images

spiderlib/test/csp-verify/run.sh aws read
spiderlib/test/csp-verify/run.sh ktclassic images -all
```

| Phase | What it checks | Creates resources |
|---|---|---|
| `read` | connect, `VPC().List`, `VMSpec().Get`, `Image().Get` | no |
| `keypair` | `KeyPair().Create` without a local store (private key returned once), `Get`, `Delete` | key pair, deleted |
| `vm` | VPC → security group (tcp/22) → key pair (GCP: in-memory ed25519 `PublicKey`) → `VM().Start` (`SkipDefaultUserSetup`) → `VM().AccessInfo` → SSH check where configured: `whoami` must match and no Spider-injected `cb-user` may exist (Azure's `cb-user` is its native `osProfile` admin) → cleanup attempt | yes; cleanup is best-effort |
| `cleanup` | attempts to find and delete `slv...` VMs, security groups, key pairs and VPCs left by an interrupted run | — |
| `images` | lists Ubuntu images (`-all`: every image), to pick `conf.go` values | no |

Provider rules applied by `vm`: KT / KT Classic run without security groups and Public IP (no SSH
check); KT Classic also without a VPC; NCP reports password authentication (login check skipped).
When the SSH login fails, the verifier tries common accounts and reports the real one, so the
`AccessInfo` account tables can be corrected.

## Results (2026-12-02)

On the latest run, all 11 CSPs passed `read` and `vm`; the separate `keypair` phase passed on NCP
and KT. A passing phase result does not prove cleanup succeeded: cleanup runs in a deferred function,
and its errors are not included in the process exit status. The latest run's summary did not retain
the cleanup output, so it does not independently confirm that no resources remain.

The `vm` phase creates its own key: a CSP-native key pair with `KeyPair().Create` (the private key
is kept in memory only), or for GCP an in-memory ed25519 key passed as `VMReqInfo.PublicKey`. The
GCP verifier uses the request's `VMUserId` for SSH because `AccessInfo.User` is empty. KT and KT
Classic have no public IP, and NCP reports password authentication, so those providers do not run
the SSH-key login check. The separate `keypair` phase (create / get / delete only) was run on NCP
and KT, whose drivers were changed to skip the local key store.

| CSP | read | `keypair` phase | vm: key used | vm | Access check |
|---|---|---|---|---|---|
| AWS | ✓ | | native key pair | ✓ | `ubuntu` |
| Azure | ✓ | | native key pair | ✓ | `cb-user` (osProfile admin set natively, no script) |
| GCP | ✓ | | `PublicKey` (ed25519) | ✓ | SSH `whoami`: `slverify` (request `VMUserId`) |
| Alibaba | ✓ | | native key pair | ✓ | `root` |
| Tencent | ✓ | | native key pair | ✓ | `ubuntu` |
| IBM | ✓ | | native key pair | ✓ | `ubuntu` (table corrected from `root`) |
| OpenStack | ✓ | | native key pair | ✓ | `ubuntu` |
| NCP | ✓ | ✓ | native login key (`CreateLoginKey`; decrypts the root password, not an SSH key) | ✓ | `AccessInfo` reports `root`; password login not tested |
| NHN | ✓ | | native key pair | ✓ | `ubuntu` |
| KT | ✓ | ✓ | native key pair (injected via `KeyName`; not SSH-tested) | ✓ | no Public IP; SSH not tested |
| KT Classic | ✓ | | native key pair | ✓ | no Public IP; SSH not tested; Rocky 8.10 image |

Notes from the run:

- Single-VPC CSPs (KT) return every subnet of the account VPC from `VPC().Create`: pick your
  subnet by `NameId`. KT's `DeleteVPC` reports success but leaves the subnets: remove them with
  `VPC().RemoveSubnet` (`cleanup` does).
- KT soft-deletes a terminated VM: its root volume (`Auto_Created_Booting_Disk`) stays `Attached`
  to the deleted server, and KT refuses to delete it. KT reclaims it by itself, about 8 to 25 hours
  later (observed 2026-11-29/30). A leftover KT boot disk after `cleanup` is not an orphan: check
  again after a day.
- Do not add a default outbound "allow all" rule: AWS, GCP and Alibaba add it themselves and
  reject a duplicate.
- Tencent key pair names may not contain `-`.
- NHN needs the Identity v2 endpoint (`.../v2.0`); with the v3 endpoint the catalog has no
  `volumev2`, which the driver requires.

Findings that changed SpiderLib are recorded in [PLAN.md](../../PLAN.md).

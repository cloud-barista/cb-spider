# SpiderLib Development Plan

SpiderLib is the Go library (import-style) form of CB-Spider. Users import it into
their own projects instead of running a Spider server.

- Status: P1 MVP implemented; P0 verification and P2 checks remain in progress (2026-12-02)
- Location: `./spiderlib` — a sub-package of the root `github.com/cloud-barista/cb-spider`
  module (**no separate go.mod**)
- Naming: SpiderLib, alongside SpiderLet and SpiderWatch
- Build mode: **static only**. SpiderLib does not support the dynamic (plugin, `-tags dyna`)
  mode; drivers are linked statically through `spiderlib/provider/<csp>` imports. The REST
  server's dynamic mode is unaffected and must keep working (regression gate §6).

## 1. Principles

1. **CSP transparency** — every resource value returned is the CSP response as-is.
   `SystemId` is the CSP-native ID; `NameId` is only what the CSP itself holds (name/tag).
2. **Library only, no resource state** — no MetaDB, local file, or in-memory store is used
   for resource management. A CSP feature that needs one is **excluded**
   (`ErrNotSupportedInLibrary`, exposed through capability), not emulated.
3. **Local config is allowed** — only SpiderLib's own settings may live locally
   (CloudOS meta, image→account rules, log settings). Embedded defaults, local override.
4. **Native VM accounts** — SpiderLib never injects Spider scripts or accounts (no cb-user
   cloud-init). It uses the CSP-native account and returns the real access account/info.
   User `UserData` is passed to the CSP untouched.
5. **No impact on the REST API** — `./spiderlib` is additive; the REST server never imports
   it. Changes outside `./spiderlib` are behavior-preserving refactors only, verified by the
   regression gate (§6).

## 2. Findings (verified 2026-12-02)

| # | Issue | Evidence | Plan |
|---|---|---|---|
| B1 | Alibaba driver does not build for external importers | `go.mod` `replace ecs-20140526/v4 => v4.0.1` is ignored by consumers, who get v4.24.17 → type error in `AlibabaDriver.go` | require v4.0.1, drop replace (server module list unchanged: 558 = 558) |
| B2 | Importing a driver can kill the process | `info-store` `init()` → `mkdir $CBSPIDER_ROOT/meta_db`, Fatal if unset; reached via `cloud-driver/common` | SpiderLib must not link `info-store` at all |
| B3 | Hidden resource state in drivers | DB key store: GCP, Oracle (KeyPair fully emulated), NCP/KT/KTClassic (private key kept). KT SG/NLB in DB. KTClassic VPC/SG as local JSON | split `cloud-driver/common`; store behind interface; library registers none → feature excluded |
| B4 | Runtime file reads | cloud-init templates, `cloudos_meta.yaml` under `$CBSPIDER_ROOT` | cloud-init: server only (principle 4). CloudOS meta: `go:embed` + override |
| B5 | Log side effect | cb-log creates `./log/cblogs.log` | logger injection; library default writes no files |
| B6 | No `context.Context` in handler interfaces | e.g. `VPCHandler.ListVPC()` | step 1: ctx at SpiderLib wrapper; step 2: separate RFC |
| B7 | Binary size | mock only 4.4 MB vs +AWS+GCP 66 MB | per-provider import (`spiderlib/provider/<csp>`) |
| B8 | S3 exists only in common-runtime | `S3Manager.go` | out of v0 scope |
| B9 | `ConnectCloudByProvider` is not usable | it calls `dim.ListCloudDriverByProvider()` (MetaDB) and links info-store | SpiderLib implements its own provider registry |
| — | Dead code | `.pem` key-file code in AWS/Alibaba/Tencent/GCP is commented out (issue #480) | delete in P0 |
| — | `VMUserId` hard-coded `"cb-user"` | most drivers | SpiderLib `AccessInfo` (§4) |

## 3. Library-mode support scope (draft)

| CSP | Excluded in SpiderLib | Notes |
|---|---|---|
| GCP, Oracle | KeyPair resource | VM via the additive `VMReqInfo.PublicKey` (decided 2026-12-02; GCP also uses `VMUserId` for the ssh-keys account) |
| NCP, KT, KTClassic | — (KeyPair via CSP-native API; private key returned once at create) | DB key read was only for cb-user injection → skipped when `SkipDefaultUserSetup` is set |
| KT | SecurityGroup, NLB (emulated) | VM created **without SGs and Public IP** (the VM-PublicIP link lives only in the local store); expose with KT-native Public IP / firewall |
| KTClassic | VPC, SecurityGroup (emulated) | VM created **without SGs and Public IP** (SG rules live in local files); VM metadata is kept in CSP-native tags |
| NHN, KT, KTClassic | — | `os.Mkdir` purpose to be checked in P0 |
| Windows (all) | where no CSP-native password mechanism exists | Azure/NHN: create param; AWS: `GetPasswordData`; NCP: `GetRootPassword` (user's private key, not stored) |

## 4. VM access (native accounts)

| Type | CSP | Account | Source |
|---|---|---|---|
| From CSP API | Azure | `adminUsername` | `osProfile` |
| | GCP | user in `ssh-keys` metadata | instance metadata |
| CSP-fixed | Alibaba, IBM, NCP, KT, KTClassic | usually `root` | CSP policy |
| Image-dependent | AWS, OpenStack, NHN, Tencent, Oracle | `ubuntu`, `ec2-user`, `rocky`, `opc`, ... | image OS + rule table (local config), marked as inferred |

Account values are a draft and must be verified per CSP in P0.

```go
type AccessInfo struct {
    User        string // real native account
    AccessPoint string // IP:Port
    AuthType    string // "ssh-key" | "password"
    Source      string // "csp-api" | "csp-fixed" | "image-inferred"
    PasswordHow string // how to obtain a password (Windows, NCP)
}
```

Driver change (revised 2026-12-02): **no separate mode** — reuse the existing `UserData`
path (the one upper projects such as Tumblebug use to replace the cb-user script) and add one
field to the driver struct `cres.VMReqInfo`:

- `SkipDefaultUserSetup bool` — when true the driver injects no CB-Spider script (no cb-user
  template, no Windows password script) and passes `UserData` as-is (may be empty).
  The REST request struct is separate and copies fields one by one, so the field is not
  exposed over REST: Tumblebug and other REST users always get `false` = today's behavior.
  Only SpiderLib sets it.
- Per driver: (1) read the cloud-init template / DB key only when the template is actually
  used (UserData empty and not skipped) — behavior-preserving for the server;
  (2) with the skip flag, rely on CSP-native key injection (`KeyName`, `key_name`, ...);
  (3) verify on real CSPs that the native key reaches the image's default account.
- `VMUserId` transparency is handled in SpiderLib, not in drivers' Get/List (they cannot know
  how a VM was created): SpiderLib's `AccessInfo` derives the native account (§4 table) and
  marks its source.
- SpiderLib enables `VM.Start` per provider once that driver's skip path is done and verified.

## 5. API and layout

```go
import (
    "github.com/cloud-barista/cb-spider/spiderlib"
    _ "github.com/cloud-barista/cb-spider/spiderlib/provider/aws"
)

cli, err := spiderlib.New(ctx, "AWS",
    spiderlib.WithCredential(cred),
    spiderlib.WithRegion("ap-northeast-2", "ap-northeast-2a"),
    spiderlib.WithLogger(slog.Default()),
    spiderlib.WithConfigDir("~/.spiderlib"), // optional config override
)
defer cli.Close()
vpcs, err := cli.VPC().List(ctx)
info, err := cli.VM().AccessInfo(ctx, vmIID)
```

```
spiderlib/
  doc.go  client.go  options.go  registry.go  errors.go  capability.go
  types.go                 aliases of cres.* types (no copies, no drift)
  vpc.go sg.go keypair.go vm.go disk.go ...   ctx wrappers
  provider/<csp>/          init() registers the driver; provider/all for convenience
  example_test.go          Example_* on the mock driver, run by go test
  examples/  docs/
```

- Distribution: Go module (source). Binary Go libraries are not possible (Go plugin is impractical);
  a `c-shared` C API for other languages is a P4+ option.
- Docs: godoc → pkg.go.dev. Field descriptions have a single source: the existing
  `description`/`example` struct tags (read by both swag and pkg.go.dev). Add only type-level
  comments. SpiderLib-specific semantics go in `spiderlib/doc.go` and `docs/` only.

## 6. Regression gate (every change outside ./spiderlib)

1. module list diff = 0 (`go list -m all`), unless the change is the dependency fix itself
2. `go build ./...`, `make` (static), `make dyna`
3. existing tests, and mock-based REST scenarios under `test/`
4. CSP-dependent changes (cloud-init, KeyPair paths) verified by the team on real accounts

## 7. Phases

Phase-level `✔` means the listed work is complete; `✔` next to an individual item marks only
that item. Implementation completion does not imply that the regression gate or all real-CSP
verification has passed.

| Phase | Work |
|---|---|
| **P0** | **Implementation largely complete; verification in progress.** B1 dependency fix ✔; `common.KeyStore` and KT `info_manager/store` interfaces ✔, with server-only MetaDB implementations registered by `clouddriverhandler`; all 12 CSP drivers and mock are free of the info-store dependency. KTClassic's local VPC/SG handlers are not exposed by SpiderLib. `SkipDefaultUserSetup` and native key paths ✔ for the drivers that need changes; Azure uses native `osProfile` without a skip branch. NCP registers raw `UserData` as an init script; NCP/KT/KTClassic tolerate an unregistered KeyStore. GCP/Oracle accept `VMReqInfo.PublicKey`; KT/KTClassic reject emulated SGs and Public IP. `VM.Start` is enabled for 12 CSPs + mock. Embedded CloudOS meta ✔; logger injection ✔; dead `.pem` code removed ✔; generated library support table ✔. Real-CSP results and gaps are in §8; Oracle, some login paths, and the full regression gate remain unverified. A read-only filesystem test is still pending in P2. |
| **P0 (log)** | ✔ B5: `call-log.InitWithoutConfig()` added (call-log used to `log.Fatalf` on the first CSP call when `$CBSPIDER_ROOT` is unset); SpiderLib initializes call-log and the cb-log singleton at package init with no file hooks; `spiderlib.SetLogger(*slog.Logger)` routes driver logs |
| **P1** ✔ | **MVP implementation complete:** `doc.go`, `New`/options/registry, 12 CSP provider packages + mock and `provider/all`, aliases, errors, ctx wrapper, `Native()`, and VPC/SG/KeyPair/VM/Disk/Image/VMSpec/RegionZone clients. `VM.Start`, `AccessInfo`, mock examples and lifecycle tests, no-file/dependency guards, and store-error mapping are implemented. Account tables and real-CSP verification remain subject to §8 and §9. |
| **P2** | **In progress:** CI has tests, external-consumer build, MetaDB/gorm/store dependency guards, binary size reporting, and static/dynamic server builds. The external consumer checks that no files are written in a writable directory with `CBSPIDER_ROOT` unset. Still needed: a read-only filesystem run, UserData pass-through test, `apidiff`, and an explicit SQLite dependency guard. The complete §6 regression gate has not been verified. |
| **P3** | **Documentation implemented:** `README.md`, `doc.go`, examples, `docs/concepts.md`, `docs/access.md`, `docs/security.md`, generated `docs/capability.md`, and the root README link; CI checks the capability table. Publication on pkg.go.dev remains unverified. |
| **P4** | **Partially started:** `ValidateCredential` exists; remaining handlers and stateless helpers (including waiters), Stateless REST on top of spiderlib, ctx RFC, and C API option remain. |
| **P5** | pilot in an upstream Cloud-Barista project |

Work split: Claude drafts code; the team runs real-CSP verification and reviews.

## 8. Real CSP verification (2026-12-02)

`spiderlib/test/csp-verify` (see its README): 11 CSPs (Oracle excluded) passed the `read` and `vm`
phases. SSH login was not tested on KT or KT Classic (no Public IP), and NCP password login was
not tested. The separate `keypair` phase passed on NCP and KT. Cleanup is best-effort; the latest
run's retained summary does not independently confirm that no resources remain.

Changes made because of the run:
- SpiderLib: GCP `PrivateKey` with literal `\n` normalized; KT Classic VPC and KT/KT Classic
  security groups return `ErrNotSupportedInLibrary` (VPC list used to leak a local-file error);
  `VM.Start` normalizes `RootDiskType`/`RootDiskSize` like common-runtime (`default` broke AWS and
  NCP); IBM account table corrected (`ubuntu`).
- Drivers (skip path only, server path unchanged): KT Classic drops empty-valued tags; KT skips the
  SG/PublicIP mapping when there is nothing to map.

Pre-existing driver issues found (affect the REST server too; not fixed):
- KT `DeleteVPC` returns success but leaves the subnets of the account VPC.
- KT Classic: with `AssignPublicIP=false` the empty `vmPublicIpId` tag is likely rejected the same way.
- NHN `KeyPairHandler` prints a debug struct to stdout.
- NHN driver requires the Identity v2 endpoint (catalog of v3 has no `volumev2`).

## 9. Open decisions

- Final per-CSP native account table and Windows password paths

# SpiderLib

SpiderLib is the Go library form of [CB-Spider](../README.md): it controls multi-cloud
infrastructure through CB-Spider's cloud drivers **directly from your program**, with no Spider
server, no MetaDB and no local files.

```go
import (
	"github.com/cloud-barista/cb-spider/spiderlib"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/aws" // link only the CSPs you use
)

cli, err := spiderlib.New(ctx, "AWS",
	spiderlib.WithCredential(spiderlib.Credential{ClientId: id, ClientSecret: secret}),
	spiderlib.WithRegion("ap-northeast-2", "ap-northeast-2a"),
)
if err != nil {
	return err
}
defer cli.Close()

vpcs, err := cli.VPC().List(ctx)
```

> Status: experimental (v0). The API may change until v1.0.
> Drivers' library-mode paths still need verification on real CSP accounts.

## Why SpiderLib

| | CB-Spider server (REST) | SpiderLib |
|---|---|---|
| Deployment | run and operate a Spider server | `go get`, link into your program |
| Resource state | MetaDB (NameId ↔ SystemId mapping, connection configs) | none: every call goes to the CSP |
| What you see | Spider's view of resources | the CSP's view, as-is |
| VM login account | `cb-user` created by Spider's cloud-init | the CSP-native account ([access](docs/access.md)) |
| Build modes | static and dynamic (plugins) | static only |

## Principles

1. **CSP transparency** — values are the CSP response as-is; `IID.SystemId` is the CSP-native ID.
2. **Library only, no resource state** — no MetaDB, local file or in-memory store manages
   resources. A feature that would need one returns `ErrNotSupportedInLibrary`.
3. **Local configuration only** — SpiderLib's own settings (e.g. the account rules) may live
   locally; resource data never does.
4. **Native VM accounts** — no Spider scripts or accounts are injected into VMs.
5. **The REST server is not affected** — the server never links SpiderLib.

## Install

```sh
go get github.com/cloud-barista/cb-spider@latest
```

Then import `spiderlib` and the `spiderlib/provider/<csp>` packages you need. Each provider pulls
in its CSP SDK: a program importing every provider (`provider/all`) is about 370 MB, so import
only what you use.

## What is available

| Client | Operations |
|---|---|
| `VPC()` | Create, List, ListIID, Get, Delete, AddSubnet, RemoveSubnet |
| `SecurityGroup()` | Create, List, ListIID, Get, Delete, AddRules, RemoveRules |
| `KeyPair()` | Create (private key returned once, never stored), List, ListIID, Get, Delete |
| `VM()` | Start, List, ListIID, Get, ListStatus, Status, Suspend, Resume, Reboot, Terminate, AccessInfo |
| `Disk()` / `DiskInZone(zone)` | Create, List, ListIID, Get, ChangeSize, Delete, Attach, Detach |
| `Image()`, `VMSpec()`, `RegionZone()` | read the CSP catalog |
| `Native()` | the underlying driver connection, for anything not wrapped yet |

Per-provider support and library-mode limits: [docs/capability.md](docs/capability.md).

## Documentation

- [Concepts](docs/concepts.md) — library vs server, IIDs, errors, context, logging
- [Capabilities](docs/capability.md) — generated from the drivers
- [VM access](docs/access.md) — native accounts per CSP, `AccessInfo`
- [Security](docs/security.md) — credentials and private keys
- [Real CSP verification](test/csp-verify/README.md) — the `csp-verify` tool and its results
- API reference: `go doc github.com/cloud-barista/cb-spider/spiderlib` or pkg.go.dev
- Development plan: [PLAN.md](PLAN.md)

## Testing

### Your code

Import `spiderlib/provider/mock` and connect to `"MOCK"` with `Credential{MockName: "..."}`: an
in-process emulator (the only component that keeps state, in memory) for unit tests and examples.

### SpiderLib itself

| Where | What | Run |
|---|---|---|
| `spiderlib/*_test.go` | unit tests, examples and principle guards (no files written, no MetaDB linked) on the mock driver | `go test ./spiderlib/...` |
| [`test/external-consumer.sh`](test/external-consumer.sh) | builds and runs SpiderLib from an external module with every provider, without `$CBSPIDER_ROOT` | `spiderlib/test/external-consumer.sh` |
| [`test/csp-verify/`](test/csp-verify/README.md) | **real CSP verification**: read and VM lifecycle on 11 CSPs; SSH account checks run where public-key SSH is configured (KT/KT Classic have no public IP; NCP password login is not tested); the separate keypair phase is reported per CSP | `spiderlib/test/csp-verify/run.sh <csp> <phase>` |
| `.github/workflows/spiderlib.yaml` | CI: the first two, plus the CB-Spider server regression (static / dynamic builds, plugins) | on pull requests |

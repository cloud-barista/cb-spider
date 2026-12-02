# Concepts

## Library mode vs the CB-Spider server

SpiderLib calls CB-Spider's **cloud drivers** (the Driver Common API: `CloudDriver`,
`CloudConnection` and the resource handlers) directly. It does not use the server's
`common-runtime`, which adds MetaDB-backed features:

| Server feature (common-runtime) | In SpiderLib |
|---|---|
| ConnectionConfig / Credential / Region registry | you pass credential and region to `spiderlib.New` |
| NameId ↔ SystemId mapping in the MetaDB | none: keep the CSP `SystemId` returned by Create |
| cb-user account injected into VMs | none: CSP-native account, see [access](access.md) |
| Request validation, waiters, resource locks | not provided (yet); the driver's own checks apply |

## IIDs

Every resource is identified by `IID{NameId, SystemId}`:

- `SystemId` is the CSP-native ID. Use it for Get / Delete / Attach.
- `NameId` is the name you request on Create; on reads it is whatever the CSP holds (name or tag).

Because nothing is stored, SpiderLib cannot translate a NameId to a SystemId for you.

## Errors

- `ErrNotSupportedInLibrary` — the feature needs CB-Spider's local store on this provider
  (e.g. GCP key pairs, KT security groups). Check with `errors.Is`.
- `ErrProviderNotRegistered` — import `spiderlib/provider/<csp>`.
- Other errors come from the driver / CSP unchanged.

## Context

Resource operations, `New`, and `ValidateCredential` accept a `context.Context`. Client metadata
and lifecycle methods such as `Provider`, `Capability`, `Native`, and `Close` do not.

The Driver Common API does not accept a context yet. If a context is cancelled during a driver
call, SpiderLib returns `ctx.Err()` to the caller, but the in-flight CSP call continues in the
background and may still change CSP state. Cancellation is not a rollback guarantee.

## Logging

By default SpiderLib discards driver logs and writes no files. Route them to `log/slog`:

```go
spiderlib.SetLogger(slog.Default())
```

Logging is process-wide: the drivers share one logger.

## Zones

Most resources are region-level. Disks are zone-level: `cli.Disk()` uses the client's zone,
`cli.DiskInZone("zone-b")` another zone of the same region.

## Build mode

SpiderLib is static only: drivers are linked through `spiderlib/provider/<csp>` imports. The
dynamic (plugin) mode remains a CB-Spider server feature.

# Security

SpiderLib stores nothing, so protecting secrets is the caller's job.

## Credentials

- Pass credentials to `spiderlib.New` from your own secret source (environment, vault, CSP
  workload identity). SpiderLib keeps them only in memory, inside the `Client`.
- Prefer least-privilege CSP accounts: only the services you call.
- `ValidateCredential(ctx, provider, cred)` checks a credential without connecting to a region.
- GCP `PrivateKey` may be given with real newlines or with literal `\n` escapes (as in JSON or
  env files); SpiderLib normalizes the latter.

## Private keys

- `KeyPair().Create` returns the private key **once**. SpiderLib does not keep a copy (the
  CB-Spider server, by contrast, may keep keys in its MetaDB for some CSPs).
- Store it in a secret store; if it is lost, delete the key pair and create a new one.
- For GCP and Oracle you generate the key pair yourself and pass only `VMReqInfo.PublicKey`.

## Logs

Driver logs are discarded unless you call `SetLogger`. Driver logs may include request details;
treat routed logs as sensitive and avoid logging at debug level in production.

## Network exposure

SpiderLib creates exactly what you request. On KT / KT Classic, VMs are created without security
groups and without a Public IP; review the CSP-native firewall before exposing them.

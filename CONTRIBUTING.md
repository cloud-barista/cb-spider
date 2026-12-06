# Contributing Guide

Welcome to CB-Spider! We're absolutely thrilled to have you here. If you're interested in contributing to this repository and becoming a part of our wonderful community, we encourage you to take a look at our incredibly helpful [Contributing Guide](https://github.com/cloud-barista/docs/blob/master/CONTRIBUTING.md).

## Continuous integration

Pull requests to `master` always report `CI Quality Gate`, including documentation-only
changes. The workflow checks formatting on changed Go lines and selects builds conservatively
from the changed files. If change detection fails, it runs the full set of checks.
SpiderLib validation also runs for relevant documentation-only pushes that do not trigger delivery.
Fork pushes use their own CI instead of the upstream-only delivery workflow.

Go lint is advisory initially. It runs `govet`, `staticcheck`, `errcheck`, and `ineffassign`
against changes where a base revision is available. To make it required after stabilization,
remove `continue-on-error: true` from the `go-lint` job in the CI workflow. Lint results and
any errors are recorded in the job summary. Unchanged standalone test programs in `test`
directories and driver `main` directories are excluded because some do not compile as Go
packages; changed directories are included and may report existing type errors.

Delivery validates the exact target commit before publishing. Repository administrators should
require `CI Quality Gate` in branch protection and separately configure any independent policy
checks. Restrict release tag creation: a tag pointing to an older commit can run that commit's
older workflow definition instead of the current delivery validation.

#!/usr/bin/env bash
# Builds and runs a program that imports SpiderLib from OUTSIDE this module, the way users do.
# Guards: the build works for an external module (no go.mod replace surprises), every provider
# links, and running needs no $CBSPIDER_ROOT and writes no files.
#
# usage: spiderlib/test/external-consumer.sh   (from anywhere; uses the repo containing this script)
set -euo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT
GOVER="$(awk '/^go /{print $2; exit}' "$REPO/go.mod")"

mkdir -p "$WORK/consumer" "$WORK/run"
cat > "$WORK/consumer/go.mod" <<MOD
module example.com/spiderlib-consumer

go ${GOVER}

require github.com/cloud-barista/cb-spider v0.0.0

replace github.com/cloud-barista/cb-spider => ${REPO}
MOD

cat > "$WORK/consumer/main.go" <<'GO'
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/cloud-barista/cb-spider/spiderlib"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/all" // every real CSP must link
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/mock"
)

func main() {
	ctx := context.Background()
	if n := len(spiderlib.Providers()); n != 13 { // 12 CSPs + mock
		fmt.Println("unexpected provider count:", n, spiderlib.Providers())
		os.Exit(1)
	}
	cli, err := spiderlib.New(ctx, "MOCK",
		spiderlib.WithCredential(spiderlib.Credential{MockName: "consumer"}),
		spiderlib.WithRegion("r1", "z1"))
	if err != nil {
		panic(err)
	}
	defer cli.Close()
	vpc, err := cli.VPC().Create(ctx, spiderlib.VPCReqInfo{IId: spiderlib.IID{NameId: "vpc"}, IPv4_CIDR: "10.0.0.0/16"})
	if err != nil {
		panic(err)
	}
	if _, err := cli.VPC().Delete(ctx, vpc.IId); err != nil {
		panic(err)
	}
	fmt.Println("external consumer OK")
}
GO

cd "$WORK/consumer"
cp "$REPO/go.sum" .
GOFLAGS=-mod=mod go mod tidy >/dev/null
go build -o "$WORK/consumer-bin" .
echo "binary size: $(du -h "$WORK/consumer-bin" | cut -f1)"

cd "$WORK/run"
env -u CBSPIDER_ROOT -u CBLOG_ROOT "$WORK/consumer-bin"
if [ -n "$(ls -A "$WORK/run")" ]; then
	echo "FAIL: files were written by SpiderLib:"; ls -laR "$WORK/run"; exit 1
fi
echo "no files written: OK"

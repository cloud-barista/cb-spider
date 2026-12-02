// Package spiderlib is the Go library form of CB-Spider: it controls multi-cloud
// infrastructure through CB-Spider's cloud drivers directly from your program, with no
// Spider server to run.
//
// # Principles
//
//   - CSP transparency: every value returned is the CSP response as-is. IID.SystemId is the
//     CSP-native ID; IID.NameId is only what the CSP itself holds (name or tag).
//   - Library only: no MetaDB, local file or in-memory store is used for resource management.
//     A CSP feature that would need one is not supported and returns an error matching
//     [ErrNotSupportedInLibrary].
//   - Only SpiderLib's own settings may live locally.
//   - Static mode only: drivers are linked by importing spiderlib/provider/<csp>.
//
// # Quickstart
//
//	import (
//		"github.com/cloud-barista/cb-spider/spiderlib"
//		_ "github.com/cloud-barista/cb-spider/spiderlib/provider/aws" // link only the CSPs you use
//	)
//
//	cli, err := spiderlib.New(ctx, "AWS",
//		spiderlib.WithCredential(spiderlib.Credential{ClientId: id, ClientSecret: secret}),
//		spiderlib.WithRegion("ap-northeast-2", "ap-northeast-2a"),
//	)
//	if err != nil { ... }
//	defer cli.Close()
//
//	vpcs, err := cli.VPC().List(ctx)
//
// # Logging
//
// By default SpiderLib writes no log files and discards driver logs. Use [SetLogger] to
// route them to a [log/slog] logger.
//
// # Context
//
// Every call takes a [context.Context]. The underlying driver calls do not accept a context
// yet, so cancellation returns ctx.Err() immediately while the in-flight CSP call finishes
// in the background.
//
// # Mock provider
//
// spiderlib/provider/mock is an in-process emulator for tests and examples. It keeps its
// fake resources in memory and is the only exception to the no-state principle.
package spiderlib

//go:generate go run ./internal/gencap docs/capability.md

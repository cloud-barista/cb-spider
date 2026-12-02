// Package driverlibs embeds CB-Spider's driver configuration files so that they are available
// without $CBSPIDER_ROOT (SpiderLib library mode). The CB-Spider server keeps reading (and
// watching) the files under $CBSPIDER_ROOT/cloud-driver-libs; the embedded copy is the same file.
//
// by CB-Spider Team, 2026.12.
package driverlibs

import _ "embed"

// CloudOSMetaYAML is cloudos_meta.yaml as built into the binary.
//
//go:embed cloudos_meta.yaml
var CloudOSMetaYAML []byte

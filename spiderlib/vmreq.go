package spiderlib

import (
	"fmt"
	"strconv"
	"strings"

	cloudos "github.com/cloud-barista/cb-spider/cloud-info-manager"
)

// normalizeRootDisk applies the same pure request translation the CB-Spider server applies
// before calling a driver (common-runtime translateRootDiskSetupInfo), using the embedded
// cloudos_meta.yaml: "" / "default" mean the CSP default, "TYPE<n>" selects the n-th root disk
// type of the provider, and a size must be a number of GB.
func normalizeRootDisk(provider string, req *VMReqInfo) error {
	switch strings.ToUpper(req.RootDiskType) {
	case "", "DEFAULT":
		req.RootDiskType = ""
	default:
		if t := strings.ToUpper(req.RootDiskType); strings.HasPrefix(t, "TYPE") {
			meta, err := cloudos.GetCloudOSMetaInfo(provider)
			if err != nil {
				return err
			}
			n, err := strconv.Atoi(strings.TrimPrefix(t, "TYPE"))
			if err != nil || n < 1 || len(meta.RootDiskType) == 0 {
				return fmt.Errorf("spiderlib: invalid RootDiskType %q", req.RootDiskType)
			}
			if n > len(meta.RootDiskType) {
				n = len(meta.RootDiskType)
			}
			req.RootDiskType = meta.RootDiskType[n-1]
		}
	}
	switch strings.ToUpper(req.RootDiskSize) {
	case "", "DEFAULT":
		req.RootDiskSize = ""
	default:
		if _, err := strconv.Atoi(req.RootDiskSize); err != nil {
			return fmt.Errorf("spiderlib: RootDiskSize %q is not a number of GB", req.RootDiskSize)
		}
	}
	return nil
}

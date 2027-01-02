package spiderlib

import (
	"fmt"
	"strconv"
	"strings"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	cloudos "github.com/cloud-barista/cb-spider/cloud-info-manager"
)

// normalizeRootDisk applies the same pure request translation the CB-Spider server applies
// before calling a driver (common-runtime translateRootDiskSetupInfo), using the embedded
// cloudos_meta.yaml: "" / "default" mean the CSP default, "TYPE<n>" selects the n-th root disk
// type of the provider, and a size must be a number of GiB. RootDiskSizeGiB is the primary field
// and RootDiskSize its legacy alias; both hold the same value afterwards.
func normalizeRootDisk(provider string, req *VMReqInfo) error {
	if err := cres.NormalizeVMRootDiskSizeRequest(req); err != nil {
		return fmt.Errorf("spiderlib: %w", err)
	}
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
	switch strings.ToUpper(req.RootDiskSizeGiB) {
	case "", "DEFAULT":
		req.RootDiskSizeGiB = ""
	default:
		if _, err := strconv.Atoi(req.RootDiskSizeGiB); err != nil {
			return fmt.Errorf("spiderlib: RootDiskSizeGiB %q is not a number of GiB", req.RootDiskSizeGiB)
		}
	}
	req.RootDiskSize = req.RootDiskSizeGiB
	return nil
}

package resources

import (
	"testing"

	"github.com/IBM/vpc-go-sdk/vpcv1"
)

func TestIbmInstanceStorageSizeGiB(t *testing.T) {
	i64 := func(v int64) *int64 { return &v }
	disks := []vpcv1.InstanceProfileDisk{
		{Quantity: &vpcv1.InstanceProfileDiskQuantityFixed{Value: i64(1)}, Size: &vpcv1.InstanceProfileDiskSizeFixed{Value: i64(75)}},
	}
	if got := ibmInstanceStorageSizeGiB(disks); got != "70" {
		t.Errorf("1 x 75 GB: got %q, want 70", got)
	}
	disks = append(disks, vpcv1.InstanceProfileDisk{
		Quantity: &vpcv1.InstanceProfileDiskQuantity{Value: i64(2)},
		Size:     &vpcv1.InstanceProfileDiskSizeRange{Default: i64(300)},
	})
	if got := ibmInstanceStorageSizeGiB(disks); got != "629" {
		t.Errorf("1 x 75 + 2 x 300 GB: got %q, want 629", got)
	}
	if got := ibmInstanceStorageSizeGiB(nil); got != "0" {
		t.Errorf("no disk: got %q, want 0", got)
	}
	if got := ibmProfileDiskValue(&vpcv1.InstanceProfileDiskSizeDependent{}); got != 0 {
		t.Errorf("dependent size: got %d, want 0", got)
	}
}

func TestImageMinRootDiskSizeGiB(t *testing.T) {
	size := int64(100)
	if got := imageMinRootDiskSizeGiB(&size); got != "100" {
		t.Errorf("got %q, want 100", got)
	}
	if got := imageMinRootDiskSizeGiB(nil); got != "0" {
		t.Errorf("nil: got %q, want 0", got)
	}
}

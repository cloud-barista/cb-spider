package commonruntime

import (
	"strings"
	"testing"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// setNameId must not stop at the first failed lookup: it fills the remaining
// names and returns all errors. The connection name matches no MetaDB record,
// so both SG lookups fail (read only; nothing is written to the MetaDB).
func TestSetNameIdContinuesAfterErrors(t *testing.T) {
	const conn = "sf07-unit-test-no-such-connection"
	vmInfo := cres.VMInfo{
		SecurityGroupIIds: []cres.IID{{SystemId: "sg-aaa"}, {SystemId: "sg-bbb"}},
		DataDiskIIDs:      []cres.IID{{SystemId: "disk-local"}}, // not found: skipped, not an error
	}
	reqInfo := cres.VMReqInfo{
		ImageType:  cres.PublicImage,
		ImageIID:   cres.IID{NameId: "img-name"},
		VpcIID:     cres.IID{NameId: "vpc-name"},
		SubnetIID:  cres.IID{NameId: "subnet-name"},
		KeyPairIID: cres.IID{NameId: "key-name"},
	}

	err := setNameId(conn, &vmInfo, &reqInfo)
	if err == nil {
		t.Fatal("setNameId returned nil, want the SG lookup errors")
	}
	for _, id := range []string{"sg-aaa", "sg-bbb"} {
		if !strings.Contains(err.Error(), id) {
			t.Errorf("error %q does not mention %s: every failed lookup must be reported", err, id)
		}
	}
	if strings.Contains(err.Error(), "disk-local") {
		t.Errorf("error %q mentions disk-local: a disk not in the MetaDB must be skipped", err)
	}

	// The steps after the failed SG lookups must still run.
	if vmInfo.KeyPairIId.NameId != "key-name" {
		t.Errorf("KeyPair NameId = %q, want %q", vmInfo.KeyPairIId.NameId, "key-name")
	}
	if vmInfo.VpcIID.NameId != "vpc-name" || vmInfo.SubnetIID.NameId != "subnet-name" || vmInfo.ImageIId.NameId != "img-name" {
		t.Errorf("VPC/Subnet/Image NameId = %q/%q/%q, want vpc-name/subnet-name/img-name",
			vmInfo.VpcIID.NameId, vmInfo.SubnetIID.NameId, vmInfo.ImageIId.NameId)
	}
	if vmInfo.ImageType != cres.PublicImage {
		t.Errorf("ImageType = %q, want %q", vmInfo.ImageType, cres.PublicImage)
	}
}

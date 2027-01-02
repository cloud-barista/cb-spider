package resources

import (
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

func TestValidateAwsRDBMSNetwork(t *testing.T) {
	valid := irs.RDBMSInfo{
		VpcIID:            irs.IID{SystemId: "vpc-1"},
		SubnetIIDs:        []irs.IID{{SystemId: "subnet-a"}, {SystemId: "subnet-b"}},
		SecurityGroupIIDs: []irs.IID{{SystemId: "sg-1"}},
	}
	if err := validateAwsRDBMSNetwork(valid); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}

	cases := map[string]func(r *irs.RDBMSInfo){
		"no vpc":          func(r *irs.RDBMSInfo) { r.VpcIID = irs.IID{} },
		"no subnet":       func(r *irs.RDBMSInfo) { r.SubnetIIDs = nil },
		"empty subnet id": func(r *irs.RDBMSInfo) { r.SubnetIIDs = []irs.IID{{SystemId: "subnet-a"}, {}} },
		"no sg":           func(r *irs.RDBMSInfo) { r.SecurityGroupIIDs = nil },
		"empty sg id":     func(r *irs.RDBMSInfo) { r.SecurityGroupIIDs = []irs.IID{{NameId: "sg-name"}} },
	}
	for name, mutate := range cases {
		req := valid
		req.SubnetIIDs = append([]irs.IID(nil), valid.SubnetIIDs...)
		req.SecurityGroupIIDs = append([]irs.IID(nil), valid.SecurityGroupIIDs...)
		mutate(&req)
		if err := validateAwsRDBMSNetwork(req); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

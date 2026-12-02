package spiderlib_test

import (
	"context"
	"fmt"

	"github.com/cloud-barista/cb-spider/spiderlib"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/mock"
)

// Connect to a provider and manage VPCs. The mock provider is used so the example runs
// anywhere; for a real CSP import its provider package and pass its credential and region.
func Example() {
	ctx := context.Background()

	cli, err := spiderlib.New(ctx, "MOCK",
		spiderlib.WithCredential(spiderlib.Credential{MockName: "example"}),
		spiderlib.WithRegion("mock-region", "mock-zone"),
	)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer cli.Close()

	vpc, err := cli.VPC().Create(ctx, spiderlib.VPCReqInfo{
		IId:       spiderlib.IID{NameId: "vpc-01"},
		IPv4_CIDR: "10.0.0.0/16",
		SubnetInfoList: []spiderlib.SubnetInfo{
			{IId: spiderlib.IID{NameId: "subnet-01"}, IPv4_CIDR: "10.0.1.0/24"},
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("created:", vpc.IId.NameId, vpc.IPv4_CIDR, len(vpc.SubnetInfoList), "subnet")

	vpcs, _ := cli.VPC().List(ctx)
	fmt.Println("listed:", len(vpcs))

	ok, _ := cli.VPC().Delete(ctx, vpc.IId)
	fmt.Println("deleted:", ok)

	// Output:
	// created: vpc-01 10.0.0.0/16 1 subnet
	// listed: 1
	// deleted: true
}

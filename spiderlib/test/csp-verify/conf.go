package main

// Per-CSP test settings: region, zone, a Linux image and a small VM spec.
// Adjust them to your accounts; images get deprecated over time.
// "__prefix:<p>" picks the first public image whose name starts with <p>.
type conf struct {
	provider, region, zone, image, spec string
}

var confs = map[string]conf{
	"aws":       {"AWS", "ap-southeast-2", "ap-southeast-2a", "ami-0131a0fdbb6fda7e6", "t2.micro"},
	"azure":     {"AZURE", "northeurope", "1", "Canonical:ubuntu-25_04-daily:minimal:25.04.202601140", "Standard_B1ls"},
	"gcp":       {"GCP", "us-central1", "us-central1-a", "https://www.googleapis.com/compute/v1/projects/ubuntu-os-cloud/global/images/ubuntu-2404-noble-amd64-v20261130", "e2-standard-2"},
	"alibaba":   {"ALIBABA", "cn-beijing", "cn-beijing-f", "__prefix:ubuntu_24_04_x64_20G_alibase_", "ecs.c9i.large"},
	"tencent":   {"TENCENT", "ap-beijing", "ap-beijing-3", "img-pi0ii46r", "S5.MEDIUM8"},
	"ibm":       {"IBM", "us-east", "us-east-1", "r014-1696a049-e959-493d-9a97-1655ef4c942e", "bx2-2x8"},
	"openstack": {"OPENSTACK", "RegionOne", "nova", "78d90dae-d21d-4606-a9dd-c1268e321864", "m1.small"},
	"ncp":       {"NCP", "KR", "KR-1", "104630229", "s2-g3"},
	"nhn":       {"NHN", "KR1", "kr-pub-a", "1cc42a4d-53da-4da9-a464-5241839b68c5", "m2.c4m8"},
	"kt":        {"KT", "KR1", "DX-M1", "1a772df6-262e-43a7-896f-98fa23d715c7", "4x8.itl"},
	"ktclassic": {"KTCLASSIC", "KOR-Central", "eceb5d65-6571-4696-875f-5a17949f3317", "ae471a7c-5bca-4982-a64c-66f0bbb03fc0", "66647084-383f-46e9-9a9f-2cc152c7e915!_disk20GB"},
}

package spiderlib

import (
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// The types below are aliases of CB-Spider's driver interface types, so SpiderLib, the
// REST server and the drivers share one definition. Field descriptions live in the
// original types' struct tags.

type (
	// Credential is the CSP credential (fields used depend on the provider).
	Credential = idrv.CredentialInfo
	// Region is the CSP region and zone.
	Region = idrv.RegionInfo
	// Capability describes what a provider's driver supports.
	Capability = idrv.DriverCapabilityInfo

	// IID identifies a resource. SystemId is the CSP-native ID; NameId is the CSP name or tag.
	IID = cres.IID
	// KeyValue is a generic key-value pair (tags, extra CSP attributes).
	KeyValue = cres.KeyValue

	// VPCReqInfo is the request to create a VPC.
	VPCReqInfo = cres.VPCReqInfo
	// VPCInfo is a VPC as returned by the CSP.
	VPCInfo = cres.VPCInfo
	// SubnetInfo is a subnet as returned by (or requested to) the CSP.
	SubnetInfo = cres.SubnetInfo

	// SecurityReqInfo is the request to create a security group.
	SecurityReqInfo = cres.SecurityReqInfo
	// SecurityInfo is a security group as returned by the CSP.
	SecurityInfo = cres.SecurityInfo
	// SecurityRuleInfo is one security group rule.
	SecurityRuleInfo = cres.SecurityRuleInfo

	// KeyPairReqInfo is the request to create a key pair.
	KeyPairReqInfo = cres.KeyPairReqInfo
	// KeyPairInfo is a key pair as returned by the CSP.
	KeyPairInfo = cres.KeyPairInfo

	// VMReqInfo is the request to create a VM.
	VMReqInfo = cres.VMReqInfo
	// VMInfo is a VM as returned by the CSP.
	VMInfo = cres.VMInfo
	// VMStatus is a VM status (Running, Suspended, ...).
	VMStatus = cres.VMStatus
	// VMStatusInfo is a VM's IID with its status.
	VMStatusInfo = cres.VMStatusInfo

	// DiskInfo is a disk as returned by (or requested to) the CSP.
	DiskInfo = cres.DiskInfo

	// ImageInfo is a public VM image.
	ImageInfo = cres.ImageInfo
	// VMSpecInfo is a VM spec (instance type).
	VMSpecInfo = cres.VMSpecInfo
	// RegionZoneInfo is a region with its zones.
	RegionZoneInfo = cres.RegionZoneInfo
)

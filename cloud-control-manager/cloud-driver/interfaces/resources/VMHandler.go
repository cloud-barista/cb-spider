// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by CB-Spider Team, 2020.04.
// by CB-Spider Team, 2019.06.

package resources

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// VMNICInfo represents a NIC as attached to a specific VM, including device-level context.
type VMNICInfo struct {
	IId         IID    `json:"IId"`                   // {NameId: Spider NIC name or CSP ID, SystemId: CSP NIC ID}
	DeviceIndex int    `json:"DeviceIndex"`            // Attachment order: 0=eth0 (primary), 1=eth1, ...

	PrivateIPs []string `json:"PrivateIPs,omitempty"` // All private IPs on this NIC (primary first, then secondary)
	PublicIPs  []string `json:"PublicIPs,omitempty"`  // All public IPs on this NIC (1:1 NAT per private IP)

	MACAddress string `json:"MACAddress,omitempty"`   // Hardware MAC address
	SubnetIID  IID    `json:"SubnetIID,omitempty"`    // Subnet this NIC belongs to
}

type ImageType string

const (
	PublicImage ImageType = "PublicImage"
	MyImage     ImageType = "MyImage"
)

type Platform string

const (
	LINUX_UNIX Platform = "LINUX/UNIX"
	WINDOWS    Platform = "WINDOWS"
)

type VMReqInfo struct {
	IId IID // {NameId, SystemId}

	ImageType         ImageType // PublicImage | MyImage, default: PublicImage
	ImageIID          IID
	VpcIID            IID
	SubnetIID         IID
	SecurityGroupIIDs []IID

	VMSpecName string
	KeyPairIID IID

	RootDiskType string // "", "SSD(gp2)", "Premium SSD", ...
	// RootDiskSizeGiB: root disk size in GiB (2^30 bytes), the unit of the CSP disk APIs: "", "default", "50", "1000".
	// The primary field; drivers read it. "" or "default" keeps the CSP (or image) default size.
	RootDiskSizeGiB string
	// RootDiskSize: legacy alias of RootDiskSizeGiB with the same GiB value, kept for backward compatibility.
	// The Spider server sets both to the same value (see NormalizeVMRootDiskSizeRequest).
	RootDiskSize string

	DataDiskIIDs []IID

	VMUserId     string
	VMUserPasswd string
	WindowsType  bool
	UserData     string // Linux init script (cloud-init user data). Empty: the driver's default account setup is used.

	// SkipDefaultUserSetup: true → the driver injects no CB-Spider script (no cb-user template,
	// no Windows password script) and passes UserData as-is (may be empty); the VM keeps the
	// CSP-native account and key injection. Default false = existing behavior.
	// Not exposed over REST (the REST request struct is separate); set by SpiderLib.
	SkipDefaultUserSetup bool

	// PublicKey: SSH public key (OpenSSH format) injected through the CSP's native metadata,
	// used with SkipDefaultUserSetup on CSPs without a native key pair resource (GCP, Oracle);
	// KeyPairIID is then not needed. GCP also needs VMUserId (the account its guest agent creates).
	// Not exposed over REST; set by SpiderLib.
	PublicKey string

	AssignPublicIP *bool // nil or true: assign a Public IP at creation (default, current behavior). false: do not assign.

	TagList []KeyValue
}

type VMStatusInfo struct {
	IId      IID      `json:"IId" validate:"required" example:"` // {NameId: 'vm-01', SystemId: 'i-12345678'}"
	VmStatus VMStatus `json:"VmStatus" validate:"required" example:"Running"`
}

// VMStatus represents the possible statuses of a VM.
// @description The status of a Virtual Machine (VM).
// @enum string
// @enum values [Creating, Running, Suspending, Suspended, Resuming, Rebooting, Terminating, Terminated, NotExist, Failed]
type VMStatus string

const (
	Creating VMStatus = "Creating" // from launch to running
	Running  VMStatus = "Running"

	Suspending VMStatus = "Suspending" // from running to suspended
	Suspended  VMStatus = "Suspended"
	Resuming   VMStatus = "Resuming" // from suspended to running

	Rebooting VMStatus = "Rebooting" // from running to running

	Terminating VMStatus = "Terminating" // from running, suspended to terminated
	Terminated  VMStatus = "Terminated"
	NotExist    VMStatus = "NotExist" // VM does not exist

	Failed VMStatus = "Failed"
)

type RegionInfo struct {
	Region string `json:"Region" validate:"required" example:"us-east-1"`
	Zone   string `json:"Zone,omitempty" validate:"omitempty" example:"us-east-1a"`
}

type VMInfo struct {
	IId       IID       `json:"IId" validate:"required"`                                      // example:"{NameId: 'vm-01', SystemId: 'i-12345678'}"
	StartTime time.Time `json:"StartTime" validate:"required" example:"2024-08-27T10:00:00Z"` // Timezone: based on cloud-barista server location.

	Region            RegionInfo `json:"Region" validate:"required"`                          // example:"{Region: 'us-east-1', Zone: 'us-east-1a'}"
	ImageType         ImageType  `json:"ImageType" validate:"required" example:"PublicImage"` // PublicImage | MyImage
	ImageIId          IID        `json:"ImageIId" validate:"required"`                        // example:"{NameId: 'ami-12345678', SystemId: 'ami-12345678'}"
	VMSpecName        string     `json:"VMSpecName" validate:"required" example:"t2.micro"`   // instance type or flavour, etc... ex) t2.micro or f1.micro
	VpcIID            IID        `json:"VpcIID" validate:"required"`                          // example:"{NameId: 'vpc-01', SystemId: 'vpc-12345678'}"
	SubnetIID         IID        `json:"SubnetIID" validate:"required"`                       // example:"{NameId: 'subnet-01', SystemId: 'subnet-12345678'}"
	SecurityGroupIIds []IID      `json:"SecurityGroupIIds" validate:"required"`               // example:"[{NameId: 'sg-01', SystemId: 'sg-12345678'}]"

	KeyPairIId IID `json:"KeyPairIId" validate:"required"` // example:"{NameId: 'keypair-01', SystemId: 'keypair-12345678'}"

	RootDiskType    string `json:"RootDiskType" validate:"required" example:"gp2"`         // "gp2", "Premium SSD", ...
	RootDiskSizeGiB string `json:"RootDiskSizeGiB" validate:"required" example:"50"`       // Root disk size in GiB (2^30 bytes), set by the driver; the primary field. Empty if the CSP does not report it.
	RootDiskSizeGB  string `json:"RootDiskSizeGB" validate:"required" example:"54"`        // The same size in decimal GB (10^9 bytes), derived by the Spider server from RootDiskSizeGiB
	RootDiskSize    string `json:"RootDiskSize" validate:"required" example:"50"`          // Legacy alias of RootDiskSizeGiB (same GiB value), kept for backward compatibility
	RootDeviceName  string `json:"RootDeviceName" validate:"required" example:"/dev/sda1"` // "/dev/sda1", ...

	DataDiskIIDs []IID `json:"DataDiskIIDs,omitempty" validate:"omitempty"` // example:"[{NameId: 'datadisk-01', SystemId: 'datadisk-12345678'}]"

	VMBootDisk  string `json:"VMBootDisk,omitempty" validate:"omitempty" example:"/dev/sda1"`  // Deprecated soon
	VMBlockDisk string `json:"VMBlockDisk,omitempty" validate:"omitempty" example:"/dev/sda2"` // Deprecated soon

	VMUserId     string `json:"VMUserId" validate:"required" example:"cb-user"`                     // cb-user or Administrator
	VMUserPasswd string `json:"VMUserPasswd,omitempty" validate:"omitempty" example:"password1234"` // Only for Windows

	NICs []VMNICInfo `json:"NICs,omitempty" validate:"omitempty"` // all attached NICs with device context

	NetworkInterface string `json:"NetworkInterface" validate:"required" example:"eni-12345678"` // Primary NIC ID (eth0); kept for backward compatibility

	PublicIP   string   `json:"PublicIP" validate:"required" example:"1.2.3.4"`                                          // Primary public IP (eth0, for convenience)
	PublicIPs  []string `json:"PublicIPs,omitempty" validate:"omitempty"`                                              // All public IPs across all NICs (flat)
	PublicDNS  string   `json:"PublicDNS,omitempty" validate:"omitempty" example:"ec2-1-2-3-4.compute-1.amazonaws.com"` // Public DNS of eth0

	PrivateIP  string   `json:"PrivateIP" validate:"required" example:"192.168.1.1"`   // Primary private IP (eth0, for convenience)
	PrivateIPs []string `json:"PrivateIPs,omitempty" validate:"omitempty"`               // All private IPs across all NICs (flat)
	PrivateDNS string   `json:"PrivateDNS,omitempty" validate:"omitempty" example:"ip-192-168-1-1.ec2.internal"` // Private DNS of eth0

	Platform Platform `json:"Platform" validate:"required" example:"LINUX"` // LINUX | WINDOWS

	SSHAccessPoint string `json:"SSHAccessPoint,omitempty" validate:"omitempty" example:"10.2.3.2:22"` // Deprecated
	AccessPoint    string `json:"AccessPoint" validate:"required" example:"1.2.3.4:22"`                // 10.2.3.2:22, 123.456.789.123:432

	TagList      []KeyValue `json:"TagList,omitempty" validate:"omitempty"`      // example:"[{Key: 'Name', Value: 'MyVM'}]"
	KeyValueList []KeyValue `json:"KeyValueList,omitempty" validate:"omitempty"` // example:"[{Key: 'Architecture', Value: 'x86_64'}]"
}

type VMHandler interface {
	ListIID() ([]*IID, error)

	StartVM(vmReqInfo VMReqInfo) (VMInfo, error)

	SuspendVM(vmIID IID) (VMStatus, error)
	ResumeVM(vmIID IID) (VMStatus, error)
	RebootVM(vmIID IID) (VMStatus, error)
	TerminateVM(vmIID IID) (VMStatus, error)

	ListVMStatus() ([]*VMStatusInfo, error)
	GetVMStatus(vmIID IID) (VMStatus, error)

	ListVM() ([]*VMInfo, error)
	GetVM(vmIID IID) (VMInfo, error)
}

// NormalizeVMRootDiskSizeRequest resolves the requested root disk size of a VM create request.
// RootDiskSizeGiB is the primary field and RootDiskSize is its legacy alias kept for backward
// compatibility: both hold the same value in GiB. The caller may set either one; if both are
// set, they must be equal ("default" matches "default" in any case). On success both fields
// hold the same value.
func NormalizeVMRootDiskSizeRequest(info *VMReqInfo) error {
	if info == nil {
		return nil
	}
	gib := strings.TrimSpace(info.RootDiskSizeGiB)
	legacy := strings.TrimSpace(info.RootDiskSize)
	if gib != "" && legacy != "" && !sameRootDiskSize(gib, legacy) {
		return fmt.Errorf("RootDiskSizeGiB (%s) and RootDiskSize (%s) differ: RootDiskSize is a legacy alias of RootDiskSizeGiB (both in GiB); set only RootDiskSizeGiB", gib, legacy)
	}
	if gib == "" {
		gib = legacy
	}
	info.RootDiskSizeGiB = gib
	info.RootDiskSize = gib
	return nil
}

func sameRootDiskSize(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	aValue, aErr := strconv.ParseInt(a, 10, 64)
	bValue, bErr := strconv.ParseInt(b, 10, 64)
	return aErr == nil && bErr == nil && aValue == bValue
}

// FillVMRootDiskSize makes RootDiskSizeGiB and its legacy alias RootDiskSize hold the same value
// in a VM response, and derives RootDiskSizeGB (decimal GB) from RootDiskSizeGiB. Drivers set
// RootDiskSizeGiB; RootDiskSize is only a fallback for a driver that did not. A value that is not
// a number (empty when the CSP does not report the size) is copied to RootDiskSizeGB as it is.
func FillVMRootDiskSize(info *VMInfo) {
	if info == nil {
		return
	}
	if info.RootDiskSizeGiB == "" {
		info.RootDiskSizeGiB = info.RootDiskSize
	}
	info.RootDiskSize = info.RootDiskSizeGiB
	if gib, err := strconv.ParseFloat(info.RootDiskSizeGiB, 64); err == nil && gib >= 0 {
		info.RootDiskSizeGB = ConvertSizeGiBToGB(info.RootDiskSizeGiB)
	} else {
		info.RootDiskSizeGB = info.RootDiskSizeGiB
	}
}

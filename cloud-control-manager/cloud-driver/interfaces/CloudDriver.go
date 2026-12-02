// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is interfaces of Cloud Driver.
//
// by CB-Spider Team, 2019.06.

package interfaces

import (
	icon "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/connect"
	ires "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type DriverCapabilityInfo struct {
	// Resource Control Scope
	ZoneBasedControl bool // support: true, do not support: false

	// Metadata Handler
	RegionZoneHandler bool // support: true, do not support: false
	PriceInfoHandler  bool // support: true, do not support: false
	ImageHandler      bool // support: true, do not support: false
	VMSpecHandler     bool // support: true, do not support: false

	// Resource Handler
	VPCHandler             bool // support: true, do not support: false
	SecurityHandler        bool // support: true, do not support: false
	KeyPairHandler         bool // support: true, do not support: false
	VMHandler              bool // support: true, do not support: false
	DiskHandler            bool // support: true, do not support: false
	MyImageHandler         bool // support: true, do not support: false
	NLBHandler             bool // support: true, do not support: false
	ClusterHandler         bool // support: true, do not support: false
	FileSystemHandler      bool // support: true, do not support: false
	QuotaInfoHandler       bool // support: true, do not support: false
	RDBMSHandler           bool // support: true, do not support: false
	DBSpecHandler          bool // support: true, do not support: false
	RDBMSMySQLHandler      bool // support: true, do not support: false
	RDBMSMariaDBHandler    bool // support: true, do not support: false
	RDBMSPostgreSQLHandler bool // support: true, do not support: false
	PublicIPHandler        bool // support: true, do not support: false
	NICHandler             bool // support: true, do not support: false
	DNSHandler             bool // support: true, do not support: false

	TagHandler bool // support: true, do not support: false
	// ex) {ires.VPC, ires.SUBNET, ires.SG, ires.KEY, ires.VM, ires.NLB, ires.DISK, ires.MYIMAGE, ires.CLUSTER}
	TagSupportResourceType []ires.RSType // support: VPC, SUBNET, etc.,.

	// etc.
	VPC_CIDR     bool // support: true, do not support: false
	EMULATED_VPC bool // support: true, do not support: false
	SINGLE_VPC   bool // support: true, do not support: false

	// RDBMS_VPC_SCOPED: true if an RDBMS attaches to the whole VPC (network), so the CSP may
	// allocate its IP from any Subnet of the VPC, not only the requested ones (e.g., OpenStack Trove).
	// The runtime then treats every Subnet of the VPC as in use while the RDBMS is being created.
	RDBMS_VPC_SCOPED bool

	// reserved for future use
	// VNicHandler     bool // support: true, do not support: false
	// PublicIPHandler bool // support: true, do not support: false
}

type CredentialInfo struct {
	// @todo TBD
	// key-value pairs
	ClientId         string // Azure Credential
	ClientSecret     string // Azure Credential
	StsToken         string // STS SessionToekn field in AWS, Alibaba
	TenantId         string // Azure Credential
	SubscriptionId   string // Azure Credential
	IdentityEndpoint string // OpenStack Credential
	Username         string // OpenStack Credential, Ibm
	Password         string // OpenStack Credential
	DomainName       string // OpenStack Credential
	ProjectID        string // OpenStack Credential
	AuthToken        string // Cloudit Credential
	ClientEmail      string // GCP
	PrivateKey       string // GCP
	Host             string // Docker
	APIVersion       string // Docker
	MockName         string // Mock
	ApiKey           string // Ibm
	ConnectionName   string // MINI
	ClusterId        string // Cloudit

	//----- S3 Access Info
	S3Endpoint       string // S3 Endpoint
	S3AccessKey      string // S3 Access Key
	S3SecretKey      string // S3 Secret Key
	S3UseSSL         bool   // Use SSL
	S3RegionRequired bool   // S3 Region Required or not

	//----- RDS Access Info
	RDSUserAccessKey   string // RDS User Access Key
	RDSSecretAccessKey string // RDS Secret Access Key
	RDSMySQLAppKey     string // RDS MySQL-specific AppKey (e.g., NHN Cloud RDS for MySQL)
	RDSMariaDBAppKey   string // RDS MariaDB-specific AppKey (e.g., NHN Cloud RDS for MariaDB; falls back to RDSMySQLAppKey if empty)

	//----- DNS Access Info
	CISInstanceCRN string // Ibm CIS(Cloud Internet Services) instance CRN, required for Public DNS(DNSHandler)
}

type RegionInfo struct {
	Region     string // Azure uses region as ResourceGroup
	Zone       string
	TargetZone string // Used for Zone-Level Control(Ex. DiskHandler)
}

type ConnectionInfo struct {
	CredentialInfo CredentialInfo
	RegionInfo     RegionInfo
}

type CloudDriver interface {
	GetDriverVersion() string
	GetDriverCapability() DriverCapabilityInfo

	ConnectCloud(connectionInfo ConnectionInfo) (icon.CloudConnection, error)

	// ValidateCredential checks whether the credential can be authenticated by the CSP,
	// without region information and without storing anything.
	// Use a lightweight authentication API that needs no extra permission if possible.
	ValidateCredential(credentialInfo CredentialInfo) error
	//ConnectNetworkCloud(connectionInfo ConnectionInfo) (icon.CloudConnection, error)
}

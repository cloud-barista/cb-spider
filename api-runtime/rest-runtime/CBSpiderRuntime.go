// Rest Runtime Server of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2019.10.

package restruntime

import (
	"bytes"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"path/filepath"
	"strings"
	"time"

	"net/http"
	"os"

	cblogger "github.com/cloud-barista/cb-log"
	cr "github.com/cloud-barista/cb-spider/api-runtime/common-runtime"
	aw "github.com/cloud-barista/cb-spider/api-runtime/rest-runtime/admin-web"
	awsl "github.com/cloud-barista/cb-spider/api-runtime/rest-runtime/admin-web/stateless"
	infostore "github.com/cloud-barista/cb-spider/info-store"

	"github.com/sirupsen/logrus"

	// REST API (echo)
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	lblog "github.com/labstack/gommon/log"

	// echo-swagger middleware
	_ "github.com/cloud-barista/cb-spider/api"
	echoSwagger "github.com/swaggo/echo-swagger"

	"github.com/natefinch/lumberjack"
)

var cblog *logrus.Logger

// AdminWeb enabled flag
var adminWebEnabled bool

// API mode: "managed" (default, ConnectionName + IID mapping) or "stateless"
// (inline CSP-native credential/IDs on every call, no MetaDB mapping). The two modes
// are mutually exclusive: only one route set is ever registered for a running server.
var apiMode string

// @title CB-Spider REST API
// @version latest
// @description **🕷️ [User Guide](https://github.com/cloud-barista/cb-spider/wiki/features-and-usages)**  **🕷️ [API Guide](https://github.com/cloud-barista/cb-spider/wiki/REST-API-Examples)**

// @contact.name API Support
// @contact.url http://cloud-barista.github.io
// @contact.email contact-to-cloud-barista@googlegroups.com

// @license.name Apache 2.0
// @license.url http://www.apache.org/licenses/LICENSE-2.0.html

// @host localhost:1024

// @BasePath /spider

// @schemes http

// @securityDefinitions.basic BasicAuth

// @Security BasicAuth

func init() {
	cblog = cblogger.GetLogger("CLOUD-BARISTA")
	currentTime := time.Now()
	cr.StartTime = currentTime.Format("2006.01.02 15:04:05 Mon")
	cr.MiddleStartTime = currentTime.Format("2006.01.02.15:04:05")
	cr.ShortStartTime = currentTime.Format("2006.01.02 15:04:05")
	// REST and GO SERVER_ADDRESS since v0.4.4
	cr.ServerIPorName = getServerIPorName("SERVER_ADDRESS")
	cr.ServerPort = getServerPort("SERVER_ADDRESS")

	// REST SERVICE_ADDRESS for AdminWeb since v0.4.4
	cr.ServiceIPorName = getServiceIPorName("SERVICE_ADDRESS")
	cr.ServicePort = getServicePort("SERVICE_ADDRESS")

	// Initialize AdminWeb setting
	initAdminWebSetting()

	// Initialize API mode setting (managed vs stateless)
	initAPIModeSetting()
}

// ex) {"POST", "/driver", registerCloudDriver}
type route struct {
	method, path string
	function     echo.HandlerFunc
}

// JSON Simple message struct
type SimpleMsg struct {
	Message string `json:"message" validate:"required" example:"Any message" description:"A simple message to be returned by the API"`
}

//// CB-Spider Servcie Address Configuration
////   cf)  https://github.com/cloud-barista/cb-spider/wiki/CB-Spider-Service-Address-Configuration

// REST and GO SERVER_ADDRESS since v0.4.4

// unset                           # default: like 'curl ifconfig.co':1024
// SERVER_ADDRESS="1.2.3.4:3000"  # => 1.2.3.4:3000
// SERVER_ADDRESS=":3000"         # => like 'curl ifconfig.co':3000
// SERVER_ADDRESS="localhost"      # => localhost:1024
// SERVER_ADDRESS="1.2.3.4:3000"        # => 1.2.3.4::3000
func getServerIPorName(env string) string {

	hostEnv := os.Getenv(env) // SERVER_ADDRESS or SERVICE_ADDRESS

	if hostEnv == "" {
		return "localhost"
	}

	// "1.2.3.4" or "localhost"
	if !strings.Contains(hostEnv, ":") {
		return hostEnv
	}

	strs := strings.Split(hostEnv, ":")
	if strs[0] == "" { // ":31024"
		return "localhost"
	} else { // "1.2.3.4:31024" or "localhost:31024"
		return strs[0]
	}
}

func getServerPort(env string) string {
	// default REST Service Port
	servicePort := ":1024"

	hostEnv := os.Getenv(env) // SERVER_ADDRESS or SERVICE_ADDRESS
	if hostEnv == "" {
		return servicePort
	}

	// "1.2.3.4" or "localhost"
	if !strings.Contains(hostEnv, ":") {
		return servicePort
	}

	// ":31024" or "1.2.3.4:31024" or "localhost:31024"
	strs := strings.Split(hostEnv, ":")
	servicePort = ":" + strs[1]

	return servicePort
}

// unset  SERVER_ADDRESS => SERVICE_ADDRESS
func getServiceIPorName(env string) string {
	hostEnv := os.Getenv(env)
	if hostEnv == "" {
		return cr.ServerIPorName
	}
	return getServerIPorName(env)
}

// unset  SERVER_ADDRESS => SERVICE_ADDRESS
func getServicePort(env string) string {
	hostEnv := os.Getenv(env)
	if hostEnv == "" {
		return cr.ServerPort
	}
	return getServerPort(env)
}

// initAdminWebSetting initializes AdminWeb setting from environment variable
func initAdminWebSetting() {
	adminWebSetting := os.Getenv("ADMINWEB")
	if adminWebSetting == "" {
		// Default is ON if not set
		adminWebEnabled = true
	} else if strings.ToUpper(adminWebSetting) == "ON" {
		adminWebEnabled = true
	} else if strings.ToUpper(adminWebSetting) == "OFF" {
		adminWebEnabled = false
	} else {
		// Invalid setting, default to ON
		cblog.Warnf("Invalid ADMINWEB setting: %s, defaulting to ON", adminWebSetting)
		adminWebEnabled = true
	}

	if adminWebEnabled {
		cblog.Info("AdminWeb is enabled")
	} else {
		cblog.Info("AdminWeb is disabled")
	}
}

// initAPIModeSetting reads SPIDER_API_MODE ("managed" or "stateless") and sets apiMode.
// Default is "managed" (today's ConnectionName + IID-mapping behavior) when unset.
func initAPIModeSetting() {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("SPIDER_API_MODE")))
	switch mode {
	case "", "managed":
		apiMode = "managed"
	case "stateless":
		apiMode = "stateless"
	default:
		cblog.Warnf("Invalid SPIDER_API_MODE setting: %s, defaulting to 'managed'", mode)
		apiMode = "managed"
	}

	cblog.Infof("API mode: %s", apiMode)

	// Mirror into the admin-web package so AdminWeb can badge the running mode.
	aw.SetAPIMode(apiMode)
}

// getRoutes returns the routes list based on the API mode (managed vs stateless) and,
// in managed mode, the AdminWeb setting. The two API modes never share a route table:
// a running server registers exactly one of them.
func getRoutes() []route {
	if apiMode == "stateless" {
		return getStatelessRoutes()
	}

	routes := []route{
		//----------root
		// {"GET", "", aw.SpiderInfo},
		// {"GET", "/", aw.SpiderInfo},

		//----------EndpointInfo
		{"GET", "/endpointinfo", endpointInfo},

		//---------- Server VersionInfo
		{"GET", "/ver", versionInfo},
		{"GET", "/version", versionInfo},

		//----------healthcheck
		{"GET", "/healthcheck", healthCheck},
		{"GET", "/health", healthCheck},
		{"GET", "/ping", healthCheck},
		{"GET", "/readyz", healthCheck},

		//----------CloudOS
		{"GET", "/cloudos", ListCloudOS},

		//----------CloudOSMetaInfo
		{"GET", "/cloudos/metainfo/:CloudOSName", GetCloudOSMetaInfo},

		//----------CloudDriver CapabilityInfo
		{"GET", "/driver/capability", GetDriverCapability},

		//----------CloudDriverInfo
		{"POST", "/driver", RegisterCloudDriver},
		{"POST", "/driver/upload", UploadCloudDriver},
		{"GET", "/driver", ListCloudDriver},
		{"GET", "/driver/:DriverName", GetCloudDriver},
		{"DELETE", "/driver/:DriverName", UnRegisterCloudDriver},

		//----------CredentialInfo
		{"POST", "/credential", RegisterCredential},
		{"POST", "/credential/validate", ValidateCredential},
		{"GET", "/credential", ListCredential},
		{"GET", "/credential/:CredentialName", GetCredential},
		{"DELETE", "/credential/:CredentialName", UnRegisterCredential},

		//----------RegionInfo
		{"POST", "/region", RegisterRegion},
		{"GET", "/region", ListRegion},
		{"GET", "/region/:RegionName", GetRegion},
		{"DELETE", "/region/:RegionName", UnRegisterRegion},

		//----------ConnectionConfigInfo
		{"POST", "/connectionconfig", CreateConnectionConfig},
		{"GET", "/connectionconfig", ListConnectionConfig},
		{"GET", "/connectionconfig/:ConfigName", GetConnectionConfig},
		{"DELETE", "/connectionconfig/:ConfigName", DeleteConnectionConfig},
		//-- for dashboard
		{"GET", "/countconnectionconfig", CountAllConnections},
		{"GET", "/countconnectionconfig/:ProviderName", CountConnectionsByProvider},

		//-------------------------------------------------------------------//

		//----------RegionZone Handler
		{"GET", "/regionzone", ListRegionZone},
		{"GET", "/regionzone/:Name", GetRegionZone},
		{"GET", "/orgregion", ListOrgRegion},
		{"GET", "/orgzone", ListOrgZone},
		// by driverName & credentialName
		{"GET", "/preconfig/regionzone", ListRegionZonePreConfig},
		{"GET", "/preconfig/regionzone/:Name", GetRegionZonePreConfig},
		{"GET", "/preconfig/orgregion", ListOrgRegionPreConfig},

		//----------PriceInfo Handler
		{"GET", "/productfamily/:RegionName", ListProductFamily},
		{"GET", "/priceinfo/vm/:RegionName", GetVMPriceInfo},  // GET with a body for backward compatibility
		{"POST", "/priceinfo/vm/:RegionName", GetVMPriceInfo}, // POST with a body for standard

		//----------Quota Info Handler
		{"GET", "/quotaservicetype", ListQuotaServiceType},  // GET list of service types
		{"POST", "/quotaservicetype", ListQuotaServiceType}, // POST with a body for standard
		{"GET", "/quotainfo", GetQuotaInfo},                 // GET with query params for ConnectionName & ServiceType
		{"POST", "/quotainfo", GetQuotaInfo},                // POST with a body for standard

		//----------MC-Insight Proxy Handler
		{"GET", "/mcinsight/vm-image/filters", ProxyMcInsightVMImageFilters},
		{"GET", "/mcinsight/vm-image", ProxyMcInsightVMImage},
		{"GET", "/mcinsight/vm-spec/filters", ProxyMcInsightVMSpecFilters},
		{"GET", "/mcinsight/vm-spec", ProxyMcInsightVMSpec},
		{"GET", "/mcinsight/price-info/filters", ProxyMcInsightVMPriceFilters},
		{"GET", "/mcinsight/price-info", ProxyMcInsightVMPrice},

		//----------Image Handler
		{"GET", "/vmimage", ListImage},
		{"GET", "/vmimage/:Name", GetImage},

		//----------VMSpec Handler
		{"GET", "/vmspec", ListVMSpec},
		{"GET", "/vmspec/:Name", GetVMSpec},
		{"GET", "/vmorgspec", ListOrgVMSpec},
		{"GET", "/vmorgspec/:Name", GetOrgVMSpec},

		//----------VPC Handler
		{"POST", "/regvpc", RegisterVPC},
		{"DELETE", "/regvpc/:Name", UnregisterVPC},
		{"POST", "/regsubnet", RegisterSubnet},
		{"DELETE", "/regsubnet/:Name", UnregisterSubnet},

		{"POST", "/vpc", CreateVPC},
		{"GET", "/vpc", ListVPC},
		{"GET", "/vpc/:Name", GetVPC},
		{"DELETE", "/vpc/:Name", DeleteVPC},
		//-- for subnet
		{"POST", "/vpc/:VPCName/subnet", AddSubnet},
		{"GET", "/vpc/:VPCName/subnet/:Name", GetSubnet},
		{"DELETE", "/vpc/:VPCName/subnet/:SubnetName", RemoveSubnet},
		{"DELETE", "/vpc/:VPCName/cspsubnet/:Id", RemoveCSPSubnet},
		//-- for management
		{"GET", "/allvpc", ListAllVPC},
		{"GET", "/allvpcinfo", ListAllVPCInfo},
		{"DELETE", "/cspvpc/:Id", DeleteCSPVPC},
		//-- for dashboard
		{"GET", "/countvpc", CountAllVPCs},
		{"GET", "/countvpc/:ConnectionName", CountVPCsByConnection},

		//----------DNS Handler (Public Authoritative DNS baseline only)
		{"POST", "/regdnszone", RegisterDNSZone},
		{"DELETE", "/regdnszone/:Name", UnregisterDNSZone},

		{"POST", "/dnszone", CreateDNSZone},
		{"GET", "/dnszone", ListDNSZone},
		{"GET", "/dnszone/:Name", GetDNSZone},
		{"DELETE", "/dnszone/:Name", DeleteDNSZone},
		//-- for record
		{"POST", "/dnszone/:DNSZoneName/record", AddDNSRecord},
		{"PUT", "/dnszone/:DNSZoneName/record/:RecordName", ChangeDNSRecord},
		{"DELETE", "/dnszone/:DNSZoneName/record/:RecordName", RemoveDNSRecord},
		//-- for dashboard
		{"GET", "/countdnszone", CountAllDNSZones},
		{"GET", "/countdnszone/:ConnectionName", CountDNSZonesByConnection},
		{"GET", "/countsubnet", CountAllSubnets},
		{"GET", "/countsubnet/:ConnectionName", CountSubnetsByConnection},

		//----------SecurityGroup Handler
		{"GET", "/getsecuritygroupowner", GetSGOwnerVPC},
		{"POST", "/getsecuritygroupowner", GetSGOwnerVPC},
		{"POST", "/regsecuritygroup", RegisterSecurity},
		{"DELETE", "/regsecuritygroup/:Name", UnregisterSecurity},

		{"POST", "/securitygroup", CreateSecurity},
		{"GET", "/securitygroup", ListSecurity},
		{"GET", "/securitygroup/:Name", GetSecurity},
		{"GET", "/securitygroup/vpc/:VPCName", ListVpcSecurity},
		{"DELETE", "/securitygroup/:Name", DeleteSecurity},
		//-- for rule
		{"POST", "/securitygroup/:SGName/rules", AddRules},
		{"DELETE", "/securitygroup/:SGName/rules", RemoveRules}, // no force option
		// no CSP Option, {"DELETE", "/securitygroup/:SGName/csprules", RemoveCSPRules},
		//-- for management
		{"GET", "/allsecuritygroup", ListAllSecurity},
		{"GET", "/allsecuritygroupinfo", ListAllSecurityGroupInfo},
		{"DELETE", "/cspsecuritygroup/:Id", DeleteCSPSecurity},
		//-- for dashboard
		{"GET", "/countsecuritygroup", CountAllSecurityGroups},
		{"GET", "/countsecuritygroup/:ConnectionName", CountSecurityGroupsByConnection},

		//----------KeyPair Handler
		{"POST", "/regkeypair", RegisterKey},
		{"DELETE", "/regkeypair/:Name", UnregisterKey},

		{"POST", "/keypair", CreateKey},
		{"GET", "/keypair", ListKey},
		{"GET", "/keypair/:Name", GetKey},
		{"DELETE", "/keypair/:Name", DeleteKey},
		//-- for management
		{"GET", "/allkeypair", ListAllKey},
		{"GET", "/allkeypairinfo", ListAllKeyPairInfo},
		{"DELETE", "/cspkeypair/:Id", DeleteCSPKey},
		//-- for dashboard
		{"GET", "/countkeypair", CountAllKeys},
		{"GET", "/countkeypair/:ConnectionName", CountKeysByConnection},
		/*
			//----------VNic Handler
			{"POST", "/vnic", createVNic},
			{"GET", "/vnic", listVNic},
			{"GET", "/vnic/:VNicId", getVNic},
			{"DELETE", "/vnic/:VNicId", deleteVNic},
		*/

		//----------PublicIP Handler
		{"POST", "/regpublicip", RegisterPublicIP},
		{"DELETE", "/regpublicip/:Name", UnregisterPublicIP},

		{"POST", "/publicip", CreatePublicIP},
		{"GET", "/publicip", ListPublicIP},
		{"GET", "/publicip/:Name", GetPublicIP},
		{"DELETE", "/publicip/:Name", DeletePublicIP},

		{"PUT", "/publicip/:Name/associate", AssociatePublicIP},
		{"PUT", "/publicip/:Name/disassociate", DisassociatePublicIP},

		//----------NIC Handler
		{"POST", "/regnic", RegisterNIC},
		{"DELETE", "/regnic/:Name", UnregisterNIC},

		{"POST", "/nic", CreateNIC},
		{"GET", "/nic", ListNIC},
		{"GET", "/nic/:Name", GetNIC},
		{"DELETE", "/nic/:Name", DeleteNIC},

		{"PUT", "/nic/:Name/attach", AttachNIC},
		{"PUT", "/nic/:Name/detach", DetachNIC},

		{"POST", "/nic/:Name/privateip", AddNICPrivateIP},
		{"DELETE", "/nic/:Name/privateip/:IP", RemoveNICPrivateIP},

		{"GET", "/nic/:Name/osconfigscript", GetNICOSConfigScript},

		{"GET", "/allnic", ListAllNIC},
		{"GET", "/allnicinfo", ListAllNICInfo},
		{"DELETE", "/cspnic/:Id", DeleteCSPNIC},

		{"GET", "/allpublicip", ListAllPublicIP},
		{"GET", "/allpublicipinfo", ListAllPublicIPInfo},
		{"DELETE", "/csppublicip/:Id", DeleteCSPPublicIP},

		{"GET", "/countnic", CountAllNICs},
		{"GET", "/countnic/:ConnectionName", CountNICsByConnection},

		{"GET", "/countpublicip", CountAllPublicIPs},
		{"GET", "/countpublicip/:ConnectionName", CountPublicIPsByConnection},

		//----------VM Handler
		{"GET", "/getvmusingresources", GetVMUsingRS},
		{"POST", "/getvmusingresources", GetVMUsingRS},
		{"POST", "/regvm", RegisterVM},
		{"DELETE", "/regvm/:Name", UnregisterVM},

		{"POST", "/vm", StartVM},
		{"GET", "/vm", ListVM},
		{"GET", "/vm/:Name", GetVM},
		{"DELETE", "/vm/:Name", TerminateVM},

		{"POST", "/vm/:Name/publicip", AssignVMDefaultPublicIP},
		{"DELETE", "/vm/:Name/publicip", UnassignVMDefaultPublicIP},
		{"PUT", "/vm/:Name/publicip/:PublicIPName", AttachVMPublicIP},
		{"DELETE", "/vm/:Name/publicip/:PublicIPName", DetachVMPublicIP},

		{"GET", "/vmstatus", ListVMStatus},
		{"GET", "/vmstatus/:Name", GetVMStatus},

		{"GET", "/controlvm/:Name", ControlVM}, // suspend, resume, reboot
		// only for AdminWeb
		{"PUT", "/controlvm/:Name", ControlVM}, // suspend, resume, reboot

		//-- for management
		{"GET", "/allvm", ListAllVM},
		{"GET", "/allvminfo", ListAllVMInfo},
		{"DELETE", "/cspvm/:Id", TerminateCSPVM},
		//-- for dashboard
		{"GET", "/countvm", CountAllVMs},
		{"GET", "/countvm/:ConnectionName", CountVMsByConnection},

		//-- VM Image+Spec Recent and Favorite
		{"GET", "/vm/imagespecrecent", ListRecentImageSpec},
		{"DELETE", "/vm/imagespecrecent", DeleteRecentImageSpec},
		{"POST", "/vm/imagespecrecent/bulk", BulkImportRecentImageSpec},
		{"GET", "/vm/imagespecfavorite", ListFavoriteImageSpec},
		{"POST", "/vm/imagespecfavorite", AddFavoriteImageSpec},
		{"POST", "/vm/imagespecfavorite/bulk", BulkImportFavoriteImageSpec},
		{"DELETE", "/vm/imagespecfavorite", DeleteFavoriteImageSpec},

		//----------NLB Handler
		{"GET", "/getnlbowner", GetNLBOwnerVPC},
		{"POST", "/getnlbowner", GetNLBOwnerVPC},
		{"POST", "/regnlb", RegisterNLB},
		{"DELETE", "/regnlb/:Name", UnregisterNLB},

		{"POST", "/nlb", CreateNLB},
		{"GET", "/nlb", ListNLB},
		{"GET", "/nlb/:Name", GetNLB},
		{"DELETE", "/nlb/:Name", DeleteNLB},
		//-- for vm
		{"POST", "/nlb/:Name/vms", AddNLBVMs},
		{"DELETE", "/nlb/:Name/vms", RemoveNLBVMs}, // no force option
		{"PUT", "/nlb/:Name/listener", ChangeListener},
		{"PUT", "/nlb/:Name/vmgroup", ChangeVMGroup},
		{"PUT", "/nlb/:Name/healthchecker", ChangeHealthChecker},
		{"GET", "/nlb/:Name/health", GetVMGroupHealthInfo},

		//-- for management
		{"GET", "/allnlb", ListAllNLB},
		{"GET", "/allnlbinfo", ListAllNLBInfo},
		{"DELETE", "/cspnlb/:Id", DeleteCSPNLB},
		//-- for dashboard
		{"GET", "/countnlb", CountAllNLBs},
		{"GET", "/countnlb/:ConnectionName", CountNLBsByConnection},

		//----------Disk Handler
		{"POST", "/regdisk", RegisterDisk},
		{"DELETE", "/regdisk/:Name", UnregisterDisk},

		{"POST", "/disk", CreateDisk},
		{"GET", "/disk", ListDisk},
		{"GET", "/disk/:Name", GetDisk},
		{"PUT", "/disk/:Name/size", IncreaseDiskSize},
		{"DELETE", "/disk/:Name", DeleteDisk},
		//-- for vm
		{"PUT", "/disk/:Name/attach", AttachDisk},
		{"PUT", "/disk/:Name/detach", DetachDisk},

		//-- for management
		{"GET", "/alldisk", ListAllDisk},
		{"GET", "/alldiskinfo", ListAllDiskInfo},
		{"DELETE", "/cspdisk/:Id", DeleteCSPDisk},
		//-- for dashboard
		{"GET", "/countdisk", CountAllDisks},
		{"GET", "/countdisk/:ConnectionName", CountDisksByConnection},

		//----------MyImage Handler
		{"POST", "/regmyimage", RegisterMyImage},
		{"DELETE", "/regmyimage/:Name", UnregisterMyImage},

		{"POST", "/myimage", SnapshotVM},
		{"GET", "/myimage", ListMyImage},
		{"GET", "/myimage/:Name", GetMyImage},
		{"DELETE", "/myimage/:Name", DeleteMyImage},

		//-- for management
		{"GET", "/allmyimage", ListAllMyImage},
		{"GET", "/allmyimageinfo", ListAllMyImageInfo},
		{"DELETE", "/cspmyimage/:Id", DeleteCSPMyImage},
		//-- for dashboard
		{"GET", "/countmyimage", CountAllMyImages},
		{"GET", "/countmyimage/:ConnectionName", CountMyImagesByConnection},

		//----------Cluster Handler
		{"GET", "/getclusterowner", GetClusterOwnerVPC},
		{"POST", "/getclusterowner", GetClusterOwnerVPC},
		{"POST", "/regcluster", RegisterCluster},
		{"DELETE", "/regcluster/:Name", UnregisterCluster},

		{"POST", "/cluster", CreateCluster},
		{"GET", "/cluster", ListCluster},
		{"GET", "/cluster/:Name", GetCluster},
		{"DELETE", "/cluster/:Name", DeleteCluster},
		{"GET", "/cluster/:Name/token", GetClusterToken},
		//-- for NodeGroup
		{"POST", "/cluster/:Name/nodegroup", AddNodeGroup},
		{"DELETE", "/cluster/:Name/nodegroup/:NodeGroupName", RemoveNodeGroup},
		{"PUT", "/cluster/:Name/nodegroup/:NodeGroupName/onautoscaling", SetNodeGroupAutoScaling},
		{"PUT", "/cluster/:Name/nodegroup/:NodeGroupName/autoscalesize", ChangeNodeGroupScaling},
		{"GET", "/cluster/:Name/nodegroup/:NodeGroupName/labels", GetNodeGroupLabels},
		{"PUT", "/cluster/:Name/nodegroup/:NodeGroupName/labels", SetNodeGroupLabels},
		{"PUT", "/cluster/:Name/upgrade", UpgradeCluster},
		//-- for Storage Driver
		{"GET", "/cluster/:Name/storagedriver", ListStorageDriver},
		{"PUT", "/cluster/:Name/storagedriver", EnableStorageDriver},
		{"DELETE", "/cluster/:Name/storagedriver/:Kind", DisableStorageDriver},
		//-- for Cluster Autoscaler
		{"GET", "/cluster/:Name/autoscaler", GetClusterAutoscaler},
		{"PUT", "/cluster/:Name/autoscaler", SetClusterAutoscaler},
		{"GET", "/cspvm/:Id", GetCSPVM},

		//-- for management
		{"GET", "/allcluster", ListAllCluster},
		{"GET", "/allclusterinfo", ListAllClusterInfo},
		{"DELETE", "/cspcluster/:Id", DeleteCSPCluster},
		//-- for dashboard
		{"GET", "/countcluster", CountAllClusters},
		{"GET", "/countcluster/:ConnectionName", CountClustersByConnection},

		//----------Tag Handler
		{"POST", "/tag", AddTag},
		{"GET", "/tag", ListTag},
		{"GET", "/tag/:Key", GetTag},
		{"DELETE", "/tag/:Key", RemoveTag},

		//----------FileSystem Handler
		// {"POST", "/regfilesystem", RegisterFileSystem},
		// {"DELETE", "/regfilesystem/:Name", UnregisterFileSystem},

		{"POST", "/filesystem", CreateFileSystem},
		{"GET", "/filesystem", ListFileSystem},
		{"GET", "/filesystem/:Name", GetFileSystem},
		{"DELETE", "/filesystem/:Name", DeleteFileSystem},
		// -- for AccessSubnet
		{"POST", "/filesystem/:Name/accesssubnet", AddAccessSubnet},
		{"GET", "/filesystem/:Name/accesssubnet", ListAccessSubnet},
		{"DELETE", "/filesystem/:Name/accesssubnet", RemoveAccessSubnet},

		//----------Monitoring Handler
		{"GET", "/monitoring/vm/:VMName/:MetricType", GetVMMetricData},
		{"GET", "/monitoring/clusternode/:ClusterName/:NodeGroupName/:NodeNumber/:MetricType", GetClusterNodeMetricData},

		//----------Destory All Resources in a Connection
		{"DELETE", "/destroy", Destroy},

		//----------RDBMS Handler
		{"GET", "/getrdbmsowner", GetRDBMSOwnerVPC},
		{"POST", "/getrdbmsowner", GetRDBMSOwnerVPC},
		{"POST", "/regrdbms", RegisterRDBMS},
		{"DELETE", "/regrdbms/:Name", UnregisterRDBMS},

		{"POST", "/rdbms", CreateRDBMS},
		{"GET", "/rdbms", ListRDBMS},
		{"GET", "/rdbms/:Name", GetRDBMS},
		{"DELETE", "/rdbms/:Name", DeleteRDBMS},

		//-- RDBMS database management (CSP-native API; drivers that support RDBMSDatabaseManager)
		{"POST", "/rdbms/:Name/databases", CreateRDBMSDatabase},
		{"GET", "/rdbms/:Name/databases", ListRDBMSDatabases},
		{"DELETE", "/rdbms/:Name/databases/:DBName", DeleteRDBMSDatabase},

		{"GET", "/rdbms/:Name/secure-transport", GetRDBMSSecureTransport},

		//-- for meta info
		{"GET", "/rdbmsmetainfo", GetRDBMSMetaInfo},

		//-- for supported engine list
		{"GET", "/rdbmsengine", ListRDBMSEngine},

		//-- DBSpec Handler
		{"GET", "/dbspec", ListDBSpec},
		{"GET", "/dbspec/:Name", GetDBSpec},
		{"GET", "/dborgspec", ListOrgDBSpec},
		{"GET", "/dborgspec/:Name", GetOrgDBSpec},

		//-- for management
		{"GET", "/allrdbms", ListAllRDBMS},
		{"GET", "/allrdbmsinfo", ListAllRDBMSInfo},
		{"DELETE", "/csprdbms/:Id", DeleteCSPRDBMS},
		//-- for dashboard
		{"GET", "/countrdbms", CountAllRDBMS},
		{"GET", "/countrdbms/:ConnectionName", CountRDBMSByConnection},

		//----------checking TCP and UDP ports for NLB
		{"GET", "/check/tcp", CheckTCPPort},
		{"GET", "/check/udp", CheckUDPPort},

		//-------------------------------------------------------------------//
		//----------Additional Info
		{"GET", "/cspresourcename/:Name", GetCSPResourceName},
		{"GET", "/cspresourceinfo/:Name", GetCSPResourceInfo},

		//----------AnyCall Handler
		{"POST", "/anycall", AnyCall},

		//////////////////////////////////////////////////////////////
		//------------------ Spiderlet Zone ------------------------

		{"POST", "/spiderlet/anycall", SpiderletAnyCall},

		//------------------ Spiderlet Zone ------------------------
		//////////////////////////////////////////////////////////////

		//-------------------------------------------------------------------//
		//----------SPLock Info
		{"GET", "/splockinfo", GetAllSPLockInfo},
		//----------SSH RUN
		{"POST", "/sshrun", SSHRun},

		//----------S3 API Handler - Order matters! More specific routes should come first
		{"GET", "/s3", ListS3Buckets},
		{"GET", "/s3/", ListS3Buckets},

		// PreSigned URL API (must be before other /s3/* routes)
		{"GET", "/s3/presigned/download/:BucketName/:ObjectKey+", GetS3PresignedURLHandler},
		{"GET", "/s3/presigned/upload/:BucketName/:ObjectKey+", GetS3PresignedUploadURLHandler},

		// Standard S3 API routes (S3-compatible with query parameter dispatching)
		// Object-level POST operations (multipart upload) - must come before bucket POST
		{"POST", "/s3/:BucketName/:ObjectKey+", HandleS3ObjectPost},

		// Object-level operations
		{"PUT", "/s3/:BucketName/:ObjectKey+", PutS3ObjectFromFile},
		{"HEAD", "/s3/:BucketName/:ObjectKey+", GetS3ObjectInfo},
		{"GET", "/s3/:BucketName/:ObjectKey+", DownloadS3Object},
		{"DELETE", "/s3/:BucketName/:ObjectKey+", DeleteS3Object},

		// Bucket-level POST operations (delete multiple objects)
		{"POST", "/s3/:BucketName", HandleS3BucketPost},
		{"POST", "/s3/:BucketName/", HandleS3BucketPost},

		// Bucket usage API (must be before generic bucket GET)
		{"GET", "/s3/:BucketName/usage", GetS3BucketUsage},

		// Bucket-level operations (generic routes - these handle query parameter dispatching)
		{"GET", "/s3/:BucketName", GetS3BucketGET},
		{"GET", "/s3/:BucketName/", GetS3BucketGET},
		{"HEAD", "/s3/:BucketName", GetS3BucketHEAD},
		{"PUT", "/s3/:BucketName", CreateS3Bucket}, // Handles bucket creation AND bucket config (redirects to PutS3BucketConfig for config operations)
		{"DELETE", "/s3/:BucketName", DeleteS3Bucket},

		//-- for dashboard
		{"GET", "/counts3/:ConnectionName", CountS3BucketsByConnection},

		// CB-Spider Special Features for S3 Object Storage Management
		{"POST", "/regs3", RegisterS3Bucket},
		{"DELETE", "/regs3/:Name", UnregisterS3Bucket},
		{"GET", "/alls3", ListAllS3Buckets},
		{"GET", "/alls3info", ListAllS3BucketInfo},
		{"GET", "/counts3", CountAllS3Buckets},
		{"DELETE", "/csps3/:Id", DeleteCSPS3Bucket},
	}

	// Add AdminWeb and Swagger routes conditionally
	if adminWebEnabled {
		adminWebRoutes := []route{
			//----------Swagger
			{"GET", "/api", func(c echo.Context) error {
				return c.Redirect(http.StatusMovedPermanently, "/spider/api/index.html")
			}},
			{"GET", "/api/", echoSwagger.EchoWrapHandler(echoSwagger.DocExpansion("none"))},
			{"GET", "/api/*", echoSwagger.EchoWrapHandler(echoSwagger.DocExpansion("none"))},

			//----------AdminWeb Handler
			{"GET", "/adminweb1", aw.Frame},
			{"GET", "/adminweb1/", aw.Frame},
			{"GET", "/adminweb/top", aw.Top},
			{"GET", "/adminweb/log", aw.Log},

			{"GET", "/adminweb", aw.MainPage},
			{"GET", "/adminweb/", aw.MainPage},
			{"GET", "/adminweb/left_menu", aw.LeftMenu},
			{"GET", "/adminweb/body_frame", aw.BodyFrame},
			{"GET", "/adminweb/authinfo", aw.AuthInfo},
			{"POST", "/adminweb/login", aw.Login},
			{"GET", "/adminweb/logout", aw.Logout},

			{"GET", "/adminweb/dashboard", aw.Dashboard},
			{"GET", "/adminweb/loganalytics", aw.LogAnalytics},
			{"GET", "/adminweb/loganalytics/data", aw.LogAnalyticsData},

			{"GET", "/adminweb/driver1", aw.Driver},
			{"GET", "/adminweb/driver", aw.DriverManagement},

			{"GET", "/adminweb/credential1", aw.Credential},
			{"GET", "/adminweb/credential", aw.CredentialManagement},

			{"GET", "/adminweb/region1", aw.Region},
			{"GET", "/adminweb/region", aw.RegionManagement},

			{"GET", "/adminweb/connectionconfig1", aw.Connectionconfig},
			{"GET", "/adminweb/connectionconfig", aw.ConnectionManagement},

			{"GET", "/adminweb/spiderinfo", aw.SpiderInfo},

			{"GET", "/adminweb/vpc/multi", aw.VPCSubnetManagementMulti},
			{"GET", "/adminweb/vpc-zoneinfo", aw.VPCZoneInfo},
			{"GET", "/adminweb/vpc/:ConnectConfig", aw.VPCSubnetManagement},
			{"GET", "/adminweb/vpcmgmt/:ConnectConfig", aw.VPCMgmt},
			{"GET", "/adminweb/securitygroup/multi", aw.SecurityGroupManagementMulti},
			{"GET", "/adminweb/securitygroup/:ConnectConfig", aw.SecurityGroupManagement},
			{"GET", "/adminweb/securitygroupmgmt/:ConnectConfig", aw.SecurityGroupMgmt},
			{"GET", "/adminweb/keypair/multi", aw.KeyPairManagementMulti},
			{"GET", "/adminweb/keypair/:ConnectConfig", aw.KeyPairManagement},
			{"GET", "/adminweb/keypairmgmt/:ConnectConfig", aw.KeyPairMgmt},
			{"GET", "/adminweb/vm/multi", aw.VMManagementMulti},
			{"GET", "/adminweb/vm-createinfo", aw.VMCreateInfo},
			{"POST", "/adminweb/fanout", aw.Fanout},
			{"GET", "/adminweb/vm/:ConnectConfig", aw.VMManagement},
			{"GET", "/adminweb/vmmgmt/:ConnectConfig", aw.VMMgmt},
			{"GET", "/adminweb/vmaccelerator/:ConnectConfig", aw.VMAccelerators},
			{"GET", "/adminweb/nlb/multi", aw.NLBManagementMulti},
			{"GET", "/adminweb/nlb-createinfo", aw.NLBCreateInfo},
			{"GET", "/adminweb/nlb/:ConnectConfig", aw.NLBManagement},
			{"GET", "/adminweb/nlbmgmt/:ConnectConfig", aw.NLBMgmt},
			{"GET", "/adminweb/disk/multi", aw.DiskManagementMulti},
			{"GET", "/adminweb/disk/:ConnectConfig", aw.DiskManagement},
			{"GET", "/adminweb/publicip/:ConnectConfig", aw.PublicIPManagement},
			{"GET", "/adminweb/nic/:ConnectConfig", aw.NICManagement},
			{"GET", "/adminweb/topology-all", aw.TopologyAllManagement},
			{"GET", "/adminweb/topology-conns", aw.TopologyConnections},
			{"GET", "/adminweb/topology-data/:ConnectConfig", aw.TopologyConnData},
			{"GET", "/adminweb/topology/:ConnectConfig", aw.TopologyManagement},
			{"GET", "/adminweb/dns/:ConnectConfig", aw.DNSZoneManagement},

			//----------Topology Layout (MetaDB persistence, multi-version)
			{"GET", "/topology/layout", ListTopologyLayouts},       // list all versions
			{"GET", "/topology/layout/version", GetTopologyLayout}, // get one version (full)
			{"POST", "/topology/layout", SaveTopologyLayout},       // save/upsert a version
			{"DELETE", "/topology/layout", DeleteTopologyLayout},   // delete one version
			{"GET", "/adminweb/diskmgmt/:ConnectConfig", aw.DiskMgmt},
			{"GET", "/adminweb/cluster/multi", aw.ClusterManagementMulti},
			{"GET", "/adminweb/cluster-createinfo", aw.ClusterCreateInfo},
			{"GET", "/adminweb/cluster/:ConnectConfig", aw.ClusterManagement},
			{"GET", "/adminweb/clustermgmt/:ConnectConfig", aw.ClusterMgmt},
			{"GET", "/adminweb/myimage/multi", aw.MyImageManagementMulti},
			{"GET", "/adminweb/myimage/:ConnectConfig", aw.MyImageManagement},
			{"GET", "/adminweb/myimagemgmt/:ConnectConfig", aw.MyImageMgmt},
			{"GET", "/adminweb/vmimage/:ConnectConfig", aw.VMImage},
			{"GET", "/adminweb/vmspec/:ConnectConfig", aw.VMSpec},
			{"GET", "/adminweb/dbspec/:ConnectConfig", aw.DBSpec},
			{"GET", "/adminweb/regionzone/:ConnectConfig", aw.RegionZone},
			{"GET", "/adminweb/priceinfo/:ConnectConfig", aw.PriceInfoRequest},
			{"GET", "/adminweb/quota/:ConnectConfig", aw.Quota},
			{"GET", "/adminweb/quotaservicetype/:ConnectConfig", aw.QuotaServiceTypeList},
			{"GET", "/adminweb/quotalist/:ServiceType/:ConnectConfig", aw.QuotaList},
			{"GET", "/adminweb/priceinfotablelist/:ProductFamily/:RegionName/:ConnectConfig", aw.PriceInfoTableList},
			// download price info with JSON file
			{"GET", "/adminweb/priceinfo/download/:FileName", aw.DownloadPriceInfo},

			{"GET", "/adminweb/s3/multi", aw.S3ManagementMulti},
			{"GET", "/adminweb/s3/:ConnectConfig", aw.S3Management},

			{"GET", "/adminweb/filesystem/:ConnectConfig", aw.FileSystemManagement},

			{"GET", "/adminweb/rdbms/multi", aw.RDBMSManagementMulti},
			{"GET", "/adminweb/rdbms-createinfo", aw.RDBMSCreateInfo},
			{"GET", "/adminweb/rdbms/:ConnectConfig", aw.RDBMSManagement},

			//-- RDBMS SQL Proxy (for AdminWeb DB management)
			{"POST", "/adminweb/rdbms/:Name/sql/connect", aw.RDBMSTestConnection},
			{"POST", "/adminweb/rdbms/:Name/sql/security/secure-transport", aw.RDBMSSecureTransportStatus},
			{"POST", "/adminweb/rdbms/:Name/sql/databases", aw.RDBMSListDatabases},
			{"POST", "/adminweb/rdbms/:Name/sql/databases/create", aw.RDBMSCreateDatabase},
			{"POST", "/adminweb/rdbms/:Name/sql/databases/:DBName/drop", aw.RDBMSDropDatabase},
			{"POST", "/adminweb/rdbms/:Name/sql/tables", aw.RDBMSListTables},
			{"POST", "/adminweb/rdbms/:Name/sql/tables/create", aw.RDBMSCreateTable},
			{"POST", "/adminweb/rdbms/:Name/sql/tables/:TableName/describe", aw.RDBMSDescribeTable},
			{"POST", "/adminweb/rdbms/:Name/sql/tables/:TableName/drop", aw.RDBMSDropTable},
			{"POST", "/adminweb/rdbms/:Name/sql/tables/:TableName/rows", aw.RDBMSListRows},
			{"POST", "/adminweb/rdbms/:Name/sql/tables/:TableName/rows/insert", aw.RDBMSInsertRow},
			{"POST", "/adminweb/rdbms/:Name/sql/tables/:TableName/rows/delete", aw.RDBMSDeleteRow},

			//----------SSH WebTerminal Handler
			{"GET", "/adminweb/sshwebterminal/ws", aw.HandleWebSocket}, //----------WebMon Handler
			{"GET", "/adminweb/vmmon", aw.VMMointoring},
			{"GET", "/adminweb/spiderlet/vmmon", aw.SpiderletVMMointoring},
		}

		routes = append(routes, adminWebRoutes...)
	}

	return routes
}

// getStatelessRoutes returns the Stateless Mode route set: no ConnectionName-based management APIs
// (Driver/Credential/Region/ConnectionConfig registration, AdminWeb), only operational
// endpoints plus the Stateless resource APIs, which take Provider/Credential/Region inline and
// persist no IID mapping.
func getStatelessRoutes() []route {
	routes := []route{
		//----------EndpointInfo
		{"GET", "/endpointinfo", endpointInfo},

		//---------- Server VersionInfo
		{"GET", "/ver", versionInfo},
		{"GET", "/version", versionInfo},

		//----------healthcheck
		{"GET", "/healthcheck", healthCheck},
		{"GET", "/health", healthCheck},
		{"GET", "/ping", healthCheck},
		{"GET", "/readyz", healthCheck},

		//----------CloudOS
		{"GET", "/cloudos", ListCloudOS},

		//----------CloudDriver CapabilityInfo
		{"GET", "/driver/capability", GetDriverCapability},

		//----------Stateless VPC/Subnet Handler (no ConnectionName, no IID mapping persisted)
		{"POST", "/stateless/vpc", StatelessCreateVPC},
		{"GET", "/stateless/vpc", StatelessListVPC},
		{"GET", "/stateless/vpc/:SystemId", StatelessGetVPC},
		// POST aliases of the two reads above, same handlers: browsers' fetch()/XHR either
		// reject or silently drop a body on GET, but List/Get read Provider/CredentialInfo/
		// RegionInfo from the body (can't go in the URL - CredentialInfo carries secrets).
		// curl/Swagger/scripts can keep using GET+body; AdminWeb uses these POST paths.
		{"POST", "/stateless/vpc/query", StatelessListVPC},
		{"POST", "/stateless/vpc/:SystemId/query", StatelessGetVPC},
		{"DELETE", "/stateless/vpc/:SystemId", StatelessDeleteVPC},
		{"POST", "/stateless/vpc/:SystemId/subnet", StatelessAddSubnet},
		{"DELETE", "/stateless/vpc/:SystemId/subnet/:SubnetSystemId", StatelessRemoveSubnet},
	}

	// AdminWeb + Swagger (conditional, mirrors getRoutes()'s managed-mode block). The shell
	// (main page, login/session, left menu, body frame) is shared code, but LeftMenu/BodyFrame
	// use Stateless-specific handlers+templates (admin-web/stateless/*) since the managed-mode
	// ones hard-code a ConnectionName selection flow. Every future Stateless resource page
	// (SecurityGroup, VM, ...) gets its own route here under /adminweb/stateless/<resource>.
	if adminWebEnabled {
		adminWebRoutes := []route{
			//----------Swagger
			{"GET", "/api", func(c echo.Context) error {
				return c.Redirect(http.StatusMovedPermanently, "/spider/api/index.html")
			}},
			{"GET", "/api/", echoSwagger.EchoWrapHandler(echoSwagger.DocExpansion("none"))},
			{"GET", "/api/*", echoSwagger.EchoWrapHandler(echoSwagger.DocExpansion("none"))},

			//----------AdminWeb shell (shared with managed mode)
			{"GET", "/adminweb", aw.MainPage},
			{"GET", "/adminweb/", aw.MainPage},
			{"GET", "/adminweb/authinfo", aw.AuthInfo},
			{"POST", "/adminweb/login", aw.Login},
			{"GET", "/adminweb/logout", aw.Logout},

			//----------AdminWeb shell (Stateless-specific: no ConnectionName selection)
			{"GET", "/adminweb/left_menu", awsl.LeftMenu},
			{"GET", "/adminweb/body_frame", awsl.BodyFrame},

			//----------Stateless resource pages
			{"GET", "/adminweb/stateless/vpc", awsl.VPCManagement},
		}
		routes = append(routes, adminWebRoutes...)
	}

	return routes
}

func RunServer() {
	//======================================= setup routes
	routes := getRoutes()

	//======================================= setup routes

	// Run API Server
	ApiServer(routes)

}

func RunTLSServer(certFile, keyFile, caCertFile string, port int) {
	e := echo.New()
	e.Logger.SetLevel(lblog.ERROR) // Set logging level to ERROR only

	// Recovery middleware for handling panics
	e.Use(middleware.Recover())

	e.GET("/getcredentials/:ConnectionName", GetCloudDriverAndConnectionInfoTLS)

	// Load CA certificate
	caCert, err := ioutil.ReadFile(caCertFile)
	if err != nil {
		fmt.Println("Failed to read CA certificate:", err)
		// return
	}

	// Set up CA certificate pool
	caCertPool := x509.NewCertPool()
	caCertPool.AppendCertsFromPEM(caCert)

	// Configure TLS settings
	tlsConfig := &tls.Config{
		ClientCAs:          caCertPool,
		ClientAuth:         tls.RequireAndVerifyClientCert,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: false,
	}

	// Bind to localhost only (127.0.0.1), external clients cannot connect
	address := fmt.Sprintf("127.0.0.1:%d", port)
	server := &http.Server{
		Addr:      address,
		Handler:   e,
		TLSConfig: tlsConfig,
	}

	fmt.Printf("[CB-Spider] TLS server running... https://%s\n", address)

	// Start TLS server
	err = server.ListenAndServeTLS(certFile, keyFile)
	if err != nil {
		fmt.Printf("[CB-Spider] Failed to start TLS server: %v\n", err)
	}
}

type bodyDumpResponseWriter struct {
	io.Writer
	http.ResponseWriter
}

func (w *bodyDumpResponseWriter) Write(b []byte) (int, error) {
	return w.Writer.Write(b)
}

// ================ REST API Server: setup & start
func ApiServer(routes []route) {
	e := echo.New()

	// Middleware
	e.Use(middleware.CORS())
	e.Use(middleware.Logger())
	e.Use(middleware.Recover())
	// Remove trailing slash middleware (skips S3 API paths — trailing slash is significant for AWS4 signing)
	e.Pre(customRemoveTrailingSlash())

	// Custom logging for S3 API requests
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			// Check for S3 API requests (both AWS signature and /spider/s3 path)
			if strings.HasPrefix(c.Request().Header.Get("Authorization"), "AWS4-HMAC-SHA256") ||
				strings.HasPrefix(c.Request().URL.Path, "/spider/s3") {

				// Capture the response body
				resBody := new(bytes.Buffer)
				mw := io.MultiWriter(c.Response().Writer, resBody)
				writer := &bodyDumpResponseWriter{Writer: mw, ResponseWriter: c.Response().Writer}
				c.Response().Writer = writer

				err := next(c)
				if c.Response().Status < 300 {
					cblog.Debugf("Response Body: %s", resBody.String())
				}

				return err
			}
			return next(c)
		}
	})

	cbspiderRoot := os.Getenv("CBSPIDER_ROOT")

	// for HTTP Access Log
	e.Logger.SetOutput(&lumberjack.Logger{
		Filename:   cbspiderRoot + "/log/http-access.log",
		MaxSize:    10, // megabytes
		MaxBackups: 10, // number of backups
		MaxAge:     31, // days
	})

	SPIDER_USERNAME := os.Getenv("SPIDER_USERNAME")
	SPIDER_PASSWORD := os.Getenv("SPIDER_PASSWORD")

	// SkipAuthPaths defines paths to skip authentication
	SkipAuthPaths := map[string]bool{
		"/spider/endpointinfo": true,
		"/spider/version":      true,
		"/spider/ver":          true,
		"/spider/healthcheck":  true,
		"/spider/health":       true,
		"/spider/ping":         true,
		"/spider/readyz":       true,
	}

	// Validate API credentials
	if SPIDER_USERNAME == "" || SPIDER_PASSWORD == "" {
		log.Fatal("[AUTH ERROR] SPIDER_USERNAME and SPIDER_PASSWORD must both be set in setup.env. Server cannot start without authentication.")
	}

	cblog.Info("**** Rest Auth Enabled ****")
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			reqPath := c.Request().URL.Path
			// Skip auth for specific paths
			if SkipAuthPaths[reqPath] {
				return next(c)
			}
			if strings.HasPrefix(reqPath, "/spider/adminweb") {
				return next(c)
			}
			if strings.HasPrefix(reqPath, "/spider/api") {
				return next(c)
			}
			// Check Basic Auth header
			auth := c.Request().Header.Get(echo.HeaderAuthorization)
			if auth == "" {
				return c.JSON(http.StatusUnauthorized, map[string]string{"message": "Unauthorized"})
			}
			// S3 API paths use AWS4-HMAC-SHA256 authentication (S3-compatible)
			if strings.HasPrefix(reqPath, "/spider/s3") && strings.HasPrefix(auth, "AWS4-HMAC-SHA256") {
				// JSON format requests: no signature verification (CB-Spider internal clients)
				accept := c.Request().Header.Get("Accept")
				// application/xml in Accept takes priority over application/json
				isJSON := !strings.Contains(accept, "application/xml") &&
					(strings.Contains(accept, "application/json") ||
						strings.ToLower(c.QueryParam("format")) == "json")
				if isJSON {
					return next(c)
				}
				// XML (S3-compatible) format: require full AWS4 signature
				s3authForbidden := func(code, msg string) error {
					c.Response().Header().Set("Content-Type", "application/xml; charset=utf-8")
					return c.String(http.StatusForbidden,
						`<?xml version="1.0" encoding="UTF-8"?><Error><Code>`+code+`</Code><Message>`+msg+`</Message></Error>`)
				}
				if !isFullAWS4Auth(auth) {
					cblog.Warnf("S3 AWS4 incomplete signature rejected [%s %s]", c.Request().Method, reqPath)
					return s3authForbidden("InvalidAccessKeyId", "The Access Key Id you provided does not exist.")
				}
				info, err := parseAWS4AuthInfo(auth)
				if err != nil {
					cblog.Warnf("S3 AWS4 auth parse failed [%s %s]: %v", c.Request().Method, reqPath, err)
					return s3authForbidden("InvalidAccessKeyId", "Unable to parse Authorization header.")
				}
				username, _ := splitAccessKey(info.AccessKey)
				// Always verify username: access key must be in "username@connectionName" format
				if subtle.ConstantTimeCompare([]byte(username), []byte(SPIDER_USERNAME)) != 1 {
					cblog.Warnf("S3 AWS4 username mismatch [%s %s]: got %q", c.Request().Method, reqPath, username)
					return s3authForbidden("InvalidAccessKeyId", "The Access Key Id you provided does not exist.")
				}
				// Verify AWS4 signature using SPIDER_PASSWORD as the secret key
				if err := verifyAWS4Signature(c.Request(), auth, SPIDER_PASSWORD); err != nil {
					cblog.Warnf("S3 AWS4 signature mismatch [%s %s]: %v", c.Request().Method, reqPath, err)
					return s3authForbidden("SignatureDoesNotMatch",
						"The request signature we calculated does not match the signature you provided. "+
							"Check your Secret Access Key and signing method.")
				}
				return next(c)
			}
			const prefix = "Basic "
			if !strings.HasPrefix(auth, prefix) {
				return c.JSON(http.StatusUnauthorized, map[string]string{"message": "Unauthorized"})
			}
			decoded, err := base64.StdEncoding.DecodeString(auth[len(prefix):])
			if err != nil {
				return c.JSON(http.StatusUnauthorized, map[string]string{"message": "Unauthorized"})
			}
			parts := strings.SplitN(string(decoded), ":", 2)
			if len(parts) != 2 {
				return c.JSON(http.StatusUnauthorized, map[string]string{"message": "Unauthorized"})
			}
			// Be careful to use constant time comparison to prevent timing attacks
			if subtle.ConstantTimeCompare([]byte(parts[0]), []byte(SPIDER_USERNAME)) == 1 &&
				subtle.ConstantTimeCompare([]byte(parts[1]), []byte(SPIDER_PASSWORD)) == 1 {
				return next(c)
			}
			return c.JSON(http.StatusUnauthorized, map[string]string{"message": "Unauthorized"})
		}
	})

	// AdminWeb session-based auth middleware (protects adminweb pages after BasicAuth skip)
	e.Use(aw.AdminWebSessionMiddleware)

	for _, route := range routes {
		spiderPath := "/spider" + route.path
		switch route.method {
		case "POST":
			e.POST(spiderPath, route.function)
		case "GET":
			e.GET(spiderPath, route.function)
		case "PUT":
			e.PUT(spiderPath, route.function)
		case "DELETE":
			e.DELETE(spiderPath, route.function)
		case "HEAD":
			e.HEAD(spiderPath, route.function)
		}
	}

	// AdminWeb static files (conditional)
	if adminWebEnabled {
		// for spider logo
		e.Static("/spider/adminweb/images", filepath.Join(cbspiderRoot, "api-runtime/rest-runtime/admin-web/images"))

		// for admin-web
		e.File("/spider/adminweb/html/priceinfo-filter-gen.html", cbspiderRoot+"/api-runtime/rest-runtime/admin-web/html/priceinfo-filter-gen.html")

		// for WebTerminal
		e.Static("/spider/adminweb/static", filepath.Join(cbspiderRoot, "api-runtime/rest-runtime/admin-web/static"))
	}

	e.HideBanner = true
	e.HidePort = true

	spiderBanner()

	httpServerPort := cr.ServerPort
	if cr.ServerIPorName == "localhost" || cr.ServerIPorName == "127.0.0.1" {
		// Bind to localhost only (127.0.0.1), external clients cannot connect
		httpServerPort = cr.ServerIPorName + cr.ServerPort
	}

	server := &http.Server{
		Addr: httpServerPort,
		//ReadTimeout:    6000 * time.Second, // Increase the maximum duration of reading the entire request
		//WriteTimeout:   6000 * time.Second, // Increase the maximum duration of writing the entire response
		//IdleTimeout:    6000 * time.Second, // Increase the maximum duration of idle keep-alive connections
		MaxHeaderBytes: 500 * 1024 * 1024, // Increase the maximum header size allowed by the server
		ErrorLog:       log.New(os.Stderr, "HTTP SERVER ERROR: ", log.LstdFlags),
	}

	if err := e.StartServer(server); err != nil {
		cblog.Fatalf("Failed to start the server: %v", err)
	}
}

// ================ Endpoint Info
func endpointInfo(c echo.Context) error {
	cblog.Info("call endpointInfo()")

	// Use the same banner string as spiderBanner()
	endpointInfo := getSpiderBannerString()

	// gRPCServer := "grpc://" + cr.ServiceIPorName + cr.GoServicePort
	// endpointInfo += fmt.Sprintf("     - Go   API: %s\n", gRPCServer)

	return c.String(http.StatusOK, endpointInfo)
}

// ================ Version Info
// func versionInfo(c echo.Context) error {
// 	cblog.Info("call versionInfo()")

// 	versionInfo := fmt.Sprintf("\n  <CB-Spider> Multi-Cloud Infrastructure Federation Framework\n")
// 	versionInfo += fmt.Sprintf("     - Version: %s\n", ar.Version)
// 	versionInfo += fmt.Sprintf("     - Git Commit SHA: %s\n", ar.CommitSHA)
// 	versionInfo += fmt.Sprintf("     - Build Timestamp: %s\n", ar.BuildTime)
// 	versionInfo += fmt.Sprintf("     - Server Started At: %s\n", cr.StartTime)

//		return c.String(http.StatusOK, versionInfo)
//	}
//
// VersionInfoResponse represents the response body for the versionInfo API.
type VersionInfoResponse struct {
	Version string `json:"Version" example:"CB-Spider v0.10.2-22"`
}

var spiderVersionInfo = VersionInfoResponse{}

func SetVersionInfo(version string) {
	spiderVersionInfo.Version = "CB-Spider " + version
}

// versionInfo godoc
// @ID version-info
// @Summary Get Version Information
// @Description Retrieves the version information of CB-Spider.
// @Tags [Version]
// @Accept  json
// @Produce  json
// @Success 200 {object} VersionInfoResponse "Version information retrieved successfully"
// @Failure 500 {object} SimpleMsg "Internal Server Error"
// @Router /version [get]
func versionInfo(c echo.Context) error {
	cblog.Info("call versionInfo()")

	return c.JSON(http.StatusOK, spiderVersionInfo)
}

// HealthCheckResponse represents the response body for the healthCheck API.
type HealthCheckResponse struct {
	Message string `json:"message" validate:"required" example:"CB-Spider is ready"`
}

// healthCheck godoc
// @ID health-check-healthcheck
// @Summary Perform Health Check
// @Description Checks the health of CB-Spider service and its dependencies via /healthcheck endpoint. 🕷️ [[User Guide](https://github.com/cloud-barista/cb-spider/wiki/Readiness-Check-Guide)]
// @Tags [Health Check]
// @Accept  json
// @Produce  json
// @Success 200 {object} HealthCheckResponse "Service is ready"
// @Failure 503 {object} SimpleMsg "Service Unavailable"
// @Router /healthcheck [get]
func healthCheckHealthCheck(c echo.Context) error {
	return healthCheck(c)
}

// healthCheck godoc
// @ID health-check-health
// @Summary Perform Health Check
// @Description Checks the health of CB-Spider service and its dependencies via /health endpoint. 🕷️ [[User Guide](https://github.com/cloud-barista/cb-spider/wiki/Readiness-Check-Guide)]
// @Tags [Health Check]
// @Accept  json
// @Produce  json
// @Success 200 {object} HealthCheckResponse "Service is ready"
// @Failure 503 {object} SimpleMsg "Service Unavailable"
// @Router /health [get]
func healthCheckHealth(c echo.Context) error {
	return healthCheck(c)
}

// healthCheck godoc
// @ID health-check-ping
// @Summary Perform Health Check
// @Description Checks the health of CB-Spider service and its dependencies via /ping endpoint. 🕷️ [[User Guide](https://github.com/cloud-barista/cb-spider/wiki/Readiness-Check-Guide)]
// @Tags [Health Check]
// @Accept  json
// @Produce  json
// @Success 200 {object} HealthCheckResponse "Service is ready"
// @Failure 503 {object} SimpleMsg "Service Unavailable"
// @Router /ping [get]
func healthCheckPing(c echo.Context) error {
	return healthCheck(c)
}

// healthCheck godoc
// @ID health-check-readyz
// @Summary Perform Health Check
// @Description Checks the health of CB-Spider service and its dependencies via /readyz endpoint. 🕷️ [[User Guide](https://github.com/cloud-barista/cb-spider/wiki/Readiness-Check-Guide)]
// @Tags [Health Check]
// @Accept  json
// @Produce  json
// @Success 200 {object} HealthCheckResponse "Service is ready"
// @Failure 503 {object} SimpleMsg "Service Unavailable"
// @Router /readyz [get]
func healthCheckReadyz(c echo.Context) error {
	return healthCheck(c)
}

func customRemoveTrailingSlash() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			req := c.Request()
			url := req.URL
			path := url.Path

			// Skip Swagger UI paths — Swagger UI requires trailing slash for proper redirect.
			if strings.HasPrefix(path, "/spider/api") {
				return next(c)
			}

			// For S3 API paths: strip trailing slash for router matching, but preserve the
			// original path in a header so AWS4 signature verification can use the exact path
			// the client signed (clients like S3 Browser always include the trailing slash).
			// Exception: /spider/s3/ is the ListBuckets root — keep its trailing slash so it
			// matches the dedicated GET /s3/ route.
			if strings.HasPrefix(path, "/spider/s3") {
				if path != "/spider/s3/" && strings.HasSuffix(path, "/") {
					req.Header.Set("X-Spider-S3-Signing-Path", path)
					url.Path = strings.TrimSuffix(path, "/")
				}
				return next(c)
			}

			if len(path) > 1 && strings.HasSuffix(path, "/") {
				redirectPath := path[:len(path)-1]
				if url.RawQuery != "" {
					redirectPath += "?" + url.RawQuery
				}
				return c.Redirect(http.StatusMovedPermanently, redirectPath)
			}

			return next(c)
		}
	}
}

// Common health check logic
func healthCheck(c echo.Context) error {
	// check database connection
	err := infostore.Ping()
	if err != nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, err.Error())
	}

	return c.JSON(http.StatusOK, map[string]string{"message": "CB-Spider is ready"})
}

// getSpiderBannerString returns the spider banner as a string
func getSpiderBannerString() string {
	var bannerStr string
	bannerStr += "\n  <CB-Spider> Multi-Cloud Unified Interface Framework >> One-Code, Multi-Cloud\n"

	restAPIURL := "http://" + cr.ServiceIPorName + cr.ServicePort + "/spider"
	// AdminWeb and Swagger (conditional)
	if adminWebEnabled {
		bannerStr += fmt.Sprintf("     - AdminWeb: %s/adminweb\n", restAPIURL)
		bannerStr += fmt.Sprintf("     - Swagger UI: %s/api\n", restAPIURL)
	} else {
		// When AdminWeb is disabled, show health check and version info endpoints
		bannerStr += fmt.Sprintf("     - REST API: %s\n", restAPIURL)
		bannerStr += fmt.Sprintf("     - Health: %s/readyz\n", restAPIURL)
	}
	bannerStr += fmt.Sprintf("     - Version: %s/ver\n", restAPIURL)

	return bannerStr
}

func spiderBanner() {
	fmt.Print(getSpiderBannerString())
}

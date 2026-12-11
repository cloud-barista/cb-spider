// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by jazmandorf@gmail.com MZC

package gcp

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"time"

	cblogger "github.com/cloud-barista/cb-log"
	"github.com/sirupsen/logrus"

	gcpcon "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/gcp/connect"
	profile "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/gcp/profile"
	gcps "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/gcp/resources"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	ires "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	icon "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/connect"

	goo "golang.org/x/oauth2/google"

	filestore "cloud.google.com/go/filestore/apiv1"
	"google.golang.org/api/cloudbilling/v1"
	cbb "google.golang.org/api/cloudbilling/v1beta"
	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/container/v1"
	dns "google.golang.org/api/dns/v1"
	"google.golang.org/api/option"
	sqladmin "google.golang.org/api/sqladmin/v1beta4"
)

var cblog *logrus.Logger

func init() {
	cblog = cblogger.GetLogger("CLOUD-BARISTA")
}

type GCPDriver struct {
}

func (GCPDriver) GetDriverVersion() string {
	return "GCP DRIVER Version 1.0"
}

func (GCPDriver) GetDriverCapability() idrv.DriverCapabilityInfo {
	var drvCapabilityInfo idrv.DriverCapabilityInfo

	drvCapabilityInfo.ZoneBasedControl = true

	drvCapabilityInfo.RegionZoneHandler = true
	drvCapabilityInfo.PriceInfoHandler = true
	drvCapabilityInfo.ImageHandler = true
	drvCapabilityInfo.VMSpecHandler = true

	drvCapabilityInfo.VPCHandler = true
	drvCapabilityInfo.SecurityHandler = true
	drvCapabilityInfo.KeyPairHandler = true
	drvCapabilityInfo.VMHandler = true
	drvCapabilityInfo.DiskHandler = true
	drvCapabilityInfo.MyImageHandler = true
	drvCapabilityInfo.NLBHandler = true
	drvCapabilityInfo.ClusterHandler = true

	drvCapabilityInfo.TagHandler = true
	// ires.VPC, ires.SUBNET, ires.SG, ires.KEY, ires.NLB
	drvCapabilityInfo.TagSupportResourceType = []ires.RSType{ires.VM, ires.DISK, ires.MYIMAGE, ires.CLUSTER, ires.RDBMS}

	drvCapabilityInfo.QuotaInfoHandler = true

	drvCapabilityInfo.RDBMSHandler = true
	drvCapabilityInfo.DBSpecHandler = true
	drvCapabilityInfo.RDBMSMySQLHandler = true
	drvCapabilityInfo.RDBMSMariaDBHandler = false    // not implemented: GCP Cloud SQL does not support mariadb
	drvCapabilityInfo.RDBMSPostgreSQLHandler = false // implemented but not yet validated
	drvCapabilityInfo.PublicIPHandler = true
	drvCapabilityInfo.NICHandler = false

	drvCapabilityInfo.DNSHandler = true

	drvCapabilityInfo.VPC_CIDR = false

	return drvCapabilityInfo
}

// ValidateCredential checks the credential by issuing a token and getting the project.
func (driver *GCPDriver) ValidateCredential(credentialInfo idrv.CredentialInfo) error {
	ctx, vmClient, err := getVMClient(credentialInfo)
	if err != nil {
		return err
	}
	_, err = vmClient.Projects.Get(credentialInfo.ProjectID).Context(ctx).Do()
	return err
}

func (driver *GCPDriver) ConnectCloud(connectionInfo idrv.ConnectionInfo) (icon.CloudConnection, error) {
	// 1. get info of credential and region for Test A Cloud from connectionInfo.
	// 2. create a client object(or service  object) of Test A Cloud with credential info.
	// 3. create CloudConnection Instance of "connect/TDA_CloudConnection".
	// 4. return CloudConnection Interface of TDA_CloudConnection.

	// Initialize Logger
	gcps.InitLog()

	Ctx, VMClient, err := getVMClient(connectionInfo.CredentialInfo)

	cblog.Debug("################## getVMClient ##################")
	cblog.Debug("getVMClient")
	cblog.Debug("################## getVMClient ##################")
	if err != nil {
		return nil, err
	}
	//Ctx2, containerClient, err := getContainerClient(connectionInfo.CredentialInfo)
	_, containerClient, err := getContainerClient(connectionInfo.CredentialInfo)
	cblog.Debug("################## getContainerClient ##################")
	cblog.Debug("getContainerClient")
	cblog.Debug("################## getContainerClient ##################")
	if err != nil {
		return nil, err
	}

	_, billingCatalogClient, err := getBillingCatalogClient(connectionInfo.CredentialInfo)
	cblog.Debug("################## getBillingCatalogClient ##################")
	cblog.Debug("getBillingCatalogClient")
	cblog.Debug("################## getBillingCatalogClient ##################")
	if err != nil {
		return nil, err
	}

	_, costEstimationClient, err := getCostEstimationClient(connectionInfo.CredentialInfo)
	cblog.Debug("################## getCostEstimationClient ##################")
	cblog.Debug("getCostEstimationClient")
	cblog.Debug("################## getCostEstimationClient ##################")
	if err != nil {
		return nil, err
	}

	_, filestoreClient, err := getFilestoreClient(connectionInfo.CredentialInfo)
	cblog.Debug("################## getFilestoreClient ##################")
	cblog.Debug("getFilestoreClient")
	cblog.Debug("################## getFilestoreClient ##################")
	if err != nil {
		return nil, err
	}

	iConn := gcpcon.GCPCloudConnection{
		Region:              connectionInfo.RegionInfo,
		Credential:          connectionInfo.CredentialInfo,
		Ctx:                 Ctx,
		VMClient:            VMClient,
		ImageClient:         VMClient,
		PublicIPClient:      VMClient,
		SecurityGroupClient: VMClient,
		// VNetClient:          VMClient,
		// VNicClient:          VMClient,
		SubnetClient:         VMClient,
		VMSpecClient:         VMClient,
		VPCClient:            VMClient,
		RegionZoneClient:     VMClient,
		ContainerClient:      containerClient,
		BillingCatalogClient: billingCatalogClient,
		CostEstimationClient: costEstimationClient,
		FilestoreClient:      filestoreClient,
	}

	// Cloud SQL Admin client - initialize after connection struct
	sqlAdminClient, err := getSQLAdminClient(connectionInfo.CredentialInfo)
	if err != nil {
		cblog.Warn("Could not create Cloud SQL Admin client: ", err)
	} else {
		iConn.SQLAdminClient = sqlAdminClient
	}

	// Cloud DNS client - initialize after connection struct
	_, dnsClient, err := getDNSClient(connectionInfo.CredentialInfo)
	if err != nil {
		cblog.Warn("Could not create Cloud DNS client: ", err)
	} else {
		iConn.DNSClient = dnsClient
	}

	//cblog.Info("################## resource ConnectionInfo ##################")
	//cblog.Info("iConn : ", iConn)
	//cblog.Info("################## resource ConnectionInfo ##################")
	return &iConn, nil
}

// authorization scopes : https://developers.google.com/identity/protocols/oauth2/scopes
// cloud-platform, cloud-platform.read-only, compute, compute.readonly

// auth scope : compute
// 아래에서 cloud-platform을 사용하는데 vmClient 대체가 되는지 확인 필요.
// gcpHTTPRequestTimeout bounds each API request, so that a request that never gets
// a response does not block the caller (and the locks it holds) forever.
// The handlers use context.Background(), which has no deadline.
const gcpHTTPRequestTimeout = 5 * time.Minute

func withRequestTimeout(client *http.Client) *http.Client {
	client.Timeout = gcpHTTPRequestTimeout
	return client
}

func getVMClient(credential idrv.CredentialInfo) (context.Context, *compute.Service, error) {
	gcpType := "service_account"
	data := make(map[string]string)

	data["type"] = gcpType
	data["private_key"] = credential.PrivateKey
	data["client_email"] = credential.ClientEmail

	res, _ := json.Marshal(data)
	authURL := "https://www.googleapis.com/auth/compute"

	conf, err := goo.JWTConfigFromJSON(res, authURL)
	if err != nil {
		return nil, nil, err
	}

	var client *http.Client
	if os.Getenv("CALL_COUNT") != "" {
		// If CALL_COUNT environment variable is set, use the custom counting client.
		countingClient := profile.NewCountingClient()
		// Use the OAuth2 transport with the custom client to ensure authentication.
		client = &http.Client{
			Transport: profile.NewOauth2Transport(countingClient.Transport, conf.TokenSource(context.Background())),
			Timeout:   gcpHTTPRequestTimeout,
		}
	} else {
		// Use the default client if CALL_COUNT is not set.
		client = withRequestTimeout(conf.Client(context.Background()))
	}

	vmClient, err := compute.New(client)
	if err != nil {
		return nil, nil, err
	}

	ctx := context.Background()
	return ctx, vmClient, nil
}

// auth scope : cloud-platform
func getContainerClient(credential idrv.CredentialInfo) (context.Context, *container.Service, error) {

	// GCP 는  ClientSecret에
	gcpType := "service_account"
	data := make(map[string]string)

	data["type"] = gcpType
	data["private_key"] = credential.PrivateKey
	data["client_email"] = credential.ClientEmail

	//cblog.Debug("################## data ##################")
	//cblog.Debug("data to json : ", data)
	//cblog.Debug("################## data ##################")

	res, _ := json.Marshal(data)
	authURL := "https://www.googleapis.com/auth/cloud-platform"

	conf, err := goo.JWTConfigFromJSON(res, authURL)

	if err != nil {

		return nil, nil, err
	}

	ctx := context.Background()
	client := withRequestTimeout(conf.Client(ctx))

	containerClient, err := container.NewService(ctx, option.WithHTTPClient(client))
	if err != nil {
		return nil, nil, err
	}

	return ctx, containerClient, nil
}

func getBillingCatalogClient(credential idrv.CredentialInfo) (context.Context, *cloudbilling.APIService, error) {

	// GCP 는  ClientSecret에
	gcpType := "service_account"
	data := make(map[string]string)

	data["type"] = gcpType
	data["private_key"] = credential.PrivateKey
	data["client_email"] = credential.ClientEmail

	//cblog.Debug("################## data ##################")
	//cblog.Debug("data to json : ", data)
	//cblog.Debug("################## data ##################")
	// https://www.googleapis.com/auth/cloud-platform

	// https://www.googleapis.com/auth/cloud-billing
	res, _ := json.Marshal(data)
	//authURL := "https://www.googleapis.com/auth/cloud-platform"
	authURL := "https://www.googleapis.com/auth/cloud-billing"

	conf, err := goo.JWTConfigFromJSON(res, authURL)

	if err != nil {
		cblog.Error("JWTConfig ", conf)
		return nil, nil, err
	}

	client := withRequestTimeout(conf.Client(context.Background()))

	billingCatalogClient, err := cloudbilling.New(client)
	if err != nil {
		cblog.Error("billingCatalogClient err ", err)
		return nil, nil, err
	}

	ctx := context.Background()

	return ctx, billingCatalogClient, nil
}

func getCostEstimationClient(credential idrv.CredentialInfo) (context.Context, *cbb.Service, error) {

	// GCP 는  ClientSecret에
	gcpType := "service_account"
	data := make(map[string]string)

	data["type"] = gcpType
	data["private_key"] = credential.PrivateKey
	data["client_email"] = credential.ClientEmail

	//cblog.Debug("################## data ##################")
	//cblog.Debug("data to json : ", data)
	//cblog.Debug("################## data ##################")
	// https://www.googleapis.com/auth/cloud-platform

	// https://www.googleapis.com/auth/cloud-billing
	res, _ := json.Marshal(data)
	//authURL := "https://www.googleapis.com/auth/cloud-platform"
	authURL := "https://www.googleapis.com/auth/cloud-billing"

	conf, err := goo.JWTConfigFromJSON(res, authURL)

	if err != nil {
		cblog.Error("JWTConfig ", conf)
		return nil, nil, err
	}

	ctx := context.Background()
	client := withRequestTimeout(conf.Client(ctx))

	costEstimationClient, err := cbb.NewService(ctx, option.WithHTTPClient(client))

	if err != nil {
		cblog.Error("costEstimation Service create err ", err)
		return nil, nil, err
	}

	return ctx, costEstimationClient, nil
}

func getFilestoreClient(credential idrv.CredentialInfo) (context.Context, *filestore.CloudFilestoreManagerClient, error) {

	// GCP 는  ClientSecret에
	gcpType := "service_account"
	data := make(map[string]string)

	data["type"] = gcpType
	data["private_key"] = credential.PrivateKey
	data["client_email"] = credential.ClientEmail

	//cblog.Debug("################## data ##################")
	//cblog.Debug("data to json : ", data)
	//cblog.Debug("################## data ##################")

	res, _ := json.Marshal(data)
	authURL := "https://www.googleapis.com/auth/cloud-platform"

	conf, err := goo.JWTConfigFromJSON(res, authURL)

	if err != nil {

		return nil, nil, err
	}

	ctx := context.Background()

	filestoreClient, err := filestore.NewCloudFilestoreManagerClient(ctx, option.WithTokenSource(conf.TokenSource(ctx)))

	if err != nil {
		cblog.Error("filestore client create err ", err)
		return nil, nil, err
	}

	return ctx, filestoreClient, nil
}

// auth scope : ndev.clouddns.readwrite
func getDNSClient(credential idrv.CredentialInfo) (context.Context, *dns.Service, error) {
	gcpType := "service_account"
	data := make(map[string]string)

	data["type"] = gcpType
	data["private_key"] = credential.PrivateKey
	data["client_email"] = credential.ClientEmail

	res, _ := json.Marshal(data)
	authURL := "https://www.googleapis.com/auth/ndev.clouddns.readwrite"

	conf, err := goo.JWTConfigFromJSON(res, authURL)
	if err != nil {
		return nil, nil, err
	}

	ctx := context.Background()
	client := withRequestTimeout(conf.Client(ctx))

	dnsClient, err := dns.NewService(ctx, option.WithHTTPClient(client))
	if err != nil {
		cblog.Error("dns client create err ", err)
		return nil, nil, err
	}

	return ctx, dnsClient, nil
}

func getSQLAdminClient(credential idrv.CredentialInfo) (*sqladmin.Service, error) {
	gcpType := "service_account"
	data := make(map[string]string)

	data["type"] = gcpType
	data["private_key"] = credential.PrivateKey
	data["client_email"] = credential.ClientEmail

	res, _ := json.Marshal(data)
	authURL := "https://www.googleapis.com/auth/cloud-platform"

	conf, err := goo.JWTConfigFromJSON(res, authURL)
	if err != nil {
		return nil, err
	}

	ctx := context.Background()
	client := withRequestTimeout(conf.Client(ctx))

	sqlAdminClient, err := sqladmin.NewService(ctx, option.WithHTTPClient(client))
	if err != nil {
		return nil, err
	}

	return sqlAdminClient, nil
}

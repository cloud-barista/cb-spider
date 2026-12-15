package connect

import (
	"context"
	"errors"

	"github.com/IBM/cloud-databases-go-sdk/clouddatabasesv5"
	"github.com/IBM/go-sdk-core/v5/core"
	"github.com/IBM/platform-services-go-sdk/globalsearchv2"

	"github.com/IBM/platform-services-go-sdk/globaltaggingv1"
	"github.com/IBM/platform-services-go-sdk/resourcecontrollerv2"
	"github.com/IBM/vpc-go-sdk/vpcv1"
	cblog "github.com/cloud-barista/cb-log"
	ibmrs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ibm/resources"
	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ibm/utils/kubernetesserviceapiv1"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
)

var cblogger *logrus.Logger

func init() {
	// cblog is a global variable.
	cblogger = cblog.GetLogger("CB-SPIDER")
}

type IbmCloudConnection struct {
	CredentialInfo     idrv.CredentialInfo
	Region             idrv.RegionInfo
	VpcService         *vpcv1.VpcV1
	ClusterService     *kubernetesserviceapiv1.KubernetesServiceApiV1
	TaggingService     *globaltaggingv1.GlobalTaggingV1
	SearchService      *globalsearchv2.GlobalSearchV2
	ResourceController *resourcecontrollerv2.ResourceControllerV2
	CloudDBService     *clouddatabasesv5.CloudDatabasesV5
	// Authenticator is threaded through (rather than a pre-built DNS client) so
	// IbmDNSHandler can lazily construct its zonesv1/dnsrecordsv1 clients once a
	// CIS instance CRN is available -- see IbmDNSHandler.go's
	// getCISInstanceCRN() for why that cannot happen here yet.
	Authenticator core.Authenticator
	Ctx           context.Context
}

func (cloudConn *IbmCloudConnection) CreateImageHandler() (irs.ImageHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateImageHandler()!")
	imageHandler := ibmrs.IbmImageHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		VpcService:     cloudConn.VpcService,
		Ctx:            cloudConn.Ctx,
	}
	return &imageHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateVMHandler() (irs.VMHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateVMHandler()!")
	vmHandler := ibmrs.IbmVMHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		VpcService:     cloudConn.VpcService,
		Ctx:            cloudConn.Ctx,
		TaggingService: cloudConn.TaggingService,
		SearchService:  cloudConn.SearchService,
	}
	return &vmHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateVPCHandler() (irs.VPCHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateVPCHandler()!")
	vpcHandler := ibmrs.IbmVPCHandler{
		Region:         cloudConn.Region,
		CredentialInfo: cloudConn.CredentialInfo,
		VpcService:     cloudConn.VpcService,
		Ctx:            cloudConn.Ctx,
		TaggingService: cloudConn.TaggingService,
		SearchService:  cloudConn.SearchService,
		ClusterService: cloudConn.ClusterService,
	}
	return &vpcHandler, nil
}
func (cloudConn *IbmCloudConnection) CreateSecurityHandler() (irs.SecurityHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateSecurityHandler()!")
	securityHandler := ibmrs.IbmSecurityHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		VpcService:     cloudConn.VpcService,
		Ctx:            cloudConn.Ctx,
		TaggingService: cloudConn.TaggingService,
		SearchService:  cloudConn.SearchService,
	}
	return &securityHandler, nil
}
func (cloudConn *IbmCloudConnection) CreateKeyPairHandler() (irs.KeyPairHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateKeyPairHandler()!")
	keyPairHandler := ibmrs.IbmKeyPairHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		VpcService:     cloudConn.VpcService,
		Ctx:            cloudConn.Ctx,
		TaggingService: cloudConn.TaggingService,
		SearchService:  cloudConn.SearchService,
	}
	return &keyPairHandler, nil
}
func (cloudConn *IbmCloudConnection) CreateVMSpecHandler() (irs.VMSpecHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateVMSpecHandler()!")
	vmSpecHandler := ibmrs.IbmVmSpecHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		VpcService:     cloudConn.VpcService,
		Ctx:            cloudConn.Ctx,
	}
	return &vmSpecHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateNLBHandler() (irs.NLBHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateNLBHandler()!")
	nlbHandler := ibmrs.IbmNLBHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		VpcService:     cloudConn.VpcService,
		Ctx:            cloudConn.Ctx,
		TaggingService: cloudConn.TaggingService,
		SearchService:  cloudConn.SearchService,
	}
	return &nlbHandler, nil
}

func (cloudConn *IbmCloudConnection) IsConnected() (bool, error) {
	cblogger.Info("Ibm Cloud Driver: called IsConnected()!")
	return true, nil
}
func (cloudConn *IbmCloudConnection) Close() error {
	cblogger.Info("Ibm Cloud Driver: called Close()!")
	return nil
}

func (cloudConn *IbmCloudConnection) CreateDiskHandler() (irs.DiskHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateDiskHandler()!")
	diskHandler := ibmrs.IbmDiskHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		VpcService:     cloudConn.VpcService,
		Ctx:            cloudConn.Ctx,
		TaggingService: cloudConn.TaggingService,
		SearchService:  cloudConn.SearchService,
	}
	return &diskHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateClusterHandler() (irs.ClusterHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateClusterHandler()!")
	clusterHandler := ibmrs.IbmClusterHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		VpcService:     cloudConn.VpcService,
		ClusterService: cloudConn.ClusterService,
		Ctx:            cloudConn.Ctx,
		TaggingService: cloudConn.TaggingService,
		SearchService:  cloudConn.SearchService,
	}
	return &clusterHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateMyImageHandler() (irs.MyImageHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateMyImageHandler()!")
	myIamgeHandler := ibmrs.IbmMyImageHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		VpcService:     cloudConn.VpcService,
		Ctx:            cloudConn.Ctx,
		TaggingService: cloudConn.TaggingService,
		SearchService:  cloudConn.SearchService,
	}
	return &myIamgeHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateAnyCallHandler() (irs.AnyCallHandler, error) {
	return nil, errors.New("Ibm Driver: not implemented")
}

func (cloudConn *IbmCloudConnection) CreateRegionZoneHandler() (irs.RegionZoneHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateRegionZoneHandler()!")
	regionZoneHandler := ibmrs.IbmRegionZoneHandler{
		Region:     cloudConn.Region,
		VpcService: cloudConn.VpcService,
		Ctx:        cloudConn.Ctx,
	}
	return &regionZoneHandler, nil
}

func (cloudConn *IbmCloudConnection) CreatePriceInfoHandler() (irs.PriceInfoHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreatePriceInfoHandler()!")
	priceInfoHandler := ibmrs.IbmPriceInfoHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		VpcService:     cloudConn.VpcService,
		Ctx:            cloudConn.Ctx,
	}
	return &priceInfoHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateFileSystemHandler() (irs.FileSystemHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateFileSystemHandler()!")
	priceInfoHandler := ibmrs.IbmFileSystemHandler{
		Region:         cloudConn.Region,
		CredentialInfo: cloudConn.CredentialInfo,
		Ctx:            cloudConn.Ctx,
		VpcService:     cloudConn.VpcService,
		TaggingService: cloudConn.TaggingService,
		SearchService:  cloudConn.SearchService,
	}
	return &priceInfoHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateTagHandler() (irs.TagHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateTagHandler()!")
	TagHandler := ibmrs.IbmTagHandler{
		Region:             cloudConn.Region,
		CredentialInfo:     cloudConn.CredentialInfo,
		VpcService:         cloudConn.VpcService,
		ClusterService:     cloudConn.ClusterService,
		Ctx:                cloudConn.Ctx,
		ResourceController: cloudConn.ResourceController,
		TaggingService:     cloudConn.TaggingService,
		SearchService:      cloudConn.SearchService,
	}
	return &TagHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateQuotaInfoHandler() (irs.QuotaInfoHandler, error) {
	return nil, errors.New("IBM Cloud does not provide a Quota API: not implemented")
}

func (cloudConn *IbmCloudConnection) CreateMonitoringHandler() (irs.MonitoringHandler, error) {
	return nil, errors.New("Ibm Cloud Driver: not implemented")
}

func (cloudConn *IbmCloudConnection) CreateRDBMSHandler() (irs.RDBMSHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateRDBMSHandler()!")
	rdbmsHandler := ibmrs.IbmRDBMSHandler{
		CredentialInfo:     cloudConn.CredentialInfo,
		Region:             cloudConn.Region,
		Ctx:                cloudConn.Ctx,
		ResourceController: cloudConn.ResourceController,
		TaggingService:     cloudConn.TaggingService,
		CloudDBService:     cloudConn.CloudDBService,
	}
	return &rdbmsHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateDBSpecHandler() (irs.DBSpecHandler, error) {
	handler := ibmrs.IbmRDBMSHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		Ctx:            cloudConn.Ctx,
		CloudDBService: cloudConn.CloudDBService,
	}
	return &handler, nil
}

func (cloudConn *IbmCloudConnection) CreateDNSHandler() (irs.DNSHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreateDNSHandler()!")
	dnsHandler := ibmrs.IbmDNSHandler{
		CredentialInfo: cloudConn.CredentialInfo,
		Region:         cloudConn.Region,
		Authenticator:  cloudConn.Authenticator,
		Ctx:            cloudConn.Ctx,
	}
	return &dnsHandler, nil
}

func (cloudConn *IbmCloudConnection) CreateNICHandler() (irs.NICHandler, error) {
	handler := ibmrs.IbmNICHandler{Region: cloudConn.Region, Ctx: cloudConn.Ctx, VpcService: cloudConn.VpcService}
	return &handler, nil
}

func (cloudConn *IbmCloudConnection) CreatePublicIPHandler() (irs.PublicIPHandler, error) {
	cblogger.Info("Ibm Cloud Driver: called CreatePublicIPHandler()!")
	handler := ibmrs.IbmPublicIPHandler{
		Region:     cloudConn.Region,
		Ctx:        cloudConn.Ctx,
		VpcService: cloudConn.VpcService,
	}
	return &handler, nil
}

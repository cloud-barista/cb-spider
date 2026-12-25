// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2019.06.
// https://docs.aws.amazon.com/sdk-for-go/api/service/elbv2

package aws

import (
	"fmt"
	"os"

	acon "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/aws/connect"
	profile "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/aws/profile"
	ars "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/aws/resources"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	ires "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"

	icon "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/connect"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/credentials"
	"github.com/aws/aws-sdk-go/aws/session"
	"github.com/aws/aws-sdk-go/service/autoscaling"
	"github.com/aws/aws-sdk-go/service/cloudwatch"
	"github.com/aws/aws-sdk-go/service/costexplorer"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/efs"
	"github.com/aws/aws-sdk-go/service/eks"
	"github.com/aws/aws-sdk-go/service/elb"
	"github.com/aws/aws-sdk-go/service/elbv2"
	"github.com/aws/aws-sdk-go/service/iam"
	"github.com/aws/aws-sdk-go/service/pricing"
	"github.com/aws/aws-sdk-go/service/rds"
	"github.com/aws/aws-sdk-go/service/route53"
	"github.com/aws/aws-sdk-go/service/servicequotas"
	"github.com/aws/aws-sdk-go/service/sts"
	cblogger "github.com/cloud-barista/cb-log"
)

var cblog *logrus.Logger

func init() {
	cblog = cblogger.GetLogger("CLOUD-BARISTA")
}

type AwsDriver struct {
}

func (AwsDriver) GetDriverVersion() string {
	return "AWS DRIVER Version 1.0"
}

func (AwsDriver) GetDriverCapability() idrv.DriverCapabilityInfo {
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
	drvCapabilityInfo.FileSystemHandler = true
	drvCapabilityInfo.QuotaInfoHandler = true
	drvCapabilityInfo.RDBMSHandler = true
	drvCapabilityInfo.DBSpecHandler = true
	drvCapabilityInfo.RDBMSMySQLHandler = true
	drvCapabilityInfo.RDBMSMariaDBHandler = true
	drvCapabilityInfo.RDBMSPostgreSQLHandler = false // implemented but not yet validated
	drvCapabilityInfo.PublicIPHandler = true
	drvCapabilityInfo.NICHandler = true
	drvCapabilityInfo.DNSHandler = true

	drvCapabilityInfo.TagHandler = true
	drvCapabilityInfo.TagSupportResourceType = []ires.RSType{ires.VPC, ires.SUBNET, ires.SG, ires.KEY, ires.VM, ires.NLB, ires.DISK, ires.MYIMAGE, ires.CLUSTER, ires.FILESYSTEM, ires.RDBMS}

	drvCapabilityInfo.VPC_CIDR = true

	return drvCapabilityInfo
}

// newAWSSession creates the AWS session shared by all service clients.
func newAWSSession(connectionInfo idrv.ConnectionInfo, region string) (*session.Session, error) {
	StsToken := ""
	if connectionInfo.CredentialInfo.StsToken == "Not set" || connectionInfo.CredentialInfo.StsToken == "" {
		cblog.Debug("======> StsToken is not set")
		connectionInfo.CredentialInfo.StsToken = "" // Ensure StsToken is empty if not set
		StsToken = ""
	} else {
		cblog.Debug("======> StsToken is set")
		StsToken = connectionInfo.CredentialInfo.StsToken
	}

	cblog.Debug("Received connection information")
	cblog.Debug("============================================================================================")
	if StsToken != "" {
		cblog.Debugf("Using SessionToken(For iam-manager - STS) for AWS API calls : [%s]", StsToken)
	} else {
		cblog.Debugf("Using Normal AWS Session for AWS API calls [%s]", connectionInfo.CredentialInfo.ClientId)
	}
	cblog.Debug("============================================================================================")

	awsConfig := &aws.Config{
		CredentialsChainVerboseErrors: aws.Bool(true),
		Region:                        aws.String(region),
		Credentials: credentials.NewStaticCredentials(
			connectionInfo.CredentialInfo.ClientId,
			connectionInfo.CredentialInfo.ClientSecret,
			StsToken,
		),
	}

	// A counting session counts AWS API calls. It moved here from the old getVMClient and now applies to every client.
	// TODO: remove it everywhere if the call count turns out to be unnecessary.
	// If the CALL_COUNT environment variable is set, use a counting session
	if os.Getenv("CALL_COUNT") != "" {
		sess := profile.NewCountingSession(awsConfig)
		if sess == nil {
			return nil, fmt.Errorf("failed to create counting session")
		}
		return sess, nil
	} else {
		sess, err := session.NewSession(awsConfig)
		if err != nil {
			cblog.Error("Could not create AWS session", err)
			return nil, err
		}
		return sess, nil
	}
}

func getVMClient(connectionInfo idrv.ConnectionInfo) (*ec2.EC2, error) {
	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	// create the EC2 service client
	svc := ec2.New(sess)

	return svc, nil
}

// getNLBClient returns the ELBv2 client used for load balancers.
func getNLBClient(connectionInfo idrv.ConnectionInfo) (*elbv2.ELBV2, error) {
	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}

	return elbv2.New(sess), nil
}

// getELBClient returns the classic ELB client used to clean up Classic Load Balancers that EKS clusters create automatically.
// ref) https://github.com/cloud-barista/cb-spider/issues/1208
func getELBClient(connectionInfo idrv.ConnectionInfo) (*elb.ELB, error) {
	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	return elb.New(sess), nil
}

// getEKSClient returns the EKS client.
func getEKSClient(connectionInfo idrv.ConnectionInfo) (*eks.EKS, error) {

	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	return eks.New(sess), nil
}

// getIamClient returns the IAM client.
func getIamClient(connectionInfo idrv.ConnectionInfo) (*iam.IAM, error) {
	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	return iam.New(sess), nil
}

// getStsClient returns the STS client.
func getStsClient(connectionInfo idrv.ConnectionInfo) (*sts.STS, error) {
	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	return sts.New(sess), nil
}

// getAutoScalingClient returns the AutoScaling client.
func getAutoScalingClient(connectionInfo idrv.ConnectionInfo) (*autoscaling.AutoScaling, error) {

	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	return autoscaling.New(sess), nil
}

// getEFSClient returns the EFS client.
func getEFSClient(connectionInfo idrv.ConnectionInfo) (*efs.EFS, error) {
	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	return efs.New(sess), nil
}

func getRDSClient(connectionInfo idrv.ConnectionInfo) (*rds.RDS, error) {
	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	return rds.New(sess), nil
}

// Route53 is a global(not region-scoped) service; any region works for building the session.
func getRoute53Client(connectionInfo idrv.ConnectionInfo) (*route53.Route53, error) {
	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	return route53.New(sess), nil
}

func getServiceQuotasClient(connectionInfo idrv.ConnectionInfo) (*servicequotas.ServiceQuotas, error) {
	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session for ServiceQuotas", err)
		return nil, err
	}
	return servicequotas.New(sess), nil
}

// ValidateCredential checks the credential with STS GetCallerIdentity (global API, no IAM permission required).
func (driver *AwsDriver) ValidateCredential(credentialInfo idrv.CredentialInfo) error {
	sess, err := newAWSSession(idrv.ConnectionInfo{CredentialInfo: credentialInfo}, "us-east-1")
	if err != nil {
		return err
	}
	_, err = sts.New(sess).GetCallerIdentity(&sts.GetCallerIdentityInput{})
	return err
}

func (driver *AwsDriver) ConnectCloud(connectionInfo idrv.ConnectionInfo) (icon.CloudConnection, error) {
	// Initialize Logger
	ars.InitLog()

	vmClient, err := getVMClient(connectionInfo)
	nlbClient, err := getNLBClient(connectionInfo)
	elbClient, err := getELBClient(connectionInfo)
	eksClient, err := getEKSClient(connectionInfo)
	iamClient, err := getIamClient(connectionInfo)
	stsClient, err := getStsClient(connectionInfo)
	pricingClient, err := getPricingClient(connectionInfo)
	autoScalingClient, err := getAutoScalingClient(connectionInfo)
	efsClient, err := getEFSClient(connectionInfo)
	serviceQuotasClient, err := getServiceQuotasClient(connectionInfo)
	rdsClient, err := getRDSClient(connectionInfo)
	route53Client, err := getRoute53Client(connectionInfo)
	if err != nil {
		return nil, err
	}
	costExplorerClient, err := getCostExplorerClient(connectionInfo)

	cloudwatchClient, err := getCloudWatchClient(connectionInfo)

	// aws-sdk-go-v2 EC2 client, shared by the handlers already moved to v2 (#1118)
	ec2V2Client := ars.NewEC2V2Client(connectionInfo.CredentialInfo, connectionInfo.RegionInfo.Region)

	iConn := acon.AwsCloudConnection{
		CredentialInfo: connectionInfo.CredentialInfo,
		Region:         connectionInfo.RegionInfo,
		VMClient:       vmClient,
		KeyPairClient:  vmClient,

		VNetworkClient: vmClient,
		ImageClient:    vmClient,
		SecurityClient: vmClient,
		VmSpecClient:   vmClient,
		NLBClient:      nlbClient,
		DiskClient:     vmClient,
		MyImageClient:  vmClient,

		EKSClient:         eksClient,
		ELBClient:         elbClient,
		IamClient:         iamClient,
		StsClient:         stsClient,
		AutoScalingClient: autoScalingClient,

		PriceInfoClient: pricingClient,
		EC2V2Client:     ec2V2Client,

		// Connection for AnyCall
		AnyCallClient: vmClient,

		TagClient:           vmClient,
		CostExplorerClient:  costExplorerClient,
		CloudWatchClient:    cloudwatchClient,
		FileSystemClient:    efsClient,
		ServiceQuotasClient: serviceQuotasClient,
		RDSClient:           rdsClient,
		Route53Client:       route53Client,
	}

	return &iConn, nil // return type: (icon.CloudConnection, error)
}

// getPricingClient returns the Pricing client.
func getPricingClient(connectionInfo idrv.ConnectionInfo) (*pricing.Pricing, error) {

	// The Price List Query API is served only from us-east-1, eu-central-1 and ap-south-1.
	// The region is only an API endpoint and has nothing to do with product or service attributes.
	// https://docs.aws.amazon.com/awsaccountbilling/latest/aboutv2/using-price-list-query-api.html#price-list-query-api-endpoints

	pricingEndpointRegion := []string{"us-east-1", "eu-central-1", "ap-south-1"}
	targetRegion := "us-east-1"
	for _, str := range pricingEndpointRegion {
		if str == connectionInfo.RegionInfo.Region {
			targetRegion = connectionInfo.RegionInfo.Region
			break
		}
	}
	sess, err := newAWSSession(connectionInfo, targetRegion)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	return pricing.New(sess), nil
}

func getCostExplorerClient(connectionInfo idrv.ConnectionInfo) (*costexplorer.CostExplorer, error) {
	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		cblog.Error("Could not create AWS session", err)
		return nil, err
	}
	return costexplorer.New(sess), nil
}

func getCloudWatchClient(connectionInfo idrv.ConnectionInfo) (*cloudwatch.CloudWatch, error) {

	sess, err := newAWSSession(connectionInfo, connectionInfo.RegionInfo.Region)
	if err != nil {
		return nil, fmt.Errorf("failed to create session: %v", err)
	}
	return cloudwatch.New(sess), nil
}

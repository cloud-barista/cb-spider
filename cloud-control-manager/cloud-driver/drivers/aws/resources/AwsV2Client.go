package resources

import (
	"os"

	credentialsv2 "github.com/aws/aws-sdk-go-v2/credentials"
	ec2v2 "github.com/aws/aws-sdk-go-v2/service/ec2"

	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/aws/profile"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
)

// v2StsToken returns the session token for aws-sdk-go-v2.
// CB-Spider fills an unset StsToken with the literal string "Not set".
func v2StsToken(credentialInfo idrv.CredentialInfo) string {
	if credentialInfo.StsToken == "Not set" {
		return ""
	}
	return credentialInfo.StsToken
}

// NewEC2V2Client creates an aws-sdk-go-v2 EC2 client for the given region.
// With CALL_COUNT set, its calls are counted like those of the v1 counting session (see AwsDriver.go).
func NewEC2V2Client(credentialInfo idrv.CredentialInfo, region string, optFns ...func(*ec2v2.Options)) *ec2v2.Client {
	options := ec2v2.Options{
		Region: region,
		Credentials: credentialsv2.NewStaticCredentialsProvider(
			credentialInfo.ClientId, credentialInfo.ClientSecret, v2StsToken(credentialInfo)),
	}
	if os.Getenv("CALL_COUNT") != "" {
		options.APIOptions = append(options.APIOptions, profile.AddV2CallCounter)
	}
	return ec2v2.New(options, optFns...)
}

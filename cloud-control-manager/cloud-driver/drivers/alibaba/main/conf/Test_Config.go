// The CB-Spider is sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by devunet@mz.co.kr, 2019.08.

package AliTestConfig

import (
	"io/ioutil"
	"os"

	alidrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/alibaba"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"

	cblog "github.com/cloud-barista/cb-log"
)

var cblogger *logrus.Logger

func init() {
	// cblog is a global variable.
	cblogger = cblog.GetLogger("ALI Resource Test")
	cblog.SetLevel("debug")
}

// Region : region name to use (ex) ap-northeast-2
// ImageID : AMI ID used for VM creation (ex) ami-047f7b46bd6dd5d84
// BaseName : prefix for multi-VM creation; VMs are named "BaseName" + "_" + number (ex) mcloud-barista
// VmID : EC2 instance ID used for lifecycle tests
// InstanceType : instance type used for VM creation (ex) t2.micro
// KeyName : key pair name used for VM creation (ex) mcloud-barista-keypair
// MinCount :
// MaxCount :
// SubnetId : SubnetId of the VPC where the VM is created (ex) subnet-cf9ccf83
// SecurityGroupID : security group ID applied to the VM (ex) sg-0df1c209ea1915e4b
type Config struct {
	Ali struct {
		AliAccessKeyID     string `yaml:"ali_access_key_id"`
		AliSecretAccessKey string `yaml:"ali_secret_access_key"`
		Region             string `yaml:"region"`
		Zone               string `yaml:"zone"`

		ImageID string `yaml:"image_id"`

		VmID         string `yaml:"ec2_instance_id"`
		BaseName     string `yaml:"base_name"`
		InstanceType string `yaml:"instance_type"`
		KeyName      string `yaml:"key_name"`
		MinCount     int64  `yaml:"min_count"`
		MaxCount     int64  `yaml:"max_count"`

		SubnetID        string `yaml:"subnet_id"`
		SecurityGroupID string `yaml:"security_group_id"`

		PublicIP string `yaml:"public_ip"`
	} `yaml:"ali"`
}

// Read the configuration file
// Set the environment variable CBSPIDER_PATH and create /config/config.yaml under that folder.
func ReadConfigFile() Config {
	// Set Environment Value of Project Root Path
	rootPath := os.Getenv("CBSPIDER_PATH")
	cblogger.Debugf("Test Data 설정파일 : [%s]", rootPath+"/config/config.yaml")

	confPath := os.Getenv("CBSPIDER_TEST_CONF_PATH")
	cblogger.Info("Set the full path to the config files you want to use for testing, including your ALIBABA credentials, in the OS environment variable [CBSPIDER_TEST_CONF_PATH].")
	cblogger.Infof("OS environment variable [CBSPIDER_TEST_CONF_PATH] : [%s]", confPath)

	data, err := ioutil.ReadFile(confPath)

	if err != nil {
		panic(err)
	}

	var config Config
	err = yaml.Unmarshal(data, &config)
	if err != nil {
		panic(err)
	}

	cblogger.Info("Loaded ConfigFile...")
	cblogger.Infof("AliAccessKeyID : [%s]", config.Ali.AliAccessKeyID)
	return config
}

// handlerType : the file name in the resources folder, xxxHandler.go, up to "Handler"
// (e.g.) ImageHandler.go -> "Image"
func GetResourceHandler(handlerType string) (interface{}, error) {
	var cloudDriver idrv.CloudDriver
	cloudDriver = new(alidrv.AlibabaDriver)

	config := ReadConfigFile()
	connectionInfo := idrv.ConnectionInfo{
		CredentialInfo: idrv.CredentialInfo{
			ClientId:     config.Ali.AliAccessKeyID,
			ClientSecret: config.Ali.AliSecretAccessKey,
		},
		RegionInfo: idrv.RegionInfo{
			Region: config.Ali.Region,
			Zone:   config.Ali.Zone,
		},
	}

	cloudConnection, errCon := cloudDriver.ConnectCloud(connectionInfo)
	if errCon != nil {
		return nil, errCon
	}

	var resourceHandler interface{}
	var err error

	switch handlerType {
	case "Image":
		resourceHandler, err = cloudConnection.CreateImageHandler()
	case "Security":
		resourceHandler, err = cloudConnection.CreateSecurityHandler()
	case "KeyPair":
		resourceHandler, err = cloudConnection.CreateKeyPairHandler()
	case "VPC":
		resourceHandler, err = cloudConnection.CreateVPCHandler()
	case "VMSpec":
		resourceHandler, err = cloudConnection.CreateVMSpecHandler()
	case "VM":
		resourceHandler, err = cloudConnection.CreateVMHandler()
	case "NLB":
		resourceHandler, err = cloudConnection.CreateNLBHandler()
	case "RegionZone":
		resourceHandler, err = cloudConnection.CreateRegionZoneHandler()
	case "PriceInfo":
		resourceHandler, err = cloudConnection.CreatePriceInfoHandler()
	case "Disk":
		resourceHandler, err = cloudConnection.CreateDiskHandler()
	case "MyImage":
		resourceHandler, err = cloudConnection.CreateMyImageHandler()
	case "Cluster":
		resourceHandler, err = cloudConnection.CreateClusterHandler()
	case "Tag":
		resourceHandler, err = cloudConnection.CreateTagHandler()
	case "FileSystem":
		resourceHandler, err = cloudConnection.CreateFileSystemHandler()
	}

	if err != nil {
		return nil, err
	}
	return resourceHandler, nil
}

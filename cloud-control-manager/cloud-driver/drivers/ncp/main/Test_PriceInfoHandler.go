//go:build ignore

// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is a Cloud Driver Tester Example.
//
// by ETRI, 2023.12.

package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/davecgh/go-spew/spew"
	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"

	cblog "github.com/cloud-barista/cb-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	// ncpdrv "github.com/cloud-barista/ncp/ncp"  // For local test
	ncpdrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ncp"
)

var cblogger *logrus.Logger

func init() {
	// cblog is a global variable.
	cblogger = cblog.GetLogger("NCP Resource Test")
	cblog.SetLevel("info")
}

func handlePriceInfo() {
	cblogger.Debug("Start PriceInfoHandler Resource Test")

	config := readConfigFile()

	ResourceHandler, err := getResourceHandler("Price")
	if err != nil {
		panic(err)
	}

	handler := ResourceHandler.(irs.PriceInfoHandler)

	for {
		fmt.Println("\n============================================================================================")
		fmt.Println("[ PriceInfoHanler Test ]")
		fmt.Println("1. List ProductFamily")
		fmt.Println("2. Get PriceInfo")
		fmt.Println("0. Quit")
		fmt.Println("\n   Select a number above!! : ")
		fmt.Println("============================================================================================")

		var commandNum int
		inputCnt, err := fmt.Scan(&commandNum)
		if err != nil {
			panic(err)
		}

		// "SVR", "BST", ...
		productFamily := "SVR"
		// productFamily := "BST"

		filterList := []irs.KeyValue{
			{
				Key:   "productCode",
				Value: "SPSVRSTAND000003-", // VMSpec ID (NCP VPC)
			},
		}

		if inputCnt == 1 {
			switch commandNum {
			case 0:
				return

			case 1:
				cblogger.Infof("ProductFamily list 조회 테스트")

				result, err := handler.ListProductFamily(config.Ncp.Region)
				if err != nil {
					cblogger.Infof("ProductFamily list 조회 실패 : ", err)
				} else {
					fmt.Println("\n==================================================================================================================")
					cblogger.Info("ProductFamily list 조회 결과")
					fmt.Println("\n")
					spew.Dump(result)
					cblogger.Info("출력 결과 수 : ", len(result))
				}
				cblogger.Info("\nListProductFamily Test Finished")

			case 2:
				cblogger.Infof("[%s] PriceInfo 조회 테스트", productFamily)

				result, err := handler.GetPriceInfo(productFamily, config.Ncp.Region, filterList, false)
				if err != nil {
					cblogger.Infof("[%s] PriceInfo 조회 실패 : ", productFamily, err)
				} else {
					fmt.Println("\n==================================================================================================================")
					cblogger.Infof("[%s] PriceInfo 조회 결과 : \n[%s]", productFamily, result)
					fmt.Println("\n")
					spew.Dump(result)
				}
				cblogger.Info("\nGetPriceInfo Test Finished")
			}
		}
	}
}

func testErr() error {
	return errors.New("")
}

func main() {
	cblogger.Info("NCP Resource Test")

	handlePriceInfo()
}

// handlerType: the part of xxxHandler.go in the resources folder before "Handler"
// e.g. PriceInfoHandler.go -> "PriceInfo"
func getResourceHandler(handlerType string) (interface{}, error) {
	var cloudDriver idrv.CloudDriver
	cloudDriver = new(ncpdrv.NcpVpcDriver)

	config := readConfigFile()
	connectionInfo := idrv.ConnectionInfo{
		CredentialInfo: idrv.CredentialInfo{
			ClientId:     config.Ncp.NcpAccessKeyID,
			ClientSecret: config.Ncp.NcpSecretKey,
		},
		RegionInfo: idrv.RegionInfo{
			Region: config.Ncp.Region,
			Zone:   config.Ncp.Zone,
		},
	}

	// NOTE Just for test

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
	case "VNetwork":
		resourceHandler, err = cloudConnection.CreateVPCHandler()
	case "VM":
		resourceHandler, err = cloudConnection.CreateVMHandler()
	case "VMSpec":
		resourceHandler, err = cloudConnection.CreateVMSpecHandler()
	case "Price":
		resourceHandler, err = cloudConnection.CreatePriceInfoHandler()
	}

	if err != nil {
		return nil, err
	}
	return resourceHandler, nil
}

type Config struct {
	Ncp struct {
		NcpAccessKeyID string `yaml:"ncp_access_key_id"`
		NcpSecretKey   string `yaml:"ncp_secret_key"`
		Region         string `yaml:"region"`
		Zone           string `yaml:"zone"`

		ImageID string `yaml:"image_id"`

		VmID         string `yaml:"ncp_instance_id"`
		BaseName     string `yaml:"base_name"`
		InstanceType string `yaml:"instance_type"`
		KeyName      string `yaml:"key_name"`
		MinCount     int64  `yaml:"min_count"`
		MaxCount     int64  `yaml:"max_count"`

		SubnetID        string `yaml:"subnet_id"`
		SecurityGroupID string `yaml:"security_group_id"`

		PublicIP string `yaml:"public_ip"`
	} `yaml:"ncp"`
}

func readConfigFile() Config {
	rootPath := os.Getenv("CBSPIDER_ROOT")
	configPath := rootPath + "/cloud-control-manager/cloud-driver/drivers/ncp/main/config/config.yaml"
	cblogger.Debugf("Test Config file : [%s]", configPath)

	data, err := os.ReadFile(configPath)
	if err != nil {
		panic(err)
	}

	var config Config
	err = yaml.Unmarshal(data, &config)
	if err != nil {
		panic(err)
	}

	cblogger.Info("Loaded ConfigFile...")

	// Just for test
	cblogger.Debug(config.Ncp.NcpAccessKeyID, " ", config.Ncp.Region)

	return config
}

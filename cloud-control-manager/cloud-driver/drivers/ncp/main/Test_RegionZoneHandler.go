//go:build ignore

// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is a Cloud Driver Tester Example.
//
// by ETRI, 2023.09.

package main

import (
	"os"
	"fmt"
	"github.com/davecgh/go-spew/spew"
	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	cblog "github.com/cloud-barista/cb-log"

	// ncpdrv "github.com/cloud-barista/ncp/ncp"  // For local test
	ncpdrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ncp"
)

var cblogger *logrus.Logger

func init() {
	// cblog is a global variable.
	cblogger = cblog.GetLogger("NCP Resource Test")
	cblog.SetLevel("info")
}

// Test RegionZone
func handleRegionZone() {
	cblogger.Debug("Start RegionZoneHandler Resource Test")

	ResourceHandler, err := getResourceHandler("RegionZone")
	if err != nil {
		panic(err)
	}

	handler := ResourceHandler.(irs.RegionZoneHandler)

	for {
		fmt.Println("\n============================================================================================")
		fmt.Println("[ RegionZone Resource Test ]")
		fmt.Println("1. ListRegionZone()")
		fmt.Println("2. GetRegionZone()")
		fmt.Println("3. ListOrgRegion()")
		fmt.Println("4. ListOrgZone()")
		fmt.Println("0. Exit")
		fmt.Println("\n   Select a number above!! : ")
		fmt.Println("============================================================================================")

		config := readConfigFile()
		reqRegion := config.Ncp.Region // Region Code Ex) KR, HK, SGN, JPN, DEN, USWN
		cblogger.Info("config.Ncp.Region : ", reqRegion)

		var commandNum int
		inputCnt, err := fmt.Scan(&commandNum)
		if err != nil {
			panic(err)
		}

		if inputCnt == 1 {
			switch commandNum {
			case 1:
				fmt.Println("Start ListRegionZone() ...")
				result, err := handler.ListRegionZone()
				if err != nil {
					cblogger.Error("RegionZone list 조회 실패 : ", err)
				} else {
					fmt.Println("\n==================================================================================================")
					cblogger.Debug("RegionZone list 조회 성공!!")
					spew.Dump(result)
					cblogger.Debug(result)
					cblogger.Infof("RegionZone list 개수 : [%d]", len(result))
				}
				fmt.Println("\n# ListRegionZone() Test Finished")

			case 2:
				fmt.Println("Start ListOrgRegion() ...")
				result, err := handler.GetRegionZone(reqRegion)
				if err != nil {
					cblogger.Error("Region(Org) list 정보 조회 실패 : ", err)
				} else {
					fmt.Println("\n==================================================================================================")
					cblogger.Debug("Region Info 조회 성공!!")
					spew.Dump(result)
					cblogger.Debug(result)
				}
				fmt.Println("\n# GetRegionZone() Test Finished")

			case 3:
				fmt.Println("Start ListOrgRegion() ...")
				result, err := handler.ListOrgRegion()
				if err != nil {
					cblogger.Error("Region(Org) list 정보 조회 실패 : ", err)
				} else {
					fmt.Println("\n==================================================================================================")
					cblogger.Debug("Region(Org) list 조회 성공!!")
					spew.Dump(result)
					cblogger.Debug(result)
				}
				fmt.Println("\n# ListOrgRegion() Test Finished")

			case 4:
				fmt.Println("Start ListOrgZone() ...")
				result, err := handler.ListOrgZone()
				if err != nil {
					cblogger.Error("Zone(Org) list 조회 실패 : ", err)
				} else {
					fmt.Println("\n==================================================================================================")
					cblogger.Debug("Zone(Org) list 조회 성공")
					spew.Dump(result)
					cblogger.Debug(result)
				}
				fmt.Println("\n# ListOrgZone() Test Finished")

			case 0:
				fmt.Println("Exit")
				return
			}
		}
	}
}

func main() {
	cblogger.Info("NCP Resource Test")

	handleRegionZone()
}

// handlerType: the part of xxxHandler.go in the resources folder before "Handler"
// e.g. ImageHandler.go -> "Image"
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
	case "RegionZone":
		resourceHandler, err = cloudConnection.CreateRegionZoneHandler()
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
	cblogger.Info("ConfigFile Loaded ...")

	// Just for test
	cblogger.Debug(config.Ncp.NcpAccessKeyID, " ", config.Ncp.Region)

	return config
}

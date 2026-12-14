//go:build ignore

// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is a Cloud Driver Tester Example.
//
// Updated by ETRI, 2024.11.

package main

import (
	_ "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common/infostore-keystore" // registers the MetaDB-backed local key store
	"errors"
	"fmt"
	"os"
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
	cblogger = cblog.GetLogger("NCP VPC Resource Test")
	cblog.SetLevel("info")
}

func testErr() error {

	return errors.New("")
}

// Test VM Lifecycle Management (Create/Suspend/Resume/Reboot/Terminate)
func handleVM() {
	cblogger.Debug("Start VMHandler Resource Test")

	ResourceHandler, err := getResourceHandler("VM")
	if err != nil {
		panic(err)
	}

	vmHandler := ResourceHandler.(irs.VMHandler)

	for {
		cblogger.Info("\n============================================================================================")
		cblogger.Info("[ VM Management Test ]")
		cblogger.Info("1. Start(Create) VM")
		cblogger.Info("2. Get VM Info")
		cblogger.Info("3. Suspend VM")
		cblogger.Info("4. Resume VM")
		cblogger.Info("5. Reboot VM")

		cblogger.Info("6. Terminate VM")
		cblogger.Info("7. Get VMStatus")
		cblogger.Info("8. List VMStatus")
		cblogger.Info("9. List VM")
		cblogger.Info("10. List IID")
		cblogger.Info("0. Exit")
		cblogger.Info("\n   Select a number above!! : ")
		cblogger.Info("============================================================================================")

		//config := readConfigFile()
		VmID := irs.IID{SystemId: "25521401"}

		var commandNum int
		inputCnt, err := fmt.Scan(&commandNum)

		if err != nil {
			panic(err)
		}

		if inputCnt == 1 {
			switch commandNum {
			case 0:
				cblogger.Infof("Exit")
				return

			case 1:
				vmReqInfo := irs.VMReqInfo{
					// # NCP does not allow upper case in VM instance names, so VMHandler converts them to lower case.
					IId: irs.IID{NameId: "oh-VM-01"},
					
					ImageType: "PublicImage", // "", "default", "PublicImage" or "MyImage"
					// ImageType: "MyImage", // "", "default", "PublicImage" or "MyImage"

					// # For Public Image Test
					// # (Note) NCP VPC and Classic 2nd generation use different ImageID and VMSpecName schemes.
					// ImageIID:   irs.IID{NameId: "Ubuntu Server 20.04 (64-bit)", SystemId: "SW.VSVR.OS.LNX64.UBNTU.SVR2004.B050"}, // Makes an error!!
					ImageIID:   irs.IID{NameId: "ubuntu-18.04", SystemId: "SW.VSVR.OS.LNX64.UBNTU.SVR1804.B050"},
					// ImageIID:   irs.IID{NameId: "Windows-Server-2016(64bit)", SystemId: "SW.VSVR.OS.WND64.WND.SVR2016EN.B100"},
					// ImageIID:   irs.IID{NameId: "CentOS 7.8 (64-bit)", SystemId: "SW.VSVR.OS.LNX64.CNTOS.0708.B050"}, 
					// ImageIID:   irs.IID{NameId: "Rocky Linux 8.6", SystemId: "SW.VSVR.OS.LNX64.ROCKY.0806.B050"}, 

					// # For MyImage Test
					// ImageIID:   irs.IID{NameId: "ubuntu-18.04", SystemId: "18306970"}, 
					// ImageIID:   irs.IID{NameId: "ubuntu-18.04", SystemId: "13233382"},  // In case of "MyImage"
					// ImageIID:   irs.IID{NameId: "ncp-winimage-02", SystemId: "14917995"}, // In case of "MyImage"

					// ### Caution!! ### : NCP VPC (not Classic 2nd generation) requires a VPC and subnet!!
					VpcIID:    irs.IID{SystemId: "56562"},
					SubnetIID: irs.IID{SystemId: "131896"},
					// VpcIID:    irs.IID{SystemId: "1363"},
					// SubnetIID: irs.IID{SystemId: "3325"},
					
					// VMSpecName: "SVR.VSVR.CPU.C004.M008.NET.SSD.B050.G002", // For Image : "SW.VSVR.OS.LNX64.UBNTU.SVR2004.B050"
					VMSpecName: "SVR.VSVR.HICPU.C004.M008.NET.SSD.B050.G002", // For Image : "SW.VSVR.OS.LNX64.UBNTU.SVR1804.B050"
					// VMSpecName: "SVR.VSVR.HICPU.C002.M004.NET.SSD.B100.G002", // For Image : "SW.VSVR.OS.WND64.WND.SVR2016EN.B100"
					// VMSpecName: "SVR.VSVR.HICPU.C004.M008.NET.SSD.B050.G002", // For Image : "SW.VSVR.OS.LNX64.CNTOS.0708.B050"
					// VMSpecName: "SVR.VSVR.HICPU.C004.M008.NET.SSD.B050.G002", // For Image : "SW.VSVR.OS.LNX64.ROCKY.0806.B050"					

					KeyPairIID: irs.IID{SystemId: "oh-ncp-cn0ep7ci1q9osq457isg"}, // Caution : Not NameId!!
					// KeyPairIID: irs.IID{SystemId: "ns01-ncpv-cij7lb1jcupork04fnr0"}, // Caution : Not NameId!!

					// ### Caution!! ### : AccessControlGroup is the 'ACG' of the NCP console Server menu, not the 'Network ACL' of the VPC menu.
					// SecurityGroupIIDs: []irs.IID{{SystemId: "44518"}}, // ncp-sg-02
					SecurityGroupIIDs: []irs.IID{{SystemId: "159590"}},
					// SecurityGroupIIDs: []irs.IID{{SystemId: "3486"}},

					VMUserPasswd: "cdcdcd353535**", 
				}

				vmInfo, err := vmHandler.StartVM(vmReqInfo)
				if err != nil {
					//panic(err)
					cblogger.Error(err)
				} else {
					cblogger.Info("Succeeded in VM Creation!!", vmInfo)
					spew.Dump(vmInfo)
				}
				cblogger.Info("\nCreateVM Test Finished")

			case 2:
				vmInfo, err := vmHandler.GetVM(VmID)
				if err != nil {
					cblogger.Errorf("[%s] Failed to Get VM info!!", VmID)
					cblogger.Error(err)
				} else {
					cblogger.Infof("[%s] Result : ", VmID)
					spew.Dump(vmInfo)
				}
				cblogger.Info("\nGetVM Test Finished")

			case 3:
				cblogger.Info("Start Suspend VM ...")
				result, err := vmHandler.SuspendVM(VmID)
				if err != nil {
					cblogger.Errorf("[%s] Failed to Suspend VM : [%s]", VmID, result)
					cblogger.Error(err)
				} else {
					cblogger.Infof("[%s] Succeeded in VM Suspend : [%s]", VmID, result)
				}
				cblogger.Info("\nSuspendVM Test Finished")

			case 4:
				cblogger.Info("Start Resume  VM ...")
				result, err := vmHandler.ResumeVM(VmID)
				if err != nil {
					cblogger.Errorf("[%s] Failed to Resume VM : [%s]", VmID, result)
					cblogger.Error(err)
				} else {
					cblogger.Infof("[%s] Succeeded in VM Resumme : [%s]", VmID, result)
				}
				cblogger.Info("\nResumeVM Test Finished")

			case 5:
				cblogger.Info("Start Reboot  VM ...")
				result, err := vmHandler.RebootVM(VmID)
				if err != nil {
					cblogger.Errorf("[%s] Failed to Reboot VM : [%s]", VmID, result)
					cblogger.Error(err)
				} else {
					cblogger.Infof("[%s] Succeeded in VM Reboot : [%s]", VmID, result)
				}
				cblogger.Info("\nRebootVM Test Finished")

			case 6:
				cblogger.Info("Start Terminate  VM ...")
				result, err := vmHandler.TerminateVM(VmID)
				if err != nil {
					cblogger.Errorf("[%s] Failed to Terminate VM : [%s]", VmID, result)
					cblogger.Error(err)
				} else {
					cblogger.Infof("[%s] Succeeded in VM Terminate : [%s]", VmID, result)
				}
				cblogger.Info("\nTerminateVM Test Finished")

			case 7:
				cblogger.Info("Start Get VM Status...")
				vmStatus, err := vmHandler.GetVMStatus(VmID)
				if err != nil {
					cblogger.Errorf("[%s] Failed to Get VM Status : ", VmID)
					cblogger.Error(err)
				} else {
					cblogger.Infof("[%s] Succeeded in Getting VM Status : [%s]", VmID, vmStatus)
				}
				cblogger.Info("\nGet VMStatus Test Finished")

			case 8:
				cblogger.Info("Start ListVMStatus ...")
				vmStatusInfos, err := vmHandler.ListVMStatus()
				if err != nil {
					cblogger.Error("Failed to List VMStatus")
					cblogger.Error(err)
				} else {
					cblogger.Info("Succeeded in Listing VMStatus")
					spew.Dump(vmStatusInfos)
				}
				cblogger.Info("\nListVM Status Test Finished")

			case 9:
				cblogger.Info("Start ListVM ...")
				vmList, err := vmHandler.ListVM()
				if err != nil {
					cblogger.Error("Failed to List VM")
					cblogger.Error(err)
				} else {
					cblogger.Info("Succeeded in Listing VM")
					spew.Dump(vmList)
					cblogger.Infof("=========== Count VM : [%d] ================", len(vmList))
					if len(vmList) > 0 {
						VmID = vmList[0].IId
					}
				}
				cblogger.Info("\nListVM Test Finished")

			case 10:
				cblogger.Info("Start ListIID() ...")
				result, err := vmHandler.ListIID()
				if err != nil {
					cblogger.Error("Failed to Get VM IID list : ", err)
				} else {
					cblogger.Info("Succeeded in Getting VM IID list!!")
					spew.Dump(result)
					cblogger.Debug(result)
					cblogger.Infof("Total IID list count : [%d]", len(result))
				}
				cblogger.Info("\nListIID() Test Finished")
			}	
		}
	}
}

func main() {
	cblogger.Info("NCP VPC Resource Test")

	handleVM()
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

	cblogger.Info(connectionInfo.RegionInfo.Zone)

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
	rootPath 	:= os.Getenv("CBSPIDER_ROOT")
	configPath 	:= rootPath + "/cloud-control-manager/cloud-driver/drivers/ncp/main/config/config.yaml"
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

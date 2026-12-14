package resources

import (
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"
	"github.com/aws/aws-sdk-go/service/ec2"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AwsKeyPairHandler struct {
	CredentialInfo idrv.CredentialInfo
	Region         idrv.RegionInfo
	Client         *ec2.EC2
	TagHandler     *AwsTagHandler
}

func (keyPairHandler *AwsKeyPairHandler) ListKey() ([]*irs.KeyPairInfo, error) {
	cblogger.Debug("Start ListKey()")
	var keyPairList []*irs.KeyPairInfo
	cblogger.Debug(keyPairHandler)

	input := &ec2.DescribeKeyPairsInput{
		KeyNames: []*string{
			nil,
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: "ListKey()",
		CloudOSAPI:   "DescribeKeyPairs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	//  Returns a list of key pairs
	result, err := keyPairHandler.Client.DescribeKeyPairs(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug(result)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Errorf("Unable to get key pairs, %v", err)
		return keyPairList, err
	}
	callogger.Info(call.String(callLogInfo))

	for _, pair := range result.KeyPairs {
		keyPairInfo, errKeyPair := ExtractKeyPairDescribeInfo(pair)
		// Read tags directly instead of keyPairHandler.TagHandler.ListTag, for speed.
		for _, tag := range pair.Tags {
			keyPairInfo.TagList = append(keyPairInfo.TagList, irs.KeyValue{
				Key:   aws.StringValue(tag.Key),
				Value: aws.StringValue(tag.Value),
			})
		}

		if errKeyPair != nil {
			cblogger.Error(errKeyPair.Error())
		} else {
			keyPairList = append(keyPairList, &keyPairInfo)
		}
	}

	cblogger.Debug(keyPairList)
	return keyPairList, nil
}

func (keyPairHandler *AwsKeyPairHandler) CreateKey(keyPairReqInfo irs.KeyPairReqInfo) (irs.KeyPairInfo, error) {
	cblogger.Debug(keyPairReqInfo)

	// Convert TagList to TagSpecifications
	tagSpecifications, err := ConvertTagListToTagSpecifications("key-pair", keyPairReqInfo.TagList, keyPairReqInfo.IId.NameId)
	if err != nil {
		return irs.KeyPairInfo{}, fmt.Errorf("failed to convert tag list: %w", err)
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: keyPairReqInfo.IId.NameId,
		CloudOSAPI:   "CreateKeyPair()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	input := &ec2.CreateKeyPairInput{
		KeyName:           aws.String(keyPairReqInfo.IId.NameId),
		TagSpecifications: tagSpecifications,
	}
	// Creates a new  key pair with the given name
	result, err := keyPairHandler.Client.CreateKeyPair(input)

	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok && aerr.Code() == "InvalidKeyPair.Duplicate" {
			cblogger.Errorf("Keypair %q already exists.", keyPairReqInfo.IId.NameId)
			return irs.KeyPairInfo{}, err
		}
		cblogger.Errorf("Unable to create key pair: %s, %v.", keyPairReqInfo.IId.NameId, err)
		return irs.KeyPairInfo{}, err
	}
	callogger.Info(call.String(callLogInfo))

	cblogger.Infof("Created key pair %q %s\n%s\n", *result.KeyName, *result.KeyFingerprint, *result.KeyMaterial)


	cblogger.Infof("Public Key")
	keyPairInfo := irs.KeyPairInfo{
		IId:         irs.IID{keyPairReqInfo.IId.NameId, *result.KeyName},
		Fingerprint: *result.KeyFingerprint,
		PrivateKey:  *result.KeyMaterial, // PEM-encoded RSA private key
	}
	keyPairInfo.KeyValueList = irs.StructToKeyValueList(result)

	keyPairInfo.TagList, _ = keyPairHandler.TagHandler.ListTag(irs.KEY, keyPairInfo.IId)

	return keyPairInfo, nil
}

func (keyPairHandler *AwsKeyPairHandler) GetKey(keyIID irs.IID) (irs.KeyPairInfo, error) {


	cblogger.Infof("keyName : [%s]", keyIID.SystemId)
	input := &ec2.DescribeKeyPairsInput{
		KeyNames: []*string{
			aws.String(keyIID.SystemId),
		},
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: keyIID.SystemId,
		CloudOSAPI:   "DescribeKeyPairs()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	result, err := keyPairHandler.Client.DescribeKeyPairs(input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	cblogger.Debug("result : ", result)
	cblogger.Debug("err : ", err)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok {
			cblogger.Debug("aerr : ", aerr)
			cblogger.Debug("aerr.Code()  : ", aerr.Code())
			cblogger.Debug("ok : ", ok)
			switch aerr.Code() {
			default:
				cblogger.Error(aerr.Error())
				return irs.KeyPairInfo{}, aerr
			}
		} else {
			cblogger.Error(err.Error())
			return irs.KeyPairInfo{}, err
		}
	}
	callogger.Info(call.String(callLogInfo))

	if len(result.KeyPairs) > 0 {
		keyPairInfo, errKeyPair := ExtractKeyPairDescribeInfo(result.KeyPairs[0])
		if errKeyPair != nil {
			cblogger.Error(errKeyPair.Error())
			return irs.KeyPairInfo{}, errKeyPair
		}

		keyPairInfo.TagList, _ = keyPairHandler.TagHandler.ListTag(irs.KEY, keyPairInfo.IId)

		cblogger.Debug(keyPairInfo)
		return keyPairInfo, nil
	} else {
		return irs.KeyPairInfo{}, errors.New("No information found.")
	}
}

// ExtractKeyPairDescribeInfo converts an EC2 key pair into a KeyPairInfo.
func ExtractKeyPairDescribeInfo(keyPair *ec2.KeyPairInfo) (irs.KeyPairInfo, error) {
	keyPairInfo := irs.KeyPairInfo{
		IId: irs.IID{*keyPair.KeyName, *keyPair.KeyName},
		Fingerprint: *keyPair.KeyFingerprint,
	}


	keyPairInfo.KeyValueList = irs.StructToKeyValueList(keyPair)

	return keyPairInfo, nil
}

func (keyPairHandler *AwsKeyPairHandler) DeleteKey(keyIID irs.IID) (bool, error) {
	cblogger.Infof("삭제 요청된 키페어 : [%s]", keyIID.SystemId)

	_, errGet := keyPairHandler.GetKey(keyIID)
	if errGet != nil {
		return false, errGet
	}

	// logger for HisCall
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   keyPairHandler.Region.Zone,
		ResourceType: call.VMKEYPAIR,
		ResourceName: keyIID.SystemId,
		CloudOSAPI:   "DeleteKeyPair()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	// Delete the key pair by name
	_, err := keyPairHandler.Client.DeleteKeyPair(&ec2.DeleteKeyPairInput{
		KeyName: aws.String(keyIID.SystemId),
	})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))

		if aerr, ok := err.(awserr.Error); ok && aerr.Code() == "InvalidKeyPair.Duplicate" {
			cblogger.Error("Key pair %q does not exist.", keyIID.SystemId)
			return false, err
		}
		cblogger.Errorf("Unable to delete key pair: %s, %v.", keyIID.SystemId, err)
		return false, err
	}
	callogger.Info(call.String(callLogInfo))
	cblogger.Infof("Successfully deleted %q AWS key pair\n", keyIID.SystemId)

	return true, nil
}

func (keyPairHandler *AwsKeyPairHandler) CheckKeyPairFolder(keyPairPath string) error {
	// create the key pair folder if it does not exist
	_, errChkDir := os.Stat(keyPairPath)
	if os.IsNotExist(errChkDir) {
		cblogger.Errorf("[%s] Path does not exist, so it will be created.", keyPairPath)

		errDir := os.MkdirAll(keyPairPath, 0700)
		if errDir != nil {
			cblogger.Errorf("[%s] Failed to create path.", keyPairPath)
			cblogger.Error(errDir)
			return errDir
		}
	}
	return nil
}

// CreateHashString builds a hash from the credential and region.
// Not used: the hash gives no compatible PK across a user, another user and IAM accounts under a user.
func CreateHashString(credentialInfo idrv.CredentialInfo, Region idrv.RegionInfo) (string, error) {
	cblogger.Info("credentialInfo.ClientId : " + credentialInfo.ClientId)
	cblogger.Info("Region.Region : " + Region.Region)
	keyString := credentialInfo.ClientId + credentialInfo.ClientSecret + Region.Region
	hasher := md5.New()
	_, err := io.WriteString(hasher, keyString)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hasher.Sum(nil)), nil
}

func (keyPairHandler *AwsKeyPairHandler) ListIID() ([]*irs.IID, error) {
	var iidList []*irs.IID
	input := &ec2.DescribeKeyPairsInput{
		KeyNames: []*string{
			nil,
		},
	}

	callLogInfo := GetCallLogScheme(keyPairHandler.Region, call.VMKEYPAIR, "ListIID", "DescribeKeyPairs()")
	start := call.Start()

	result, err := keyPairHandler.Client.DescribeKeyPairs(input)
	callLogInfo.ElapsedTime = call.Elapsed(start)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		calllogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return nil, err
	}
	calllogger.Info(call.String(callLogInfo))

	for _, keypair := range result.KeyPairs {
		iid := irs.IID{SystemId: *keypair.KeyName, NameId: *keypair.KeyName}
		iidList = append(iidList, &iid)
	}

	return iidList, nil
}

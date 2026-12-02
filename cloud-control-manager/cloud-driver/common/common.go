// common package of CB-Spider's Cloud Drivers
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// by CB-Spider Team, 2021.12.
// by CB-Spider Team, 2021.08.

package common

import (
	"bytes"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"

	"errors"
	"regexp"

	"sync"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"golang.org/x/crypto/ssh"
)

// generate a KeyPair with 4KB length
// returns: privateKeyBytes, publicKeyBytes, error
func GenKeyPair() ([]byte, []byte, error) {

	// (1) Generate a private Key
	keyLength := 4096
	privateKey, err := rsa.GenerateKey(rand.Reader, keyLength)
	if err != nil {
		return nil, nil, err
	}

	err = privateKey.Validate()
	if err != nil {
		return nil, nil, err
	}

	// for ASN.1 DER format
	DERKey := x509.MarshalPKCS1PrivateKey(privateKey)
	keyBlock := pem.Block{
		Type:    "RSA PRIVATE KEY",
		Headers: nil,
		Bytes:   DERKey,
	}

	// for PEM format
	privateKeyBytes := pem.EncodeToMemory(&keyBlock)

	// (2) Generate a public key
	publicKey, err := ssh.NewPublicKey(&privateKey.PublicKey)
	if err != nil {
		return nil, nil, err
	}

	publicKeyBytes := ssh.MarshalAuthorizedKey(publicKey)

	return privateKeyBytes, publicKeyBytes, nil
}

// ex)
//	privateKey, publicKey, err := GenKeyPair()
//
//	srcList[0] = credentialInfo.IdentityEndpoint
//	srcList[1] = credentialInfo.AuthToken
//	srcList[2] = credentialInfo.TenantId
// 	strHash, err := GenHash(srcList)
//
//      AddKey("CLOUDIT", strHash, keyPairReqInfo.IId.NameId, privateKey)

// Local key store
//
// Some drivers keep KeyPair private keys locally (e.g. CSPs without a KeyPair resource).
// The storage itself is not part of this package: a KeyStore implementation is registered
// at startup. The CB-Spider server registers the MetaDB-backed one
// (cloud-driver/common/infostore-keystore), so its behavior is unchanged.
// SpiderLib registers none: the functions below then return ErrKeyStoreNotRegistered and
// this package does not link the MetaDB (info-store).

// KeyStore stores KeyPair private keys per (providerName, hashString, keyPairNameId).
type KeyStore interface {
	AddKey(providerName string, hashString string, keyPairNameId string, privateKey string) error
	// return: []KeyValue{Key:KeyPairNameId, Value:PrivateKey}
	ListKey(providerName string, hashString string) ([]*irs.KeyValue, error)
	// return: KeyValue{Key:KeyPairNameId, Value:PrivateKey}
	GetKey(providerName string, hashString string, keyPairNameId string) (*irs.KeyValue, error)
	DelKey(providerName string, hashString string, keyPairNameId string) error
}

// ErrKeyStoreNotRegistered is returned when no KeyStore is registered (e.g. SpiderLib library mode).
var ErrKeyStoreNotRegistered = errors.New("local key store is not available: no KeyStore is registered")

var (
	keyStoreMu sync.RWMutex
	keyStore   KeyStore
)

// RegisterKeyStore sets the KeyStore used by AddKey, ListKey, GetKey and DelKey.
func RegisterKeyStore(ks KeyStore) {
	keyStoreMu.Lock()
	defer keyStoreMu.Unlock()
	keyStore = ks
}

func getKeyStore() (KeyStore, error) {
	keyStoreMu.RLock()
	defer keyStoreMu.RUnlock()
	if keyStore == nil {
		return nil, ErrKeyStoreNotRegistered
	}
	return keyStore, nil
}

func AddKey(providerName string, hashString string, keyPairNameId string, privateKey string) error {
	ks, err := getKeyStore()
	if err != nil {
		return err
	}
	return ks.AddKey(providerName, hashString, keyPairNameId, privateKey)
}

// return: []KeyValue{Key:KeyPairNameId, Value:PrivateKey}
func ListKey(providerName string, hashString string) ([]*irs.KeyValue, error) {
	ks, err := getKeyStore()
	if err != nil {
		return nil, err
	}
	return ks.ListKey(providerName, hashString)
}

// return: KeyValue{Key:KeyPairNameId, Value:PrivateKey}
func GetKey(providerName string, hashString string, keyPairNameId string) (*irs.KeyValue, error) {
	ks, err := getKeyStore()
	if err != nil {
		return nil, err
	}
	return ks.GetKey(providerName, hashString, keyPairNameId)
}

func DelKey(providerName string, hashString string, keyPairNameId string) error {
	ks, err := getKeyStore()
	if err != nil {
		return err
	}
	return ks.DelKey(providerName, hashString, keyPairNameId)
}

func GenHash(sourceList []string) (string, error) {
	var keyString string
	for _, str := range sourceList {
		keyString += str
	}
	hasher := md5.New()
	_, err := io.WriteString(hasher, keyString)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hasher.Sum(nil)), nil
}

// ParseKey reads the given RSA private key and create a public one for it.
func MakePublicKeyFromPrivateKey(pem string) (string, error) {
	key, err := ssh.ParseRawPrivateKey([]byte(pem))
	if err != nil {
		return "", err
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return "", fmt.Errorf("%q is not a RSA key", pem)
	}
	pub, err := ssh.NewPublicKey(&rsaKey.PublicKey)
	if err != nil {
		return "", err
	}

	return string(bytes.TrimRight(ssh.MarshalAuthorizedKey(pub), "\n")), nil
}

//-------------------

func ValidateWindowsPassword(pw string) error {

	invalidMSG := `Password must be between 12 and 123 characters long and must have 3 of the following: 
			1 lower case character, 
			1 upper case character, 
			1 number,
			1 special character`

	if len(pw) < 12 || len(pw) > 123 {
		return errors.New(invalidMSG)
	}

	checkNum := 0
	matchCase, err := regexp.MatchString(".*[a-z]+", pw)
	if matchCase && err == nil {
		checkNum++
	}
	matchCase, _ = regexp.MatchString(".*[A-Z]+", pw)
	if matchCase && err == nil {
		checkNum++
	}
	matchCase, _ = regexp.MatchString(".*[0-9]+", pw)
	if matchCase && err == nil {
		checkNum++
	}
	matchCase, _ = regexp.MatchString(`[\{\}\[\]\/?.,;:|\)*~!^\-_+<>@\#$%&\\\=\(\'\"\n\r]+`, pw)
	if matchCase && err == nil {
		checkNum++
	}
	if checkNum >= 3 {
		return nil
	} else {
		return errors.New(invalidMSG)

	}
}

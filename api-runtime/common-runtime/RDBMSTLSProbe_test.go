package commonruntime

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"testing"
	"time"
)

// testLeafCert returns a self-signed certificate with the given DNS and IP SANs.
func testLeafCert(t *testing.T, cn string, dnsNames []string, ips []net.IP) *x509.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     dnsNames,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestCertValidForHost(t *testing.T) {
	// GCP-like: the endpoint is an IP, the certificate has only a DNS SAN
	gcp := testLeafCert(t, "project:instance", []string{"27-uuid.asia-northeast3.sql.goog"}, nil)
	// AWS-like: the endpoint is a DNS name that the certificate covers
	aws := testLeafCert(t, "db.example.rds.amazonaws.com", []string{"db.example.rds.amazonaws.com", "*.example.rds.amazonaws.com"}, nil)
	// a certificate with an IP SAN
	ipCert := testLeafCert(t, "db", nil, []net.IP{net.ParseIP("10.0.1.12")})
	// OpenStack Trove/NHN-like: no SAN at all, only a Common Name
	noSAN := testLeafCert(t, "MySQL_Server_Auto_Generated_Server_Certificate", nil, nil)

	tests := []struct {
		name string
		cert *x509.Certificate
		host string
		want bool
	}{
		{"IP endpoint, DNS SAN only", gcp, "34.64.10.20", false},
		{"DNS endpoint covered by SAN", aws, "db.example.rds.amazonaws.com", true},
		{"DNS endpoint covered by wildcard SAN", aws, "other.example.rds.amazonaws.com", true},
		{"DNS endpoint not covered", aws, "db.other.com", false},
		{"IP endpoint in IP SAN", ipCert, "10.0.1.12", true},
		{"IP endpoint not in IP SAN", ipCert, "10.0.1.13", false},
		{"no SAN, host equals CN", noSAN, "MySQL_Server_Auto_Generated_Server_Certificate", false},
		{"empty host", aws, "", false},
	}
	for _, tt := range tests {
		if got := certValidForHost(tt.cert, tt.host); got != tt.want {
			t.Errorf("%s: certValidForHost(%q) = %v, want %v", tt.name, tt.host, got, tt.want)
		}
	}
}

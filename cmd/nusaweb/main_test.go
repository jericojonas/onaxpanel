package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nusapanel/internal/webserver"
)

func TestTLSServerSelectsCertificateForHostname(t *testing.T) {
	first, firstCert := testCertificate(t, "panel.example")
	second, secondCert := testCertificate(t, "site.example")
	server, err := newTLSServer(webserver.TLS{
		Listen:                 ":443",
		CertFile:               first.CertFile,
		KeyFile:                first.KeyFile,
		AdditionalCertificates: []webserver.TLSCertificate{second},
	}, http.NotFoundHandler(), nil)
	if err != nil {
		t.Fatal(err)
	}

	testServer := httptest.NewUnstartedServer(server.Handler)
	testServer.TLS = server.TLSConfig
	testServer.StartTLS()
	defer testServer.Close()

	roots := x509.NewCertPool()
	roots.AddCert(firstCert)
	roots.AddCert(secondCert)
	for _, host := range []string{"panel.example", "site.example"} {
		t.Run(host, func(t *testing.T) {
			conn, err := tls.Dial("tcp", testServer.Listener.Addr().String(), &tls.Config{
				RootCAs:    roots,
				ServerName: host,
				MinVersion: tls.VersionTLS12,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.ConnectionState().PeerCertificates[0].VerifyHostname(host); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTLSServerRejectsUnreadableAdditionalCertificate(t *testing.T) {
	first, _ := testCertificate(t, "panel.example")
	_, err := newTLSServer(webserver.TLS{
		CertFile:               first.CertFile,
		KeyFile:                first.KeyFile,
		AdditionalCertificates: []webserver.TLSCertificate{{CertFile: "/missing", KeyFile: "/missing"}},
	}, http.NotFoundHandler(), nil)
	if err == nil {
		t.Fatal("expected an error for an unreadable certificate")
	}
}

func testCertificate(t *testing.T, hostname string) (webserver.TLSCertificate, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: hostname},
		DNSNames:     []string{hostname},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	pair := webserver.TLSCertificate{CertFile: filepath.Join(dir, "cert.pem"), KeyFile: filepath.Join(dir, "key.pem")}
	if err := os.WriteFile(pair.CertFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pair.KeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	return pair, cert
}

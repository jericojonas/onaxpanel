package panel

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTLSInventoryAndRenewalAuthorization(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		DNSNames:     []string{"site.example"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cert.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	h := newTestHandler(t)
	cookie := login(t, h, "correct horse battery staple")
	h.config.CertificateFiles = []string{path}
	h.certbotStatus = func() (unitStatus, error) {
		return unitStatus{ActiveState: "inactive", Result: "success", LastExit: "earlier"}, nil
	}
	calls := 0
	h.startCertbot = func() error { calls++; return nil }
	request := func(method, path, origin string, authenticated bool) *httptest.ResponseRecorder {
		req := newTLSRequest(method, "panel.example", path, `{}`)
		req.Header.Set("Origin", origin)
		if authenticated {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if got := request("GET", "/api/tls", "", false).Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", got)
	}
	inventory := request("GET", "/api/tls", "", true)
	if inventory.Code != http.StatusOK || !strings.Contains(inventory.Body.String(), "site.example") {
		t.Fatalf("certificate inventory status = %d, body = %s", inventory.Code, inventory.Body.String())
	}
	if got := request("POST", "/api/tls/renew", "https://panel.example", true).Code; got != http.StatusForbidden {
		t.Fatalf("disabled feature status = %d", got)
	}
	h.config.ServiceManagement = true
	if got := request("POST", "/api/tls/renew", "https://panel.example", true).Code; got != http.StatusForbidden {
		t.Fatalf("disabled MFA status = %d", got)
	}
	h.mfa.Enabled = true
	if got := request("POST", "/api/tls/renew", "https://other.example", true).Code; got != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d", got)
	}
	if got := request("POST", "/api/tls/renew", "https://panel.example", true).Code; got != http.StatusAccepted || calls != 1 {
		t.Fatalf("renewal request status = %d, calls = %d", got, calls)
	}
	h.startCertbot = func() error { return errors.New("systemd failure") }
	if got := request("POST", "/api/tls/renew", "https://panel.example", true).Code; got != http.StatusBadGateway {
		t.Fatalf("failed renewal request status = %d", got)
	}
	if err := os.WriteFile(path, []byte("invalid certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := request("GET", "/api/tls", "", true).Code; got != http.StatusServiceUnavailable {
		t.Fatalf("invalid certificate status = %d", got)
	}
}

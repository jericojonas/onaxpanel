package panel

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDNSManagementAuthorizationAndRecords(t *testing.T) {
	const token = "dop_v1_thisisafaketokenforunittest"
	var calls []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "bad token", http.StatusUnauthorized)
			return
		}
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch {
		case r.URL.Path == "/v2/domains":
			fmt.Fprint(w, `{"domains":[{"name":"example.com"}],"meta":{"total":1},"links":{}}`)
		case r.URL.Path == "/v2/domains/example.com/records" && r.Method == http.MethodGet:
			if r.URL.Query().Get("page") == "1" {
				fmt.Fprint(w, `{"domain_records":[{"id":1,"type":"A","name":"@","data":"192.0.2.1","ttl":1800}],"meta":{"total":2},"links":{"pages":{"next":"https://untrusted.invalid"}}}`)
			} else {
				fmt.Fprint(w, `{"domain_records":[{"id":2,"type":"NS","name":"@","data":"ns1.example.com","ttl":1800}],"meta":{"total":2},"links":{}}`)
			}
		case r.URL.Path == "/v2/domains/example.com/records/2" && r.Method == http.MethodGet:
			fmt.Fprint(w, `{"domain_record":{"id":2,"type":"NS"}}`)
		case r.URL.Path == "/v2/domains/example.com/records/1" && r.Method == http.MethodGet:
			fmt.Fprint(w, `{"domain_record":{"id":1,"type":"A"}}`)
		case r.Method == http.MethodPost || r.Method == http.MethodPatch || r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	h := newTestHandler(t)
	cookie := login(t, h, "correct horse battery staple")
	h.config.DNSCredentialsDir = filepath.Join(t.TempDir(), "credentials")
	h.dns = newDigitalOceanDNS(h.config.DNSCredentialsDir)
	h.dns.baseURL = upstream.URL
	h.mfa.Enabled = true
	request := func(method, path, body, origin string, authenticated bool) *httptest.ResponseRecorder {
		req := newTLSRequest(method, "panel.example", path, body)
		req.Header.Set("Origin", origin)
		if authenticated {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if got := request("GET", "/api/dns/zones", "", "", false).Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", got)
	}
	if got := request("POST", "/api/dns/token", `{}`, "https://other.example", true).Code; got != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d", got)
	}
	h.mfa.Enabled = false
	if got := request("GET", "/api/dns/status", "", "", true).Code; got != http.StatusForbidden {
		t.Fatalf("disabled MFA status = %d", got)
	}
	h.mfa.Enabled = true
	payload := fmt.Sprintf(`{"token":%q,"password":"correct horse battery staple"}`, token)
	if got := request("POST", "/api/dns/token", payload, "https://panel.example", true).Code; got != http.StatusNoContent {
		t.Fatalf("token status = %d", got)
	}
	info, err := os.Stat(filepath.Join(h.config.DNSCredentialsDir, "token"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("token file mode = %v, error = %v", info, err)
	}
	status := request("GET", "/api/dns/status", "", "", true)
	if strings.Contains(status.Body.String(), token) || !strings.Contains(status.Body.String(), `"configured":true`) {
		t.Fatal("status must indicate configuration without exposing token")
	}
	before := len(calls)
	if got := request("GET", "/api/dns/records?domain=example.com%2F..", "", "", true).Code; got != http.StatusBadRequest || len(calls) != before {
		t.Fatalf("invalid domain status = %d; upstream calls = %d", got, len(calls)-before)
	}
	records := request("GET", "/api/dns/records?domain=example.com", "", "", true)
	if records.Code != http.StatusOK || !strings.Contains(records.Body.String(), `"id":2`) {
		t.Fatalf("paginated records status = %d, body = %s", records.Code, records.Body.String())
	}
	if got := request("POST", "/api/dns/records", `{"domain":"example.com","type":"A","name":"www","data":"192.0.2.1","ttl":1800}`, "https://panel.example", true).Code; got != http.StatusNoContent {
		t.Fatalf("create record status = %d", got)
	}
	if got := request("PATCH", "/api/dns/records", `{"domain":"example.com","id":1,"type":"TXT","name":"www","data":"value","ttl":1800}`, "https://panel.example", true).Code; got != http.StatusNoContent {
		t.Fatalf("update record status = %d", got)
	}
	before = len(calls)
	if got := request("DELETE", "/api/dns/records", `{"domain":"example.com","id":2}`, "https://panel.example", true).Code; got != http.StatusForbidden || len(calls) != before+1 {
		t.Fatalf("protected NS deletion status = %d; upstream calls = %d", got, len(calls)-before)
	}
	if got := request("DELETE", "/api/dns/records", `{"domain":"example.com","id":1}`, "https://panel.example", true).Code; got != http.StatusNoContent {
		t.Fatalf("delete record status = %d", got)
	}
	if got := request("POST", "/api/dns/zones", `{"name":"new.example"}`, "https://panel.example", true).Code; got != http.StatusNoContent {
		t.Fatalf("create zone status = %d", got)
	}
	before = len(calls)
	if got := request("DELETE", "/api/dns/zones", `{"name":"example.com","confirm":"other.com"}`, "https://panel.example", true).Code; got != http.StatusBadRequest || len(calls) != before {
		t.Fatalf("unconfirmed zone deletion status = %d; upstream calls = %d", got, len(calls)-before)
	}
	if got := request("DELETE", "/api/dns/zones", `{"name":"example","confirm":"example"}`, "https://panel.example", true).Code; got != http.StatusBadRequest {
		t.Fatalf("invalid zone deletion status = %d", got)
	}
	if got := request("DELETE", "/api/dns/zones", `{"name":"panel.example","confirm":"panel.example"}`, "https://panel.example", true).Code; got != http.StatusConflict || len(calls) != before {
		t.Fatalf("panel zone deletion status = %d; upstream calls = %d", got, len(calls)-before)
	}
	if got := request("DELETE", "/api/dns/zones", `{"name":"example.com","confirm":"example.com"}`, "https://panel.example", true).Code; got != http.StatusNoContent || calls[len(calls)-1] != "DELETE /v2/domains/example.com" {
		t.Fatalf("delete zone status = %d; last call = %q", got, calls[len(calls)-1])
	}
	bad := fmt.Sprintf(`{"token":%q,"password":"wrong password"}`, token)
	if got := request("POST", "/api/dns/token", bad, "https://panel.example", true).Code; got != http.StatusUnauthorized {
		t.Fatalf("wrong password status = %d", got)
	}
	saved, err := h.dns.token()
	if err != nil || saved != token {
		t.Fatal("failed token replacement must retain existing token")
	}
}

func TestDNSDoesNotFollowRedirectsOrAcceptIncompletePages(t *testing.T) {
	redirectTargetCalled := false
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirectTargetCalled = true
	}))
	defer target.Close()
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
			return
		}

		fmt.Fprint(w, `{"domains":[],"meta":{"total":1},"links":{}}`)
	}))
	defer provider.Close()
	dns := newDigitalOceanDNS(t.TempDir())
	dns.baseURL = provider.URL
	if err := dns.call(context.Background(), "fake-test-token-long-enough", http.MethodGet, "/redirect", nil, nil); err == nil || redirectTargetCalled {
		t.Fatal("redirect must fail without sending the token to another host")
	}
	if _, err := dns.list(context.Background(), "fake-test-token-long-enough", "/v2/domains", "domains"); err == nil {
		t.Fatal("incomplete pagination must not be reported as success")
	}
}

func TestDNSCredentialWriteRequiresStillValidSession(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		fmt.Fprint(w, `{"domains":[]}`)
	}))
	defer provider.Close()
	h := newTestHandler(t)
	cookie := login(t, h, "correct horse battery staple")
	h.config.DNSCredentialsDir = filepath.Join(t.TempDir(), "credentials")
	h.dns = newDigitalOceanDNS(h.config.DNSCredentialsDir)
	h.dns.baseURL = provider.URL
	h.mfa.Enabled = true
	req := newTLSRequest(http.MethodPost, "panel.example", "/api/dns/token",
		`{"token":"dop_v1_thisisafaketokenforunittest","password":"correct horse battery staple"}`)
	req.Header.Set("Origin", "https://panel.example")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(rec, req)
		close(done)
	}()
	<-started
	h.mu.Lock()
	clear(h.sessions)
	h.mu.Unlock()
	close(release)
	<-done
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d", rec.Code)
	}
	if _, err := os.Stat(filepath.Join(h.config.DNSCredentialsDir, "token")); !os.IsNotExist(err) {
		t.Fatalf("token must not be stored after session revocation: %v", err)
	}
}

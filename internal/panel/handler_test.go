package panel

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLoginRequiresHTTPSAndSameOrigin(t *testing.T) {
	handler := newTestHandler(t)

	request := httptest.NewRequest(http.MethodPost, "http://panel.example/api/login", strings.NewReader(`{"username":"admin","password":"correct horse battery staple"}`))
	request.Host = "panel.example"
	request.Header.Set("Origin", "http://panel.example")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("HTTP login status = %d, want %d", response.Code, http.StatusForbidden)
	}

	request = newTLSRequest(http.MethodPost, "panel.example", "/api/login", `{"username":"admin","password":"correct horse battery staple"}`)
	request.Header.Set("Origin", "https://other.example")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("cross-origin login status = %d, want %d", response.Code, http.StatusForbidden)
	}
}

func TestValidateOriginMatchesRequestPort(t *testing.T) {
	handler := newTestHandler(t)
	tests := []struct {
		host, origin string
		allowed      bool
	}{
		{"panel.example", "https://panel.example", true},
		{"panel.example:443", "https://panel.example", true},
		{"panel.example", "https://panel.example:443", true},
		{"panel.example:18443", "https://panel.example:18443", true},
		{"panel.example:18443", "https://panel.example", false},
		{"panel.example:18443", "https://panel.example:18444", false},
		{"other.example:18443", "https://panel.example:18443", false},
		{"panel.example:18443", "https://other.example:18443", false},
		{"panel.example:18443", "https://user@panel.example:18443", false},
	}
	for _, tt := range tests {
		t.Run(tt.host+"_"+tt.origin, func(t *testing.T) {
			request := newTLSRequest(http.MethodPost, tt.host, "/api/login", "")
			request.Header.Set("Origin", tt.origin)
			if got := handler.validateOrigin(request); got != tt.allowed {
				t.Fatalf("validateOrigin() = %v, want %v", got, tt.allowed)
			}
		})
	}
}

func TestLoginSetsSecureSessionAndAuthenticatesRequests(t *testing.T) {
	handler := newTestHandler(t)
	request := newTLSRequest(http.MethodPost, "panel.example", "/api/login", `{"username":"admin","password":"correct horse battery staple"}`)
	request.Header.Set("Origin", "https://panel.example")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("login status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	cookie := response.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Fatalf("session cookie is missing required security attributes: %#v", cookie)
	}

	request = newTLSRequest(http.MethodGet, "panel.example", "/api/session", "")
	request.AddCookie(cookie)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("authenticated session status = %d, want %d", response.Code, http.StatusOK)
	}
	var session sessionResponse
	if err := json.Unmarshal(response.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session.Username != "admin" {
		t.Fatalf("username = %q, want admin", session.Username)
	}
}

func TestPasswordChangeInvalidatesExistingSessions(t *testing.T) {
	handler := newTestHandler(t)
	cookie := login(t, handler, "correct horse battery staple")
	request := newTLSRequest(http.MethodPost, "panel.example", "/api/password", `{"current_password":"correct horse battery staple","new_password":"new correct horse battery staple"}`)
	request.AddCookie(cookie)
	request.Header.Set("Origin", "https://panel.example")
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusNoContent {
		t.Fatalf("password change status = %d, want %d: %s", response.Code, http.StatusNoContent, response.Body.String())
	}
	request = newTLSRequest(http.MethodGet, "panel.example", "/api/session", "")
	request.AddCookie(cookie)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("old session status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
	if !VerifyPasswordHash(readTestHash(t, handler.config.PasswordHashFile), []byte("new correct horse battery staple")) {
		t.Fatal("new password hash does not match the replacement password")
	}
	if _, err := os.Stat(handler.config.InitialPasswordFile); !os.IsNotExist(err) {
		t.Fatalf("initial password file still exists after password change: %v", err)
	}
}

func TestConcurrentPasswordChangesDoNotReuseOldPassword(t *testing.T) {
	handler := newTestHandler(t)
	const attempts = 4
	start := make(chan struct{})
	type result struct {
		status   int
		password string
	}
	results := make(chan result, attempts)
	var ready sync.WaitGroup
	ready.Add(attempts)
	for i := 0; i < attempts; i++ {
		password := fmt.Sprintf("new password for account %d", i)
		go func() {
			request := newTLSRequest(http.MethodPost, "panel.example", "/api/password",
				fmt.Sprintf(`{"current_password":"correct horse battery staple","new_password":%q}`, password))
			response := httptest.NewRecorder()
			ready.Done()
			<-start
			handler.changePassword(response, request)
			results <- result{status: response.Code, password: password}
		}()
	}
	ready.Wait()
	close(start)
	var success string
	for i := 0; i < attempts; i++ {
		result := <-results
		switch result.status {
		case http.StatusNoContent:
			if success != "" {
				t.Fatal("multiple password changes accepted the same old password")
			}
			success = result.password
		case http.StatusUnauthorized:
		default:
			t.Fatalf("unexpected password change status: %d", result.status)
		}
	}
	if success == "" {
		t.Fatal("no password change succeeded")
	}
	if !VerifyPasswordHash(readTestHash(t, handler.config.PasswordHashFile), []byte(success)) ||
		!VerifyPasswordHash(handler.password, []byte(success)) {
		t.Fatal("in-memory and persisted credentials do not match the successful change")
	}
}

func TestLoginIsRateLimited(t *testing.T) {
	handler := newTestHandler(t)
	for attempt := 0; attempt < maxLoginAttempts; attempt++ {
		request := newTLSRequest(http.MethodPost, "panel.example", "/api/login", `{"username":"admin","password":"incorrect password"}`)
		request.Header.Set("Origin", "https://panel.example")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d status = %d, want %d", attempt+1, response.Code, http.StatusUnauthorized)
		}
	}

	request := newTLSRequest(http.MethodPost, "panel.example", "/api/login", `{"username":"admin","password":"correct horse battery staple"}`)
	request.Header.Set("Origin", "https://panel.example")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusTooManyRequests {
		t.Fatalf("rate-limited login status = %d, want %d", response.Code, http.StatusTooManyRequests)
	}
}

func TestPHPServiceStatusDistinguishesUnconfiguredPool(t *testing.T) {
	state, detail, _ := phpPoolStatus("", nil, func(string) bool { return false })
	if state != "not_configured" {
		t.Fatalf("state = %q, want not_configured", state)
	}
	if detail != "Pool PHP-FPM per website belum dikonfigurasi" {
		t.Fatalf("detail = %q, want explicit unconfigured-pool message", detail)
	}
	if version := phpVersion(""); version != "Belum dikonfigurasi" {
		t.Fatalf("site PHP status = %q, want Belum dikonfigurasi", version)
	}
}

func newTestHandler(t *testing.T) *Handler {
	t.Helper()
	password := []byte("correct horse battery staple")
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	hashPath := filepath.Join(root, "password.bcrypt")
	if err := os.WriteFile(hashPath, append(hash, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	initialPasswordPath := filepath.Join(root, "initial-password")
	if err := os.WriteFile(initialPasswordPath, []byte("temporary"), 0600); err != nil {
		t.Fatal(err)
	}
	handler, err := NewHandler(Config{
		Host:                "panel.example",
		Username:            "admin",
		PasswordHashFile:    hashPath,
		InitialPasswordFile: initialPasswordPath,
		DataRoot:            root,
		PHPFpmSocket:        filepath.Join(root, "php-fpm.sock"),
		Sites: []Site{{
			Hosts: []string{"site.example"},
			Root:  root,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func newTLSRequest(method, host, path, body string) *http.Request {
	request := httptest.NewRequest(method, "https://"+host+path, strings.NewReader(body))
	request.Host = host
	request.RemoteAddr = "192.0.2.10:4567"
	request.TLS = &tls.ConnectionState{HandshakeComplete: true}
	return request
}

func login(t *testing.T, handler *Handler, password string) *http.Cookie {
	t.Helper()
	request := newTLSRequest(http.MethodPost, "panel.example", "/api/login", `{"username":"admin","password":"`+password+`"}`)
	request.Header.Set("Origin", "https://panel.example")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("login status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	return response.Result().Cookies()[0]
}

func readTestHash(t *testing.T, path string) []byte {
	t.Helper()
	hash, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(strings.TrimSpace(string(hash)))
}

func TestExpiredSessionsAreRejected(t *testing.T) {
	handler := newTestHandler(t)
	token := strings.Repeat("a", 32)
	handler.sessions[sha256Sum(token)] = time.Now().Add(-time.Minute)
	request := newTLSRequest(http.MethodGet, "panel.example", "/api/session", "")
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	response := httptest.NewRecorder()

	handler.ServeHTTP(response, request)

	if response.Code != http.StatusUnauthorized {
		t.Fatalf("expired session status = %d, want %d", response.Code, http.StatusUnauthorized)
	}
}

func sha256Sum(value string) [32]byte {
	return sha256.Sum256([]byte(value))
}

func TestPickServerIP(t *testing.T) {
	addr := func(cidr string) net.Addr {
		ip, prefix, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		prefix.IP = ip
		return prefix
	}
	cases := []struct {
		name  string
		addrs []net.Addr
		want  string
	}{
		{"public wins over private", []net.Addr{addr("127.0.0.1/8"), addr("10.77.0.10/24"), addr("100.64.1.2/10"), addr("152.42.208.179/20")}, "152.42.208.179"},
		{"private fallback behind NAT", []net.Addr{addr("127.0.0.1/8"), addr("fe80::1/64"), addr("192.168.1.5/24")}, "192.168.1.5"},
		{"none", []net.Addr{addr("127.0.0.1/8"), addr("::1/128")}, ""},
	}
	for _, tc := range cases {
		if got := pickServerIP(tc.addrs); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

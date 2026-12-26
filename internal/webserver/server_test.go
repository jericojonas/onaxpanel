package webserver

import (
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoutesByHostAndServesStaticFiles(t *testing.T) {
	alphaRoot := makeSiteRoot(t, "alpha")
	fallbackRoot := makeSiteRoot(t, "fallback")
	handler, err := NewHandler(Config{
		Listen: ":8080",
		Sites: []Site{
			{Hosts: []string{"alpha.example"}, Root: alphaRoot, PHPFpmSocket: "/run/php/php-fpm.sock"},
			{Hosts: []string{"*"}, Root: fallbackRoot, PHPFpmSocket: "/run/php/php-fpm.sock"},
		},
	}, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		host string
		want string
	}{
		{name: "configured host with port", host: "ALPHA.EXAMPLE:8080", want: "alpha"},
		{name: "fallback host", host: "unknown.example", want: "fallback"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "http://"+test.host+"/", nil)
			request.Host = test.host
			response := httptest.NewRecorder()

			handler.ServeHTTP(response, request)

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
			}
			if body := strings.TrimSpace(response.Body.String()); body != test.want {
				t.Fatalf("body = %q, want %q", body, test.want)
			}
			if got := response.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if got := response.Header().Get("Content-Security-Policy"); got != "" {
				t.Fatalf("public site received unexpected Content-Security-Policy %q", got)
			}
		})
	}
}

func TestHiddenFilesAndEscapingSymlinksAreNotServed(t *testing.T) {
	root := makeSiteRoot(t, "public")
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape.txt")); err != nil {
		t.Fatal(err)
	}
	handler := newTestHandler(t, []Site{{Hosts: []string{"*"}, Root: root, PHPFpmSocket: "/run/php/php-fpm.sock"}})

	for _, path := range []string{"/.env", "/escape.txt"} {
		request := httptest.NewRequest(http.MethodGet, "http://example.test"+path, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusNotFound {
			t.Errorf("GET %s status = %d, want %d", path, response.Code, http.StatusNotFound)
		}
	}
}

func TestWellKnownAcmePathRemainsServable(t *testing.T) {
	root := makeSiteRoot(t, "acme")
	challengeDir := filepath.Join(root, ".well-known", "acme-challenge")
	if err := os.MkdirAll(challengeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(challengeDir, "token"), []byte("challenge"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler := newTestHandler(t, []Site{{Hosts: []string{"*"}, Root: root, PHPFpmSocket: "/run/php/php-fpm.sock"}})

	request := httptest.NewRequest(http.MethodGet, "http://example.test/.well-known/acme-challenge/token", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "challenge" {
		t.Fatalf("response = %d %q, want 200 challenge", response.Code, response.Body.String())
	}
}

func TestAdditionalTLSCertificateRequiresAbsolutePaths(t *testing.T) {
	_, err := NewHandler(Config{
		Listen: ":80",
		TLS: TLS{
			Listen:                 ":443",
			CertFile:               "/etc/cert.pem",
			KeyFile:                "/etc/key.pem",
			AdditionalCertificates: []TLSCertificate{{CertFile: "/etc/site.pem", KeyFile: "relative-key.pem"}},
		},
		Sites: []Site{{Hosts: []string{"site.example"}, Root: makeSiteRoot(t, "site")}},
	}, nil)
	if err == nil {
		t.Fatal("expected an error for a relative additional certificate key path")
	}
}

func TestHTTPSRedirectPreservesACMEChallenges(t *testing.T) {
	root := makeSiteRoot(t, "panel")
	challengeDir := filepath.Join(root, ".well-known", "acme-challenge")
	if err := os.MkdirAll(challengeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(challengeDir, "token"), []byte("challenge"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler, err := NewHandler(Config{
		Listen: ":80",
		TLS: TLS{
			Listen:   ":443",
			CertFile: "/etc/nusapanel/tls/fullchain.pem",
			KeyFile:  "/etc/nusapanel/tls/privkey.pem",
		},
		Sites: []Site{
			{Hosts: []string{"panel.example"}, Root: root, PHPFpmSocket: "/run/php/php8.3-fpm.sock", HTTPSRedirect: true},
			{Hosts: []string{"*"}, Root: makeSiteRoot(t, "fallback"), PHPFpmSocket: "/run/php/php8.3-fpm.sock"},
		},
	}, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, "http://panel.example/account?tab=security", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusPermanentRedirect {
		t.Fatalf("panel redirect status = %d, want %d", response.Code, http.StatusPermanentRedirect)
	}
	if got := response.Header().Get("Location"); got != "https://panel.example/account?tab=security" {
		t.Fatalf("redirect location = %q", got)
	}

	request = httptest.NewRequest(http.MethodGet, "http://panel.example/.well-known/acme-challenge/token", nil)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "challenge" {
		t.Fatalf("ACME response = %d %q, want 200 challenge", response.Code, response.Body.String())
	}
}

func TestPanelAPIIsRoutedOnlyOnConfiguredPanelHost(t *testing.T) {
	root := makeSiteRoot(t, "static")
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "authenticated API")
	})
	config := Config{
		Listen: ":80",
		Panel: Panel{
			Host:             "panel.example",
			Username:         "admin",
			PasswordHashFile: "/var/lib/nusapanel/admin.bcrypt",
			DataRoot:         "/srv/nusapanel",
			AdminAllowedIPs:  []string{"10.77.0.2/32"},
		},
		Sites: []Site{
			{Hosts: []string{"panel.example"}, Root: root, PHPFpmSocket: "/run/php/php8.3-fpm.sock"},
			{Hosts: []string{"*"}, Root: root, PHPFpmSocket: "/run/php/php8.3-fpm.sock"},
		},
	}
	handler, err := NewHandlerWithPanel(config, log.New(io.Discard, "", 0), "panel.example", api)
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, "http://panel.example/", nil)
	request.RemoteAddr = "10.77.0.2:4567"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("panel HTTP status = %d, want %d until TLS is configured", response.Code, http.StatusServiceUnavailable)
	}

	request = httptest.NewRequest(http.MethodGet, "https://panel.example/api/dashboard", nil)
	request.RemoteAddr = "10.77.0.2:4567"
	request.TLS = &tls.ConnectionState{HandshakeComplete: true}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Body.String() != "authenticated API" {
		t.Fatalf("panel API body = %q, want authenticated API", response.Body.String())
	}

	request = httptest.NewRequest(http.MethodGet, "https://panel.example/", nil)
	request.RemoteAddr = "10.77.0.2:4567"
	request.TLS = &tls.ConnectionState{HandshakeComplete: true}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("panel page = %d Cache-Control %q, want 200 no-cache", response.Code, response.Header().Get("Cache-Control"))
	}

	request = httptest.NewRequest(http.MethodGet, "http://other.example/", nil)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Header().Get("Cache-Control") != "" {
		t.Fatalf("non-panel host Cache-Control = %q, want none", response.Header().Get("Cache-Control"))
	}

	request = httptest.NewRequest(http.MethodGet, "http://other.example/api/dashboard", nil)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound || strings.Contains(response.Body.String(), "authenticated API") {
		t.Fatalf("non-panel host API response = %d %q", response.Code, response.Body.String())
	}
}

func TestPanelHostIsRestrictedToAdminIPsButAllowsACME(t *testing.T) {
	root := makeSiteRoot(t, "panel login")
	challengeDir := filepath.Join(root, ".well-known", "acme-challenge")
	if err := os.MkdirAll(challengeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(challengeDir, "token"), []byte("challenge"), 0o644); err != nil {
		t.Fatal(err)
	}
	api := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "authenticated API")
	})
	handler, err := NewHandlerWithPanel(Config{
		Listen: ":80",
		TLS: TLS{
			Listen:   ":443",
			CertFile: "/etc/nusapanel/tls/fullchain.pem",
			KeyFile:  "/etc/nusapanel/tls/privkey.pem",
		},
		Panel: Panel{
			Host:             "panel.example",
			Username:         "admin",
			PasswordHashFile: "/var/lib/nusapanel/admin.bcrypt",
			DataRoot:         "/srv/nusapanel",
			AdminAllowedIPs:  []string{"10.77.0.2/32"},
		},
		Sites: []Site{
			{Hosts: []string{"panel.example"}, Root: root, HTTPSRedirect: true},
			{Hosts: []string{"*"}, Root: makeSiteRoot(t, "fallback")},
		},
	}, log.New(io.Discard, "", 0), "panel.example", api)
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodGet, "https://panel.example/", nil)
	request.RemoteAddr = "203.0.113.8:4567"
	request.TLS = &tls.ConnectionState{HandshakeComplete: true}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("public panel status = %d, want %d", response.Code, http.StatusForbidden)
	}
	if strings.Contains(response.Body.String(), "panel login") {
		t.Fatal("panel content was served to a disallowed IP")
	}

	request = httptest.NewRequest(http.MethodGet, "https://panel.example/api/dashboard", nil)
	request.RemoteAddr = "10.77.0.2:4567"
	request.TLS = &tls.ConnectionState{HandshakeComplete: true}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Body.String() != "authenticated API" {
		t.Fatalf("allowed panel response = %q, want authenticated API", response.Body.String())
	}

	server := handler.(*Server)
	if err := server.SetExtraAdminNetworks([]string{"203.0.113.8/32"}); err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodGet, "https://panel.example/api/dashboard", nil)
	request.RemoteAddr = "203.0.113.8:4567"
	request.TLS = &tls.ConnectionState{HandshakeComplete: true}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Body.String() != "authenticated API" {
		t.Fatalf("runtime-allowed panel response = %d %q", response.Code, response.Body.String())
	}
	if err := server.SetExtraAdminNetworks(nil); err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("runtime-removed panel status = %d, want 403", response.Code)
	}

	request = httptest.NewRequest(http.MethodGet, "http://panel.example/.well-known/acme-challenge/token", nil)
	request.RemoteAddr = "203.0.113.8:4567"
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "challenge" {
		t.Fatalf("public ACME response = %d %q, want 200 challenge", response.Code, response.Body.String())
	}
}

func TestStaticPostIsRejected(t *testing.T) {
	root := makeSiteRoot(t, "site")
	handler := newTestHandler(t, []Site{{Hosts: []string{"*"}, Root: root, PHPFpmSocket: "/run/php/php-fpm.sock"}})

	request := httptest.NewRequest(http.MethodPost, "http://example.test/index.html", strings.NewReader("data"))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusMethodNotAllowed)
	}
	if got := response.Header().Get("Allow"); got != "GET, HEAD" {
		t.Fatalf("Allow = %q, want %q", got, "GET, HEAD")
	}
}

func TestPHPIsDisabledWithoutSiteSpecificSocket(t *testing.T) {
	root := makeSiteRoot(t, "")
	if err := os.WriteFile(filepath.Join(root, "index.php"), []byte("<?php"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler := newTestHandler(t, []Site{{Hosts: []string{"*"}, Root: root}})

	request := httptest.NewRequest(http.MethodGet, "http://example.test/index.php", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	if body := strings.TrimSpace(response.Body.String()); body != "PHP is not configured for this site" {
		t.Fatalf("body = %q, want an explicit PHP configuration error", body)
	}
}

func TestPHPFPMBridge(t *testing.T) {
	root := makeSiteRoot(t, "")
	scriptPath := filepath.Join(root, "index.php")
	if err := os.WriteFile(scriptPath, []byte("<?php echo 'unused';"), 0o644); err != nil {
		t.Fatal(err)
	}
	resolvedScriptPath, err := filepath.EvalSymlinks(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	scriptPath = resolvedScriptPath

	socketPath := filepath.Join(t.TempDir(), "php-fpm.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	type receivedRequest struct {
		params map[string]string
		body   string
	}
	received := make(chan receivedRequest, 1)
	serverErr := make(chan error, 1)
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer connection.Close()

		var encodedParams []byte
		var body strings.Builder
		for {
			record, err := readFCGIRecord(connection)
			if err != nil {
				serverErr <- err
				return
			}
			switch record.recordType {
			case fcgiParams:
				encodedParams = append(encodedParams, record.content...)
			case fcgiStdin:
				body.Write(record.content)
				if len(record.content) == 0 {
					params, err := decodeFCGIParams(encodedParams)
					if err != nil {
						serverErr <- err
						return
					}
					received <- receivedRequest{params: params, body: body.String()}
					if err := writeFCGIRecord(connection, fcgiStdout, fcgiRequestID, []byte("Status: 201 Created\r\nContent-Type: text/plain\r\nX-Engine: custom\r\n\r\nphp response")); err != nil {
						serverErr <- err
						return
					}
					if err := writeFCGIRecord(connection, fcgiEndRequest, fcgiRequestID, []byte{0, 0, 0, 0, 0, 0, 0, 0}); err != nil {
						serverErr <- err
					}
					return
				}
			}
		}
	}()

	handler, err := NewHandler(Config{
		Listen: ":8080",
		Sites: []Site{{
			Hosts:        []string{"example.test"},
			Root:         root,
			PHPFpmSocket: socketPath,
		}},
	}, log.New(os.Stderr, "test ", log.LstdFlags))
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "http://example.test/index.php?item=1", strings.NewReader("payload"))
	request.Host = "example.test"
	request.RemoteAddr = "192.0.2.3:4567"
	request.Header.Set("X-Test-Header", "header-value")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body=%q", response.Code, http.StatusCreated, response.Body.String())
	}
	if response.Body.String() != "php response" {
		t.Fatalf("body = %q, want %q", response.Body.String(), "php response")
	}
	if got := response.Header().Get("X-Engine"); got != "custom" {
		t.Fatalf("X-Engine = %q, want custom", got)
	}
	if got := response.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}

	select {
	case request := <-received:
		if request.body != "payload" {
			t.Errorf("FastCGI body = %q, want payload", request.body)
		}
		if request.params["SCRIPT_FILENAME"] != scriptPath {
			t.Errorf("SCRIPT_FILENAME = %q, want %q", request.params["SCRIPT_FILENAME"], scriptPath)
		}
		if request.params["QUERY_STRING"] != "item=1" {
			t.Errorf("QUERY_STRING = %q, want item=1", request.params["QUERY_STRING"])
		}
		if request.params["HTTP_X_TEST_HEADER"] != "header-value" {
			t.Errorf("HTTP_X_TEST_HEADER = %q, want header-value", request.params["HTTP_X_TEST_HEADER"])
		}
	case err := <-serverErr:
		t.Fatalf("fake PHP-FPM server: %v", err)
	}
}

func TestPHPRequestLimitIsCheckedBeforeConnecting(t *testing.T) {
	root := makeSiteRoot(t, "")
	if err := os.WriteFile(filepath.Join(root, "index.php"), []byte("<?php"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler, err := NewHandler(Config{
		Listen:              ":8080",
		MaxRequestBodyBytes: 4,
		Sites: []Site{{
			Hosts:        []string{"*"},
			Root:         root,
			PHPFpmSocket: "/run/php/nonexistent.sock",
		}},
	}, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}

	request := httptest.NewRequest(http.MethodPost, "http://example.test/index.php", strings.NewReader("12345"))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusRequestEntityTooLarge)
	}
}

func makeSiteRoot(t *testing.T, indexContent string) string {
	t.Helper()
	root := t.TempDir()
	if indexContent != "" {
		if err := os.WriteFile(filepath.Join(root, "index.html"), []byte(indexContent), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func newTestHandler(t *testing.T, sites []Site) http.Handler {
	t.Helper()
	handler, err := NewHandler(Config{Listen: ":8080", Sites: sites}, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

func decodeFCGIParams(encoded []byte) (map[string]string, error) {
	params := make(map[string]string)
	for len(encoded) > 0 {
		nameLength, bytesUsed, err := decodeFCGILength(encoded)
		if err != nil {
			return nil, err
		}
		encoded = encoded[bytesUsed:]
		valueLength, bytesUsed, err := decodeFCGILength(encoded)
		if err != nil {
			return nil, err
		}
		encoded = encoded[bytesUsed:]
		if int(nameLength+valueLength) > len(encoded) {
			return nil, io.ErrUnexpectedEOF
		}
		name := string(encoded[:nameLength])
		encoded = encoded[nameLength:]
		value := string(encoded[:valueLength])
		encoded = encoded[valueLength:]
		params[name] = value
	}
	return params, nil
}

func decodeFCGILength(encoded []byte) (uint32, int, error) {
	if len(encoded) == 0 {
		return 0, 0, io.ErrUnexpectedEOF
	}
	if encoded[0]&0x80 == 0 {
		return uint32(encoded[0]), 1, nil
	}
	if len(encoded) < 4 {
		return 0, 0, io.ErrUnexpectedEOF
	}
	length := uint32(encoded[0]&0x7f)<<24 |
		uint32(encoded[1])<<16 |
		uint32(encoded[2])<<8 |
		uint32(encoded[3])
	return length, 4, nil
}

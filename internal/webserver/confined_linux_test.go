//go:build linux

package webserver

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestConfinedFilesServeRegularFilesAndRejectUnsafePaths(t *testing.T) {
	root := makeSiteRoot(t, "public")
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "index.php"), []byte("<?php secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.php.bak", "script.PHTML", "private.inc", "legacy.php6"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "outside.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("index.html", filepath.Join(root, "inside.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(secret), filepath.Join(root, "outside-dir")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(root, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	challengeDir := filepath.Join(root, ".well-known", "acme-challenge")
	if err := os.MkdirAll(challengeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(challengeDir, "token"), []byte("challenge"), 0o644); err != nil {
		t.Fatal(err)
	}

	handler := newTestHandler(t, []Site{{Hosts: []string{"*"}, Root: root, ConfinedFiles: true}})
	for _, test := range []struct {
		path   string
		status int
		body   string
	}{
		{"/", http.StatusOK, "public"},
		{"/.well-known/acme-challenge/token", http.StatusOK, "challenge"},
		{"/.env", http.StatusNotFound, ""},
		{"/outside.txt", http.StatusNotFound, ""},
		{"/outside-dir/secret.txt", http.StatusNotFound, ""},
		{"/inside.txt", http.StatusNotFound, ""},
		{"/pipe", http.StatusNotFound, ""},
		{"/empty/", http.StatusNotFound, ""},
		{"/index.php", http.StatusServiceUnavailable, ""},
		{"/config.php.bak", http.StatusNotFound, ""},
		{"/script.PHTML", http.StatusNotFound, ""},
		{"/private.inc", http.StatusNotFound, ""},
		{"/legacy.php6", http.StatusNotFound, ""},
	} {
		t.Run(test.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://example.test"+test.path, nil))
			if response.Code != test.status {
				t.Fatalf("status = %d, want %d", response.Code, test.status)
			}
			if test.body != "" && strings.TrimSpace(response.Body.String()) != test.body {
				t.Fatalf("body = %q, want %q", response.Body.String(), test.body)
			}
			if test.body == "" && strings.Contains(response.Body.String(), "secret") {
				t.Fatal("response exposed secret content")
			}
		})
	}
}

func TestConfinedFileStaysPinnedAfterPathReplacement(t *testing.T) {
	root := makeSiteRoot(t, "public")
	secret := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, _, _, err := openConfinedFile(root, "/index.html")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := os.Rename(filepath.Join(root, "index.html"), filepath.Join(root, "old.html")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "index.html")); err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(file)
	if err != nil || string(content) != "public" {
		t.Fatalf("pinned file = %q, error = %v", content, err)
	}
	_, _, _, err = openConfinedFile(root, "/index.html")
	if !errors.Is(err, errHiddenPath) {
		t.Fatalf("replacement symlink error = %v, want hidden path", err)
	}
}

func TestConfinedFilesRequirePHPIsolationSettings(t *testing.T) {
	root := makeSiteRoot(t, "site")
	uid := uint32(1)
	for _, site := range []Site{
		{Hosts: []string{"*"}, Root: root, ConfinedFiles: true, PHPFpmSocket: "/run/php/php-fpm.sock"},
		{Hosts: []string{"*"}, Root: root, ConfinedFiles: true, PHPFpmSocket: "/run/php/php-fpm.sock", PHPFpmPeerUID: &uid},
		{Hosts: []string{"*"}, Root: root, ConfinedFiles: true, PHPFpmSocket: "/run/php/php-fpm.sock", PHPFpmRoot: "/var/www/html"},
		{Hosts: []string{"*"}, Root: root, ConfinedFiles: true, PHPFpmSocket: "/run/php/php-fpm.sock", PHPFpmPeerUID: &uid, PHPFpmRoot: "relative"},
	} {
		if _, err := NewHandler(Config{Listen: ":8080", Sites: []Site{site}}, nil); err == nil {
			t.Fatal("expected invalid confined PHP configuration to be rejected")
		}
	}
}

func TestOneHundredConfinedSitesRouteToCorrectRoots(t *testing.T) {
	root := t.TempDir()
	sites := make([]Site, 0, 100)
	for i := 0; i < 100; i++ {
		name := fmt.Sprintf("site-%03d", i)
		siteRoot := filepath.Join(root, name)
		if err := os.Mkdir(siteRoot, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(siteRoot, "index.html"), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		sites = append(sites, Site{Hosts: []string{name + ".example"}, Root: siteRoot, ConfinedFiles: true})
	}
	handler := newTestHandler(t, sites)
	for i := 0; i < 100; i++ {
		name := fmt.Sprintf("site-%03d", i)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://"+name+".example/", nil))
		if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != name {
			t.Fatalf("%s response = %d %q", name, response.Code, response.Body.String())
		}
	}
}

func TestConfinedPHPUsesContainerPaths(t *testing.T) {
	root := makeSiteRoot(t, "site")
	if err := os.WriteFile(filepath.Join(root, "index.php"), []byte("<?php"), 0o644); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "php.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	paramsResult := make(chan map[string]string, 1)
	serverErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		var encoded []byte
		for {
			record, err := readFCGIRecord(conn)
			if err != nil {
				serverErr <- err
				return
			}
			if record.recordType == fcgiParams {
				encoded = append(encoded, record.content...)
			}
			if record.recordType == fcgiStdin && len(record.content) == 0 {
				params, err := decodeFCGIParams(encoded)
				if err != nil {
					serverErr <- err
					return
				}
				paramsResult <- params
				if err := writeFCGIRecord(conn, fcgiStdout, fcgiRequestID, []byte("Content-Type: text/plain\r\n\r\nok")); err != nil {
					serverErr <- err
					return
				}
				if err := writeFCGIRecord(conn, fcgiEndRequest, fcgiRequestID, make([]byte, 8)); err != nil {
					serverErr <- err
				}
				return
			}
		}
	}()
	uid := uint32(os.Getuid())
	site := Site{Root: root, PHPFpmSocket: socket, PHPFpmPeerUID: &uid, PHPFpmRoot: "/var/www/html"}
	server := &Server{config: Config{MaxRequestBodyBytes: 1024}, logger: log.New(io.Discard, "", 0)}
	response := httptest.NewRecorder()
	server.serveConfinedSite(response, httptest.NewRequest(http.MethodGet, "http://example.test/index.php", nil), site)
	if response.Code != http.StatusOK || response.Body.String() != "ok" {
		t.Fatalf("response = %d %q", response.Code, response.Body.String())
	}
	select {
	case params := <-paramsResult:
		if params["SCRIPT_FILENAME"] != "/var/www/html/index.php" || params["DOCUMENT_ROOT"] != "/var/www/html" {
			t.Fatalf("unexpected container paths: %#v", params)
		}
	case err := <-serverErr:
		t.Fatal(err)
	}
}

func TestManagedSiteSuspendRedirectAndFrontController(t *testing.T) {
	root := makeSiteRoot(t, "public")
	server, err := NewServer(Config{Listen: ":8080", MaxRequestBodyBytes: 1 << 20, Sites: []Site{{Hosts: []string{"static.example"}, Root: makeSiteRoot(t, "static")}}}, log.New(io.Discard, "", 0), "", nil)
	if err != nil {
		t.Fatal(err)
	}
	uid := uint32(1000)
	site := Site{Hosts: []string{"app.example"}, Root: root, ConfinedFiles: true, Name: "acct",
		Redirects: []Redirect{{From: "/go", To: "/index.html", Code: http.StatusFound}}}
	if problems := server.SetManagedSites([]Site{site}); len(problems) != 0 {
		t.Fatal(problems)
	}
	get := func(target string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://app.example"+target, nil))
		return response
	}
	if response := get("/go"); response.Code != http.StatusFound || response.Header().Get("Location") != "/index.html" {
		t.Fatalf("redirect = %d %q", response.Code, response.Header().Get("Location"))
	}
	if response := get("/missing"); response.Code != http.StatusNotFound {
		t.Fatalf("missing without front controller = %d", response.Code)
	}
	site.FrontController, site.PHPFpmSocket, site.PHPFpmPeerUID, site.PHPFpmRoot = true, filepath.Join(t.TempDir(), "none.sock"), &uid, root
	if err := os.WriteFile(filepath.Join(root, "index.php"), []byte("<?php"), 0o644); err != nil {
		t.Fatal(err)
	}
	server.SetManagedSites([]Site{site})
	if response := get("/missing"); response.Code != http.StatusBadGateway {
		t.Fatalf("front controller should reach PHP, got %d", response.Code)
	}
	if response := get("/.env"); response.Code != http.StatusNotFound {
		t.Fatalf("hidden path must stay hidden, got %d", response.Code)
	}
	site.Suspended = true
	server.SetManagedSites([]Site{site})
	if response := get("/index.html"); response.Code != http.StatusServiceUnavailable {
		t.Fatalf("suspended = %d", response.Code)
	}
}

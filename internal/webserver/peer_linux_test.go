//go:build linux

package webserver

import (
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPHPFpmPeerUIDRejectsWrongPeerBeforeSendingRequest(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "fpm.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	readResult := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			readResult <- err
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var data [1]byte
		n, err := conn.Read(data[:])
		if n != 0 {
			readResult <- io.ErrUnexpectedEOF
			return
		}
		readResult <- err
	}()

	expectedUID := uint32(os.Getuid()) + 1
	site := Site{Root: t.TempDir(), PHPFpmSocket: socketPath, PHPFpmPeerUID: &expectedUID}
	request := httptest.NewRequest(http.MethodGet, "http://example.test/index.php", nil)
	_, err = servePHP(httptest.NewRecorder(), request, site, "/index.php", "/index.php", 1024, log.New(io.Discard, "", 0))
	if err == nil || !strings.Contains(err.Error(), "unexpected peer UID") {
		t.Fatalf("error = %v, want peer UID rejection", err)
	}
	if err := <-readResult; err != io.EOF {
		t.Fatalf("peer received data or did not close: %v", err)
	}
}

func TestPHPFpmPeerUIDAcceptsExpectedPeer(t *testing.T) {
	socketPath := filepath.Join(t.TempDir(), "fpm.sock")
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			accepted <- nil
			return
		}
		accepted <- conn
	}()
	conn, err := net.Dial("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	peer := <-accepted
	if peer == nil {
		t.Fatal("listener could not accept connection")
	}
	defer peer.Close()
	if err := verifyPeerUID(conn, uint32(os.Getuid())); err != nil {
		t.Fatalf("expected peer rejected: %v", err)
	}
}

func TestPHPFpmPeerUIDRequiresNonRootSocketOwner(t *testing.T) {
	root := makeSiteRoot(t, "site")
	zero := uint32(0)
	nonRoot := uint32(1)
	for _, site := range []Site{
		{Hosts: []string{"*"}, Root: root, PHPFpmSocket: "/tmp/fpm.sock", PHPFpmPeerUID: &zero},
		{Hosts: []string{"*"}, Root: root, PHPFpmPeerUID: &nonRoot},
	} {
		if _, err := NewHandler(Config{Listen: ":8080", Sites: []Site{site}}, nil); err == nil {
			t.Fatal("expected invalid peer UID configuration to be rejected")
		}
	}
}

func TestContainerPHPFpmIntegration(t *testing.T) {
	socket := os.Getenv("NUSA_FPM_TEST_SOCKET")
	if socket == "" {
		t.Skip("set NUSA_FPM_TEST_SOCKET, NUSA_FPM_TEST_ROOT, and NUSA_FPM_TEST_UID for the isolated PHP-FPM probe")
	}
	root := os.Getenv("NUSA_FPM_TEST_ROOT")
	if !filepath.IsAbs(root) {
		t.Fatal("NUSA_FPM_TEST_ROOT must be an absolute site root")
	}
	uid, err := strconv.ParseUint(os.Getenv("NUSA_FPM_TEST_UID"), 10, 32)
	if err != nil || uid == 0 {
		t.Fatal("NUSA_FPM_TEST_UID must contain the container's non-root host UID")
	}
	expectedUID := uint32(uid)
	site := Site{Hosts: []string{"example.test"}, Root: root, ConfinedFiles: true,
		PHPFpmSocket: socket, PHPFpmPeerUID: &expectedUID, PHPFpmRoot: "/var/www/html"}
	handler, err := NewHandler(Config{Listen: ":8080", Sites: []Site{site}}, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "http://example.test/index.php", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.TrimSpace(response.Body.String()) != "NUSAPANEL_PHP_OK" {
		t.Fatalf("PHP response = %d %q", response.Code, response.Body.String())
	}
}

//go:build linux

package sitefiles

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nusapanel/internal/webserver"
)

func TestPutReplacesFileAndPreservesItOnFailure(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "index.html")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Put(root, "index.html", strings.NewReader("new"), 3); err != nil {
		t.Fatal(err)
	}
	if err := Put(root, "index.html", strings.NewReader("too long"), 3); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("oversized upload error = %v", err)
	}
	if err := Put(root, "index.html", failingReader{}, 3); err == nil {
		t.Fatal("expected reader failure")
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != "new" {
		t.Fatalf("content = %q, error = %v", content, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files remain: %v, error = %v", entries, err)
	}
}

func TestPutRejectsUnsafePathsAndSymlinks(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(root, "target")); err != nil {
		t.Fatal(err)
	}
	rootAlias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, rootAlias); err != nil {
		t.Fatal(err)
	}
	if err := Put(rootAlias, "index.html", strings.NewReader("replacement"), 100); err == nil {
		t.Fatal("symlinked root was accepted")
	}
	if err := Put(filepath.Join(rootAlias, "link"), "secret", strings.NewReader("replacement"), 100); err == nil {
		t.Fatal("symlinked root ancestor was accepted")
	}
	for _, name := range []string{"../secret", "/secret", "a/../secret", ".env", "a//b", `a\b`, "link/secret", "target"} {
		t.Run(name, func(t *testing.T) {
			if err := Put(root, name, strings.NewReader("replacement"), 100); err == nil {
				t.Fatal("unsafe path was accepted")
			}
		})
	}
	content, err := os.ReadFile(secret)
	if err != nil || string(content) != "secret" {
		t.Fatalf("outside file changed: %q, error = %v", content, err)
	}
}

func TestPutAllowsNestedFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "css"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Put(root, "css/site.css", strings.NewReader("body {}"), 100); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(root, "css", "site.css"))
	if err != nil || string(content) != "body {}" {
		t.Fatalf("content = %q, error = %v", content, err)
	}
}

func TestUploadedFileIsServedByConfinedWebserver(t *testing.T) {
	root := t.TempDir()
	handler, err := webserver.NewHandler(webserver.Config{
		Listen: ":8080",
		Sites:  []webserver.Site{{Hosts: []string{"site.example"}, Root: root, ConfinedFiles: true}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := Put(root, "index.html", strings.NewReader("published"), 100); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "http://site.example/", nil))
	if response.Code != http.StatusOK || response.Body.String() != "published" {
		t.Fatalf("website response = %d %q", response.Code, response.Body.String())
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

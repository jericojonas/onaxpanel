//go:build linux

package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"golang.org/x/sys/unix"
)

func testHome(t *testing.T) (string, int) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"public/css", "private"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0750); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(dir, "public/index.html"), []byte("halo"), 0640)
	os.WriteFile(filepath.Join(dir, "public/css/app.css"), []byte("body{}"), 0640)
	os.Symlink("/etc/passwd", filepath.Join(dir, "public/css/link"))
	home, err := unix.Open(dir, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unix.Close(home) })
	return dir, home
}

func TestCopyPath(t *testing.T) {
	dir, home := testHome(t)
	if _, err := copyPath(home, "public/index.html", "private/index.bak"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "private/index.bak")); string(data) != "halo" {
		t.Fatalf("copied file = %q", data)
	}
	if _, err := copyPath(home, "public/css", "private/css"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "private/css/app.css")); string(data) != "body{}" {
		t.Fatalf("copied dir file = %q", data)
	}
	if _, err := os.Lstat(filepath.Join(dir, "private/css/link")); !os.IsNotExist(err) {
		t.Fatalf("symlink was copied: %v", err)
	}
	if _, err := copyPath(home, "public/css", "public/css/sub"); err == nil {
		t.Fatal("copy into itself was accepted")
	}
	if _, err := copyPath(home, "public/index.html", "private/index.bak"); err == nil {
		t.Fatal("existing destination was overwritten")
	}
	if _, err := copyPath(home, "public/index.html", "../escape"); err == nil {
		t.Fatal("escape path was accepted")
	}
}

func TestCompressPaths(t *testing.T) {
	dir, home := testHome(t)
	if _, err := compressPaths(home, []string{"public/index.html", "public/css"}, "private/site.zip"); err != nil {
		t.Fatal(err)
	}
	archive, err := zip.OpenReader(filepath.Join(dir, "private/site.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	var names []string
	for _, file := range archive.File {
		if !file.FileInfo().IsDir() {
			names = append(names, file.Name)
		}
	}
	sort.Strings(names)
	if len(names) != 2 || names[0] != "css/app.css" || names[1] != "index.html" {
		t.Fatalf("zip entries = %v", names)
	}
	if _, err := compressPaths(home, []string{"public/index.html"}, "private/site.zip"); err == nil {
		t.Fatal("existing archive was overwritten")
	}
	if _, err := compressPaths(home, []string{"public/index.html"}, "private/site.tar"); err == nil {
		t.Fatal("non-zip destination was accepted")
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "private"))
	for _, entry := range entries {
		if entry.Name() != "site.zip" {
			t.Fatalf("leftover file %s", entry.Name())
		}
	}
}

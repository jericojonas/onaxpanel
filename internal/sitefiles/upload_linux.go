//go:build linux

// Package sitefiles provides filesystem operations for panel-managed website files.
package sitefiles

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

var ErrFileTooLarge = errors.New("file exceeds upload limit")

// Put atomically replaces a regular file beneath root. The caller must ensure
// that root and its parent directories cannot be renamed by untrusted users.
// Only the panel may write to directories used by this operation. An error
// syncing the directory can be returned after the replacement has occurred.
func Put(root, name string, input io.Reader, maxBytes int64) error {
	if !filepath.IsAbs(root) || input == nil || maxBytes < 0 || maxBytes == math.MaxInt64 {
		return errors.New("invalid upload configuration")
	}
	if !validPath(name) {
		return errors.New("invalid upload path")
	}
	rootFD, err := unix.Openat2(unix.AT_FDCWD, root, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_MAGICLINKS,
	})
	if err != nil {
		return fmt.Errorf("open site root: %w", err)
	}
	defer unix.Close(rootFD)
	parentFD, err := unix.Openat2(rootFD, path.Dir(name), &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		return fmt.Errorf("open upload directory: %w", err)
	}
	defer unix.Close(parentFD)

	base := path.Base(name)
	var existing unix.Stat_t
	if err := unix.Fstatat(parentFD, base, &existing, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		if existing.Mode&unix.S_IFMT != unix.S_IFREG {
			return errors.New("upload target is not a regular file")
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return fmt.Errorf("inspect upload target: %w", err)
	}

	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return fmt.Errorf("generate temporary name: %w", err)
	}
	tempName := ".nusapanel-upload-" + hex.EncodeToString(random[:])
	fd, err := unix.Openat(parentFD, tempName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("create temporary upload: %w", err)
	}
	defer unix.Unlinkat(parentFD, tempName, 0)
	file := os.NewFile(uintptr(fd), tempName)
	defer file.Close()

	written, err := io.Copy(file, io.LimitReader(input, maxBytes+1))
	if err != nil {
		return fmt.Errorf("write upload: %w", err)
	}
	if written > maxBytes {
		return ErrFileTooLarge
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync upload: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close upload: %w", err)
	}
	if err := unix.Renameat(parentFD, tempName, parentFD, base); err != nil {
		return fmt.Errorf("replace upload target: %w", err)
	}
	if err := unix.Fsync(parentFD); err != nil {
		return fmt.Errorf("sync upload directory after replacing target: %w", err)
	}
	return nil
}

func validPath(name string) bool {
	if name == "" || len(name) > 1024 || !utf8.ValidString(name) ||
		strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || path.Clean(name) != name {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || len(part) > 255 || strings.HasPrefix(part, ".") {
			return false
		}
		for _, character := range part {
			if unicode.IsControl(character) {
				return false
			}
		}
	}
	return true
}

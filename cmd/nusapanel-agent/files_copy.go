//go:build linux

package main

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const maxCompressSources = 1000

// transferBudget caps copy and compress work with the same limits as zip extraction.
type transferBudget struct {
	files int
	bytes uint64
}

func (b *transferBudget) add(size int64) error {
	b.files++
	if b.files > maxZipEntries {
		return userError("Terlalu banyak file (maks %d).", maxZipEntries)
	}
	if size > 0 {
		b.bytes += uint64(size)
	}
	if b.bytes > maxZipTotalBytes {
		return userError("Total ukuran melebihi 1 GB.")
	}
	return nil
}

func isWithin(child, parent string) bool {
	return child == parent || strings.HasPrefix(child, parent+"/")
}

// copyPath copies a file or folder to a new path inside the same site home.
// The destination must not exist. Symbolic links and special files are skipped.
func copyPath(home int, source, destination string) (int, error) {
	from, err := cleanSitePath(source, false)
	if err != nil {
		return 0, err
	}
	to, err := cleanSitePath(destination, false)
	if err != nil {
		return 0, err
	}
	if isWithin(to, from) {
		return 0, userError("Tujuan tidak boleh berada di dalam sumber.")
	}
	sourceDir, err := openDir(home, path.Dir(from))
	if err != nil {
		return 0, err
	}
	defer unix.Close(sourceDir)
	targetDir, err := openDir(home, path.Dir(to))
	if err != nil {
		return 0, err
	}
	defer unix.Close(targetDir)
	budget := &transferBudget{}
	created := false
	err = copyAt(sourceDir, path.Base(from), targetDir, path.Base(to), 0, budget, &created)
	if err != nil && created {
		removeAllAt(targetDir, path.Base(to), 0)
	}
	return budget.files, err
}

func copyAt(sourceDir int, sourceName string, targetDir int, targetName string, depth int, budget *transferBudget, created *bool) error {
	if depth > 64 {
		return userError("Struktur folder terlalu dalam.")
	}
	var stat unix.Stat_t
	if err := unix.Fstatat(sourceDir, sourceName, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	switch stat.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		if err := budget.add(stat.Size); err != nil {
			return err
		}
		input, err := unix.Openat(sourceDir, sourceName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		reader := os.NewFile(uintptr(input), sourceName)
		defer reader.Close()
		output, err := unix.Openat(targetDir, targetName, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, workerFileMode)
		if err != nil {
			return err
		}
		if created != nil {
			*created = true
		}
		writer := os.NewFile(uintptr(output), targetName)
		if _, err := io.Copy(writer, reader); err != nil {
			writer.Close()
			return err
		}
		return writer.Close()
	case unix.S_IFDIR:
	default:
		return nil
	}
	if err := budget.add(0); err != nil {
		return err
	}
	if err := unix.Mkdirat(targetDir, targetName, workerDirMode); err != nil {
		return err
	}
	if created != nil {
		*created = true
	}
	from, err := unix.Openat(sourceDir, sourceName, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	dir := os.NewFile(uintptr(from), sourceName)
	defer dir.Close()
	to, err := unix.Openat(targetDir, targetName, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(to)
	for {
		names, err := dir.Readdirnames(256)
		for _, name := range names {
			if copyErr := copyAt(from, name, to, name, depth+1, budget, nil); copyErr != nil {
				return copyErr
			}
		}
		if err == io.EOF || len(names) == 0 {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// compressPaths writes the given files and folders into a new zip archive.
// Entries are stored relative to their own parent folder.
func compressPaths(home int, sources []string, destination string) (int, error) {
	target, err := cleanSitePath(destination, false)
	if err != nil {
		return 0, err
	}
	if !strings.EqualFold(path.Ext(target), ".zip") {
		return 0, userError("Nama arsip harus berakhiran .zip.")
	}
	if len(sources) == 0 || len(sources) > maxCompressSources {
		return 0, userError("Pilih 1–%d file atau folder.", maxCompressSources)
	}
	cleaned := make([]string, 0, len(sources))
	for _, source := range sources {
		name, err := cleanSitePath(source, false)
		if err != nil {
			return 0, err
		}
		if name == target {
			return 0, userError("Arsip tidak boleh memuat dirinya sendiri.")
		}
		cleaned = append(cleaned, name)
	}
	targetDir, err := openDir(home, path.Dir(target))
	if err != nil {
		return 0, err
	}
	defer unix.Close(targetDir)
	base := path.Base(target)
	var existing unix.Stat_t
	if err := unix.Fstatat(targetDir, base, &existing, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		return 0, unix.EEXIST
	} else if !errors.Is(err, unix.ENOENT) {
		return 0, err
	}
	temp := tempName()
	fd, err := unix.Openat(targetDir, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, workerFileMode)
	if err != nil {
		return 0, err
	}
	file := os.NewFile(uintptr(fd), temp)
	defer unix.Unlinkat(targetDir, temp, 0)
	defer file.Close()
	archive := zip.NewWriter(file)
	budget := &transferBudget{}
	for _, source := range cleaned {
		parent, err := openDir(home, path.Dir(source))
		if err != nil {
			return 0, err
		}
		err = addToZip(archive, parent, path.Base(source), path.Base(source), 0, budget)
		unix.Close(parent)
		if err != nil {
			return 0, err
		}
	}
	if err := archive.Close(); err != nil {
		return 0, err
	}
	if err := file.Sync(); err != nil {
		return 0, err
	}
	if err := file.Close(); err != nil {
		return 0, err
	}
	if err := unix.Renameat2(targetDir, temp, targetDir, base, unix.RENAME_NOREPLACE); err != nil {
		return 0, err
	}
	return budget.files, nil
}

func addToZip(archive *zip.Writer, parent int, name, entryName string, depth int, budget *transferBudget) error {
	if depth > 64 {
		return userError("Struktur folder terlalu dalam.")
	}
	if strings.HasPrefix(name, ".nusapanel-tmp-") {
		return nil
	}
	var stat unix.Stat_t
	if err := unix.Fstatat(parent, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	modified := time.Unix(stat.Mtim.Sec, stat.Mtim.Nsec)
	switch stat.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		if err := budget.add(stat.Size); err != nil {
			return err
		}
		fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return err
		}
		input := os.NewFile(uintptr(fd), name)
		defer input.Close()
		header := &zip.FileHeader{Name: entryName, Method: zip.Deflate, Modified: modified}
		header.SetMode(0o644)
		writer, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		_, err = io.Copy(writer, input)
		return err
	case unix.S_IFDIR:
	default:
		return nil
	}
	if err := budget.add(0); err != nil {
		return err
	}
	header := &zip.FileHeader{Name: entryName + "/", Method: zip.Store, Modified: modified}
	header.SetMode(os.ModeDir | 0o755)
	if _, err := archive.CreateHeader(header); err != nil {
		return err
	}
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	dir := os.NewFile(uintptr(fd), name)
	defer dir.Close()
	for {
		names, err := dir.Readdirnames(256)
		for _, child := range names {
			if addErr := addToZip(archive, fd, child, entryName+"/"+child, depth+1, budget); addErr != nil {
				return addErr
			}
		}
		if err == io.EOF || len(names) == 0 {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

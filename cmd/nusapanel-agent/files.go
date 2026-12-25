//go:build linux

package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"nusapanel/internal/agentapi"
	"nusapanel/internal/managed"
)

const (
	maxListEntries    = 5000
	maxDownloadBytes  = 512 << 20
	maxZipEntries     = 20000
	maxZipTotalBytes  = 1 << 30
	workerFileMode    = 0o640
	workerDirMode     = 0o750
	resolveConfined   = unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV | unix.RESOLVE_NO_MAGICLINKS
	workerTimeout     = 30 * time.Minute
	databaseOpTimeout = 30 * time.Minute
)

type workerRequest struct {
	agentapi.Request
	Account  string `json:"account"`
	Database string `json:"database,omitempty"`
}

// fileOperation runs a file operation in a child process that holds only the
// site's UID and GID, so ownership, permissions, and quotas are enforced by the kernel.
func (a *agent) fileOperation(request agentapi.Request, body io.Reader) (any, *sizedStream, error) {
	site, err := a.site(request.Site)
	if err != nil {
		return nil, nil, err
	}
	return a.runWorker(site, workerRequest{Request: request, Account: site.Name, Database: site.Database}, body)
}

func (a *agent) runWorker(site managed.Site, request workerRequest, body io.Reader) (any, *sizedStream, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), workerTimeout)
	command := exec.CommandContext(ctx, executable, "worker")
	command.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=/nonexistent"}
	command.Dir = "/"
	command.SysProcAttr = &syscall.SysProcAttr{
		Credential: &syscall.Credential{Uid: site.UID, Gid: site.UID, Groups: []uint32{}},
		Setsid:     true,
		Pdeathsig:  syscall.SIGKILL,
	}
	if gid, err := lookupGID(site.Name); err == nil {
		command.SysProcAttr.Credential.Gid = gid
	}
	header, err := json.Marshal(request)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	var stdin io.Reader = bytes.NewReader(append(header, '\n'))
	if request.BodySize > 0 {
		stdin = io.MultiReader(stdin, io.LimitReader(body, request.BodySize))
	}
	command.Stdin = stdin
	var stderr bytes.Buffer
	command.Stderr = &stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if err := command.Start(); err != nil {
		cancel()
		return nil, nil, err
	}
	reader := bufio.NewReaderSize(stdout, 64<<10)
	response, err := agentapi.ReadResponse(reader)
	if err != nil {
		command.Wait()
		cancel()
		return nil, nil, fmt.Errorf("worker failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if !response.OK {
		command.Wait()
		cancel()
		return nil, nil, userError("%s", response.Error)
	}
	var data any
	if len(response.Data) > 0 {
		data = response.Data
	}
	if response.BodySize > 0 {
		return data, &sizedStream{ReadCloser: workerStream{Reader: reader, command: command, cancel: cancel}, size: response.BodySize}, nil
	}
	io.Copy(io.Discard, reader)
	err = command.Wait()
	cancel()
	if err != nil {
		return nil, nil, fmt.Errorf("worker exit: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return data, nil, nil
}

type workerStream struct {
	io.Reader
	command *exec.Cmd
	cancel  context.CancelFunc
}

func (w workerStream) Close() error {
	io.Copy(io.Discard, w.Reader)
	err := w.command.Wait()
	w.cancel()
	return err
}

func runWorker(args []string) int {
	if os.Geteuid() == 0 || os.Getuid() == 0 {
		fmt.Fprintln(os.Stderr, "worker refuses to run as root")
		return 2
	}
	reader := bufio.NewReaderSize(os.Stdin, 64<<10)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return 2
	}
	var request workerRequest
	if err := json.Unmarshal(line, &request); err != nil || !managed.ValidAccount(request.Account) {
		return 2
	}
	writer := bufio.NewWriterSize(os.Stdout, 64<<10)
	defer writer.Flush()
	data, stream, err := workerDispatch(request, io.LimitReader(reader, request.BodySize))
	if err != nil {
		var public *agentapi.Error
		message := "Operasi file gagal."
		if errors.As(err, &public) {
			message = public.Message
		} else if errors.Is(err, unix.EDQUOT) || errors.Is(err, unix.ENOSPC) {
			message = "Kuota penyimpanan website penuh."
		} else if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ENOENT) {
			message = "File atau folder tidak ditemukan."
		} else if errors.Is(err, os.ErrExist) || errors.Is(err, unix.EEXIST) {
			message = "Nama sudah dipakai."
		} else if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EXDEV) {
			message = "Tautan simbolik tidak diizinkan."
		} else if errors.Is(err, unix.EACCES) || errors.Is(err, unix.EPERM) {
			message = "Akses ditolak."
		} else if errors.Is(err, unix.ENOTEMPTY) {
			message = "Folder tidak kosong."
		}
		fmt.Fprintf(os.Stderr, "worker %s: %v\n", request.Op, err)
		agentapi.WriteJSONLine(writer, agentapi.Response{OK: false, Error: message})
		return 0
	}
	response := agentapi.Response{OK: true}
	if data != nil {
		encoded, _ := json.Marshal(data)
		response.Data = encoded
	}
	if stream != nil {
		defer stream.Close()
		info, err := stream.Stat()
		if err != nil {
			agentapi.WriteJSONLine(writer, agentapi.Response{OK: false, Error: "File tidak dapat dibaca."})
			return 0
		}
		response.BodySize = info.Size()
	}
	if err := agentapi.WriteJSONLine(writer, response); err != nil {
		return 1
	}
	if stream != nil {
		if _, err := io.Copy(writer, io.LimitReader(stream, response.BodySize)); err != nil {
			return 1
		}
	}
	return 0
}

// cleanSitePath validates a path relative to the site home. The first
// component must be public or private.
func cleanSitePath(name string, allowArea bool) (string, error) {
	name = strings.Trim(name, "/")
	if name == "" {
		return "", userError("Pilih folder public atau private.")
	}
	if len(name) > 1024 || !utf8.ValidString(name) || strings.Contains(name, "\\") || path.Clean(name) != name {
		return "", userError("Path tidak valid.")
	}
	parts := strings.Split(name, "/")
	if parts[0] != "public" && parts[0] != "private" {
		return "", userError("Hanya folder public dan private yang dapat dikelola.")
	}
	if len(parts) == 1 && !allowArea {
		return "", userError("Folder utama tidak dapat diubah.")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || len(part) > 255 {
			return "", userError("Path tidak valid.")
		}
		for _, character := range part {
			if unicode.IsControl(character) {
				return "", userError("Path tidak valid.")
			}
		}
	}
	return name, nil
}

func openHome(account string) (int, error) {
	return unix.Open(managed.HomeDir(account), unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
}

func openBeneath(root int, name string, flags uint64, mode uint64) (int, error) {
	return unix.Openat2(root, name, &unix.OpenHow{Flags: flags | unix.O_CLOEXEC, Mode: mode, Resolve: resolveConfined})
}

func openDir(root int, name string) (int, error) {
	return openBeneath(root, name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
}

func workerDispatch(request workerRequest, body io.Reader) (any, *os.File, error) {
	home, err := openHome(request.Account)
	if err != nil {
		return nil, nil, err
	}
	defer unix.Close(home)
	switch request.Op {
	case "files.list":
		if strings.Trim(request.Path, "/") == "" {
			return []agentapi.FileEntry{{Name: "public", Type: "dir"}, {Name: "private", Type: "dir"}}, nil, nil
		}
		name, err := cleanSitePath(request.Path, true)
		if err != nil {
			return nil, nil, err
		}
		entries, err := listDir(home, name)
		return entries, nil, err
	case "files.mkdir":
		parent, base, err := openParent(home, request.Path)
		if err != nil {
			return nil, nil, err
		}
		defer unix.Close(parent)
		return nil, nil, unix.Mkdirat(parent, base, workerDirMode)
	case "files.put":
		parent, base, err := openParent(home, request.Path)
		if err != nil {
			return nil, nil, err
		}
		defer unix.Close(parent)
		return nil, nil, putFile(parent, base, body, request.BodySize)
	case "files.delete":
		parent, base, err := openParent(home, request.Path)
		if err != nil {
			return nil, nil, err
		}
		defer unix.Close(parent)
		return nil, nil, removeAllAt(parent, base, 0)
	case "files.rename":
		parent, base, err := openParent(home, request.Path)
		if err != nil {
			return nil, nil, err
		}
		defer unix.Close(parent)
		target, targetBase, err := openParent(home, request.NewPath)
		if err != nil {
			return nil, nil, err
		}
		defer unix.Close(target)
		return nil, nil, unix.Renameat2(parent, base, target, targetBase, unix.RENAME_NOREPLACE)
	case "files.get":
		name, err := cleanSitePath(request.Path, false)
		if err != nil {
			return nil, nil, err
		}
		fd, err := openBeneath(home, name, unix.O_RDONLY|unix.O_NOFOLLOW, 0)
		if err != nil {
			return nil, nil, err
		}
		file := os.NewFile(uintptr(fd), path.Base(name))
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxDownloadBytes {
			file.Close()
			return nil, nil, userError("Hanya file biasa hingga 512 MB yang dapat diunduh.")
		}
		return nil, file, nil
	case "files.tail":
		name, err := cleanSitePath(request.Path, false)
		if err != nil {
			return nil, nil, err
		}
		fd, err := openBeneath(home, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err != nil {
			return nil, nil, err
		}
		file := os.NewFile(uintptr(fd), path.Base(name))
		defer file.Close()
		text, err := tailFile(file, 200)
		return map[string]string{"text": text}, nil, err
	case "files.extract":
		count, err := extractZip(home, request.Path)
		return map[string]int{"files": count}, nil, err
	case "files.touch":
		parent, base, err := openParent(home, request.Path)
		if err != nil {
			return nil, nil, err
		}
		defer unix.Close(parent)
		fd, err := unix.Openat(parent, base, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, workerFileMode)
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, unix.Close(fd)
	case "files.copy":
		count, err := copyPath(home, request.Path, request.NewPath)
		return map[string]int{"files": count}, nil, err
	case "files.compress":
		var sources []string
		if err := json.Unmarshal(request.Payload, &sources); err != nil {
			return nil, nil, userError("Daftar file tidak valid.")
		}
		count, err := compressPaths(home, sources, request.Path)
		return map[string]int{"files": count}, nil, err
	case "files.repair":
		fixed, err := repairPublicPermissions(home)
		return map[string]int{"fixed": fixed}, nil, err
	case "db.import":
		return nil, nil, importDatabase(home, request)
	case "db.export":
		name, err := exportDatabase(home, request)
		return map[string]string{"path": name}, nil, err
	default:
		return nil, nil, userError("Operasi tidak dikenal.")
	}
}

func openParent(home int, name string) (int, string, error) {
	cleaned, err := cleanSitePath(name, false)
	if err != nil {
		return -1, "", err
	}
	parent, err := openDir(home, path.Dir(cleaned))
	if err != nil {
		return -1, "", err
	}
	return parent, path.Base(cleaned), nil
}

func listDir(home int, name string) ([]agentapi.FileEntry, error) {
	fd, err := openDir(home, name)
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(fd), name)
	defer dir.Close()
	names, err := dir.Readdirnames(maxListEntries + 1)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if len(names) > maxListEntries {
		return nil, userError("Folder berisi lebih dari %d item; gunakan SFTP.", maxListEntries)
	}
	entries := make([]agentapi.FileEntry, 0, len(names))
	for _, entryName := range names {
		var stat unix.Stat_t
		if err := unix.Fstatat(fd, entryName, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			continue
		}
		kind := "file"
		switch stat.Mode & unix.S_IFMT {
		case unix.S_IFDIR:
			kind = "dir"
		case unix.S_IFLNK:
			kind = "symlink"
		case unix.S_IFREG:
		default:
			kind = "other"
		}
		entries = append(entries, agentapi.FileEntry{
			Name:     entryName,
			Type:     kind,
			Size:     stat.Size,
			Mode:     fmt.Sprintf("%04o", stat.Mode&0o7777),
			Modified: time.Unix(stat.Mtim.Sec, stat.Mtim.Nsec).UTC(),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if (entries[i].Type == "dir") != (entries[j].Type == "dir") {
			return entries[i].Type == "dir"
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

func tempName() string {
	var random [12]byte
	rand.Read(random[:])
	return ".nusapanel-tmp-" + hex.EncodeToString(random[:])
}

func putFile(parent int, base string, input io.Reader, size int64) error {
	var existing unix.Stat_t
	if err := unix.Fstatat(parent, base, &existing, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		if existing.Mode&unix.S_IFMT != unix.S_IFREG {
			return userError("Target bukan file biasa.")
		}
	} else if !errors.Is(err, unix.ENOENT) {
		return err
	}
	temp := tempName()
	fd, err := unix.Openat(parent, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, workerFileMode)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), temp)
	defer unix.Unlinkat(parent, temp, 0)
	defer file.Close()
	written, err := io.Copy(file, input)
	if err != nil {
		return err
	}
	if written != size {
		return userError("Unggahan tidak lengkap.")
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return unix.Renameat(parent, temp, parent, base)
}

func removeAllAt(parent int, base string, depth int) error {
	if depth > 64 {
		return userError("Struktur folder terlalu dalam.")
	}
	var stat unix.Stat_t
	if err := unix.Fstatat(parent, base, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR {
		return unix.Unlinkat(parent, base, 0)
	}
	fd, err := unix.Openat(parent, base, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	dir := os.NewFile(uintptr(fd), base)
	for {
		names, err := dir.Readdirnames(256)
		for _, name := range names {
			if removeErr := removeAllAt(fd, name, depth+1); removeErr != nil && !errors.Is(removeErr, unix.ENOENT) {
				dir.Close()
				return removeErr
			}
		}
		if err == io.EOF || len(names) == 0 {
			break
		}
		if err != nil {
			dir.Close()
			return err
		}
		if _, err := dir.Seek(0, io.SeekStart); err != nil {
			dir.Close()
			return err
		}
	}
	dir.Close()
	return unix.Unlinkat(parent, base, unix.AT_REMOVEDIR)
}

const maxRepairEntries = 500000

// repairPublicPermissions restores group read access below public/, which the
// web server's ACL depends on. Clients such as "sftp put -p" can upload files
// with mode 0600, which would otherwise zero the ACL mask. The worker runs as
// the site user, so it can only ever change files owned by that site.
func repairPublicPermissions(home int) (int, error) {
	fixed, seen := 0, 0
	var walk func(parent int, name string, depth int) error
	walk = func(parent int, name string, depth int) error {
		if depth > 64 || seen >= maxRepairEntries {
			return nil
		}
		seen++
		var stat unix.Stat_t
		if err := unix.Fstatat(parent, name, &stat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil
		}
		switch stat.Mode & unix.S_IFMT {
		case unix.S_IFREG:
			if stat.Mode&0o040 == 0 && unix.Fchmodat(parent, name, (stat.Mode&0o7777)|0o040, 0) == nil {
				fixed++
			}
			return nil
		case unix.S_IFDIR:
		default:
			return nil
		}
		if stat.Mode&0o050 != 0o050 && unix.Fchmodat(parent, name, (stat.Mode&0o7777)|0o050, 0) == nil {
			fixed++
		}
		fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil
		}
		dir := os.NewFile(uintptr(fd), name)
		defer dir.Close()
		for {
			names, err := dir.Readdirnames(256)
			for _, child := range names {
				walk(fd, child, depth+1)
			}
			if err != nil || len(names) == 0 {
				return nil
			}
		}
	}
	err := walk(home, "public", 0)
	return fixed, err
}

func mkdirAllAt(root int, parts []string) (int, error) {
	current, err := unix.Dup(root)
	if err != nil {
		return -1, err
	}
	for _, part := range parts {
		if err := unix.Mkdirat(current, part, workerDirMode); err != nil && !errors.Is(err, unix.EEXIST) {
			unix.Close(current)
			return -1, err
		}
		next, err := unix.Openat(current, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(current)
		if err != nil {
			return -1, err
		}
		current = next
	}
	return current, nil
}

func extractZip(home int, name string) (int, error) {
	cleaned, err := cleanSitePath(name, false)
	if err != nil {
		return 0, err
	}
	if !strings.EqualFold(path.Ext(cleaned), ".zip") {
		return 0, userError("Hanya file .zip yang dapat diekstrak.")
	}
	fd, err := openBeneath(home, cleaned, unix.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return 0, err
	}
	file := os.NewFile(uintptr(fd), cleaned)
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return 0, userError("File zip tidak valid.")
	}
	archive, err := zip.NewReader(file, info.Size())
	if err != nil {
		return 0, userError("File zip tidak valid.")
	}
	if len(archive.File) > maxZipEntries {
		return 0, userError("Zip berisi terlalu banyak file.")
	}
	destination, err := openDir(home, path.Dir(cleaned))
	if err != nil {
		return 0, err
	}
	defer unix.Close(destination)
	var total uint64
	count := 0
	for _, entry := range archive.File {
		entryName := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(entry.Name, "\\", "/")), "/")
		if entryName == "" || entryName == "." {
			continue
		}
		if strings.HasPrefix(entryName, "__MACOSX/") {
			continue
		}
		parts := strings.Split(entryName, "/")
		valid := true
		for _, part := range parts {
			if part == ".." || part == "" || len(part) > 255 || !utf8.ValidString(part) {
				valid = false
			}
		}
		if !valid {
			return count, userError("Nama file di dalam zip tidak valid: %s", entry.Name)
		}
		mode := entry.Mode()
		if mode.IsDir() {
			dir, err := mkdirAllAt(destination, parts)
			if err != nil {
				return count, err
			}
			unix.Close(dir)
			continue
		}
		if !mode.IsRegular() {
			continue
		}
		total += entry.UncompressedSize64
		if total > maxZipTotalBytes {
			return count, userError("Isi zip melebihi 1 GB.")
		}
		dir, err := mkdirAllAt(destination, parts[:len(parts)-1])
		if err != nil {
			return count, err
		}
		source, err := entry.Open()
		if err != nil {
			unix.Close(dir)
			return count, userError("Zip rusak: %s", entry.Name)
		}
		limited := io.LimitReader(source, int64(entry.UncompressedSize64)+1)
		err = putFile(dir, parts[len(parts)-1], limited, int64(entry.UncompressedSize64))
		source.Close()
		unix.Close(dir)
		if err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func importDatabase(home int, request workerRequest) error {
	if !managed.ValidDatabase(request.Database) {
		return userError("Website belum memiliki database.")
	}
	cleaned, err := cleanSitePath(request.Path, false)
	if err != nil {
		return err
	}
	if !strings.HasSuffix(strings.ToLower(cleaned), ".sql") {
		return userError("Hanya file .sql yang dapat diimpor.")
	}
	fd, err := openBeneath(home, cleaned, unix.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), cleaned)
	defer file.Close()
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return userError("File SQL tidak valid.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), databaseOpTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "/usr/bin/mariadb", "--no-defaults", "--protocol=socket",
		"--socket=/run/mysqld/mysqld.sock", "--user="+request.Account, "--binary-mode", request.Database)
	command.Stdin = file
	var output bytes.Buffer
	command.Stdout = io.Discard
	command.Stderr = &output
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(output.String())
		if len(message) > 300 {
			message = message[:300]
		}
		return userError("Impor database gagal: %s", message)
	}
	return nil
}

func exportDatabase(home int, request workerRequest) (string, error) {
	if !managed.ValidDatabase(request.Database) {
		return "", userError("Website belum memiliki database.")
	}
	parent, err := openDir(home, "private")
	if err != nil {
		return "", err
	}
	defer unix.Close(parent)
	base := fmt.Sprintf("database-%s.sql", time.Now().UTC().Format("20060102-150405"))
	temp := tempName()
	fd, err := unix.Openat(parent, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return "", err
	}
	file := os.NewFile(uintptr(fd), temp)
	defer unix.Unlinkat(parent, temp, 0)
	defer file.Close()
	ctx, cancel := context.WithTimeout(context.Background(), databaseOpTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "/usr/bin/mariadb-dump", "--no-defaults", "--protocol=socket",
		"--socket=/run/mysqld/mysqld.sock", "--user="+request.Account, "--single-transaction", "--quick",
		"--no-tablespaces", "--triggers", request.Database)
	command.Stdout = file
	var output bytes.Buffer
	command.Stderr = &output
	if err := command.Run(); err != nil {
		message := strings.TrimSpace(output.String())
		if len(message) > 300 {
			message = message[:300]
		}
		return "", userError("Ekspor database gagal: %s", message)
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := unix.Renameat2(parent, temp, parent, base, unix.RENAME_NOREPLACE); err != nil {
		return "", err
	}
	return "private/" + base, nil
}

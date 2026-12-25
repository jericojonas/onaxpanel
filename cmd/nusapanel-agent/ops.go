//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"nusapanel/internal/agentapi"
	"nusapanel/internal/managed"
)

const (
	databaseGrants = "SELECT, INSERT, UPDATE, DELETE, CREATE, ALTER, DROP, INDEX, CREATE TEMPORARY TABLES, LOCK TABLES, CREATE VIEW, SHOW VIEW, CREATE ROUTINE, ALTER ROUTINE, EXECUTE, TRIGGER"
	backupDBDir    = "/var/lib/nusapanel-backup/db"
	preRestoreDir  = "/var/backups/nusapanel/pre-restore"
)

func lookupGID(name string) (uint32, error) {
	group, err := user.LookupGroup(name)
	if err != nil {
		return 0, err
	}
	gid, err := strconv.ParseUint(group.Gid, 10, 32)
	return uint32(gid), err
}

func rootSQL(statement string) error {
	_, err := run(2*time.Minute, "/usr/bin/mariadb", "--no-defaults", "--protocol=socket", "--user=root", "--batch", "--execute", statement)
	return err
}

func dropDatabase(site managed.Site) error {
	if !managed.ValidDatabase(site.Database) || !managed.ValidAccount(site.Name) {
		return errors.New("invalid database identifiers")
	}
	return rootSQL(fmt.Sprintf("DROP DATABASE IF EXISTS `%s`; DROP USER IF EXISTS '%s'@'localhost';", site.Database, site.Name))
}

type databaseInfo struct {
	Database string `json:"database"`
	User     string `json:"user"`
	Host     string `json:"host"`
	Socket   string `json:"socket"`
}

func (a *agent) createDatabase(request agentapi.Request) (databaseInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	site, err := a.site(request.Site)
	if err != nil {
		return databaseInfo{}, err
	}
	if site.Database != "" {
		return databaseInfo{}, userError("Website ini sudah memiliki database.")
	}
	if _, err := run(2*time.Minute, dbCreateHelper, site.Name); err != nil {
		return databaseInfo{}, err
	}
	raw, err := os.ReadFile(filepath.Join(dbRegistryDir, site.Name))
	if err != nil {
		return databaseInfo{}, err
	}
	name := strings.TrimSpace(string(raw))
	if !managed.ValidDatabase(name) {
		return databaseInfo{}, errors.New("database helper returned an invalid name")
	}
	registry, err := a.loadRegistry()
	if err != nil {
		return databaseInfo{}, err
	}
	for index := range registry.Sites {
		if registry.Sites[index].Name == site.Name {
			registry.Sites[index].Database = name
		}
	}
	if err := a.saveRegistry(registry); err != nil {
		return databaseInfo{}, err
	}
	return databaseInfo{Database: name, User: site.Name, Host: "localhost", Socket: "/run/mysqld/mysqld.sock"}, nil
}

func (a *agent) databaseTransfer(request agentapi.Request) (any, error) {
	site, err := a.site(request.Site)
	if err != nil {
		return nil, err
	}
	if site.Database == "" {
		return nil, userError("Website belum memiliki database.")
	}
	request.BodySize = 0
	data, _, err := a.runWorker(site, workerRequest{Request: request, Account: site.Name, Database: site.Database}, nil)
	return data, err
}

func randomHex(size int) string {
	buffer := make([]byte, size)
	rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

func (a *agent) checkHTTPReachability(hosts []string) error {
	challengeDir := filepath.Join(a.acmeWebroot, ".well-known", "acme-challenge")
	if err := os.MkdirAll(challengeDir, 0755); err != nil {
		return err
	}
	token := "nusapanel-check-" + randomHex(12)
	value := randomHex(16)
	file := filepath.Join(challengeDir, token)
	if err := os.WriteFile(file, []byte(value), 0644); err != nil {
		return err
	}
	defer os.Remove(file)
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, host := range hosts {
		response, err := client.Get("http://" + host + "/.well-known/acme-challenge/" + token)
		if err != nil {
			return userError("Domain %s belum mengarah ke VPS ini atau port 80 tidak dapat dijangkau.", host)
		}
		body, _ := io.ReadAll(io.LimitReader(response.Body, 256))
		response.Body.Close()
		if response.StatusCode != http.StatusOK || string(body) != value {
			return userError("Domain %s belum mengarah ke VPS ini (verifikasi HTTP gagal).", host)
		}
	}
	return nil
}

type certificateInfo struct {
	DryRun  bool      `json:"dry_run"`
	Expires time.Time `json:"expires,omitempty"`
	Domains []string  `json:"domains"`
}

func (a *agent) issueCertificate(request agentapi.Request) (certificateInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	site, err := a.site(request.Site)
	if err != nil {
		return certificateInfo{}, err
	}
	hosts := site.Hosts()
	if err := a.checkHTTPReachability(hosts); err != nil {
		return certificateInfo{}, err
	}
	args := []string{"certonly", "--non-interactive", "--agree-tos", "--register-unsafely-without-email",
		"--webroot", "--webroot-path", a.acmeWebroot, "--cert-name", site.Name, "--key-type", "ecdsa",
		"--keep-until-expiring", "--expand"}
	for _, host := range hosts {
		args = append(args, "--domain", host)
	}
	if request.DryRun {
		args = append(args, "--dry-run")
	}
	if output, err := run(5*time.Minute, "/usr/bin/certbot", args...); err != nil {
		a.logger.Printf("certbot for %s failed: %s", site.Name, output)
		return certificateInfo{}, userError("Let's Encrypt menolak penerbitan sertifikat. Periksa DNS domain dan journal nusapanel-agent.")
	}
	if request.DryRun {
		return certificateInfo{DryRun: true, Domains: hosts}, nil
	}
	live := filepath.Join("/etc/letsencrypt/live", site.Name)
	target := filepath.Join(managed.TLSRoot, site.Name)
	expires, err := installCertificate(live, target, a.peerGID)
	if err != nil {
		return certificateInfo{}, err
	}
	registry, err := a.loadRegistry()
	if err != nil {
		return certificateInfo{}, err
	}
	for index := range registry.Sites {
		if registry.Sites[index].Name == site.Name {
			registry.Sites[index].CertFile = filepath.Join(target, "fullchain.pem")
			registry.Sites[index].KeyFile = filepath.Join(target, "privkey.pem")
			registry.Sites[index].CertExpires = expires
			registry.Sites[index].HTTPSRedirect = request.HTTPSRedirect
		}
	}
	if err := a.saveRegistry(registry); err != nil {
		return certificateInfo{}, err
	}
	return certificateInfo{Expires: expires, Domains: hosts}, nil
}

func installCertificate(live, target string, gid int) (time.Time, error) {
	if err := os.MkdirAll(managed.TLSRoot, 0750); err != nil {
		return time.Time{}, err
	}
	os.Chown(managed.TLSRoot, 0, gid)
	os.Chmod(managed.TLSRoot, 0750)
	if err := os.MkdirAll(target, 0750); err != nil {
		return time.Time{}, err
	}
	if err := os.Chown(target, 0, gid); err != nil {
		return time.Time{}, err
	}
	var expires time.Time
	for _, name := range []string{"fullchain.pem", "privkey.pem"} {
		data, err := os.ReadFile(filepath.Join(live, name))
		if err != nil {
			return time.Time{}, err
		}
		if name == "fullchain.pem" {
			block, _ := pem.Decode(data)
			if block == nil {
				return time.Time{}, errors.New("invalid certificate PEM")
			}
			certificate, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return time.Time{}, err
			}
			expires = certificate.NotAfter.UTC()
		}
		temp := filepath.Join(target, "."+name+".tmp")
		if err := os.WriteFile(temp, data, 0640); err != nil {
			return time.Time{}, err
		}
		if err := os.Chown(temp, 0, gid); err != nil {
			return time.Time{}, err
		}
		if err := os.Chmod(temp, 0640); err != nil {
			return time.Time{}, err
		}
		if err := os.Rename(temp, filepath.Join(target, name)); err != nil {
			return time.Time{}, err
		}
	}
	return expires, nil
}

var allowedKeyTypes = map[string]bool{
	"ssh-ed25519": true, "ecdsa-sha2-nistp256": true, "ecdsa-sha2-nistp384": true, "ecdsa-sha2-nistp521": true,
	"ssh-rsa": true, "sk-ssh-ed25519@openssh.com": true, "sk-ecdsa-sha2-nistp256@openssh.com": true,
}

var base64Pattern = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,3}$`)

func (a *agent) setSFTPKey(request agentapi.Request) (map[string]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	site, err := a.site(request.Site)
	if err != nil {
		return nil, err
	}
	keyFile := filepath.Join(sftpKeyDir, site.Name)
	fingerprint := ""
	key := strings.TrimSpace(request.PublicKey)
	if key == "" {
		if err := os.Remove(keyFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	} else {
		fields := strings.Fields(key)
		if strings.ContainsAny(key, "\r\n") || len(key) > 8192 || len(fields) < 2 || !allowedKeyTypes[fields[0]] || !base64Pattern.MatchString(fields[1]) {
			return nil, userError("Kunci publik SSH tidak valid. Tempel satu baris kunci (mis. ssh-ed25519 AAAA...).")
		}
		if err := os.MkdirAll(sftpKeyDir, 0755); err != nil {
			return nil, err
		}
		line := fmt.Sprintf("restrict %s %s nusapanel-%s\n", fields[0], fields[1], site.Name)
		temp := keyFile + ".tmp"
		if err := os.WriteFile(temp, []byte(line), 0644); err != nil {
			return nil, err
		}
		output, err := run(10*time.Second, "/usr/bin/ssh-keygen", "-l", "-f", temp)
		if err != nil {
			os.Remove(temp)
			return nil, userError("Kunci publik SSH tidak valid.")
		}
		parts := strings.Fields(output)
		if len(parts) < 2 {
			os.Remove(temp)
			return nil, userError("Kunci publik SSH tidak valid.")
		}
		if bits, _ := strconv.Atoi(parts[0]); fields[0] == "ssh-rsa" && bits < 3072 {
			os.Remove(temp)
			return nil, userError("Kunci RSA minimal 3072 bit. Disarankan ssh-ed25519.")
		}
		fingerprint = parts[1]
		if err := os.Rename(temp, keyFile); err != nil {
			return nil, err
		}
	}
	registry, err := a.loadRegistry()
	if err != nil {
		return nil, err
	}
	for index := range registry.Sites {
		if registry.Sites[index].Name == site.Name {
			registry.Sites[index].SFTPKey = fingerprint
		}
	}
	if err := a.saveRegistry(registry); err != nil {
		return nil, err
	}
	return map[string]string{"fingerprint": fingerprint, "username": site.Name}, nil
}

func resticEnv() ([]string, error) {
	env := []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root"}
	for _, key := range []string{"RESTIC_REPOSITORY", "RESTIC_PASSWORD_FILE", "RESTIC_CACHE_DIR", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_DEFAULT_REGION"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		} else if key == "RESTIC_REPOSITORY" || key == "RESTIC_PASSWORD_FILE" {
			return nil, userError("Repositori backup belum dikonfigurasi untuk agent.")
		}
	}
	return env, nil
}

func restic(timeout time.Duration, stdout io.Writer, args ...string) error {
	env, err := resticEnv()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, "/usr/bin/restic", args...)
	command.Env = env
	var stderr bytes.Buffer
	command.Stdout = stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		message := stderr.String()
		if len(message) > 2000 {
			message = message[len(message)-2000:]
		}
		return fmt.Errorf("restic %s: %w: %s", args[0], err, message)
	}
	return nil
}

func (a *agent) listSnapshots(agentapi.Request) ([]agentapi.Snapshot, error) {
	var output bytes.Buffer
	if err := restic(2*time.Minute, &output, "snapshots", "--json", "--no-lock"); err != nil {
		return nil, err
	}
	var raw []struct {
		ID   string    `json:"short_id"`
		Time time.Time `json:"time"`
	}
	if err := json.Unmarshal(output.Bytes(), &raw); err != nil {
		return nil, err
	}
	snapshots := make([]agentapi.Snapshot, 0, len(raw))
	for _, snapshot := range raw {
		snapshots = append(snapshots, agentapi.Snapshot{ID: snapshot.ID, Time: snapshot.Time})
	}
	sort.Slice(snapshots, func(i, j int) bool { return snapshots[i].Time.After(snapshots[j].Time) })
	if len(snapshots) > 40 {
		snapshots = snapshots[:40]
	}
	return snapshots, nil
}

var snapshotPattern = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

type restoreResult struct {
	Archive  string `json:"archive"`
	Files    bool   `json:"files"`
	Database bool   `json:"database"`
}

func (a *agent) restoreSite(request agentapi.Request) (restoreResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	site, err := a.site(request.Site)
	if err != nil {
		return restoreResult{}, err
	}
	if !snapshotPattern.MatchString(request.Snapshot) {
		return restoreResult{}, userError("ID snapshot tidak valid.")
	}
	if !request.RestoreFiles && !request.RestoreDatabase {
		return restoreResult{}, userError("Pilih file dan/atau database untuk dipulihkan.")
	}
	if request.RestoreDatabase && site.Database == "" {
		return restoreResult{}, userError("Website belum memiliki database.")
	}
	if err := checkManagedStorage(); err != nil {
		return restoreResult{}, err
	}
	staging, err := os.MkdirTemp(managed.SitesRoot, ".restore-")
	if err != nil {
		return restoreResult{}, err
	}
	defer os.RemoveAll(staging)
	if err := os.Chmod(staging, 0700); err != nil {
		return restoreResult{}, err
	}
	home := managed.HomeDir(site.Name)
	dumpPath := filepath.Join(backupDBDir, site.Database+".sql")
	args := []string{"restore", request.Snapshot, "--target", staging}
	if request.RestoreFiles {
		args = append(args, "--include", filepath.Join(home, "public"), "--include", filepath.Join(home, "private"))
	}
	if request.RestoreDatabase {
		args = append(args, "--include", dumpPath)
	}
	if err := restic(60*time.Minute, io.Discard, args...); err != nil {
		return restoreResult{}, err
	}
	restoredHome := filepath.Join(staging, home)
	restoredDump := filepath.Join(staging, dumpPath)
	if request.RestoreFiles {
		if _, err := os.Lstat(filepath.Join(restoredHome, "public")); err != nil {
			return restoreResult{}, userError("Snapshot ini tidak berisi file website tersebut.")
		}
	}
	if request.RestoreDatabase {
		if info, err := os.Lstat(restoredDump); err != nil || !info.Mode().IsRegular() {
			return restoreResult{}, userError("Snapshot ini belum memiliki dump database per website (dibuat sejak pembaruan backup).")
		}
	}

	return a.applyRestore(site, staging, restoredHome, restoredDump, request.RestoreFiles, request.RestoreDatabase)
}

// restoreFromArchive restores a per-site backup created by archiveSite. The
// caller must hold a.mu.
func (a *agent) restoreFromArchive(site managed.Site, archive string, files, database bool) (restoreResult, error) {
	if !files && !database {
		return restoreResult{}, userError("Pilih file dan/atau database untuk dipulihkan.")
	}
	if database && site.Database == "" {
		return restoreResult{}, userError("Website belum memiliki database.")
	}
	if err := checkManagedStorage(); err != nil {
		return restoreResult{}, err
	}
	staging, err := os.MkdirTemp(managed.SitesRoot, ".restore-")
	if err != nil {
		return restoreResult{}, err
	}
	defer os.RemoveAll(staging)
	if err := os.Chmod(staging, 0700); err != nil {
		return restoreResult{}, err
	}
	if _, err := run(60*time.Minute, "/usr/bin/tar", "--extract", "--gzip", "--file", archive, "--directory", staging,
		"--no-same-owner", "--no-overwrite-dir"); err != nil {
		a.logger.Printf("extract %s: %v", archive, err)
		return restoreResult{}, userError("Arsip backup tidak dapat dibaca.")
	}
	restoredHome := filepath.Join(staging, site.Name)
	restoredDump := filepath.Join(staging, "database.sql")
	if files {
		if info, err := os.Lstat(filepath.Join(restoredHome, "public")); err != nil || !info.IsDir() {
			return restoreResult{}, userError("Backup ini tidak berisi file website.")
		}
	}
	if database {
		if info, err := os.Lstat(restoredDump); err != nil || !info.Mode().IsRegular() {
			return restoreResult{}, userError("Backup ini tidak berisi database.")
		}
	}
	return a.applyRestore(site, staging, restoredHome, restoredDump, files, database)
}

// applyRestore archives the current state, then swaps in the staged files
// and/or imports the staged database dump.
func (a *agent) applyRestore(site managed.Site, staging, restoredHome, restoredDump string, restoreFiles, restoreDatabase bool) (restoreResult, error) {
	home := managed.HomeDir(site.Name)
	archive, err := archiveSite(site, preRestoreDir)
	if err != nil {
		return restoreResult{}, fmt.Errorf("archive current site: %w", err)
	}
	result := restoreResult{Archive: archive}

	if site.PHP {
		run(time.Minute, "/usr/bin/systemctl", "stop", fpmUnit(site.Name))
		if !site.Suspended {
			defer run(time.Minute, "/usr/bin/systemctl", "start", fpmUnit(site.Name))
		}
	}
	gid, err := lookupGID(site.Name)
	if err != nil {
		return result, err
	}
	if restoreFiles {
		for _, area := range []string{"public", "private"} {
			current := filepath.Join(home, area)
			old := filepath.Join(staging, "old-"+area)
			if err := os.Rename(current, old); err != nil && !errors.Is(err, os.ErrNotExist) {
				return result, userError("Pemulihan gagal saat memindahkan file lama. Arsip: %s", archive)
			}
			if err := os.RemoveAll(old); err != nil {
				return result, err
			}
			restored := filepath.Join(restoredHome, area)
			if _, err := os.Lstat(restored); errors.Is(err, os.ErrNotExist) {
				if err := os.Mkdir(restored, 0700); err != nil {
					return result, err
				}
			}
			if _, err := run(30*time.Minute, "/usr/bin/chown", "-R", "-h", "--no-dereference", fmt.Sprintf("%d:%d", site.UID, gid), restored); err != nil {
				return result, userError("Pemulihan gagal (kuota atau kepemilikan). Arsip: %s", archive)
			}
			mode := os.FileMode(0700)
			if area == "public" {
				mode = 0750
				if _, err := run(30*time.Minute, "/usr/bin/setfacl", "-R", "-P", "-m", "u:nusaweb:rX", "-m", "d:u:nusaweb:rX", restored); err != nil {
					return result, err
				}
			}
			if err := os.Chmod(restored, mode); err != nil {
				return result, err
			}
			if err := os.Rename(restored, current); err != nil {
				return result, userError("Pemulihan gagal saat memasang file. Arsip: %s", archive)
			}
		}
		result.Files = true
	}
	if restoreDatabase {
		statement := fmt.Sprintf("DROP DATABASE IF EXISTS `%[1]s`; CREATE DATABASE `%[1]s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci; GRANT %[2]s ON `%[1]s`.* TO '%[3]s'@'localhost';",
			site.Database, databaseGrants, site.Name)
		if err := rootSQL(statement); err != nil {
			return result, userError("Database tidak dapat disiapkan ulang. Arsip: %s", archive)
		}
		dump, err := os.Open(restoredDump)
		if err != nil {
			return result, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Minute)
		command := exec.CommandContext(ctx, "/usr/bin/mariadb", "--no-defaults", "--protocol=socket",
			"--socket=/run/mysqld/mysqld.sock", "--user="+site.Name, "--binary-mode", site.Database)
		command.Stdin = dump
		command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent"}
		command.Dir = "/"
		command.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: site.UID, Gid: gid, Groups: []uint32{}}}
		var stderr bytes.Buffer
		command.Stderr = &stderr
		err = command.Run()
		cancel()
		dump.Close()
		if err != nil {
			a.logger.Printf("database import for %s failed: %s", site.Name, stderr.String())
			return result, userError("Impor database dari snapshot gagal. Arsip sebelum pemulihan: %s", archive)
		}
		result.Database = true
	}
	return result, nil
}

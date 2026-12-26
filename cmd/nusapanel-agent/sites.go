//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"nusapanel/internal/agentapi"
	"nusapanel/internal/managed"
	"nusapanel/internal/webserver"
)

const (
	markerDir      = "/usr/local/share/nusapanel/sites"
	dbRegistryDir  = "/usr/local/share/nusapanel/site-databases"
	fpmConfigDir   = "/etc/nusapanel-fpm"
	sftpKeyDir     = "/etc/ssh/nusapanel-sftp"
	deletedArchive = "/var/backups/nusapanel/deleted"
	quotaSetHelper = "/usr/local/libexec/nusapanel-site-quota-set"
	dbCreateHelper = "/usr/local/libexec/nusapanel-database-create"
	sftpGroup      = "nusa-sftp"
	xfsSuperMagic  = 0x58465342
)

func run(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, name, args...)
	command.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	err := command.Run()
	text := strings.TrimSpace(output.String())
	if len(text) > 4000 {
		text = text[len(text)-4000:]
	}
	if err != nil {
		return text, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, text)
	}
	return text, nil
}

func randomAccount() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	buffer := make([]byte, 10)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	for index := range buffer {
		buffer[index] = alphabet[int(buffer[index])%len(alphabet)]
	}
	return "nusa-s-" + string(buffer), nil
}

func (a *agent) staticHosts() (map[string]bool, error) {
	config, err := webserver.LoadConfig(a.webConfig)
	if err != nil {
		return nil, err
	}
	hosts := map[string]bool{}
	for _, site := range config.Sites {
		for _, host := range site.Hosts {
			hosts[strings.TrimSuffix(strings.ToLower(host), ".")] = true
		}
	}
	if config.Panel.Host != "" {
		hosts[strings.ToLower(config.Panel.Host)] = true
	}
	return hosts, nil
}

func checkManagedStorage() error {
	var stat unix.Statfs_t
	if err := unix.Statfs(managed.SitesRoot, &stat); err != nil {
		return fmt.Errorf("statfs managed root: %w", err)
	}
	if stat.Type != xfsSuperMagic {
		return userError("Penyimpanan website (XFS berkuota) tidak ter-mount. Pembuatan website dibatalkan.")
	}
	return nil
}

type rollback []func()

func (r *rollback) add(step func()) { *r = append(*r, step) }
func (r rollback) run() {
	for index := len(r) - 1; index >= 0; index-- {
		r[index]()
	}
}

func (a *agent) createSite(request agentapi.Request) (managed.Site, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	domain, err := managed.NormalizeDomain(request.Domain)
	if err != nil {
		return managed.Site{}, userError("Domain tidak valid.")
	}
	if len(request.Aliases) > 8 {
		return managed.Site{}, userError("Maksimal 8 alias domain.")
	}
	seen := map[string]bool{domain: true}
	aliases := []string{}
	for _, alias := range request.Aliases {
		normalized, err := managed.NormalizeDomain(alias)
		if err != nil {
			return managed.Site{}, userError("Alias %q tidak valid.", alias)
		}
		if !seen[normalized] {
			seen[normalized] = true
			aliases = append(aliases, normalized)
		}
	}
	var options struct {
		Package    string `json:"package"`
		PHPVersion string `json:"php_version"`
	}
	if len(request.Payload) > 0 {
		if err := decodePayload(request, &options); err != nil {
			return managed.Site{}, err
		}
	}
	if options.Package == managed.DefaultPackage {
		options.Package = ""
	}
	if options.PHPVersion == managed.DefaultPHPVersion || !request.PHP {
		options.PHPVersion = ""
	}
	if !managed.ValidPHPVersion(options.PHPVersion) {
		return managed.Site{}, userError("Versi PHP tidak valid.")
	}
	if options.PHPVersion != "" {
		if _, err := os.Stat("/usr/sbin/php-fpm" + options.PHPVersion); err != nil {
			return managed.Site{}, userError("PHP %s belum terpasang di server.", options.PHPVersion)
		}
	}
	registry, err := a.loadRegistry()
	if err != nil {
		return managed.Site{}, err
	}
	if options.Package != "" {
		found := false
		for _, plan := range registry.Packages {
			found = found || plan.Name == options.Package
		}
		if !found {
			return managed.Site{}, userError("Paket tidak ditemukan.")
		}
	}
	if len(registry.Sites) >= managed.MaxSites {
		return managed.Site{}, userError("Batas jumlah website tercapai.")
	}
	static, err := a.staticHosts()
	if err != nil {
		return managed.Site{}, err
	}
	for host := range seen {
		if static[host] {
			return managed.Site{}, userError("Domain %s sudah dipakai konfigurasi server.", host)
		}
		for _, existing := range registry.Sites {
			for _, used := range existing.AllHosts() {
				if used == host {
					return managed.Site{}, userError("Domain %s sudah terdaftar.", host)
				}
			}
		}
	}
	if err := checkManagedStorage(); err != nil {
		return managed.Site{}, err
	}

	var account string
	for attempt := 0; attempt < 5; attempt++ {
		candidate, err := randomAccount()
		if err != nil {
			return managed.Site{}, err
		}
		if _, err := user.Lookup(candidate); err != nil {
			if _, groupErr := user.LookupGroup(candidate); groupErr != nil {
				account = candidate
				break
			}
		}
	}
	if account == "" {
		return managed.Site{}, errors.New("could not allocate site account")
	}

	var undo rollback
	success := false
	defer func() {
		if !success {
			undo.run()
		}
	}()

	if _, err := run(30*time.Second, "/usr/sbin/useradd", "--no-create-home", "--home-dir", managed.HomeDir(account),
		"--shell", "/usr/sbin/nologin", "--user-group", "--groups", sftpGroup, "--no-log-init",
		"-K", "SUB_UID_COUNT=0", "-K", "SUB_GID_COUNT=0", "--comment", "NusaPanel site", account); err != nil {
		return managed.Site{}, err
	}
	undo.add(func() { run(30*time.Second, "/usr/sbin/userdel", account) })
	if _, err := run(30*time.Second, "/usr/sbin/usermod", "-p", "*", account); err != nil {
		return managed.Site{}, err
	}
	siteUser, err := user.Lookup(account)
	if err != nil {
		return managed.Site{}, err
	}
	uid64, _ := strconv.ParseUint(siteUser.Uid, 10, 32)
	gid, _ := strconv.Atoi(siteUser.Gid)
	uid := uint32(uid64)
	if uid < 1000 {
		return managed.Site{}, errors.New("site UID below 1000")
	}

	home := managed.HomeDir(account)
	if err := os.Mkdir(home, 0711); err != nil {
		return managed.Site{}, err
	}
	undo.add(func() { os.RemoveAll(home) })
	if err := os.Chmod(home, 0711); err != nil {
		return managed.Site{}, err
	}
	for _, dir := range []struct {
		name string
		mode os.FileMode
	}{{"public", 0750}, {"private", 0700}, {"tmp", 0700}} {
		path := filepath.Join(home, dir.name)
		if err := os.Mkdir(path, dir.mode); err != nil {
			return managed.Site{}, err
		}
		if err := os.Chown(path, int(uid), gid); err != nil {
			return managed.Site{}, err
		}
		if err := os.Chmod(path, dir.mode); err != nil {
			return managed.Site{}, err
		}
	}
	public := managed.PublicDir(account)
	if _, err := run(30*time.Second, "/usr/bin/setfacl", "-m", "u:nusaweb:r-x", "-m", "d:u:nusaweb:r-x", public); err != nil {
		return managed.Site{}, err
	}
	index := filepath.Join(public, "index.html")
	page := fmt.Sprintf("<!doctype html><html lang=\"id\"><meta charset=\"utf-8\"><title>%s</title><body><h1>%s</h1><p>Website siap. Unggah file melalui OnaxPanel atau SFTP.</p></body></html>\n", domain, domain)
	if err := os.WriteFile(index, []byte(page), 0640); err != nil {
		return managed.Site{}, err
	}
	if err := os.Chown(index, int(uid), gid); err != nil {
		return managed.Site{}, err
	}
	if _, err := run(30*time.Second, "/usr/bin/setfacl", "-m", "u:nusaweb:r--", index); err != nil {
		return managed.Site{}, err
	}

	if err := os.MkdirAll(markerDir, 0755); err != nil {
		return managed.Site{}, err
	}
	marker := filepath.Join(markerDir, account)
	kind := "static"
	if request.PHP {
		kind = "php"
	}
	if err := os.WriteFile(marker, []byte(kind+"\n"), 0644); err != nil {
		return managed.Site{}, err
	}
	undo.add(func() { os.Remove(marker) })

	undo.add(func() { clearQuota(uid) })
	if _, err := run(2*time.Minute, quotaSetHelper, account); err != nil {
		return managed.Site{}, err
	}

	if request.PHP {
		if err := writeFPMConfig(account, managed.PHPSettings{}.Effective(managed.BuiltinPackage), managed.BuiltinPackage.Workers); err != nil {
			return managed.Site{}, err
		}
		undo.add(func() { os.Remove(filepath.Join(fpmConfigDir, account+".conf")) })
		undo.add(func() { run(time.Minute, "/usr/bin/systemctl", "disable", "--now", fpmUnit(account)) })
		if _, err := run(time.Minute, "/usr/bin/systemctl", "enable", "--now", fpmUnit(account)); err != nil {
			return managed.Site{}, userError("PHP-FPM untuk website gagal dijalankan; perubahan dibatalkan.")
		}
		if err := waitForSocket(managed.FPMSocket(account), 15*time.Second); err != nil {
			return managed.Site{}, err
		}
	}

	site := managed.Site{
		Name:       account,
		Domain:     domain,
		Aliases:    aliases,
		UID:        uid,
		PHP:        request.PHP,
		CreatedAt:  time.Now().UTC(),
		PHPVersion: options.PHPVersion,
		Package:    options.Package,
	}
	if plan := registry.PackageFor(site); site.Package != "" || site.PHPVersion != "" {
		undo.add(func() { os.RemoveAll(filepath.Dir(fpmDropin(account))) })
		if err := applyQuota(site, plan); err != nil {
			return managed.Site{}, err
		}
		if err := a.applyPHPRuntime(site, plan); err != nil {
			a.logger.Printf("create %s: apply plan: %v", account, err)
			return managed.Site{}, userError("Paket atau versi PHP gagal diterapkan; pembuatan website dibatalkan.")
		}
	}
	registry.Sites = append(registry.Sites, site)
	if err := a.saveRegistry(registry); err != nil {
		return managed.Site{}, err
	}
	success = true
	return site, nil
}

func fpmUnit(account string) string {
	return "nusapanel-fpm@" + account + ".service"
}

func waitForSocket(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		var stat unix.Stat_t
		if unix.Lstat(path, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFSOCK {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("socket %s did not appear", path)
}

func writeFPMConfig(account string, php managed.PHPSettings, workers int) error {
	if err := os.MkdirAll(fpmConfigDir, 0755); err != nil {
		return err
	}
	home := managed.HomeDir(account)
	config := fmt.Sprintf(`; Managed by nusapanel-agent. Do not edit.
[global]
error_log = syslog
syslog.ident = php-fpm-%[1]s
daemonize = no
process_control_timeout = 10s

[site]
listen = %[2]s
listen.mode = 0660
listen.acl_users = nusaweb
pm = ondemand
pm.max_children = %[4]d
pm.process_idle_timeout = 30s
pm.max_requests = 500
request_terminate_timeout = %[8]ds
catch_workers_output = yes
decorate_workers_output = no
clear_env = yes
security.limit_extensions = .php
chdir = %[3]s/public
env[TMPDIR] = %[3]s/tmp
php_admin_value[open_basedir] = %[3]s/public/:%[3]s/private/:%[3]s/tmp/
php_admin_value[upload_tmp_dir] = %[3]s/tmp
php_admin_value[session.save_path] = %[3]s/tmp
php_admin_value[sys_temp_dir] = %[3]s/tmp
php_admin_value[disable_functions] = exec,passthru,shell_exec,system,proc_open,popen,pcntl_exec,pcntl_fork,dl
php_admin_flag[allow_url_include] = off
php_admin_flag[expose_php] = off
php_admin_value[memory_limit] = %[5]dM
php_admin_value[upload_max_filesize] = %[6]dM
php_admin_value[post_max_size] = %[6]dM
php_admin_value[max_execution_time] = %[7]d
php_admin_value[pcre.jit] = 0
php_admin_value[opcache.jit] = disable
php_admin_value[mysqli.default_socket] = /run/mysqld/mysqld.sock
php_admin_value[pdo_mysql.default_socket] = /run/mysqld/mysqld.sock
php_admin_value[error_log] = %[3]s/private/php-error.log
php_admin_flag[log_errors] = on
php_admin_flag[display_errors] = %[9]s
`, account, managed.FPMSocket(account), home, workers, php.MemoryMB, php.UploadMB, php.MaxExecution, php.MaxExecution+60, onOff(php.DisplayErrors))
	path := filepath.Join(fpmConfigDir, account+".conf")
	temp := path + ".tmp"
	if err := os.WriteFile(temp, []byte(config), 0644); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

func onOff(value bool) string {
	if value {
		return "on"
	}
	return "off"
}

func clearQuota(uid uint32) {
	run(time.Minute, "/usr/sbin/xfs_quota", "-x", "-c", fmt.Sprintf("limit -u bhard=0 ihard=0 %d", uid), managed.SitesRoot)
}

func (a *agent) deleteSite(request agentapi.Request) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	site, err := a.site(request.Site)
	if err != nil {
		return err
	}
	if request.Domain != site.Domain {
		return userError("Konfirmasi domain tidak cocok.")
	}
	if site.PHP {
		run(time.Minute, "/usr/bin/systemctl", "stop", fpmUnit(site.Name))
	}
	if err := os.MkdirAll(deletedArchive, 0700); err != nil {
		return err
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	work, err := os.MkdirTemp(deletedArchive, ".work-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if site.Database != "" {
		dump, err := os.OpenFile(filepath.Join(work, "database.sql"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		command := exec.Command("/usr/bin/mariadb-dump", "--no-defaults", "--protocol=socket", "--user=root",
			"--single-transaction", "--routines", "--triggers", "--databases", site.Database)
		command.Stdout = dump
		command.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		dumpErr := command.Run()
		dump.Close()
		if dumpErr != nil {
			if site.PHP {
				run(time.Minute, "/usr/bin/systemctl", "start", fpmUnit(site.Name))
			}
			return fmt.Errorf("dump database before delete: %w", dumpErr)
		}
	}
	archive := filepath.Join(deletedArchive, fmt.Sprintf("%s-%s-%s.tar.gz", site.Domain, site.Name, stamp))
	if _, err := run(30*time.Minute, "/usr/bin/tar", "--create", "--gzip", "--file", archive, "--acls",
		"-C", managed.SitesRoot, site.Name, "-C", work, "."); err != nil {
		os.Remove(archive)
		if site.PHP {
			run(time.Minute, "/usr/bin/systemctl", "start", fpmUnit(site.Name))
		}
		return fmt.Errorf("archive site before delete: %w", err)
	}
	os.Chmod(archive, 0600)

	registry, err := a.loadRegistry()
	if err != nil {
		return err
	}
	kept := registry.Sites[:0]
	for _, existing := range registry.Sites {
		if existing.Name != site.Name {
			kept = append(kept, existing)
		}
	}
	registry.Sites = kept
	if err := a.saveRegistry(registry); err != nil {
		return err
	}

	var problems []string
	note := func(err error) {
		if err != nil {
			problems = append(problems, err.Error())
		}
	}
	if site.PHP {
		_, err := run(time.Minute, "/usr/bin/systemctl", "disable", "--now", fpmUnit(site.Name))
		note(err)
	}
	if err := os.Remove(filepath.Join(fpmConfigDir, site.Name+".conf")); err != nil && !errors.Is(err, os.ErrNotExist) {
		note(err)
	}
	if err := os.RemoveAll(filepath.Dir(fpmDropin(site.Name))); err != nil {
		note(err)
	} else if site.PHP {
		run(time.Minute, "/usr/bin/systemctl", "daemon-reload")
	}
	if site.Database != "" {
		note(dropDatabase(site))
	}
	for _, path := range []string{filepath.Join(sftpKeyDir, site.Name), filepath.Join(markerDir, site.Name), filepath.Join(dbRegistryDir, site.Name)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			note(err)
		}
	}
	note(os.RemoveAll(filepath.Join(managed.TLSRoot, site.Name)))
	if _, err := os.Stat(filepath.Join("/etc/letsencrypt/renewal", site.Name+".conf")); err == nil {
		_, err := run(2*time.Minute, "/usr/bin/certbot", "delete", "--non-interactive", "--cert-name", site.Name)
		note(err)
	}
	if !strings.HasPrefix(managed.HomeDir(site.Name), managed.SitesRoot+"/nusa-s-") {
		return errors.New("refusing to remove unexpected path")
	}
	note(os.RemoveAll(managed.HomeDir(site.Name)))
	clearQuota(site.UID)
	_, err = run(time.Minute, "/usr/sbin/userdel", site.Name)
	note(err)
	if len(problems) > 0 {
		a.logger.Printf("delete %s cleanup problems: %s", site.Name, strings.Join(problems, "; "))
		return userError("Website sudah dilepas dan diarsipkan, tetapi pembersihan sebagian gagal. Periksa journal nusapanel-agent.")
	}
	return nil
}

var quotaLine = regexp.MustCompile(`^\S+\s+(\d+)\s+\d+\s+(\d+)\s+\S+\s+\[[^\]]*\]\s+(\d+)\s+\d+\s+(\d+)`)

type siteStatus struct {
	UsedBytes   int64  `json:"used_bytes"`
	LimitBytes  int64  `json:"limit_bytes"`
	UsedInodes  int64  `json:"used_inodes"`
	LimitInodes int64  `json:"limit_inodes"`
	PHPState    string `json:"php_state,omitempty"`
}

func (a *agent) siteStatus(request agentapi.Request) (siteStatus, error) {
	site, err := a.site(request.Site)
	if err != nil {
		return siteStatus{}, err
	}
	return a.siteStatusFor(site)
}

func (a *agent) siteStatusFor(site managed.Site) (siteStatus, error) {
	var status siteStatus
	output, err := run(20*time.Second, "/usr/sbin/xfs_quota", "-x", "-c", fmt.Sprintf("quota -u -N -b -i -v %d", site.UID), managed.SitesRoot)
	if err == nil {
		for _, line := range strings.Split(output, "\n") {
			if match := quotaLine.FindStringSubmatch(strings.TrimSpace(line)); match != nil {
				used, _ := strconv.ParseInt(match[1], 10, 64)
				limit, _ := strconv.ParseInt(match[2], 10, 64)
				status.UsedBytes, status.LimitBytes = used*1024, limit*1024
				status.UsedInodes, _ = strconv.ParseInt(match[3], 10, 64)
				status.LimitInodes, _ = strconv.ParseInt(match[4], 10, 64)
			}
		}
	}
	if site.PHP {
		state, _ := run(10*time.Second, "/usr/bin/systemctl", "is-active", fpmUnit(site.Name))
		status.PHPState = state
	}
	return status, nil
}

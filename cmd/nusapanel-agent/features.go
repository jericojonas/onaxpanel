//go:build linux

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"nusapanel/internal/agentapi"
	"nusapanel/internal/managed"
)

const (
	siteBackupDir       = "/var/backups/nusapanel/sites"
	webLogDir           = "/var/log/nusaweb"
	fpmDropinRoot       = "/etc/systemd/system"
	maxLogLines         = 500
	sandboxDeny         = "127.0.0.0/8 ::1/128 169.254.0.0/16 fe80::/10 224.0.0.0/4 ff00::/8 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 100.64.0.0/10"
	sandboxInaccessible = "-/etc/nusapanel -/var/lib/nusapanel -/var/lib/nusapanel-backup -/var/backups -/etc/letsencrypt -/var/lib/mysql -/etc/ssh -/etc/wireguard -/var/log -/usr/local/share/nusapanel -/usr/local/libexec -/usr/local/sbin -/var/lib/nusapanel-acme -/root"
)

func decodePayload(request agentapi.Request, target any) error {
	if len(request.Payload) == 0 {
		return userError("Data permintaan kosong.")
	}
	decoder := json.NewDecoder(bytes.NewReader(request.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return userError("Data permintaan tidak valid.")
	}
	return nil
}

// updateSite applies mutate to the named site and saves the registry. The
// caller must hold a.mu.
func (a *agent) updateSite(name string, mutate func(*managed.Site, *managed.Registry) error) (managed.Site, managed.Registry, error) {
	if !managed.ValidAccount(name) {
		return managed.Site{}, managed.Registry{}, userError("Website tidak valid.")
	}
	registry, err := a.loadRegistry()
	if err != nil {
		return managed.Site{}, managed.Registry{}, err
	}
	for index := range registry.Sites {
		if registry.Sites[index].Name != name {
			continue
		}
		if err := mutate(&registry.Sites[index], &registry); err != nil {
			return managed.Site{}, managed.Registry{}, err
		}
		if err := registry.Validate(); err != nil {
			a.logger.Printf("update %s rejected: %v", name, err)
			return managed.Site{}, managed.Registry{}, userError("Perubahan tidak valid.")
		}
		if err := a.saveRegistry(registry); err != nil {
			return managed.Site{}, managed.Registry{}, err
		}
		return registry.Sites[index], registry, nil
	}
	return managed.Site{}, managed.Registry{}, userError("Website tidak ditemukan.")
}

func systemctl(args ...string) error {
	_, err := run(2*time.Minute, "/usr/bin/systemctl", args...)
	return err
}

// --- Suspend -----------------------------------------------------------------

func (a *agent) suspendSite(request agentapi.Request) (any, error) {
	var input struct {
		Suspended bool `json:"suspended"`
	}
	if err := decodePayload(request, &input); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	site, _, err := a.updateSite(request.Site, func(site *managed.Site, _ *managed.Registry) error {
		site.Suspended = input.Suspended
		return nil
	})
	if err != nil {
		return nil, err
	}
	if site.PHP {
		if input.Suspended {
			err = systemctl("disable", "--now", fpmUnit(site.Name))
		} else {
			err = systemctl("enable", "--now", fpmUnit(site.Name))
		}
		if err != nil {
			a.logger.Printf("suspend %s: %v", site.Name, err)
			return nil, userError("Status disimpan, tetapi PHP-FPM gagal diubah. Periksa journal nusapanel-agent.")
		}
	}
	return map[string]bool{"suspended": site.Suspended}, nil
}

// --- Domains -----------------------------------------------------------------

func (a *agent) setHosts(request agentapi.Request) (any, error) {
	var input struct {
		Aliases    []string            `json:"aliases"`
		Subdomains []managed.Subdomain `json:"subdomains"`
	}
	if err := decodePayload(request, &input); err != nil {
		return nil, err
	}
	if len(input.Aliases) > 8 {
		return nil, userError("Maksimal 8 alias domain.")
	}
	if len(input.Subdomains) > managed.MaxSubdomains {
		return nil, userError("Maksimal %d subdomain.", managed.MaxSubdomains)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	static, err := a.staticHosts()
	if err != nil {
		return nil, err
	}
	current, err := a.site(request.Site)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{current.Domain: true}
	aliases := []string{}
	subdomains := []managed.Subdomain{}
	claim := func(raw string) (string, error) {
		host, err := managed.NormalizeDomain(raw)
		if err != nil {
			return "", userError("Domain %q tidak valid.", raw)
		}
		if seen[host] {
			return "", userError("Domain %s dicantumkan lebih dari sekali.", host)
		}
		if static[host] {
			return "", userError("Domain %s sudah dipakai konfigurasi server.", host)
		}
		seen[host] = true
		return host, nil
	}
	for _, alias := range input.Aliases {
		host, err := claim(alias)
		if err != nil {
			return nil, err
		}
		aliases = append(aliases, host)
	}
	for _, sub := range input.Subdomains {
		host, err := claim(sub.Host)
		if err != nil {
			return nil, err
		}
		if !managed.ValidSubdir(sub.Dir) {
			return nil, userError("Folder subdomain %q tidak valid (huruf kecil, angka, - atau _).", sub.Dir)
		}
		subdomains = append(subdomains, managed.Subdomain{Host: host, Dir: sub.Dir})
	}
	registry, err := a.loadRegistry()
	if err != nil {
		return nil, err
	}
	for _, other := range registry.Sites {
		if other.Name == current.Name {
			continue
		}
		for _, host := range other.AllHosts() {
			if seen[host] {
				return nil, userError("Domain %s sudah dipakai website lain.", host)
			}
		}
	}
	for _, sub := range subdomains {
		_, _, err := a.runWorker(current, workerRequest{Request: agentapi.Request{Op: "files.mkdir", Actor: request.Actor, Path: "public/" + sub.Dir}, Account: current.Name}, nil)
		if err != nil && !strings.Contains(err.Error(), "Nama sudah dipakai") {
			return nil, err
		}
	}
	site, _, err := a.updateSite(current.Name, func(site *managed.Site, _ *managed.Registry) error {
		site.Aliases = aliases
		site.Subdomains = subdomains
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"aliases": site.Aliases, "subdomains": site.Subdomains}, nil
}

// --- Rewrite -----------------------------------------------------------------

func (a *agent) setRewrite(request agentapi.Request) (any, error) {
	var input struct {
		Redirects       []managed.Redirect `json:"redirects"`
		FrontController bool               `json:"front_controller"`
	}
	if err := decodePayload(request, &input); err != nil {
		return nil, err
	}
	if len(input.Redirects) > managed.MaxRedirects {
		return nil, userError("Maksimal %d aturan redirect.", managed.MaxRedirects)
	}
	for index, redirect := range input.Redirects {
		if redirect.Code == 0 {
			input.Redirects[index].Code = 301
		}
	}
	if !validRedirects(input.Redirects) {
		return nil, userError("Aturan redirect tidak valid. Sumber harus diawali /, tujuan berupa /path atau URL http(s), kode 301/302/307/308.")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	site, _, err := a.updateSite(request.Site, func(site *managed.Site, _ *managed.Registry) error {
		if input.FrontController && !site.PHP {
			return userError("Front controller (index.php) hanya untuk website PHP.")
		}
		site.Redirects = input.Redirects
		site.FrontController = input.FrontController
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"redirects": site.Redirects, "front_controller": site.FrontController}, nil
}

func validRedirects(redirects []managed.Redirect) bool {
	site := managed.Site{Name: "nusa-s-validate", Domain: "validate.invalid", UID: 1000, Redirects: redirects}
	return managed.Registry{Version: 1, Sites: []managed.Site{site}}.Validate() == nil
}

// --- PHP version and packages -------------------------------------------------

var phpFPMBinary = regexp.MustCompile(`^php-fpm([78]\.[0-9])$`)

func installedPHPVersions() []string {
	entries, _ := os.ReadDir("/usr/sbin")
	versions := []string{}
	for _, entry := range entries {
		if match := phpFPMBinary.FindStringSubmatch(entry.Name()); match != nil {
			versions = append(versions, match[1])
		}
	}
	sort.Strings(versions)
	return versions
}

func (a *agent) phpVersions(agentapi.Request) (any, error) {
	return map[string]any{"versions": installedPHPVersions(), "default": managed.DefaultPHPVersion}, nil
}

func fpmDropin(account string) string {
	return filepath.Join(fpmDropinRoot, fpmUnit(account)+".d", "nusapanel.conf")
}

// applyPHPRuntime writes the pool configuration and systemd drop-in for the
// site's PHP version and package, then restarts the pool if it should run.
func (a *agent) applyPHPRuntime(site managed.Site, plan managed.Package) error {
	if !site.PHP {
		return nil
	}
	version := site.PHPRelease()
	binary := "/usr/sbin/php-fpm" + version
	if _, err := os.Stat(binary); err != nil {
		return userError("PHP %s belum terpasang di server.", version)
	}
	if err := writeFPMConfig(site.Name, site.PHPConfig().Effective(plan), plan.Workers); err != nil {
		return err
	}
	memory := plan.PHPMemoryMB * 2
	if memory < 256 {
		memory = 256
	}
	if memory > 4096 {
		memory = 4096
	}
	dropin := fpmDropin(site.Name)
	if err := os.MkdirAll(filepath.Dir(dropin), 0755); err != nil {
		return err
	}
	content := fmt.Sprintf("# Managed by nusapanel-agent. Do not edit.\n[Service]\nExecStart=\nExecStart=%s --nodaemonize --fpm-config %s\nMemoryMax=%dM\nMemoryHigh=%dM\nTasksMax=%d\n",
		binary, filepath.Join(fpmConfigDir, site.Name+".conf"), memory, memory*7/8, plan.Workers*4+16)
	if err := os.WriteFile(dropin+".tmp", []byte(content), 0644); err != nil {
		return err
	}
	if err := os.Rename(dropin+".tmp", dropin); err != nil {
		return err
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	if site.Suspended {
		return nil
	}
	if err := systemctl("restart", fpmUnit(site.Name)); err != nil {
		return err
	}
	return waitForSocket(managed.FPMSocket(site.Name), 15*time.Second)
}

func (a *agent) setPHPVersion(request agentapi.Request) (any, error) {
	var input struct {
		Version string `json:"version"`
	}
	if err := decodePayload(request, &input); err != nil {
		return nil, err
	}
	if !managed.ValidPHPVersion(input.Version) || input.Version == "" {
		return nil, userError("Versi PHP tidak valid.")
	}
	if _, err := os.Stat("/usr/sbin/php-fpm" + input.Version); err != nil {
		return nil, userError("PHP %s belum terpasang di server.", input.Version)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	previous, err := a.site(request.Site)
	if err != nil {
		return nil, err
	}
	if !previous.PHP {
		return nil, userError("Website ini HTML statis, tidak memakai PHP.")
	}
	version := input.Version
	if version == managed.DefaultPHPVersion {
		version = ""
	}
	site, registry, err := a.updateSite(previous.Name, func(site *managed.Site, _ *managed.Registry) error {
		site.PHPVersion = version
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err := a.applyPHPRuntime(site, registry.PackageFor(site)); err != nil {
		a.logger.Printf("php version %s -> %s failed: %v", site.Name, input.Version, err)
		a.updateSite(previous.Name, func(site *managed.Site, _ *managed.Registry) error {
			site.PHPVersion = previous.PHPVersion
			return nil
		})
		if rollbackErr := a.applyPHPRuntime(previous, registry.PackageFor(previous)); rollbackErr != nil {
			a.logger.Printf("php version rollback %s failed: %v", site.Name, rollbackErr)
		}
		return nil, userError("PHP %s gagal dijalankan untuk website ini; versi sebelumnya dipulihkan.", input.Version)
	}
	return map[string]string{"version": site.PHPRelease()}, nil
}

func applyQuota(site managed.Site, plan managed.Package) error {
	_, err := run(time.Minute, "/usr/sbin/xfs_quota", "-x", "-c",
		fmt.Sprintf("limit -u bhard=%dm ihard=%d %d", plan.DiskMB, plan.Inodes, site.UID), managed.SitesRoot)
	return err
}

func (a *agent) setSitePackage(request agentapi.Request) (any, error) {
	var input struct {
		Package string `json:"package"`
	}
	if err := decodePayload(request, &input); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	previous, err := a.site(request.Site)
	if err != nil {
		return nil, err
	}
	name := input.Package
	if name == managed.DefaultPackage {
		name = ""
	}
	site, registry, err := a.updateSite(previous.Name, func(site *managed.Site, registry *managed.Registry) error {
		if name != "" {
			found := false
			for _, plan := range registry.Packages {
				found = found || plan.Name == name
			}
			if !found {
				return userError("Paket tidak ditemukan.")
			}
		}
		site.Package = name
		return nil
	})
	if err != nil {
		return nil, err
	}
	plan := registry.PackageFor(site)
	if err := a.applyPlan(site, plan); err != nil {
		a.logger.Printf("package %s -> %s failed: %v", site.Name, plan.Name, err)
		a.updateSite(previous.Name, func(site *managed.Site, _ *managed.Registry) error {
			site.Package = previous.Package
			return nil
		})
		old := registry.PackageFor(previous)
		if rollbackErr := a.applyPlan(previous, old); rollbackErr != nil {
			a.logger.Printf("package rollback %s failed: %v", site.Name, rollbackErr)
		}
		var public *agentapi.Error
		if errors.As(err, &public) {
			return nil, err
		}
		return nil, userError("Paket gagal diterapkan; paket sebelumnya dipulihkan.")
	}
	return map[string]any{"package": plan}, nil
}

func (a *agent) applyPlan(site managed.Site, plan managed.Package) error {
	status, err := a.siteStatusFor(site)
	if err == nil && status.UsedBytes > int64(plan.DiskMB)<<20 {
		return userError("Pemakaian disk website (%d MB) melebihi batas paket %s.", status.UsedBytes>>20, plan.Name)
	}
	if err == nil && status.UsedInodes > int64(plan.Inodes) {
		return userError("Jumlah file website melebihi batas paket %s.", plan.Name)
	}
	if err := applyQuota(site, plan); err != nil {
		return err
	}
	return a.applyPHPRuntime(site, plan)
}

func (a *agent) setPackages(request agentapi.Request) (any, error) {
	var input struct {
		Packages []managed.Package `json:"packages"`
	}
	if err := decodePayload(request, &input); err != nil {
		return nil, err
	}
	if len(input.Packages) > managed.MaxPackages {
		return nil, userError("Maksimal %d paket.", managed.MaxPackages)
	}
	names := map[string]bool{}
	for _, plan := range input.Packages {
		if err := plan.Validate(); err != nil {
			return nil, userError("Paket %q: %s.", plan.Name, err.Error())
		}
		if plan.Name == managed.DefaultPackage || names[plan.Name] {
			return nil, userError("Nama paket %q sudah dipakai.", plan.Name)
		}
		names[plan.Name] = true
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	registry, err := a.loadRegistry()
	if err != nil {
		return nil, err
	}
	previous := map[string]managed.Package{}
	for _, plan := range registry.Packages {
		previous[plan.Name] = plan
	}
	for _, site := range registry.Sites {
		if site.Package != "" && !names[site.Package] {
			return nil, userError("Paket %s masih dipakai %s.", site.Package, site.Domain)
		}
	}
	registry.Packages = input.Packages
	if err := a.saveRegistry(registry); err != nil {
		return nil, err
	}
	var failed []string
	for _, site := range registry.Sites {
		plan := registry.PackageFor(site)
		if site.Package == "" || previous[site.Package] == plan {
			continue
		}
		if err := a.applyPlan(site, plan); err != nil {
			a.logger.Printf("apply package %s to %s: %v", plan.Name, site.Name, err)
			failed = append(failed, site.Domain)
		}
	}
	if len(failed) > 0 {
		return nil, userError("Paket disimpan, tetapi gagal diterapkan ke: %s.", strings.Join(failed, ", "))
	}
	return map[string]any{"packages": registry.Packages}, nil
}

// --- Logs --------------------------------------------------------------------

func tailFile(file *os.File, lines int) (string, error) {
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", userError("Log tidak valid.")
	}
	const window = 512 << 10
	offset := info.Size() - window
	if offset < 0 {
		offset = 0
	}
	data, err := io.ReadAll(io.NewSectionReader(file, offset, window))
	if err != nil {
		return "", err
	}
	text := strings.ToValidUTF8(string(data), "?")
	parts := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if offset > 0 && len(parts) > 1 {
		parts = parts[1:]
	}
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.Join(parts, "\n"), nil
}

func (a *agent) siteLogs(request agentapi.Request) (any, error) {
	site, err := a.site(request.Site)
	if err != nil {
		return nil, err
	}
	lines := 200
	switch request.Action {
	case "access", "error":
		name := filepath.Join(webLogDir, fmt.Sprintf("%s.%s.log", site.Name, request.Action))
		fd, err := unix.Open(name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
		if errors.Is(err, unix.ENOENT) {
			return map[string]string{"text": ""}, nil
		}
		if err != nil {
			return nil, err
		}
		file := os.NewFile(uintptr(fd), name)
		defer file.Close()
		text, err := tailFile(file, lines)
		return map[string]string{"text": text}, err
	case "php":
		data, _, err := a.runWorker(site, workerRequest{Request: agentapi.Request{Op: "files.tail", Actor: request.Actor, Path: "private/php-error.log"}, Account: site.Name}, nil)
		if err != nil {
			if strings.Contains(err.Error(), "tidak ditemukan") {
				return map[string]string{"text": ""}, nil
			}
			return nil, err
		}
		return data, nil
	case "cron":
		output, err := run(30*time.Second, "/usr/bin/journalctl", "--no-pager", "-o", "short-iso", "-n", strconv.Itoa(lines),
			"SYSLOG_IDENTIFIER=nusa-cron-"+site.Name, "+", "SYSLOG_IDENTIFIER=nusa-git-"+site.Name)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(output, "-- No entries --") {
			output = ""
		}
		return map[string]string{"text": output}, nil
	}
	return nil, userError("Jenis log tidak dikenal.")
}

// --- Sandbox for cron and git -------------------------------------------------

type sandboxOptions struct {
	unit     string
	ident    string
	runtime  time.Duration
	wait     bool
	pipe     bool
	stdin    io.Reader
	workDir  string
	memoryMB int
}

// sandbox runs a command as the site user with the same confinement as the
// site's PHP-FPM pool.
func sandbox(site managed.Site, options sandboxOptions, command ...string) (string, error) {
	home := managed.HomeDir(site.Name)
	if options.workDir == "" {
		options.workDir = home
	}
	if options.memoryMB == 0 {
		options.memoryMB = 512
	}
	args := []string{"--quiet", "--collect", "--service-type=exec",
		"--uid=" + site.Name, "--gid=" + site.Name,
		"--working-directory=" + options.workDir,
		"--setenv=HOME=" + filepath.Join(home, "private"),
		"--setenv=TMPDIR=" + filepath.Join(home, "tmp"),
		"--setenv=PATH=/usr/local/bin:/usr/bin:/bin",
		"--setenv=LANG=C.UTF-8",
		"--nice=10",
	}
	if options.unit != "" {
		args = append(args, "--unit="+options.unit)
	}
	if options.wait {
		args = append(args, "--wait")
	}
	if options.pipe {
		args = append(args, "--pipe")
	}
	properties := []string{
		"SyslogIdentifier=" + options.ident,
		fmt.Sprintf("RuntimeMaxSec=%d", int(options.runtime.Seconds())),
		fmt.Sprintf("MemoryMax=%dM", options.memoryMB),
		"CPUQuota=50%", "TasksMax=64", "UMask=0027", "LimitNOFILE=4096",
		"NoNewPrivileges=yes", "CapabilityBoundingSet=", "PrivateTmp=yes", "PrivateDevices=yes",
		"ProtectSystem=strict", "ProtectHome=yes", "ProtectProc=invisible", "ProcSubset=pid",
		"ProtectKernelTunables=yes", "ProtectKernelModules=yes", "ProtectKernelLogs=yes",
		"ProtectControlGroups=yes", "ProtectClock=yes", "ProtectHostname=yes",
		"RestrictNamespaces=yes", "RestrictRealtime=yes", "RestrictSUIDSGID=yes", "LockPersonality=yes",
		"RemoveIPC=yes", "SystemCallArchitectures=native",
		"SystemCallFilter=@system-service", "SystemCallFilter=~@privileged @resources",
		"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
		"IPAddressDeny=" + sandboxDeny, "IPAddressAllow=127.0.0.53/32",
		"TemporaryFileSystem=/srv:ro", "BindPaths=" + home,
		"InaccessiblePaths=" + sandboxInaccessible,
	}
	for _, property := range properties {
		args = append(args, "--property="+property)
	}
	args = append(args, "--")
	args = append(args, command...)
	timeout := options.runtime + time.Minute
	if !options.wait {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	process := exec.CommandContext(ctx, "/usr/bin/systemd-run", args...)
	process.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"}
	process.Stdin = options.stdin
	var output bytes.Buffer
	process.Stdout = &output
	process.Stderr = &output
	err := process.Run()
	text := strings.TrimSpace(output.String())
	if len(text) > 8000 {
		text = text[len(text)-8000:]
	}
	return text, err
}

// --- Cron --------------------------------------------------------------------

func (a *agent) setCron(request agentapi.Request) (any, error) {
	var input struct {
		Jobs []managed.CronJob `json:"jobs"`
	}
	if err := decodePayload(request, &input); err != nil {
		return nil, err
	}
	if len(input.Jobs) > managed.MaxCronJobs {
		return nil, userError("Maksimal %d cron job per website.", managed.MaxCronJobs)
	}
	for index, job := range input.Jobs {
		input.Jobs[index].Schedule = strings.Join(strings.Fields(job.Schedule), " ")
		if !managed.ValidCronSchedule(input.Jobs[index].Schedule) {
			return nil, userError("Jadwal cron %q tidak valid. Gunakan 5 kolom (mis. */5 * * * *) atau @hourly/@daily/@weekly/@monthly.", job.Schedule)
		}
		if !managed.ValidCronCommand(job.Command) {
			return nil, userError("Perintah cron harus satu baris, maksimal 512 karakter.")
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	site, _, err := a.updateSite(request.Site, func(site *managed.Site, _ *managed.Registry) error {
		site.Cron = input.Jobs
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"jobs": site.Cron}, nil
}

func cronMatches(schedule string, now time.Time) bool {
	switch schedule {
	case "@hourly":
		schedule = "0 * * * *"
	case "@daily":
		schedule = "0 0 * * *"
	case "@weekly":
		schedule = "0 0 * * 0"
	case "@monthly":
		schedule = "0 0 1 * *"
	}
	fields := strings.Fields(schedule)
	if len(fields) != 5 {
		return false
	}
	limits := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	sets := make([]map[int]bool, 5)
	for index, field := range fields {
		values, err := managed.CronFieldValues(field, limits[index][0], limits[index][1])
		if err != nil {
			return false
		}
		sets[index] = values
	}
	if sets[4][7] {
		sets[4][0] = true
	}
	if !sets[0][now.Minute()] || !sets[1][now.Hour()] || !sets[3][int(now.Month())] {
		return false
	}
	dayOfMonth := sets[2][now.Day()]
	dayOfWeek := sets[4][int(now.Weekday())]
	// Standard cron: when both day fields are restricted, either may match.
	if fields[2] != "*" && fields[4] != "*" {
		return dayOfMonth || dayOfWeek
	}
	return dayOfMonth && dayOfWeek
}

// scheduleLoop runs cron jobs and scheduled site backups once per minute.
func (a *agent) scheduleLoop(ctx context.Context) {
	for {
		now := time.Now()
		next := now.Truncate(time.Minute).Add(time.Minute)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		tick := time.Now().Truncate(time.Minute)
		registry, err := a.loadRegistry()
		if err != nil {
			a.logger.Printf("scheduler: %v", err)
			continue
		}
		for _, site := range registry.Sites {
			if site.Suspended {
				continue
			}
			for index, job := range site.Cron {
				if !cronMatches(job.Schedule, tick) {
					continue
				}
				unit := fmt.Sprintf("nusa-cron-%s-%d", site.Name, index)
				if state, _ := run(10*time.Second, "/usr/bin/systemctl", "is-active", unit+".service"); state == "active" || state == "activating" {
					a.logger.Printf("cron %s still running; skipped", unit)
					continue
				}
				output, err := sandbox(site, sandboxOptions{unit: unit, ident: "nusa-cron-" + site.Name, runtime: 30 * time.Minute}, "/bin/sh", "-c", job.Command)
				if err != nil {
					a.logger.Printf("cron %s start failed: %v %s", unit, err, output)
				}
			}
		}
		if tick.Hour() == 3 && tick.Minute() == 15 {
			go a.scheduledBackups(registry, tick)
		}
	}
}

// --- Git ---------------------------------------------------------------------

func (a *agent) setGit(request agentapi.Request) (any, error) {
	var input *managed.GitSource
	if err := decodePayload(request, &input); err != nil {
		return nil, err
	}
	if input != nil {
		input.Repo = strings.TrimSpace(input.Repo)
		input.Branch = strings.TrimSpace(input.Branch)
		if input.Branch == "" {
			input.Branch = "main"
		}
		if !managed.ValidGitSource(*input) {
			return nil, userError("Repositori atau branch tidak valid. Gunakan https://host/owner/repo.git atau git@host:owner/repo.git.")
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	site, _, err := a.updateSite(request.Site, func(site *managed.Site, _ *managed.Registry) error {
		site.Git = input
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"git": site.Git}, nil
}

const gitKeyScript = `set -eu
mkdir -p -m 700 "$HOME/.ssh"
[ -f "$HOME/.ssh/deploy_key" ] || ssh-keygen -q -t ed25519 -N '' -C "nusapanel-deploy" -f "$HOME/.ssh/deploy_key"
cat "$HOME/.ssh/deploy_key.pub"`

func (a *agent) gitKey(request agentapi.Request) (any, error) {
	site, err := a.site(request.Site)
	if err != nil {
		return nil, err
	}
	output, err := sandbox(site, sandboxOptions{ident: "nusa-git-" + site.Name, runtime: time.Minute, wait: true, pipe: true}, "/bin/sh", "-c", gitKeyScript)
	if err != nil {
		a.logger.Printf("git key %s: %v %s", site.Name, err, output)
		return nil, userError("Deploy key gagal dibuat.")
	}
	lines := strings.Split(output, "\n")
	key := strings.TrimSpace(lines[len(lines)-1])
	if !strings.HasPrefix(key, "ssh-ed25519 ") {
		return nil, userError("Deploy key gagal dibaca.")
	}
	return map[string]string{"public_key": key}, nil
}

const gitDeployScript = `set -eu
mkdir -p -m 700 "$HOME/.ssh"
export GIT_TERMINAL_PROMPT=0
export GIT_SSH_COMMAND="ssh -i $HOME/.ssh/deploy_key -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=$HOME/.ssh/known_hosts"
cd "$3"
[ -d .git ] || git init -q
git remote remove origin 2>/dev/null || true
git remote add origin "$1"
git fetch --depth 1 --no-tags origin "$2"
git reset -q --hard FETCH_HEAD
git log -1 --format='Commit %h: %s (%an, %ar)'`

func (a *agent) gitDeploy(request agentapi.Request) (any, error) {
	site, err := a.site(request.Site)
	if err != nil {
		return nil, err
	}
	if site.Git == nil {
		return nil, userError("Atur repositori Git terlebih dahulu.")
	}
	target := managed.PublicDir(site.Name)
	if site.Git.Dir != "" {
		target = filepath.Join(target, site.Git.Dir)
		if _, _, err := a.runWorker(site, workerRequest{Request: agentapi.Request{Op: "files.mkdir", Actor: request.Actor, Path: "public/" + site.Git.Dir}, Account: site.Name}, nil); err != nil && !strings.Contains(err.Error(), "Nama sudah dipakai") {
			return nil, err
		}
	}
	output, err := sandbox(site, sandboxOptions{ident: "nusa-git-" + site.Name, runtime: 10 * time.Minute, wait: true, pipe: true, memoryMB: 1024},
		"/bin/sh", "-c", gitDeployScript, "sh", site.Git.Repo, site.Git.Branch, target)
	for _, line := range strings.Split(output, "\n") {
		a.logger.Printf("git deploy %s: %s", site.Name, line)
	}
	if err != nil {
		return map[string]any{"ok": false, "output": output}, userError("Deploy Git gagal: %s", lastLine(output))
	}
	return map[string]any{"ok": true, "output": output}, nil
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	line := lines[len(lines)-1]
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

// --- Per-site backups ---------------------------------------------------------

// archiveSite writes the site's files and database dump to dir and returns the
// archive path.
func archiveSite(site managed.Site, dir string) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	work, err := os.MkdirTemp(dir, ".work-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	if site.Database != "" {
		dump, err := os.OpenFile(filepath.Join(work, "database.sql"), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if err != nil {
			return "", err
		}
		command := exec.Command("/usr/bin/mariadb-dump", "--no-defaults", "--protocol=socket", "--user=root",
			"--single-transaction", "--routines", "--triggers", site.Database)
		command.Stdout = dump
		command.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
		dumpErr := command.Run()
		dump.Close()
		if dumpErr != nil {
			return "", fmt.Errorf("dump database: %w", dumpErr)
		}
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	archive := filepath.Join(dir, fmt.Sprintf("%s-%s-%s.tar.gz", site.Domain, site.Name, stamp))
	if _, err := run(60*time.Minute, "/usr/bin/tar", "--create", "--gzip", "--file", archive, "--acls",
		"-C", managed.SitesRoot, site.Name, "-C", work, "."); err != nil {
		os.Remove(archive)
		return "", fmt.Errorf("archive site: %w", err)
	}
	return archive, os.Chmod(archive, 0600)
}

type siteBackup struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
}

func listSiteBackups(site managed.Site) ([]siteBackup, error) {
	entries, err := os.ReadDir(filepath.Join(siteBackupDir, site.Name))
	if errors.Is(err, os.ErrNotExist) {
		return []siteBackup{}, nil
	}
	if err != nil {
		return nil, err
	}
	backups := []siteBackup{}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".tar.gz") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		backups = append(backups, siteBackup{Name: entry.Name(), Size: info.Size(), Created: info.ModTime().UTC()})
	}
	sort.Slice(backups, func(i, j int) bool { return backups[i].Created.After(backups[j].Created) })
	return backups, nil
}

func pruneSiteBackups(site managed.Site, keep int) {
	backups, err := listSiteBackups(site)
	if err != nil {
		return
	}
	for index := keep; index < len(backups); index++ {
		os.Remove(filepath.Join(siteBackupDir, site.Name, backups[index].Name))
	}
}

func backupKeep(site managed.Site) int {
	if site.Backup != nil {
		return site.Backup.Keep
	}
	return 3
}

func (a *agent) backupNow(site managed.Site) (siteBackup, error) {
	if err := checkManagedStorage(); err != nil {
		return siteBackup{}, err
	}
	archive, err := archiveSite(site, filepath.Join(siteBackupDir, site.Name))
	if err != nil {
		return siteBackup{}, err
	}
	pruneSiteBackups(site, backupKeep(site))
	info, err := os.Stat(archive)
	if err != nil {
		return siteBackup{}, err
	}
	return siteBackup{Name: filepath.Base(archive), Size: info.Size(), Created: info.ModTime().UTC()}, nil
}

func (a *agent) scheduledBackups(registry managed.Registry, now time.Time) {
	for _, site := range registry.Sites {
		if site.Backup == nil || site.Backup.Schedule == "weekly" && now.Weekday() != time.Sunday {
			continue
		}
		a.mu.Lock()
		current, err := a.site(site.Name)
		if err == nil {
			_, err = a.backupNow(current)
		}
		a.mu.Unlock()
		a.logger.Printf("op=backup.scheduled site=%q outcome=%v", site.Name, err)
	}
}

var backupNamePattern = regexp.MustCompile(`^[a-z0-9.-]+-nusa-s-[a-z0-9]+-[0-9]{8}T[0-9]{6}Z\.tar\.gz$`)

func backupPath(site managed.Site, name string) (string, error) {
	if !backupNamePattern.MatchString(name) || !strings.Contains(name, "-"+site.Name+"-") {
		return "", userError("Nama backup tidak valid.")
	}
	path := filepath.Join(siteBackupDir, site.Name, name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", userError("Backup tidak ditemukan.")
	}
	return path, nil
}

func (a *agent) siteBackups(request agentapi.Request) (any, *sizedStream, error) {
	site, err := a.site(request.Site)
	if err != nil {
		return nil, nil, err
	}
	switch request.Op {
	case "backup.list":
		backups, err := listSiteBackups(site)
		return map[string]any{"backups": backups, "policy": site.Backup, "keep": backupKeep(site)}, nil, err
	case "backup.get":
		path, err := backupPath(site, request.Path)
		if err != nil {
			return nil, nil, err
		}
		file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW, 0)
		if err != nil {
			return nil, nil, err
		}
		info, err := file.Stat()
		if err != nil {
			file.Close()
			return nil, nil, err
		}
		return map[string]string{"name": request.Path}, &sizedStream{ReadCloser: file, size: info.Size()}, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch request.Op {
	case "backup.now":
		backup, err := a.backupNow(site)
		return backup, nil, err
	case "backup.delete":
		path, err := backupPath(site, request.Path)
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, os.Remove(path)
	case "backup.set":
		var input *managed.BackupPolicy
		if err := decodePayload(request, &input); err != nil {
			return nil, nil, err
		}
		if input != nil && (input.Schedule != "daily" && input.Schedule != "weekly" || input.Keep < 1 || input.Keep > 7) {
			return nil, nil, userError("Jadwal harus harian atau mingguan dan simpan 1-7 backup.")
		}
		updated, _, err := a.updateSite(site.Name, func(site *managed.Site, _ *managed.Registry) error {
			site.Backup = input
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
		pruneSiteBackups(updated, backupKeep(updated))
		return map[string]any{"policy": updated.Backup}, nil, nil
	case "backup.restore":
		path, err := backupPath(site, request.Path)
		if err != nil {
			return nil, nil, err
		}
		result, err := a.restoreFromArchive(site, path, request.RestoreFiles, request.RestoreDatabase)
		return result, nil, err
	}
	return nil, nil, userError("Operasi tidak dikenal.")
}

// --- Server: processes and services ------------------------------------------

type processInfo struct {
	PID     int     `json:"pid"`
	User    string  `json:"user"`
	CPU     float64 `json:"cpu"`
	Memory  float64 `json:"memory"`
	RSSKB   int64   `json:"rss_kb"`
	Elapsed string  `json:"elapsed"`
	Command string  `json:"command"`
}

func (a *agent) processes(agentapi.Request) (any, error) {
	output, err := run(20*time.Second, "/usr/bin/ps", "-eo", "pid=,user:32=,pcpu=,pmem=,rss=,etime=,comm=", "--sort=-pcpu")
	if err != nil {
		return nil, err
	}
	list := []processInfo{}
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() && len(list) < 40 {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 7 {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		cpu, _ := strconv.ParseFloat(fields[2], 64)
		memory, _ := strconv.ParseFloat(fields[3], 64)
		rss, _ := strconv.ParseInt(fields[4], 10, 64)
		list = append(list, processInfo{PID: pid, User: fields[1], CPU: cpu, Memory: memory, RSSKB: rss, Elapsed: fields[5], Command: strings.Join(fields[6:], " ")})
	}
	return map[string]any{"processes": list}, nil
}

// controllableServices maps units shown in the panel to the actions allowed.
// The web server, agent, and WireGuard are deliberately read-only.
var controllableServices = map[string][]string{
	"nusaweb.service":             nil,
	"nusapanel-agent.service":     nil,
	"wg-quick@wg0.service":        nil,
	"mariadb.service":             {"start", "stop", "restart"},
	"php8.3-fpm.service":          {"start", "stop", "restart"},
	"cron.service":                {"start", "stop", "restart"},
	"fail2ban.service":            {"start", "stop", "restart"},
	"ssh.service":                 {"restart"},
	"nusapanel-backup.timer":      {"start", "stop"},
	"certbot.timer":               {"start", "stop"},
	"nusapanel-health.timer":      {"start", "stop"},
	"unattended-upgrades.service": {"start", "stop", "restart"},
}

type serviceInfo struct {
	Unit        string   `json:"unit"`
	Description string   `json:"description"`
	Active      string   `json:"active"`
	Sub         string   `json:"sub"`
	Enabled     string   `json:"enabled"`
	Actions     []string `json:"actions"`
}

func (a *agent) services(request agentapi.Request) (any, error) {
	if request.Op == "server.service" {
		var input struct {
			Unit   string `json:"unit"`
			Action string `json:"action"`
		}
		if err := decodePayload(request, &input); err != nil {
			return nil, err
		}
		allowed := false
		for _, action := range controllableServices[input.Unit] {
			allowed = allowed || action == input.Action
		}
		if !allowed {
			return nil, userError("Aksi tidak diizinkan untuk layanan ini.")
		}
		if err := systemctl(input.Action, input.Unit); err != nil {
			a.logger.Printf("service %s %s: %v", input.Action, input.Unit, err)
			return nil, userError("Layanan gagal di-%s. Periksa journalctl -u %s.", input.Action, input.Unit)
		}
	}
	units := make([]string, 0, len(controllableServices))
	for unit := range controllableServices {
		units = append(units, unit)
	}
	sort.Strings(units)
	list := []serviceInfo{}
	for _, unit := range units {
		output, err := run(10*time.Second, "/usr/bin/systemctl", "show", "--property=LoadState,ActiveState,SubState,UnitFileState,Description", unit)
		if err != nil {
			continue
		}
		values := map[string]string{}
		for _, line := range strings.Split(output, "\n") {
			if key, value, ok := strings.Cut(line, "="); ok {
				values[key] = value
			}
		}
		if values["LoadState"] != "loaded" {
			continue
		}
		actions := controllableServices[unit]
		if actions == nil {
			actions = []string{}
		}
		list = append(list, serviceInfo{Unit: unit, Description: values["Description"], Active: values["ActiveState"], Sub: values["SubState"], Enabled: values["UnitFileState"], Actions: actions})
	}
	pools, _ := run(10*time.Second, "/usr/bin/systemctl", "list-units", "--no-legend", "--plain", "--state=active", "nusapanel-fpm@*")
	activePools := 0
	for _, line := range strings.Split(pools, "\n") {
		if strings.TrimSpace(line) != "" {
			activePools++
		}
	}
	return map[string]any{"services": list, "active_php_pools": activePools}, nil
}

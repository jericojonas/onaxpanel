//go:build linux

package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"nusapanel/internal/agentapi"
	"nusapanel/internal/managed"
)

// --- Per-site PHP settings -----------------------------------------------------

var (
	phpExtensionCache   = map[string][]string{}
	phpExtensionCacheMu sync.Mutex
	phpModuleName       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 _+.-]{0,40}$`)
)

func phpExtensions(version string) []string {
	phpExtensionCacheMu.Lock()
	defer phpExtensionCacheMu.Unlock()
	if cached, ok := phpExtensionCache[version]; ok {
		return cached
	}
	// Use the FPM ini and conf.d so the list matches what websites load.
	output, err := commandOutput(20*time.Second, []string{"PHP_INI_SCAN_DIR=/etc/php/" + version + "/fpm/conf.d"},
		"/usr/bin/php"+version, "-c", "/etc/php/"+version+"/fpm/php.ini", "-m")
	modules := map[string]bool{}
	collect(modules, output)
	list := make([]string, 0, len(modules))
	for name := range modules {
		list = append(list, name)
	}
	sort.Slice(list, func(i, j int) bool { return strings.ToLower(list[i]) < strings.ToLower(list[j]) })
	if err == nil {
		phpExtensionCache[version] = list
	}
	return list
}

// commandOutput returns stdout (max 1 MiB) of a command run with a minimal
// environment plus extra.
func commandOutput(timeout time.Duration, extra []string, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, name, args...)
	command.Env = append([]string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C.UTF-8"}, extra...)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := command.Start(); err != nil {
		return "", err
	}
	data, _ := io.ReadAll(io.LimitReader(stdout, 1<<20))
	io.Copy(io.Discard, stdout)
	return string(data), command.Wait()
}

func collect(modules map[string]bool, output string) {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "[") || !phpModuleName.MatchString(line) {
			continue
		}
		modules[line] = true
	}
}

func (a *agent) phpSettings(request agentapi.Request) (any, error) {
	if request.Op == "site.phpini" {
		var input managed.PHPSettings
		if err := decodePayload(request, &input); err != nil {
			return nil, err
		}
		if err := input.Validate(); err != nil {
			return nil, userError("Pengaturan PHP tidak valid: %s.", err.Error())
		}
		a.mu.Lock()
		previous, err := a.site(request.Site)
		if err != nil {
			a.mu.Unlock()
			return nil, err
		}
		if !previous.PHP {
			a.mu.Unlock()
			return nil, userError("Website ini HTML statis, tidak memakai PHP.")
		}
		var stored *managed.PHPSettings
		if input != (managed.PHPSettings{}) {
			stored = &input
		}
		site, registry, err := a.updateSite(previous.Name, func(site *managed.Site, _ *managed.Registry) error {
			site.PHPSettings = stored
			return nil
		})
		if err == nil {
			if err = a.applyPHPRuntime(site, registry.PackageFor(site)); err != nil {
				a.logger.Printf("php settings %s failed: %v", site.Name, err)
				a.updateSite(previous.Name, func(site *managed.Site, _ *managed.Registry) error {
					site.PHPSettings = previous.PHPSettings
					return nil
				})
				if rollbackErr := a.applyPHPRuntime(previous, registry.PackageFor(previous)); rollbackErr != nil {
					a.logger.Printf("php settings rollback %s failed: %v", site.Name, rollbackErr)
				}
				err = userError("Pengaturan PHP gagal diterapkan; pengaturan sebelumnya dipulihkan.")
			}
		}
		a.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	registry, err := a.loadRegistry()
	if err != nil {
		return nil, err
	}
	site, ok := registry.Find(request.Site)
	if !ok {
		return nil, userError("Website tidak ditemukan.")
	}
	plan := registry.PackageFor(site)
	result := map[string]any{
		"php":        site.PHP,
		"version":    site.PHPRelease(),
		"settings":   site.PHPConfig(),
		"effective":  site.PHPConfig().Effective(plan),
		"limits":     map[string]int{"memory_mb": plan.PHPMemoryMB, "upload_mb": plan.UploadMB, "max_execution": managed.DefaultMaxExecution},
		"package":    plan.Name,
		"extensions": []string{},
	}
	if site.PHP {
		result["extensions"] = phpExtensions(site.PHPRelease())
	}
	return result, nil
}

// --- Database deletion ---------------------------------------------------------

func (a *agent) deleteDatabase(request agentapi.Request) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	site, err := a.site(request.Site)
	if err != nil {
		return nil, err
	}
	if site.Database == "" {
		return nil, userError("Website belum memiliki database.")
	}
	if request.Domain != site.Domain {
		return nil, userError("Konfirmasi domain tidak cocok.")
	}
	// Full site backup (files + database dump) before anything is dropped.
	backup, err := a.backupNow(site)
	if err != nil {
		a.logger.Printf("backup before database delete %s: %v", site.Name, err)
		return nil, userError("Backup sebelum hapus gagal dibuat; database tidak dihapus.")
	}
	if err := dropDatabase(site); err != nil {
		return nil, err
	}
	if err := os.Remove(filepath.Join(dbRegistryDir, site.Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if _, _, err := a.updateSite(site.Name, func(site *managed.Site, _ *managed.Registry) error {
		site.Database = ""
		return nil
	}); err != nil {
		return nil, err
	}
	if site.PHP && !site.Suspended {
		if err := systemctl("restart", fpmUnit(site.Name)); err != nil {
			a.logger.Printf("restart pool after database delete %s: %v", site.Name, err)
		}
	}
	return map[string]any{"backup": backup.Name}, nil
}

// --- Server health (SSH, MariaDB, off-site backup) ---------------------------

type sshStatus struct {
	Ports               []string `json:"ports"`
	PermitRootLogin     string   `json:"permit_root_login"`
	PasswordAuth        bool     `json:"password_authentication"`
	KbdInteractiveAuth  bool     `json:"kbd_interactive_authentication"`
	PubkeyAuth          bool     `json:"pubkey_authentication"`
	MaxAuthTries        int      `json:"max_auth_tries"`
	Fail2banActive      bool     `json:"fail2ban_active"`
	Fail2banBanned      int      `json:"fail2ban_banned"`
	Fail2banTotalBanned int      `json:"fail2ban_total_banned"`
	Error               string   `json:"error,omitempty"`
}

var fail2banCount = regexp.MustCompile(`(?m)(Currently|Total) banned:\s+(\d+)`)

func readSSHStatus() sshStatus {
	status := sshStatus{Ports: []string{}}
	output, err := commandOutput(15*time.Second, nil, "/usr/sbin/sshd", "-T", "-C", "user=root,host=localhost,addr=127.0.0.1")
	if err != nil {
		status.Error = "Konfigurasi SSH tidak dapat dibaca."
		return status
	}
	for _, line := range strings.Split(output, "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "port":
			status.Ports = append(status.Ports, value)
		case "permitrootlogin":
			status.PermitRootLogin = value
		case "passwordauthentication":
			status.PasswordAuth = value == "yes"
		case "kbdinteractiveauthentication":
			status.KbdInteractiveAuth = value == "yes"
		case "pubkeyauthentication":
			status.PubkeyAuth = value == "yes"
		case "maxauthtries":
			status.MaxAuthTries, _ = strconv.Atoi(value)
		}
	}
	if output, err := run(15*time.Second, "/usr/bin/fail2ban-client", "status", "sshd"); err == nil {
		status.Fail2banActive = true
		for _, match := range fail2banCount.FindAllStringSubmatch(output, -1) {
			count, _ := strconv.Atoi(match[2])
			if match[1] == "Currently" {
				status.Fail2banBanned = count
			} else {
				status.Fail2banTotalBanned = count
			}
		}
	}
	return status
}

type databaseUsage struct {
	Name   string `json:"name"`
	Site   string `json:"site,omitempty"`
	Domain string `json:"domain,omitempty"`
	Bytes  int64  `json:"bytes"`
	Tables int    `json:"tables"`
}

type mariadbStatus struct {
	Version          string          `json:"version"`
	UptimeSeconds    int64           `json:"uptime_seconds"`
	ThreadsConnected int             `json:"threads_connected"`
	MaxConnections   int             `json:"max_connections"`
	SlowQueries      int64           `json:"slow_queries"`
	Questions        int64           `json:"questions"`
	Databases        []databaseUsage `json:"databases"`
	Error            string          `json:"error,omitempty"`
}

func rootQuery(statement string) ([][]string, error) {
	output, err := commandOutput(30*time.Second, nil, "/usr/bin/mariadb", "--no-defaults", "--protocol=socket", "--user=root",
		"--batch", "--skip-column-names", "--execute", statement)
	if err != nil {
		return nil, err
	}
	rows := [][]string{}
	for _, line := range strings.Split(strings.TrimRight(output, "\n"), "\n") {
		if line != "" {
			rows = append(rows, strings.Split(line, "\t"))
		}
	}
	return rows, nil
}

func readMariaDBStatus(registry managed.Registry) mariadbStatus {
	status := mariadbStatus{Databases: []databaseUsage{}}
	rows, err := rootQuery("SELECT VERSION(), @@max_connections")
	if err != nil || len(rows) == 0 || len(rows[0]) < 2 {
		status.Error = "MariaDB tidak dapat dihubungi."
		return status
	}
	status.Version = rows[0][0]
	status.MaxConnections, _ = strconv.Atoi(rows[0][1])
	if rows, err := rootQuery("SHOW GLOBAL STATUS WHERE Variable_name IN ('Uptime','Threads_connected','Slow_queries','Questions')"); err == nil {
		for _, row := range rows {
			if len(row) < 2 {
				continue
			}
			value, _ := strconv.ParseInt(row[1], 10, 64)
			switch row[0] {
			case "Uptime":
				status.UptimeSeconds = value
			case "Threads_connected":
				status.ThreadsConnected = int(value)
			case "Slow_queries":
				status.SlowQueries = value
			case "Questions":
				status.Questions = value
			}
		}
	}
	owners := map[string]managed.Site{}
	for _, site := range registry.Sites {
		if site.Database != "" {
			owners[site.Database] = site
		}
	}
	rows, err = rootQuery("SELECT s.SCHEMA_NAME, COALESCE(SUM(t.DATA_LENGTH + t.INDEX_LENGTH), 0), COUNT(t.TABLE_NAME) " +
		"FROM information_schema.SCHEMATA s LEFT JOIN information_schema.TABLES t ON t.TABLE_SCHEMA = s.SCHEMA_NAME " +
		"WHERE s.SCHEMA_NAME NOT IN ('mysql','information_schema','performance_schema','sys') GROUP BY s.SCHEMA_NAME")
	if err == nil {
		for _, row := range rows {
			if len(row) < 3 {
				continue
			}
			size, _ := strconv.ParseInt(row[1], 10, 64)
			tables, _ := strconv.Atoi(row[2])
			usage := databaseUsage{Name: row[0], Bytes: size, Tables: tables}
			if site, ok := owners[row[0]]; ok {
				usage.Site, usage.Domain = site.Name, site.Domain
			}
			status.Databases = append(status.Databases, usage)
		}
		sort.Slice(status.Databases, func(i, j int) bool { return status.Databases[i].Bytes > status.Databases[j].Bytes })
	}
	return status
}

type offsiteStatus struct {
	Configured  bool       `json:"configured"`
	Provider    string     `json:"provider"`
	Region      string     `json:"region,omitempty"`
	LastSuccess *time.Time `json:"last_success,omitempty"`
	NextRun     string     `json:"next_run,omitempty"`
}

func readOffsiteStatus() offsiteStatus {
	status := offsiteStatus{Provider: "restic"}
	repository := os.Getenv("RESTIC_REPOSITORY")
	status.Configured = repository != ""
	if parsed, err := url.Parse(strings.TrimPrefix(repository, "s3:")); err == nil && parsed.Host != "" {
		if region, ok := strings.CutSuffix(parsed.Hostname(), ".digitaloceanspaces.com"); ok {
			status.Provider, status.Region = "DigitalOcean Spaces", region
		} else {
			status.Provider = "S3"
		}
	}
	if info, err := os.Stat("/var/lib/nusapanel-backup/last-success"); err == nil {
		when := info.ModTime().UTC()
		status.LastSuccess = &when
	}
	if output, err := run(10*time.Second, "/usr/bin/systemctl", "show", "--property=NextElapseUSecRealtime", "nusapanel-backup.timer"); err == nil {
		if _, value, ok := strings.Cut(strings.TrimSpace(output), "="); ok {
			status.NextRun = value
		}
	}
	return status
}

type quotaAlert struct {
	Site    string `json:"site"`
	Domain  string `json:"domain"`
	Percent int    `json:"percent"`
}

func (a *agent) serverHealth(request agentapi.Request) (any, error) {
	registry, err := a.loadRegistry()
	if err != nil {
		return nil, err
	}
	result := map[string]any{"offsite": readOffsiteStatus()}
	if request.Action == "full" {
		result["ssh"] = readSSHStatus()
		result["mariadb"] = readMariaDBStatus(registry)
	}
	quota := []quotaAlert{}
	for _, site := range registry.Sites {
		status, err := a.siteStatusFor(site)
		if err != nil || status.LimitBytes <= 0 {
			continue
		}
		percent := int(status.UsedBytes * 100 / status.LimitBytes)
		if status.LimitInodes > 0 {
			if inodes := int(status.UsedInodes * 100 / status.LimitInodes); inodes > percent {
				percent = inodes
			}
		}
		if percent >= 85 {
			quota = append(quota, quotaAlert{Site: site.Name, Domain: site.Domain, Percent: percent})
		}
	}
	result["quota"] = quota
	return result, nil
}

// --- Server logs ---------------------------------------------------------------

var journalUnits = map[string]string{
	"web":      "nusaweb.service",
	"agent":    "nusapanel-agent.service",
	"mariadb":  "mariadb.service",
	"backup":   "nusapanel-backup.service",
	"ssh":      "ssh.service",
	"fail2ban": "fail2ban.service",
	"health":   "nusapanel-health.service",
}

func (a *agent) serverJournal(request agentapi.Request) (any, error) {
	unit, ok := journalUnits[request.Action]
	if !ok {
		return nil, userError("Jenis log tidak dikenal.")
	}
	output, err := commandOutput(30*time.Second, nil, "/usr/bin/journalctl", "--no-pager", "--quiet", "-o", "short-iso", "-n", "300", "-u", unit)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(output, "-- No entries --") {
		output = ""
	}
	var lines []string
	scanner := bufio.NewScanner(strings.NewReader(strings.ToValidUTF8(output, "?")))
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return map[string]string{"text": strings.Join(lines, "\n")}, nil
}

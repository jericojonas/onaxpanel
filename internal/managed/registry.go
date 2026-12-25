// Package managed describes panel-provisioned websites shared by the web
// server, the panel, and the privileged agent.
package managed

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	DefaultRegistry    = "/etc/nusapanel/sites.json"
	DefaultACMEWebroot = "/var/lib/nusapanel-acme"
	DefaultAgentSocket = "/run/nusapanel-agent/agent.sock"
	SitesRoot          = "/srv/nusapanel/sites/managed"
	FPMRuntimeRoot     = "/run/nusapanel-fpm"
	TLSRoot            = "/etc/nusapanel/tls/managed"
	MaxSites           = 200
	maxRegistryBytes   = 1 << 20
)

type Site struct {
	Name          string    `json:"name"`
	Domain        string    `json:"domain"`
	Aliases       []string  `json:"aliases"`
	UID           uint32    `json:"uid"`
	PHP           bool      `json:"php"`
	HTTPSRedirect bool      `json:"https_redirect"`
	CertFile      string    `json:"cert_file,omitempty"`
	KeyFile       string    `json:"key_file,omitempty"`
	CertExpires   time.Time `json:"cert_expires,omitempty"`
	Database      string    `json:"database,omitempty"`
	SFTPKey       string    `json:"sftp_key_fingerprint,omitempty"`
	CreatedAt     time.Time `json:"created_at"`

	Suspended       bool          `json:"suspended,omitempty"`
	PHPVersion      string        `json:"php_version,omitempty"`
	Package         string        `json:"package,omitempty"`
	Subdomains      []Subdomain   `json:"subdomains,omitempty"`
	Redirects       []Redirect    `json:"redirects,omitempty"`
	FrontController bool          `json:"front_controller,omitempty"`
	Cron            []CronJob     `json:"cron,omitempty"`
	Backup          *BackupPolicy `json:"backup,omitempty"`
	Git             *GitSource    `json:"git,omitempty"`
	PHPSettings     *PHPSettings  `json:"php_settings,omitempty"`
}

// PHPSettings are per-site php.ini overrides. Zero values mean "use the
// package default"; memory and upload are additionally capped by the package.
type PHPSettings struct {
	MemoryMB      int  `json:"memory_mb,omitempty"`
	UploadMB      int  `json:"upload_mb,omitempty"`
	MaxExecution  int  `json:"max_execution,omitempty"`
	DisplayErrors bool `json:"display_errors,omitempty"`
}

// DefaultMaxExecution matches the web server FastCGI deadline (65s).
const DefaultMaxExecution = 60

func (p PHPSettings) Validate() error {
	switch {
	case p.MemoryMB != 0 && (p.MemoryMB < 32 || p.MemoryMB > 2048):
		return errors.New("memory_limit harus 32 - 2048 MB")
	case p.UploadMB != 0 && (p.UploadMB < 1 || p.UploadMB > 64):
		return errors.New("batas unggah harus 1 - 64 MB")
	case p.MaxExecution != 0 && (p.MaxExecution < 10 || p.MaxExecution > DefaultMaxExecution):
		return errors.New("max_execution_time harus 10 - 60 detik")
	}
	return nil
}

// Effective returns the values applied to the pool for plan.
func (p PHPSettings) Effective(plan Package) PHPSettings {
	out := PHPSettings{MemoryMB: plan.PHPMemoryMB, UploadMB: plan.UploadMB, MaxExecution: DefaultMaxExecution, DisplayErrors: p.DisplayErrors}
	if p.MemoryMB > 0 && p.MemoryMB < out.MemoryMB {
		out.MemoryMB = p.MemoryMB
	}
	if p.UploadMB > 0 && p.UploadMB < out.UploadMB {
		out.UploadMB = p.UploadMB
	}
	if p.MaxExecution > 0 {
		out.MaxExecution = p.MaxExecution
	}
	return out
}

// PHPConfig returns the site's overrides (never nil).
func (s Site) PHPConfig() PHPSettings {
	if s.PHPSettings == nil {
		return PHPSettings{}
	}
	return *s.PHPSettings
}

// Subdomain serves Host from a first-level directory inside public.
type Subdomain struct {
	Host string `json:"host"`
	Dir  string `json:"dir"`
}

// Redirect sends requests for From (exact path, or path prefix when Prefix is
// set) to To with the given HTTP status code.
type Redirect struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Code   int    `json:"code"`
	Prefix bool   `json:"prefix,omitempty"`
}

type CronJob struct {
	Schedule string `json:"schedule"`
	Command  string `json:"command"`
}

type BackupPolicy struct {
	Schedule string `json:"schedule"`
	Keep     int    `json:"keep"`
}

// GitSource deploys Branch of Repo into public (or public/Dir).
type GitSource struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	Dir    string `json:"dir,omitempty"`
}

// Package is a named resource plan applied to a site.
type Package struct {
	Name        string `json:"name"`
	DiskMB      int    `json:"disk_mb"`
	Inodes      int    `json:"inodes"`
	PHPMemoryMB int    `json:"php_memory_mb"`
	Workers     int    `json:"workers"`
	UploadMB    int    `json:"upload_mb"`
}

const (
	DefaultPHPVersion = "8.3"
	DefaultPackage    = "default"
	MaxSubdomains     = 20
	MaxRedirects      = 50
	MaxCronJobs       = 10
	MaxPackages       = 20
)

// BuiltinPackage matches the limits used before packages existed.
var BuiltinPackage = Package{Name: DefaultPackage, DiskMB: 512, Inodes: 50000, PHPMemoryMB: 256, Workers: 6, UploadMB: 64}

type Registry struct {
	Version  int       `json:"version"`
	Sites    []Site    `json:"sites"`
	Packages []Package `json:"packages,omitempty"`
}

var (
	accountPattern  = regexp.MustCompile(`^nusa-s-[a-z0-9]{6,16}$`)
	labelPattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	databasePattern = regexp.MustCompile(`^n[0-9a-f]{2,60}$`)
	phpVersion      = regexp.MustCompile(`^[78]\.[0-9]$`)
	dirPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	packagePattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}$`)
	branchPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)
	httpsRepo       = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(:[0-9]{1,5})?/[A-Za-z0-9._~/%-]+$`)
	sshRepo         = regexp.MustCompile(`^(ssh://)?git@[A-Za-z0-9.-]+[:/][A-Za-z0-9._~/-]+$`)
)

func ValidPHPVersion(version string) bool { return version == "" || phpVersion.MatchString(version) }
func ValidSubdir(dir string) bool         { return dirPattern.MatchString(dir) }

// PHPRelease returns the effective PHP version.
func (s Site) PHPRelease() string {
	if s.PHPVersion == "" {
		return DefaultPHPVersion
	}
	return s.PHPVersion
}

// AllHosts lists every host routed to the site, including subdomains.
func (s Site) AllHosts() []string {
	hosts := s.Hosts()
	for _, sub := range s.Subdomains {
		hosts = append(hosts, sub.Host)
	}
	return hosts
}

// PackageFor returns the plan for a site, falling back to the built-in plan.
func (r Registry) PackageFor(site Site) Package {
	for _, plan := range r.Packages {
		if plan.Name == site.Package {
			return plan
		}
	}
	return BuiltinPackage
}

func (p Package) Validate() error {
	switch {
	case !packagePattern.MatchString(p.Name):
		return errors.New("nama paket tidak valid")
	case p.DiskMB < 100 || p.DiskMB > 1<<20:
		return errors.New("disk paket harus 100 MB - 1 TB")
	case p.Inodes < 1000 || p.Inodes > 10_000_000:
		return errors.New("jumlah file paket harus 1.000 - 10.000.000")
	case p.PHPMemoryMB < 64 || p.PHPMemoryMB > 2048:
		return errors.New("memori PHP paket harus 64 - 2048 MB")
	case p.Workers < 1 || p.Workers > 50:
		return errors.New("worker PHP paket harus 1 - 50")
	case p.UploadMB < 1 || p.UploadMB > 64:
		return errors.New("batas unggah paket harus 1 - 64 MB")
	}
	return nil
}

func validURLPath(value string) bool {
	if !strings.HasPrefix(value, "/") || len(value) > 512 {
		return false
	}
	for _, character := range value {
		if character <= ' ' || character == 0x7f || character == '\\' {
			return false
		}
	}
	return true
}

func validRedirectTarget(value string) bool {
	if validURLPath(value) && !strings.HasPrefix(value, "//") {
		return true
	}
	if len(value) > 1024 || !(strings.HasPrefix(value, "https://") || strings.HasPrefix(value, "http://")) {
		return false
	}
	for _, character := range value {
		if character <= ' ' || character == 0x7f {
			return false
		}
	}
	return true
}

var cronShortcuts = map[string]bool{"@hourly": true, "@daily": true, "@weekly": true, "@monthly": true}

// ValidCronSchedule accepts five numeric cron fields (with *, lists, ranges,
// and steps) or @hourly/@daily/@weekly/@monthly.
func ValidCronSchedule(schedule string) bool {
	if cronShortcuts[schedule] {
		return true
	}
	fields := strings.Fields(schedule)
	if len(fields) != 5 || strings.Join(fields, " ") != schedule {
		return false
	}
	limits := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	for index, field := range fields {
		if _, err := CronFieldValues(field, limits[index][0], limits[index][1]); err != nil {
			return false
		}
	}
	return true
}

// CronFieldValues expands one cron field into the set of allowed values.
func CronFieldValues(field string, low, high int) (map[int]bool, error) {
	values := map[int]bool{}
	for _, part := range strings.Split(field, ",") {
		step := 1
		if base, stepText, ok := strings.Cut(part, "/"); ok {
			parsed, err := strconv.Atoi(stepText)
			if err != nil || parsed < 1 || parsed > high {
				return nil, errors.New("invalid step")
			}
			step, part = parsed, base
		}
		start, end := low, high
		if part != "*" {
			from, to, isRange := strings.Cut(part, "-")
			first, err := strconv.Atoi(from)
			if err != nil {
				return nil, errors.New("invalid value")
			}
			start, end = first, first
			if isRange {
				if end, err = strconv.Atoi(to); err != nil {
					return nil, errors.New("invalid range")
				}
			} else if step > 1 {
				end = high
			}
		}
		if start < low || end > high || start > end {
			return nil, errors.New("out of range")
		}
		for value := start; value <= end; value += step {
			values[value] = true
		}
	}
	return values, nil
}

func ValidCronCommand(command string) bool {
	if strings.TrimSpace(command) == "" || len(command) > 512 || !utf8.ValidString(command) {
		return false
	}
	for _, character := range command {
		if character == '\n' || character == '\r' || character == 0 {
			return false
		}
	}
	return true
}

func ValidGitSource(source GitSource) bool {
	repoOK := len(source.Repo) <= 300 && (httpsRepo.MatchString(source.Repo) || sshRepo.MatchString(source.Repo))
	return repoOK && !strings.Contains(source.Repo, "..") && branchPattern.MatchString(source.Branch) &&
		!strings.Contains(source.Branch, "..") && (source.Dir == "" || ValidSubdir(source.Dir))
}

// UsesSSH reports whether the repository needs the site deploy key.
func (g GitSource) UsesSSH() bool { return !strings.HasPrefix(g.Repo, "https://") }

func ValidAccount(name string) bool {
	return accountPattern.MatchString(name)
}

func ValidDatabase(name string) bool {
	return databasePattern.MatchString(name)
}

// NormalizeDomain lowercases a fully qualified host name and rejects
// wildcards, IP addresses, and malformed labels.
func NormalizeDomain(domain string) (string, error) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if domain == "" || len(domain) > 253 || net.ParseIP(domain) != nil {
		return "", errors.New("domain tidak valid")
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return "", errors.New("domain harus memiliki minimal dua label")
	}
	for _, label := range labels {
		if !labelPattern.MatchString(label) {
			return "", errors.New("domain tidak valid")
		}
	}
	if strings.Trim(labels[len(labels)-1], "0123456789") == "" {
		return "", errors.New("domain tidak valid")
	}
	return domain, nil
}

func (s Site) Hosts() []string {
	return append([]string{s.Domain}, s.Aliases...)
}

func HomeDir(name string) string   { return filepath.Join(SitesRoot, name) }
func PublicDir(name string) string { return filepath.Join(SitesRoot, name, "public") }
func FPMSocket(name string) string { return filepath.Join(FPMRuntimeRoot, name, "fpm.sock") }

func (r Registry) Find(name string) (Site, bool) {
	for _, site := range r.Sites {
		if site.Name == name {
			return site, true
		}
	}
	return Site{}, false
}

func (r Registry) Validate() error {
	if r.Version != 1 {
		return errors.New("unsupported registry version")
	}
	if len(r.Sites) > MaxSites {
		return errors.New("too many managed sites")
	}
	if len(r.Packages) > MaxPackages {
		return errors.New("too many packages")
	}
	packages := map[string]bool{}
	for _, plan := range r.Packages {
		if err := plan.Validate(); err != nil || plan.Name == DefaultPackage || packages[plan.Name] {
			return fmt.Errorf("invalid or duplicate package %q", plan.Name)
		}
		packages[plan.Name] = true
	}
	names := map[string]bool{}
	uids := map[uint32]bool{}
	hosts := map[string]bool{}
	for _, site := range r.Sites {
		if !ValidAccount(site.Name) || names[site.Name] {
			return fmt.Errorf("invalid or duplicate site name %q", site.Name)
		}
		names[site.Name] = true
		if site.UID < 1000 || uids[site.UID] {
			return fmt.Errorf("invalid or duplicate UID for %s", site.Name)
		}
		uids[site.UID] = true
		if site.Database != "" && !ValidDatabase(site.Database) {
			return fmt.Errorf("invalid database for %s", site.Name)
		}
		if (site.CertFile == "") != (site.KeyFile == "") {
			return fmt.Errorf("incomplete certificate for %s", site.Name)
		}
		if site.HTTPSRedirect && site.CertFile == "" {
			return fmt.Errorf("HTTPS redirect without certificate for %s", site.Name)
		}
		for _, file := range []string{site.CertFile, site.KeyFile} {
			if file != "" && filepath.Dir(filepath.Dir(file)) != TLSRoot {
				return fmt.Errorf("certificate path outside managed TLS root for %s", site.Name)
			}
		}
		if len(site.Aliases) > 8 {
			return fmt.Errorf("too many aliases for %s", site.Name)
		}
		if len(site.Subdomains) > MaxSubdomains {
			return fmt.Errorf("too many subdomains for %s", site.Name)
		}
		for _, host := range site.AllHosts() {
			normalized, err := NormalizeDomain(host)
			if err != nil || normalized != host || hosts[host] {
				return fmt.Errorf("invalid or duplicate host %q", host)
			}
			hosts[host] = true
		}
		if err := site.validateFeatures(packages); err != nil {
			return fmt.Errorf("%s: %w", site.Name, err)
		}
	}
	return nil
}

func (s Site) validateFeatures(packages map[string]bool) error {
	if !ValidPHPVersion(s.PHPVersion) {
		return errors.New("invalid PHP version")
	}
	if s.Package != "" && s.Package != DefaultPackage && !packages[s.Package] {
		return errors.New("unknown package")
	}
	for _, sub := range s.Subdomains {
		if !ValidSubdir(sub.Dir) {
			return fmt.Errorf("invalid subdomain directory %q", sub.Dir)
		}
	}
	if len(s.Redirects) > MaxRedirects {
		return errors.New("too many redirects")
	}
	for _, redirect := range s.Redirects {
		if !validURLPath(redirect.From) || !validRedirectTarget(redirect.To) {
			return errors.New("invalid redirect")
		}
		switch redirect.Code {
		case 301, 302, 307, 308:
		default:
			return errors.New("invalid redirect status")
		}
	}
	if len(s.Cron) > MaxCronJobs {
		return errors.New("too many cron jobs")
	}
	for _, job := range s.Cron {
		if !ValidCronSchedule(job.Schedule) || !ValidCronCommand(job.Command) {
			return errors.New("invalid cron job")
		}
	}
	if s.Backup != nil && (s.Backup.Schedule != "daily" && s.Backup.Schedule != "weekly" || s.Backup.Keep < 1 || s.Backup.Keep > 7) {
		return errors.New("invalid backup policy")
	}
	if s.Git != nil && !ValidGitSource(*s.Git) {
		return errors.New("invalid git source")
	}
	if s.PHPSettings != nil {
		if err := s.PHPSettings.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Load reads the registry. A missing file is an empty registry.
func Load(path string) (Registry, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return Registry{Version: 1}, nil
	}
	if err != nil {
		return Registry{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return Registry{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() > maxRegistryBytes {
		return Registry{}, errors.New("registry must be a regular file that is not group or world writable")
	}
	var registry Registry
	decoder := json.NewDecoder(io.LimitReader(file, maxRegistryBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&registry); err != nil {
		return Registry{}, fmt.Errorf("decode registry: %w", err)
	}
	if err := registry.Validate(); err != nil {
		return Registry{}, err
	}
	return registry, nil
}

// Save atomically replaces the registry with mode 0640 owned by root and gid.
func Save(path string, registry Registry, gid int) error {
	registry.Version = 1
	sort.Slice(registry.Sites, func(i, j int) bool { return registry.Sites[i].Domain < registry.Sites[j].Domain })
	if err := registry.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".sites-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if err := temp.Chmod(0640); err != nil {
		temp.Close()
		return err
	}
	if gid >= 0 {
		if err := temp.Chown(0, gid); err != nil {
			temp.Close()
			return err
		}
	}
	if _, err := temp.Write(append(data, '\n')); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

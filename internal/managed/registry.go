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
	"strings"
	"time"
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
}

type Registry struct {
	Version int    `json:"version"`
	Sites   []Site `json:"sites"`
}

var (
	accountPattern  = regexp.MustCompile(`^nusa-s-[a-z0-9]{6,16}$`)
	labelPattern    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	databasePattern = regexp.MustCompile(`^n[0-9a-f]{2,60}$`)
)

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
		for _, host := range site.Hosts() {
			normalized, err := NormalizeDomain(host)
			if err != nil || normalized != host || hosts[host] {
				return fmt.Errorf("invalid or duplicate host %q", host)
			}
			hosts[host] = true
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

package webserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
)

const defaultMaxRequestBodyBytes int64 = 64 << 20

type Config struct {
	Listen              string  `json:"listen"`
	MaxRequestBodyBytes int64   `json:"max_request_body_bytes"`
	Sites               []Site  `json:"sites"`
	TLS                 TLS     `json:"tls"`
	Panel               Panel   `json:"panel"`
	Managed             Managed `json:"managed"`
}

// Managed configures panel-provisioned sites loaded from a registry at runtime.
type Managed struct {
	Registry    string `json:"registry"`
	ACMEWebroot string `json:"acme_webroot"`
	AgentSocket string `json:"agent_socket"`
}

type Site struct {
	Hosts         []string `json:"hosts"`
	Root          string   `json:"root"`
	PHPFpmSocket  string   `json:"php_fpm_socket"`
	PHPFpmPeerUID *uint32  `json:"php_fpm_peer_uid"`
	PHPFpmRoot    string   `json:"php_fpm_root"`
	HTTPSRedirect bool     `json:"https_redirect"`
	ConfinedFiles bool     `json:"confined_files"`

	// Runtime-only fields set for panel-managed sites.
	Name            string     `json:"-"`
	Suspended       bool       `json:"-"`
	Redirects       []Redirect `json:"-"`
	FrontController bool       `json:"-"`
}

// Redirect sends From (an exact path, or a path prefix when Prefix is set) to
// To with the given status code.
type Redirect struct {
	From   string
	To     string
	Code   int
	Prefix bool
}

type TLS struct {
	Listen                 string           `json:"listen"`
	CertFile               string           `json:"cert_file"`
	KeyFile                string           `json:"key_file"`
	AdditionalCertificates []TLSCertificate `json:"additional_certificates"`
}

type TLSCertificate struct {
	CertFile string `json:"cert_file"`
	KeyFile  string `json:"key_file"`
}

type Panel struct {
	Host                string   `json:"host"`
	Username            string   `json:"username"`
	PasswordHashFile    string   `json:"password_hash_file"`
	InitialPasswordFile string   `json:"initial_password_file"`
	MFAStateFile        string   `json:"mfa_state_file"`
	DataRoot            string   `json:"data_root"`
	AdminAllowedIPs     []string `json:"admin_allowed_ips"`
	ServiceManagement   bool     `json:"service_management"`
	DNSCredentialsDir   string   `json:"dns_credentials_dir"`
}

func LoadConfig(path string) (Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("open config: %w", err)
	}
	defer file.Close()

	var config Config
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return Config{}, fmt.Errorf("decode config: expected a single JSON value")
	}
	return config, nil
}

func validateConfig(config Config) (Config, map[string]Site, *Site, error) {
	if strings.TrimSpace(config.Listen) == "" {
		return Config{}, nil, nil, fmt.Errorf("listen address is required")
	}
	tlsConfigured := config.TLS.Listen != "" || config.TLS.CertFile != "" || config.TLS.KeyFile != "" || len(config.TLS.AdditionalCertificates) > 0
	if tlsConfigured {
		if config.TLS.Listen == "" || !filepath.IsAbs(config.TLS.CertFile) || !filepath.IsAbs(config.TLS.KeyFile) {
			return Config{}, nil, nil, fmt.Errorf("TLS listen address, absolute certificate path, and absolute key path are required together")
		}
		for index, certificate := range config.TLS.AdditionalCertificates {
			if !filepath.IsAbs(certificate.CertFile) || !filepath.IsAbs(certificate.KeyFile) {
				return Config{}, nil, nil, fmt.Errorf("additional TLS certificate %d requires absolute certificate and key paths", index)
			}
		}
	}
	if config.MaxRequestBodyBytes == 0 {
		config.MaxRequestBodyBytes = defaultMaxRequestBodyBytes
	}
	if config.MaxRequestBodyBytes < 1 {
		return Config{}, nil, nil, fmt.Errorf("max_request_body_bytes must be positive")
	}
	for _, path := range []string{config.Managed.Registry, config.Managed.ACMEWebroot, config.Managed.AgentSocket} {
		if path != "" && !filepath.IsAbs(path) {
			return Config{}, nil, nil, fmt.Errorf("managed paths must be absolute")
		}
	}
	if len(config.Sites) == 0 {
		return Config{}, nil, nil, fmt.Errorf("at least one site is required")
	}

	hostMap := make(map[string]Site)
	var fallback *Site
	for index, site := range config.Sites {
		if len(site.Hosts) == 0 {
			return Config{}, nil, nil, fmt.Errorf("site %d must declare at least one host", index)
		}
		if !filepath.IsAbs(site.Root) {
			return Config{}, nil, nil, fmt.Errorf("site %d root must be an absolute path", index)
		}
		root, err := filepath.EvalSymlinks(site.Root)
		if err != nil {
			return Config{}, nil, nil, fmt.Errorf("resolve site %d root: %w", index, err)
		}
		info, err := os.Stat(root)
		if err != nil {
			return Config{}, nil, nil, fmt.Errorf("stat site %d root: %w", index, err)
		}
		if !info.IsDir() {
			return Config{}, nil, nil, fmt.Errorf("site %d root is not a directory", index)
		}
		if site.PHPFpmSocket != "" && !filepath.IsAbs(site.PHPFpmSocket) {
			return Config{}, nil, nil, fmt.Errorf("site %d PHP-FPM socket must be an absolute path", index)
		}
		if site.PHPFpmPeerUID != nil {
			if site.PHPFpmSocket == "" || *site.PHPFpmPeerUID == 0 {
				return Config{}, nil, nil, fmt.Errorf("site %d PHP-FPM peer UID requires a socket and a non-root UID", index)
			}
			if err := checkPeerUIDSupport(); err != nil {
				return Config{}, nil, nil, fmt.Errorf("site %d PHP-FPM peer UID: %w", index, err)
			}
		}
		if site.PHPFpmRoot != "" && (!site.ConfinedFiles || site.PHPFpmSocket == "" || !filepath.IsAbs(site.PHPFpmRoot)) {
			return Config{}, nil, nil, fmt.Errorf("site %d PHP-FPM root requires confined files, a socket, and an absolute path", index)
		}
		site.Root = root
		if site.ConfinedFiles {
			if site.PHPFpmSocket != "" && (site.PHPFpmPeerUID == nil || site.PHPFpmRoot == "") {
				return Config{}, nil, nil, fmt.Errorf("site %d confined PHP requires a peer UID and PHP-FPM root", index)
			}
			if err := checkConfinedFileSupport(root); err != nil {
				return Config{}, nil, nil, fmt.Errorf("site %d confined files: %w", index, err)
			}
		}
		if site.HTTPSRedirect && !tlsConfigured {
			return Config{}, nil, nil, fmt.Errorf("site %d enables HTTPS redirect without TLS configuration", index)
		}

		for _, configuredHost := range site.Hosts {
			host := normalizeHost(configuredHost)
			if host == "" {
				return Config{}, nil, nil, fmt.Errorf("site %d contains an empty host", index)
			}
			if host == "*" {
				if fallback != nil {
					return Config{}, nil, nil, fmt.Errorf("only one fallback site may use host *")
				}
				copyOfSite := site
				fallback = &copyOfSite
				continue
			}
			if strings.ContainsAny(host, "/\\") || strings.Contains(host, " ") {
				return Config{}, nil, nil, fmt.Errorf("site %d has invalid host %q", index, configuredHost)
			}
			if _, exists := hostMap[host]; exists {
				return Config{}, nil, nil, fmt.Errorf("host %q is configured more than once", host)
			}
			hostMap[host] = site
		}
	}
	if config.Panel.Host != "" {
		panelHost := normalizeHost(config.Panel.Host)
		if panelHost == "" || panelHost == "*" || strings.ContainsAny(panelHost, "/\\ ") {
			return Config{}, nil, nil, fmt.Errorf("panel host is invalid")
		}
		if config.Panel.Username == "" || !filepath.IsAbs(config.Panel.PasswordHashFile) || !filepath.IsAbs(config.Panel.DataRoot) {
			return Config{}, nil, nil, fmt.Errorf("panel username, absolute password hash path, and absolute data root are required")
		}
		if config.Panel.InitialPasswordFile != "" && !filepath.IsAbs(config.Panel.InitialPasswordFile) {
			return Config{}, nil, nil, fmt.Errorf("panel initial password path must be absolute")
		}
		if config.Panel.MFAStateFile != "" && !filepath.IsAbs(config.Panel.MFAStateFile) {
			return Config{}, nil, nil, fmt.Errorf("panel MFA state path must be absolute")
		}
		if config.Panel.DNSCredentialsDir != "" && !filepath.IsAbs(config.Panel.DNSCredentialsDir) {
			return Config{}, nil, nil, fmt.Errorf("DNS credentials directory must be absolute")
		}
		if len(config.Panel.AdminAllowedIPs) == 0 {
			return Config{}, nil, nil, fmt.Errorf("panel admin_allowed_ips must contain at least one CIDR")
		}
		for index, configuredIP := range config.Panel.AdminAllowedIPs {
			_, network, err := net.ParseCIDR(strings.TrimSpace(configuredIP))
			if err != nil {
				return Config{}, nil, nil, fmt.Errorf("panel admin_allowed_ips entry %d is invalid: %w", index, err)
			}
			config.Panel.AdminAllowedIPs[index] = network.String()
		}
		if _, ok := hostMap[panelHost]; !ok {
			return Config{}, nil, nil, fmt.Errorf("panel host must map to a site")
		}
		if config.TLS.Listen != "" {
			panelRedirectsToHTTPS := false
			for _, site := range config.Sites {
				for _, host := range site.Hosts {
					if normalizeHost(host) == panelHost && site.HTTPSRedirect {
						panelRedirectsToHTTPS = true
					}
				}
			}
			if !panelRedirectsToHTTPS {
				return Config{}, nil, nil, fmt.Errorf("panel host must redirect HTTP to HTTPS when TLS is configured")
			}
		}
		config.Panel.Host = panelHost
	} else if len(config.Panel.AdminAllowedIPs) > 0 {
		return Config{}, nil, nil, fmt.Errorf("panel admin_allowed_ips requires a panel host")
	}
	return config, hostMap, fallback, nil
}

func normalizeHost(host string) string {
	host = strings.TrimSpace(host)
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		host = parsed
	} else {
		host = strings.Trim(host, "[]")
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

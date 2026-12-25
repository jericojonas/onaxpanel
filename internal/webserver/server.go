package webserver

import (
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

type Server struct {
	config             Config
	sites              map[string]Site
	fallback           *Site
	logger             *log.Logger
	panelHost          string
	panelAPI           http.Handler
	panelAdminNetworks []*net.IPNet
	extraAdminNetworks atomic.Pointer[[]*net.IPNet]
	managed            atomic.Pointer[map[string]Site]
	siteLogs           *siteLogs
}

// SetExtraAdminNetworks replaces the panel-managed admin allowlist. The
// networks from web.json always stay allowed so the owner cannot lock out the
// recovery path.
func (s *Server) SetExtraAdminNetworks(cidrs []string) error {
	networks := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			return fmt.Errorf("invalid admin network %q: %w", cidr, err)
		}
		networks = append(networks, network)
	}
	s.extraAdminNetworks.Store(&networks)
	return nil
}

func (s *Server) panelAdminAllowed(address string) bool {
	if isPanelAdminIP(s.panelAdminNetworks, address) {
		return true
	}
	if extra := s.extraAdminNetworks.Load(); extra != nil {
		return isPanelAdminIP(*extra, address)
	}
	return false
}

func NewHandler(config Config, logger *log.Logger) (http.Handler, error) {
	return NewHandlerWithPanel(config, logger, "", nil)
}

func NewHandlerWithPanel(config Config, logger *log.Logger, panelHost string, panelAPI http.Handler) (http.Handler, error) {
	server, err := NewServer(config, logger, panelHost, panelAPI)
	if err != nil {
		return nil, err
	}
	return server, nil
}

// NewServer returns a server whose managed sites can be replaced at runtime.
func NewServer(config Config, logger *log.Logger, panelHost string, panelAPI http.Handler) (*Server, error) {
	validated, sites, fallback, err := validateConfig(config)
	if err != nil {
		return nil, err
	}
	if panelAPI != nil {
		panelHost = normalizeHost(panelHost)
		if panelHost == "" || panelHost != validated.Panel.Host {
			return nil, fmt.Errorf("panel API host must match the configured panel host")
		}
	} else if panelHost != "" {
		return nil, fmt.Errorf("panel API handler is required when a panel host is set")
	}
	if logger == nil {
		logger = log.Default()
	}
	panelAdminNetworks := make([]*net.IPNet, 0, len(validated.Panel.AdminAllowedIPs))
	for _, cidr := range validated.Panel.AdminAllowedIPs {
		_, network, _ := net.ParseCIDR(cidr)
		panelAdminNetworks = append(panelAdminNetworks, network)
	}
	return &Server{
		config:             validated,
		sites:              sites,
		fallback:           fallback,
		logger:             logger,
		panelHost:          panelHost,
		panelAPI:           panelAPI,
		panelAdminNetworks: panelAdminNetworks,
	}, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	host := normalizeHost(r.Host)
	isPanelHost := host == s.panelHost && s.panelHost != ""
	isACMEChallenge := strings.HasPrefix(path.Clean("/"+r.URL.Path), "/.well-known/acme-challenge/")
	if isPanelHost {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; base-uri 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; object-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self' data:")
		if r.TLS != nil {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		if !s.panelAdminAllowed(clientIP(r.RemoteAddr)) &&
			!(isACMEChallenge && r.TLS == nil && (r.Method == http.MethodGet || r.Method == http.MethodHead)) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
	}

	site, ok := s.sites[host]
	isManaged := false
	if !ok {
		if managedSites := s.managed.Load(); managedSites != nil {
			site, ok = (*managedSites)[host]
			isManaged = ok
		}
	}
	if isManaged && isACMEChallenge && s.config.Managed.ACMEWebroot != "" {
		s.serveACMEChallenge(w, r)
		return
	}
	if !ok {
		if s.fallback == nil {
			http.NotFound(w, r)
			return
		}
		site = *s.fallback
	}

	if isPanelHost && r.TLS == nil && s.config.TLS.Listen == "" && !isACMEChallenge {
		http.Error(w, "HTTPS is being configured", http.StatusServiceUnavailable)
		return
	}
	if site.HTTPSRedirect && r.TLS == nil && !isACMEChallenge {
		target := "https://" + normalizeHost(r.Host) + r.URL.RequestURI()
		http.Redirect(w, r, target, http.StatusPermanentRedirect)
		return
	}
	if isManaged && site.Name != "" && s.siteLogs != nil {
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer s.siteLogs.log(site.Name, r, recorder)
		w = recorder
	}
	if isManaged && site.Suspended {
		w.Header().Set("Retry-After", "3600")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprint(w, suspendedPage)
		return
	}
	if isManaged {
		if target, code, ok := matchRedirect(site.Redirects, r); ok {
			http.Redirect(w, r, target, code)
			return
		}
	}
	if s.panelAPI != nil && isPanelHost && strings.HasPrefix(r.URL.Path, "/api/") {
		s.panelAPI.ServeHTTP(w, r)
		return
	}
	if isPanelHost {
		// Revalidate panel assets on every load so UI updates appear without a hard refresh.
		w.Header().Set("Cache-Control", "no-cache")
	}

	if site.ConfinedFiles {
		s.serveConfinedSite(w, r, site)
		return
	}

	filePath, info, scriptName, err := resolveRequestPath(site.Root, r.URL.Path)
	if err != nil {
		if errors.Is(err, errHiddenPath) {
			http.NotFound(w, r)
			return
		}
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		s.logger.Printf("resolve request path host=%q path=%q: %v", r.Host, r.URL.Path, err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}

	if info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			target := r.URL.Path + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusPermanentRedirect)
			return
		}
		for _, indexFile := range []string{"index.html", "index.php"} {
			candidate, candidateInfo, _, candidateErr := resolveRequestPath(site.Root, path.Join(r.URL.Path, indexFile))
			if candidateErr == nil && !candidateInfo.IsDir() {
				filePath, info = candidate, candidateInfo
				scriptName = path.Join(r.URL.Path, indexFile)
				break
			}
		}
		if info.IsDir() {
			http.NotFound(w, r)
			return
		}
	}

	if strings.EqualFold(filepath.Ext(filePath), ".php") {
		s.serveSitePHP(w, r, site, filePath, scriptName)
		return
	}

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}

	file, err := os.Open(filePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		s.logger.Printf("open file host=%q path=%q: %v", r.Host, r.URL.Path, err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	defer file.Close()
	http.ServeContent(w, r, filepath.Base(filePath), info.ModTime(), file)
}

func (s *Server) serveSitePHP(w http.ResponseWriter, r *http.Request, site Site, filePath, scriptName string) {
	committed, err := servePHP(w, r, site, filePath, scriptName, s.config.MaxRequestBodyBytes, s.logger)
	if err != nil {
		if errors.Is(err, errRequestBodyTooLarge) {
			if !committed {
				http.Error(w, "Request body too large", http.StatusRequestEntityTooLarge)
			}
			return
		}
		if errors.Is(err, errPHPFpmNotConfigured) {
			http.Error(w, "PHP is not configured for this site", http.StatusServiceUnavailable)
			return
		}
		s.logger.Printf("PHP-FPM request failed host=%q path=%q: %v", r.Host, r.URL.Path, err)
		if !committed {
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
		}
	}
}

func (s *Server) serveACMEChallenge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	file, info, name, err := openConfinedFile(s.config.Managed.ACMEWebroot, r.URL.Path)
	if err != nil {
		s.confinedFileError(w, r, err)
		return
	}
	defer file.Close()
	if !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	http.ServeContent(w, r, path.Base(name), info.ModTime(), file)
}

// SetManagedSites atomically replaces the runtime site set. Invalid sites are
// skipped and reported so that one broken site does not take the others down.
func (s *Server) SetManagedSites(sites []Site) []error {
	next := make(map[string]Site)
	var problems []error
	tlsConfigured := s.config.TLS.Listen != ""
	for _, site := range sites {
		if !filepath.IsAbs(site.Root) || !site.ConfinedFiles {
			problems = append(problems, fmt.Errorf("managed site %v must use an absolute confined root", site.Hosts))
			continue
		}
		if err := checkConfinedFileSupport(site.Root); err != nil {
			problems = append(problems, fmt.Errorf("managed site %v: %w", site.Hosts, err))
			continue
		}
		if site.PHPFpmSocket != "" && (site.PHPFpmPeerUID == nil || *site.PHPFpmPeerUID == 0 || site.PHPFpmRoot == "") {
			problems = append(problems, fmt.Errorf("managed site %v PHP requires peer UID and root", site.Hosts))
			continue
		}
		if !tlsConfigured {
			site.HTTPSRedirect = false
		}
		conflict := false
		for _, configured := range site.Hosts {
			host := normalizeHost(configured)
			if _, exists := s.sites[host]; exists || host == s.panelHost || host == "*" {
				conflict = true
			}
			if _, exists := next[host]; exists {
				conflict = true
			}
		}
		if conflict {
			problems = append(problems, fmt.Errorf("managed site %v conflicts with another host", site.Hosts))
			continue
		}
		for _, configured := range site.Hosts {
			next[normalizeHost(configured)] = site
		}
	}
	s.managed.Store(&next)
	return problems
}

// CertificateStore selects managed certificates by SNI and falls back to the
// statically configured certificates when no managed certificate matches.
type CertificateStore struct {
	mu     sync.RWMutex
	byHost map[string]*tls.Certificate
}

func (c *CertificateStore) Replace(certificates map[string]*tls.Certificate) {
	c.mu.Lock()
	c.byHost = certificates
	c.mu.Unlock()
}

func (c *CertificateStore) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.byHost[normalizeHost(hello.ServerName)], nil
}

func isPanelAdminIP(networks []*net.IPNet, address string) bool {
	ip := net.ParseIP(address)
	for _, network := range networks {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

var errHiddenPath = fmt.Errorf("hidden path")

func resolveRequestPath(root, requestPath string) (string, os.FileInfo, string, error) {
	cleaned := path.Clean("/" + requestPath)
	relative := strings.TrimPrefix(cleaned, "/")
	for _, part := range strings.Split(relative, "/") {
		if strings.HasPrefix(part, ".") && part != ".well-known" {
			return "", nil, "", errHiddenPath
		}
	}

	candidate := filepath.Join(root, filepath.FromSlash(relative))
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", nil, "", err
	}
	relativeToRoot, err := filepath.Rel(root, resolved)
	if err != nil {
		return "", nil, "", err
	}
	if relativeToRoot == ".." || strings.HasPrefix(relativeToRoot, ".."+string(os.PathSeparator)) {
		return "", nil, "", errHiddenPath
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", nil, "", err
	}
	return resolved, info, "/" + filepath.ToSlash(relativeToRoot), nil
}

func clientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		return host
	}
	return remoteAddr
}

package panel

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"nusapanel/internal/agentapi"
	"nusapanel/internal/managed"
)

const (
	sessionCookieName = "__Host-nusapanel"
	sessionLifetime   = 8 * time.Hour
	maxLoginAttempts  = 5
	loginWindow       = time.Minute
	maxActiveSessions = 64
	maxLoginLimitIPs  = 4096
	maxJSONBodyBytes  = 16 << 10
)

type Site struct {
	Hosts        []string
	Root         string
	PHPFpmSocket string
}

type Config struct {
	Host                string
	Username            string
	PasswordHashFile    string
	InitialPasswordFile string
	MFAStateFile        string
	DataRoot            string
	PHPFpmSocket        string
	TLSConfigured       bool
	ServiceManagement   bool
	DNSCredentialsDir   string
	CertificateFiles    []string
	Sites               []Site
	AgentSocket         string
	ManagedRegistry     string
	UsersFile           string
	AuditFile           string
	ReloadSites         func() error
	AdminIPsFile        string
	BaseAdminIPs        []string
	ApplyAdminIPs       func([]string) error
}

type Handler struct {
	config        Config
	logger        *log.Logger
	mu            sync.Mutex
	passwordMu    sync.Mutex
	password      []byte
	sessions      map[[32]byte]time.Time
	sessionUser   map[[32]byte]string
	teamMu        sync.Mutex
	adminIPMu     sync.Mutex
	auditMu       sync.Mutex
	agent         *agentapi.Client
	loginLimits   map[string]loginLimit
	mfa           mfaState
	pendingMFA    map[[32]byte]pendingMFA
	now           func() time.Time
	serviceMu     sync.Mutex
	restartUnit   func(string) error
	dns           *digitalOceanDNS
	certbotStatus func() (unitStatus, error)
	startCertbot  func() error
	backupStatus  func() (unitStatus, error)
	startBackup   func() error
	release       *githubRelease
}

type loginLimit struct {
	failures int
	resetAt  time.Time
}

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	MFACode  string `json:"mfa_code"`
}

type sessionResponse struct {
	Username          string   `json:"username"`
	MFAAvailable      bool     `json:"mfa_available"`
	MFAEnabled        bool     `json:"mfa_enabled"`
	ServiceManagement bool     `json:"service_management"`
	Role              string   `json:"role"`
	Sites             []string `json:"sites,omitempty"`
	Denied            []string `json:"denied,omitempty"`
	Hosting           bool     `json:"hosting"`
}

type passwordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type dashboardResponse struct {
	Hostname   string          `json:"hostname"`
	ServerIP   string          `json:"server_ip,omitempty"`
	Uptime     int64           `json:"uptime_seconds,omitempty"`
	CPUPercent float64         `json:"cpu_percent"`
	Memory     resourceUsage   `json:"memory"`
	Disk       resourceUsage   `json:"disk"`
	Sites      []siteStatus    `json:"sites"`
	Services   []serviceStatus `json:"services"`
	UpdatedAt  time.Time       `json:"updated_at"`
}

type resourceUsage struct {
	UsedBytes  uint64  `json:"used_bytes"`
	TotalBytes uint64  `json:"total_bytes"`
	Percent    float64 `json:"percent"`
}

type siteStatus struct {
	Domain string `json:"domain"`
	PHP    string `json:"php"`
	Status string `json:"status"`
}

type serviceStatus struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Detail  string `json:"detail"`
	Restart string `json:"restart,omitempty"`
}

func NewHandler(config Config) (*Handler, error) {
	config.Host = normalizeHost(config.Host)
	if config.Host == "" || strings.ContainsAny(config.Host, "/\\ ") {
		return nil, fmt.Errorf("valid panel host is required")
	}
	if config.Username == "" {
		return nil, fmt.Errorf("panel username is required")
	}
	if !filepath.IsAbs(config.PasswordHashFile) {
		return nil, fmt.Errorf("password hash path must be absolute")
	}
	if config.InitialPasswordFile != "" && !filepath.IsAbs(config.InitialPasswordFile) {
		return nil, fmt.Errorf("initial password path must be absolute")
	}
	if config.MFAStateFile != "" && !filepath.IsAbs(config.MFAStateFile) {
		return nil, fmt.Errorf("MFA state path must be absolute")
	}
	if config.DNSCredentialsDir != "" && !filepath.IsAbs(config.DNSCredentialsDir) {
		return nil, fmt.Errorf("DNS credentials directory must be absolute")
	}
	for _, path := range config.CertificateFiles {
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("certificate path must be absolute")
		}
	}
	if !filepath.IsAbs(config.DataRoot) {
		return nil, fmt.Errorf("data root must be absolute")
	}
	stateDir := filepath.Dir(config.PasswordHashFile)
	if config.UsersFile == "" {
		config.UsersFile = filepath.Join(stateDir, "users.json")
	}
	if config.AuditFile == "" {
		config.AuditFile = filepath.Join(stateDir, "audit.log")
	}
	for _, path := range []string{config.AgentSocket, config.ManagedRegistry, config.UsersFile, config.AuditFile, config.AdminIPsFile} {
		if path != "" && !filepath.IsAbs(path) {
			return nil, fmt.Errorf("panel state paths must be absolute")
		}
	}
	var agent *agentapi.Client
	if config.AgentSocket != "" {
		agent = &agentapi.Client{Socket: config.AgentSocket}
	}

	password, err := os.ReadFile(config.PasswordHashFile)
	if err != nil {
		return nil, fmt.Errorf("read panel password hash: %w", err)
	}
	info, err := os.Stat(config.PasswordHashFile)
	if err != nil {
		return nil, fmt.Errorf("stat panel password hash: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("panel password hash must be a regular file with mode 0600")
	}
	password = []byte(strings.TrimSpace(string(password)))
	if _, err := bcrypt.Cost(password); err != nil {
		return nil, fmt.Errorf("invalid panel password hash: %w", err)
	}

	var mfa mfaState
	if config.MFAStateFile != "" {
		mfa, err = readMFAState(config.MFAStateFile)
		if err != nil {
			return nil, fmt.Errorf("read MFA state: %w", err)
		}
	}

	return &Handler{
		config:        config,
		logger:        log.Default(),
		password:      password,
		sessions:      make(map[[32]byte]time.Time),
		sessionUser:   make(map[[32]byte]string),
		agent:         agent,
		loginLimits:   make(map[string]loginLimit),
		mfa:           mfa,
		pendingMFA:    make(map[[32]byte]pendingMFA),
		now:           time.Now,
		restartUnit:   restartSystemdUnit,
		dns:           newDigitalOceanDNS(config.DNSCredentialsDir),
		certbotStatus: readCertbotStatus,
		startCertbot:  startCertbotRenewal,
		backupStatus:  readBackupStatus,
		startBackup:   startBackup,
		release:       newGitHubRelease(filepath.Join(stateDir, "github-token")),
	}, nil
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if normalizeHost(r.Host) != h.config.Host {
		http.NotFound(w, r)
		return
	}
	h.setSecurityHeaders(w)
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}

	if isOwnerOnlyPath(r.URL.Path) && h.hasMemberSession(r) {
		h.writeError(w, http.StatusForbidden, "Menu ini hanya untuk pemilik panel.")
		return
	}

	switch r.URL.Path {
	case "/api/session":
		if r.Method != http.MethodGet {
			h.methodNotAllowed(w, http.MethodGet)
			return
		}
		if !h.authenticate(w, r) {
			return
		}
		h.writeJSON(w, http.StatusOK, h.sessionInfoFor(h.principalFor(r)))
	case "/api/sites", "/api/sites/delete", "/api/sites/status",
		"/api/files", "/api/files/upload", "/api/files/download", "/api/files/read",
		"/api/databases", "/api/ssl/issue", "/api/sftp/key", "/api/restore", "/api/restore/snapshots",
		"/api/users", "/api/audit", "/api/admin-ips",
		"/api/site/config", "/api/site/logs", "/api/site/backups", "/api/site/backups/download",
		"/api/server/processes", "/api/server/services", "/api/server/php", "/api/packages",
		"/api/server/health", "/api/server/logs", "/api/site/php", "/api/version",
		"/api/version/latest", "/api/version/token":
		actor, ok := h.authorize(w, r)
		if !ok {
			return
		}
		switch {
		case isFeaturePath(r.URL.Path):
			h.handleFeatures(w, r, actor)
		case strings.HasPrefix(r.URL.Path, "/api/sites"):
			h.handleSites(w, r, actor)
		case strings.HasPrefix(r.URL.Path, "/api/files"):
			h.handleFiles(w, r, actor)
		case r.URL.Path == "/api/users":
			h.handleUsers(w, r, actor)
		case r.URL.Path == "/api/audit":
			h.handleAudit(w, r)
		case strings.HasPrefix(r.URL.Path, "/api/version"):
			h.handleVersion(w, r)
		case r.URL.Path == "/api/admin-ips":
			h.handleAdminIPs(w, r, actor)
		default:
			h.handleHostingAction(w, r, actor)
		}
	case "/api/login":
		if r.Method != http.MethodPost {
			h.methodNotAllowed(w, http.MethodPost)
			return
		}
		h.login(w, r)
	case "/api/logout":
		if r.Method != http.MethodPost {
			h.methodNotAllowed(w, http.MethodPost)
			return
		}
		if !h.authenticate(w, r) {
			return
		}
		if !h.validateOrigin(r) {
			h.writeError(w, http.StatusForbidden, "Permintaan tidak diizinkan.")
			return
		}
		h.deleteSession(w, r)
		w.WriteHeader(http.StatusNoContent)
	case "/api/dashboard":
		if r.Method != http.MethodGet {
			h.methodNotAllowed(w, http.MethodGet)
			return
		}
		if !h.authenticate(w, r) {
			return
		}
		if actor := h.principalFor(r); !actor.owner() {
			h.writeJSON(w, http.StatusOK, h.memberDashboard(actor))
			return
		}
		dashboard, err := h.dashboard(r)
		if err != nil {
			h.writeError(w, http.StatusServiceUnavailable, "Data VPS sementara tidak dapat dibaca.")
			return
		}
		h.writeJSON(w, http.StatusOK, dashboard)
	case "/api/services/restart":
		if r.Method != http.MethodPost {
			h.methodNotAllowed(w, http.MethodPost)
			return
		}
		if !h.authenticate(w, r) {
			return
		}
		if !h.validateOrigin(r) {
			h.writeError(w, http.StatusForbidden, "Permintaan tidak diizinkan.")
			return
		}
		h.restartService(w, r)
	case "/api/dns/status", "/api/dns/token", "/api/dns/zones", "/api/dns/records":
		if !h.authenticate(w, r) {
			return
		}
		if r.Method != http.MethodGet && !h.validateOrigin(r) {
			h.writeError(w, http.StatusForbidden, "Permintaan tidak diizinkan.")
			return
		}
		h.handleDNS(w, r)
	case "/api/tls", "/api/tls/renew":
		if !h.authenticate(w, r) {
			return
		}
		if r.Method != http.MethodGet && !h.validateOrigin(r) {
			h.writeError(w, http.StatusForbidden, "Permintaan tidak diizinkan.")
			return
		}
		h.handleTLS(w, r)
	case "/api/backup":
		if !h.authenticate(w, r) {
			return
		}
		if r.Method != http.MethodGet && !h.validateOrigin(r) {
			h.writeError(w, http.StatusForbidden, "Permintaan tidak diizinkan.")
			return
		}
		h.handleBackup(w, r)
	case "/api/password":
		if r.Method != http.MethodPost {
			h.methodNotAllowed(w, http.MethodPost)
			return
		}
		if !h.authenticate(w, r) {
			return
		}
		if !h.validateOrigin(r) {
			h.writeError(w, http.StatusForbidden, "Permintaan tidak diizinkan.")
			return
		}
		if actor := h.principalFor(r); !actor.owner() {
			h.changeMemberPassword(w, r, actor)
			return
		}
		h.changePassword(w, r)
	case "/api/mfa/setup", "/api/mfa/confirm":
		if r.Method != http.MethodPost {
			h.methodNotAllowed(w, http.MethodPost)
			return
		}
		if !h.authenticate(w, r) {
			return
		}
		if !h.validateOrigin(r) {
			h.writeError(w, http.StatusForbidden, "Permintaan tidak diizinkan.")
			return
		}
		if r.URL.Path == "/api/mfa/setup" {
			h.setupMFA(w, r)
		} else {
			h.confirmMFA(w, r)
		}
	default:
		http.NotFound(w, r)
	}
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if !h.validateOrigin(r) {
		h.writeError(w, http.StatusForbidden, "Permintaan tidak diizinkan.")
		return
	}
	ip := clientIP(r.RemoteAddr)
	if h.tooManyLoginAttempts(ip, h.now()) {
		h.writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan masuk. Coba lagi nanti.")
		return
	}

	var input loginRequest
	if !decodeJSON(w, r, &input) {
		h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
		return
	}
	if subtle.ConstantTimeCompare([]byte(input.Username), []byte(h.config.Username)) != 1 {
		h.loginMember(w, r, input, ip)
		return
	}
	h.mu.Lock()
	hash := append([]byte(nil), h.password...)
	h.mu.Unlock()
	if bcrypt.CompareHashAndPassword(hash, []byte(input.Password)) != nil {
		h.recordLoginFailure(ip, h.now())
		h.writeError(w, http.StatusUnauthorized, "Nama pengguna, kata sandi, atau kode autentikator salah.")
		return
	}

	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		h.writeError(w, http.StatusInternalServerError, "Sesi tidak dapat dibuat.")
		return
	}
	tokenString := base64.RawURLEncoding.EncodeToString(token)
	tokenHash := sha256.Sum256([]byte(tokenString))
	h.mu.Lock()
	now := h.now()
	if subtle.ConstantTimeCompare(hash, h.password) != 1 {
		h.mu.Unlock()
		h.writeError(w, http.StatusUnauthorized, "Silakan masuk kembali.")
		return
	}
	if h.mfa.Enabled {
		step, valid, err := validateMFACode(h.mfa.Secret, input.MFACode, now, h.mfa.LastStep)
		if err != nil {
			h.mu.Unlock()
			h.logger.Printf("validate panel MFA: %v", err)
			h.writeError(w, http.StatusInternalServerError, "Autentikasi dua faktor gagal.")
			return
		}
		if !valid {
			h.mu.Unlock()
			h.recordLoginFailure(ip, now)
			h.writeError(w, http.StatusUnauthorized, "Nama pengguna, kata sandi, atau kode autentikator salah.")
			return
		}
		next := h.mfa
		next.LastStep = step
		if err := writeMFAState(h.config.MFAStateFile, next); err != nil {
			h.mu.Unlock()
			h.logger.Printf("save panel MFA state: %v", err)
			h.writeError(w, http.StatusInternalServerError, "Autentikasi dua faktor tidak dapat disimpan.")
			return
		}
		h.mfa = next
	}
	h.storeSessionLocked(tokenHash, "", now)
	h.mu.Unlock()
	h.clearLoginFailures(ip)
	h.audit(r, principal{}, "login", "", "ok")
	h.setSessionCookie(w, tokenString)
	h.writeJSON(w, http.StatusOK, h.sessionInfoFor(principal{}))
}

func (h *Handler) loginMember(w http.ResponseWriter, r *http.Request, input loginRequest, ip string) {
	now := h.now()
	ok, err := h.memberLogin(input.Username, input.Password, input.MFACode, now)
	if err != nil {
		h.logger.Printf("member login: %v", err)
	}
	if !ok {
		h.recordLoginFailure(ip, now)
		if teamUsernamePattern.MatchString(input.Username) {
			h.audit(r, principal{Member: input.Username}, "login", "", "denied")
		}
		h.writeError(w, http.StatusUnauthorized, "Nama pengguna, kata sandi, atau kode autentikator salah.")
		return
	}
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		h.writeError(w, http.StatusInternalServerError, "Sesi tidak dapat dibuat.")
		return
	}
	tokenString := base64.RawURLEncoding.EncodeToString(token)
	h.mu.Lock()
	h.storeSessionLocked(sha256.Sum256([]byte(tokenString)), input.Username, now)
	h.mu.Unlock()
	h.clearLoginFailures(ip)
	h.setSessionCookie(w, tokenString)
	actor := h.principalFor(&http.Request{Header: http.Header{"Cookie": {sessionCookieName + "=" + tokenString}}})
	h.audit(r, actor, "login", "", "ok")
	h.writeJSON(w, http.StatusOK, h.sessionInfoFor(actor))
}

func (h *Handler) storeSessionLocked(key [32]byte, member string, now time.Time) {
	h.pruneSessionsLocked(now)
	if len(h.sessions) >= maxActiveSessions {
		var oldest [32]byte
		var oldestExpiry time.Time
		for session, expires := range h.sessions {
			if oldestExpiry.IsZero() || expires.Before(oldestExpiry) {
				oldest, oldestExpiry = session, expires
			}
		}
		delete(h.sessions, oldest)
		delete(h.sessionUser, oldest)
		delete(h.pendingMFA, oldest)
	}
	h.sessions[key] = now.Add(sessionLifetime)
	if member != "" {
		h.sessionUser[key] = member
	}
}

func (h *Handler) pruneSessionsLocked(now time.Time) {
	for session, expires := range h.sessions {
		if !expires.After(now) {
			delete(h.sessions, session)
			delete(h.pendingMFA, session)
		}
	}
	for session := range h.sessionUser {
		if _, live := h.sessions[session]; !live {
			delete(h.sessionUser, session)
		}
	}
}

func (h *Handler) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(sessionLifetime.Seconds()),
	})
}

// authorize authenticates the request, validates the origin of mutations, and
// returns the acting principal.
func (h *Handler) authorize(w http.ResponseWriter, r *http.Request) (principal, bool) {
	if !h.authenticate(w, r) {
		return principal{}, false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && !h.validateOrigin(r) {
		h.writeError(w, http.StatusForbidden, "Permintaan tidak diizinkan.")
		return principal{}, false
	}
	actor := h.principalFor(r)
	if strings.HasPrefix(actor.Member, "\x00") {
		h.deleteSession(w, r)
		h.writeError(w, http.StatusUnauthorized, "Silakan masuk kembali.")
		return principal{}, false
	}
	return actor, true
}

func (h *Handler) sessionInfoFor(actor principal) sessionResponse {
	if actor.owner() {
		info := h.sessionInfo()
		info.Role = "owner"
		info.Hosting = h.agent != nil
		return info
	}
	return sessionResponse{Username: actor.Member, MFAEnabled: true, Role: "member", Sites: actor.Sites, Denied: actor.Denied, Hosting: h.agent != nil}
}

func (h *Handler) memberDashboard(actor principal) dashboardResponse {
	hostname, _ := os.Hostname()
	sites := make([]siteStatus, 0)
	if registry, err := managed.Load(h.config.ManagedRegistry); err == nil && h.config.ManagedRegistry != "" {
		for _, site := range registry.Sites {
			if actor.canAccess(site.Name) {
				php := "Statis"
				if site.PHP {
					php = "PHP " + site.PHPRelease()
				}
				sites = append(sites, siteStatus{Domain: site.Domain, PHP: php, Status: "online"})
			}
		}
	}
	return dashboardResponse{Hostname: hostname, Sites: sites, Services: []serviceStatus{}, UpdatedAt: h.now().UTC()}
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	var input passwordRequest
	if !decodeJSON(w, r, &input) {
		h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
		return
	}
	if len(input.NewPassword) < 14 || len(input.NewPassword) > 72 {
		h.writeError(w, http.StatusBadRequest, "Kata sandi baru harus terdiri dari 14 hingga 72 byte.")
		return
	}

	h.passwordMu.Lock()
	defer h.passwordMu.Unlock()
	h.mu.Lock()
	currentHash := append([]byte(nil), h.password...)
	h.mu.Unlock()
	if bcrypt.CompareHashAndPassword(currentHash, []byte(input.CurrentPassword)) != nil {
		h.writeError(w, http.StatusUnauthorized, "Kata sandi saat ini salah.")
		return
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(input.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "Kata sandi tidak dapat diperbarui.")
		return
	}
	if err := replacePrivateFile(h.config.PasswordHashFile, newHash); err != nil {
		h.writeError(w, http.StatusInternalServerError, "Kata sandi tidak dapat disimpan.")
		return
	}
	h.mu.Lock()
	h.password = newHash
	clear(h.sessions)
	clear(h.sessionUser)
	clear(h.pendingMFA)
	h.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
	if h.config.InitialPasswordFile != "" {
		if err := os.Remove(h.config.InitialPasswordFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			h.logger.Printf("remove initial panel password file: %v", err)
			h.writeError(w, http.StatusInternalServerError, "Kata sandi sudah berubah, tetapi file kata sandi awal belum terhapus.")
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request) bool {
	if r.TLS == nil {
		h.writeError(w, http.StatusUnauthorized, "Gunakan koneksi HTTPS.")
		return false
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		h.writeError(w, http.StatusUnauthorized, "Silakan masuk kembali.")
		return false
	}
	key := sha256.Sum256([]byte(cookie.Value))
	now := h.now()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pruneSessionsLocked(now)
	expires, ok := h.sessions[key]
	if !ok || !expires.After(now) {
		delete(h.sessions, key)
		delete(h.sessionUser, key)
		delete(h.pendingMFA, key)
		h.writeError(w, http.StatusUnauthorized, "Silakan masuk kembali.")
		return false
	}
	return true
}

func (h *Handler) deleteSession(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		key := sha256.Sum256([]byte(cookie.Value))
		h.mu.Lock()
		delete(h.sessions, key)
		delete(h.sessionUser, key)
		h.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

func (h *Handler) validateOrigin(r *http.Request) bool {
	if r.TLS == nil {
		return false
	}
	origin, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || origin.Scheme != "https" || normalizeHost(origin.Hostname()) != h.config.Host ||
		origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
		return false
	}
	requestURL, err := url.Parse("https://" + r.Host)
	if err != nil || requestURL.User != nil || requestURL.Path != "" || requestURL.RawQuery != "" ||
		requestURL.Fragment != "" || normalizeHost(requestURL.Hostname()) != h.config.Host {
		return false
	}
	originPort, requestPort := origin.Port(), requestURL.Port()
	if originPort == "" {
		originPort = "443"
	}
	if requestPort == "" {
		requestPort = "443"
	}
	return originPort == requestPort
}

func (h *Handler) tooManyLoginAttempts(ip string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	limit, exists := h.loginLimits[ip]
	if !exists || !now.Before(limit.resetAt) {
		delete(h.loginLimits, ip)
		return false
	}
	return limit.failures >= maxLoginAttempts
}

func (h *Handler) recordLoginFailure(ip string, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for address, existing := range h.loginLimits {
		if !now.Before(existing.resetAt) {
			delete(h.loginLimits, address)
		}
	}
	if _, exists := h.loginLimits[ip]; !exists && len(h.loginLimits) >= maxLoginLimitIPs {
		var oldestIP string
		var oldestReset time.Time
		for address, existing := range h.loginLimits {
			if oldestReset.IsZero() || existing.resetAt.Before(oldestReset) {
				oldestIP, oldestReset = address, existing.resetAt
			}
		}
		delete(h.loginLimits, oldestIP)
	}
	limit := h.loginLimits[ip]
	if !now.Before(limit.resetAt) {
		limit = loginLimit{resetAt: now.Add(loginWindow)}
	}
	limit.failures++
	h.loginLimits[ip] = limit
}

func (h *Handler) clearLoginFailures(ip string) {
	h.mu.Lock()
	delete(h.loginLimits, ip)
	h.mu.Unlock()
}

func (h *Handler) dashboard(r *http.Request) (dashboardResponse, error) {
	cpu, err := cpuUsage()
	if err != nil {
		return dashboardResponse{}, err
	}
	memory, err := memoryUsage()
	if err != nil {
		return dashboardResponse{}, err
	}
	disk, err := diskUsage(h.config.DataRoot)
	if err != nil {
		return dashboardResponse{}, err
	}
	hostname, err := os.Hostname()
	if err != nil {
		return dashboardResponse{}, err
	}

	sites := make([]siteStatus, 0)
	for _, site := range h.config.Sites {
		info, statErr := os.Stat(site.Root)
		status := "offline"
		if statErr == nil && info.IsDir() {
			status = "online"
		} else if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return dashboardResponse{}, statErr
		}
		for _, host := range site.Hosts {
			domain := normalizeHost(host)
			if domain == "*" || domain == h.config.Host {
				continue
			}
			sites = append(sites, siteStatus{
				Domain: domain,
				PHP:    phpVersion(site.PHPFpmSocket),
				Status: status,
			})
		}
	}

	phpStatus := h.phpDashboardStatus()
	dbState := "offline"
	if serviceReachable("tcp", "127.0.0.1:3306") {
		dbState = "online"
	}
	tlsState := "not_configured"
	if h.config.TLSConfigured && r.TLS != nil {
		tlsState = "online"
	} else if h.config.TLSConfigured {
		tlsState = "configured"
	}

	return dashboardResponse{
		Hostname:   hostname,
		ServerIP:   serverIP(),
		Uptime:     uptimeSeconds(),
		CPUPercent: cpu,
		Memory:     memory,
		Disk:       disk,
		Sites:      sites,
		Services: []serviceStatus{
			{Name: "OnaxPanel Engine", State: "online", Detail: "HTTP server Go"},
			phpStatus,
			{Name: "MariaDB", State: dbState, Detail: "Database lokal", Restart: "mariadb"},
			{Name: "HTTPS", State: tlsState, Detail: "TLS"},
		},
		UpdatedAt: time.Now().UTC(),
	}, nil
}

func cpuUsage() (float64, error) {
	before, err := readCPUStat()
	if err != nil {
		return 0, err
	}
	time.Sleep(100 * time.Millisecond)
	after, err := readCPUStat()
	if err != nil {
		return 0, err
	}
	totalDelta := after.total - before.total
	if totalDelta == 0 {
		return 0, fmt.Errorf("CPU counters did not advance")
	}
	idleDelta := after.idle - before.idle
	return float64(totalDelta-idleDelta) * 100 / float64(totalDelta), nil
}

type cpuCounters struct {
	total uint64
	idle  uint64
}

func readCPUStat() (cpuCounters, error) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuCounters{}, fmt.Errorf("read CPU counters: %w", err)
	}
	line, _, ok := strings.Cut(string(data), "\n")
	if !ok {
		return cpuCounters{}, fmt.Errorf("invalid CPU counters")
	}
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuCounters{}, fmt.Errorf("invalid CPU counters")
	}
	var counters cpuCounters
	values := make([]uint64, 0, len(fields)-1)
	for _, field := range fields[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			return cpuCounters{}, fmt.Errorf("parse CPU counter: %w", err)
		}
		values = append(values, value)
		counters.total += value
	}
	counters.idle = values[3]
	if len(values) > 4 {
		counters.idle += values[4]
	}
	return counters, nil
}

// serverIP returns the first public IPv4 address bound to the machine, or the
// first private one when the server sits behind NAT. The outbound source
// address is tried first because the service sandbox blocks AF_NETLINK, which
// net.InterfaceAddrs needs. Connecting a UDP socket sends no packets.
func serverIP() string {
	var addresses []net.Addr
	if conn, err := net.Dial("udp4", "1.1.1.1:53"); err == nil {
		if local, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			addresses = append(addresses, &net.IPNet{IP: local.IP, Mask: net.CIDRMask(32, 32)})
		}
		conn.Close()
	}
	if interfaces, err := net.InterfaceAddrs(); err == nil {
		addresses = append(addresses, interfaces...)
	}
	return pickServerIP(addresses)
}

func pickServerIP(addresses []net.Addr) string {
	fallback := ""
	for _, address := range addresses {
		prefix, ok := address.(*net.IPNet)
		if !ok {
			continue
		}
		ip := prefix.IP.To4()
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
			continue
		}
		if !ip.IsPrivate() && !ip.IsUnspecified() && !(ip[0] == 100 && ip[1]&0xc0 == 64) {
			return ip.String()
		}
		if fallback == "" {
			fallback = ip.String()
		}
	}
	return fallback
}

func uptimeSeconds() int64 {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return 0
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	return int64(value)
}

func memoryUsage() (resourceUsage, error) {
	if runtime.GOOS != "linux" {
		return resourceUsage{}, fmt.Errorf("memory metrics are only supported on Linux")
	}
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return resourceUsage{}, fmt.Errorf("read memory metrics: %w", err)
	}
	var total, available uint64
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, parseErr := strconv.ParseUint(fields[1], 10, 64)
		if parseErr != nil {
			return resourceUsage{}, fmt.Errorf("parse memory metrics: %w", parseErr)
		}
		switch fields[0] {
		case "MemTotal:":
			total = value * 1024
		case "MemAvailable:":
			available = value * 1024
		}
	}
	if total == 0 || available > total {
		return resourceUsage{}, fmt.Errorf("incomplete memory metrics")
	}
	return makeUsage(total-available, total), nil
}

func diskUsage(root string) (resourceUsage, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(root, &stat); err != nil {
		return resourceUsage{}, fmt.Errorf("read disk metrics: %w", err)
	}
	total := stat.Blocks * uint64(stat.Bsize)
	used := (stat.Blocks - stat.Bfree) * uint64(stat.Bsize)
	if total == 0 {
		return resourceUsage{}, fmt.Errorf("disk size is zero")
	}
	return makeUsage(used, total), nil
}

func makeUsage(used, total uint64) resourceUsage {
	return resourceUsage{
		UsedBytes:  used,
		TotalBytes: total,
		Percent:    float64(used) * 100 / float64(total),
	}
}

func serviceReachable(network, address string) bool {
	if address == "" {
		return false
	}
	connection, err := net.DialTimeout(network, address, 750*time.Millisecond)
	if err != nil {
		return false
	}
	_ = connection.Close()
	return true
}

func phpVersion(socket string) string {
	if socket == "" {
		return "Belum dikonfigurasi"
	}
	base := filepath.Base(socket)
	start := strings.Index(base, "php")
	if start < 0 {
		return "PHP"
	}
	version := strings.TrimSuffix(strings.TrimPrefix(base[start:], "php"), "-fpm.sock")
	if version == "" {
		return "PHP"
	}
	return "PHP " + version
}

func normalizeHost(host string) string {
	host = strings.TrimSpace(host)
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		host = parsed
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
}

func clientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		return host
	}
	return remoteAddr
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return false
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return false
	}
	return true
}

func replacePrivateFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".private-*")
	if err != nil {
		return fmt.Errorf("create private file: %w", err)
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return fmt.Errorf("secure private file: %w", err)
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		_ = file.Close()
		return fmt.Errorf("write private file: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync private file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close private file: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("replace private file: %w", err)
	}
	return nil
}

func (h *Handler) methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	h.writeError(w, http.StatusMethodNotAllowed, "Metode tidak diizinkan.")
}

func (h *Handler) setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.Header().Set("Strict-Transport-Security", "max-age=31536000")
}

func (h *Handler) writeError(w http.ResponseWriter, status int, message string) {
	h.writeJSON(w, status, map[string]string{"error": message})
}

func (h *Handler) writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		return
	}
}

func HashPassword(password []byte) ([]byte, error) {
	if len(password) < 14 || len(password) > 72 {
		return nil, fmt.Errorf("password must be between 14 and 72 bytes")
	}
	return bcrypt.GenerateFromPassword(password, bcrypt.DefaultCost)
}

func VerifyPasswordHash(hash, password []byte) bool {
	return bcrypt.CompareHashAndPassword(hash, password) == nil
}

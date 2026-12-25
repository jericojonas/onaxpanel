package panel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"nusapanel/internal/agentapi"
	"nusapanel/internal/managed"
)

const (
	agentShortTimeout = 2 * time.Minute
	agentLongTimeout  = 30 * time.Minute

	maxEditableFileBytes = 1 << 20
)

type managedSiteView struct {
	Name          string    `json:"name"`
	Domain        string    `json:"domain"`
	Aliases       []string  `json:"aliases"`
	PHP           bool      `json:"php"`
	HTTPSRedirect bool      `json:"https_redirect"`
	CertExpires   time.Time `json:"cert_expires,omitempty"`
	HasCert       bool      `json:"has_certificate"`
	Database      string    `json:"database,omitempty"`
	SFTPUser      string    `json:"sftp_user"`
	SFTPKey       string    `json:"sftp_key_fingerprint,omitempty"`
	CreatedAt     time.Time `json:"created_at"`

	Suspended       bool                  `json:"suspended"`
	PHPVersion      string                `json:"php_version"`
	Package         string                `json:"package"`
	Subdomains      []managed.Subdomain   `json:"subdomains"`
	Redirects       []managed.Redirect    `json:"redirects"`
	FrontController bool                  `json:"front_controller"`
	Cron            []managed.CronJob     `json:"cron"`
	Backup          *managed.BackupPolicy `json:"backup,omitempty"`
	Git             *managed.GitSource    `json:"git,omitempty"`
}

func siteView(site managed.Site) managedSiteView {
	return managedSiteView{
		Name: site.Name, Domain: site.Domain, Aliases: append([]string{}, site.Aliases...), PHP: site.PHP,
		HTTPSRedirect: site.HTTPSRedirect, CertExpires: site.CertExpires, HasCert: site.CertFile != "",
		Database: site.Database, SFTPUser: site.Name, SFTPKey: site.SFTPKey, CreatedAt: site.CreatedAt,
		Suspended: site.Suspended, PHPVersion: site.PHPRelease(), Package: packageName(site),
		Subdomains: nonNil(site.Subdomains), Redirects: nonNil(site.Redirects), FrontController: site.FrontController,
		Cron: nonNil(site.Cron), Backup: site.Backup, Git: site.Git,
	}
}

func packageName(site managed.Site) string {
	if site.Package == "" {
		return managed.DefaultPackage
	}
	return site.Package
}

func nonNil[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func (h *Handler) hostingEnabled(w http.ResponseWriter) bool {
	if h.agent == nil || h.config.ManagedRegistry == "" {
		h.writeError(w, http.StatusServiceUnavailable, "Agent hosting belum dikonfigurasi.")
		return false
	}
	return true
}

// requireMFA blocks mutating hosting operations until the owner has enabled
// two-factor authentication. Members always log in with TOTP.
func (h *Handler) requireMFA(w http.ResponseWriter, actor principal) bool {
	if !actor.owner() {
		return true
	}
	h.mu.Lock()
	enabled := h.mfa.Enabled
	h.mu.Unlock()
	if !enabled {
		h.writeError(w, http.StatusForbidden, "Aktifkan autentikasi dua faktor sebelum mengelola hosting.")
		return false
	}
	return true
}

func (h *Handler) agentError(w http.ResponseWriter, err error) {
	var safe *agentapi.Error
	if errors.As(err, &safe) {
		h.writeError(w, http.StatusBadRequest, safe.Message)
		return
	}
	h.logger.Printf("agent request: %v", err)
	h.writeError(w, http.StatusBadGateway, "Agent hosting tidak merespons. Coba lagi atau periksa layanan nusapanel-agent.")
}

func (h *Handler) callAgent(r *http.Request, actor principal, timeout time.Duration, request agentapi.Request, body io.Reader, out any) error {
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	request.Actor = actor.actor(h.config.Username)
	return h.agent.Call(ctx, request, body, out)
}

func (h *Handler) reloadSites() {
	if h.config.ReloadSites == nil {
		return
	}
	if err := h.config.ReloadSites(); err != nil {
		h.logger.Printf("reload managed sites: %v", err)
	}
}

// siteFor loads a managed site and checks that the principal may access it.
func (h *Handler) siteFor(w http.ResponseWriter, actor principal, name string) (managed.Site, bool) {
	if !managed.ValidAccount(name) || !actor.canAccess(name) {
		h.writeError(w, http.StatusNotFound, "Website tidak ditemukan.")
		return managed.Site{}, false
	}
	registry, err := managed.Load(h.config.ManagedRegistry)
	if err != nil {
		h.logger.Printf("load registry: %v", err)
		h.writeError(w, http.StatusInternalServerError, "Daftar website tidak dapat dibaca.")
		return managed.Site{}, false
	}
	site, ok := registry.Find(name)
	if !ok {
		h.writeError(w, http.StatusNotFound, "Website tidak ditemukan.")
		return managed.Site{}, false
	}
	return site, true
}

func (h *Handler) handleSites(w http.ResponseWriter, r *http.Request, actor principal) {
	if !h.hostingEnabled(w) {
		return
	}
	switch {
	case r.URL.Path == "/api/sites" && r.Method == http.MethodGet:
		registry, err := managed.Load(h.config.ManagedRegistry)
		if err != nil {
			h.logger.Printf("load registry: %v", err)
			h.writeError(w, http.StatusInternalServerError, "Daftar website tidak dapat dibaca.")
			return
		}
		views := make([]managedSiteView, 0, len(registry.Sites))
		for _, site := range registry.Sites {
			if actor.canAccess(site.Name) {
				views = append(views, siteView(site))
			}
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"sites": views, "owner": actor.owner(), "max_sites": managed.MaxSites})
	case r.URL.Path == "/api/sites" && r.Method == http.MethodPost:
		if !actor.owner() {
			h.writeError(w, http.StatusForbidden, "Hanya pemilik yang dapat membuat website.")
			return
		}
		if !h.requireMFA(w, actor) {
			return
		}
		var input struct {
			Domain     string   `json:"domain"`
			Aliases    []string `json:"aliases"`
			PHP        bool     `json:"php"`
			Package    string   `json:"package"`
			PHPVersion string   `json:"php_version"`
		}
		if !decodeJSON(w, r, &input) {
			h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
			return
		}
		var site managed.Site
		options, _ := json.Marshal(map[string]string{"package": input.Package, "php_version": input.PHPVersion})
		err := h.callAgent(r, actor, agentShortTimeout, agentapi.Request{Op: "site.create", Domain: input.Domain, Aliases: input.Aliases, PHP: input.PHP, Payload: options}, nil, &site)
		h.audit(r, actor, "site.create", input.Domain, outcomeOf(err))
		if err != nil {
			h.agentError(w, err)
			return
		}
		h.reloadSites()
		h.writeJSON(w, http.StatusCreated, siteView(site))
	case r.URL.Path == "/api/sites/delete" && r.Method == http.MethodPost:
		if !actor.owner() {
			h.writeError(w, http.StatusForbidden, "Hanya pemilik yang dapat menghapus website.")
			return
		}
		if !h.requireMFA(w, actor) {
			return
		}
		var input struct {
			Site          string `json:"site"`
			ConfirmDomain string `json:"confirm_domain"`
		}
		if !decodeJSON(w, r, &input) {
			h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
			return
		}
		if _, ok := h.siteFor(w, actor, input.Site); !ok {
			return
		}
		err := h.callAgent(r, actor, agentLongTimeout, agentapi.Request{Op: "site.delete", Site: input.Site, Domain: input.ConfirmDomain}, nil, nil)
		h.audit(r, actor, "site.delete", input.Site, outcomeOf(err))
		if err != nil {
			h.agentError(w, err)
			return
		}
		h.reloadSites()
		h.removeSiteFromTeam(input.Site)
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/api/sites/status" && r.Method == http.MethodGet:
		name := r.URL.Query().Get("site")
		if _, ok := h.siteFor(w, actor, name); !ok {
			return
		}
		var status json.RawMessage
		if err := h.callAgent(r, actor, agentShortTimeout, agentapi.Request{Op: "site.status", Site: name}, nil, &status); err != nil {
			h.agentError(w, err)
			return
		}
		h.writeJSON(w, http.StatusOK, status)
	default:
		h.methodNotAllowed(w, "GET, POST")
	}
}

func outcomeOf(err error) string {
	if err == nil {
		return "ok"
	}
	var safe *agentapi.Error
	if errors.As(err, &safe) {
		return "rejected"
	}
	return "error"
}

func (h *Handler) handleFiles(w http.ResponseWriter, r *http.Request, actor principal) {
	if !h.hostingEnabled(w) || !h.permit(w, actor, "files") {
		return
	}
	query := r.URL.Query()
	switch {
	case r.URL.Path == "/api/files" && r.Method == http.MethodGet:
		name := query.Get("site")
		if _, ok := h.siteFor(w, actor, name); !ok {
			return
		}
		var entries []agentapi.FileEntry
		if err := h.callAgent(r, actor, agentShortTimeout, agentapi.Request{Op: "files.list", Site: name, Path: query.Get("path")}, nil, &entries); err != nil {
			h.agentError(w, err)
			return
		}
		if entries == nil {
			entries = []agentapi.FileEntry{}
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
	case r.URL.Path == "/api/files" && r.Method == http.MethodPost:
		var input struct {
			Action  string   `json:"action"`
			Site    string   `json:"site"`
			Path    string   `json:"path"`
			NewPath string   `json:"new_path"`
			Paths   []string `json:"paths"`
		}
		if !decodeJSON(w, r, &input) {
			h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
			return
		}
		ops := map[string]string{
			"mkdir": "files.mkdir", "delete": "files.delete", "rename": "files.rename", "extract": "files.extract",
			"touch": "files.touch", "copy": "files.copy", "compress": "files.compress", "repair": "files.repair",
		}
		op, known := ops[input.Action]
		if !known {
			h.writeError(w, http.StatusBadRequest, "Aksi tidak dikenal.")
			return
		}
		if !h.requireMFA(w, actor) {
			return
		}
		if _, ok := h.siteFor(w, actor, input.Site); !ok {
			return
		}
		request := agentapi.Request{Op: op, Site: input.Site, Path: input.Path, NewPath: input.NewPath}
		target := input.Path
		if op == "files.compress" {
			payload, err := json.Marshal(input.Paths)
			if err != nil {
				h.writeError(w, http.StatusBadRequest, "Daftar file tidak valid.")
				return
			}
			request.Payload = payload
			target += " <- " + strings.Join(input.Paths, ", ")
		} else if input.NewPath != "" {
			target += " -> " + input.NewPath
		}
		if len(target) > 1024 {
			target = target[:1024] + "…"
		}
		var data json.RawMessage
		err := h.callAgent(r, actor, agentLongTimeout, request, nil, &data)
		h.audit(r, actor, op, input.Site+":"+target, outcomeOf(err))
		if err != nil {
			h.agentError(w, err)
			return
		}
		if len(data) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.writeJSON(w, http.StatusOK, data)
	case r.URL.Path == "/api/files/upload" && r.Method == http.MethodPost:
		name := query.Get("site")
		target := query.Get("path")
		if !h.requireMFA(w, actor) {
			return
		}
		if _, ok := h.siteFor(w, actor, name); !ok {
			return
		}
		if r.ContentLength < 0 || r.ContentLength > agentapi.MaxUploadBytes {
			h.writeError(w, http.StatusRequestEntityTooLarge, "Ukuran unggahan maksimal 256 MB.")
			return
		}
		body := http.MaxBytesReader(w, r.Body, r.ContentLength)
		err := h.callAgent(r, actor, agentLongTimeout, agentapi.Request{Op: "files.put", Site: name, Path: target, BodySize: r.ContentLength}, body, nil)
		h.audit(r, actor, "files.put", name+":"+target, outcomeOf(err))
		if err != nil {
			h.agentError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Path == "/api/files/read" && r.Method == http.MethodGet:
		name := query.Get("site")
		target := query.Get("path")
		if _, ok := h.siteFor(w, actor, name); !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), agentShortTimeout)
		defer cancel()
		response, stream, err := h.agent.Stream(ctx, agentapi.Request{Op: "files.get", Site: name, Path: target, Actor: actor.actor(h.config.Username)}, nil)
		if err != nil {
			h.agentError(w, err)
			return
		}
		defer stream.Close()
		if response.BodySize > maxEditableFileBytes {
			h.writeError(w, http.StatusRequestEntityTooLarge, "Hanya file hingga 1 MB yang dapat diedit di browser; gunakan SFTP.")
			return
		}
		content, err := io.ReadAll(io.LimitReader(stream, maxEditableFileBytes+1))
		if err != nil || int64(len(content)) != response.BodySize {
			h.writeError(w, http.StatusBadGateway, "File tidak dapat dibaca.")
			return
		}
		if !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
			h.writeError(w, http.StatusUnsupportedMediaType, "File ini bukan file teks; unduh untuk membukanya.")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		h.writeJSON(w, http.StatusOK, map[string]any{"content": string(content), "size": len(content)})
	case r.URL.Path == "/api/files/download" && r.Method == http.MethodGet:
		name := query.Get("site")
		target := query.Get("path")
		if _, ok := h.siteFor(w, actor, name); !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), agentLongTimeout)
		defer cancel()
		response, stream, err := h.agent.Stream(ctx, agentapi.Request{Op: "files.get", Site: name, Path: target, Actor: actor.actor(h.config.Username)}, nil)
		h.audit(r, actor, "files.get", name+":"+target, outcomeOf(err))
		if err != nil {
			h.agentError(w, err)
			return
		}
		defer stream.Close()
		filename := path.Base(target)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(response.BodySize, 10))
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filename}))
		w.Header().Set("Cache-Control", "no-store")
		io.Copy(w, stream)
	default:
		h.methodNotAllowed(w, "GET, POST")
	}
}

func (h *Handler) handleHostingAction(w http.ResponseWriter, r *http.Request, actor principal) {
	if !h.hostingEnabled(w) {
		return
	}
	if r.URL.Path == "/api/restore/snapshots" {
		if r.Method != http.MethodGet {
			h.methodNotAllowed(w, http.MethodGet)
			return
		}
		var snapshots []agentapi.Snapshot
		if err := h.callAgent(r, actor, agentShortTimeout, agentapi.Request{Op: "restore.snapshots"}, nil, &snapshots); err != nil {
			h.agentError(w, err)
			return
		}
		if snapshots == nil {
			snapshots = []agentapi.Snapshot{}
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"snapshots": snapshots})
		return
	}
	if r.Method != http.MethodPost {
		h.methodNotAllowed(w, http.MethodPost)
		return
	}
	var input struct {
		Action        string `json:"action"`
		Site          string `json:"site"`
		Path          string `json:"path"`
		PublicKey     string `json:"public_key"`
		DryRun        bool   `json:"dry_run"`
		HTTPSRedirect bool   `json:"https_redirect"`
		Snapshot      string `json:"snapshot"`
		Files         bool   `json:"files"`
		Database      bool   `json:"database"`
		Domain        string `json:"domain"`
	}
	if !decodeJSON(w, r, &input) {
		h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
		return
	}
	feature := map[string]string{"/api/databases": "database", "/api/ssl/issue": "ssl", "/api/sftp/key": "files"}[r.URL.Path]
	if feature != "" && !h.permit(w, actor, feature) {
		return
	}
	if !h.requireMFA(w, actor) {
		return
	}
	if _, ok := h.siteFor(w, actor, input.Site); !ok {
		return
	}
	request := agentapi.Request{Site: input.Site, Path: input.Path}
	timeout := agentLongTimeout
	reload := false
	switch r.URL.Path {
	case "/api/databases":
		ops := map[string]string{"create": "db.create", "import": "db.import", "export": "db.export", "delete": "db.delete"}
		op, known := ops[input.Action]
		if !known {
			h.writeError(w, http.StatusBadRequest, "Aksi tidak dikenal.")
			return
		}
		if op == "db.delete" && !actor.owner() {
			h.writeError(w, http.StatusForbidden, "Hanya pemilik yang dapat menghapus database.")
			return
		}
		request.Op = op
		request.Domain = input.Domain
	case "/api/ssl/issue":
		request.Op = "ssl.issue"
		request.DryRun = input.DryRun
		request.HTTPSRedirect = input.HTTPSRedirect
		reload = !input.DryRun
	case "/api/sftp/key":
		request.Op = "sftp.set_key"
		request.PublicKey = input.PublicKey
		timeout = agentShortTimeout
	case "/api/restore":
		request.Op = "restore.site"
		request.Snapshot = input.Snapshot
		request.RestoreFiles = input.Files
		request.RestoreDatabase = input.Database
		reload = true
	}
	var data json.RawMessage
	err := h.callAgent(r, actor, timeout, request, nil, &data)
	h.audit(r, actor, request.Op, input.Site+auditSuffix(input.Path, input.Snapshot), outcomeOf(err))
	if err != nil {
		h.agentError(w, err)
		return
	}
	if reload {
		h.reloadSites()
	}
	if len(data) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h.writeJSON(w, http.StatusOK, data)
}

func auditSuffix(path, snapshot string) string {
	switch {
	case path != "":
		return ":" + path
	case snapshot != "":
		return "@" + snapshot
	}
	return ""
}

func (h *Handler) handleAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.methodNotAllowed(w, http.MethodGet)
		return
	}
	if h.config.AuditFile == "" {
		h.writeJSON(w, http.StatusOK, map[string]any{"entries": []auditEntry{}})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	entries, err := h.readAudit(limit)
	if err != nil {
		h.logger.Printf("read audit: %v", err)
		h.writeError(w, http.StatusInternalServerError, "Log audit tidak dapat dibaca.")
		return
	}
	h.writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

// isOwnerOnlyPath lists endpoints that team members must never reach.
func isOwnerOnlyPath(p string) bool {
	if strings.HasPrefix(p, "/api/dns/") || strings.HasPrefix(p, "/api/mfa/") || strings.HasPrefix(p, "/api/restore") ||
		strings.HasPrefix(p, "/api/server/") || p == "/api/packages" {
		return true
	}
	switch p {
	case "/api/services/restart", "/api/tls", "/api/tls/renew", "/api/backup", "/api/users", "/api/audit", "/api/admin-ips", "/api/sites/delete", "/api/version",
		"/api/version/latest", "/api/version/token":
		return true
	}
	return false
}

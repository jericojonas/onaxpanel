package panel

import (
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strconv"

	"nusapanel/internal/agentapi"
	"nusapanel/internal/managed"
)

type siteConfigAction struct {
	op        string
	ownerOnly bool
	reload    bool
	long      bool
	feature   string
}

var siteConfigActions = map[string]siteConfigAction{
	"suspend":        {op: "site.suspend", ownerOnly: true, reload: true},
	"hosts":          {op: "site.hosts", ownerOnly: true, reload: true},
	"php":            {op: "site.php", ownerOnly: true},
	"package":        {op: "site.package", ownerOnly: true},
	"backup-policy":  {op: "backup.set", ownerOnly: true},
	"backup-restore": {op: "backup.restore", ownerOnly: true, reload: true, long: true},
	"backup-delete":  {op: "backup.delete", ownerOnly: true},
	"rewrite":        {op: "site.rewrite", reload: true, feature: "settings"},
	"cron":           {op: "cron.set", feature: "settings"},
	"git":            {op: "git.set", feature: "settings"},
	"git-key":        {op: "git.key", feature: "settings"},
	"git-deploy":     {op: "git.deploy", long: true, feature: "settings"},
	"php-settings":   {op: "site.phpini", feature: "settings"},
	"backup-now":     {op: "backup.now", long: true, feature: "backup"},
}

// permit rejects members who were denied a per-site feature.
func (h *Handler) permit(w http.ResponseWriter, actor principal, feature string) bool {
	if actor.can(feature) {
		return true
	}
	h.writeError(w, http.StatusForbidden, "Akun Anda tidak diberi izin untuk fitur ini.")
	return false
}

func isFeaturePath(p string) bool {
	switch p {
	case "/api/site/config", "/api/site/logs", "/api/site/backups", "/api/site/backups/download",
		"/api/server/processes", "/api/server/services", "/api/server/php", "/api/packages",
		"/api/server/health", "/api/server/logs", "/api/site/php":
		return true
	}
	return false
}

func (h *Handler) handleFeatures(w http.ResponseWriter, r *http.Request, actor principal) {
	if !h.hostingEnabled(w) {
		return
	}
	query := r.URL.Query()
	switch {
	case r.URL.Path == "/api/site/config" && r.Method == http.MethodPost:
		h.handleSiteConfig(w, r, actor)
	case r.URL.Path == "/api/site/logs" && r.Method == http.MethodGet:
		name, kind := query.Get("site"), query.Get("kind")
		if !h.permit(w, actor, "logs") {
			return
		}
		if _, ok := h.siteFor(w, actor, name); !ok {
			return
		}
		h.agentJSON(w, r, actor, agentapi.Request{Op: "site.logs", Site: name, Action: kind})
	case r.URL.Path == "/api/site/php" && r.Method == http.MethodGet:
		name := query.Get("site")
		if !h.permit(w, actor, "settings") {
			return
		}
		if _, ok := h.siteFor(w, actor, name); !ok {
			return
		}
		h.agentJSON(w, r, actor, agentapi.Request{Op: "site.phpinfo", Site: name})
	case r.URL.Path == "/api/server/health" && r.Method == http.MethodGet:
		detail := ""
		if query.Get("full") == "1" {
			detail = "full"
		}
		h.agentJSON(w, r, actor, agentapi.Request{Op: "server.health", Action: detail})
	case r.URL.Path == "/api/server/logs" && r.Method == http.MethodGet:
		h.agentJSON(w, r, actor, agentapi.Request{Op: "server.journal", Action: query.Get("kind")})
	case r.URL.Path == "/api/site/backups" && r.Method == http.MethodGet:
		name := query.Get("site")
		if !h.permit(w, actor, "backup") {
			return
		}
		if _, ok := h.siteFor(w, actor, name); !ok {
			return
		}
		h.agentJSON(w, r, actor, agentapi.Request{Op: "backup.list", Site: name})
	case r.URL.Path == "/api/site/backups/download" && r.Method == http.MethodGet:
		name, backup := query.Get("site"), query.Get("name")
		if !h.permit(w, actor, "backup") {
			return
		}
		if _, ok := h.siteFor(w, actor, name); !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), agentLongTimeout)
		defer cancel()
		response, stream, err := h.agent.Stream(ctx, agentapi.Request{Op: "backup.get", Site: name, Path: backup, Actor: actor.actor(h.config.Username)}, nil)
		h.audit(r, actor, "backup.get", name+":"+backup, outcomeOf(err))
		if err != nil {
			h.agentError(w, err)
			return
		}
		defer stream.Close()
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Length", strconv.FormatInt(response.BodySize, 10))
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": backup}))
		w.Header().Set("Cache-Control", "no-store")
		io.Copy(w, stream)
	case r.URL.Path == "/api/server/processes" && r.Method == http.MethodGet:
		h.agentJSON(w, r, actor, agentapi.Request{Op: "server.processes"})
	case r.URL.Path == "/api/server/php" && r.Method == http.MethodGet:
		h.agentJSON(w, r, actor, agentapi.Request{Op: "php.versions"})
	case r.URL.Path == "/api/server/services" && r.Method == http.MethodGet:
		h.agentJSON(w, r, actor, agentapi.Request{Op: "server.services"})
	case r.URL.Path == "/api/server/services" && r.Method == http.MethodPost:
		var input struct {
			Unit   string `json:"unit"`
			Action string `json:"action"`
		}
		if !decodeJSON(w, r, &input) {
			h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
			return
		}
		if !h.requireMFA(w, actor) {
			return
		}
		payload, _ := json.Marshal(input)
		h.agentMutation(w, r, actor, agentapi.Request{Op: "server.service", Payload: payload}, input.Action+":"+input.Unit, false, false)
	case r.URL.Path == "/api/packages" && r.Method == http.MethodGet:
		registry, err := managed.Load(h.config.ManagedRegistry)
		if err != nil {
			h.logger.Printf("load registry: %v", err)
			h.writeError(w, http.StatusInternalServerError, "Daftar paket tidak dapat dibaca.")
			return
		}
		usage := map[string]int{}
		for _, site := range registry.Sites {
			usage[registry.PackageFor(site).Name]++
		}
		packages := append([]managed.Package{managed.BuiltinPackage}, registry.Packages...)
		h.writeJSON(w, http.StatusOK, map[string]any{"packages": packages, "usage": usage, "max": managed.MaxPackages})
	case r.URL.Path == "/api/packages" && r.Method == http.MethodPut:
		var input struct {
			Packages []managed.Package `json:"packages"`
		}
		if !decodeJSON(w, r, &input) {
			h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
			return
		}
		if !h.requireMFA(w, actor) {
			return
		}
		payload, _ := json.Marshal(input)
		h.agentMutation(w, r, actor, agentapi.Request{Op: "packages.set", Payload: payload}, "packages", true, false)
	default:
		h.methodNotAllowed(w, "GET, POST, PUT")
	}
}

func (h *Handler) handleSiteConfig(w http.ResponseWriter, r *http.Request, actor principal) {
	var input struct {
		Site     string          `json:"site"`
		Action   string          `json:"action"`
		Payload  json.RawMessage `json:"payload"`
		Name     string          `json:"name"`
		Files    bool            `json:"files"`
		Database bool            `json:"database"`
	}
	if !decodeJSON(w, r, &input) {
		h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
		return
	}
	action, known := siteConfigActions[input.Action]
	if !known {
		h.writeError(w, http.StatusBadRequest, "Aksi tidak dikenal.")
		return
	}
	if action.ownerOnly && !actor.owner() {
		h.writeError(w, http.StatusForbidden, "Hanya pemilik yang dapat mengubah pengaturan ini.")
		return
	}
	if action.feature != "" && !h.permit(w, actor, action.feature) {
		return
	}
	if !h.requireMFA(w, actor) {
		return
	}
	if _, ok := h.siteFor(w, actor, input.Site); !ok {
		return
	}
	request := agentapi.Request{Op: action.op, Site: input.Site, Payload: input.Payload, Path: input.Name,
		RestoreFiles: input.Files, RestoreDatabase: input.Database}
	target := input.Site
	if input.Name != "" {
		target += ":" + input.Name
	}
	h.agentMutation(w, r, actor, request, target, action.reload, action.long)
}

func (h *Handler) agentJSON(w http.ResponseWriter, r *http.Request, actor principal, request agentapi.Request) {
	var data json.RawMessage
	if err := h.callAgent(r, actor, agentShortTimeout, request, nil, &data); err != nil {
		h.agentError(w, err)
		return
	}
	if len(data) == 0 || string(data) == "null" {
		data = json.RawMessage("{}")
	}
	h.writeJSON(w, http.StatusOK, data)
}

func (h *Handler) agentMutation(w http.ResponseWriter, r *http.Request, actor principal, request agentapi.Request, target string, reload, long bool) {
	timeout := agentShortTimeout
	if long {
		timeout = agentLongTimeout
	}
	var data json.RawMessage
	err := h.callAgent(r, actor, timeout, request, nil, &data)
	h.audit(r, actor, request.Op, target, outcomeOf(err))
	if err != nil {
		h.agentError(w, err)
		return
	}
	if reload {
		h.reloadSites()
	}
	if len(data) == 0 || string(data) == "null" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h.writeJSON(w, http.StatusOK, data)
}

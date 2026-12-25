package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"

	"nusapanel/internal/agentapi"
)

func TestTeamMemberSeesOnlyAssignedSites(t *testing.T) {
	handler := newTestHandler(t)
	root := t.TempDir()
	handler.config.ManagedRegistry = filepath.Join(root, "sites.json")
	handler.config.UsersFile = filepath.Join(root, "users.json")
	handler.config.AuditFile = filepath.Join(root, "audit.log")
	handler.agent = nil
	registry := `{"version":1,"sites":[
	{"name":"nusa-s-aaaaaaaaaa","domain":"a.example","aliases":[],"uid":2001,"php":false,"https_redirect":false,"created_at":"2024-01-01T00:00:00Z"},
	{"name":"nusa-s-bbbbbbbbbb","domain":"b.example","aliases":[],"uid":2002,"php":true,"https_redirect":false,"created_at":"2024-01-01T00:00:00Z"}]}`
	if err := os.WriteFile(handler.config.ManagedRegistry, []byte(registry), 0640); err != nil {
		t.Fatal(err)
	}
	owner := login(t, handler, "correct horse battery staple")
	if code := mfaRequest(handler, owner, "/api/users", `{"action":"create","username":"dev.one"}`).Code; code != http.StatusForbidden {
		t.Fatalf("user management without owner MFA = %d", code)
	}
	handler.mfa.Enabled = true

	response := mfaRequest(handler, owner, "/api/users", `{"action":"create","username":"dev.one","sites":["nusa-s-aaaaaaaaaa"]}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("create member = %d: %s", response.Code, response.Body.String())
	}
	var credentials credentialResponse
	if err := json.Unmarshal(response.Body.Bytes(), &credentials); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(handler.config.UsersFile); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("users file mode = %v, %v", info, err)
	}

	memberLogin := func(code string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(loginRequest{Username: "dev.one", Password: credentials.Password, MFACode: code})
		request := newTLSRequest(http.MethodPost, "panel.example", "/api/login", string(body))
		request.Header.Set("Origin", "https://panel.example")
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	if code := memberLogin("000000").Code; code != http.StatusUnauthorized {
		t.Fatalf("member login without valid TOTP = %d", code)
	}
	code, _ := totp.GenerateCode(credentials.MFASecret, time.Now())
	loggedIn := memberLogin(code)
	if loggedIn.Code != http.StatusOK {
		t.Fatalf("member login = %d: %s", loggedIn.Code, loggedIn.Body.String())
	}
	if replay := memberLogin(code).Code; replay != http.StatusUnauthorized {
		t.Fatalf("TOTP replay = %d", replay)
	}
	member := loggedIn.Result().Cookies()[0]

	get := func(cookie *http.Cookie, path string) *httptest.ResponseRecorder {
		request := newTLSRequest(http.MethodGet, "panel.example", path, "")
		request.AddCookie(cookie)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}
	handler.agent = nil
	if code := get(member, "/api/sites").Code; code != http.StatusServiceUnavailable {
		t.Fatalf("sites without agent = %d", code)
	}
	handler.agent = newUnreachableAgent(root)
	sites := get(member, "/api/sites")
	var listed struct {
		Sites []managedSiteView `json:"sites"`
	}
	if err := json.Unmarshal(sites.Body.Bytes(), &listed); err != nil || len(listed.Sites) != 1 || listed.Sites[0].Name != "nusa-s-aaaaaaaaaa" {
		t.Fatalf("member site list = %s", sites.Body.String())
	}
	if code := get(member, "/api/files?site=nusa-s-bbbbbbbbbb&path=public").Code; code != http.StatusNotFound {
		t.Fatalf("member access to other site = %d", code)
	}
	for _, path := range []string{"/api/users", "/api/audit", "/api/backup", "/api/dns/status", "/api/restore/snapshots"} {
		if code := get(member, path).Code; code != http.StatusForbidden {
			t.Fatalf("member %s = %d, want 403", path, code)
		}
	}
	if code := mfaRequest(handler, member, "/api/sites", `{"domain":"c.example"}`).Code; code != http.StatusForbidden {
		t.Fatalf("member site create = %d", code)
	}
	for _, path := range []string{"/api/server/processes", "/api/server/services", "/api/server/php", "/api/packages"} {
		if code := get(member, path).Code; code != http.StatusForbidden {
			t.Fatalf("member %s = %d, want 403", path, code)
		}
	}
	for _, action := range []string{"suspend", "hosts", "php", "package", "backup-restore", "backup-delete", "backup-policy"} {
		body := `{"site":"nusa-s-aaaaaaaaaa","action":"` + action + `","payload":{}}`
		if code := mfaRequest(handler, member, "/api/site/config", body).Code; code != http.StatusForbidden {
			t.Fatalf("member config %s = %d, want 403", action, code)
		}
	}
	if code := mfaRequest(handler, member, "/api/site/config", `{"site":"nusa-s-bbbbbbbbbb","action":"cron","payload":{"jobs":[]}}`).Code; code != http.StatusNotFound {
		t.Fatalf("member cron on other site = %d", code)
	}
	if code := mfaRequest(handler, member, "/api/site/config", `{"site":"nusa-s-aaaaaaaaaa","action":"cron","payload":{"jobs":[]}}`).Code; code != http.StatusBadGateway {
		t.Fatalf("member cron on assigned site should reach agent, got %d", code)
	}
	if code := get(member, "/api/site/logs?site=nusa-s-bbbbbbbbbb&kind=access").Code; code != http.StatusNotFound {
		t.Fatalf("member logs on other site = %d", code)
	}

	for _, path := range []string{"/api/server/health", "/api/server/logs?kind=web", "/api/version"} {
		if code := get(member, path).Code; code != http.StatusForbidden {
			t.Fatalf("member %s = %d, want 403", path, code)
		}
	}
	if code := mfaRequest(handler, member, "/api/databases", `{"site":"nusa-s-aaaaaaaaaa","action":"delete","domain":"a.example"}`).Code; code != http.StatusForbidden {
		t.Fatalf("member database delete = %d, want 403", code)
	}

	if code := mfaRequest(handler, owner, "/api/users", `{"action":"create","username":"dev.two","sites":["nusa-s-aaaaaaaaaa"],"denied":["root"]}`).Code; code != http.StatusBadRequest {
		t.Fatalf("unknown feature = %d, want 400", code)
	}
	response = mfaRequest(handler, owner, "/api/users", `{"action":"create","username":"dev.two","sites":["nusa-s-aaaaaaaaaa"],"denied":["files","settings","logs"]}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("create limited member = %d: %s", response.Code, response.Body.String())
	}
	var limitedCredentials credentialResponse
	json.Unmarshal(response.Body.Bytes(), &limitedCredentials)
	limitedCode, _ := totp.GenerateCode(limitedCredentials.MFASecret, time.Now())
	body, _ := json.Marshal(loginRequest{Username: "dev.two", Password: limitedCredentials.Password, MFACode: limitedCode})
	request := newTLSRequest(http.MethodPost, "panel.example", "/api/login", string(body))
	request.Header.Set("Origin", "https://panel.example")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("limited member login = %d", recorder.Code)
	}
	limited := recorder.Result().Cookies()[0]
	if code := get(limited, "/api/files?site=nusa-s-aaaaaaaaaa&path=public").Code; code != http.StatusForbidden {
		t.Fatalf("denied files = %d, want 403", code)
	}
	if code := get(limited, "/api/site/logs?site=nusa-s-aaaaaaaaaa&kind=access").Code; code != http.StatusForbidden {
		t.Fatalf("denied logs = %d, want 403", code)
	}
	if code := mfaRequest(handler, limited, "/api/site/config", `{"site":"nusa-s-aaaaaaaaaa","action":"rewrite","payload":{}}`).Code; code != http.StatusForbidden {
		t.Fatalf("denied settings = %d, want 403", code)
	}
	if code := mfaRequest(handler, limited, "/api/databases", `{"site":"nusa-s-aaaaaaaaaa","action":"export"}`).Code; code != http.StatusBadGateway {
		t.Fatalf("allowed database should reach agent, got %d", code)
	}

	if response := mfaRequest(handler, owner, "/api/users", `{"action":"update","username":"dev.one","sites":[],"disabled":true}`); response.Code != http.StatusNoContent {
		t.Fatalf("disable member = %d: %s", response.Code, response.Body.String())
	}
	if code := get(member, "/api/session").Code; code != http.StatusUnauthorized {
		t.Fatalf("disabled member session = %d", code)
	}
	entries := get(owner, "/api/audit")
	if entries.Code != http.StatusOK || !json.Valid(entries.Body.Bytes()) || len(entries.Body.String()) < 50 {
		t.Fatalf("audit = %d: %s", entries.Code, entries.Body.String())
	}
}

func newUnreachableAgent(root string) *agentapi.Client {
	return &agentapi.Client{Socket: filepath.Join(root, "missing.sock")}
}

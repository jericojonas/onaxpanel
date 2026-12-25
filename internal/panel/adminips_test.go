package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAdminIPsUpdateValidatesAndPreventsLockout(t *testing.T) {
	handler := newTestHandler(t)
	root := t.TempDir()
	handler.config.AdminIPsFile = filepath.Join(root, "admin-ips.json")
	handler.config.AuditFile = filepath.Join(root, "audit.log")
	handler.config.BaseAdminIPs = []string{"10.77.0.0/24"}
	var applied []string
	handler.config.ApplyAdminIPs = func(cidrs []string) error { applied = cidrs; return nil }
	owner := login(t, handler, "correct horse battery staple")
	put := func(body string) *httptest.ResponseRecorder {
		request := newTLSRequest(http.MethodPut, "panel.example", "/api/admin-ips", body)
		request.Header.Set("Origin", "https://panel.example")
		request.AddCookie(owner)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	if code := put(`{"entries":[{"cidr":"192.0.2.10","note":"kantor"}]}`).Code; code != http.StatusForbidden {
		t.Fatalf("update without MFA = %d", code)
	}
	handler.mfa.Enabled = true
	for _, body := range []string{
		`{"entries":[{"cidr":"0.0.0.0/0"}]}`,
		`{"entries":[{"cidr":"192.0.2.10"},{"cidr":"not-an-ip"}]}`,
	} {
		if code := put(body).Code; code != http.StatusBadRequest {
			t.Fatalf("invalid %s = %d", body, code)
		}
	}
	// The request comes from 192.0.2.10, which is outside the base list.
	if code := put(`{"entries":[{"cidr":"139.180.217.186"}]}`).Code; code != http.StatusConflict {
		t.Fatalf("self-lockout update = %d", code)
	}
	if applied != nil {
		t.Fatalf("rejected update applied %v", applied)
	}

	response := put(`{"entries":[{"cidr":"192.0.2.10","note":"kantor"},{"cidr":"139.180.217.186","note":"hub WireGuard"}]}`)
	if response.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", response.Code, response.Body.String())
	}
	if strings.Join(applied, ",") != "192.0.2.10/32,139.180.217.186/32" {
		t.Fatalf("applied = %v", applied)
	}
	if info, err := os.Stat(handler.config.AdminIPsFile); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("admin IP file = %v, %v", info, err)
	}

	applied = nil
	if err := handler.LoadAdminIPs(); err != nil || len(applied) != 2 {
		t.Fatalf("reload stored list = %v, %v", applied, err)
	}
	request := newTLSRequest(http.MethodGet, "panel.example", "/api/admin-ips", "")
	request.AddCookie(owner)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	var listed adminIPResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &listed); err != nil || listed.CurrentIP != "192.0.2.10" || len(listed.Entries) != 2 || listed.Base[0] != "10.77.0.0/24" {
		t.Fatalf("list = %s, %v", recorder.Body.String(), err)
	}
}

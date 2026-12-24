package panel

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBackupAuthorizationAndStatus(t *testing.T) {
	h := newTestHandler(t)
	cookie := login(t, h, "correct horse battery staple")
	status := unitStatus{ActiveState: "inactive", Result: "success", LastExit: "earlier"}
	h.backupStatus = func() (unitStatus, error) { return status, nil }
	calls := 0
	h.startBackup = func() error { calls++; return nil }
	request := func(method, origin, body string, authenticated bool) *httptest.ResponseRecorder {
		req := newTLSRequest(method, "panel.example", "/api/backup", body)
		req.Header.Set("Origin", origin)
		if authenticated {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if got := request("GET", "", "", false).Code; got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", got)
	}
	rec := request("GET", "", "", true)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"last_exit":"earlier"`) {
		t.Fatalf("status response = %d %s", rec.Code, rec.Body.String())
	}
	if got := request("POST", "https://panel.example", `{}`, true).Code; got != http.StatusForbidden {
		t.Fatalf("disabled feature status = %d", got)
	}
	h.config.ServiceManagement = true
	if got := request("POST", "https://panel.example", `{}`, true).Code; got != http.StatusForbidden {
		t.Fatalf("disabled MFA status = %d", got)
	}
	h.mfa.Enabled = true
	if got := request("POST", "https://other.example", `{}`, true).Code; got != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d", got)
	}
	if got := request("POST", "https://panel.example", `{"unexpected":true}`, true).Code; got != http.StatusBadRequest {
		t.Fatalf("invalid input status = %d", got)
	}
	status.ActiveState = "activating"
	if got := request("POST", "https://panel.example", `{}`, true).Code; got != http.StatusConflict || calls != 0 {
		t.Fatalf("running backup status = %d, starts = %d", got, calls)
	}
	status.ActiveState = "inactive"
	if got := request("POST", "https://panel.example", `{}`, true).Code; got != http.StatusAccepted || calls != 1 {
		t.Fatalf("backup request status = %d, starts = %d", got, calls)
	}
	h.startBackup = func() error { return errors.New("systemd failure") }
	if got := request("POST", "https://panel.example", `{}`, true).Code; got != http.StatusBadGateway {
		t.Fatalf("failed start status = %d", got)
	}
	h.backupStatus = func() (unitStatus, error) { return unitStatus{}, errors.New("systemd failure") }
	if got := request("GET", "", "", true).Code; got != http.StatusServiceUnavailable {
		t.Fatalf("status failure = %d", got)
	}
	if got := request("POST", "https://panel.example", `{}`, true).Code; got != http.StatusServiceUnavailable {
		t.Fatalf("status failure before start = %d", got)
	}
}

package panel

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestServiceRestartAuthorizationAndAllowlist(t *testing.T) {
	h := newTestHandler(t)
	cookie := login(t, h, "correct horse battery staple")
	var units []string
	h.restartUnit = func(unit string) error {
		units = append(units, unit)
		return nil
	}
	request := func(origin, body string, authenticated bool) int {
		req := newTLSRequest(http.MethodPost, "panel.example", "/api/services/restart", body)
		req.Header.Set("Origin", origin)
		if authenticated {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if got := request("https://panel.example", `{"service":"php"}`, false); got != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", got)
	}
	if got := request("https://panel.example", `{"service":"php"}`, true); got != http.StatusForbidden {
		t.Fatalf("disabled feature status = %d", got)
	}
	h.config.ServiceManagement = true
	if got := request("https://panel.example", `{"service":"php"}`, true); got != http.StatusForbidden {
		t.Fatalf("disabled MFA status = %d", got)
	}
	h.mfa.Enabled = true
	if got := request("https://other.example", `{"service":"php"}`, true); got != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d", got)
	}
	if got := request("https://panel.example", `{"service":"ssh.service"}`, true); got != http.StatusBadRequest {
		t.Fatalf("disallowed service status = %d", got)
	}
	if got := request("https://panel.example", `{"service":"php"}`, true); got != http.StatusNoContent {
		t.Fatalf("PHP restart status = %d", got)
	}
	if got := request("https://panel.example", `{"service":"mariadb"}`, true); got != http.StatusNoContent {
		t.Fatalf("MariaDB restart status = %d", got)
	}
	if len(units) != 2 || units[0] != "php8.3-fpm.service" || units[1] != "mariadb.service" {
		t.Fatalf("unexpected restart calls: %v", units)
	}
	h.restartUnit = func(string) error { return errors.New("systemd failure") }
	if got := request("https://panel.example", `{"service":"php"}`, true); got != http.StatusBadGateway {
		t.Fatalf("restart failure status = %d", got)
	}
}

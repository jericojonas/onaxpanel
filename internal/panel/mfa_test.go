package panel

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestMFAEnrollmentAndReplayProtection(t *testing.T) {
	handler := newMFAHandler(t)
	now := time.Now().Truncate(30 * time.Second).Add(5 * time.Second)
	handler.now = func() time.Time { return now }
	first := login(t, handler, "correct horse battery staple")
	second := login(t, handler, "correct horse battery staple")

	setup := mfaRequest(handler, first, "/api/mfa/setup", `{"password":"correct horse battery staple"}`)
	if setup.Code != http.StatusOK {
		t.Fatalf("setup status = %d: %s", setup.Code, setup.Body.String())
	}
	var result struct {
		Secret string `json:"secret"`
		QRPNG  string `json:"qr_png"`
	}
	if err := json.Unmarshal(setup.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	qr, err := base64.StdEncoding.DecodeString(result.QRPNG)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(qr)); err != nil {
		t.Fatalf("setup response does not contain a valid PNG: %v", err)
	}
	code, err := totp.GenerateCode(result.Secret, now)
	if err != nil {
		t.Fatal(err)
	}
	otherSession := mfaRequest(handler, second, "/api/mfa/confirm", fmt.Sprintf(`{"code":%q}`, code))
	if otherSession.Code != http.StatusConflict {
		t.Fatalf("other session confirmation status = %d, want conflict", otherSession.Code)
	}
	invalid := mfaRequest(handler, first, "/api/mfa/confirm", `{"code":"invalid"}`)
	if invalid.Code != http.StatusUnauthorized {
		t.Fatalf("invalid code status = %d, want unauthorized", invalid.Code)
	}
	confirm := mfaRequest(handler, first, "/api/mfa/confirm", fmt.Sprintf(`{"code":%q}`, code))
	if confirm.Code != http.StatusNoContent {
		t.Fatalf("confirmation status = %d: %s", confirm.Code, confirm.Body.String())
	}

	request := newTLSRequest(http.MethodGet, "panel.example", "/api/session", "")
	request.AddCookie(second)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("old session status = %d, want unauthorized", response.Code)
	}
	if got := mfaLogin(handler, ""); got != http.StatusUnauthorized {
		t.Fatalf("login without MFA code status = %d, want unauthorized", got)
	}
	if got := mfaLogin(handler, code); got != http.StatusUnauthorized {
		t.Fatalf("reused enrollment code status = %d, want unauthorized", got)
	}

	now = now.Add(30 * time.Second)
	nextCode, err := totp.GenerateCode(result.Secret, now)
	if err != nil {
		t.Fatal(err)
	}
	if nextCode == code {
		t.Skip("adjacent TOTP codes coincidentally match")
	}
	statuses := make(chan int, 2)
	var wait sync.WaitGroup
	for i := 0; i < 2; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			statuses <- mfaLogin(handler, nextCode)
		}()
	}
	wait.Wait()
	close(statuses)
	counts := make(map[int]int)
	for status := range statuses {
		counts[status]++
	}
	if counts[http.StatusOK] != 1 || counts[http.StatusUnauthorized] != 1 {
		t.Fatalf("concurrent login statuses = %v, want one success and one rejection", counts)
	}

	restarted, err := NewHandler(handler.config)
	if err != nil {
		t.Fatal(err)
	}
	restarted.now = func() time.Time { return now }
	if got := mfaLogin(restarted, nextCode); got != http.StatusUnauthorized {
		t.Fatalf("replayed code after restart status = %d, want unauthorized", got)
	}
}

func TestMFARequiresPasswordChangeAndValidState(t *testing.T) {
	handler := newTestHandler(t)
	statePath := filepath.Join(t.TempDir(), "mfa.json")
	if err := writeMFAState(statePath, mfaState{}); err != nil {
		t.Fatal(err)
	}
	handler.config.MFAStateFile = statePath
	cookie := login(t, handler, "correct horse battery staple")
	response := mfaRequest(handler, cookie, "/api/mfa/setup", `{"password":"correct horse battery staple"}`)
	if response.Code != http.StatusConflict {
		t.Fatalf("setup with initial password status = %d, want conflict", response.Code)
	}
	if err := os.Chmod(statePath, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHandler(handler.config); err == nil {
		t.Fatal("insecure MFA state permissions must prevent startup")
	}
	if err := os.Chmod(statePath, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, []byte(`{"version":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHandler(handler.config); err == nil {
		t.Fatal("invalid MFA state must prevent startup")
	}
	if err := os.Remove(statePath); err != nil {
		t.Fatal(err)
	}
	if _, err := NewHandler(handler.config); err == nil {
		t.Fatal("missing MFA state must prevent startup")
	}
}

func newMFAHandler(t *testing.T) *Handler {
	t.Helper()
	handler := newTestHandler(t)
	if err := os.Remove(handler.config.InitialPasswordFile); err != nil {
		t.Fatal(err)
	}
	handler.config.MFAStateFile = filepath.Join(t.TempDir(), "mfa.json")
	if err := writeMFAState(handler.config.MFAStateFile, mfaState{}); err != nil {
		t.Fatal(err)
	}
	return handler
}

func mfaRequest(handler *Handler, cookie *http.Cookie, path, body string) *httptest.ResponseRecorder {
	request := newTLSRequest(http.MethodPost, "panel.example", path, body)
	request.Header.Set("Origin", "https://panel.example")
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func mfaLogin(handler *Handler, code string) int {
	request := newTLSRequest(http.MethodPost, "panel.example", "/api/login",
		fmt.Sprintf(`{"username":"admin","password":"correct horse battery staple","mfa_code":%q}`, code))
	request.Header.Set("Origin", "https://panel.example")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response.Code
}

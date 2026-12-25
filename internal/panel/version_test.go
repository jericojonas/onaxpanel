package panel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	runningSHA = "1111111111111111111111111111111111111111"
	headSHA    = "2222222222222222222222222222222222222222"
	testToken  = "github_pat_ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
)

func fakeGitHub(t *testing.T, private bool, calls *int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		if private && r.Header.Get("Authorization") != "Bearer "+testToken {
			http.NotFound(w, r)
			return
		}
		commit := func(sha, message string) map[string]any {
			return map[string]any{"sha": sha, "html_url": "https://github.com/x/" + sha,
				"commit": map[string]any{"message": message, "committer": map[string]any{"date": "2026-05-01T10:00:00Z"}}}
		}
		switch r.URL.Path {
		case "/repos/" + githubRepo + "/commits/main":
			json.NewEncoder(w).Encode(commit(headSHA, "v0.9.5: newer\n\nbody"))
		case "/repos/" + githubRepo + "/compare/" + runningSHA + "..." + headSHA:
			json.NewEncoder(w).Encode(map[string]any{"status": "ahead", "ahead_by": 2,
				"base_commit": commit(runningSHA, "v0.9.3: running"),
				"commits":     []any{commit("3333333333333333333333333333333333333333", "v0.9.4: middle"), commit(headSHA, "v0.9.5: newer")}})
		default:
			http.NotFound(w, r)
		}
	}))
}

func testRelease(t *testing.T, server *httptest.Server) *githubRelease {
	release := newGitHubRelease(filepath.Join(t.TempDir(), "github-token"))
	release.baseURL = server.URL
	release.running = func() versionInfo { return versionInfo{Commit: runningSHA} }
	return release
}

func TestLatestVersionReportsUpdates(t *testing.T) {
	var calls int32
	server := fakeGitHub(t, false, &calls)
	defer server.Close()
	release := testRelease(t, server)
	now := time.Now()
	result := release.latest(context.Background(), now, false)
	if result.State != "update" || result.Behind != 2 || result.Latest.Version != "0.9.5" || result.Running.Version != "0.9.3" {
		t.Fatalf("result = %+v", result)
	}
	if len(result.Commits) != 2 || result.Commits[0].Version != "0.9.5" {
		t.Fatalf("commits should be newest first: %+v", result.Commits)
	}
	release.latest(context.Background(), now.Add(10*time.Second), true)
	release.latest(context.Background(), now.Add(5*time.Minute), false)
	if calls != 2 {
		t.Fatalf("fresh cache must be reused, calls = %d", calls)
	}
	release.latest(context.Background(), now.Add(time.Minute), true)
	if calls != 4 {
		t.Fatalf("manual refresh after 30s must refetch, calls = %d", calls)
	}
	server.Close()
	failed := release.latest(context.Background(), now.Add(12*time.Minute), false)
	if failed.State != "error" {
		t.Fatalf("unreachable GitHub = %+v", failed)
	}
	if again := release.latest(context.Background(), now.Add(12*time.Minute+time.Minute), false); again == failed {
		t.Fatal("errors must not stay cached for the full TTL")
	}
}

func TestLatestVersionPrivateRepoNeedsToken(t *testing.T) {
	var calls int32
	server := fakeGitHub(t, true, &calls)
	defer server.Close()
	release := testRelease(t, server)
	if result := release.check(context.Background(), time.Now()); result.State != "private" || result.Token {
		t.Fatalf("without token = %+v", result)
	}
	if err := os.WriteFile(release.tokenPath, []byte(testToken+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if result := release.check(context.Background(), time.Now()); result.State != "update" || !result.Token {
		t.Fatalf("with token = %+v", result)
	}
}

func TestGitHubTokenEndpointNeverEchoesToken(t *testing.T) {
	var calls int32
	server := fakeGitHub(t, true, &calls)
	defer server.Close()
	handler := newTestHandler(t)
	handler.release = testRelease(t, server)
	cookie := login(t, handler, "correct horse battery staple")

	wrong := mfaRequest(handler, cookie, "/api/version/token", `{"token":"`+testToken+`","password":"nope"}`)
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d", wrong.Code)
	}
	bad := mfaRequest(handler, cookie, "/api/version/token", `{"token":"github_pat_WRONGWRONGWRONGWRONGWRONG","password":"correct horse battery staple"}`)
	if bad.Code != http.StatusBadGateway {
		t.Fatalf("token without access = %d", bad.Code)
	}
	saved := mfaRequest(handler, cookie, "/api/version/token", `{"token":"`+testToken+`","password":"correct horse battery staple"}`)
	if saved.Code != http.StatusNoContent {
		t.Fatalf("save token = %d: %s", saved.Code, saved.Body.String())
	}
	if info, err := os.Stat(handler.release.tokenPath); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("token file = %v, %v", info, err)
	}
	request := newTLSRequest(http.MethodGet, "panel.example", "/api/version/latest", "")
	request.AddCookie(cookie)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || strings.Contains(response.Body.String(), testToken) || !strings.Contains(response.Body.String(), `"state":"update"`) {
		t.Fatalf("latest = %d: %s", response.Code, response.Body.String())
	}
}

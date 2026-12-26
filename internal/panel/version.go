package panel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	githubRepo         = "jericojonas/onaxpanel"
	githubBranch       = "main"
	versionCacheTTL    = 10 * time.Minute
	versionRefreshWait = 30 * time.Second
)

var (
	githubTokenPattern   = regexp.MustCompile(`^(github_pat_[A-Za-z0-9_]{20,255}|gh[pousr]_[A-Za-z0-9]{30,255})$`)
	commitVersionPattern = regexp.MustCompile(`^v(\d+\.\d+\.\d+)\b`)
	commitSHAPattern     = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

type versionInfo struct {
	Commit   string `json:"commit"`
	Modified bool   `json:"modified"`
	Built    string `json:"built,omitempty"`
	Go       string `json:"go"`
	Repo     string `json:"repo"`
}

func buildVersion() versionInfo {
	info := versionInfo{Go: runtime.Version(), Repo: "https://github.com/" + githubRepo}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			switch setting.Key {
			case "vcs.revision":
				info.Commit = setting.Value
			case "vcs.modified":
				info.Modified = setting.Value == "true"
			case "vcs.time":
				info.Built = setting.Value
			}
		}
	}
	return info
}

func (h *Handler) handleVersion(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/version/latest":
		h.handleLatestVersion(w, r)
	case "/api/version/token":
		h.handleGitHubToken(w, r)
	default:
		if r.Method != http.MethodGet {
			h.methodNotAllowed(w, http.MethodGet)
			return
		}
		h.writeJSON(w, http.StatusOK, buildVersion())
	}
}

// githubRelease checks the repository on GitHub for commits newer than the
// running build. It never updates anything; the owner updates manually.
type githubRelease struct {
	tokenPath string
	baseURL   string
	client    *http.Client
	running   func() versionInfo

	mu        sync.Mutex
	cached    *latestVersion
	cachedAt  time.Time
	cachedFor time.Duration
}

type commitSummary struct {
	SHA     string `json:"sha"`
	Title   string `json:"title"`
	Version string `json:"version,omitempty"`
	Date    string `json:"date,omitempty"`
	URL     string `json:"url,omitempty"`
}

type latestVersion struct {
	// State is one of: current, update, ahead, diverged, unknown, private, error.
	State     string          `json:"state"`
	Message   string          `json:"message,omitempty"`
	Token     bool            `json:"token"`
	CheckedAt string          `json:"checked_at"`
	Running   *commitSummary  `json:"running,omitempty"`
	Latest    *commitSummary  `json:"latest,omitempty"`
	Behind    int             `json:"behind"`
	Commits   []commitSummary `json:"commits,omitempty"`
	Modified  bool            `json:"modified"`
	RepoURL   string          `json:"repo_url"`
}

type githubStatusError struct{ status int }

func (e githubStatusError) Error() string { return fmt.Sprintf("GitHub returned HTTP %d", e.status) }

func newGitHubRelease(tokenPath string) *githubRelease {
	return &githubRelease{
		tokenPath: tokenPath,
		baseURL:   "https://api.github.com",
		running:   buildVersion,
		client: &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
				ForceAttemptHTTP2:   true,
				TLSHandshakeTimeout: 5 * time.Second,
				IdleConnTimeout:     30 * time.Second,
			},
		},
	}
}

func (g *githubRelease) token() (string, error) {
	file, err := os.Open(g.tokenPath)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 300 {
		return "", errors.New("GitHub token must be a private regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, 301))
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(data))
	if !githubTokenPattern.MatchString(token) {
		return "", errors.New("invalid GitHub token file")
	}
	return token, nil
}

func (g *githubRelease) get(ctx context.Context, token, path string, out any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, g.baseURL+"/repos/"+githubRepo+path, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	request.Header.Set("User-Agent", "OnaxPanel")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := g.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
		return githubStatusError{status: response.StatusCode}
	}
	return json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(out)
}

type githubCommit struct {
	SHA     string `json:"sha"`
	HTMLURL string `json:"html_url"`
	Commit  struct {
		Message   string `json:"message"`
		Committer struct {
			Date string `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
}

func (c githubCommit) summary() *commitSummary {
	title, _, _ := strings.Cut(c.Commit.Message, "\n")
	title = strings.TrimSpace(title)
	if len(title) > 160 {
		title = title[:160] + "…"
	}
	summary := &commitSummary{SHA: c.SHA, Title: title, Date: c.Commit.Committer.Date, URL: c.HTMLURL}
	if match := commitVersionPattern.FindStringSubmatch(title); match != nil {
		summary.Version = match[1]
	}
	return summary
}

func (g *githubRelease) check(ctx context.Context, now time.Time) *latestVersion {
	running := g.running()
	result := &latestVersion{
		CheckedAt: now.UTC().Format(time.RFC3339),
		Modified:  running.Modified,
		RepoURL:   "https://github.com/" + githubRepo,
	}
	token, err := g.token()
	if err == nil {
		result.Token = true
	} else if !errors.Is(err, os.ErrNotExist) {
		result.State, result.Message = "error", "File token GitHub tidak dapat dibaca. Simpan ulang tokennya."
		return result
	}
	var head githubCommit
	if err := g.get(ctx, token, "/commits/"+githubBranch, &head); err != nil {
		result.State, result.Message = githubFailure(err, result.Token)
		return result
	}
	if !commitSHAPattern.MatchString(head.SHA) {
		result.State, result.Message = "error", "GitHub tidak dapat dihubungi saat ini. Coba lagi nanti."
		return result
	}
	result.Latest = head.summary()
	if !commitSHAPattern.MatchString(running.Commit) {
		result.State, result.Message = "unknown", "Commit versi yang berjalan tidak diketahui, jadi tidak bisa dibandingkan."
		return result
	}
	var compare struct {
		Status     string         `json:"status"`
		AheadBy    int            `json:"ahead_by"`
		BaseCommit githubCommit   `json:"base_commit"`
		Commits    []githubCommit `json:"commits"`
	}
	if err := g.get(ctx, token, "/compare/"+running.Commit+"..."+head.SHA, &compare); err != nil {
		var status githubStatusError
		if errors.As(err, &status) && status.status == http.StatusNotFound {
			result.State, result.Message = "unknown", "Commit versi yang berjalan belum ada di GitHub (belum di-push)."
			return result
		}
		result.State, result.Message = githubFailure(err, result.Token)
		return result
	}
	result.Running = compare.BaseCommit.summary()
	result.Behind = compare.AheadBy
	switch compare.Status {
	case "identical":
		result.State = "current"
	case "ahead":
		result.State = "update"
	case "behind":
		result.State = "ahead"
	default:
		result.State = "diverged"
	}
	for i := len(compare.Commits) - 1; i >= 0 && len(result.Commits) < 10; i-- {
		result.Commits = append(result.Commits, *compare.Commits[i].summary())
	}
	return result
}

func githubFailure(err error, hasToken bool) (string, string) {
	var status githubStatusError
	if errors.As(err, &status) {
		switch {
		case status.status == http.StatusNotFound && !hasToken:
			return "private", "Repositori di GitHub bersifat privat. Tambahkan token baca-saja agar panel bisa memeriksa versi terbaru."
		case status.status == http.StatusNotFound:
			return "private", "Token tidak punya akses ke repositori ini. Pastikan token mengizinkan repositori " + githubRepo + "."
		case status.status == http.StatusUnauthorized:
			return "error", "Token GitHub tidak valid atau sudah kedaluwarsa."
		case status.status == http.StatusForbidden || status.status == http.StatusTooManyRequests:
			return "error", "Batas permintaan GitHub tercapai. Coba lagi nanti."
		}
	}
	return "error", "GitHub tidak dapat dihubungi saat ini. Coba lagi nanti."
}

func (g *githubRelease) latest(ctx context.Context, now time.Time, refresh bool) *latestVersion {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cached != nil {
		age := now.Sub(g.cachedAt)
		if age < versionRefreshWait || (!refresh && age < g.cachedFor) {
			return g.cached
		}
	}
	g.cached, g.cachedAt, g.cachedFor = g.check(ctx, now), now, versionCacheTTL
	if g.cached.State == "error" {
		g.cachedFor = versionRefreshWait
	}
	return g.cached
}

func (g *githubRelease) forget() {
	g.mu.Lock()
	g.cached = nil
	g.mu.Unlock()
}

func (h *Handler) handleLatestVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.methodNotAllowed(w, http.MethodGet)
		return
	}
	// Detached from the request so a closed tab cannot cache a cancelled check.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h.writeJSON(w, http.StatusOK, h.release.latest(ctx, h.now(), r.URL.Query().Get("refresh") == "1"))
}

// handleGitHubToken saves (POST) or removes (DELETE) the read-only token. The
// token is never sent back to the browser.
func (h *Handler) handleGitHubToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		h.methodNotAllowed(w, "POST, DELETE")
		return
	}
	ip := clientIP(r.RemoteAddr)
	now := h.now()
	if h.tooManyLoginAttempts(ip, now) {
		h.writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan. Coba lagi nanti.")
		return
	}
	var input struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	input.Token = strings.TrimSpace(input.Token)
	if r.Method == http.MethodPost && !githubTokenPattern.MatchString(input.Token) {
		h.writeError(w, http.StatusBadRequest, "Format token GitHub tidak valid.")
		return
	}
	h.mu.Lock()
	hash := append([]byte(nil), h.password...)
	h.mu.Unlock()
	if bcrypt.CompareHashAndPassword(hash, []byte(input.Password)) != nil {
		h.recordLoginFailure(ip, now)
		h.writeError(w, http.StatusUnauthorized, "Kata sandi salah.")
		return
	}
	h.clearLoginFailures(ip)
	actor := h.principalFor(r)
	if r.Method == http.MethodDelete {
		err := os.Remove(h.release.tokenPath)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		h.audit(r, actor, "version.token.delete", githubRepo, outcomeOf(err))
		if err != nil {
			h.logger.Printf("remove GitHub token: %v", err)
			h.writeError(w, http.StatusInternalServerError, "Token GitHub tidak dapat dihapus.")
			return
		}
		h.release.forget()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var probe githubCommit
	if err := h.release.get(ctx, input.Token, "/commits/"+githubBranch, &probe); err != nil {
		_, message := githubFailure(err, true)
		h.writeError(w, http.StatusBadGateway, message)
		return
	}
	err := replacePrivateFile(h.release.tokenPath, []byte(input.Token))
	h.audit(r, actor, "version.token.set", githubRepo, outcomeOf(err))
	if err != nil {
		h.logger.Printf("save GitHub token: %v", err)
		h.writeError(w, http.StatusInternalServerError, "Token GitHub tidak dapat disimpan.")
		return
	}
	h.release.forget()
	w.WriteHeader(http.StatusNoContent)
}

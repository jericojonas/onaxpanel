package webserver

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMatchRedirect(t *testing.T) {
	rules := []Redirect{
		{From: "/old", To: "/new", Code: http.StatusMovedPermanently},
		{From: "/blog", To: "https://blog.example/", Code: http.StatusFound, Prefix: true},
		{From: "/home", To: "/", Code: http.StatusFound, Prefix: true},
	}
	cases := []struct {
		url, target string
		code        int
	}{
		{"/old?x=1", "/new?x=1", http.StatusMovedPermanently},
		{"/old/child", "", 0},
		{"/blog/post/1", "https://blog.example/post/1", http.StatusFound},
		{"/blogger", "", 0},
		{"/home//evil.example", "/evil.example", http.StatusFound},
		{"/home/%2F%5Cevil.example", "/evil.example", http.StatusFound},
		{"/home/page", "/page", http.StatusFound},
	}
	for _, tc := range cases {
		target, code, ok := matchRedirect(rules, httptest.NewRequest(http.MethodGet, tc.url, nil))
		if ok != (tc.target != "") || target != tc.target || code != tc.code {
			t.Errorf("%s => %q %d %v", tc.url, target, code, ok)
		}
	}
}

func TestSiteLogsRecordAccessAndServerErrors(t *testing.T) {
	dir := t.TempDir()
	server := &Server{}
	if err := server.EnableSiteLogs(dir); err != nil {
		t.Fatal(err)
	}
	for _, status := range []int{http.StatusOK, http.StatusBadGateway} {
		recorder := &statusRecorder{ResponseWriter: httptest.NewRecorder(), status: http.StatusOK}
		recorder.WriteHeader(status)
		recorder.Write([]byte("body"))
		server.siteLogs.log("acct", httptest.NewRequest(http.MethodGet, "/page?q=1", nil), recorder)
	}
	access, _ := os.ReadFile(filepath.Join(dir, "acct.access.log"))
	if lines := strings.Count(string(access), "\n"); lines != 2 || !strings.Contains(string(access), `"GET /page?q=1 HTTP/1.1" 502 4`) {
		t.Fatalf("access log = %q", access)
	}
	errors, _ := os.ReadFile(filepath.Join(dir, "acct.error.log"))
	if strings.Count(string(errors), "\n") != 1 {
		t.Fatalf("error log = %q", errors)
	}
}

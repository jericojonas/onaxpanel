package webserver

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	siteLogMaxBytes = 20 << 20
	suspendedPage   = `<!doctype html><html lang="id"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Website ditangguhkan</title><body style="font-family:system-ui,sans-serif;display:grid;place-items:center;min-height:90vh;color:#334155"><main style="text-align:center"><h1>Website sedang ditangguhkan</h1><p>Website ini untuk sementara tidak tersedia. Hubungi pengelola hosting.</p></main></body></html>`
)

// EnableSiteLogs writes per-site access and error logs under dir.
func (s *Server) EnableSiteLogs(dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("site log directory must be absolute")
	}
	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}
	s.siteLogs = &siteLogs{dir: dir, files: map[string]*siteLogFile{}}
	return nil
}

type siteLogs struct {
	dir   string
	mu    sync.Mutex
	files map[string]*siteLogFile
}

type siteLogFile struct {
	file *os.File
	size int64
}

func (l *siteLogs) log(name string, r *http.Request, recorder *statusRecorder) {
	now := time.Now()
	referer, agent := r.Referer(), r.UserAgent()
	line := fmt.Sprintf("%s - - [%s] %q %d %d %q %q\n", clientIP(r.RemoteAddr), now.Format("02/Jan/2006:15:04:05 -0700"),
		r.Method+" "+r.URL.RequestURI()+" "+r.Proto, recorder.status, recorder.bytes, orDash(referer), orDash(agent))
	l.write(name+".access.log", line)
	if recorder.status >= 500 {
		l.write(name+".error.log", fmt.Sprintf("%s [error] %d %s %s %s\n", now.Format(time.RFC3339), recorder.status, clientIP(r.RemoteAddr), r.Method, r.URL.RequestURI()))
	}
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func (l *siteLogs) write(name, line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry := l.files[name]
	if entry != nil && entry.size+int64(len(line)) > siteLogMaxBytes {
		entry.file.Close()
		delete(l.files, name)
		entry = nil
		path := filepath.Join(l.dir, name)
		os.Rename(path, path+".1")
	}
	if entry == nil {
		file, err := os.OpenFile(filepath.Join(l.dir, name), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0640)
		if err != nil {
			return
		}
		info, err := file.Stat()
		if err != nil {
			file.Close()
			return
		}
		entry = &siteLogFile{file: file, size: info.Size()}
		l.files[name] = entry
	}
	n, _ := entry.file.WriteString(line)
	entry.size += int64(n)
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if !r.wroteHeader {
		r.status, r.wroteHeader = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(data []byte) (int, error) {
	r.wroteHeader = true
	n, err := r.ResponseWriter.Write(data)
	r.bytes += int64(n)
	return n, err
}

func (r *statusRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// matchRedirect returns the redirect target for the first matching rule. A
// prefix rule matches at a path-segment boundary and appends the remainder.
func matchRedirect(rules []Redirect, r *http.Request) (string, int, bool) {
	requestPath := r.URL.Path
	for _, rule := range rules {
		target := ""
		switch {
		case requestPath == rule.From:
			target = rule.To
		case rule.Prefix && strings.HasPrefix(requestPath, strings.TrimSuffix(rule.From, "/")+"/"):
			rest := strings.TrimPrefix(requestPath, strings.TrimSuffix(rule.From, "/"))
			// Collapse leading slashes so "/old//evil.example" cannot become a
			// scheme-relative redirect when To is "/".
			rest = "/" + strings.TrimLeft(rest, "/\\")
			target = strings.TrimSuffix(rule.To, "/") + rest
		default:
			continue
		}
		if strings.HasPrefix(target, "//") || strings.HasPrefix(target, "/\\") {
			target = "/" + strings.TrimLeft(target, "/\\")
		}
		if r.URL.RawQuery != "" && !strings.Contains(target, "?") {
			target += "?" + r.URL.RawQuery
		}
		return target, rule.Code, true
	}
	return "", 0, false
}

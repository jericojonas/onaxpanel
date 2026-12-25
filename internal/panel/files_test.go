package panel

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nusapanel/internal/agentapi"
)

// startFakeAgent serves files.get with the given content and records other requests.
func startFakeAgent(t *testing.T, files map[string]string, seen chan<- agentapi.Request) *agentapi.Client {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "nusa-agent-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "a.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				request, err := agentapi.ReadRequest(bufio.NewReader(conn))
				if err != nil {
					return
				}
				if request.Op != "files.get" {
					seen <- request
					agentapi.WriteJSONLine(conn, agentapi.Response{OK: true, Data: json.RawMessage(`{"files":1}`)})
					return
				}
				content := files[request.Path]
				agentapi.WriteJSONLine(conn, agentapi.Response{OK: true, BodySize: int64(len(content))})
				conn.Write([]byte(content))
			}(conn)
		}
	}()
	return &agentapi.Client{Socket: socket}
}

func TestFileEditorReadAndCompress(t *testing.T) {
	handler := newTestHandler(t)
	root := t.TempDir()
	handler.config.ManagedRegistry = filepath.Join(root, "sites.json")
	registry := `{"version":1,"sites":[{"name":"nusa-s-aaaaaaaaaa","domain":"a.example","aliases":[],"uid":2001,"php":false,"https_redirect":false,"created_at":"2024-01-01T00:00:00Z"}]}`
	if err := os.WriteFile(handler.config.ManagedRegistry, []byte(registry), 0640); err != nil {
		t.Fatal(err)
	}
	seen := make(chan agentapi.Request, 4)
	handler.agent = startFakeAgent(t, map[string]string{
		"public/index.html": "<h1>Halo</h1>\n",
		"public/logo.png":   "\x89PNG\x00\x01",
		"public/big.txt":    strings.Repeat("a", maxEditableFileBytes+1),
	}, seen)
	owner := login(t, handler, "correct horse battery staple")
	read := func(path string) *httptest.ResponseRecorder {
		request := newTLSRequest(http.MethodGet, "panel.example", "/api/files/read?site=nusa-s-aaaaaaaaaa&path="+path, "")
		request.AddCookie(owner)
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		return recorder
	}

	response := read("public/index.html")
	var text struct {
		Content string `json:"content"`
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &text) != nil || text.Content != "<h1>Halo</h1>\n" {
		t.Fatalf("read text = %d %s", response.Code, response.Body.String())
	}
	if code := read("public/logo.png").Code; code != http.StatusUnsupportedMediaType {
		t.Fatalf("read binary = %d, want 415", code)
	}
	if code := read("public/big.txt").Code; code != http.StatusRequestEntityTooLarge {
		t.Fatalf("read large = %d, want 413", code)
	}

	handler.mfa.Enabled = true
	body := `{"action":"compress","site":"nusa-s-aaaaaaaaaa","path":"public/arsip.zip","paths":["public/index.html","public/css"]}`
	if response := mfaRequest(handler, owner, "/api/files", body); response.Code != http.StatusOK {
		t.Fatalf("compress = %d %s", response.Code, response.Body.String())
	}
	request := <-seen
	var sources []string
	if request.Op != "files.compress" || request.Path != "public/arsip.zip" || json.Unmarshal(request.Payload, &sources) != nil || len(sources) != 2 || sources[1] != "public/css" {
		t.Fatalf("agent request = %+v (%s)", request, request.Payload)
	}
}

package panel

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nusapanel/internal/managed"
)

func TestPHPPoolStatus(t *testing.T) {
	first := managed.Site{Name: "nusa-s-aaaaaaaaaa", PHP: true}
	second := managed.Site{Name: "nusa-s-bbbbbbbbbb", PHP: true}
	suspended := managed.Site{Name: "nusa-s-cccccccccc", PHP: true, Suspended: true}
	static := managed.Site{Name: "nusa-s-dddddddddd"}
	legacy := "/run/php/php8.3-fpm.sock"
	tests := []struct {
		name, legacy           string
		sites                  []managed.Site
		online                 map[string]bool
		state, detail, restart string
	}{
		{"unconfigured", "", []managed.Site{suspended, static}, nil, "not_configured", "Pool PHP-FPM per website belum dikonfigurasi", "php"},
		{"legacy online", legacy, nil, map[string]bool{legacy: true}, "online", "PHP 8.3", "php"},
		{"legacy offline", legacy, nil, nil, "offline", "PHP 8.3", "php"},
		{"managed online", "", []managed.Site{first, suspended, static}, map[string]bool{managed.FPMSocket(first.Name): true}, "online", "1 dari 1 pool PHP-FPM aktif", ""},
		{"mixed pools", legacy, []managed.Site{first, second}, map[string]bool{legacy: true, managed.FPMSocket(first.Name): true}, "degraded", "2 dari 3 pool PHP-FPM aktif", ""},
		{"managed offline", "", []managed.Site{first}, nil, "offline", "0 dari 1 pool PHP-FPM aktif", ""},
		{"duplicate socket", managed.FPMSocket(first.Name), []managed.Site{first}, map[string]bool{managed.FPMSocket(first.Name): true}, "online", "1 dari 1 pool PHP-FPM aktif", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state, detail, restart := phpPoolStatus(tt.legacy, tt.sites, func(socket string) bool { return tt.online[socket] })
			if state != tt.state || detail != tt.detail || restart != tt.restart {
				t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", state, detail, restart, tt.state, tt.detail, tt.restart)
			}
		})
	}
}

func TestPHPDashboardStatusReportsRegistryFailure(t *testing.T) {
	registry := filepath.Join(t.TempDir(), "sites.json")
	if err := os.WriteFile(registry, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}

	handler := &Handler{config: Config{ManagedRegistry: registry}, logger: log.New(io.Discard, "", 0)}
	status := handler.phpDashboardStatus()
	if status.State != "unknown" || status.Detail != "Daftar website tidak dapat dibaca." || status.Restart != "" {
		t.Fatalf("unexpected status for unreadable registry: %+v", status)
	}
}

func TestPHPDashboardStatusLoadsManagedRegistry(t *testing.T) {
	registry := filepath.Join(t.TempDir(), "sites.json")
	site := managed.Site{
		Name:   fmt.Sprintf("nusa-s-%016x", uint64(time.Now().UnixNano())),
		Domain: "test.example", UID: 2001, PHP: true,
	}
	data, err := json.Marshal(managed.Registry{Version: 1, Sites: []managed.Site{site}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registry, data, 0600); err != nil {
		t.Fatal(err)
	}
	handler := &Handler{config: Config{ManagedRegistry: registry}, logger: log.New(io.Discard, "", 0)}
	status := handler.phpDashboardStatus()
	if status.State != "offline" || status.Detail != "0 dari 1 pool PHP-FPM aktif" || status.Restart != "" {
		t.Fatalf("managed pool was not checked: %+v", status)
	}
}

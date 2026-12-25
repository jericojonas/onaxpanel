//go:build linux

package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"nusapanel/internal/managed"
)

func TestCronMatches(t *testing.T) {
	monday := time.Date(2025, 3, 3, 8, 30, 0, 0, time.UTC)
	cases := map[string]bool{
		"30 8 * * *":   true,
		"*/15 * * * *": true,
		"*/7 * * * *":  false,
		"30 8 * * 1-5": true,
		"30 8 * * 0,6": false,
		"30 8 3 * 0":   true, // day-of-month OR day-of-week
		"30 8 4 * 0":   false,
		"@hourly":      false,
		"30 8 * 3 7":   false,
		"30 8 * * 7,1": true,
		"not a cron":   false,
	}
	for schedule, want := range cases {
		if got := cronMatches(schedule, monday); got != want {
			t.Errorf("%q = %v, want %v", schedule, got, want)
		}
	}
}

// TestSandboxOnHost runs the real systemd-run sandbox; it needs root and an
// existing site account in NUSA_SANDBOX_ACCOUNT.
func TestSandboxOnHost(t *testing.T) {
	account := os.Getenv("NUSA_SANDBOX_ACCOUNT")
	if account == "" {
		t.Skip("NUSA_SANDBOX_ACCOUNT not set")
	}
	script := `id -u; echo "home=$HOME"; cat /etc/nusapanel/web.json >/dev/null 2>&1 && echo LEAK-etc || echo etc-blocked
ls /srv/nusapanel/sites 2>/dev/null | wc -l; ls /root >/dev/null 2>&1 && echo LEAK-root || echo root-blocked
touch "$TMPDIR/sandbox-probe" && rm "$TMPDIR/sandbox-probe" && echo tmp-ok
git ls-remote https://github.com/git/git HEAD >/dev/null 2>&1 && echo net-ok || echo net-fail
curl -s -m 3 http://127.0.0.1/ >/dev/null 2>&1 && echo LEAK-localhost || echo localhost-blocked`
	output, err := sandbox(managed.Site{Name: account}, sandboxOptions{ident: "nusa-test", runtime: time.Minute, wait: true, pipe: true}, "/bin/sh", "-c", script)
	t.Logf("output:\n%s", output)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"etc-blocked", "root-blocked", "tmp-ok", "net-ok", "localhost-blocked"} {
		if !strings.Contains(output, want) {
			t.Errorf("missing %q", want)
		}
	}
}

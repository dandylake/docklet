package server

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docklet/internal/logring"
	"docklet/internal/state"
)

// What the full harness's server sees as its environment and log.
var (
	testEnv  []string
	testLogs = logring.New(logring.Keep)
)

func TestAbout(t *testing.T) {
	h, _ := fullHarness(t)
	if r := h.browser().do("GET", "/api/about", nil); r.status != 401 {
		t.Fatalf("without a session: %d", r.status)
	}
	b := h.claim()
	res := b.raw("GET", "/api/about", "")
	defer res.Body.Close()
	var a About
	json.NewDecoder(res.Body).Decode(&a)
	rows := map[string]string{}
	for _, r := range a.System {
		rows[r.Label] = r.Value
	}
	if rows["Docker CLI"] != "29.4.0" || rows["Docker Compose"] != "2.40.3" {
		t.Fatalf("tools: %v", rows)
	}
	if !strings.Contains(rows["Docker Engine"], " · API ") || rows["Hosts"] != "1 (1 online)" || rows["Panel uptime"] != "0 minutes" ||
		!strings.HasPrefix(rows["State directory"], h.dir+" · ") || !strings.HasPrefix(rows["Go runtime"], "go") {
		t.Fatalf("rows: %v", rows)
	}
	if a.Version == "" || a.Update.State != "unchecked" {
		t.Fatalf("%+v", a)
	}
}

func TestDiagnosticsHoldNoSecrets(t *testing.T) {
	const (
		envPassword = "env-password-0451-xyz"
		envSecret   = "env-cookie-secret-77f1a9"
	)
	testEnv = []string{"DOCKLET_PASSWORD=" + envPassword, "DOCKLET_SECRET=" + envSecret, "DOCKLET_EMAIL=boss@example.com",
		"DOCKLET_ROOTS=files=/data", "DOCKER_HOST=unix:///var/run/docker.sock", "HOME=/root", "AWS_SECRET=elsewhere"}
	t.Cleanup(func() { testEnv = nil })
	fmt.Fprintf(testLogs, "level=INFO msg=\"something logged %s by mistake\"\n", envSecret)

	h, _ := fullHarness(t)
	b := h.claim()
	_, codes := h.enable2FA(b)
	var st state.State
	h.store.View(func(s *state.State) { st = *s; adm := *s.Admin; st.Admin = &adm })
	raw, _ := os.ReadFile(filepath.Join(h.dir, state.FileName))

	res := b.raw("GET", "/api/about/diagnostics", "")
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	text := string(body)
	if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") ||
		!strings.Contains(res.Header.Get("Content-Disposition"), "docklet-diagnostics-") {
		t.Fatalf("%d %v", res.StatusCode, res.Header)
	}
	for _, want := range []string{"== System ==", "Docker CLI: 29.4.0", "== Settings ==", "Time format: 24h",
		"Set (values left out): DOCKER_HOST, DOCKLET_EMAIL, DOCKLET_PASSWORD, DOCKLET_ROOTS, DOCKLET_SECRET", "something logged [removed] by mistake"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q", want)
		}
	}
	secrets := map[string]string{
		"password hash":      st.Admin.PasswordHash,
		"TOTP secret":        st.Admin.TOTP.Secret,
		"cookie key":         st.Secret,
		"admin password":     password,
		"env password":       envPassword,
		"env secret":         envSecret,
		"env email":          "boss@example.com",
		"other env":          "elsewhere",
		"session cookie":     b.cookies[cookieSession].Value,
		"admin email":        email,
		"docker socket path": "unix:///var/run/docker.sock",
	}
	for _, c := range codes {
		secrets["recovery code "+c] = c
	}
	for _, rc := range st.Admin.Recovery {
		secrets["recovery hash"] = rc.Hash
	}
	for _, se := range st.Sessions {
		secrets["session id"] = se.ID
	}
	for name, v := range secrets {
		if v == "" {
			t.Fatalf("%s is empty: the test checks nothing", name)
		}
		if strings.Contains(text, v) {
			t.Errorf("diagnostics hold the %s", name)
		}
	}
	if !strings.Contains(string(raw), st.Admin.PasswordHash) {
		t.Fatal("state file doesn't hold the hash: the test is wrong")
	}
}

package server

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"docklet/internal/agent"
	"docklet/internal/cli"
	"docklet/internal/config"
	"docklet/internal/httpx"
	"docklet/internal/settings"
	"docklet/internal/updates"
	"docklet/internal/version"
)

func (s *Server) aboutRoutes() {
	s.mux.Handle("GET /api/about", s.authed(s.handleAbout))
	s.mux.Handle("GET /api/about/diagnostics", s.authed(s.handleDiagnostics))
}

// Row is one line of About's System list.
type Row struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// About is GET /api/about.
type About struct {
	Version string         `json:"version"`
	Commit  string         `json:"commit,omitempty"`
	Date    string         `json:"date,omitempty"` // YYYY-MM-DD
	Update  updates.Status `json:"update"`
	System  []Row          `json:"system"`
}

func (s *Server) handleAbout(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, s.about(r.Context()))
}

func (s *Server) about(ctx context.Context) About {
	return About{Version: version.Version, Commit: version.Commit, Date: version.Date, Update: s.updateStatus(), System: s.systemRows(ctx)}
}

// systemRows are About's System list. Each fact is looked up at most a few seconds;
// what can't be found reads "unknown" with the reason.
func (s *Server) systemRows(ctx context.Context) []Row {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var (
		wg              sync.WaitGroup
		engine          string
		cliVer, compose string
		hostsLine       string
	)
	wg.Add(3)
	go func() { defer wg.Done(); engine = s.engineVersion(ctx) }()
	go func() { defer wg.Done(); cliVer, compose = s.toolVersions(ctx) }()
	go func() { defer wg.Done(); hostsLine = s.hostsOnline(ctx) }()
	wg.Wait()

	rows := []Row{
		{"Panel uptime", uptime(time.Since(s.started))},
		{"Docker Engine", engine},
		{"Docker CLI", cliVer},
		{"Docker Compose", compose},
		{"Go runtime", runtime.Version() + " · " + runtime.GOOS + "/" + runtime.GOARCH},
		{"State directory", s.cfg.StateDir + " · " + humanBytes(dirSize(s.cfg.StateDir))},
		{"File roots", fileRoots(s.cfg.Roots)},
		{"Stacks folder", s.cfg.Stacks},
		{"Hosts", hostsLine},
	}
	if u := s.currentSettings().PublicURL; u != "" {
		rows = append(rows, Row{"Public URL", u})
	}
	return rows
}

func fileRoots(roots []config.Root) string {
	var parts []string
	for _, r := range roots {
		parts = append(parts, r.Name+"="+r.Path)
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " · ")
}

// engineVersion asks the local Docker: "27.3.1 · API 1.47".
func (s *Server) engineVersion(ctx context.Context) string {
	if s.hosts == nil {
		return "unknown"
	}
	h, ok := s.hosts.Get("local")
	if !ok {
		return "unknown"
	}
	var v struct{ Version, ApiVersion string }
	if err := h.GetJSON(ctx, "/docker/version", &v); err != nil || v.Version == "" {
		return "unreachable"
	}
	return v.Version + " · API " + v.ApiVersion
}

// toolVersions runs the bundled CLI: `docker version` for the client and
// `docker compose version --short`.
func (s *Server) toolVersions(ctx context.Context) (string, string) {
	if s.cli == nil {
		return "not bundled", "not bundled"
	}
	one := func(args ...string) string {
		var out []string
		code, err := s.cli.Run(ctx, "", args, func(l cli.Line) {
			if l.Stream == cli.Stdout && strings.TrimSpace(l.Text) != "" {
				out = append(out, strings.TrimSpace(l.Text))
			}
		})
		if err != nil || code != 0 || len(out) == 0 {
			return "not found"
		}
		return out[0]
	}
	var cliVer, compose string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); cliVer = one("version", "--format", "{{.Client.Version}}") }()
	go func() { defer wg.Done(); compose = one("compose", "version", "--short") }()
	wg.Wait()
	return cliVer, compose
}

// hostsOnline: "3 (2 online)". A host is online when its agent answers.
func (s *Server) hostsOnline(ctx context.Context) string {
	if s.hosts == nil {
		return "0"
	}
	list := s.hosts.List()
	online := 0
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, h := range list {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var st agent.Status
			if h.GetJSON(ctx, "/status", &st) == nil {
				mu.Lock()
				online++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return fmt.Sprintf("%d (%d online)", len(list), online)
}

// uptime: "12 days 4 hours", "3 hours 12 minutes", "5 minutes".
func uptime(d time.Duration) string {
	m := int(d.Minutes())
	days, hours, mins := m/1440, m/60%24, m%60
	unit := func(n int, s string) string {
		if n == 1 {
			return "1 " + s
		}
		return fmt.Sprintf("%d %ss", n, s)
	}
	switch {
	case days > 0:
		return unit(days, "day") + " " + unit(hours, "hour")
	case hours > 0:
		return unit(hours, "hour") + " " + unit(mins, "minute")
	default:
		return unit(mins, "minute")
	}
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// ---- diagnostics ----

// handleDiagnostics is one plain-text file to read before attaching it to an issue:
// versions, system rows, update status, settings, the names of the variables that
// are set, and Docklet's recent log. Never secrets, session data, the activity log
// or any environment value.
func (s *Server) handleDiagnostics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="docklet-diagnostics-`+time.Now().UTC().Format("2006-01-02")+`.txt"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(s.diagnostics(r.Context())))
}

func (s *Server) diagnostics(ctx context.Context) string {
	a := s.about(ctx)
	var b strings.Builder
	line := func(f string, args ...any) { fmt.Fprintf(&b, f+"\n", args...) }
	section := func(title string) { line("\n== %s ==", title) }

	line("Docklet diagnostics, made %s", time.Now().UTC().Format("2006-01-02 15:04:05 UTC"))
	line("Passwords, 2FA secrets, recovery codes, session tokens, keys and environment values are left out.")

	section("Version")
	line("Docklet %s", a.Version)
	line("Build: %s", orNone(a.Commit, "development build"))
	line("Released: %s", orNone(a.Date, "unknown"))

	section("System")
	for _, r := range a.System {
		line("%s: %s", r.Label, r.Value)
	}

	section("Updates")
	u := a.Update
	line("Daily check: %s", map[bool]string{true: "on", false: "off"}[u.Enabled])
	line("State: %s", u.State)
	if u.Latest != "" {
		line("Latest release: %s", u.Latest)
	}
	if u.CheckedAt != nil {
		line("Checked: %s", u.CheckedAt.UTC().Format(time.RFC3339))
	}
	if u.Error != "" {
		line("Last check failed: %s", u.Error)
	}

	section("Settings")
	cur := s.currentSettings()
	vals := settingsValues(cur)
	for _, l := range settings.Labels {
		line("%s: %s", l.Label, vals[l.Key])
	}

	section("Environment")
	names := s.envNames()
	if len(names) == 0 {
		line("No DOCKLET_ or DOCKER_HOST variables are set.")
	} else {
		line("Set (values left out): %s", strings.Join(names, ", "))
	}
	line("Trusted proxies: %d", len(s.cfg.TrustedProxies))

	logs := s.logLines()
	section(fmt.Sprintf("Docklet's log, last %d lines", len(logs)))
	for _, l := range logs {
		line("%s", l)
	}
	return b.String()
}

func orNone(s, none string) string {
	if s == "" {
		return none
	}
	return s
}

func settingsValues(st settings.Settings) map[string]string {
	onOff := func(b bool) string { return map[bool]string{true: "on", false: "off"}[b] }
	return map[string]string{
		"displayName":      orNone(st.DisplayName, "(Docker's host name)"),
		"publicUrl":        orNone(st.PublicURL, "(not set)"),
		"timeZone":         orNone(st.TimeZone, "(each browser's own)"),
		"timeFormat":       st.TimeFormat,
		"showHidden":       onOff(st.ShowHidden),
		"openInEditor":     onOff(st.OpenInEditor),
		"confirmOverwrite": onOff(st.ConfirmOverwrite),
		"maxEditMB":        fmt.Sprintf("%d MB", st.MaxEditMB),
		"downloadFormat":   st.DownloadFormat,
		"checkUpdates":     onOff(st.CheckUpdates),
	}
}

// envNames are the names of the DOCKLET_ variables and DOCKER_HOST that are set.
func (s *Server) envNames() []string {
	var out []string
	for _, kv := range s.environ() {
		k, v, _ := strings.Cut(kv, "=")
		if (strings.HasPrefix(k, "DOCKLET_") || k == "DOCKER_HOST") && v != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) environ() []string {
	if s.env != nil {
		return s.env()
	}
	return os.Environ()
}

// sensitiveEnv names variables whose values must never show, even in a log line.
func sensitiveEnv(k string) bool {
	for _, w := range []string{"PASSWORD", "SECRET", "TOKEN", "KEY", "EMAIL"} {
		if strings.Contains(k, w) {
			return true
		}
	}
	return false
}

// logLines are the ring's lines with the values of secret variables (DOCKLET_PASSWORD,
// DOCKLET_SECRET, …) blanked out, in case one was ever logged.
func (s *Server) logLines() []string {
	if s.logs == nil {
		return nil
	}
	var secrets []string
	for _, kv := range s.environ() {
		k, v, _ := strings.Cut(kv, "=")
		if sensitiveEnv(k) && len(v) >= 4 {
			secrets = append(secrets, v)
		}
	}
	lines := s.logs.Lines()
	for i, l := range lines {
		for _, sec := range secrets {
			l = strings.ReplaceAll(l, sec, "[removed]")
		}
		lines[i] = l
	}
	return lines
}

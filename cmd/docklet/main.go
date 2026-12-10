// Command docklet is a lightweight self-hosted Docker manager.
//
//	docklet              run the panel (with the built-in local agent)
//	docklet reset-2fa    turn off two-factor sign-in for the admin
//	docklet reset-password  clear a forgotten password and print a code to choose a new one
//	docklet agent ...    agent mode: serve this machine to a panel elsewhere
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/alerts"
	"docklet/internal/auth"
	"docklet/internal/cli"
	"docklet/internal/config"
	"docklet/internal/docker"
	"docklet/internal/hostmetrics"
	"docklet/internal/hosts"
	"docklet/internal/imageupdates"
	"docklet/internal/jobs"
	"docklet/internal/live"
	"docklet/internal/logring"
	"docklet/internal/registry"
	"docklet/internal/server"
	"docklet/internal/settings"
	"docklet/internal/state"
	"docklet/internal/stream"
	"docklet/internal/templates"
	"docklet/internal/updates"
	"docklet/internal/version"
	"docklet/web"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "reset-2fa":
			if err := reset2FA(); err != nil {
				fmt.Fprintln(os.Stderr, "docklet reset-2fa:", err)
				os.Exit(1)
			}
			return
		case "reset-password":
			if err := resetPassword(); err != nil {
				fmt.Fprintln(os.Stderr, "docklet reset-password:", err)
				os.Exit(1)
			}
			return
		case "agent":
			if err := runAgent(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "docklet agent:", err)
				os.Exit(1)
			}
			return
		case "self-replace": // Update Docklet's helper; not for people
			if err := runSelfReplace(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "docklet self-replace:", err)
				os.Exit(1)
			}
			return
		case "version", "--version", "-v":
			fmt.Println(version.Version)
			return
		case "-h", "--help", "help":
			fmt.Println("usage: docklet [agent --panel <url> | reset-2fa | reset-password | version]")
			return
		default:
			fmt.Fprintf(os.Stderr, "docklet: unknown command %q\n", os.Args[1])
			os.Exit(2)
		}
	}
	if err := runPanel(); err != nil {
		fmt.Fprintln(os.Stderr, "docklet:", err)
		os.Exit(1)
	}
}

// logs keeps Docklet's last log lines for the diagnostics file on Settings · About.
var logs = logring.New(logring.Keep)

func newLogger(dev bool) *slog.Logger {
	level := slog.LevelInfo
	if dev {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(io.MultiWriter(os.Stderr, logs), &slog.HandlerOptions{Level: level}))
}

func runPanel() error {
	started := time.Now()
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	log := newLogger(cfg.Dev)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store, err := state.Open(cfg.StateDir)
	if err != nil {
		return err
	}
	act := activity.Open(cfg.StateDir)
	tpl, err := templates.Open(templatesDir(cfg))
	if err != nil {
		return err
	}
	imgUpdates, err := imageupdates.Open(cfg.StateDir)
	if err != nil {
		return err
	}
	authSvc, err := auth.New(auth.Options{Store: store, Secret: cfg.Secret, PresetEmail: cfg.Email,
		PresetPassword: cfg.Password, Activity: act, Log: log})
	if err != nil {
		return err
	}
	if code, exp, ok := authSvc.SetupCode(); ok {
		printSetupCode(code, exp)
	}

	dc, err := docker.New(cfg.DockerHost)
	if err != nil {
		return err
	}
	rc := runConfig(cfg)
	registry := hosts.NewRegistry()
	var local *agent.Agent
	if cfg.LocalAgent {
		local = agent.New(dc, log)
		local.EnableFiles(filesConfig(cfg))
		local.EnableRun(rc)
		local.SetSelf(agent.Self{Ref: rc.Self, StateDir: cfg.StateDir})
		registry.Add(&hosts.Host{ID: hosts.LocalID, Name: "local", Local: true, Transport: hosts.InProcess(local)})
		if st := local.Status(ctx); st.Reachable {
			log.Info("docker reachable", "host", cfg.DockerHost, "version", st.DockerVersion, "name", st.Name)
		} else {
			log.Warn("can't reach docker yet; pages will show the problem until it comes back", "host", cfg.DockerHost, "err", st.Error)
		}
		local.Start(ctx, metricSources(cfg, local))
	} else {
		log.Info("no built-in agent (DOCKLET_LOCAL_AGENT=off): only remote hosts")
	}
	producers := &live.Producers{Hosts: registry, Log: log}
	hub := stream.New(stream.Options{Router: func(topic string) (stream.RunFunc, error) {
		if server.PublishedTopic(topic) { // published by the jobs manager; nothing to run
			return func(ctx context.Context, _ stream.Emit) { <-ctx.Done() }, nil
		}
		return producers.Route(topic)
	}, Log: log})
	defer hub.Close()
	hostNames := server.NewHostNames(registry)
	alertStore, err := alerts.OpenStore(cfg.StateDir)
	if err != nil {
		return err
	}
	keys := authSvc.Keys()
	alertStore.Seal = func(v string) (string, error) { return keys.Seal("alerts", []byte(v)), nil }
	alertStore.Open = func(v string) (string, error) { b, err := keys.Open("alerts", v); return string(b), err }
	alertEngine := alerts.NewEngine(alertStore, log)
	var srv *server.Server
	jobMgr := jobs.New(ctx, jobs.Options{
		Publish: func(j jobs.Job) { hub.Publish(server.JobsTopic, "job", j) },
		Line:    func(id string, l jobs.Line) { hub.Publish(server.JobTopicPrefix+id, "line", l) },
		Finished: func(j jobs.Job) {
			server.JobFinished(act, hostNames)(j)
			if srv != nil {
				srv.JobAlerts(nil)(j)
			}
		},
	})

	settingsStore := settings.NewStore(store)
	checker := updates.New(version.Version, func() bool { return settingsStore.Get().CheckUpdates })
	go checker.Run(ctx)
	srv = server.New(server.Options{Config: cfg, Log: log, UI: web.Dist(), Auth: authSvc, Hub: hub, Hosts: registry, Jobs: jobMgr, Activity: act,
		HostNames: hostNames, HostLabel: hostLabel(local), Settings: settingsStore, Updates: checker,
		CLI: rc.CLI, Started: started, Logs: logs, Self: rc.Self, HostStore: hosts.NewStore(store), Templates: tpl, ImageUpdates: imgUpdates,
		Alerts: alertEngine, AlertStore: alertStore})
	hs := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: SSE, log follows and exec responses are long-lived.
	}
	go srv.WatchNotices(ctx)
	go srv.WatchHosts(ctx)
	go srv.RunUpdateChecks(ctx)
	go srv.ResumeDockletUpdate(ctx)
	srv.WireAlerts(ctx)
	go alertEngine.Run(ctx)
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("docklet listening", "addr", cfg.Addr, "version", version.Version)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Agent links are hijacked connections, which Shutdown leaves alone.
	srv.CloseLinks()
	if err := hs.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

// metricSources decides where the dashboard's machine figures come from. In a
// container, the host's network counters need the host's /proc mounted (read-only) at
// DOCKLET_HOST_PROC, and disk free needs Docker's data folder mounted at
// DOCKLET_DOCKER_ROOT. Run straight on the host, Docklet reads them directly.
func metricSources(cfg *config.Config, a *agent.Agent) hostmetrics.Sources {
	_, err := os.Stat("/.dockerenv")
	inContainer := err == nil
	exists := func(p string) bool { _, err := os.Stat(p); return p != "" && err == nil }
	src := hostmetrics.Sources{
		Stat:     "/proc/stat",
		Meminfo:  "/proc/meminfo",
		NetHint:  "Docklet can't see the machine's network. Mount the host's /proc read-only: -v /proc:" + cfg.HostProc + ":ro",
		DiskHint: "Docklet can't see the disk Docker keeps its data on. Mount it read-only: -v /var/lib/docker:" + cfg.DockerRoot + ":ro",
	}
	switch hostNet := filepathJoin(cfg.HostProc, "1/net/dev"); {
	case exists(hostNet):
		src.NetDev = hostNet
	case !inContainer:
		src.NetDev = "/proc/net/dev"
	}
	src.DiskPath = func() string {
		if exists(cfg.DockerRoot) {
			return cfg.DockerRoot
		}
		if root := a.DockerRootDir(); !inContainer && exists(root) {
			return root
		}
		return ""
	}
	return src
}

// runConfig sets up the Run dialog's CLI. Its settings and plugins live in the
// state folder; the host's listening ports are read where the dashboard reads the
// network; inside a container, Docklet's own mounts map host paths.
func runConfig(cfg *config.Config) agent.RunConfig {
	_, err := os.Stat("/.dockerenv")
	inContainer := err == nil
	rc := agent.RunConfig{CLI: &cli.Runner{DockerHost: cfg.DockerHost, ConfigDir: filepathJoin(cfg.StateDir, "docker")}, Backups: cfg.Backups}
	if base := strings.TrimSuffix(cfg.RegistryURL, "/"); base != "" {
		rc.Registry = &registry.Client{Base: func(r string) string { return base + "/" + r }}
	}
	if _, err := os.Stat(filepathJoin(cfg.HostProc, "1/net/tcp")); err == nil {
		rc.HostProc = cfg.HostProc
	} else if !inContainer {
		rc.HostProc = "/proc"
	}
	if inContainer {
		rc.Self = agent.OwnContainer()
	}
	return rc
}

func filepathJoin(dir, rel string) string { return strings.TrimSuffix(dir, "/") + "/" + rel }

// printSetupCode writes the one-time setup code to the logs. The setup screen tells
// people to find it with: docker logs docklet 2>&1 | grep "Setup code"
func printSetupCode(code string, expires time.Time) {
	fmt.Fprint(os.Stderr, setupBox(code, expires))
}

// setupBox draws the setup code in a box sized to its lines. The expiry names its
// time zone, since a container's clock is often UTC while its reader's isn't.
func setupBox(code string, expires time.Time) string {
	return box([]string{
		"Setup code: " + code,
		"Open Docklet in a browser and enter this code to claim the",
		"install. It expires at " + expires.Format("15:04 MST") + " (in " + untilText(time.Until(expires)) + ")",
		"or when setup ends.",
	})
}

// box draws lines in a frame sized to the longest.
func box(lines []string) string {
	w := 0
	for _, l := range lines {
		w = max(w, utf8.RuneCountInString(l))
	}
	var b strings.Builder
	b.WriteString("\n  ┌" + strings.Repeat("─", w+4) + "┐\n")
	for _, l := range lines {
		b.WriteString("  │  " + l + strings.Repeat(" ", w-utf8.RuneCountInString(l)) + "  │\n")
	}
	b.WriteString("  └" + strings.Repeat("─", w+4) + "┘\n\n")
	return b.String()
}

func untilText(d time.Duration) string {
	m := int(d.Round(time.Minute).Minutes())
	if m >= 60 && m%60 == 0 {
		if m == 60 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", m/60)
	}
	if m == 1 {
		return "1 minute"
	}
	return fmt.Sprintf("%d minutes", m)
}

// reset2FA turns off two-factor sign-in, for an admin who lost both the authenticator
// and the recovery codes. Run it on the server: docker exec docklet docklet reset-2fa
func reset2FA() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	store, err := state.Open(cfg.StateDir)
	if err != nil {
		return err
	}
	changed, err := auth.Reset2FA(store, activity.Open(cfg.StateDir))
	if err != nil {
		return err
	}
	if !changed {
		fmt.Println("Two-factor sign-in was already off.")
		return nil
	}
	fmt.Println("Two-factor sign-in is off. Sign in with your password, then set it up again in Settings.")
	return nil
}

// resetPassword clears a forgotten password and prints a one-time code. The sign-in
// screen asks for it before a new password can be chosen. Run it on the server:
// docker exec docklet docklet reset-password
func resetPassword() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	store, err := state.Open(cfg.StateDir)
	if err != nil {
		return err
	}
	code, expires, twoFactor, err := auth.ResetPassword(store, activity.Open(cfg.StateDir), time.Now())
	if err != nil {
		return err
	}
	fmt.Print(resetBox(code, expires))
	fmt.Println("The password is cleared and every session is signed out.")
	if twoFactor {
		fmt.Println("Two-factor sign-in stays on: after choosing the password, sign in with your authenticator code.")
	}
	return nil
}

func resetBox(code string, expires time.Time) string {
	return box([]string{
		"Reset code: " + code,
		"Open Docklet in a browser, enter this code and choose a new",
		"password. It expires at " + expires.Format("15:04 MST") + " (in " + untilText(time.Until(expires)) + ").",
	})
}

// hostLabel names this machine on the sign-in screen: Docker's host name, cached, or
// the OS host name when Docker can't be reached.
func hostLabel(a *agent.Agent) func() string {
	var mu sync.Mutex
	var name string
	var at time.Time
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		if name != "" && time.Since(at) < 5*time.Minute {
			return name
		}
		if a == nil { // no built-in agent
			h, _ := os.Hostname()
			return h
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if st := a.Status(ctx); st.Name != "" {
			name, at = st.Name, time.Now()
			return name
		}
		h, _ := os.Hostname()
		return h
	}
}

// filesConfig is the local agent's Files setup from the panel's settings.
func filesConfig(cfg *config.Config) agent.FilesConfig {
	fc := agent.FilesConfig{Stacks: cfg.Stacks, MaxEdit: int64(cfg.MaxEditMB) << 20, StateDir: cfg.StateDir,
		// Outside a container (development), helpers use the base of Docklet's image.
		HelperImage: "alpine:3.22"}
	taken := false
	for _, r := range cfg.Roots {
		fc.Roots = append(fc.Roots, agent.NamedDir{Name: r.Name, Path: r.Path})
		taken = taken || r.Name == "templates"
	}
	if !taken { // so a template's Edit opens its compose.yaml in the editor
		fc.Roots = append(fc.Roots, agent.NamedDir{Name: "templates", Path: templatesDir(cfg)})
	}
	return fc
}

// templatesDir is where the panel keeps Compose templates.
func templatesDir(cfg *config.Config) string { return filepathJoin(cfg.StateDir, "templates") }

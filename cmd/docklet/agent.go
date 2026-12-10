package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"docklet/internal/agent"
	"docklet/internal/agentmode"
	"docklet/internal/config"
	"docklet/internal/docker"
	"docklet/internal/version"
)

const agentUsage = `usage: docklet agent --panel <url> [--token <join token>] [--name <name>]

Runs Docklet as an agent for this machine: it connects out to the panel and
serves this machine's Docker and files over that connection. It opens no port.

  --panel   the panel's address, e.g. https://docklet.example.com (DOCKLET_PANEL)
  --token   the single-use join token from Settings · Hosts (DOCKLET_TOKEN);
            only needed the first time
  --name    this machine's name, as given on Settings · Hosts (DOCKLET_NAME)

The credential the panel gives back is kept in DOCKLET_STATE (default /state).
DOCKLET_PANEL_CA trusts an extra certificate, for a panel on self-signed HTTPS.
`

// runAgent is agent mode: `docklet agent --panel <url> --token <t> --name <n>`.
func runAgent(args []string) error {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, agentUsage) }
	panel := fs.String("panel", os.Getenv("DOCKLET_PANEL"), "")
	token := fs.String("token", os.Getenv("DOCKLET_TOKEN"), "")
	name := fs.String("name", os.Getenv("DOCKLET_NAME"), "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected %q; see docklet agent --help", fs.Arg(0))
	}
	if strings.TrimSpace(*panel) == "" {
		return errors.New("give the panel's address with --panel, e.g. --panel https://docklet.example.com")
	}
	if _, err := agentmode.ConnectURL(*panel); err != nil {
		return err
	}
	cfg, err := agentConfig(os.Getenv)
	if err != nil {
		return err
	}
	tlsConf, err := panelTLS(os.Getenv("DOCKLET_PANEL_CA"))
	if err != nil {
		return err
	}
	log := newLogger(cfg.Dev)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dc, err := docker.New(cfg.DockerHost)
	if err != nil {
		return err
	}
	a := agent.New(dc, log)
	fc := filesConfig(cfg)
	a.EnableFiles(fc)
	rc := runConfig(cfg)
	a.EnableRun(rc)
	a.SetSelf(agent.Self{Ref: rc.Self, StateDir: cfg.StateDir})
	if st := a.Status(ctx); st.Reachable {
		log.Info("docker reachable", "host", cfg.DockerHost, "version", st.DockerVersion, "name", st.Name)
	} else {
		log.Warn("can't reach docker yet; the panel will show the problem until it comes back", "host", cfg.DockerHost, "err", st.Error)
	}
	a.Start(ctx, metricSources(cfg, a))
	roots := make([]string, len(fc.Roots))
	for i, r := range fc.Roots {
		roots[i] = r.Name + "=" + r.Path
	}
	log.Info("docklet agent starting", "panel", *panel, "version", version.Version, "roots", strings.Join(roots, ","), "stacks", fc.Stacks)
	err = agentmode.Run(ctx, agentmode.Options{
		Panel: strings.TrimSpace(*panel), Token: *token, Name: *name, StateDir: cfg.StateDir, Version: version.Version,
		Handler: a, TLS: tlsConf, Log: log, HealthFile: agentmode.HealthFile,
		EngineID: func(ctx context.Context) string { return a.Status(ctx).EngineID },
	})
	if errors.Is(err, agentmode.ErrNoCredential) {
		return errors.New("this agent hasn't joined a panel yet. Add the machine on Settings · Hosts and run the command shown there, with its --token")
	}
	return err
}

// agentConfig is the panel's configuration read for an agent: host folders and the
// stacks folder come from what's mounted. With /srv mounted (the join command's
// "host folders and stacks"), it's the folder `srv` and stacks in /srv/stacks.
func agentConfig(getenv func(string) string) (*config.Config, error) {
	cfg, err := config.Load(getenv)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(getenv("DOCKLET_ROOTS")) == "" {
		cfg.Roots = nil
		if fi, err := os.Stat("/srv"); err == nil && fi.IsDir() {
			cfg.Roots = []config.Root{{Name: "srv", Path: "/srv"}}
		}
	}
	return cfg, nil
}

// panelTLS trusts the system's roots plus, for a panel on self-signed HTTPS, the
// certificate at path. There's no switch to skip the check: the link carries root
// on this machine.
func panelTLS(path string) (*tls.Config, error) {
	if path == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("DOCKLET_PANEL_CA: %w", err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("DOCKLET_PANEL_CA: %s holds no PEM certificate", path)
	}
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, nil
}

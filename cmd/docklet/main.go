// Command docklet is a lightweight self-hosted Docker manager.
//
//	docklet              run the panel (with the built-in local agent)
//	docklet reset-2fa    turn off two-factor sign-in for the admin
//	docklet agent ...    agent mode (milestone 5)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"docklet/internal/config"
	"docklet/internal/server"
	"docklet/internal/version"
	"docklet/web"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "agent":
			fmt.Fprintln(os.Stderr, "docklet agent: agent mode arrives in a later release")
			os.Exit(2)
		case "version", "--version", "-v":
			fmt.Println(version.Version)
			return
		case "-h", "--help", "help":
			fmt.Println("usage: docklet [reset-2fa | version]")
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

func newLogger(dev bool) *slog.Logger {
	level := slog.LevelInfo
	if dev {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
}

func runPanel() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	log := newLogger(cfg.Dev)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	srv := server.New(server.Options{Config: cfg, Log: log, UI: web.Dist()})
	hs := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: SSE, log follows and exec responses are long-lived.
	}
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
	if err := hs.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"docklet/internal/agent"
	"docklet/internal/docker"
)

// runSelfReplace is the helper Update Docklet starts (see agent/self_update.go):
// `docklet self-replace --container <id> --image <ref>` moves Docklet's container to
// the new image, or puts it back. Its last line is the outcome, as JSON, which the
// agent reads back from its logs.
func runSelfReplace(args []string) error {
	fs := flag.NewFlagSet("self-replace", flag.ContinueOnError)
	id := fs.String("container", "", "")
	image := fs.String("image", "", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *id == "" || *image == "" {
		return errors.New("usage: docklet self-replace --container <id> --image <ref>")
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	dc, err := docker.New(host)
	if err != nil {
		return err
	}
	// Stopping the old container mustn't stop this one: ignore the signals that
	// would, and finish.
	signal.Ignore(os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	a := agent.New(dc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	log.Info("replacing docklet's container", "container", *id, "image", *image)
	out := struct {
		Outcome string `json:"outcome"`
		Message string `json:"message,omitempty"`
	}{Outcome: "done"}
	if err := a.Replace(context.Background(), *id, *image); err != nil {
		out.Outcome, out.Message = "failed", err.Error()
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

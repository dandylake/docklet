package fakedocker

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"docklet/internal/docker"
)

// Start runs an engine on a temp socket and returns a client for it.
func start(t *testing.T) (*Engine, *docker.Client) {
	t.Helper()
	e := New()
	sock := filepath.Join(t.TempDir(), "d.sock")
	go e.Serve(sock)
	c, _ := docker.New("unix://" + sock)
	for i := 0; i < 100; i++ {
		if c.Ping(context.Background()) == nil {
			return e, c
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("fake engine didn't start")
	return nil, nil
}

func TestFakeEngineWithClient(t *testing.T) {
	_, c := start(t)
	ctx := context.Background()
	list, err := c.Containers(ctx, true)
	if err != nil || len(list) != 14 {
		t.Fatalf("list: %d %v", len(list), err)
	}
	ins, err := c.Inspect(ctx, "nextcloud")
	if err != nil || ins.State.Health == nil || ins.State.Health.FailingStreak != 3 {
		t.Fatalf("inspect: %+v %v", ins.State, err)
	}
	var lines []docker.Line
	c.Logs(ctx, "nextcloud", docker.LogOptions{Tail: "500", Stdout: true, Stderr: true, Timestamps: true}, func(l docker.Line) error {
		lines = append(lines, l)
		return nil
	})
	if len(lines) != 14 || lines[4].Stream != "err" || lines[0].Time == "" {
		t.Fatalf("logs: %d lines, %+v", len(lines), lines[:1])
	}
	var out strings.Builder
	code, err := c.Exec(ctx, "nextcloud", docker.ExecConfig{Cmd: []string{"sh", "-c", "redis-cli ping"}}, func(f docker.Frame) error {
		out.Write(f.Data)
		return nil
	})
	if err != nil || code != 127 || !strings.Contains(out.String(), "not found") {
		t.Fatalf("exec: %d %v %q", code, err, out.String())
	}
	sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var s []docker.Sample
	c.Stats(sctx, "nextcloud", func(x docker.Sample) {
		s = append(s, x)
		if len(s) == 2 {
			cancel()
		}
	})
	if len(s) < 2 || s[1].CPU < 1 || s[1].CPU > 2.2 || s[1].MemLimit != 1536<<20 {
		t.Fatalf("stats: %+v", s)
	}
}

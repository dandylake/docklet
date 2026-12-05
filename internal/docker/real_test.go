package docker

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestRealEngine runs against the local Docker when DOCKLET_REAL_DOCKER=1. It creates
// and removes one container named docklet-test-client from alpine:latest.
func TestRealEngine(t *testing.T) {
	if os.Getenv("DOCKLET_REAL_DOCKER") != "1" {
		t.Skip("set DOCKLET_REAL_DOCKER=1 to run against the local engine")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := New("unix:///var/run/docker.sock")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	name := "docklet-test-client"
	_ = c.JSON(ctx, "DELETE", "/containers/"+name, map[string][]string{"force": {"1"}}, nil, nil)
	var created struct{ Id string }
	err = c.JSON(ctx, "POST", "/containers/create", map[string][]string{"name": {name}}, map[string]any{
		"Image": "alpine:latest",
		"Cmd":   []string{"sh", "-c", "echo hello; echo oops >&2; sleep 30"},
	}, &created)
	if err != nil {
		t.Fatal(err)
	}
	defer c.JSON(context.Background(), "DELETE", "/containers/"+created.Id, map[string][]string{"force": {"1"}}, nil, nil)
	if err := c.JSON(ctx, "POST", "/containers/"+created.Id+"/start", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)

	var lines []Line
	err = c.Logs(ctx, created.Id, LogOptions{Tail: "all", Stdout: true, Stderr: true, Timestamps: true}, func(l Line) error {
		lines = append(lines, l)
		return nil
	})
	if err != nil || len(lines) != 2 {
		t.Fatalf("logs: %v %+v", err, lines)
	}
	if lines[0].Stream == lines[1].Stream || lines[0].Time == "" {
		t.Fatalf("streams not separated or no timestamps: %+v", lines)
	}
	// since takes a line's own RFC 3339 time (the engine itself only takes Unix time).
	// Docker's filter is not exact to the nanosecond, so ask for a second later.
	last, _ := time.Parse(time.RFC3339Nano, lines[1].Time)
	since := last.Add(time.Second).Format(time.RFC3339Nano)
	n := 0
	err = c.Logs(ctx, created.Id, LogOptions{Tail: "all", Stdout: true, Stderr: true, Timestamps: true, Since: since}, func(Line) error {
		n++
		return nil
	})
	if err != nil || n != 0 {
		t.Fatalf("logs since %s: %v, %d lines", since, err, n)
	}

	var out, errOut strings.Builder
	code, err := c.Exec(ctx, created.Id, ExecConfig{Cmd: []string{"sh", "-c", "pwd; echo bad >&2; exit 3"}, WorkingDir: "/tmp"}, func(f Frame) error {
		if f.Stream == Stderr {
			errOut.Write(f.Data)
		} else {
			out.Write(f.Data)
		}
		return nil
	})
	if err != nil || code != 3 || out.String() != "/tmp\n" || errOut.String() != "bad\n" {
		t.Fatalf("exec: code=%d err=%v out=%q stderr=%q", code, err, out.String(), errOut.String())
	}

	sctx, scancel := context.WithTimeout(ctx, 4*time.Second)
	defer scancel()
	var samples []Sample
	_ = c.Stats(sctx, created.Id, func(s Sample) {
		samples = append(samples, s)
		if len(samples) == 2 {
			scancel()
		}
	})
	if len(samples) < 2 || samples[1].Mem == 0 || samples[1].MemLimit == 0 {
		t.Fatalf("stats: %+v", samples)
	}
}

package agent

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"docklet/internal/cli"

	"docklet/internal/registry"
	"docklet/internal/registry/fakeregistry"
)

// updatesAgent is a fake engine with the Image updates board's registry.
func updatesAgent(t *testing.T) (*Agent, *fakeregistry.Registry) {
	t.Helper()
	a, eng := fakeAgent(t)
	g := fakeregistry.New()
	eng.UseRegistry(g)
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	a.EnableRun(RunConfig{Registry: &registry.Client{Base: func(r string) string { return srv.URL + "/" + r }}})
	return a, g
}

func TestUpdateCheck(t *testing.T) {
	a, g := updatesAgent(t)
	res, err := a.CheckUpdates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ImageUpdate{}
	for _, u := range res.Updates {
		got[u.Container] = u
	}
	want := map[string][4]string{ // kind, current, available, to
		"nextcloud":     {"build", "29.0.8", "29.0.9", "nextcloud:29-apache"},
		"postgres":      {"build", "16.4", "16.6", "postgres:16"},
		"redis":         {"build", "7.4.0", "7.4.1", "redis:7-alpine"},
		"grafana":       {"version", "11.2.0", "11.3.1", "grafana/grafana:11.3.1"},
		"uptime-kuma":   {"build", "1.23.13", "1.23.15", "louislam/uptime-kuma:1"},
		"traefik":       {"version", "v3.1.6", "v3.2.1", "traefik:v3.2.1"},
		"homeassistant": {"major", "2024.11.3", "2024.12.1", "ghcr.io/home-assistant/home-assistant:2024.12.1"},
		"pihole":        {"major", "2024.07.0", "2024.10.0", "pihole/pihole:2024.10"},
	}
	for name, w := range want {
		u, ok := got[name]
		if !ok {
			t.Errorf("%s: no update found", name)
			continue
		}
		if [4]string{u.Kind, u.Current, u.Avail, u.To} != w {
			t.Errorf("%s: %s %s→%s %s; want %v", name, u.Kind, u.Current, u.Avail, u.To, w)
		}
		if u.Released == 0 {
			t.Errorf("%s: no release date", name)
		}
	}
	if len(res.Updates) != len(want) {
		t.Errorf("%d updates, want %d: %+v", len(res.Updates), len(want), res.Updates)
	}
	if got["postgres"].DB != "postgres" || got["grafana"].Project != "monitoring" || got["grafana"].Source == "" {
		t.Errorf("details: %+v %+v", got["postgres"], got["grafana"])
	}
	reasons := map[string]string{}
	for _, n := range res.NotChecked {
		reasons[n.Container] = n.Reason
	}
	if reasons["mosquitto"] != "pinned" || reasons["worker"] != "local" {
		t.Errorf("not checked: %+v", res.NotChecked)
	}
	if res.UpToDate == 0 {
		t.Error("prometheus and the rest should be up to date")
	}
	if g.Requests["HEAD"] == 0 {
		t.Error("digests should come from HEAD requests")
	}
}

// stubCLI stands in for `docker compose up` in update tests: it records the
// commands and runs then, which may break the container on purpose.
type stubCLI struct {
	calls [][]string
	then  func()
}

func (s *stubCLI) Run(ctx context.Context, dir string, args []string, onLine func(cli.Line)) (int, error) {
	s.calls = append(s.calls, args)
	if s.then != nil {
		s.then()
	}
	return 0, nil
}

func TestUpdateStandalone(t *testing.T) {
	a, _ := updatesAgent(t)
	RunningWait = 50 * time.Millisecond
	ctx := context.Background()
	before, _ := a.inspect(ctx, "homeassistant")
	var steps []string
	end := a.applyUpdate(ctx, ApplyRequest{Container: "homeassistant", To: "ghcr.io/home-assistant/home-assistant:2024.12.1", Kind: "major", Rollback: true}, func(s string) { steps = append(steps, s) })
	if end.State != "done" {
		t.Fatalf("end: %+v", end)
	}
	if strings.Join(steps, ",") != "keep,pull,recreate,health" {
		t.Errorf("steps %v", steps)
	}
	after, err := a.inspect(ctx, "homeassistant")
	if err != nil || after.ID == before.ID || after.Config.Image != "ghcr.io/home-assistant/home-assistant:2024.12.1" || !after.State.Running {
		t.Fatalf("recreated: %+v %v", after, err)
	}
	if _, err := a.inspect(ctx, oldName("homeassistant")); err == nil {
		t.Error("the old container should be gone once the new one runs")
	}
	if !strings.HasPrefix(end.Keep, "docklet-rollback/homeassistant:") || end.OldImage != before.Image {
		t.Errorf("keep: %+v", end)
	}
	// Roll back later: the old image, by its kept tag.
	w := call(t, a, "POST", "/updates/rollback", `{"container":"homeassistant","from":"`+end.From+`","oldImage":"`+end.OldImage+`","keep":"`+end.Keep+`"}`)
	if w.Code != 200 {
		t.Fatalf("rollback: %d %s", w.Code, w.Body)
	}
	back, _ := a.inspect(ctx, "homeassistant")
	if back.Config.Image != end.From || back.Image != before.Image {
		t.Errorf("rolled back to %s %s", back.Config.Image, back.Image)
	}
}

func TestUpdateComposeRollsBack(t *testing.T) {
	a, _ := updatesAgent(t)
	RunningWait = 50 * time.Millisecond
	ctx := context.Background()
	stacks := t.TempDir()
	file := filepath.Join(stacks, "monitoring", "compose.yaml")
	yaml := "services:\n  grafana:\n    container_name: grafana\n    image: grafana/grafana:11.2\n"
	_ = os.MkdirAll(filepath.Dir(file), 0o755)
	_ = os.WriteFile(file, []byte(yaml), 0o644)
	a.EnableFiles(FilesConfig{Stacks: stacks})
	stub := &stubCLI{}
	a.run.CLI = stub

	// Healthy: the line changes and stays changed.
	end := a.applyUpdate(ctx, ApplyRequest{Container: "grafana", To: "grafana/grafana:11.3.1", Kind: "version", Rollback: true}, func(string) {})
	if end.State != "done" || end.File != file {
		t.Fatalf("end: %+v", end)
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), "image: grafana/grafana:11.3.1\n") {
		t.Fatalf("file: %s", b)
	}
	if got := strings.Join(stub.calls[0], " "); !strings.Contains(got, "up -d --no-deps --force-recreate --pull never grafana") {
		t.Errorf("compose: %s", got)
	}

	// Not healthy: the container stops, so the old line comes back.
	_ = os.WriteFile(file, []byte(yaml), 0o644)
	stub.calls, stub.then = nil, func() { _ = a.post(ctx, "/containers/grafana/stop", nil) }
	end = a.applyUpdate(ctx, ApplyRequest{Container: "grafana", To: "grafana/grafana:11.3.1", Kind: "version", Rollback: true}, func(string) {})
	if end.State != "rolledBack" || !strings.Contains(end.Message, "stopped") {
		t.Fatalf("end: %+v", end)
	}
	if b, _ := os.ReadFile(file); string(b) != yaml {
		t.Fatalf("the old file comes back byte for byte: %s", b)
	}
	if len(stub.calls) != 2 {
		t.Errorf("recreated twice (update, rollback): %v", stub.calls)
	}
}

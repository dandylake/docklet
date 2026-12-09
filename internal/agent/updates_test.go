package agent

import (
	"context"
	"net/http/httptest"
	"testing"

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

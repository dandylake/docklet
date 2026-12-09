package registry_test

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"docklet/internal/registry"
	"docklet/internal/registry/fakeregistry"
)

func TestParse(t *testing.T) {
	cases := []struct {
		in   string
		want registry.Ref
		name string
	}{
		{"nginx", registry.Ref{Registry: "docker.io", Repo: "library/nginx", Tag: "latest"}, "nginx"},
		{"redis:7-alpine", registry.Ref{Registry: "docker.io", Repo: "library/redis", Tag: "7-alpine"}, "redis"},
		{"grafana/grafana:11.2", registry.Ref{Registry: "docker.io", Repo: "grafana/grafana", Tag: "11.2"}, "grafana/grafana"},
		{"ghcr.io/home-assistant/home-assistant:2024.11", registry.Ref{Registry: "ghcr.io", Repo: "home-assistant/home-assistant", Tag: "2024.11"}, "ghcr.io/home-assistant/home-assistant"},
		{"localhost:5000/app", registry.Ref{Registry: "localhost:5000", Repo: "app", Tag: "latest"}, "localhost:5000/app"},
		{"eclipse-mosquitto@sha256:3c1e", registry.Ref{Registry: "docker.io", Repo: "library/eclipse-mosquitto", Digest: "sha256:3c1e"}, "eclipse-mosquitto"},
		{"eclipse-mosquitto:2@sha256:3c1e", registry.Ref{Registry: "docker.io", Repo: "library/eclipse-mosquitto", Tag: "2", Digest: "sha256:3c1e"}, "eclipse-mosquitto"},
	}
	for _, c := range cases {
		got, err := registry.Parse(c.in)
		if err != nil || got != c.want || got.Name() != c.name {
			t.Errorf("Parse(%q) = %+v %q, %v; want %+v %q", c.in, got, got.Name(), err, c.want, c.name)
		}
	}
}

func fake(t *testing.T) (*fakeregistry.Registry, *registry.Client) {
	t.Helper()
	g := fakeregistry.New()
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	c := &registry.Client{Base: func(reg string) string { return srv.URL + "/" + reg }}
	return g, c
}

func TestDigestTagsAndImageWithAnonymousTokens(t *testing.T) {
	g, c := fake(t)
	made := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	g.Put("docker.io/grafana/grafana", "11.2", fakeregistry.Image{Created: made.Add(-30 * 24 * time.Hour)})
	g.Put("docker.io/grafana/grafana", "11.3.1", fakeregistry.Image{Created: made, Labels: map[string]string{"org.opencontainers.image.version": "11.3.1"}})
	for i := range 2500 {
		g.Put("docker.io/grafana/grafana", fmt.Sprintf("0.0.%d", i), fakeregistry.Image{})
	}
	ref, _ := registry.Parse("grafana/grafana:11.3.1")
	ctx := context.Background()

	d, err := c.Digest(ctx, ref)
	if err != nil || d != g.Digest("docker.io/grafana/grafana", "11.3.1") {
		t.Fatalf("digest %q, %v", d, err)
	}
	if g.Requests["HEAD"] < 1 || g.Requests["GET"] != 1 { // one GET for the token
		t.Fatalf("a digest check should be a HEAD: %v", g.Requests)
	}
	tags, err := c.Tags(ctx, ref)
	if err != nil || len(tags) != 2502 || !slices.Contains(tags, "11.2") {
		t.Fatalf("tags: %d, %v", len(tags), err)
	}
	im, err := c.Image(ctx, ref)
	if err != nil || !im.Created.Equal(made) || im.Labels["org.opencontainers.image.version"] != "11.3.1" || im.Digest != d {
		t.Fatalf("image %+v, %v", im, err)
	}
}

func TestRefusedAndMissing(t *testing.T) {
	g, c := fake(t)
	g.Put("ghcr.io/acme/private", "1", fakeregistry.Image{})
	g.Refuse["ghcr.io/acme/private"] = true
	ctx := context.Background()
	ref, _ := registry.Parse("ghcr.io/acme/private:1")
	if _, err := c.Digest(ctx, ref); !errors.Is(err, registry.ErrRefused) {
		t.Fatalf("refused: %v", err)
	}
	ref, _ = registry.Parse("ghcr.io/acme/nothing:1")
	if _, err := c.Digest(ctx, ref); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

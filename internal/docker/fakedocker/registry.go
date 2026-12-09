package fakedocker

import (
	"time"

	"docklet/internal/registry"
	"docklet/internal/registry/fakeregistry"
)

// The OCI labels images carry their version and source in.
const (
	labelVersion = "org.opencontainers.image.version"
	labelSource  = "org.opencontainers.image.source"
)

// boardUpdate is one image on the Image updates board: what the host runs, and
// what the registry has now.
type boardUpdate struct {
	ref     string // the tag the container uses
	current string // its version label
	build   string // a newer build of the same tag ("" when there's none)
	tag     string // a newer tag ("" when there's none)
	version string // the newer image's version label
	age     time.Duration
	source  string
	others  []string // more tags in the repository
}

var boardUpdates = []boardUpdate{
	{ref: "nextcloud:29-apache", current: "29.0.8", build: "29.0.9", version: "29.0.9", age: 2 * day, others: []string{"29.0.9-apache", "28-apache"}},
	{ref: "postgres:16", current: "16.4", build: "16.6", version: "16.6", age: 5 * day, others: []string{"16.6", "16.4", "15"}},
	{ref: "redis:7-alpine", current: "7.4.0", build: "7.4.1", version: "7.4.1", age: 7 * day, others: []string{"7.4.1-alpine", "7.4.0-alpine"}},
	{ref: "grafana/grafana:11.2", current: "11.2.0", tag: "11.3.1", version: "11.3.1", age: 3 * day, source: "https://github.com/grafana/grafana", others: []string{"11.2.0", "11.1.4", "latest"}},
	{ref: "louislam/uptime-kuma:1", current: "1.23.13", build: "1.23.15", version: "1.23.15", age: 14 * day, others: []string{"1.23.15", "1.23.13"}},
	{ref: "traefik:v3.1", current: "v3.1.6", tag: "v3.2.1", version: "v3.2.1", age: 6 * day, source: "https://github.com/traefik/traefik", others: []string{"v3.1.6", "v3.2", "latest"}},
	{ref: "ghcr.io/home-assistant/home-assistant:2024.11", current: "2024.11.3", tag: "2024.12.1", version: "2024.12.1", age: 4 * day, source: "https://github.com/home-assistant/core", others: []string{"2024.11.3", "stable"}},
	{ref: "pihole/pihole:2024.07", current: "2024.07.0", tag: "2024.10", version: "2024.10.0", age: 37 * day, others: []string{"latest"}},
	{ref: "prom/prometheus:v2.54", current: "2.54.1"},
	{ref: "darthsim/imgproxy:v3", current: "3.25.0"},
	{ref: "nginx:1.27-alpine", current: "1.27.2"},
	{ref: "restic/restic:0.17", current: "0.17.1"},
}

// The notes the fake GitHub serves for the board's newer tags.
var boardNotes = map[string]string{
	"grafana/grafana@v11.3.1":       "Scenes-based dashboards by default, new Explore logs view, and 40 fixes.",
	"traefik/traefik@v3.2.1":        "Fixes a panic in the HTTP/3 server and a memory leak in the Kubernetes provider.",
	"home-assistant/core@2024.12.1": "Fixes for the new backup screens and 12 integrations. 2024.12 removes the deprecated YAML setup of several integrations: check the breaking changes first.",
}

// UseRegistry gives the engine a registry to pull from, and fills it with the
// Image updates board's sample: new builds of the tags some containers use, newer
// tags for others, and the same image for the rest. mosquitto is pinned by digest
// and worker was built here, so those two can't be checked.
func (e *Engine) UseRegistry(g *fakeregistry.Registry) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.reg = g
	now := e.now()
	for _, u := range boardUpdates {
		r, _ := registry.Parse(u.ref)
		key := r.Registry + "/" + r.Repo
		labels := func(v string) map[string]string {
			l := map[string]string{labelVersion: v}
			if u.source != "" {
				l[labelSource] = u.source
			}
			return l
		}
		old := fakeregistry.Image{Created: now.Add(-40 * day), Labels: labels(u.current), Build: u.current}
		g.Put(key, r.Tag, old)
		if im := e.findImage(u.ref); im != nil {
			_, im.Digest, _ = g.Get(key, r.Tag)
			im.Labels = labels(u.current)
		}
		newer := fakeregistry.Image{Created: now.Add(-u.age), Labels: labels(u.version), Build: u.version}
		if u.build != "" {
			g.Put(key, r.Tag, newer)
		}
		if u.tag != "" {
			g.Put(key, u.tag, newer)
		}
		for _, t := range u.others {
			g.Put(key, t, fakeregistry.Image{Created: now.Add(-60 * day), Labels: labels(t), Build: t})
		}
	}
	for k, v := range boardNotes {
		g.Notes[k] = v
	}
	for _, c := range e.containers {
		switch c.Name {
		case "mosquitto":
			if im := e.imageFor(c); im != nil {
				im.Digest = "sha256:3c1e" + fakeID("mosquitto")[4:]
				c.Image = "eclipse-mosquitto@" + im.Digest
			}
		case "worker":
			if im := e.imageFor(c); im != nil {
				im.Local = true
			}
		}
	}
}

// pullNewer pulls repo:tag from the registry when it has a different image than
// the engine: the new image takes the tag, and the old one keeps its ID (and any
// container using it) but loses the name. It reports whether the registry knew it.
func (e *Engine) pullNewer(repo, tag string) bool {
	if e.reg == nil {
		return false
	}
	r, err := registry.Parse(repo + ":" + tag)
	if err != nil {
		return false
	}
	ri, digest, ok := e.reg.Get(r.Registry+"/"+r.Repo, tag)
	if !ok {
		return false
	}
	ref := repo + ":" + tag
	if have := e.findImage(ref); have != nil && have.Digest == digest {
		return true
	}
	e.untag(ref)
	id := fakeID("img:" + ref + digest)
	if im := e.findImage(id); im != nil {
		im.Repo, im.Tag = repo, tag
		return true
	}
	e.images = append([]*img{{ID: id, Repo: repo, Tag: tag, Digest: digest, Labels: ri.Labels, SizeMB: 300, Age: e.now().Sub(ri.Created)}}, e.images...)
	return true
}

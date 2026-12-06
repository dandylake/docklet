package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docklet/internal/activity"
)

const plainCompose = `services:
  jellyfin:
    image: jellyfin/jellyfin:10.10
    ports:
      - "8096:8096"
    volumes:
      - /srv/media:/media:ro
    environment:
      - API_KEY=s3cr3t
`

func TestTemplates(t *testing.T) {
	h, _ := fullHarness(t)
	if r := h.browser().do("GET", "/api/templates", nil); r.status != 401 {
		t.Fatalf("signed out: %d", r.status)
	}
	b := h.claim()

	if r := b.do("GET", "/api/templates", nil); r.status != 200 || len(r.body["templates"].([]any)) != 0 {
		t.Fatalf("empty list: %d %v", r.status, r.body)
	}

	// Detect, then save with the suggestions.
	r := b.do("POST", "/api/templates/detect", map[string]any{"yaml": plainCompose})
	if r.status != 200 {
		t.Fatalf("detect: %d %v", r.status, r.body)
	}
	var fillIns []map[string]any
	for _, c := range r.body["candidates"].([]any) {
		c := c.(map[string]any)
		if c["on"] == true {
			fillIns = append(fillIns, map[string]any{"id": c["id"], "name": c["name"], "secret": c["secret"] == true})
		}
	}
	if len(fillIns) != 3 {
		t.Fatalf("suggested %v", r.body["candidates"])
	}
	r = b.do("POST", "/api/templates", map[string]any{"name": "Jellyfin", "description": "Media server", "yaml": plainCompose, "fillIns": fillIns})
	if r.status != 201 || r.str("id") != "jellyfin" {
		t.Fatalf("create: %d %v", r.status, r.body)
	}
	y := r.str("yaml")
	for _, want := range []string{`"${JELLYFIN_PORT:-8096}:8096"`, `${MEDIA_DIR:-/srv/media}:/media:ro`, `API_KEY=${API_KEY}`} {
		if !strings.Contains(y, want) {
			t.Errorf("template lacks %q:\n%s", want, y)
		}
	}
	saved, _ := os.ReadFile(filepath.Join(h.dir, "templates", "jellyfin", "compose.yaml"))
	if string(saved) != y || strings.Contains(y, "s3cr3t") {
		t.Errorf("saved file:\n%s", saved)
	}

	// Bad requests.
	if r := b.do("POST", "/api/templates", map[string]any{"name": "", "yaml": plainCompose}); r.status != 400 || r.str("code") != "invalid_template" {
		t.Errorf("no name: %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/templates", map[string]any{"name": "x", "yaml": plainCompose, "fillIns": []any{map[string]any{"id": "c1", "name": "9X"}}}); r.status != 400 {
		t.Errorf("bad fill-in name: %d %v", r.status, r.body)
	}

	if r := b.do("POST", "/api/templates/jellyfin/duplicate", nil); r.status != 201 || r.str("id") != "jellyfin-copy" || r.str("name") != "Jellyfin copy" {
		t.Fatalf("duplicate: %d %v", r.status, r.body)
	}
	r = b.do("GET", "/api/templates", nil)
	list := r.body["templates"].([]any)
	if len(list) != 2 || r.str("dir") != filepath.Join(h.dir, "templates") {
		t.Fatalf("list: %v", r.body)
	}
	first := list[0].(map[string]any)
	if first["yaml"] != nil || len(first["vars"].([]any)) != 3 || first["services"].([]any)[0] != "jellyfin" {
		t.Errorf("list entry: %v", first)
	}

	if r := b.do("GET", "/api/templates/jellyfin", nil); r.status != 200 || r.str("yaml") != y {
		t.Errorf("get: %d %v", r.status, r.body)
	}
	if r := b.do("DELETE", "/api/templates/jellyfin-copy", nil); r.status != 204 {
		t.Errorf("delete: %d %v", r.status, r.body)
	}
	if r := b.do("GET", "/api/templates/jellyfin-copy", nil); r.status != 404 || r.str("code") != "no_template" {
		t.Errorf("deleted: %d %v", r.status, r.body)
	}
	if r := b.do("DELETE", "/api/templates/..", nil); r.status != 404 {
		t.Errorf("delete ..: %d %v", r.status, r.body)
	}

	var got []string
	for _, e := range activity.Open(h.dir).Recent(20, func(e activity.Entry) bool { return strings.Contains(e.Action, "template") }) {
		got = append(got, e.Action+" "+e.Target+" "+e.Host)
	}
	want := []string{"Deleted template Jellyfin copy panel", "Saved template Jellyfin copy panel", "Saved template Jellyfin panel"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("activity = %q, want %q", got, want)
	}
}

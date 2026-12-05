package server

import (
	"strings"
	"testing"

	"docklet/internal/activity"
)

func settingsBody(r resp) map[string]any { m, _ := r.body["settings"].(map[string]any); return m }

func TestSettingsAPI(t *testing.T) {
	h := newHarness(t, "")
	if r := h.browser().do("GET", "/api/settings", nil); r.status != 401 {
		t.Fatalf("without a session: %d", r.status)
	}
	b := h.claim()
	r := b.do("GET", "/api/settings", nil)
	got := settingsBody(r)
	if r.status != 200 || got["timeFormat"] != "24h" || got["maxEditMB"] != 5.0 || got["checkUpdates"] != true || got["displayName"] != "" {
		t.Fatalf("defaults: %d %v", r.status, r.body)
	}
	if r.str("defaultDisplayName") != "homelab-01" {
		t.Fatalf("default name %v", r.body)
	}
	storage := r.body["storage"].(map[string]any)
	if storage["metricsHours"] != 24.0 || storage["events"] != 1000.0 || !strings.HasSuffix(storage["activity"].(map[string]any)["path"].(string), "activity.jsonl") {
		t.Fatalf("storage %v", storage)
	}

	got["displayName"], got["timeZone"], got["publicUrl"] = "nas-secret-name", "Asia/Tokyo", "https://d.example.com/"
	r = b.do("PUT", "/api/settings", got)
	if r.status != 200 || settingsBody(r)["publicUrl"] != "https://d.example.com" {
		t.Fatalf("save: %d %v", r.status, r.body)
	}
	if s := b.do("GET", "/api/session", nil); s.str("displayName") != "nas-secret-name" {
		t.Fatalf("session %v", s.body)
	}
	if s := h.browser().do("GET", "/api/session", nil); s.str("displayName") != "nas-secret-name" {
		t.Fatalf("signed-out session %v", s.body)
	}

	// The activity entry names fields, never values.
	e := activity.Open(h.dir).Recent(1, nil)[0]
	if e.Action != "Changed settings" || e.Type != "settings" || e.Detail != "Display name, Public URL, Time zone" || e.Host != activity.PanelHost {
		t.Fatalf("entry %+v", e)
	}

	bad := settingsBody(r)
	bad["downloadFormat"], bad["timeFormat"] = "rar", "12h"
	r = b.do("PUT", "/api/settings", bad)
	if r.status != 400 || r.str("field") != "downloadFormat" || r.str("error") == "" {
		t.Fatalf("invalid: %d %v", r.status, r.body)
	}
	if got := settingsBody(b.do("GET", "/api/settings", nil)); got["timeFormat"] != "24h" {
		t.Fatalf("a rejected save changed time format: %v", got)
	}
	if r := b.do("PUT", "/api/settings", map[string]any{"nope": 1}); r.status != 400 {
		t.Fatalf("unknown field: %d", r.status)
	}
}

func TestEditorLimitFixedByEnvironment(t *testing.T) {
	h := newHarnessEnv(t, map[string]string{"DOCKLET_MAX_EDIT_MB": "8"})
	b := h.claim()
	r := b.do("GET", "/api/settings", nil)
	fixed := r.body["fixed"].(map[string]any)
	if settingsBody(r)["maxEditMB"] != 8.0 || fixed["maxEditMB"] != "DOCKLET_MAX_EDIT_MB" {
		t.Fatalf("%v", r.body)
	}
	s := settingsBody(r)
	s["showHidden"] = true // 8 isn't a choice on the page, but it's the environment's: saving still works
	if r := b.do("PUT", "/api/settings", s); r.status != 200 || settingsBody(r)["maxEditMB"] != 8.0 {
		t.Fatalf("save: %d %v", r.status, r.body)
	}
}

func TestUpdatesAPI(t *testing.T) {
	h := newHarness(t, "")
	if r := h.browser().do("GET", "/api/updates", nil); r.status != 401 {
		t.Fatalf("without a session: %d", r.status)
	}
	b := h.claim()
	if r := b.do("GET", "/api/updates", nil); r.status != 200 || r.str("state") != "unchecked" {
		t.Fatalf("%d %v", r.status, r.body)
	}
}

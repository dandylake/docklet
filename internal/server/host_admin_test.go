package server

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"docklet/internal/activity"
	"docklet/internal/hosts"
)

func TestAddHostGivesATokenAndFollowsTheJoin(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	if r := b.do("POST", "/api/hosts", map[string]any{"name": "homelab-01", "mounts": []string{"docker.sock"}}); r.status != 409 || r.body["code"] != "name_taken" {
		t.Fatalf("the local host's name: %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/hosts", map[string]any{"name": "bad name"}); r.status != 400 || r.body["field"] != "name" {
		t.Fatalf("bad name: %d %v", r.status, r.body)
	}
	r := b.do("POST", "/api/hosts", map[string]any{"name": "nas-02", "mounts": []string{"docker.sock", "volumes", "srv", "machine"}})
	if r.status != 201 {
		t.Fatalf("add: %d %v", r.status, r.body)
	}
	token, joinID := r.body["token"].(string), r.body["id"].(string)
	if !strings.HasPrefix(token, "djt_") || r.body["panel"] != h.ts.URL || r.body["panelFrom"] != "browser" ||
		r.body["image"] != "ghcr.io/dandylake/docklet:latest" {
		t.Fatalf("add answer: %v", r.body)
	}
	if r := b.do("GET", "/api/hosts/joins/"+joinID, nil); r.body["state"] != "waiting" || r.body["expiresAt"] == nil {
		t.Fatalf("waiting: %v", r.body)
	}
	a, _ := remoteAgent(t, h, "nas-box")
	_, res, err := h.dial(token, "ENGINE-nas-box", a)
	if err != nil {
		t.Fatal(err)
	}
	id := res.Header.Get(hosts.HeaderHostID)
	h.waitState(id, hosts.StateOnline)
	for i := 0; i < 100; i++ {
		if r = b.do("GET", "/api/hosts/joins/"+joinID, nil); r.body["state"] == "joined" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	host, _ := r.body["host"].(map[string]any)
	if r.body["state"] != "joined" || host["id"] != id || host["name"] != "nas-02" {
		t.Fatalf("joined: %v", r.body)
	}

	r = b.do("POST", "/api/hosts", map[string]any{"name": "pi-garage"})
	other := r.body["id"].(string)
	if r := b.do("DELETE", "/api/hosts/joins/"+other, nil); r.status != 204 {
		t.Fatalf("cancel: %d", r.status)
	}
	if r := b.do("GET", "/api/hosts/joins/"+other, nil); r.body["state"] != "gone" {
		t.Fatalf("cancelled: %v", r.body)
	}
	if _, _, err := h.dial(r.body["token"].(string)+"x", "E", a); err == nil {
		t.Fatal("a cancelled token connected")
	}
}

func TestAddHostUsesThePublicURL(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	cur := settingsBody(b.do("GET", "/api/settings", nil))
	cur["publicUrl"] = "https://docklet.example.com"
	if r := b.do("PUT", "/api/settings", cur); r.status != 200 {
		t.Fatalf("settings: %d %v", r.status, r.body)
	}
	r := b.do("POST", "/api/hosts", map[string]any{"name": "nas-02"})
	if r.body["panel"] != "https://docklet.example.com" || r.body["panelFrom"] != "settings" {
		t.Fatalf("panel: %v", r.body)
	}
}

func TestRenameAndRevokeAreLogged(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	a, _ := remoteAgent(t, h, "nas-box")
	id, _, ws := h.join("nas-02", a, "ENGINE-nas-box")

	if r := b.do("PATCH", "/api/hosts/"+id, map[string]string{"name": "homelab-01"}); r.status != 409 {
		t.Fatalf("rename to a taken name: %d", r.status)
	}
	if r := b.do("PATCH", "/api/hosts/"+id, map[string]string{"name": "nas-01"}); r.status != 204 {
		t.Fatalf("rename: %d %v", r.status, r.body)
	}
	if hh, _ := h.reg.Get(id); hh.Name != "nas-01" {
		t.Fatalf("registry name %q", hh.Name)
	}
	if r := b.do("PATCH", "/api/hosts/local", map[string]string{"name": "main-box"}); r.status != 204 {
		t.Fatalf("rename local: %d %v", r.status, r.body)
	}
	var list []HostView
	res := b.raw("GET", "/api/hosts", "")
	json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if list[0].Name != "main-box" || list[1].Name != "nas-01" {
		t.Fatalf("names: %q %q", list[0].Name, list[1].Name)
	}

	if r := b.do("DELETE", "/api/hosts/local", map[string]string{"password": password}); r.status != 400 {
		t.Fatalf("revoke local: %d", r.status)
	}
	if r := b.do("DELETE", "/api/hosts/"+id, map[string]string{"password": "wrong-password!"}); r.status != 401 {
		t.Fatalf("revoke with a wrong password: %d %v", r.status, r.body)
	}
	if !h.reg.Has(id) {
		t.Fatal("revoked without the password")
	}
	// The signed-in admin got it wrong, not a stranger.
	if es := activity.Open(h.dir).Recent(1, func(e activity.Entry) bool { return e.Type == "signin" }); len(es) != 1 || es[0].Who != "admin" || es[0].Action != "Failed password check" {
		t.Fatalf("the failed check: %+v", es)
	}
	if r := b.do("DELETE", "/api/hosts/"+id, map[string]string{"password": password}); r.status != 204 {
		t.Fatalf("revoke: %d %v", r.status, r.body)
	}
	select {
	case <-ws.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the link stayed open")
	}
	es := hostEntries(h)
	got := []string{}
	for _, e := range es {
		got = append(got, e.Action+" "+e.Target+" "+e.Detail)
	}
	want := []string{"Revoked host nas-01 ", "Renamed host main-box From homelab-01.", "Renamed host nas-01 From nas-02.", "Added host nas-02 Joined from 127.0.0.1."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("entries:\n%s", strings.Join(got, "\n"))
	}
}

func TestOfflineHostServesItsLastKnownLists(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	a, _ := remoteAgent(t, h, "pi-box")
	id, _, ws := h.join("pi-garage", a, "ENGINE-pi-box")
	res := b.raw("GET", "/api/hosts/"+id+"/containers", "")
	live, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get(hosts.HeaderOfflineSince) != "" {
		t.Fatalf("online: %d %v", res.StatusCode, res.Header)
	}
	ws.Close()
	h.waitState(id, hosts.StateReconnecting)

	res = b.raw("GET", "/api/hosts/"+id+"/containers", "")
	kept, _ := io.ReadAll(res.Body)
	res.Body.Close()
	since, err := time.Parse(time.RFC3339, res.Header.Get(hosts.HeaderOfflineSince))
	if res.StatusCode != 200 || err != nil || string(kept) != string(live) || since.IsZero() {
		t.Fatalf("kept list: %d %q %v", res.StatusCode, res.Header.Get(hosts.HeaderOfflineSince), err)
	}
	if r := b.do("GET", "/api/hosts/"+id+"/docker/images/json", nil); r.status != 503 || r.body["code"] != "agent_offline" {
		t.Fatalf("a list never read: %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/hosts/"+id+"/docker/containers/nextcloud/restart", nil); r.status != 503 || r.body["code"] != "agent_offline" {
		t.Fatalf("an action: %d %v", r.status, r.body)
	}
}

package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"docklet/internal/activity"
)

func containerEntries(h *harness) []activity.Entry {
	return activity.Open(h.dir).Recent(50, func(e activity.Entry) bool { return e.Type == "containers" })
}

// containerIDs maps the fake engine's container names to their IDs.
func containerIDs(t *testing.T, b *browser) map[string]string {
	t.Helper()
	res := b.raw("GET", "/api/hosts/local/docker/containers/json?all=1", "")
	defer res.Body.Close()
	var list []struct {
		ID    string `json:"Id"`
		Names []string
	}
	if err := json.NewDecoder(res.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, c := range list {
		out[strings.TrimPrefix(c.Names[0], "/")] = c.ID
	}
	return out
}

// Docker changes made through the passthrough are logged by name, on the host's
// name, with the reason when Docker refuses; reads and no-ops aren't.
func TestDockerActionsAreLogged(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	ids := containerIDs(t, b)
	d := "/api/hosts/local/docker/"
	steps := []struct {
		method, path string
		body         any
		status       int
		want         string // action | target | detail | result, or "" for no entry
	}{
		{"POST", "containers/" + ids["grafana"] + "/restart", nil, 204, "Restarted | grafana |  | ok"},
		{"POST", "containers/" + ids["grafana"] + "/start", nil, 304, ""}, // already running: nothing changed
		{"POST", "v1.47/containers/" + ids["grafana"] + "/pause", nil, 204, "Paused | grafana |  | ok"},
		{"POST", "containers/grafana/unpause", nil, 204, "Resumed | grafana |  | ok"},
		{"POST", "containers/grafana/kill?signal=SIGHUP", nil, 204, "Killed | grafana | Signal SIGHUP. | ok"},
		{"POST", "containers/grafana/rename?name=dashboards", nil, 204, "Renamed container | grafana | To dashboards. | ok"},
		{"DELETE", "containers/nextcloud", nil, 409, `Removed container | nextcloud | Cannot remove container "/nextcloud": container is running: stop the container before removing or force remove. | failed`},
		{"DELETE", "containers/" + ids["nextcloud"] + "?force=1&v=1", nil, 204, "Removed container | nextcloud | Forced, with its anonymous volumes. | ok"},
		{"DELETE", "images/9a04e6b2c5d1", nil, 200, "Removed image | postgres:15 |  | ok"},
		{"DELETE", "images/nextcloud:28-apache", nil, 200, "Removed image | nextcloud:28-apache |  | ok"},
		{"POST", "volumes/create", map[string]any{"Name": "scratch"}, 201, "Created volume | scratch |  | ok"},
		{"DELETE", "volumes/scratch", nil, 204, "Removed volume | scratch |  | ok"},
		{"POST", "networks/create", map[string]any{"Name": "lab", "Driver": "bridge"}, 201, "Created network | lab | Driver bridge. | ok"},
		{"POST", "networks/lab/connect", map[string]any{"Container": ids["grafana"]}, 200, "Connected to network | dashboards | Network lab. | ok"},
		{"POST", "networks/lab/disconnect", map[string]any{"Container": "dashboards"}, 200, "Disconnected from network | dashboards | Network lab. | ok"},
		{"DELETE", "networks/lab", nil, 204, "Removed network | lab |  | ok"},
		{"GET", "containers/" + ids["grafana"] + "/json", nil, 200, ""},
	}
	for _, s := range steps {
		before := len(containerEntries(h))
		r := b.do(s.method, d+s.path, s.body)
		if r.status != s.status {
			t.Fatalf("%s %s: %d %v", s.method, s.path, r.status, r.body)
		}
		if s.status >= 400 && r.body["message"] == nil { // the held body still arrives
			t.Fatalf("%s %s: body %v", s.method, s.path, r.body)
		}
		es := containerEntries(h)
		if s.want == "" {
			if len(es) != before {
				t.Errorf("%s %s: logged %+v", s.method, s.path, es[0])
			}
			continue
		}
		if len(es) != before+1 {
			t.Fatalf("%s %s: %d new entries", s.method, s.path, len(es)-before)
		}
		e := es[0]
		if got := fmt.Sprintf("%s | %s | %s | %s", e.Action, e.Target, e.Detail, e.Result); got != s.want {
			t.Errorf("%s %s:\n got %s\nwant %s", s.method, s.path, got, s.want)
		}
		if e.Who != "admin" || e.Host != "homelab-01" || e.IP != "127.0.0.1" {
			t.Errorf("%s %s: who %q host %q ip %q", s.method, s.path, e.Who, e.Host, e.IP)
		}
	}
}

// A console command is logged when it starts, with what looks secret masked.
func TestConsoleCommandsAreLoggedMasked(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	ids := containerIDs(t, b)
	res := b.raw("POST", "/api/hosts/local/containers/"+ids["nextcloud"]+"/exec", `{"cmd":"DB_PASSWORD=hunter2 php occ status"}`)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("exec: %d", res.StatusCode)
	}
	es := containerEntries(h)
	if len(es) != 1 || es[0].Action != "Ran command" || es[0].Target != "nextcloud" || es[0].Detail != "DB_PASSWORD=*** php occ status" || es[0].Result != "ok" {
		t.Fatalf("entries %+v", es)
	}
	// A command the container can't run is logged as refused.
	b.do("POST", "/api/hosts/local/docker/containers/backup-job/stop", nil)
	res = b.raw("POST", "/api/hosts/local/containers/backup-job/exec", `{"cmd":"ls"}`)
	res.Body.Close()
	es = containerEntries(h)
	if e := es[0]; e.Action != "Ran command" || e.Target != "backup-job" || e.Result != "failed" || e.Detail != "ls · The container isn't running, so it can't run commands." {
		t.Fatalf("refused: %+v", e)
	}
}

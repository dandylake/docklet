package server

import (
	"encoding/json"
	"testing"
	"time"

	"docklet/internal/activity"
)

// A problem Docker reports reaches the activity log as `system`, and the tabs.
func TestNoticesAreLoggedAndShown(t *testing.T) {
	h, eng := fullHarness(t)
	b := h.claim()
	ids := containerIDs(t, b)
	eng.Emit("container", "health_status: unhealthy", ids["grafana"], map[string]string{"name": "grafana"})

	var es []activity.Entry
	deadline := time.Now().Add(5 * time.Second)
	for len(es) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		es = activity.Open(h.dir).Recent(10, func(e activity.Entry) bool { return e.Who == "system" })
	}
	if len(es) != 1 {
		t.Fatalf("entries %+v", es)
	}
	if e := es[0]; e.Action != "Became unhealthy" || e.Target != "grafana" || e.Host != "homelab-01" || e.Result != "warning" || e.Type != "containers" || e.IP != "" {
		t.Fatalf("entry %+v", e)
	}

	res := b.raw("GET", "/api/notices", "")
	defer res.Body.Close()
	var list []Notice
	json.NewDecoder(res.Body).Decode(&list)
	if len(list) != 1 {
		t.Fatalf("notices %+v", list)
	}
	if n := list[0]; n.N != 1 || n.Host != "local" || n.HostName != "homelab-01" || n.Level != "warn" || n.Title != "grafana became unhealthy" || n.ID != ids["grafana"] {
		t.Fatalf("notice %+v", n)
	}

	// A recovery is logged, but isn't a notice for the tabs.
	eng.Emit("container", "health_status: healthy", ids["grafana"], map[string]string{"name": "grafana"})
	deadline = time.Now().Add(5 * time.Second)
	for len(es) < 2 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		es = activity.Open(h.dir).Recent(10, func(e activity.Entry) bool { return e.Who == "system" })
	}
	if len(es) != 2 || es[0].Action != "Healthy again" || es[0].Result != "ok" {
		t.Fatalf("recovery %+v", es)
	}
	res2 := b.raw("GET", "/api/notices", "")
	defer res2.Body.Close()
	json.NewDecoder(res2.Body).Decode(&list)
	if len(list) != 1 {
		t.Fatalf("notices after the recovery %+v", list)
	}
}

func TestNoticesNeedASession(t *testing.T) {
	h, _ := fullHarness(t)
	if r := h.browser().do("GET", "/api/notices", nil); r.status != 401 {
		t.Fatalf("%d", r.status)
	}
}

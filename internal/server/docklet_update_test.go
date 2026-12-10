package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"docklet/internal/agent"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
)

// selfStub is an agent as Update Docklet sees it: it starts its update, then its
// helper replaces it, and it comes back running image with helper's result.
type selfStub struct {
	http.Handler // a real agent for everything else
	mu           sync.Mutex
	version      string
	image        string
	helper       agent.HelperResult
}

func (s *selfStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/self/") && r.URL.Path != "/status" {
		s.Handler.ServeHTTP(w, r) // events and the like stream: not under the lock
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case r.Method == "POST" && r.URL.Path == "/self/update":
		var req agent.SelfUpdateRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		httpx.JSON(w, 200, agent.SelfUpdate{State: "started", From: "ghcr.io/dandylake/docklet:1.0.0", To: "ghcr.io/dandylake/docklet:1.1.0",
			OldImage: "sha256:old", Image: "sha256:new"})
	case r.URL.Path == "/self/update":
		hr := s.helper
		if hr.State != "running" {
			s.helper = agent.HelperResult{} // read back once, then gone
		}
		httpx.JSON(w, 200, hr)
	default: // /status
		httpx.JSON(w, 200, agent.Status{Reachable: true, AgentVersion: s.version, SelfImage: s.image})
	}
}

// replaced is the stub after its helper: running image, saying how it went.
func (s *selfStub) replaced(version, image string, hr agent.HelperResult) {
	s.mu.Lock()
	s.version, s.image, s.helper = version, image, hr
	s.mu.Unlock()
}

func fastDockletUpdates(t *testing.T) {
	poll, wait := dockletUpdatePoll, dockletUpdateWait
	dockletUpdatePoll, dockletUpdateWait = 10*time.Millisecond, 5*time.Second
	t.Cleanup(func() { dockletUpdatePoll, dockletUpdateWait = poll, wait })
}

func waitRun(t *testing.T, b *browser) map[string]any {
	t.Helper()
	for i := 0; ; i++ {
		r := b.do("GET", "/api/updates/docklet", nil)
		run, _ := r.body["run"].(map[string]any)
		if run != nil && run["state"] != "running" {
			return run
		}
		if i > 500 {
			t.Fatalf("still running: %v", r.body)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func hostLine(run map[string]any, name string) map[string]any {
	hs, _ := run["hosts"].([]any)
	for _, h := range hs {
		if m := h.(map[string]any); m["name"] == name {
			return m
		}
	}
	return nil
}

// updateRemote runs Update Docklet with one remote host, nas, whose helper ends as
// after says; it returns the finished run.
func updateRemote(t *testing.T, after func(*selfStub)) map[string]any {
	fastDockletUpdates(t)
	h, _ := fullHarness(t)
	a, _ := remoteAgent(t, h, "nas-box")
	stub := &selfStub{Handler: a, version: "1.0.0", image: "sha256:old", helper: agent.HelperResult{State: "running"}}
	id, cred, ws := h.join("nas", stub, "ENGINE-nas-box")
	b := h.claim()

	r := b.do("POST", "/api/updates/docklet", nil)
	run, _ := r.body["run"].(map[string]any)
	if r.status != 202 || run == nil || len(run["hosts"].([]any)) != 2 || hostLine(run, "local")["local"] != true {
		t.Fatalf("start: %d %v", r.status, r.body)
	}
	if order := run["hosts"].([]any); order[1].(map[string]any)["name"] != "local" {
		t.Errorf("the panel goes last: %v", order)
	}
	if r := b.do("POST", "/api/updates/docklet", nil); r.status != 409 {
		t.Errorf("twice: %d", r.status)
	}
	for i := 0; ; i++ { // the agent was asked, and its answer is in
		r := b.do("GET", "/api/updates/docklet", nil)
		if run, _ := r.body["run"].(map[string]any); hostLine(run, "nas")["state"] == "restarting" {
			break
		}
		if i > 500 {
			t.Fatalf("not restarting: %v", r.body)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The helper stops the old agent and starts its replacement, which connects anew.
	ws.Close()
	h.waitState(id, hosts.StateReconnecting)
	after(stub)
	if _, _, err := h.dial(cred, "ENGINE-nas-box", stub); err != nil {
		t.Fatal(err)
	}
	return waitRun(t, b)
}

func TestUpdateDockletRemote(t *testing.T) {
	run := updateRemote(t, func(s *selfStub) { s.replaced("1.1.0", "sha256:new", agent.HelperResult{State: "done"}) })
	nas := hostLine(run, "nas")
	if run["state"] != "done" || nas["state"] != "done" || nas["version"] != "1.1.0" || nas["to"] != "ghcr.io/dandylake/docklet:1.1.0" {
		t.Fatalf("run: %v", run)
	}
	// The panel here runs straight on the machine: it can't update itself.
	if l := hostLine(run, "local"); l["state"] != "skipped" || !strings.Contains(l["message"].(string), "isn't running in a container") {
		t.Errorf("local: %v", l)
	}
}

func TestUpdateDockletRemotePutBack(t *testing.T) {
	run := updateRemote(t, func(s *selfStub) {
		s.replaced("1.0.0", "sha256:old", agent.HelperResult{State: "failed", Message: "The new container is unhealthy."})
	})
	nas := hostLine(run, "nas")
	if run["state"] != "failed" || nas["state"] != "failed" || nas["message"] != "The new container is unhealthy. Docklet put the old one back." {
		t.Fatalf("run: %v", run)
	}
}

func TestUpdateDockletOfflineAndOldAgents(t *testing.T) {
	fastDockletUpdates(t)
	h, _ := fullHarness(t)
	a, _ := remoteAgent(t, h, "nas-box")
	// An agent from before Update Docklet: no /self/update.
	old := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/self/update" {
			httpx.Fail(w, httpx.Errorf(404, "not_found", "No such agent endpoint."))
			return
		}
		a.ServeHTTP(w, r)
	})
	h.join("nas", old, "ENGINE-nas-box")
	b2, _ := remoteAgent(t, h, "pi-box")
	pid, _, ws := h.join("pi", b2, "ENGINE-pi-box")
	ws.Close()
	h.waitState(pid, hosts.StateReconnecting)

	b := h.claim()
	b.do("POST", "/api/updates/docklet", nil)
	run := waitRun(t, b)
	if l := hostLine(run, "nas"); l["state"] != "skipped" || !strings.Contains(l["message"].(string), "older than Update Docklet") {
		t.Errorf("old agent: %v", l)
	}
	if l := hostLine(run, "pi"); l["state"] != "skipped" || !strings.HasPrefix(l["message"].(string), "Offline") {
		t.Errorf("offline: %v", l)
	}
	if run["state"] != "done" {
		t.Errorf("skipped hosts don't fail the run: %v", run["state"])
	}
	es := h.act.Recent(10, nil)
	if len(es) == 0 || es[0].Action != "Updated Docklet" || !strings.Contains(es[0].Detail, "pi: skipped: Offline") {
		t.Errorf("activity: %+v", es)
	}
}

// The panel's own update ends this process; the next one reads the saved run.
func TestUpdateDockletResumesAfterThePanelRestarts(t *testing.T) {
	fastDockletUpdates(t)
	h, _ := fullHarness(t)
	stub := &selfStub{Handler: http.NotFoundHandler(), version: "1.1.0", image: "sha256:new", helper: agent.HelperResult{State: "done"}}
	h.reg.Add(&hosts.Host{ID: "local", Name: "local", Local: true, Transport: hosts.InProcess(stub)})
	h.srv.dupd.cur = &DockletUpdate{State: "running", From: "1.0.0", StartedAt: time.Now(), Hosts: []HostUpdate{
		{ID: "gone", Name: "nas", State: "pulling"},
		{ID: "local", Name: "local", Local: true, State: "restarting", OldImage: "sha256:old", Image: "sha256:new"},
	}}
	h.srv.saveDockletRun()
	h.srv.dupd.cur = nil
	h.srv.loadDockletRun()
	h.srv.ResumeDockletUpdate(h.ctx)
	run := h.srv.dockletRun()
	if run.State != "failed" || run.Hosts[1].State != "done" || run.Hosts[0].State != "failed" || run.FinishedAt == nil {
		t.Fatalf("run: %+v", run)
	}

	// Put back on the old image: the helper says why.
	stub.replaced("1.0.0", "sha256:old", agent.HelperResult{State: "failed", Message: "The new container keeps restarting."})
	h.srv.dupd.cur = &DockletUpdate{State: "running", Hosts: []HostUpdate{{ID: "local", Name: "local", Local: true, State: "restarting", OldImage: "sha256:old", Image: "sha256:new"}}}
	h.srv.ResumeDockletUpdate(h.ctx)
	if l := h.srv.dockletRun().Hosts[0]; l.State != "failed" || l.Message != "The new container keeps restarting. Docklet put the old one back." {
		t.Fatalf("put back: %+v", l)
	}
}

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/agentmode"
	"docklet/internal/docker"
	"docklet/internal/docker/fakedocker"
	"docklet/internal/hostmetrics"
	"docklet/internal/hosts"
	"docklet/internal/tunnel"
)

// remoteAgent is an agent for a second fake engine, as on another machine.
func remoteAgent(t *testing.T, h *harness, name string, fc ...agent.FilesConfig) (*agent.Agent, *fakedocker.Engine) {
	t.Helper()
	eng := fakedocker.New()
	eng.Name, eng.ID = name, "ENGINE-"+name
	sock := filepath.Join(t.TempDir(), "docker.sock")
	go eng.Serve(sock)
	dc, _ := docker.New("unix://" + sock)
	for i := 0; dc.Ping(context.Background()) != nil; i++ {
		if i > 100 {
			t.Fatal("fake engine didn't start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	a := agent.New(dc, h.log)
	for _, c := range fc {
		a.EnableFiles(c)
	}
	a.Start(h.ctx, hostmetrics.Sources{})
	return a, eng
}

// dial connects an agent to the harness's panel with a join token or credential.
func (h *harness) dial(cred, engineID string, a http.Handler) (*tunnel.Conn, *http.Response, error) {
	hdr := http.Header{"Authorization": {"Bearer " + cred}, hosts.HeaderProtocol: {"1"}, hosts.HeaderAgentVersion: {"1.0.0"}, hosts.HeaderEngineID: {engineID}}
	ws, res, err := tunnel.Dial(h.ctx, "ws"+strings.TrimPrefix(h.ts.URL, "http")+"/api/agent/connect", tunnel.DialOptions{Header: hdr})
	if err == nil {
		go tunnel.Serve(h.ctx, ws, a)
	}
	return ws, res, err
}

// join adds a host called name and connects its agent; it returns the host id, the
// credential and the agent's end of the link.
func (h *harness) join(name string, a http.Handler, engineID string) (string, string, *tunnel.Conn) {
	h.t.Helper()
	token, _, err := h.hs.CreateJoin(name, []string{"docker.sock"})
	if err != nil {
		h.t.Fatal(err)
	}
	ws, res, err := h.dial(token, engineID, a)
	if err != nil {
		h.t.Fatalf("join: %v", err)
	}
	id, cred := res.Header.Get(hosts.HeaderHostID), res.Header.Get(hosts.HeaderCredential)
	if id == "" || !strings.HasPrefix(cred, "dac_"+id+".") {
		h.t.Fatalf("join answer: id %q credential %q", id, cred)
	}
	h.waitState(id, hosts.StateOnline)
	for i := 0; ; i++ { // and its first status read
		if host, _ := h.reg.Get(id); host.Remote.Info(h.clock.Now()).Status != nil {
			break
		}
		if i > 300 {
			h.t.Fatal("no status read")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return id, cred, ws
}

func (h *harness) waitState(id, want string) {
	h.t.Helper()
	for i := 0; ; i++ {
		got := ""
		if host, ok := h.reg.Get(id); ok {
			got = host.Remote.State(h.clock.Now())
		}
		if got == want {
			return
		}
		if i > 300 {
			h.t.Fatalf("host %s is %q, want %q", id, got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func refusal(t *testing.T, err error) (int, string) {
	t.Helper()
	var he *tunnel.HandshakeError
	if !errors.As(err, &he) {
		t.Fatalf("not refused: %v", err)
	}
	var body struct{ Code, Error string }
	json.Unmarshal(he.Body, &body)
	return he.Status, body.Code + ": " + body.Error
}

func hostEntries(h *harness) []activity.Entry {
	return activity.Open(h.dir).Recent(20, func(e activity.Entry) bool { return e.Type == "hosts" })
}

func TestAgentJoinsAndIsServedThroughThePanel(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	a, _ := remoteAgent(t, h, "nas-box")
	id, _, _ := h.join("nas-02", a, "ENGINE-nas-box")

	var st agent.Status
	res := b.raw("GET", "/api/hosts/"+id+"/status", "")
	json.NewDecoder(res.Body).Decode(&st)
	res.Body.Close()
	if res.StatusCode != 200 || st.Name != "nas-box" || st.EngineID != "ENGINE-nas-box" {
		t.Fatalf("status through the link: %d %+v", res.StatusCode, st)
	}

	var list []HostView
	res = b.raw("GET", "/api/hosts", "")
	json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if len(list) != 2 || list[0].State != "local" || list[1].ID != id || list[1].Name != "nas-02" || list[1].State != "online" ||
		list[1].ConnectedAt == nil || list[1].JoinedAt == nil || list[1].Status.Containers != 14 || list[1].Status.AgentVersion != "dev" {
		t.Fatalf("hosts list: %+v", list)
	}
	if rec, _ := h.hs.Host(id); rec.DockerVersion != "27.3.1" || rec.AgentVersion != "dev" {
		t.Fatalf("versions kept for while it's away: %+v", rec)
	}
	es := hostEntries(h)
	if len(es) != 1 || es[0].Action != "Added host" || es[0].Target != "nas-02" || es[0].Host != "nas-02" {
		t.Fatalf("activity: %+v", es)
	}
}

func TestJoinTokenRefusals(t *testing.T) {
	h, _ := fullHarness(t)
	a, _ := remoteAgent(t, h, "nas-box")
	late, _, _ := h.hs.CreateJoin("late", nil)
	h.clock.Add(31 * time.Minute)
	_, _, err := h.dial(late, "ENGINE-C", a)
	if st, msg := refusal(t, err); st != 401 || !strings.HasPrefix(msg, "join_expired") {
		t.Fatalf("expired token: %d %s", st, msg)
	}
	token, _, _ := h.hs.CreateJoin("nas-02", nil)
	if _, _, err := h.dial(token, "ENGINE-A", a); err != nil {
		t.Fatal(err)
	}
	_, _, err = h.dial(token, "ENGINE-B", a)
	if st, msg := refusal(t, err); st != 401 || !strings.HasPrefix(msg, "join_invalid") {
		t.Fatalf("used token: %d %s", st, msg)
	}
	_, _, err = h.dial("djt_notatokennotatokennota", "ENGINE-B", a)
	if st, msg := refusal(t, err); st != 401 || !strings.HasPrefix(msg, "join_invalid") {
		t.Fatalf("wrong token: %d %s", st, msg)
	}
	_, _, err = h.dial("", "ENGINE-C", a)
	if st, _ := refusal(t, err); st != 401 {
		t.Fatalf("no credential: %d", st)
	}
	// Five failures so far; one more and the sign-in throttle makes this IP wait.
	h.dial("djt_x", "E", a)
	if v := h.svc.Throttle.Check(netip.MustParseAddr("127.0.0.1")); v.Wait <= 0 {
		t.Fatal("refused agents don't count toward the throttle")
	}
	_, _, err = h.dial(token, "ENGINE-B", a)
	if st, _ := refusal(t, err); st != 429 {
		t.Fatalf("while throttled: %d", st)
	}
}

func TestSameMachineJoinsOnce(t *testing.T) {
	h, _ := fullHarness(t)
	a, _ := remoteAgent(t, h, "nas-box")
	h.join("nas-02", a, "ENGINE-nas-box")
	token, _, _ := h.hs.CreateJoin("again", nil)
	_, _, err := h.dial(token, "ENGINE-nas-box", a)
	if st, msg := refusal(t, err); st != 409 || msg != "already_host: This machine is already a host: nas-02." {
		t.Fatalf("twice: %d %s", st, msg)
	}
	// The panel's own machine is a host already, through the built-in agent.
	_, _, err = h.dial(token, "FAKE:homelab-01", a)
	if st, msg := refusal(t, err); st != 409 || msg != "already_host: This machine is already a host: homelab-01." {
		t.Fatalf("the panel's machine: %d %s", st, msg)
	}
}

func TestAgentReconnectsWithItsCredential(t *testing.T) {
	h, _ := fullHarness(t)
	a, _ := remoteAgent(t, h, "nas-box")
	id, cred, ws := h.join("nas-02", a, "ENGINE-nas-box")
	ws.Close()
	h.waitState(id, hosts.StateReconnecting)
	b := h.claim()
	if r := b.do("GET", "/api/hosts/"+id+"/diskusage", nil); r.status != 503 || r.body["code"] != "agent_offline" {
		t.Fatalf("while away: %d %v", r.status, r.body)
	}
	_, res, err := h.dial(cred, "ENGINE-nas-box", a)
	if err != nil {
		t.Fatal(err)
	}
	if res.Header.Get(hosts.HeaderCredential) != "" || res.Header.Get(hosts.HeaderHostID) != id {
		t.Fatalf("reconnect answer: %v", res.Header)
	}
	h.waitState(id, hosts.StateOnline)
	if r := b.do("GET", "/api/hosts/"+id+"/status", nil); r.status != 200 {
		t.Fatalf("after reconnecting: %d", r.status)
	}
	if _, _, err := h.dial("dac_"+id+".forged", "ENGINE-nas-box", a); err == nil {
		t.Fatal("a forged credential connected")
	}
}

func TestRevokeClosesTheLink(t *testing.T) {
	h, _ := fullHarness(t)
	a, _ := remoteAgent(t, h, "nas-box")
	id, cred, ws := h.join("nas-02", a, "ENGINE-nas-box")
	if _, err := h.srv.revokeHost(id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ws.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the link stayed open")
	}
	var ce *tunnel.CloseError
	if !errors.As(ws.Err(), &ce) || ce.Code != hosts.CloseRevoked {
		t.Fatalf("closed with %v", ws.Err())
	}
	if _, ok := h.reg.Get(id); ok {
		t.Fatal("still in the registry")
	}
	_, _, err := h.dial(cred, "ENGINE-nas-box", a)
	if st, msg := refusal(t, err); st != 401 || !strings.HasPrefix(msg, "revoked") {
		t.Fatalf("after revoke: %d %s", st, msg)
	}
}

func TestReconnectingThenOffline(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	a, _ := remoteAgent(t, h, "pi-box")
	id, cred, ws := h.join("pi-garage", a, "ENGINE-pi-box")
	ws.Close()
	h.waitState(id, hosts.StateReconnecting)
	h.clock.Add(4*time.Minute + 59*time.Second)
	h.srv.checkHosts()
	if got := hostEntries(h); len(got) != 1 {
		t.Fatalf("an entry before 5 minutes: %+v", got)
	}
	h.clock.Add(time.Second)
	h.srv.checkHosts()
	h.srv.checkHosts() // once only
	es := hostEntries(h)
	if len(es) != 2 || es[0].Action != "Agent offline" || es[0].Result != "failed" || es[0].Target != "pi-garage" ||
		es[0].Detail != "No heartbeat for 5 min." || es[0].Who != "system" {
		t.Fatalf("offline entry: %+v", es)
	}
	var list []HostView
	res := b.raw("GET", "/api/hosts", "")
	json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	if list[1].State != "offline" || list[1].LastSeen == nil || list[1].Status.Name != "pi-box" {
		t.Fatalf("offline host: %+v", list[1])
	}
	r := b.raw("GET", "/api/notices", "")
	var ns []Notice
	json.NewDecoder(r.Body).Decode(&ns)
	r.Body.Close()
	if len(ns) != 1 || ns[0].Kind != "offline" || ns[0].Level != "warn" || ns[0].Host != id || ns[0].Title != "pi-garage is offline" {
		t.Fatalf("notices: %+v", ns)
	}
	if _, _, err := h.dial(cred, "ENGINE-pi-box", a); err != nil {
		t.Fatal(err)
	}
	h.waitState(id, hosts.StateOnline)
	for i := 0; i < 100 && hostEntries(h)[0].Action != "Agent back online"; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	es = hostEntries(h)
	if es[0].Action != "Agent back online" || es[0].Result != "ok" {
		t.Fatalf("back online: %+v", es[0])
	}
	for i := 0; i < 100; i++ {
		if rec, _ := h.hs.Host(id); !rec.Offline {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if rec, _ := h.hs.Host(id); rec.Offline {
		t.Fatal("still marked offline")
	}
}

func TestNoticesFollowHostsThatJoinLater(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	a, eng := remoteAgent(t, h, "nas-box")
	id, _, _ := h.join("nas-02", a, "ENGINE-nas-box")
	var list []agent.Container
	res := b.raw("GET", "/api/hosts/"+id+"/containers", "")
	json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	var grafana string
	for _, c := range list {
		if c.Name == "grafana" {
			grafana = c.ID
		}
	}
	time.Sleep(200 * time.Millisecond) // the panel opens the agent's notice stream
	eng.Emit("container", "health_status: unhealthy", grafana, map[string]string{"name": "grafana"})
	var ns []Notice
	for i := 0; len(ns) == 0 && i < 250; i++ {
		time.Sleep(20 * time.Millisecond)
		r := b.raw("GET", "/api/notices", "")
		json.NewDecoder(r.Body).Decode(&ns)
		r.Body.Close()
	}
	if len(ns) != 1 || ns[0].Host != id || ns[0].HostName != "nas-02" || ns[0].ID != grafana {
		t.Fatalf("notices: %+v", ns)
	}
	es := activity.Open(h.dir).Recent(5, func(e activity.Entry) bool { return e.Action == "Became unhealthy" })
	if len(es) != 1 || es[0].Host != "nas-02" {
		t.Fatalf("entries: %+v", es)
	}
}

func TestAgentModeJoinsAndServesThroughTheLink(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "notes.txt"), []byte("on the nas\n"), 0o644)
	a, _ := remoteAgent(t, h, "nas-box", agent.FilesConfig{Roots: []agent.NamedDir{{Name: "srv", Path: root}}, StateDir: t.TempDir()})
	token, _, _ := h.hs.CreateJoin("nas-02", []string{"docker.sock", "srv"})
	stateDir := t.TempDir()
	health := filepath.Join(t.TempDir(), "alive")
	var logMu sync.Mutex
	var logged bytes.Buffer
	logs := func() string {
		logMu.Lock()
		defer logMu.Unlock()
		return logged.String()
	}
	agentLog := slog.New(slog.NewTextHandler(lockedWriter{&logMu, &logged}, nil))
	// run starts agent mode; stop ends it and reports whether it was still running.
	run := func(token string) (stop func()) {
		ctx, cancel := context.WithCancel(h.ctx)
		done := make(chan error, 1)
		go func() {
			done <- agentmode.Run(ctx, agentmode.Options{Panel: h.ts.URL, Token: token, Name: "nas-02", StateDir: stateDir, Version: "dev",
				Handler: a, Log: agentLog, EngineID: func(ctx context.Context) string { return a.Status(ctx).EngineID }, HealthFile: health,
				Backoff: &tunnel.Backoff{Min: 10 * time.Millisecond, Max: 50 * time.Millisecond}, RefusedWait: time.Hour})
		}()
		return func() {
			select {
			case err := <-done:
				t.Errorf("agent mode ended by itself: %v", err)
				return
			default:
			}
			cancel()
			if err := <-done; err != nil {
				t.Errorf("agent mode: %v", err)
			}
		}
	}
	stop := run(token)
	var id string
	for i := 0; id == "" && i < 300; i++ {
		if list := h.hs.Hosts(); len(list) == 1 {
			id = list[0].ID
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.waitState(id, hosts.StateOnline)
	// The panel sees the link before the agent has written down its credential.
	saved, err := agentmode.Load(stateDir)
	for i := 0; err != nil && i < 300; i++ {
		time.Sleep(10 * time.Millisecond)
		saved, err = agentmode.Load(stateDir)
	}
	if err != nil || saved.HostID != id || saved.Name != "nas-02" || saved.Panel != h.ts.URL {
		t.Fatalf("saved credential: %+v %v", saved, err)
	}
	if fi, _ := os.Stat(filepath.Join(stateDir, agentmode.CredentialFile)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("credential file mode %v", fi.Mode().Perm())
	}
	// The image's health check reads this: fresh while connected.
	if fi, err := os.Stat(health); err != nil || time.Since(fi.ModTime()) > time.Minute {
		t.Fatalf("health file: %v %v", fi, err)
	}

	if r := b.do("GET", "/api/hosts/"+id+"/status", nil); r.status != 200 || r.body["name"] != "nas-box" {
		t.Fatalf("status: %d %v", r.status, r.body)
	}
	res := b.raw("GET", "/api/hosts/"+id+"/fs/read?t=host:srv&path=/notes.txt", "")
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), `"text":"on the nas\n"`) {
		t.Fatalf("file: %d %q", res.StatusCode, body)
	}
	res = b.raw("GET", "/api/hosts/"+id+"/containers/nextcloud/logs?format=ndjson&tail=2", "")
	body, _ = io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || strings.Count(string(body), "\n") != 2 {
		t.Fatalf("logs: %d %q", res.StatusCode, body)
	}

	// A restarted agent connects with its credential; no token needed.
	stop()
	h.waitState(id, hosts.StateReconnecting)
	stop = run("")
	h.waitState(id, hosts.StateOnline)

	// Revoked, it waits. Restarted, as the join command's container is, with its
	// spent token, it keeps its credential and still says it was revoked, rather
	// than exiting for want of a credential or blaming the token.
	h.srv.revokeHost(id)
	stop()
	logMu.Lock()
	logged.Reset()
	logMu.Unlock()
	stop = run(token)
	for i := 0; !strings.Contains(logs(), "isn't valid") && !strings.Contains(logs(), "was revoked"); i++ {
		if i > 300 {
			t.Fatalf("the restarted agent said: %s", logs())
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if l := logs(); !strings.Contains(l, "was revoked") || strings.Contains(l, "isn't valid") {
		t.Fatalf("the restarted agent said: %s", l)
	}
	if saved, err := agentmode.Load(stateDir); err != nil || saved.HostID != id {
		t.Fatalf("the revoked credential: %+v %v", saved, err)
	}
	stop()

	// A new join command over that state joins with its token.
	token2, _, _ := h.hs.CreateJoin("nas-02", []string{"docker.sock"})
	stop = run(token2)
	var id2 string
	for i := 0; id2 == "" && i < 300; i++ {
		if list := h.hs.Hosts(); len(list) == 1 {
			id2 = list[0].ID
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.waitState(id2, hosts.StateOnline)
	if saved, err := agentmode.Load(stateDir); err != nil || saved.HostID != id2 || id2 == id {
		t.Fatalf("joined again: %q %+v %v", id2, saved, err)
	}
	stop()
}

// lockedWriter lets a test read a log while the agent writes it.
type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/alerts"
	"docklet/internal/auth"
	"docklet/internal/config"
	"docklet/internal/docker"
	"docklet/internal/docker/fakedocker"
	"docklet/internal/hostmetrics"
	"docklet/internal/hosts"
	"docklet/internal/imageupdates"
	"docklet/internal/jobs"
	"docklet/internal/live"
	"docklet/internal/settings"
	"docklet/internal/state"
	"docklet/internal/stream"
	"docklet/internal/templates"
)

// fullHarness is a panel with the local agent pointed at the fake engine.
func fullHarness(t *testing.T) (*harness, *fakedocker.Engine) {
	t.Helper()
	dir := t.TempDir()
	eng := fakedocker.New()
	sock := filepath.Join(dir, "docker.sock")
	go eng.Serve(sock)
	dc, _ := docker.New("unix://" + sock)
	for i := 0; dc.Ping(context.Background()) != nil; i++ {
		if i > 100 {
			t.Fatal("fake engine didn't start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg, _ := config.Load(func(k string) string { return map[string]string{"DOCKLET_STATE": dir}[k] })
	store, _ := state.Open(dir)
	clk := &clock{t: time.Now()}
	svc, err := auth.New(auth.Options{Store: store, Activity: activity.Open(dir), Log: log, Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	reg := hosts.NewRegistry()
	local := agent.New(dc, log)
	os.MkdirAll(filepath.Join(dir, "files", "www"), 0o755)
	os.WriteFile(filepath.Join(dir, "files", "www", "index.html"), []byte("<h1>hi</h1>\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "stacks"), 0o755)
	local.EnableFiles(agent.FilesConfig{Roots: []agent.NamedDir{{Name: "files", Path: filepath.Join(dir, "files")}}, Stacks: filepath.Join(dir, "stacks")})
	cli := &stubCLI{}
	local.EnableRun(agent.RunConfig{CLI: cli, TempDir: dir})
	reg.Add(&hosts.Host{ID: "local", Name: "local", Local: true, Transport: hosts.InProcess(local)})
	prod := &live.Producers{Hosts: reg, Log: log, StatsEvery: 200 * time.Millisecond}
	hub := stream.New(stream.Options{Router: func(topic string) (stream.RunFunc, error) {
		if PublishedTopic(topic) {
			return func(ctx context.Context, _ stream.Emit) { <-ctx.Done() }, nil
		}
		return prod.Route(topic)
	}, Log: log})
	t.Cleanup(hub.Close)
	ctx, cancel := context.WithCancel(context.Background())
	local.Start(ctx, hostmetrics.Sources{}) // events, notices and the rest of the agent's background work
	names := NewHostNames(reg)
	mgr := jobs.New(ctx, jobs.Options{Publish: func(j jobs.Job) { hub.Publish(JobsTopic, "job", j) }, Finished: JobFinished(activity.Open(dir), names),
		Line: func(id string, l jobs.Line) { hub.Publish(JobTopicPrefix+id, "line", l) }})
	t.Cleanup(func() { cancel(); mgr.Wait() })
	hs := hosts.NewStore(store)
	hs.SetClock(clk.Now)
	act := activity.Open(dir)
	tpl, err := templates.Open(filepath.Join(dir, "templates"))
	if err != nil {
		t.Fatal(err)
	}
	upd, err := imageupdates.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	as, err := alerts.OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Options{Config: cfg, Log: log, UI: fstest.MapFS{"index.html": {Data: []byte("x")}}, Auth: svc, Hub: hub, Hosts: reg, Jobs: mgr, Activity: act, HostNames: names,
		Settings: settings.NewStore(store), CLI: cli, Logs: testLogs, Environ: func() []string { return testEnv },
		HostStore: hs, Templates: tpl, ImageUpdates: upd, Alerts: alerts.NewEngine(as, log), AlertStore: as, Now: clk.Now})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	t.Cleanup(srv.CloseLinks) // before the state folder goes
	go srv.WatchNotices(ctx)
	return &harness{t: t, ts: ts, svc: svc, store: store, clock: clk, dir: dir, cli: cli, hub: hub, srv: srv, reg: reg, hs: hs, ctx: ctx, log: log, act: act}, eng
}

func (b *browser) raw(method, path, body string) *http.Response {
	b.h.t.Helper()
	req, _ := http.NewRequest(method, b.h.ts.URL+path, strings.NewReader(body))
	req.Header.Set("X-Docklet", "1")
	for k, v := range b.headers {
		req.Header.Set(k, v)
	}
	for _, c := range b.cookies {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		b.h.t.Fatal(err)
	}
	return res
}

func TestHostRoutesNeedSession(t *testing.T) {
	h, _ := fullHarness(t)
	if r := h.browser().do("GET", "/api/hosts/local/docker/containers/json", nil); r.status != 401 {
		t.Fatalf("passthrough without session: %d", r.status)
	}
}

func TestContainersListIsClassified(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	res := b.raw("GET", "/api/hosts/local/containers", "")
	defer res.Body.Close()
	var list []agent.Container
	json.NewDecoder(res.Body).Decode(&list)
	kinds := map[string]string{}
	for _, c := range list {
		kinds[c.Name] = c.Kind
	}
	want := map[string]string{"nextcloud": "unhealthy", "worker": "crashloop", "imgproxy": "oom", "backup-job": "exited", "postgres": "running"}
	for name, k := range want {
		if kinds[name] != k {
			t.Errorf("%s: kind %q, want %q", name, kinds[name], k)
		}
	}
	if len(list) != 14 {
		t.Fatalf("got %d containers", len(list))
	}
}

func TestPassthroughAndBlocklist(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	res := b.raw("GET", "/api/hosts/local/docker/images/json", "")
	var imgs []map[string]any
	json.NewDecoder(res.Body).Decode(&imgs)
	res.Body.Close()
	if res.StatusCode != 200 || len(imgs) != 23 {
		t.Fatalf("images via passthrough: %d, %d images", res.StatusCode, len(imgs))
	}
	for _, p := range []string{"/docker/exec/abc/start", "/docker/v1.47/containers/abc/attach", "/docker/session"} {
		res := b.raw("POST", "/api/hosts/local"+p, "{}")
		res.Body.Close()
		if res.StatusCode != 403 {
			t.Errorf("%s: %d, want 403", p, res.StatusCode)
		}
	}
	// Removing an image in use comes back as Docker's 409 with its message.
	res = b.raw("DELETE", "/api/hosts/local/docker/images/postgres:16", "")
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 409 || !strings.Contains(string(body), "is using its referenced image") {
		t.Fatalf("remove in-use image: %d %s", res.StatusCode, body)
	}
	if r := b.do("GET", "/api/hosts/nope/containers", nil); r.status != 404 {
		t.Fatalf("unknown host: %d", r.status)
	}
}

func TestExecStreams(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	res := b.raw("POST", "/api/hosts/local/containers/nextcloud/exec", `{"cmd":"php occ status","dir":"/var/www/html"}`)
	defer res.Body.Close()
	if ct := res.Header.Get("Content-Type"); ct != "application/x-ndjson" {
		t.Fatalf("content type %q", ct)
	}
	var out strings.Builder
	var exit map[string]any
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		var m map[string]any
		json.Unmarshal(sc.Bytes(), &m)
		switch m["t"] {
		case "out":
			out.WriteString(m["d"].(string))
		case "exit", "error":
			exit = m
		}
	}
	if !strings.Contains(out.String(), "installed: true") || exit["t"] != "exit" || exit["code"] != float64(0) {
		t.Fatalf("exec: out=%q end=%v", out.String(), exit)
	}
	// A stopped container can't run commands.
	res2 := b.raw("POST", "/api/hosts/local/containers/backup-job/exec", `{"cmd":"ls"}`)
	res2.Body.Close()
	if res2.StatusCode != 409 {
		t.Fatalf("exec in stopped container: %d", res2.StatusCode)
	}
	// An image without a shell says so.
	b.raw("POST", "/api/hosts/local/docker/containers/imgproxy/start", "").Body.Close()
	res3 := b.raw("POST", "/api/hosts/local/containers/imgproxy/exec", `{"cmd":"ls"}`)
	all, _ := io.ReadAll(res3.Body)
	res3.Body.Close()
	if !strings.Contains(string(all), "no shell") {
		t.Fatalf("no-shell image: %s", all)
	}
}

// sseReader connects to /api/stream with the browser's cookies.
func (b *browser) sse(t *testing.T) (<-chan sseMsg, string, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", b.h.ts.URL+"/api/stream", nil)
	for _, c := range b.cookies {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	ch := make(chan sseMsg, 256)
	go func() {
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 1<<16), 1<<22)
		var m sseMsg
		for sc.Scan() {
			l := sc.Text()
			switch {
			case strings.HasPrefix(l, "event: "):
				m.event = l[7:]
			case strings.HasPrefix(l, "data: "):
				json.Unmarshal([]byte(l[6:]), &m.data)
			case l == "" && m.data != nil:
				ch <- m
				m = sseMsg{}
			}
		}
	}()
	hello := <-ch
	return ch, hello.data["stream"].(string), cancel
}

type sseMsg struct {
	event string
	data  map[string]any
}

func waitMsg(t *testing.T, ch <-chan sseMsg, match func(sseMsg) bool) sseMsg {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m := <-ch:
			if match(m) {
				return m
			}
		case <-deadline:
			t.Fatal("timed out waiting for a stream event")
		}
	}
}

func TestLiveTopicsEndToEnd(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	ch, id, cancel := b.sse(t)
	defer cancel()
	logs := "logs/local/nextcloud?tail=3&n=1"
	r := b.do("POST", "/api/stream/subscriptions", map[string]any{"stream": id, "add": []string{logs, "stats/local", "events/local", "host/local"}})
	if r.status != 204 {
		t.Fatalf("subscribe: %d %v", r.status, r.body)
	}
	var gotLines, gotStats, gotHost bool
	waitMsg(t, ch, func(m sseMsg) bool {
		switch {
		case m.data["topic"] == logs && m.data["type"] == "lines":
			lines := m.data["data"].([]any)
			if len(lines) != 3 || lines[0].(map[string]any)["t"] == "" {
				t.Fatalf("initial tail: %v", lines)
			}
			gotLines = true
		case m.data["topic"] == "stats/local" && m.data["type"] == "stats" && len(m.data["data"].(map[string]any)) > 5:
			gotStats = true
		case m.data["topic"] == "host/local" && m.data["data"].(map[string]any)["reachable"] == true:
			gotHost = true
		}
		return gotLines && gotStats && gotHost
	})

	// Stopping a container shows up as Docker events and ends its log stream.
	b.raw("POST", "/api/hosts/local/docker/containers/nextcloud/stop", "").Body.Close()
	waitMsg(t, ch, func(m sseMsg) bool {
		d, _ := m.data["data"].(map[string]any)
		return m.data["topic"] == "events/local" && d["action"] == "stop" && d["name"] == "nextcloud"
	})
	// "ended" and "resumed" say how it stopped and how often it has restarted, for the
	// markers the log draws between runs.
	ended := waitMsg(t, ch, func(m sseMsg) bool { return m.data["topic"] == logs && m.data["type"] == "ended" })
	if d, _ := ended.data["data"].(map[string]any); d == nil || d["exitCode"] != float64(0) || d["restarts"] == nil {
		t.Fatalf("ended: %v", ended.data["data"])
	}
	b.raw("POST", "/api/hosts/local/docker/containers/nextcloud/start", "").Body.Close()
	resumed := waitMsg(t, ch, func(m sseMsg) bool { return m.data["topic"] == logs && m.data["type"] == "resumed" })
	if d, _ := resumed.data["data"].(map[string]any); d == nil || d["restarts"] == nil {
		t.Fatalf("resumed: %v", resumed.data["data"])
	}
	// The log follows on from where it left off: new lines, not another "ended".
	waitMsg(t, ch, func(m sseMsg) bool {
		if m.data["topic"] == logs && m.data["type"] == "ended" {
			t.Fatal("the log ended again right after the container started")
		}
		return m.data["topic"] == logs && m.data["type"] == "lines"
	})
}

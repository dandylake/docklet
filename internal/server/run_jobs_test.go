package server

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"docklet/internal/activity"
	"docklet/internal/cli"
	"docklet/internal/jobs"
)

// stubCLI stands in for docker on the local agent. `compose config` prints config;
// anything else runs up, or by default prints a container ID.
type stubCLI struct {
	mu     sync.Mutex
	calls  [][]string
	config string
	up     func(ctx context.Context, args []string, line func(stream, text string)) (int, error)
}

const stubID = "4eec78f793a02191251093a6dd08e786e5c2ecd26ec2855760bda0b80f780c16"

func (s *stubCLI) Run(ctx context.Context, _ string, args []string, onLine func(cli.Line)) (int, error) {
	s.mu.Lock()
	s.calls = append(s.calls, args)
	config, up := s.config, s.up
	s.mu.Unlock()
	line := func(stream, text string) { onLine(cli.Line{Stream: stream, Text: text}) }
	if slices.Contains(args, "config") {
		if config == "" {
			config = `{"name":"x","services":{"web":{"image":"nginx:alpine","mem_limit":"1"}}}`
		}
		line(cli.Stdout, config)
		return 0, nil
	}
	switch strings.Join(args, " ") {
	case "version --format {{.Client.Version}}":
		line(cli.Stdout, "29.4.0")
		return 0, nil
	case "compose version --short":
		line(cli.Stdout, "2.40.3")
		return 0, nil
	}
	if up != nil {
		return up(ctx, args, line)
	}
	if args[0] == "run" {
		line(cli.Stderr, "Unable to find image 'nginx:alpine' locally")
		line(cli.Stdout, stubID)
		return 0, nil
	}
	line(cli.Stdout, " Container x-web-1 Started")
	return 0, nil
}

// last is the newest call that wasn't `compose config`.
func (s *stubCLI) last() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.calls) - 1; i >= 0; i-- {
		if !slices.Contains(s.calls[i], "config") {
			return s.calls[i]
		}
	}
	return nil
}

// blockUp makes up wait for release, or for its context to end (it then reports
// that it was killed).
func (s *stubCLI) blockUp() (release func(), killed <-chan struct{}) {
	ch, k := make(chan struct{}), make(chan struct{})
	s.mu.Lock()
	s.up = func(ctx context.Context, _ []string, line func(string, string)) (int, error) {
		line(cli.Stdout, " Container media-worker-1 Recreate")
		select {
		case <-ch:
			line(cli.Stdout, " Container media-worker-1 Started")
			return 0, nil
		case <-ctx.Done():
			close(k)
			return -1, ctx.Err()
		}
	}
	s.mu.Unlock()
	return sync.OnceFunc(func() { close(ch) }), k
}

func startJob(t *testing.T, b *browser, path string, body any) jobs.Job {
	t.Helper()
	r := b.do("POST", path, body)
	if r.status != 202 {
		t.Fatalf("%s: %d %v", path, r.status, r.body)
	}
	return jobs.Job{ID: r.str("id"), Kind: r.str("kind"), Title: r.str("title"), Cancellable: r.body["cancellable"] == true}
}

func deployOf(t *testing.T, j jobs.Job) Deploy {
	t.Helper()
	b, _ := json.Marshal(j.Result)
	var d Deploy
	json.Unmarshal(b, &d)
	return d
}

func deployEntries(h *harness) []activity.Entry {
	return activity.Open(h.dir).Recent(20, func(e activity.Entry) bool {
		return strings.Contains(e.Action, "project") || e.Action == "Ran container"
	})
}

type jobWithLines struct {
	Job   jobs.Job    `json:"job"`
	Lines []jobs.Line `json:"lines"`
}

func getJob(t *testing.T, b *browser, id string) jobWithLines {
	t.Helper()
	res := b.raw("GET", "/api/jobs/"+id, "")
	defer res.Body.Close()
	var out jobWithLines
	json.NewDecoder(res.Body).Decode(&out)
	return out
}

func TestRunJob(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	j := startJob(t, b, "/api/hosts/local/run", map[string]any{"mode": "run", "command": "docker run -it --name web -p 18090:80 nginx:alpine"})
	if j.Kind != "deploy" || !j.Cancellable {
		t.Fatalf("started %+v", j)
	}
	done := waitJob(t, b, j.ID)
	if done.State != jobs.Done || done.Message != "web is running" || done.Title != "Running web" {
		t.Fatalf("done %+v", done)
	}
	d := deployOf(t, done)
	if d != (Deploy{Mode: ModeRun, Name: "web", Image: "nginx:alpine", OpenPort: 18090, ContainerID: stubID}) {
		t.Errorf("result %+v", d)
	}
	if got := strings.Join(h.cli.last(), " "); got != "run -d --name web -p 18090:80 nginx:alpine" {
		t.Errorf("ran %q", got)
	}
	out := getJob(t, b, j.ID)
	want := []jobs.Line{
		{N: 0, Stream: "cmd", Text: "$ docker run -d --name web … nginx:alpine"},
		{N: 1, Stream: "err", Text: "Unable to find image 'nginx:alpine' locally"},
		{N: 2, Stream: "out", Text: stubID},
	}
	if out.Job.ID != j.ID || !slices.Equal(out.Lines, want) {
		t.Errorf("output %+v", out)
	}
	es := deployEntries(h)
	if len(es) != 1 || es[0].Action != "Ran container" || es[0].Target != "web" || es[0].Detail != "nginx:alpine" ||
		es[0].Result != "ok" || es[0].IP != "127.0.0.1" || es[0].Type != "containers" {
		t.Errorf("activity %+v", es)
	}
	if r := b.do("GET", "/api/jobs/0123456789abcdef", nil); r.status != 404 {
		t.Errorf("unknown job: %d", r.status)
	}
}

func TestRunJobRefusedByTheChecks(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	r := b.do("POST", "/api/hosts/local/run", map[string]any{"mode": "run", "command": "docker run --name postgres nginx:alpine"})
	if r.status != 409 || r.str("code") != "not_ready" || r.str("error") != "Name postgres is used by another container." {
		t.Errorf("taken name: %d %v", r.status, r.body)
	}
	r = b.do("POST", "/api/hosts/local/run", map[string]any{"mode": "run", "command": "docker run x | tee log"})
	if r.status != 400 || !strings.Contains(r.str("error"), "pipe") {
		t.Errorf("pipe: %d %v", r.status, r.body)
	}
	if len(b.jobs(t)) != 0 || len(h.cli.calls) != 0 {
		t.Errorf("jobs %v, calls %v", b.jobs(t), h.cli.calls)
	}
}

func TestComposeDeploy(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	yaml := "services:\n  web:\n    image: nginx:alpine\n"
	j := startJob(t, b, "/api/hosts/local/run", map[string]any{"mode": "compose", "project": "tv", "yaml": yaml, "pull": true})
	if j.Title != "Deploying tv" {
		t.Errorf("title %q", j.Title)
	}
	done := waitJob(t, b, j.ID)
	file := filepath.Join(h.dir, "stacks", "tv", "compose.yaml")
	if done.State != jobs.Done || done.Message != "Project tv is up · 0 containers" {
		t.Fatalf("done %+v", done)
	}
	if d := deployOf(t, done); d.Mode != ModeCompose || d.Name != "tv" || d.File != file {
		t.Errorf("result %+v", d)
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != yaml {
		t.Errorf("saved %q %v", b, err)
	}
	if got := strings.Join(h.cli.last(), " "); got != "compose -p tv -f "+file+" up -d --remove-orphans --pull always" {
		t.Errorf("ran %q", got)
	}
	if es := deployEntries(h); len(es) != 1 || es[0].Action != "Deployed project" || es[0].Target != "tv" || es[0].Detail != "0 containers" {
		t.Errorf("activity %+v", es)
	}
	// It's there now: a second deploy from a fresh dialog is refused, and the file stays.
	r := b.do("POST", "/api/hosts/local/run", map[string]any{"mode": "compose", "project": "tv", "yaml": "services: {}\n"})
	if r.status != 409 || r.str("error") != "tv already exists in the stacks folder." {
		t.Errorf("again: %d %v", r.status, r.body)
	}
	if b, _ := os.ReadFile(file); string(b) != yaml {
		t.Errorf("overwritten: %q", b)
	}
}

func TestDeployAgainAfterAFailure(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	h.cli.up = func(_ context.Context, _ []string, line func(string, string)) (int, error) {
		line(cli.Stderr, "Error response from daemon: driver failed programming external connectivity")
		line(cli.Stderr, "Error response from daemon: port is already allocated")
		return 1, nil
	}
	body := map[string]any{"mode": "compose", "project": "tv", "yaml": "services: {first: {}}\n"}
	failed := waitJob(t, b, startJob(t, b, "/api/hosts/local/run", body).ID)
	if failed.State != jobs.Failed || failed.Error != "docker compose up exited with code 1: Error response from daemon: port is already allocated" {
		t.Fatalf("failed %+v", failed)
	}
	if d := deployOf(t, failed); d.Code != 1 {
		t.Errorf("result %+v", d)
	}
	if es := deployEntries(h); len(es) != 1 || es[0].Result != "failed" || !strings.Contains(es[0].Detail, "port is already allocated") {
		t.Errorf("activity %+v", es)
	}

	// Back to edit: the same dialog may replace the file its failed deploy left.
	h.cli.up = nil
	body["yaml"] = "services: {second: {}}\n"
	if r := b.do("POST", "/api/hosts/local/run", body); r.status != 409 {
		t.Fatalf("without after: %d", r.status)
	}
	body["after"] = "0123456789abcdef" // not a job
	if r := b.do("POST", "/api/hosts/local/run", body); r.status != 409 {
		t.Fatalf("after an unknown job: %d", r.status)
	}
	body["after"] = failed.ID
	other := map[string]any{"mode": "compose", "project": "films", "yaml": "x: 1\n", "after": failed.ID}
	if err := os.MkdirAll(filepath.Join(h.dir, "stacks", "films"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(h.dir, "stacks", "films", "compose.yaml"), []byte("keep: me\n"), 0o644)
	if r := b.do("POST", "/api/hosts/local/run", other); r.status != 409 {
		t.Fatalf("after another project's job: %d", r.status)
	}
	done := waitJob(t, b, startJob(t, b, "/api/hosts/local/run", body).ID)
	if done.State != jobs.Done {
		t.Fatalf("done %+v", done)
	}
	if got, _ := os.ReadFile(filepath.Join(h.dir, "stacks", "tv", "compose.yaml")); string(got) != "services: {second: {}}\n" {
		t.Errorf("file %q", got)
	}
	// A finished deploy can't be used to replace a file.
	if r := b.do("POST", "/api/hosts/local/run", map[string]any{"mode": "compose", "project": "tv", "yaml": "y: 1\n", "after": done.ID}); r.status != 409 {
		t.Errorf("after a deploy that worked: %d", r.status)
	}
}

func writeStack(t *testing.T, h *harness, project string) string {
	t.Helper()
	file := filepath.Join(h.dir, "stacks", project, "compose.yaml")
	os.MkdirAll(filepath.Dir(file), 0o755)
	os.WriteFile(file, []byte("services: {}\n"), 0o644)
	return file
}

func TestRedeploy(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	if r := b.do("POST", "/api/hosts/local/stacks/media/redeploy", nil); r.status != 404 || r.str("code") != "no_stack" {
		t.Fatalf("no file yet: %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/hosts/local/stacks/Bad%20Name/redeploy", nil); r.status != 400 {
		t.Fatalf("bad name: %d %v", r.status, r.body)
	}
	file := writeStack(t, h, "media") // the fake engine's media project: worker and imgproxy
	j := startJob(t, b, "/api/hosts/local/stacks/media/redeploy", nil)
	if j.Title != "Redeploying media" {
		t.Errorf("title %q", j.Title)
	}
	done := waitJob(t, b, j.ID)
	if done.State != jobs.Done || done.Message != "Redeployed media · 2 containers" {
		t.Fatalf("done %+v", done)
	}
	if got := strings.Join(h.cli.last(), " "); got != "compose -p media -f "+file+" up -d --remove-orphans" {
		t.Errorf("ran %q (redeploys don't pull)", got)
	}
	if es := deployEntries(h); len(es) != 1 || es[0].Action != "Redeployed project" || es[0].Target != "media" || es[0].Detail != "2 containers" {
		t.Errorf("activity %+v", es)
	}
}

func TestOneDeployPerProject(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	writeStack(t, h, "media")
	release, _ := h.cli.blockUp()
	defer release()
	first := startJob(t, b, "/api/hosts/local/stacks/media/redeploy", nil)
	if r := b.do("POST", "/api/hosts/local/stacks/media/redeploy", nil); r.status != 409 || r.str("code") != "already_deploying" || r.str("error") != "media is already deploying." {
		t.Fatalf("second: %d %v", r.status, r.body)
	}
	// Another project isn't held up.
	writeStack(t, h, "tv")
	other := startJob(t, b, "/api/hosts/local/stacks/tv/redeploy", nil)
	release()
	waitJob(t, b, first.ID)
	waitJob(t, b, other.ID)
	waitJob(t, b, startJob(t, b, "/api/hosts/local/stacks/media/redeploy", nil).ID)
}

func TestCancelADeploy(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	writeStack(t, h, "media")
	release, killed := h.cli.blockUp()
	defer release()
	j := startJob(t, b, "/api/hosts/local/stacks/media/redeploy", nil)
	time.Sleep(100 * time.Millisecond)
	if r := b.do("POST", "/api/jobs/"+j.ID+"/cancel", nil); r.status != 202 {
		t.Fatalf("cancel: %d", r.status)
	}
	select {
	case <-killed:
	case <-time.After(5 * time.Second):
		t.Fatal("the CLI wasn't stopped")
	}
	if done := waitJob(t, b, j.ID); done.State != jobs.Cancelled {
		t.Fatalf("done %+v", done)
	}
	es := deployEntries(h)
	if len(es) != 1 || es[0].Result != "cancelled" || es[0].Detail != "Cancelled before it finished. Some containers may have started." {
		t.Errorf("activity %+v", es)
	}
	// The project is free again.
	h.cli.up = nil
	waitJob(t, b, startJob(t, b, "/api/hosts/local/stacks/media/redeploy", nil).ID)
}

func TestDeployOutputIsPublished(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	writeStack(t, h, "media")
	release, _ := h.cli.blockUp()
	defer release()
	msgs, stream, cancel := b.sse(t)
	defer cancel()
	j := startJob(t, b, "/api/hosts/local/stacks/media/redeploy", nil)
	if r := b.do("POST", "/api/stream/subscriptions", map[string]any{"stream": stream, "add": []string{"job/" + j.ID}}); r.status != 204 {
		t.Fatalf("subscribe: %d %v", r.status, r.body)
	}
	// What came before subscribing is in the job; what comes after arrives as events.
	before := getJob(t, b, j.ID).Lines
	if len(before) == 0 || before[0].Stream != "cmd" {
		t.Fatalf("lines so far %+v", before)
	}
	if r := b.do("POST", "/api/stream/subscriptions", map[string]any{"stream": stream, "add": []string{"job/nope"}}); r.status != 400 {
		t.Errorf("a topic that isn't a job: %d", r.status)
	}
	release()
	m := waitMsg(t, msgs, func(m sseMsg) bool { return m.data["topic"] == "job/"+j.ID && m.data["type"] == "line" })
	l, _ := m.data["data"].(map[string]any)
	if l["t"] != " Container media-worker-1 Started" || l["s"] != "out" || l["n"] != float64(len(before)) {
		t.Errorf("event %v, after %d lines", l, len(before))
	}
	waitJob(t, b, j.ID)
}

func TestPublishedTopic(t *testing.T) {
	for topic, want := range map[string]bool{
		"jobs": true, "job/0123456789abcdef": true, "notices": true,
		"job/": false, "job/nope": false, "job/0123456789ABCDEF": false, "job/0123456789abcdef0": false, "stats/x": false,
	} {
		if PublishedTopic(topic) != want {
			t.Errorf("%q: %v", topic, !want)
		}
	}
}

func TestDeployFromATemplate(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	tpl := "services:\n  web:\n    image: nginx:${TAG:-1.27}\n    environment:\n      - PASSWORD=${PASSWORD}\n      - \"GREETING=${HELLO:-hi}\"\n"
	if r := b.do("POST", "/api/templates", map[string]any{"name": "Web", "yaml": tpl}); r.status != 201 {
		t.Fatalf("create: %d %v", r.status, r.body)
	}

	// The preview says what's missing without asking the agent.
	calls := len(h.cli.calls)
	r := b.do("POST", "/api/hosts/local/run/preview", map[string]any{"mode": "compose", "project": "site", "yaml": tpl})
	if r.status != 200 || r.body["ready"] == true || !strings.Contains(fmt.Sprint(r.body["checks"]), "Fill in PASSWORD: these values have no default.") {
		t.Fatalf("missing: %d %v", r.status, r.body)
	}
	if len(h.cli.calls) != calls {
		t.Error("asked the agent with a value missing")
	}
	r = b.do("POST", "/api/hosts/local/run/preview", map[string]any{"mode": "compose", "project": "site", "yaml": tpl, "values": map[string]string{"PASSWORD": "a\nb"}})
	if r.body["ready"] == true || !strings.Contains(fmt.Sprint(r.body["checks"]), "can't contain a line break") {
		t.Fatalf("bad value: %v", r.body)
	}
	values := map[string]string{"PASSWORD": "p$w", "HELLO": `say "hi"`}
	r = b.do("POST", "/api/hosts/local/run/preview", map[string]any{"mode": "compose", "project": "site", "yaml": tpl, "values": values})
	checks := r.body["checks"].([]any)
	if r.status != 200 || r.body["ready"] != true || checks[0].(map[string]any)["text"] != "All template values are filled in" {
		t.Fatalf("filled: %d %v", r.status, r.body)
	}
	// Without fill-ins the preview passes through as before.
	r = b.do("POST", "/api/hosts/local/run/preview", map[string]any{"mode": "compose", "project": "other", "yaml": "services:\n  web:\n    image: nginx\n"})
	if r.status != 200 || r.body["ready"] != true || strings.Contains(fmt.Sprint(r.body["checks"]), "template values") {
		t.Fatalf("plain: %d %v", r.status, r.body)
	}

	// A deploy with a value missing is refused; with them, the file holds plain values.
	if r := b.do("POST", "/api/hosts/local/run", map[string]any{"mode": "compose", "project": "site", "yaml": tpl}); r.status != 409 || r.str("code") != "not_ready" {
		t.Fatalf("missing on run: %d %v", r.status, r.body)
	}
	j := startJob(t, b, "/api/hosts/local/run", map[string]any{"mode": "compose", "project": "site", "yaml": tpl, "values": values, "template": "web"})
	done := waitJob(t, b, j.ID)
	if done.State != jobs.Done {
		t.Fatalf("done %+v", done)
	}
	saved, _ := os.ReadFile(filepath.Join(h.dir, "stacks", "site", "compose.yaml"))
	want := "services:\n  web:\n    image: nginx:1.27\n    environment:\n      - PASSWORD=p$$w\n      - \"GREETING=say \\\"hi\\\"\"\n"
	if string(saved) != want {
		t.Errorf("saved:\n%s\nwant:\n%s", saved, want)
	}
	if d := deployOf(t, done); d.Template != "web" || d.TemplateName != "Web" {
		t.Errorf("result %+v", d)
	}
	if r := b.do("GET", "/api/templates/web", nil); r.body["used"] != float64(1) {
		t.Errorf("used: %v", r.body["used"])
	}
	if es := deployEntries(h); len(es) != 1 || es[0].Detail != "0 containers · from template Web" {
		t.Errorf("activity %+v", es)
	}
}

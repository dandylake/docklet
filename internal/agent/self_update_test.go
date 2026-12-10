package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"docklet/internal/docker"
	"docklet/internal/registry"
)

func TestUpdateTarget(t *testing.T) {
	cases := []struct{ ref, version, want string }{
		{"ghcr.io/dandylake/docklet:0.4.0", "0.5.0", "ghcr.io/dandylake/docklet:0.5.0"}, // the join command's agents
		{"ghcr.io/dandylake/docklet:v0.4.0", "0.5.0", "ghcr.io/dandylake/docklet:v0.5.0"},
		{"ghcr.io/dandylake/docklet:0.4.0", "v0.5.0-rc.1", "ghcr.io/dandylake/docklet:0.5.0-rc.1"},
		{"ghcr.io/dandylake/docklet:latest", "0.5.0", "ghcr.io/dandylake/docklet:latest"}, // a line: pulled again
		{"ghcr.io/dandylake/docklet:0.4", "0.5.0", "ghcr.io/dandylake/docklet:0.4"},
		{"ghcr.io/dandylake/docklet", "0.5.0", "ghcr.io/dandylake/docklet:latest"},
		{"ghcr.io/dandylake/docklet:0.4.0", "", "ghcr.io/dandylake/docklet:0.4.0"}, // no release known
		{"docklet:dev", "0.5.0", "docklet:dev"},
		{"ghcr.io/dandylake/docklet:0.6.0-rc.1", "0.5.0", "ghcr.io/dandylake/docklet:0.6.0-rc.1"}, // never back
		{"ghcr.io/dandylake/docklet:0.5.0-rc.1", "0.5.0", "ghcr.io/dandylake/docklet:0.5.0"},
	}
	for _, c := range cases {
		if got, err := updateTarget(c.ref, c.version); err != nil || got != c.want {
			t.Errorf("updateTarget(%q, %q) = %q, %v; want %q", c.ref, c.version, got, err, c.want)
		}
	}
	if _, err := updateTarget("ghcr.io/dandylake/docklet@sha256:"+strings.Repeat("a", 64), "0.5.0"); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Errorf("a digest: %v", err)
	}
}

func TestDropImageDefaults(t *testing.T) {
	var cfg, img map[string]any
	_ = json.Unmarshal([]byte(`{
		"Env": ["PATH=/usr/lib/postgresql/16/bin:/usr/bin", "PG_VERSION=16.4", "POSTGRES_PASSWORD=secret"],
		"Labels": {"org.opencontainers.image.version": "16.4", "com.docker.compose.project": "db"},
		"Cmd": ["postgres"], "Entrypoint": ["docker-entrypoint.sh"],
		"WorkingDir": "", "User": "999", "ExposedPorts": {"5432/tcp": {}, "9187/tcp": {}},
		"Healthcheck": {"Test": ["CMD", "pg_isready"]}
	}`), &cfg)
	_ = json.Unmarshal([]byte(`{
		"Env": ["PATH=/usr/lib/postgresql/16/bin:/usr/bin", "PG_VERSION=16.4"],
		"Labels": {"org.opencontainers.image.version": "16.4"},
		"Cmd": ["postgres"], "Entrypoint": ["docker-entrypoint.sh"], "WorkingDir": "", "User": "",
		"ExposedPorts": {"5432/tcp": {}}
	}`), &img)
	dropImageDefaults(cfg, img)
	if got := cfg["Env"]; !reflect.DeepEqual(got, []any{"POSTGRES_PASSWORD=secret"}) {
		t.Errorf("env %v", got)
	}
	if got := cfg["Labels"]; !reflect.DeepEqual(got, map[string]any{"com.docker.compose.project": "db"}) {
		t.Errorf("labels %v", got)
	}
	if got := cfg["ExposedPorts"]; !reflect.DeepEqual(got, map[string]any{"9187/tcp": map[string]any{}}) {
		t.Errorf("ports %v", got)
	}
	for _, k := range []string{"Cmd", "Entrypoint", "WorkingDir"} {
		if _, ok := cfg[k]; ok {
			t.Errorf("%s should go: the new image's applies", k)
		}
	}
	if cfg["User"] != "999" || cfg["Healthcheck"] == nil {
		t.Errorf("the container's own settings stay: %v %v", cfg["User"], cfg["Healthcheck"])
	}

	// A command of its own on the image's entry point stays; an entry point of its
	// own keeps its command too.
	cfg = map[string]any{"Cmd": []any{"agent", "--panel", "x"}, "Entrypoint": []any{"docklet"}}
	img = map[string]any{"Entrypoint": []any{"docklet"}}
	dropImageDefaults(cfg, img)
	if cfg["Cmd"] == nil || cfg["Entrypoint"] != nil {
		t.Errorf("own command: %v", cfg)
	}
	cfg = map[string]any{"Cmd": []any{"x"}, "Entrypoint": []any{"/bin/sh"}}
	img = map[string]any{"Cmd": []any{"x"}, "Entrypoint": []any{"/entry"}}
	dropImageDefaults(cfg, img)
	if cfg["Cmd"] == nil || cfg["Entrypoint"] == nil {
		t.Errorf("own entry point: %v", cfg)
	}
}

func TestKeepAnonymousVolumes(t *testing.T) {
	hc := map[string]any{"Binds": []any{"/var/run/docker.sock:/var/run/docker.sock", "pgdata:/var/lib/postgresql/data"}}
	anon := strings.Repeat("f", 64)
	keepAnonymousVolumes(hc, []docker.Mount{
		{Type: "bind", Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock", RW: true},
		{Type: "volume", Name: "pgdata", Destination: "/var/lib/postgresql/data", RW: true},
		{Type: "volume", Name: anon, Destination: "/state", RW: true},
		{Type: "volume", Name: "ro", Destination: "/conf", RW: false},
	})
	want := []any{"/var/run/docker.sock:/var/run/docker.sock", "pgdata:/var/lib/postgresql/data", anon + ":/state", "ro:/conf:ro"}
	if !reflect.DeepEqual(hc["Binds"], want) {
		t.Errorf("binds %v", hc["Binds"])
	}
}

// dockletAgent is a fake engine with a Docklet container, docklet, on
// ghcr.io/dandylake/docklet:<tag>, which the agent takes for its own.
func dockletAgent(t *testing.T, tag string) (*Agent, string) {
	t.Helper()
	a, _ := fakeAgent(t)
	ctx := context.Background()
	ref, _ := registry.Parse("ghcr.io/dandylake/docklet:" + tag)
	if err := a.pull(ctx, ref); err != nil {
		t.Fatal(err)
	}
	sock := strings.TrimPrefix(a.dc.Host(), "unix://")
	var created struct {
		ID string `json:"Id"`
	}
	body := map[string]any{"Image": ref.String(), "Cmd": []string{"agent", "--panel", "https://panel"},
		"HostConfig": map[string]any{"Binds": []string{sock + ":" + sock, "docklet-agent:/state"}, "RestartPolicy": map[string]any{"Name": "unless-stopped"}}}
	if err := a.dc.JSON(ctx, http.MethodPost, "/containers/create", map[string][]string{"name": {"docklet"}}, body, &created); err != nil {
		t.Fatal(err)
	}
	if err := a.post(ctx, "/containers/"+created.ID+"/start", nil); err != nil {
		t.Fatal(err)
	}
	a.SetSelf(Self{Ref: created.ID, StateDir: "/state"})
	return a, created.ID
}

func TestSelfUpdate(t *testing.T) {
	a, id := dockletAgent(t, "0.4.0")
	ctx := context.Background()
	before, _ := a.inspect(ctx, id)

	w, m := req(t, a, "POST", "/self/update", `{"version":"0.5.0"}`)
	if w.Code != 200 || m["state"] != "started" || m["from"] != "ghcr.io/dandylake/docklet:0.4.0" || m["to"] != "ghcr.io/dandylake/docklet:0.5.0" || m["oldImage"] != before.Image {
		t.Fatalf("start: %d %v", w.Code, m)
	}
	// The helper runs the image Docklet runs now, with Docker's socket and nothing else.
	h, err := a.inspect(ctx, "docklet-update")
	if err != nil || h.Image != before.Image || h.Config.Labels[ReplaceLabel] != "docklet" || !h.State.Running {
		t.Fatalf("helper: %+v %v", h, err)
	}
	var full struct {
		Args       []string
		HostConfig struct{ Binds []string }
	}
	_ = a.dc.JSON(ctx, http.MethodGet, "/containers/docklet-update/json", nil, nil, &full)
	sock := strings.TrimPrefix(a.dc.Host(), "unix://")
	if strings.Join(full.Args, " ") != "self-replace --container "+id+" --image ghcr.io/dandylake/docklet:0.5.0" || !reflect.DeepEqual(full.HostConfig.Binds, []string{sock + ":" + sock}) {
		t.Errorf("helper: %v %v", full.Args, full.HostConfig.Binds)
	}
	// One at a time.
	if w, m := req(t, a, "POST", "/self/update", `{"version":"0.5.0"}`); w.Code != 409 || m["code"] != "busy" {
		t.Errorf("twice: %d %v", w.Code, m)
	}
	if _, m := req(t, a, "GET", "/self/update", ""); m["state"] != "running" {
		t.Errorf("result while it runs: %v", m)
	}

	// The helper's side: the new container takes the old one's name and settings.
	ReplaceGrace, RunningWait = 0, 50*time.Millisecond
	if err := a.Replace(ctx, id, "ghcr.io/dandylake/docklet:0.5.0"); err != nil {
		t.Fatal(err)
	}
	after, err := a.inspect(ctx, "docklet")
	if err != nil || after.ID == id || after.Config.Image != "ghcr.io/dandylake/docklet:0.5.0" || !after.State.Running {
		t.Fatalf("replaced: %+v %v", after, err)
	}
	_ = a.dc.JSON(ctx, http.MethodGet, "/containers/docklet/json", nil, nil, &full)
	if strings.Join(full.Args, " ") != "agent --panel https://panel" || !strings.Contains(strings.Join(full.HostConfig.Binds, " "), "docklet-agent:/state") {
		t.Errorf("settings: %v %v", full.Args, full.HostConfig.Binds)
	}
	if _, err := a.inspect(ctx, id); err == nil {
		t.Error("the old container should be gone")
	}

	// Once the helper has ended, its result is read back and it goes.
	_ = a.post(ctx, "/containers/docklet-update/stop", nil)
	a.SetSelf(Self{Ref: "docklet", StateDir: "/state"})
	if _, m := req(t, a, "GET", "/self/update", ""); m["state"] != "failed" {
		t.Errorf("result: %v", m) // the fake's logs say nothing of an outcome
	}
	if _, err := a.inspect(ctx, "docklet-update"); err == nil {
		t.Error("the helper should be gone once read")
	}
}

func TestSelfUpdateCurrent(t *testing.T) {
	a, _ := dockletAgent(t, "latest")
	w, m := req(t, a, "POST", "/self/update", `{"version":"0.5.0"}`)
	if w.Code != 200 || m["state"] != "current" || m["to"] != "ghcr.io/dandylake/docklet:latest" {
		t.Fatalf("%d %v", w.Code, m)
	}
	if _, err := a.inspect(context.Background(), "docklet-update"); err == nil {
		t.Error("no helper when there's nothing newer")
	}
}

func TestSelfUpdateRollsBack(t *testing.T) {
	a, id := dockletAgent(t, "0.4.0")
	ctx := context.Background()
	ref, _ := registry.Parse("ghcr.io/dandylake/docklet:0.5.0")
	_ = a.pull(ctx, ref)
	before, _ := a.inspect(ctx, id)
	ReplaceGrace, RunningWait = 0, 300*time.Millisecond
	// The new container stops at once.
	go func() {
		for i := 0; i < 100; i++ {
			if c, err := a.inspect(ctx, "docklet"); err == nil && c.ID != id && c.State.Running {
				_ = a.post(ctx, "/containers/"+c.ID+"/stop", nil)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	err := a.Replace(ctx, id, ref.String())
	if err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("err %v", err)
	}
	back, err := a.inspect(ctx, "docklet")
	if err != nil || back.ID != id || back.Image != before.Image || !back.State.Running {
		t.Fatalf("put back: %+v %v", back, err)
	}
	if list, _ := a.dc.Containers(ctx, true); len(list) > 0 {
		for _, c := range list {
			if c.Image == ref.String() {
				t.Errorf("the new container should be gone: %v", c.Names)
			}
		}
	}
}

func TestSelfUpdateNotInContainer(t *testing.T) {
	a, _ := fakeAgent(t)
	if w, m := req(t, a, "POST", "/self/update", `{}`); w.Code != 409 || m["code"] != "not_container" {
		t.Errorf("%d %v", w.Code, m)
	}
}

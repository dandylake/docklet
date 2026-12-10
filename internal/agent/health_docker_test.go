package agent

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"docklet/internal/docker"
	"docklet/internal/registry"
)

// TestRealDockerHealthWait checks that an update waits for Docker's own verdict on a
// container's health, however long its health check takes to reach one. Opt in with
// DOCKLET_TEST_DOCKER=1; uses alpine:3.22.
func TestRealDockerHealthWait(t *testing.T) {
	if os.Getenv("DOCKLET_TEST_DOCKER") == "" {
		t.Skip("set DOCKLET_TEST_DOCKER=1 to run against the local Docker")
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	dc, err := docker.New(host)
	if err != nil || dc.Ping(context.Background()) != nil {
		t.Fatalf("docker: %v", err)
	}
	ctx := context.Background()
	a := New(dc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	healthPoll = 100 * time.Millisecond
	t.Cleanup(func() { healthPoll, HealthBackstop = 500*time.Millisecond, 30*time.Minute })

	// start runs a container whose health check passes once /tmp/ready exists.
	start := func(name, cmd string, startPeriod time.Duration) string {
		t.Helper()
		del := func() { dc.Do(ctx, http.MethodDelete, "/containers/"+name, url.Values{"force": {"1"}}, nil, "") }
		del()
		t.Cleanup(del)
		var made struct {
			ID string `json:"Id"`
		}
		err := dc.JSON(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, map[string]any{
			"Image": "alpine:3.22",
			"Cmd":   []string{"sh", "-c", cmd},
			"Healthcheck": map[string]any{
				"Test":        []string{"CMD-SHELL", "test -f /tmp/ready"},
				"Interval":    int64(time.Second),
				"Timeout":     int64(time.Second),
				"Retries":     2,
				"StartPeriod": int64(startPeriod),
			},
		}, &made)
		if err != nil {
			t.Fatal(err)
		}
		if err := dc.JSON(ctx, http.MethodPost, "/containers/"+made.ID+"/start", nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		return made.ID
	}

	t.Run("slow to start", func(t *testing.T) {
		// Starting for 6 s, inside its start period: Docker says starting until it's ready.
		id := start("docklet-test-health-slow", "sleep 6; touch /tmp/ready; sleep 600", 20*time.Second)
		began := time.Now()
		if err := a.waitHealthy(ctx, id); err != nil {
			t.Fatalf("should wait until it's healthy: %v", err)
		}
		if took := time.Since(began); took < 5*time.Second {
			t.Errorf("healthy after %v, before it was ready", took)
		}
	})

	t.Run("unhealthy", func(t *testing.T) {
		id := start("docklet-test-health-bad", "sleep 600", 0)
		err := a.waitHealthy(ctx, id)
		if err == nil || err.Error() != "The new container is unhealthy." {
			t.Fatalf("should take Docker's unhealthy: %v", err)
		}
	})

	t.Run("Docker never decides", func(t *testing.T) {
		HealthBackstop = 2 * time.Second
		id := start("docklet-test-health-never", "sleep 600", time.Minute)
		err := a.waitHealthy(ctx, id)
		if err == nil || !strings.Contains(err.Error(), "still hadn't said whether it's healthy") {
			t.Fatalf("should give up at the backstop: %v", err)
		}
	})
}

// TestRealDockerSelfGuard takes a real container for Docklet's own and checks that
// the panel's Docker calls can't stop or remove it, by name, ID or ID's start, and
// that a restart still goes through. Opt in with DOCKLET_TEST_DOCKER=1.
func TestRealDockerSelfGuard(t *testing.T) {
	if os.Getenv("DOCKLET_TEST_DOCKER") == "" {
		t.Skip("set DOCKLET_TEST_DOCKER=1 to run against the local Docker")
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	dc, err := docker.New(host)
	if err != nil || dc.Ping(context.Background()) != nil {
		t.Fatalf("docker: %v", err)
	}
	ctx := context.Background()
	// Docklet and Caddy in one Compose project, as deploy/compose.https.yml has them.
	run := func(name string) string {
		del := func() { dc.Do(ctx, http.MethodDelete, "/containers/"+name, url.Values{"force": {"1"}}, nil, "") }
		del()
		t.Cleanup(del)
		var made struct {
			ID string `json:"Id"`
		}
		if err := dc.JSON(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, map[string]any{
			"Image": "alpine:3.22", "Cmd": []string{"sleep", "600"}, "Labels": map[string]string{composeProject: "docklet-test"},
		}, &made); err != nil {
			t.Fatal(err)
		}
		if err := dc.JSON(ctx, http.MethodPost, "/containers/"+made.ID+"/start", nil, nil, nil); err != nil {
			t.Fatal(err)
		}
		return made.ID
	}
	const name = "docklet-test-self"
	var made struct{ ID string }
	made.ID = run(name)
	caddy := run("docklet-test-caddy")
	a := New(dc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	a.SetSelf(Self{Ref: made.ID})
	for _, p := range []string{"/docker/containers/" + name + "/stop", "/docker/v1.43/containers/" + made.ID[:12] + "/kill", "/docker/containers/" + made.ID + "/pause"} {
		if w := call(t, a, "POST", p, ""); w.Code != 403 || !strings.Contains(w.Body.String(), "docklet_self") {
			t.Errorf("%s: %d %s", p, w.Code, w.Body)
		}
	}
	if w := call(t, a, "DELETE", "/docker/containers/"+name+"?force=1", ""); w.Code != 403 {
		t.Errorf("remove: %d %s", w.Code, w.Body)
	}
	if w := call(t, a, "POST", "/docker/containers/"+caddy[:12]+"/stop", ""); w.Code != 403 || !strings.Contains(w.Body.String(), "docklet-test-caddy: it's part of Docklet's Compose project") {
		t.Errorf("caddy: %d %s", w.Code, w.Body)
	}
	if w := call(t, a, "POST", "/docker/containers/"+name+"/restart?t=0", ""); w.Code != 204 {
		t.Errorf("restart: %d %s", w.Code, w.Body)
	}
	ins, err := dc.Inspect(ctx, made.ID)
	if err != nil || !ins.State.Running {
		t.Fatalf("it should still be running: %v", err)
	}
}

// TestRealDockerSelfReplace runs Update Docklet's helper side against the local
// Docker: alpine:3.22 replaced by alpine:3.21, keeping the container's settings and
// volumes (an anonymous one too), and put back when the new one isn't healthy. Opt
// in with DOCKLET_TEST_DOCKER=1; pulls alpine:3.21.
func TestRealDockerSelfReplace(t *testing.T) {
	if os.Getenv("DOCKLET_TEST_DOCKER") == "" {
		t.Skip("set DOCKLET_TEST_DOCKER=1 to run against the local Docker")
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	dc, err := docker.New(host)
	if err != nil || dc.Ping(context.Background()) != nil {
		t.Fatalf("docker: %v", err)
	}
	ctx := context.Background()
	a := New(dc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	healthPoll, ReplaceGrace = 100*time.Millisecond, 0
	t.Cleanup(func() { healthPoll, ReplaceGrace = 500*time.Millisecond, 3*time.Second })
	if err := a.pull(ctx, mustRef(t, "alpine:3.21")); err != nil {
		t.Fatal(err)
	}
	const name = "docklet-test-replace"
	del := func() {
		for _, n := range []string{name, oldName(name)} {
			dc.Do(ctx, http.MethodDelete, "/containers/"+n, url.Values{"force": {"1"}, "v": {"1"}}, nil, "")
		}
		dc.Do(ctx, http.MethodDelete, "/volumes/docklet-test-replace-state", nil, nil, "")
	}
	start := func(health string) string {
		t.Helper()
		del()
		t.Cleanup(del)
		var made struct {
			ID string `json:"Id"`
		}
		err := dc.JSON(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, map[string]any{
			"Image": "alpine:3.22", "Env": []string{"FOO=bar"}, "Labels": map[string]string{"test": "yes"},
			"Cmd":         []string{"sh", "-c", "echo kept > /data/x; sleep 600"},
			"Volumes":     map[string]any{"/data": map[string]any{}}, // anonymous
			"Healthcheck": map[string]any{"Test": []string{"CMD-SHELL", health}, "Interval": int64(time.Second), "Timeout": int64(time.Second), "Retries": 2},
			"HostConfig":  map[string]any{"Binds": []string{"docklet-test-replace-state:/state"}, "RestartPolicy": map[string]any{"Name": "unless-stopped"}},
		}, &made)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.post(ctx, "/containers/"+made.ID+"/start", nil); err != nil {
			t.Fatal(err)
		}
		if err := a.waitHealthy(ctx, made.ID); err != nil {
			t.Fatal(err)
		}
		return made.ID
	}
	anonVolume := func(id string) string {
		ins, _ := dc.Inspect(ctx, id)
		for _, m := range ins.Mounts {
			if m.Destination == "/data" {
				return m.Name
			}
		}
		return ""
	}

	t.Run("healthy", func(t *testing.T) {
		id := start("test -f /data/x")
		vol := anonVolume(id)
		if err := a.Replace(ctx, id, "alpine:3.21"); err != nil {
			t.Fatal(err)
		}
		var n struct {
			ID     string `json:"Id"`
			Config struct {
				Image  string
				Env    []string
				Labels map[string]string
			}
			HostConfig struct {
				Binds         []string
				RestartPolicy struct{ Name string }
			}
		}
		if err := dc.JSON(ctx, http.MethodGet, "/containers/"+name+"/json", nil, nil, &n); err != nil {
			t.Fatal(err)
		}
		if n.ID == id || n.Config.Image != "alpine:3.21" || n.HostConfig.RestartPolicy.Name != "unless-stopped" || n.Config.Labels["test"] != "yes" {
			t.Errorf("replaced: %+v", n)
		}
		if !strings.Contains(strings.Join(n.Config.Env, " "), "FOO=bar") || !strings.Contains(strings.Join(n.HostConfig.Binds, " "), "docklet-test-replace-state:/state") {
			t.Errorf("settings: %v %v", n.Config.Env, n.HostConfig.Binds)
		}
		if got := anonVolume(n.ID); got == "" || got != vol {
			t.Errorf("anonymous volume %q, want the old one %q", got, vol)
		}
		if _, err := dc.Inspect(ctx, id); err == nil {
			t.Error("the old container should be gone")
		}
	})

	t.Run("put back", func(t *testing.T) {
		id := start("grep -q '^3.22' /etc/alpine-release") // unhealthy on 3.21
		err := a.Replace(ctx, id, "alpine:3.21")
		if err == nil || err.Error() != "The new container is unhealthy." {
			t.Fatalf("err %v", err)
		}
		back, err := dc.Inspect(ctx, name)
		if err != nil || back.ID != id || !back.State.Running {
			t.Fatalf("the old one should be back and running: %+v %v", back, err)
		}
		if _, err := dc.Inspect(ctx, oldName(name)); err == nil {
			t.Error("nothing left under the old name")
		}
	})
}

func mustRef(t *testing.T, s string) registry.Ref {
	t.Helper()
	r, err := registry.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

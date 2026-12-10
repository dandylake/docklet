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

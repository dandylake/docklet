package agent

import (
	"testing"
	"time"

	"docklet/internal/docker"
)

func ins(state docker.ContainerState, restarts int, memLimit int64) docker.ContainerJSON {
	var j docker.ContainerJSON
	j.State, j.RestartCount = state, restarts
	j.HostConfig.Memory = memLimit
	return j
}

func ts(t time.Time) string { return t.Format(time.RFC3339Nano) }

func TestIssueWording(t *testing.T) {
	t0 := time.Date(2026, 12, 3, 4, 0, 0, 0, time.UTC)
	cases := []struct {
		name                          string
		kind                          string
		st                            docker.ContainerState
		limit                         int64
		since                         int64
		problem, detail, tone, action string
		wantSince                     int64
	}{
		{"crash loop, quick exit", "crashloop", docker.ContainerState{Status: "restarting", ExitCode: 1, StartedAt: ts(t0), FinishedAt: ts(t0.Add(3 * time.Second))}, 0, 0,
			"Crash loop", "Exits with code 1 a few seconds after start", "red", "stop", t0.Add(3 * time.Second).UnixMilli()},
		{"crash loop, since from the event log", "crashloop", docker.ContainerState{Status: "restarting", ExitCode: 2, StartedAt: ts(t0), FinishedAt: ts(t0.Add(130 * time.Second))}, 0, 42,
			"Crash loop", "Exits with code 2 about 2 minutes after start", "red", "stop", 42},
		{"oom with a limit", "oom", docker.ContainerState{Status: "exited", OOMKilled: true, ExitCode: 137, FinishedAt: ts(t0)}, 512 << 20, 0,
			"Out of memory", "Killed at its 512 MB limit (exit 137)", "red", "restart", t0.UnixMilli()},
		{"oom without a limit", "oom", docker.ContainerState{Status: "exited", OOMKilled: true, ExitCode: 137, FinishedAt: ts(t0)}, 0, 0,
			"Out of memory", "The machine ran out of memory and killed it (exit 137)", "red", "restart", t0.UnixMilli()},
		{"unhealthy", "unhealthy", docker.ContainerState{Status: "running", Health: &docker.Health{Status: "unhealthy", FailingStreak: 3, Log: []docker.HealthLog{
			{Start: ts(t0), ExitCode: 0}, {Start: ts(t0.Add(30 * time.Second)), ExitCode: 1}, {Start: ts(t0.Add(60 * time.Second)), ExitCode: 1}, {Start: ts(t0.Add(90 * time.Second)), ExitCode: 1}}}}, 0, 0,
			"Unhealthy", "Health check failed 3 times in a row", "amber", "restart", t0.Add(30 * time.Second).UnixMilli()},
		{"crashed", "crashed", docker.ContainerState{Status: "exited", ExitCode: 1, StartedAt: ts(t0), FinishedAt: ts(t0.Add(3 * time.Hour))}, 0, 0,
			"Exited (1)", "Exited with code 1 after running 3 hours", "red", "restart", t0.Add(3 * time.Hour).UnixMilli()},
		{"dead", "dead", docker.ContainerState{Status: "dead", FinishedAt: ts(t0)}, 0, 0,
			"Dead", "Docker couldn't finish stopping or removing it", "red", "remove", t0.UnixMilli()},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			is := IssueFor(Container{ID: "x", Name: "x", Kind: c.kind}, ins(c.st, 4, c.limit), c.since)
			if is.Problem != c.problem || is.Detail != c.detail || is.Tone != c.tone || is.Action != c.action || is.Since != c.wantSince || is.Restarts != 4 {
				t.Fatalf("got %+v", is)
			}
		})
	}
}

func TestHuman(t *testing.T) {
	for d, want := range map[time.Duration]string{
		time.Second: "1 second", 12 * time.Second: "12 seconds", 90 * time.Second: "2 minutes",
		time.Hour: "1 hour", 26 * time.Hour: "26 hours", 72 * time.Hour: "3 days",
	} {
		if got := human(d); got != want {
			t.Errorf("human(%v) = %q, want %q", d, got, want)
		}
	}
}

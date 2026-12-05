package agent

import (
	"strings"
	"testing"
	"time"

	"docklet/internal/docker"
)

// noticed records the notices an event log raises, worded without inspect.
type noticed struct {
	b   *evb
	got []string
}

// liveFrom starts a log whose events from `from` after its start raise notices.
func liveFrom(from time.Duration) *noticed {
	n := &noticed{b: newEvb()}
	n.b.log.Live(n.b.t.Add(from), func(x Notice) {
		x = describe(x, nil)
		n.got = append(n.got, x.Level+": "+x.Title+" · "+x.Body)
	})
	return n
}

// tick lets the exit window pass.
func (n *noticed) tick(after time.Duration) {
	n.b.t = n.b.t.Add(after)
	n.b.log.Tick(n.b.t.UnixMilli())
}

func (n *noticed) expect(t *testing.T, want ...string) {
	t.Helper()
	if got := strings.Join(n.got, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("\ngot:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
	n.got = nil
}

func TestNoticesForEachProblemOnce(t *testing.T) {
	n := liveFrom(0)
	b := n.b
	b.ctr(time.Second, "health_status: unhealthy", "nextcloud")
	b.ctr(30*time.Second, "health_status: unhealthy", "nextcloud") // still unhealthy: no news
	n.expect(t, "warn: nextcloud became unhealthy · Its health check is failing.")
	b.ctr(time.Minute, "health_status: healthy", "nextcloud")
	n.expect(t, "info: nextcloud is healthy again · ")

	b.ctr(time.Second, "oom", "imgproxy")
	b.ctr(10*time.Millisecond, "die", "imgproxy", "exitCode", "137")
	n.tick(time.Minute)
	n.expect(t, "error: imgproxy ran out of memory · The machine ran out of memory and killed it.")

	// A clean exit is noticed once the restart window has passed without a restart.
	b.ctr(time.Second, "die", "backup-job", "exitCode", "0")
	n.tick(5 * time.Second)
	n.expect(t)
	n.tick(6 * time.Second)
	n.expect(t, "info: backup-job exited · Exit code 0.")
	n.tick(time.Minute)
	n.expect(t)

	// docker kill from a shell.
	b.ctr(time.Second, "kill", "web", "signal", "9")
	b.ctr(50*time.Millisecond, "die", "web", "exitCode", "137")
	n.tick(11 * time.Second)
	n.expect(t, "warn: web was killed · Exit code 137.")

	// docker stop is a change somebody asked for: no notice.
	b.ctr(time.Second, "kill", "grafana", "signal", "15")
	b.ctr(100*time.Millisecond, "die", "grafana", "exitCode", "0")
	b.ctr(100*time.Millisecond, "stop", "grafana")
	n.tick(11 * time.Second)
	n.expect(t)

	// Docker 29 sends stop before die.
	b.ctr(time.Second, "kill", "web", "signal", "3")
	b.ctr(800*time.Millisecond, "stop", "web")
	b.ctr(15*time.Millisecond, "die", "web", "exitCode", "0")
	n.tick(11 * time.Second)
	n.expect(t)
}

func TestCrashLoopIsOneNoticeNotOnePerExit(t *testing.T) {
	n := liveFrom(0)
	b := n.b
	for i := 0; i < 5; i++ {
		b.ctr(20*time.Second, "die", "worker", "exitCode", "1")
		b.ctr(500*time.Millisecond, "start", "worker")
		n.tick(time.Second)
	}
	n.tick(time.Minute)
	n.expect(t, "error: worker keeps crashing · Restarted 3 times in 43 seconds, exiting with code 1.")

	// Docker's restart delay grows past the window: those exits stay quiet for a while.
	b.ctr(time.Minute, "die", "worker", "exitCode", "1")
	n.tick(time.Minute)
	n.expect(t)

	// One failed exit and a restart is not a loop, and isn't an exit either.
	b.ctr(time.Second, "die", "api", "exitCode", "2")
	b.ctr(time.Second, "start", "api")
	n.tick(time.Minute)
	n.expect(t)

	// Restarts somebody asked for aren't a crash loop.
	for i := 0; i < 4; i++ {
		b.ctr(time.Minute, "kill", "grafana", "signal", "15")
		b.ctr(100*time.Millisecond, "die", "grafana", "exitCode", "0")
		b.ctr(100*time.Millisecond, "stop", "grafana")
		b.ctr(100*time.Millisecond, "start", "grafana")
		b.ctr(10*time.Millisecond, "restart", "grafana")
	}
	n.tick(time.Minute)
	n.expect(t)
}

// The day's replay when Docklet starts fills the dashboard but raises nothing.
func TestNoNoticesFromTheReplay(t *testing.T) {
	n := liveFrom(time.Hour)
	b := n.b
	b.ctr(time.Minute, "health_status: unhealthy", "nextcloud")
	b.ctr(time.Minute, "oom", "imgproxy")
	b.ctr(time.Minute, "die", "worker", "exitCode", "1")
	n.tick(time.Minute)
	n.expect(t)
	if !strings.Contains(b.rows(), "nextcloud unhealthy") {
		t.Fatalf("the dashboard lost the replay: %s", b.rows())
	}
	// After the start, a recovery from the replayed state is news.
	b.ctr(time.Hour, "health_status: healthy", "nextcloud")
	n.expect(t, "info: nextcloud is healthy again · ")
}

func TestDescribeUsesWhatDockerSays(t *testing.T) {
	ins := &docker.ContainerJSON{}
	ins.HostConfig.Memory = 512 << 20
	ins.State.Health = &docker.Health{FailingStreak: 3}
	ins.State.StartedAt = "2026-12-03T04:00:00Z"
	ins.State.FinishedAt = "2026-12-03T04:05:00Z"
	for _, c := range []struct {
		n    Notice
		want string
	}{
		{Notice{Kind: "unhealthy", Name: "nextcloud"}, "Health check failed 3 times in a row."},
		{Notice{Kind: "oom", Name: "imgproxy"}, "Killed at its 512 MB limit."},
		{Notice{Kind: "exited", Name: "worker", code: 1}, "After running 5 minutes."},
		{Notice{Kind: "exited", Name: "backup-job"}, "Exit code 0 after running 5 minutes."},
		{Notice{Kind: "killed", Name: "web", code: 137}, "Exit code 137 after running 5 minutes."},
	} {
		if got := describe(c.n, ins).Body; got != c.want {
			t.Errorf("%s: %q, want %q", c.n.Kind, got, c.want)
		}
	}
}

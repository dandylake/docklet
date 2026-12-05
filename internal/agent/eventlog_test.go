package agent

import (
	"strings"
	"testing"
	"time"

	"docklet/internal/docker"
)

type evb struct {
	log *EventLog
	t   time.Time
}

func newEvb() *evb {
	return &evb{log: NewEventLog(), t: time.Date(2026, 12, 3, 4, 0, 0, 0, time.UTC)}
}

// at advances the clock and records an event.
func (b *evb) at(after time.Duration, typ, action, id string, attrs map[string]string) {
	b.t = b.t.Add(after)
	ev := docker.Event{Type: typ, Action: action, TimeNano: b.t.UnixNano(), Time: b.t.Unix()}
	ev.Actor.ID = id
	ev.Actor.Attributes = attrs
	b.log.Add(ev)
}

func (b *evb) ctr(after time.Duration, action, name string, extra ...string) {
	attrs := map[string]string{"name": name}
	for i := 0; i+1 < len(extra); i += 2 {
		attrs[extra[i]] = extra[i+1]
	}
	b.at(after, "container", action, "id-"+name, attrs)
}

// rows renders the log newest first as "object what tone".
func (b *evb) rows() string {
	var out []string
	for _, r := range b.log.Recent(50) {
		out = append(out, r.Object+" "+r.What+" "+r.Tone)
	}
	return strings.Join(out, " | ")
}

func expect(t *testing.T, b *evb, want string) {
	t.Helper()
	if got := b.rows(); got != want {
		t.Fatalf("\ngot:  %s\nwant: %s", got, want)
	}
}

func TestDockerStopIsOneRow(t *testing.T) {
	b := newEvb()
	b.ctr(0, "kill", "grafana", "signal", "15")
	b.ctr(300*time.Millisecond, "die", "grafana", "exitCode", "0")
	b.ctr(100*time.Millisecond, "stop", "grafana")
	expect(t, b, "grafana stopped muted")
}

// Docker 29 sends stop before die.
func TestDocker29StopIsOneRow(t *testing.T) {
	b := newEvb()
	b.ctr(0, "kill", "web", "signal", "3")
	b.ctr(800*time.Millisecond, "stop", "web")
	b.ctr(15*time.Millisecond, "die", "web", "exitCode", "0")
	b.ctr(10*time.Second, "kill", "slow", "signal", "15")
	b.ctr(10*time.Second, "kill", "slow", "signal", "9")
	b.ctr(100*time.Millisecond, "stop", "slow")
	b.ctr(10*time.Millisecond, "die", "slow", "exitCode", "137")
	b.ctr(time.Second, "kill", "grafana", "signal", "15")
	b.ctr(200*time.Millisecond, "stop", "grafana")
	b.ctr(10*time.Millisecond, "die", "grafana", "exitCode", "0")
	b.ctr(400*time.Millisecond, "start", "grafana")
	b.ctr(0, "restart", "grafana")
	expect(t, b, "grafana restarted muted | slow stopped muted | web stopped muted")
}

func TestDockerStopEscalatingToSIGKILL(t *testing.T) {
	b := newEvb()
	b.ctr(0, "kill", "slow", "signal", "15")
	b.ctr(3*time.Second, "kill", "slow", "signal", "9")
	b.ctr(100*time.Millisecond, "die", "slow", "exitCode", "137")
	b.ctr(100*time.Millisecond, "stop", "slow")
	expect(t, b, "slow stopped muted")
}

func TestDockerKillWithoutStop(t *testing.T) {
	b := newEvb()
	b.ctr(0, "kill", "x", "signal", "9")
	b.ctr(100*time.Millisecond, "die", "x", "exitCode", "137")
	expect(t, b, "x killed muted")
}

func TestExitsStandAlone(t *testing.T) {
	b := newEvb()
	b.ctr(0, "start", "backup-job")
	b.ctr(5*time.Minute, "die", "backup-job", "exitCode", "0")
	b.ctr(time.Minute, "start", "worker")
	b.ctr(time.Hour, "die", "worker", "exitCode", "2")
	expect(t, b, "worker exited 2 bad | worker started good | backup-job exited 0 muted | backup-job started good")
}

func TestCrashLoopCollapsesIntoRestartedTimesN(t *testing.T) {
	b := newEvb()
	b.ctr(0, "start", "worker")
	for i := 0; i < 4; i++ {
		b.ctr(3*time.Second, "die", "worker", "exitCode", "1")
		b.ctr(2*time.Second, "start", "worker")
	}
	expect(t, b, "worker restarted ×4 bad | worker started good")
	r := b.log.Recent(1)[0]
	if r.Count != 4 || r.First == 0 || r.First >= r.T {
		t.Fatalf("row %+v: want count 4 and first before latest", r)
	}
	if since := b.log.problemSince("id-worker", "crashloop"); since != r.First {
		t.Fatalf("crash loop since %d, want the first restart %d", since, r.First)
	}
}

func TestManualRestartIsNeutral(t *testing.T) {
	b := newEvb()
	b.ctr(0, "kill", "grafana", "signal", "15")
	b.ctr(200*time.Millisecond, "die", "grafana", "exitCode", "0")
	b.ctr(100*time.Millisecond, "stop", "grafana")
	b.ctr(400*time.Millisecond, "start", "grafana")
	b.ctr(0, "restart", "grafana")
	expect(t, b, "grafana restarted muted")
}

func TestStartLongAfterStopIsStarted(t *testing.T) {
	b := newEvb()
	b.ctr(0, "kill", "grafana")
	b.ctr(time.Millisecond, "die", "grafana", "exitCode", "0")
	b.ctr(time.Millisecond, "stop", "grafana")
	b.ctr(time.Minute, "start", "grafana")
	expect(t, b, "grafana started good | grafana stopped muted")
}

func TestOOMAbsorbsItsDie(t *testing.T) {
	b := newEvb()
	b.ctr(0, "oom", "imgproxy")
	b.ctr(10*time.Millisecond, "die", "imgproxy", "exitCode", "137")
	expect(t, b, "imgproxy OOM killed bad")
}

func TestHealthRepeatsAndExecsAreHidden(t *testing.T) {
	b := newEvb()
	b.ctr(0, "exec_create: curl -f http://localhost/", "nextcloud")
	b.ctr(0, "exec_start: curl -f http://localhost/", "nextcloud")
	b.ctr(0, "exec_die", "nextcloud", "exitCode", "1")
	b.ctr(0, "health_status: starting", "nextcloud")
	b.ctr(30*time.Second, "health_status: unhealthy", "nextcloud")
	b.ctr(30*time.Second, "health_status: unhealthy", "nextcloud")
	b.ctr(30*time.Second, "health_status: healthy", "nextcloud")
	b.ctr(30*time.Second, "health_status: healthy", "nextcloud")
	expect(t, b, "nextcloud healthy good | nextcloud unhealthy warn")
	if b.log.problemSince("id-nextcloud", "unhealthy") != 0 {
		t.Fatal("healthy again: no problem")
	}
	b.ctr(30*time.Second, "health_status: unhealthy", "nextcloud")
	if b.log.problemSince("id-nextcloud", "unhealthy") != b.t.UnixMilli() {
		t.Fatal("unhealthy since the latest switch")
	}
}

func TestImagesVolumesAndRemovals(t *testing.T) {
	b := newEvb()
	b.at(0, "image", "pull", "postgres:16", map[string]string{"name": "postgres"})
	b.at(0, "image", "tag", "postgres:16", nil)
	b.at(0, "volume", "create", "app_data", map[string]string{"driver": "local"})
	b.at(0, "volume", "mount", "app_data", nil)
	b.at(0, "network", "connect", "n1", nil)
	b.ctr(0, "create", "old-builder")
	b.ctr(0, "destroy", "old-builder")
	b.at(0, "volume", "destroy", "app_data", nil)
	expect(t, b, "app_data volume removed muted | old-builder removed muted | app_data volume created info | postgres:16 image pulled info")
}

func TestReplayedEventsAreSkipped(t *testing.T) {
	b := newEvb()
	b.ctr(0, "start", "a")
	b.ctr(time.Second, "die", "a", "exitCode", "3")
	// A reconnect replays from the last event's time.
	ev := docker.Event{Type: "container", Action: "die", TimeNano: b.t.UnixNano()}
	ev.Actor.ID = "id-a"
	ev.Actor.Attributes = map[string]string{"name": "a", "exitCode": "3"}
	b.log.Add(ev)
	expect(t, b, "a exited 3 bad | a started good")
}

func TestLogIsCapped(t *testing.T) {
	b := newEvb()
	for i := 0; i < eventLogKeep+20; i++ {
		b.at(time.Second, "image", "pull", "img", nil)
	}
	if n := len(b.log.Recent(10_000)); n != eventLogKeep {
		t.Fatalf("kept %d rows, want %d", n, eventLogKeep)
	}
}

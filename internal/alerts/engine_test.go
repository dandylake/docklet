package alerts

import (
	"context"
	"strings"
	"testing"
	"time"
)

type harness struct {
	e     *Engine
	s     *Store
	now   time.Time
	sent  []Message
	later []func()
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{s: s, now: time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)}
	h.e = NewEngine(s, nil)
	h.e.SetClock(func() time.Time { return h.now })
	h.e.Zone = func() *time.Location { return time.UTC }
	h.e.AfterFunc = func(d time.Duration, f func()) func() bool {
		i := len(h.later)
		h.later = append(h.later, f)
		return func() bool { h.later[i] = nil; return true }
	}
	h.e.Register("push", func(_ context.Context, m Message) error { h.sent = append(h.sent, m); return nil })
	return h
}

func (h *harness) wait(d time.Duration) {
	h.now = h.now.Add(d)
	h.e.Tick()
}

// runDelayed runs the delayed rules' timers, as if their time had come.
func (h *harness) runDelayed() {
	for i, f := range h.later {
		if f != nil {
			h.later[i] = nil
			f()
		}
	}
}

func crash(name string) Event {
	return Event{Rule: CrashLoop, Host: "local", HostName: "homelab-01", Key: "crashloop/local/" + name, Title: name + " is crash-looping", Body: "homelab-01 · 4 restarts in 10 min"}
}

func TestCriticalGoesOutOnceAndReminds(t *testing.T) {
	h := newHarness(t)
	h.e.Raise(crash("worker"))
	h.e.Raise(crash("worker")) // the same condition: no second alert
	if len(h.sent) != 1 || h.sent[0].Title != "worker is crash-looping" {
		t.Fatalf("sent %+v", h.sent)
	}
	if r := h.e.Recent(); len(r) != 1 || r[0].Sent[0] != "Push" || r[0].Tone != "red" {
		t.Fatalf("recent %+v", r)
	}
	h.wait(59 * time.Minute)
	if len(h.sent) != 1 {
		t.Fatal("no reminder before the hour")
	}
	h.wait(time.Minute)
	if len(h.sent) != 2 || !strings.HasPrefix(h.sent[1].Title, "Still: ") {
		t.Fatalf("reminder: %+v", h.sent)
	}
	h.e.Still = func(Event) bool { return false }
	h.wait(time.Hour)
	if len(h.sent) != 2 {
		t.Fatal("no reminder once it's over")
	}
}

func TestDelayedRulesWaitAndClear(t *testing.T) {
	h := newHarness(t)
	ev := Event{Rule: Unhealthy, Host: "local", Key: "unhealthy/local/nextcloud", Title: "nextcloud unhealthy for 2 min"}
	h.e.Raise(ev)
	h.e.Clear(ev.Key, nil) // healthy again within 2 min
	h.runDelayed()
	if len(h.sent) != 0 {
		t.Fatalf("cleared before its time: %+v", h.sent)
	}
	h.e.Raise(ev)
	h.runDelayed()
	if len(h.sent) != 1 {
		t.Fatalf("lasted 2 min: %+v", h.sent)
	}
}

func TestQuietHoursHoldNormalNotCritical(t *testing.T) {
	h := newHarness(t)
	cfg := h.s.Config()
	cfg.Quiet = Quiet{On: true, From: "23:00", To: "07:00"}
	cfg.Remind = false // the crash loop's hourly reminders aren't this test's
	_ = h.s.SetConfig(cfg)
	h.now = time.Date(2026, 12, 9, 23, 30, 0, 0, time.UTC)
	h.e.Raise(Event{Rule: JobFailed, Host: "local", Title: "Deploy failed"})
	h.e.Raise(Event{Rule: SignIn, Host: "local", Title: "New sign-in from Firefox on Linux"})
	h.e.Raise(crash("worker"))
	if len(h.sent) != 1 || h.sent[0].Priority != Critical {
		t.Fatalf("only the critical one: %+v", h.sent)
	}
	if r := h.e.Recent(); r[1].Held == "" {
		t.Fatalf("held: %+v", r)
	}
	h.wait(7 * time.Hour) // 06:30
	if len(h.sent) != 1 {
		t.Fatal("still quiet")
	}
	h.wait(time.Hour) // 07:30: the two go as one
	if len(h.sent) != 2 || h.sent[1].Title != "2 alerts" || !strings.Contains(h.sent[1].Body, "Deploy failed") {
		t.Fatalf("after quiet hours: %+v", h.sent)
	}
	if r := h.e.Recent(); r[1].Held != "" || len(r[1].Sent) == 0 {
		t.Fatalf("held ones marked sent: %+v", r)
	}
}

func TestBundleWithinFiveMinutes(t *testing.T) {
	h := newHarness(t)
	h.e.Raise(Event{Rule: JobFailed, Host: "local", Title: "Pull failed"})
	h.wait(time.Minute)
	h.e.Raise(Event{Rule: JobFailed, Host: "local", Title: "Deploy failed"})
	h.e.Raise(Event{Rule: SignIn, Host: "local", Title: "New sign-in"})
	if len(h.sent) != 1 {
		t.Fatalf("first goes, the rest wait: %+v", h.sent)
	}
	h.wait(4 * time.Minute)
	if len(h.sent) != 2 || h.sent[1].Title != "2 alerts" {
		t.Fatalf("bundle: %+v", h.sent)
	}
}

func TestDigestAtNine(t *testing.T) {
	h := newHarness(t)
	h.now = time.Date(2026, 12, 10, 4, 0, 0, 0, time.UTC)
	h.e.Raise(Event{Rule: Updates, Host: "local", Title: "7 image updates on homelab-01"})
	if r := h.e.Recent(); len(h.sent) != 0 || r[0].Held != "held for 09:00 digest" || r[0].Tone != "blue" {
		t.Fatalf("held: %+v %+v", h.sent, r)
	}
	h.wait(5 * time.Hour)
	if len(h.sent) != 1 || h.sent[0].Title != "7 image updates on homelab-01" {
		t.Fatalf("digest: %+v", h.sent)
	}
}

func TestRulesOffAndChannels(t *testing.T) {
	h := newHarness(t)
	h.e.Raise(Event{Rule: Stopped, Host: "local", Title: "backup-job stopped"})
	if len(h.sent) != 0 {
		t.Fatal("Stopped unexpectedly is off by default")
	}
	_ = h.s.SetChannel(Channel{Kind: "ntfy", Settings: map[string]string{"url": "https://ntfy.sh/x"}})
	cfg := h.s.Config()
	if got := cfg.Rules[CrashLoop].To; len(got) != 2 || got[1] != "ntfy" {
		t.Fatalf("a new channel joins the rules that send to channels: %v", got)
	}
	if got := cfg.Rules[JobFailed].To; len(got) != 1 {
		t.Fatalf("but not A job failed: %v", got)
	}
	cfg.Rules[SignIn] = RuleConfig{On: true, To: []string{"push", "discord"}}
	_ = h.s.SetConfig(cfg)
	if got := h.s.Config().Rules[SignIn].To; len(got) != 1 {
		t.Fatalf("a channel that isn't set up is dropped: %v", got)
	}
	_ = h.s.RemoveChannel("ntfy")
	if got := h.s.Config().Rules[CrashLoop].To; len(got) != 1 {
		t.Fatalf("removed: %v", got)
	}
}

func TestQuietAcrossMidnight(t *testing.T) {
	q := Quiet{On: true, From: "23:00", To: "07:00"}
	for h, want := range map[int]bool{22: false, 23: true, 0: true, 6: true, 7: false, 12: false} {
		if got := inQuiet(time.Date(2026, 1, 1, h, 30, 0, 0, time.UTC), q); got != want {
			t.Errorf("%02d:30: %v", h, got)
		}
	}
}

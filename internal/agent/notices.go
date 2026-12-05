package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"docklet/internal/docker"
)

// Notice is a problem the agent noticed on its own in Docker's events: a
// container that became unhealthy, ran out of memory, keeps crashing, or exited
// or was killed when nobody asked it to restart. Clean exits and recoveries are
// notices too, at level info: the activity log records them but no tab shows them.
type Notice struct {
	Seq  int64  `json:"seq"`
	Boot string `json:"boot"` // changes when the agent restarts, and Seq with it
	At   int64  `json:"at"`   // unix ms of the event
	// Kind is unhealthy, healthy, oom, crashloop, exited or killed.
	Kind  string `json:"kind"`
	Level string `json:"level"` // error, warn or info
	ID    string `json:"id"`    // the container
	Name  string `json:"name"`
	// Action is what the activity log calls it ("Became unhealthy").
	Action string `json:"action"`
	Title  string `json:"title"` // "nextcloud became unhealthy"
	Body   string `json:"body,omitempty"`

	code     int   // exited, killed and crashloop: the exit code
	restarts int   // crashloop: restarts so far
	since    int64 // crashloop: the first of them, unix ms
}

// Crash loops: this many restarts after failed exits within the window.
const (
	crashLoopRestarts = 3
	crashLoopWindow   = 10 * time.Minute
)

// Live starts raising notices for events from now on, through notify. notify is
// called with the log's lock held and mustn't block.
func (l *EventLog) Live(from time.Time, notify func(Notice)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.liveFrom, l.notify = from.UnixMilli(), notify
}

// crashLoop raises a crash loop notice once a run of restarts gets there.
func (l *EventLog) crashLoop(r *EventRow, code int, t int64, note func(Notice)) {
	if r.noticed || r.bad < crashLoopRestarts || t-r.First > crashLoopWindow.Milliseconds() {
		return
	}
	r.noticed = true
	l.loopAt[r.ID] = t
	note(Notice{Kind: "crashloop", code: code, restarts: r.Count, since: r.First})
}

// Tick raises the notices for exits that no restart followed. now is unix ms.
func (l *EventLog) Tick(now int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	keep := l.pending[:0]
	for _, r := range l.pending {
		if now < r.T+restartWindow.Milliseconds() {
			keep = append(keep, r)
			continue
		}
		// A restart removes the exit row; a stop turns a kill into "stopped".
		if !l.has(r) || (r.kind != "exited" && r.kind != "killed") || l.notify == nil {
			continue
		}
		// A crash loop that slowed down past the restart window has had its say.
		if at, ok := l.loopAt[r.ID]; ok && r.T-at < crashLoopWindow.Milliseconds() {
			continue
		}
		l.notify(Notice{Kind: r.kind, ID: r.ID, Name: r.Object, At: r.T, code: r.code})
	}
	clear(l.pending[len(keep):])
	l.pending = keep
}

func (l *EventLog) has(r *EventRow) bool {
	for _, x := range l.rows {
		if x == r {
			return true
		}
	}
	return false
}

// describe words a notice, with what Docker says about the container now (nil
// when it's gone).
func describe(n Notice, ins *docker.ContainerJSON) Notice {
	name := n.Name
	switch n.Kind {
	case "unhealthy":
		n.Level, n.Action, n.Title = "warn", "Became unhealthy", name+" became unhealthy"
		n.Body = "Its health check is failing."
		if ins != nil && ins.State.Health != nil {
			switch k := ins.State.Health.FailingStreak; {
			case k == 1:
				n.Body = "Health check failed once."
			case k > 1:
				n.Body = fmt.Sprintf("Health check failed %d times in a row.", k)
			}
		}
	case "healthy":
		n.Level, n.Action, n.Title = "info", "Healthy again", name+" is healthy again"
	case "oom":
		n.Level, n.Action, n.Title = "error", "Out of memory", name+" ran out of memory"
		n.Body = "The machine ran out of memory and killed it."
		if ins != nil && ins.HostConfig.Memory > 0 {
			n.Body = "Killed at its " + mb(ins.HostConfig.Memory) + " limit."
		}
	case "crashloop":
		n.Level, n.Action, n.Title = "error", "Crash loop", name+" keeps crashing"
		n.Body = fmt.Sprintf("Restarted %d times in %s, exiting with code %d.", n.restarts, human(time.Duration(n.At-n.since)*time.Millisecond), n.code)
	case "exited":
		n.Action = "Container exited"
		if n.code != 0 {
			n.Level, n.Title = "warn", fmt.Sprintf("%s exited with code %d", name, n.code)
		} else {
			n.Level, n.Title = "info", name+" exited"
			n.Body = "Exit code 0."
		}
		if ran := ranFor(ins); ran > 0 {
			if n.Body == "" {
				n.Body = "After running " + human(ran) + "."
			} else {
				n.Body = "Exit code 0 after running " + human(ran) + "."
			}
		}
	case "killed":
		n.Level, n.Action, n.Title = "warn", "Container killed", name+" was killed"
		n.Body = "Exit code " + strconv.Itoa(n.code) + "."
		if ran := ranFor(ins); ran > 0 {
			n.Body = "Exit code " + strconv.Itoa(n.code) + " after running " + human(ran) + "."
		}
		if n.code == 0 {
			n.Level = "info"
		}
	}
	return n
}

// ranFor is how long a stopped container ran before it stopped.
func ranFor(ins *docker.ContainerJSON) time.Duration {
	if ins == nil {
		return 0
	}
	started, finished := parseTime(ins.State.StartedAt), parseTime(ins.State.FinishedAt)
	if started.IsZero() || !finished.After(started) {
		return 0
	}
	return finished.Sub(started)
}

// noticeKeep is how many notices the agent keeps for a panel that reconnects.
const noticeKeep = 100

// notices keeps the agent's recent notices and the panels following them.
type notices struct {
	mu   sync.Mutex
	boot string
	seq  int64
	kept []Notice
	subs map[chan Notice]struct{}
	in   chan Notice // raw, from the event log, to be worded
}

func newNotices() *notices {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return &notices{boot: hex.EncodeToString(b), subs: map[chan Notice]struct{}{}, in: make(chan Notice, 256)}
}

// raise takes a raw notice from the event log; it never blocks.
func (s *notices) raise(n Notice) {
	select {
	case s.in <- n:
	default: // a flood of events; the dashboard still has them
	}
}

func (s *notices) publish(n Notice) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.seq++
	n.Seq, n.Boot = s.seq, s.boot
	s.kept = append(s.kept, n)
	if len(s.kept) > noticeKeep {
		s.kept = append([]Notice(nil), s.kept[len(s.kept)-noticeKeep:]...)
	}
	for ch := range s.subs {
		select {
		case ch <- n:
		default: // a follower that stopped reading; it'll reconnect from its last seq
		}
	}
}

// follow returns the kept notices after seq (all of them if boot isn't this
// agent's; with after < 0, those from since on, unix ms) and a channel of the
// ones to come.
func (s *notices) follow(boot string, after, since int64) ([]Notice, chan Notice, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if boot != s.boot && after > 0 {
		after = 0 // the agent restarted: everything it has is new
	}
	var back []Notice
	for _, n := range s.kept {
		if after >= 0 && n.Seq > after || after < 0 && n.At >= since {
			back = append(back, n)
		}
	}
	ch := make(chan Notice, 64)
	s.subs[ch] = struct{}{}
	return back, ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

// runNotices words the event log's notices and publishes them, and checks for
// exits no restart followed, until ctx ends.
func (a *Agent) runNotices(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			a.events.Tick(now.UnixMilli())
		case n := <-a.notices.in:
			ictx, cancel := context.WithTimeout(ctx, 5*time.Second)
			var ins *docker.ContainerJSON
			if v, err := a.dc.Inspect(ictx, n.ID); err == nil {
				ins = &v
			}
			cancel()
			a.notices.publish(describe(n, ins))
		}
	}
}

// handleNotices streams notices as NDJSON: those kept after ?after= (for the
// same ?boot=), then each new one. A follower without a place yet (after=-1)
// gets the kept ones from ?since= (unix ms) on.
func (a *Agent) handleNotices(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	after, err := strconv.ParseInt(q.Get("after"), 10, 64)
	if err != nil {
		after = -1
	}
	since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
	if since <= 0 {
		since = math.MaxInt64
	}
	back, ch, stop := a.notices.follow(q.Get("boot"), after, since)
	defer stop()
	lines := make(chan any, len(back)+64)
	for _, n := range back {
		lines <- n
	}
	ctx := r.Context()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case n := <-ch:
				select {
				case lines <- n:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	ndjson(w, r, lines, nil)
}

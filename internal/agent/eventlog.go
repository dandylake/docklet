package agent

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"docklet/internal/docker"
	"docklet/internal/httpx"
)

// EventRow is one line of the dashboard's Events panel.
type EventRow struct {
	Seq    int64  `json:"seq"`
	T      int64  `json:"t"`               // unix ms of the latest event in the row
	First  int64  `json:"first,omitempty"` // for "restarted ×N": the first restart
	Type   string `json:"type"`            // container, image, volume
	ID     string `json:"id"`              // container ID, image reference or volume name
	Object string `json:"object"`          // what the row names
	What   string `json:"what"`            // "started", "exited 1", "restarted ×4", ...
	Tone   string `json:"tone"`            // good, warn, bad, info, muted
	Count  int    `json:"count,omitempty"` // restarts collapsed into the row

	kind    string // started, exited, killed, stopped, oom, restarted, removed, health, ...
	code    int    // exit code of an exited row
	bad     int    // restarts after a failed exit, for crash loops
	noticed bool   // a crash loop row that has raised its notice
}

// Collapse windows.
const (
	// kill, die and stop of one `docker stop`, whose SIGKILL comes after a 10 s grace period.
	stopWindow    = 15 * time.Second
	restartWindow = 10 * time.Second // a die followed by a start is a restart
	restartMerge  = 10 * time.Minute // consecutive restarts become "restarted ×N"
)

// EventLogKeep is how many event rows the dashboard's log keeps in memory.
const EventLogKeep = 1000

// EventLog keeps the filtered, collapsed events the dashboard shows. It's in memory;
// on start it replays what Docker still remembers from the last day.
type EventLog struct {
	mu     sync.Mutex
	rows   []*EventRow // oldest first
	health map[string]string
	seq    int64
	last   int64           // newest event seen, unix ns (to skip replays after a reconnect)
	atLast map[string]bool // the events seen at exactly that time

	// Notices (notices.go): problems seen in events from liveFrom (unix ms) on.
	// Earlier ones are the start-up replay and raise nothing.
	liveFrom int64
	notify   func(Notice) // called with the lock held; mustn't block
	pending  []*EventRow  // exits waiting to see whether a restart follows
	loopAt   map[string]int64
}

// NewEventLog returns an empty log.
func NewEventLog() *EventLog {
	return &EventLog{health: map[string]string{}, atLast: map[string]bool{}, loopAt: map[string]int64{}}
}

// latestFor returns the newest row about a container.
func (l *EventLog) latestFor(id string) *EventRow {
	for i := len(l.rows) - 1; i >= 0; i-- {
		if l.rows[i].ID == id && l.rows[i].Type == "container" {
			return l.rows[i]
		}
	}
	return nil
}

func (l *EventLog) remove(r *EventRow) {
	for i, x := range l.rows {
		if x == r {
			l.rows = append(l.rows[:i], l.rows[i+1:]...)
			return
		}
	}
}

func (l *EventLog) add(r *EventRow) {
	l.seq++
	r.Seq = l.seq
	l.rows = append(l.rows, r)
	if len(l.rows) > EventLogKeep {
		l.rows = l.rows[len(l.rows)-EventLogKeep:]
	}
}

// touch moves a changed row to the top.
func (l *EventLog) touch(r *EventRow) {
	l.remove(r)
	l.add(r)
}

func within(r *EventRow, t int64, d time.Duration) bool {
	return r != nil && t-r.T <= d.Milliseconds()
}

// Add records one Docker event.
func (l *EventLog) Add(ev docker.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ns := ev.TimeNano
	if ns == 0 {
		ns = ev.Time * int64(time.Second)
	}
	key := ev.Type + "\x00" + ev.Action + "\x00" + ev.Actor.ID
	switch {
	case ns < l.last || ns == l.last && l.atLast[key]:
		return // already seen (a replay after reconnecting)
	case ns > l.last:
		l.last, l.atLast = ns, map[string]bool{}
	}
	l.atLast[key] = true
	t := ns / int64(time.Millisecond)
	attrs := ev.Actor.Attributes
	switch ev.Type {
	case "container":
		l.container(ev.Action, ev.Actor.ID, attrs["name"], attrs, t)
	case "image":
		if ev.Action == "pull" {
			l.add(&EventRow{T: t, Type: "image", ID: ev.Actor.ID, Object: ev.Actor.ID, What: "image pulled", Tone: "info", kind: "pulled"})
		}
	case "volume":
		switch ev.Action {
		case "create":
			l.add(&EventRow{T: t, Type: "volume", ID: ev.Actor.ID, Object: ev.Actor.ID, What: "volume created", Tone: "info", kind: "created"})
		case "destroy":
			l.add(&EventRow{T: t, Type: "volume", ID: ev.Actor.ID, Object: ev.Actor.ID, What: "volume removed", Tone: "muted", kind: "removed"})
		}
	}
}

func (l *EventLog) container(action, id, name string, attrs map[string]string, t int64) {
	row := func(kind, what, tone string) *EventRow {
		return &EventRow{T: t, Type: "container", ID: id, Object: name, What: what, Tone: tone, kind: kind}
	}
	live := l.notify != nil && l.liveFrom > 0 && t >= l.liveFrom
	note := func(n Notice) {
		if live {
			n.ID, n.Name, n.At = id, name, t
			l.notify(n)
		}
	}
	last := l.latestFor(id)
	switch {
	case action == "start":
		if within(last, t, restartWindow) && (last.kind == "exited" || last.kind == "stopped" || last.kind == "killed") {
			bad := last.kind == "exited" && last.code != 0
			l.remove(last)
			prev := l.latestFor(id)
			if prev != nil && prev.kind == "restarted" && within(prev, t, restartMerge) {
				prev.Count++
				prev.T = t
				prev.What = "restarted ×" + strconv.Itoa(prev.Count)
				if bad {
					prev.Tone = "bad"
					prev.bad++
				}
				l.touch(prev)
				l.crashLoop(prev, last.code, t, note)
				return
			}
			r := row("restarted", "restarted", "muted")
			r.Count, r.First = 1, t
			if bad {
				r.Tone = "bad"
				r.bad = 1
			}
			l.add(r)
			return
		}
		l.add(row("started", "started", "good"))
	case action == "die":
		code, _ := strconv.Atoi(attrs["exitCode"])
		if within(last, t, stopWindow) && last.kind == "killed" {
			last.code, last.T = code, t
			if live {
				l.pending = append(l.pending, last)
			}
			return
		}
		if within(last, t, stopWindow) && last.kind == "oom" {
			last.code = code
			return
		}
		// Docker 29 sends a stop's die after its stop event.
		if within(last, t, stopWindow) && last.kind == "stopped" {
			last.code = code
			return
		}
		tone := "muted"
		if code != 0 {
			tone = "bad"
		}
		r := row("exited", "exited "+strconv.Itoa(code), tone)
		r.code = code
		l.add(r)
		if live {
			l.pending = append(l.pending, r)
		}
	case action == "kill":
		if within(last, t, stopWindow) && (last.kind == "killed" || last.kind == "stopped") {
			last.T = t // docker stop escalating to SIGKILL
			return
		}
		l.add(row("killed", "killed", "muted"))
	case action == "stop":
		if within(last, t, stopWindow) && (last.kind == "killed" || last.kind == "exited") {
			last.kind, last.What, last.Tone, last.T = "stopped", "stopped", "muted", t
			return
		}
		l.add(row("stopped", "stopped", "muted"))
	case action == "oom":
		l.add(row("oom", "OOM killed", "bad"))
		note(Notice{Kind: "oom"})
	case action == "destroy":
		delete(l.health, id)
		l.add(row("removed", "removed", "muted"))
	case strings.HasPrefix(action, "health_status"):
		st := strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(action, "health_status"), ":"))
		prev := l.health[id]
		if st == "" || st == "starting" || prev == st {
			return
		}
		l.health[id] = st
		switch st {
		case "healthy":
			l.add(row("health", "healthy", "good"))
			if prev == "unhealthy" {
				note(Notice{Kind: "healthy"})
			}
		case "unhealthy":
			l.add(row("health", "unhealthy", "warn"))
			note(Notice{Kind: "unhealthy"})
		}
	}
}

// Recent returns up to n rows, newest first.
func (l *EventLog) Recent(n int) []EventRow {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]EventRow, 0, min(n, len(l.rows)))
	for i := len(l.rows) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, *l.rows[i])
	}
	return out
}

// problemSince is when a container's current trouble started, as far as the log
// knows: the first restart of a run of restarts, or turning unhealthy.
func (l *EventLog) problemSince(id, kind string) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := len(l.rows) - 1; i >= 0; i-- {
		r := l.rows[i]
		if r.ID != id || r.Type != "container" {
			continue
		}
		switch {
		case kind == "crashloop" && r.kind == "restarted":
			return r.First
		case kind == "crashloop" && r.kind == "exited" && r.code != 0:
			continue
		case kind == "unhealthy" && r.kind == "health":
			if r.What == "unhealthy" {
				return r.T
			}
			return 0
		case kind == "unhealthy":
			continue
		}
		return 0
	}
	return 0
}

// RunEvents records Docker events until ctx ends, replaying the last day first and
// reconnecting after errors.
func (a *Agent) runEvents(ctx context.Context) {
	since := time.Now().Add(-24 * time.Hour)
	for ctx.Err() == nil {
		err := a.dc.EventsSince(ctx, since, a.events.Add)
		if ctx.Err() != nil {
			return
		}
		a.events.mu.Lock()
		if a.events.last > 0 {
			since = time.Unix(0, a.events.last)
		}
		a.events.mu.Unlock()
		if err != nil {
			a.log.Debug("event log: docker events ended", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
}

func (a *Agent) handleRecentEvents(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.URL.Query().Get("n"))
	if err != nil || n <= 0 || n > EventLogKeep {
		n = 50
	}
	httpx.JSON(w, http.StatusOK, a.events.Recent(n))
}

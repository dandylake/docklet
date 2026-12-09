package alerts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
)

// Timing of delivery.
const (
	BundleWindow = 5 * time.Minute
	RemindEvery  = time.Hour
	keepRecent   = 100
)

// Event is something that may alert.
type Event struct {
	Rule     string
	Host     string // id
	HostName string
	// Key names the condition, so a later Clear can cancel it and reminders follow
	// it: crashloop/local/worker.
	Key   string
	Title string // worker is crash-looping
	Body  string // homelab-01 · 4 restarts in 10 min. Last error: …
	URL   string // where tapping it goes: /containers/worker/logs?host=local
}

// Message is what a destination is sent.
type Message struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	URL      string `json:"url"`
	Priority string `json:"priority"`
	Tag      string `json:"tag,omitempty"`
}

// Alert is one entry of Recent alerts.
type Alert struct {
	ID       string `json:"id"`
	At       int64  `json:"at"`
	Rule     string `json:"rule"`
	Priority string `json:"priority"`
	// Tone colours its dot: red, amber, blue or green (something recovered).
	Tone     string   `json:"tone"`
	Title    string   `json:"title"`
	Body     string   `json:"body,omitempty"`
	URL      string   `json:"url,omitempty"`
	Host     string   `json:"host,omitempty"`
	HostName string   `json:"hostName,omitempty"`
	Sent     []string `json:"sent"`           // Push, ntfy
	Held     string   `json:"held,omitempty"` // held for 09:00 digest
	Failed   []string `json:"failed,omitempty"`
}

// Sender delivers a message to one destination; push sends to every device.
type Sender func(ctx context.Context, m Message) error

// ErrNowhere is what a sender answers when it has nowhere to send (push with no
// devices): not a failure, and not "sent" either.
var ErrNowhere = errors.New("nowhere to send")

// DestNames are how Recent alerts names destinations.
var DestNames = map[string]string{"push": "Push", "ntfy": "ntfy", "discord": "Discord", "email": "Email", "webhook": "Webhook"}

type pending struct {
	ev   Event
	stop func() bool
}

type active struct {
	ev       Event
	lastSent time.Time
	sentTo   []string
}

type queued struct {
	msg  Message
	to   []string
	ids  []string // the Recent alerts it stands for
	hold string
}

// Engine decides what alerts and when, and sends it.
type Engine struct {
	store *Store
	log   *slog.Logger
	now   func() time.Time
	// Zone is the panel's time zone, for quiet hours and the digest.
	Zone func() *time.Location
	// Still reports whether a critical condition still holds, before a reminder.
	Still func(Event) bool
	// OnAlert hears every alert as it's added or changed (the live stream, the
	// activity log).
	OnAlert func(Alert)
	// AfterFunc runs f after d and returns a stop; tests replace it.
	AfterFunc func(d time.Duration, f func()) (stop func() bool)

	mu        sync.Mutex
	senders   map[string]Sender
	recent    []Alert
	pending   map[string]*pending
	active    map[string]*active
	lastSent  time.Time
	bundle    []queued // normal alerts waiting for the bundle window
	held      []queued // normal alerts waiting for quiet hours to end
	digest    map[string]queued
	digestDay string
}

// NewEngine returns an engine over a store.
func NewEngine(store *Store, log *slog.Logger) *Engine {
	return &Engine{store: store, log: log, now: time.Now, Zone: func() *time.Location { return time.Local },
		AfterFunc: func(d time.Duration, f func()) func() bool { return time.AfterFunc(d, f).Stop },
		senders:   map[string]Sender{}, pending: map[string]*pending{}, active: map[string]*active{}, digest: map[string]queued{}}
}

// SetClock replaces the clock, for tests.
func (e *Engine) SetClock(now func() time.Time) { e.now = now }

// Register sets the sender for a destination.
func (e *Engine) Register(dest string, s Sender) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.senders[dest] = s
}

// Recent returns the recent alerts, newest first.
func (e *Engine) Recent() []Alert {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := slices.Clone(e.recent)
	slices.Reverse(out)
	return out
}

func newAlertID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Raise reports a condition. A rule that's off ignores it; one with a delay waits
// for it to last; a condition already alerted on isn't alerted again until it
// clears.
func (e *Engine) Raise(ev Event) {
	info, ok := Info(ev.Rule)
	if !ok {
		return
	}
	rc := e.store.Config().Rules[ev.Rule]
	if !rc.On {
		return
	}
	if ev.Key == "" {
		ev.Key = ev.Rule + "/" + ev.Host + "/" + ev.Title
	}
	e.mu.Lock()
	if _, on := e.active[ev.Key]; on {
		e.mu.Unlock()
		return
	}
	if p := e.pending[ev.Key]; p != nil {
		e.mu.Unlock()
		return
	}
	if info.After > 0 {
		p := &pending{ev: ev}
		p.stop = e.AfterFunc(info.After, func() {
			e.mu.Lock()
			if e.pending[ev.Key] != p {
				e.mu.Unlock()
				return
			}
			delete(e.pending, ev.Key)
			e.mu.Unlock()
			e.fire(ev, info)
		})
		e.pending[ev.Key] = p
		e.mu.Unlock()
		return
	}
	e.mu.Unlock()
	e.fire(ev, info)
}

// Clear says a condition ended. A pending alert is dropped; one that was sent
// stops its reminders, and recovery, when given, is sent to the same places.
func (e *Engine) Clear(key string, recovery *Event) {
	e.mu.Lock()
	if p := e.pending[key]; p != nil {
		p.stop()
		delete(e.pending, key)
		e.mu.Unlock()
		return
	}
	a := e.active[key]
	delete(e.active, key)
	e.mu.Unlock()
	if a == nil || recovery == nil {
		return
	}
	al := Alert{ID: newAlertID(), At: e.now().UnixMilli(), Rule: a.ev.Rule, Priority: Normal, Tone: "green", Title: recovery.Title,
		Body: recovery.Body, URL: recovery.URL, Host: a.ev.Host, HostName: a.ev.HostName}
	e.deliver(al, Message{Title: recovery.Title, Body: recovery.Body, URL: recovery.URL, Priority: Normal, Tag: key}, a.sentTo, false)
}

// fire turns an event into an alert and delivers it by its priority.
func (e *Engine) fire(ev Event, info RuleInfo) {
	cfg := e.store.Config()
	rc := cfg.Rules[ev.Rule]
	if !rc.On {
		return
	}
	tone := map[string]string{Critical: "red", Normal: "amber", Digest: "blue"}[info.Priority]
	al := Alert{ID: newAlertID(), At: e.now().UnixMilli(), Rule: ev.Rule, Priority: info.Priority, Tone: tone, Title: ev.Title, Body: ev.Body,
		URL: ev.URL, Host: ev.Host, HostName: ev.HostName}
	msg := Message{Title: ev.Title, Body: ev.Body, URL: ev.URL, Priority: info.Priority, Tag: ev.Key}
	to := slices.Clone(rc.To)

	switch info.Priority {
	case Critical:
		e.mu.Lock()
		e.active[ev.Key] = &active{ev: ev, lastSent: e.now(), sentTo: to}
		e.mu.Unlock()
		e.deliver(al, msg, to, false)
	case Digest:
		al.Held = fmt.Sprintf("held for %02d:00 digest", DigestHour)
		e.add(al)
		e.mu.Lock()
		e.digest[ev.Host] = queued{msg: msg, to: to, ids: []string{al.ID}}
		e.mu.Unlock()
	default:
		e.deliver(al, msg, to, true)
	}
}

// deliver sends now, or holds a normal alert for quiet hours or the bundle window.
func (e *Engine) deliver(al Alert, msg Message, to []string, canWait bool) {
	cfg := e.store.Config()
	now := e.now()
	if canWait {
		if cfg.Quiet.On && inQuiet(now.In(e.Zone()), cfg.Quiet) {
			al.Held = "held for quiet hours until " + cfg.Quiet.To
			e.add(al)
			e.mu.Lock()
			e.held = append(e.held, queued{msg: msg, to: to, ids: []string{al.ID}})
			e.mu.Unlock()
			return
		}
		e.mu.Lock()
		wait := cfg.Bundle && !e.lastSent.IsZero() && now.Sub(e.lastSent) < BundleWindow
		if wait {
			e.bundle = append(e.bundle, queued{msg: msg, to: to, ids: []string{al.ID}})
		} else {
			e.lastSent = now
		}
		e.mu.Unlock()
		if wait {
			al.Held = "bundled"
			e.add(al)
			return
		}
	} else {
		e.mu.Lock()
		e.lastSent = now
		e.mu.Unlock()
	}
	al.Sent, al.Failed = e.send(msg, to)
	e.add(al)
}

// send sends a message to each destination and reports which worked.
func (e *Engine) send(msg Message, to []string) (sent, failed []string) {
	sent, failed = []string{}, nil
	for _, d := range to {
		e.mu.Lock()
		s := e.senders[d]
		e.mu.Unlock()
		if s == nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err := s(ctx, msg)
		cancel()
		if errors.Is(err, ErrNowhere) {
			continue
		}
		if err != nil {
			if e.log != nil {
				e.log.Warn("alert not sent", "to", d, "err", err)
			}
			failed = append(failed, DestNames[d])
			continue
		}
		sent = append(sent, DestNames[d])
	}
	return sent, failed
}

// add keeps an alert in Recent and tells OnAlert.
func (e *Engine) add(al Alert) {
	e.mu.Lock()
	replaced := false
	for i := range e.recent {
		if e.recent[i].ID == al.ID {
			e.recent[i], replaced = al, true
		}
	}
	if !replaced {
		e.recent = append(e.recent, al)
		if len(e.recent) > keepRecent {
			e.recent = e.recent[len(e.recent)-keepRecent:]
		}
	}
	e.mu.Unlock()
	if e.OnAlert != nil {
		e.OnAlert(al)
	}
}

// markSent updates held alerts once they've gone out.
func (e *Engine) markSent(ids []string, sent, failed []string) {
	for _, id := range ids {
		e.mu.Lock()
		var al *Alert
		for i := range e.recent {
			if e.recent[i].ID == id {
				al = &e.recent[i]
			}
		}
		var cp Alert
		if al != nil {
			al.Sent, al.Failed, al.Held = sent, failed, ""
			cp = *al
		}
		e.mu.Unlock()
		if al != nil && e.OnAlert != nil {
			e.OnAlert(cp)
		}
	}
}

// inQuiet tells whether a local time is within quiet hours, which may span midnight.
func inQuiet(t time.Time, q Quiet) bool {
	from, to := minutes(q.From), minutes(q.To)
	if from < 0 || to < 0 || from == to {
		return false
	}
	m := t.Hour()*60 + t.Minute()
	if from < to {
		return m >= from && m < to
	}
	return m >= from || m < to
}

func minutes(hhmm string) int {
	var h, m int
	if _, err := fmt.Sscanf(hhmm, "%d:%d", &h, &m); err != nil {
		return -1
	}
	return h*60 + m
}

// Run does the timed work until ctx ends: bundles and held alerts going out,
// reminders, and the daily digest.
func (e *Engine) Run(ctx context.Context) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			e.Tick()
		}
	}
}

// Tick is one round of Run.
func (e *Engine) Tick() {
	cfg := e.store.Config()
	now := e.now()
	local := now.In(e.Zone())
	quiet := cfg.Quiet.On && inQuiet(local, cfg.Quiet)

	e.mu.Lock()
	var out []queued
	if !quiet && len(e.held) > 0 {
		out = append(out, e.held...)
		e.held = nil
	}
	if len(e.bundle) > 0 && now.Sub(e.lastSent) >= BundleWindow {
		if quiet {
			e.held = append(e.held, e.bundle...)
		} else {
			out = append(out, e.bundle...)
		}
		e.bundle = nil
	}
	day := local.Format("2006-01-02")
	var digest []queued
	if local.Hour() >= DigestHour && e.digestDay != day {
		e.digestDay = day
		for _, q := range e.digest {
			digest = append(digest, q)
		}
		e.digest = map[string]queued{}
	}
	var remind []*active
	if cfg.Remind {
		for _, a := range e.active {
			if now.Sub(a.lastSent) >= RemindEvery {
				remind = append(remind, a)
			}
		}
	}
	if len(out) > 0 {
		e.lastSent = now
	}
	e.mu.Unlock()

	if len(out) > 0 {
		q := merge(out)
		sent, failed := e.send(q.msg, q.to)
		e.markSent(q.ids, sent, failed)
	}
	for _, q := range digest {
		sent, failed := e.send(q.msg, q.to)
		e.markSent(q.ids, sent, failed)
	}
	for _, a := range remind {
		if e.Still != nil && !e.Still(a.ev) {
			e.mu.Lock()
			delete(e.active, a.ev.Key)
			e.mu.Unlock()
			continue
		}
		e.mu.Lock()
		a.lastSent = now
		e.mu.Unlock()
		msg := Message{Title: "Still: " + a.ev.Title, Body: a.ev.Body, URL: a.ev.URL, Priority: Critical, Tag: a.ev.Key}
		al := Alert{ID: newAlertID(), At: now.UnixMilli(), Rule: a.ev.Rule, Priority: Critical, Tone: "red", Title: msg.Title, Body: a.ev.Body, URL: a.ev.URL, Host: a.ev.Host, HostName: a.ev.HostName}
		al.Sent, al.Failed = e.send(msg, a.sentTo)
		e.add(al)
	}
}

// merge makes one message of several: "3 alerts" with each title on a line.
func merge(list []queued) queued {
	if len(list) == 1 {
		return list[0]
	}
	var lines, ids, to []string
	for _, q := range list {
		lines = append(lines, q.msg.Title)
		ids = append(ids, q.ids...)
		for _, d := range q.to {
			if !slices.Contains(to, d) {
				to = append(to, d)
			}
		}
	}
	return queued{msg: Message{Title: fmt.Sprintf("%d alerts", len(list)), Body: strings.Join(lines, "\n"), URL: "/settings/notifications", Priority: Normal}, to: to, ids: ids}
}

// Test sends a test message to one destination.
func (e *Engine) Test(ctx context.Context, dest string, msg Message) error {
	e.mu.Lock()
	s := e.senders[dest]
	e.mu.Unlock()
	if s == nil {
		return fmt.Errorf("%s isn't set up", DestNames[dest])
	}
	return s(ctx, msg)
}

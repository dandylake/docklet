// Package stream is the browser's live channel: one Server-Sent Events stream per tab
// at /api/stream, carrying every topic the page subscribes to.
//
// Each event id is "<stream id>.<seq>". When the connection drops, the browser's
// EventSource reconnects with Last-Event-ID; if the stream is still held (Retention),
// the hub replays what was missed and keeps the subscriptions. Otherwise the client
// gets a "hello" with reset=true and must subscribe again and refetch.
package stream

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"docklet/internal/httpx"
	"docklet/internal/secretbox"
)

// Defaults.
const (
	DefaultKeepAlive = 20 * time.Second
	DefaultRetention = 2 * time.Minute
	DefaultBuffer    = 1000    // events kept per stream for replay
	DefaultBufBytes  = 8 << 20 // and at most this many bytes
	MaxTopics        = 64      // per stream
)

// Emit sends one event on a topic. typ is a short event kind such as "stats" or "line".
type Emit func(typ string, data any)

// RunFunc produces events for one topic until ctx is cancelled.
type RunFunc func(ctx context.Context, emit Emit)

// Router maps a topic to its producer. It returns an error for unknown or invalid topics.
type Router func(topic string) (RunFunc, error)

// Options configures a Hub.
type Options struct {
	Router    Router
	Log       *slog.Logger
	KeepAlive time.Duration
	Retention time.Duration
	Buffer    int
	BufBytes  int
}

// Hub holds every stream and topic.
type Hub struct {
	opt    Options
	mu     sync.Mutex
	stream map[string]*Stream
	topics map[string]*topic
	done   chan struct{}
	once   sync.Once
}

type topic struct {
	subs   map[*Stream]bool
	cancel context.CancelFunc
}

type frame struct {
	seq  uint64
	data []byte // complete SSE event, ready to write
}

// Stream is one browser tab's channel.
type Stream struct {
	id      string
	session string

	mu        sync.Mutex
	seq       uint64
	buf       []frame
	bufBytes  int
	subs      map[string]bool
	gen       int // bumped when a new connection takes over
	connected bool
	lastSeen  time.Time
	wake      chan struct{}
}

// New returns a Hub. Call Close when done.
func New(o Options) *Hub {
	if o.KeepAlive == 0 {
		o.KeepAlive = DefaultKeepAlive
	}
	if o.Retention == 0 {
		o.Retention = DefaultRetention
	}
	if o.Buffer == 0 {
		o.Buffer = DefaultBuffer
	}
	if o.BufBytes == 0 {
		o.BufBytes = DefaultBufBytes
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	h := &Hub{opt: o, stream: map[string]*Stream{}, topics: map[string]*topic{}, done: make(chan struct{})}
	go h.janitor()
	return h
}

// Close stops all producers.
func (h *Hub) Close() {
	h.once.Do(func() {
		close(h.done)
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, t := range h.topics {
			if t.cancel != nil {
				t.cancel()
			}
		}
	})
}

func (h *Hub) janitor() {
	tick := time.NewTicker(h.opt.Retention / 4)
	defer tick.Stop()
	for {
		select {
		case <-h.done:
			return
		case <-tick.C:
			h.expire()
		}
	}
}

// expire drops streams that have been disconnected longer than Retention.
func (h *Hub) expire() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, s := range h.stream {
		s.mu.Lock()
		stale := !s.connected && time.Since(s.lastSeen) > h.opt.Retention
		topics := make([]string, 0, len(s.subs))
		for t := range s.subs {
			topics = append(topics, t)
		}
		s.mu.Unlock()
		if stale {
			delete(h.stream, id)
			for _, t := range topics {
				h.unsubLocked(s, t)
			}
		}
	}
}

// CloseSession drops every stream belonging to a session (on sign-out).
func (h *Hub) CloseSession(session string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, s := range h.stream {
		if s.session != session {
			continue
		}
		delete(h.stream, id)
		s.mu.Lock()
		s.gen++ // ends the writer loop
		topics := make([]string, 0, len(s.subs))
		for t := range s.subs {
			topics = append(topics, t)
		}
		s.mu.Unlock()
		s.signal()
		for _, t := range topics {
			h.unsubLocked(s, t)
		}
	}
}

func (s *Stream) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// encode builds an SSE event.
func encode(id, event string, data []byte) []byte {
	var b strings.Builder
	if id != "" {
		b.WriteString("id: " + id + "\n")
	}
	if event != "" {
		b.WriteString("event: " + event + "\n")
	}
	b.WriteString("data: ")
	b.Write(data)
	b.WriteString("\n\n")
	return []byte(b.String())
}

// push appends an event to the stream's replay buffer.
func (s *Stream) push(event string, payload []byte, max, maxBytes int) {
	s.mu.Lock()
	s.seq++
	f := frame{seq: s.seq, data: encode(s.id+"."+strconv.FormatUint(s.seq, 10), event, payload)}
	s.buf = append(s.buf, f)
	s.bufBytes += len(f.data)
	for len(s.buf) > max || (s.bufBytes > maxBytes && len(s.buf) > 1) {
		s.bufBytes -= len(s.buf[0].data)
		s.buf = s.buf[1:]
	}
	s.mu.Unlock()
	s.signal()
}

// Message is the payload of a topic event.
type Message struct {
	Topic string `json:"topic"`
	Type  string `json:"type"`
	Data  any    `json:"data,omitempty"`
}

// Publish sends an event to every stream subscribed to topic.
func (h *Hub) Publish(topic, typ string, data any) {
	payload, err := json.Marshal(Message{Topic: topic, Type: typ, Data: data})
	if err != nil {
		h.opt.Log.Warn("stream: can't encode event", "topic", topic, "err", err)
		return
	}
	h.mu.Lock()
	t := h.topics[topic]
	var subs []*Stream
	if t != nil {
		for s := range t.subs {
			subs = append(subs, s)
		}
	}
	h.mu.Unlock()
	for _, s := range subs {
		s.push("", payload, h.opt.Buffer, h.opt.BufBytes)
	}
}

// Subscription is the body of POST /api/stream/subscriptions.
type Subscription struct {
	Stream string   `json:"stream"`
	Add    []string `json:"add"`
	Remove []string `json:"remove"`
}

var (
	errNoStream  = httpx.Errorf(http.StatusNotFound, "no_stream", "That live stream has ended. Reload the page.")
	errTooMany   = httpx.Errorf(http.StatusBadRequest, "too_many_topics", "Too many live subscriptions on this page.")
	errBadTopicF = func(t string, err error) error {
		return httpx.Errorf(http.StatusBadRequest, "bad_topic", fmt.Sprintf("Can't subscribe to %q: %v", t, err))
	}
)

// Subscribe changes a stream's topics. The stream must belong to session.
func (h *Hub) Subscribe(session string, sub Subscription) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.stream[sub.Stream]
	if s == nil || s.session != session {
		return errNoStream
	}
	runs := map[string]RunFunc{}
	for _, t := range sub.Add {
		if _, ok := h.topics[t]; ok {
			continue
		}
		run, err := h.opt.Router(t)
		if err != nil {
			return errBadTopicF(t, err)
		}
		runs[t] = run
	}
	s.mu.Lock()
	n := len(s.subs)
	for _, t := range sub.Add {
		if !s.subs[t] {
			n++
		}
	}
	s.mu.Unlock()
	if n > MaxTopics {
		return errTooMany
	}
	for _, t := range sub.Remove {
		h.unsubLocked(s, t)
	}
	for _, t := range sub.Add {
		h.subLocked(s, t, runs[t])
	}
	return nil
}

func (h *Hub) subLocked(s *Stream, name string, run RunFunc) {
	s.mu.Lock()
	already := s.subs[name]
	s.subs[name] = true
	s.mu.Unlock()
	if already {
		return
	}
	t := h.topics[name]
	if t == nil {
		t = &topic{subs: map[*Stream]bool{}}
		h.topics[name] = t
		if run != nil {
			ctx, cancel := context.WithCancel(context.Background())
			t.cancel = cancel
			emit := func(typ string, data any) {
				if ctx.Err() == nil {
					h.Publish(name, typ, data)
				}
			}
			go func() {
				defer func() {
					if v := recover(); v != nil {
						h.opt.Log.Error("stream producer panic", "topic", name, "value", v)
					}
				}()
				run(ctx, emit)
			}()
		}
	}
	t.subs[s] = true
}

func (h *Hub) unsubLocked(s *Stream, name string) {
	s.mu.Lock()
	delete(s.subs, name)
	s.mu.Unlock()
	t := h.topics[name]
	if t == nil {
		return
	}
	delete(t.subs, s)
	if len(t.subs) == 0 {
		if t.cancel != nil {
			t.cancel()
		}
		delete(h.topics, name)
	}
}

// TopicCount reports how many topics have producers (for tests).
func (h *Hub) TopicCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.topics)
}

func parseEventID(v string) (stream string, seq uint64, ok bool) {
	i := strings.LastIndexByte(v, '.')
	if i <= 0 {
		return "", 0, false
	}
	n, err := strconv.ParseUint(v[i+1:], 10, 64)
	if err != nil {
		return "", 0, false
	}
	return v[:i], n, true
}

// attach finds the stream to resume or creates a new one. reset is true when the
// client asked to resume but its stream (or the events it missed) is gone.
func (h *Hub) attach(session, lastID string) (s *Stream, from uint64, gen int, isNew, reset bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id, seq, ok := parseEventID(lastID); ok {
		if old := h.stream[id]; old != nil && old.session == session {
			old.mu.Lock()
			old.gen++
			old.connected = true
			gen = old.gen
			gap := seq > old.seq || (seq < old.seq && (len(old.buf) == 0 || old.buf[0].seq > seq+1))
			old.mu.Unlock()
			old.signal() // wake the previous writer so it notices it lost the stream
			if !gap {
				return old, seq, gen, false, false
			}
			// Too far behind to replay: drop this stream and start a clean one.
			delete(h.stream, id)
			old.mu.Lock()
			topics := make([]string, 0, len(old.subs))
			for t := range old.subs {
				topics = append(topics, t)
			}
			old.mu.Unlock()
			for _, t := range topics {
				h.unsubLocked(old, t)
			}
		}
		reset = true
	}
	s = &Stream{id: hex.EncodeToString(secretbox.RandomBytes(9)), session: session,
		subs: map[string]bool{}, connected: true, gen: 1, wake: make(chan struct{}, 1)}
	h.stream[s.id] = s
	return s, 0, 1, true, reset
}

// Serve runs one SSE connection. alive is polled at each keep-alive and the stream
// closes when it returns false (session signed out or expired).
func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, session string, alive func() bool) {
	rc := http.NewResponseController(w)
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream; charset=utf-8")
	hdr.Set("Cache-Control", "no-cache, no-transform")
	hdr.Set("X-Accel-Buffering", "no") // nginx: don't buffer
	hdr.Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)

	lastID := r.Header.Get("Last-Event-ID")
	if lastID == "" {
		lastID = r.URL.Query().Get("lastEventId")
	}
	s, from, gen, isNew, reset := h.attach(session, lastID)
	defer func() {
		s.mu.Lock()
		if s.gen == gen {
			s.connected = false
			s.lastSeen = time.Now()
		}
		s.mu.Unlock()
	}()

	write := func(b []byte) bool {
		if _, err := w.Write(b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !write([]byte("retry: 3000\n\n")) {
		return
	}
	if isNew {
		hello, _ := json.Marshal(map[string]any{"stream": s.id, "reset": reset})
		s.mu.Lock()
		helloID := s.id + "." + strconv.FormatUint(s.seq, 10)
		from = s.seq
		s.mu.Unlock()
		if !write(encode(helloID, "hello", hello)) {
			return
		}
	}

	ping := time.NewTicker(h.opt.KeepAlive)
	defer ping.Stop()
	for {
		s.mu.Lock()
		if s.gen != gen {
			s.mu.Unlock()
			return // another connection took over, or the session signed out
		}
		var out []byte
		if len(s.buf) > 0 && s.buf[0].seq > from+1 {
			// Events were dropped because this client fell behind: start over.
			s.mu.Unlock()
			write(encode("", "reset", []byte(`{"reason":"behind"}`)))
			return
		}
		for _, f := range s.buf {
			if f.seq > from {
				out = append(out, f.data...)
				from = f.seq
			}
		}
		s.mu.Unlock()
		if len(out) > 0 && !write(out) {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-h.done:
			return
		case <-s.wake:
		case <-ping.C:
			if alive != nil && !alive() {
				write(encode("", "signedout", []byte("{}")))
				return
			}
			if !write([]byte(": ping\n\n")) {
				return
			}
		}
	}
}

// Topics lists a stream's topics (for tests and debugging).
func (h *Hub) Topics(id string) []string {
	h.mu.Lock()
	s := h.stream[id]
	h.mu.Unlock()
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.subs))
	for t := range s.subs {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

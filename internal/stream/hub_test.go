package stream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// sseEvent is one parsed event.
type sseEvent struct {
	id, event string
	data      map[string]any
	comment   bool
}

// client reads SSE events from a live connection.
type client struct {
	t      *testing.T
	cancel context.CancelFunc
	events chan sseEvent
	lastID string
}

func connect(t *testing.T, url, lastID, session string) *client {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	req.Header.Set("X-Session", session)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content type %q", ct)
	}
	if res.Header.Get("X-Accel-Buffering") != "no" || !strings.Contains(res.Header.Get("Cache-Control"), "no-transform") {
		t.Fatalf("missing anti-buffering headers: %v", res.Header)
	}
	c := &client{t: t, cancel: cancel, events: make(chan sseEvent, 100)}
	go func() {
		defer res.Body.Close()
		sc := bufio.NewScanner(res.Body)
		var ev sseEvent
		var data bytes.Buffer
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "":
				if data.Len() > 0 || ev.event != "" {
					_ = json.Unmarshal(data.Bytes(), &ev.data)
					c.events <- ev
				}
				ev, data = sseEvent{}, bytes.Buffer{}
			case strings.HasPrefix(line, ":"):
				c.events <- sseEvent{comment: true}
			case strings.HasPrefix(line, "id: "):
				ev.id = line[4:]
			case strings.HasPrefix(line, "event: "):
				ev.event = line[7:]
			case strings.HasPrefix(line, "data: "):
				data.WriteString(line[6:])
			}
		}
		close(c.events)
	}()
	t.Cleanup(cancel)
	return c
}

// next returns the next non-comment event.
func (c *client) next() sseEvent {
	c.t.Helper()
	for {
		select {
		case ev, ok := <-c.events:
			if !ok {
				c.t.Fatal("stream closed")
			}
			if ev.comment {
				continue
			}
			if ev.id != "" {
				c.lastID = ev.id
			}
			return ev
		case <-time.After(2 * time.Second):
			c.t.Fatal("timed out waiting for an event")
		}
	}
}

func (c *client) expectNone(d time.Duration) {
	c.t.Helper()
	deadline := time.After(d)
	for {
		select {
		case ev, ok := <-c.events:
			if ok && !ev.comment {
				c.t.Fatalf("unexpected event %+v", ev)
			}
		case <-deadline:
			return
		}
	}
}

type fixture struct {
	hub     *Hub
	ts      *httptest.Server
	started atomic.Int32
	stopped atomic.Int32
}

func newFixture(t *testing.T, o Options) *fixture {
	f := &fixture{}
	o.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	o.Router = func(topic string) (RunFunc, error) {
		if strings.HasPrefix(topic, "bad") {
			return nil, errors.New("unknown topic")
		}
		return func(ctx context.Context, emit Emit) {
			f.started.Add(1)
			<-ctx.Done()
			f.stopped.Add(1)
		}, nil
	}
	f.hub = New(o)
	f.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hub.Serve(w, r, r.Header.Get("X-Session"), nil)
	}))
	t.Cleanup(func() { f.ts.Close(); f.hub.Close() })
	return f
}

func hello(t *testing.T, c *client) string {
	t.Helper()
	ev := c.next()
	if ev.event != "hello" {
		t.Fatalf("first event %+v, want hello", ev)
	}
	return ev.data["stream"].(string)
}

func TestTopicsAndProducers(t *testing.T) {
	f := newFixture(t, Options{})
	c := connect(t, f.ts.URL, "", "s1")
	id := hello(t, c)

	if err := f.hub.Subscribe("s2", Subscription{Stream: id, Add: []string{"a"}}); err == nil {
		t.Fatal("another session subscribed on this stream")
	}
	if err := f.hub.Subscribe("s1", Subscription{Stream: id, Add: []string{"bad/topic"}}); err == nil {
		t.Fatal("bad topic accepted")
	}
	if err := f.hub.Subscribe("s1", Subscription{Stream: id, Add: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	f.hub.Publish("b", "x", 1) // not subscribed
	f.hub.Publish("a", "stats", map[string]int{"n": 1})
	ev := c.next()
	if ev.data["topic"] != "a" || ev.data["type"] != "stats" || !strings.HasPrefix(ev.id, id+".") {
		t.Fatalf("got %+v", ev)
	}
	waitFor(t, func() bool { return f.started.Load() == 1 })
	f.hub.Subscribe("s1", Subscription{Stream: id, Remove: []string{"a"}})
	waitFor(t, func() bool { return f.stopped.Load() == 1 })
	if f.hub.TopicCount() != 0 {
		t.Fatal("topic kept after last unsubscribe")
	}
}

func TestKeepAlive(t *testing.T) {
	f := newFixture(t, Options{KeepAlive: 50 * time.Millisecond})
	c := connect(t, f.ts.URL, "", "s1")
	hello(t, c)
	select {
	case ev := <-c.events:
		if !ev.comment {
			t.Fatalf("want keep-alive comment, got %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("no keep-alive")
	}
}

func TestReconnectReplaysMissedEvents(t *testing.T) {
	f := newFixture(t, Options{})
	c := connect(t, f.ts.URL, "", "s1")
	id := hello(t, c)
	f.hub.Subscribe("s1", Subscription{Stream: id, Add: []string{"logs"}})
	f.hub.Publish("logs", "line", map[string]string{"text": "one"})
	if ev := c.next(); ev.data["data"].(map[string]any)["text"] != "one" {
		t.Fatalf("got %+v", ev)
	}
	last := c.lastID
	c.cancel() // connection drops
	waitFor(t, func() bool {
		f.hub.mu.Lock()
		defer f.hub.mu.Unlock()
		s := f.hub.stream[id]
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.connected
	})

	// Events published while disconnected.
	f.hub.Publish("logs", "line", map[string]string{"text": "two"})
	f.hub.Publish("logs", "line", map[string]string{"text": "three"})

	c2 := connect(t, f.ts.URL, last, "s1")
	for _, want := range []string{"two", "three"} {
		ev := c2.next()
		if ev.event == "hello" {
			t.Fatal("resumed stream sent a new hello")
		}
		if got := ev.data["data"].(map[string]any)["text"]; got != want {
			t.Fatalf("replay: got %v, want %s", got, want)
		}
	}
	// Subscriptions survived the reconnect.
	f.hub.Publish("logs", "line", map[string]string{"text": "four"})
	if ev := c2.next(); ev.data["data"].(map[string]any)["text"] != "four" {
		t.Fatalf("live after resume: %+v", ev)
	}
	if f.started.Load() != 1 {
		t.Fatalf("producer restarted on reconnect: %d starts", f.started.Load())
	}
}

func TestReconnectRightAfterHello(t *testing.T) {
	f := newFixture(t, Options{})
	c := connect(t, f.ts.URL, "", "s1")
	id := hello(t, c)
	f.hub.Subscribe("s1", Subscription{Stream: id, Add: []string{"a"}})
	last := c.lastID // the hello's id: "<id>.0"
	c.cancel()
	time.Sleep(50 * time.Millisecond)
	f.hub.Publish("a", "x", 1)
	c2 := connect(t, f.ts.URL, last, "s1")
	if ev := c2.next(); ev.event != "" || ev.data["topic"] != "a" {
		t.Fatalf("want the missed event, got %+v", ev)
	}
}

func TestReconnectAfterRetentionResets(t *testing.T) {
	f := newFixture(t, Options{Retention: 100 * time.Millisecond})
	c := connect(t, f.ts.URL, "", "s1")
	id := hello(t, c)
	f.hub.Subscribe("s1", Subscription{Stream: id, Add: []string{"a"}})
	last := c.lastID
	c.cancel()
	waitFor(t, func() bool { return f.hub.TopicCount() == 0 }) // expired, producer stopped

	c2 := connect(t, f.ts.URL, last, "s1")
	ev := c2.next()
	if ev.event != "hello" || ev.data["reset"] != true || ev.data["stream"] == id {
		t.Fatalf("want hello with reset and a new stream, got %+v", ev)
	}
}

func TestReconnectFromAnotherSessionGetsNewStream(t *testing.T) {
	f := newFixture(t, Options{})
	c := connect(t, f.ts.URL, "", "s1")
	id := hello(t, c)
	c2 := connect(t, f.ts.URL, c.lastID, "intruder")
	ev := c2.next()
	if ev.event != "hello" || ev.data["stream"] == id {
		t.Fatalf("intruder resumed someone else's stream: %+v", ev)
	}
}

func TestSlowClientIsReset(t *testing.T) {
	f := newFixture(t, Options{Buffer: 3})
	c := connect(t, f.ts.URL, "", "s1")
	id := hello(t, c)
	f.hub.Subscribe("s1", Subscription{Stream: id, Add: []string{"a"}})
	last := c.lastID
	c.cancel()
	time.Sleep(50 * time.Millisecond)
	for i := 0; i < 10; i++ { // more than the buffer holds
		f.hub.Publish("a", "x", i)
	}
	c2 := connect(t, f.ts.URL, last, "s1")
	if ev := c2.next(); ev.event != "hello" || ev.data["reset"] != true {
		t.Fatalf("want reset after overflow, got %+v", ev)
	}
}

func TestCloseSession(t *testing.T) {
	f := newFixture(t, Options{})
	c := connect(t, f.ts.URL, "", "s1")
	id := hello(t, c)
	f.hub.Subscribe("s1", Subscription{Stream: id, Add: []string{"a"}})
	f.hub.CloseSession("s1")
	waitFor(t, func() bool { return f.stopped.Load() == 1 })
	select {
	case _, ok := <-c.events:
		for ok {
			_, ok = <-c.events
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stream not closed")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

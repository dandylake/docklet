// Package live produces the SSE topics pages subscribe to. Each producer runs only
// while a topic has subscribers and reads from a host's agent, so it works the same for
// the local agent and remote ones.
//
//	host/{host}                         agent status every 5 s (emitted on change)
//	events/{host}                       Docker events for containers, images, volumes, networks
//	metrics/{host}                      the machine's CPU, memory, network and disk, every 5 s
//	stats/{host}                        CPU and memory of every running container, every 2 s
//	stats/{host}/{id}                   one container's full sample, every 2 s
//	logs/{host}/{id}?tail=500&n=<nonce> log lines, followed across restarts (with exit codes and restart counts)
package live

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"docklet/internal/agent"
	"docklet/internal/docker"
	"docklet/internal/hosts"
	"docklet/internal/stream"
)

// Producers builds topic producers for hosts in a registry.
type Producers struct {
	Hosts *hosts.Registry
	Log   *slog.Logger
	// StatsEvery is the stats publishing interval (2 s; tests shorten it).
	StatsEvery time.Duration
}

var idPattern = func(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

// Route is a stream.Router.
func (p *Producers) Route(topic string) (stream.RunFunc, error) {
	path, rawQuery, _ := strings.Cut(topic, "?")
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return nil, errors.New("unknown topic")
	}
	h, ok := p.Hosts.Get(parts[1])
	if !ok {
		return nil, fmt.Errorf("no host %q", parts[1])
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return nil, errors.New("bad topic parameters")
	}
	switch {
	case parts[0] == "host" && len(parts) == 2:
		return p.hostStatus(h), nil
	case parts[0] == "events" && len(parts) == 2:
		return p.events(h), nil
	case parts[0] == "metrics" && len(parts) == 2:
		return p.metrics(h), nil
	case parts[0] == "stats" && len(parts) == 2:
		return p.allStats(h), nil
	case parts[0] == "stats" && len(parts) == 3 && idPattern(parts[2]):
		return p.oneStats(h, parts[2]), nil
	case parts[0] == "logs" && len(parts) == 3 && idPattern(parts[2]):
		tail := q.Get("tail")
		if tail == "" {
			tail = "500"
		}
		if n, err := strconv.Atoi(tail); tail != "all" && (err != nil || n < 0 || n > 100000) {
			return nil, errors.New("tail must be a number or all")
		}
		return p.logs(h, parts[2], tail), nil
	}
	return nil, errors.New("unknown topic")
}

func (p *Producers) every() time.Duration {
	if p.StatsEvery > 0 {
		return p.StatsEvery
	}
	return 2 * time.Second
}

// sleep waits d or until ctx ends; it reports whether to continue.
func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// ndjson reads an NDJSON agent stream, calling fn for each value.
func ndjson(ctx context.Context, h *hosts.Host, path string, fn func(json.RawMessage) error) error {
	return ndjsonOpen(ctx, h, path, nil, fn)
}

// ndjsonOpen is ndjson with a callback once the agent has accepted the request.
func ndjsonOpen(ctx context.Context, h *hosts.Host, path string, open func(), fn func(json.RawMessage) error) error {
	res, err := h.Get(ctx, path)
	if err != nil {
		return err
	}
	if open != nil {
		open()
	}
	defer res.Body.Close()
	go func() { <-ctx.Done(); res.Body.Close() }()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		if err := fn(json.RawMessage(sc.Bytes())); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return sc.Err()
}

func isPing(raw json.RawMessage) bool { return strings.HasPrefix(string(raw), `{"t":"ping"`) }

// ---- host metrics ----

// MetricsEvery is how often the agent samples the machine.
const MetricsEvery = 5 * time.Second

// metrics relays each new machine reading as a "sample". Pages load the history with
// GET /metrics?range= and append these.
func (p *Producers) metrics(h *hosts.Host) stream.RunFunc {
	return func(ctx context.Context, emit stream.Emit) {
		var last int64
		for {
			var s struct {
				Now json.RawMessage `json:"now"`
			}
			var t struct {
				T int64 `json:"t"`
			}
			if h.GetJSON(ctx, "/metrics", &s) == nil && json.Unmarshal(s.Now, &t) == nil && t.T != 0 && t.T != last {
				last = t.T
				emit("sample", s.Now)
			}
			if !sleep(ctx, p.metricsEvery()) {
				return
			}
		}
	}
}

func (p *Producers) metricsEvery() time.Duration {
	if p.StatsEvery > 0 {
		return p.StatsEvery
	}
	return MetricsEvery
}

// ---- host status ----

func (p *Producers) hostStatus(h *hosts.Host) stream.RunFunc {
	return func(ctx context.Context, emit stream.Emit) {
		var last string
		for {
			var st agent.Status
			if err := h.GetJSON(ctx, "/status", &st); err != nil {
				st = agent.Status{Error: err.Error()}
			}
			b, _ := json.Marshal(st)
			if string(b) != last {
				last = string(b)
				emit("status", st)
			}
			wait := 5 * time.Second
			if !st.Reachable {
				wait = 2 * time.Second
			}
			if !sleep(ctx, wait) {
				return
			}
		}
	}
}

// ---- events ----

// Event is the slimmed Docker event pages receive.
type Event struct {
	Type   string `json:"type"`
	Action string `json:"action"`
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
}

func (p *Producers) events(h *hosts.Host) stream.RunFunc {
	return func(ctx context.Context, emit stream.Emit) {
		backoff := time.Second
		for ctx.Err() == nil {
			err := ndjson(ctx, h, "/events", func(raw json.RawMessage) error {
				if isPing(raw) {
					return nil
				}
				var ev docker.Event
				if json.Unmarshal(raw, &ev) != nil || ev.Type == "" {
					return nil
				}
				// Health-check execs are noise.
				if strings.HasPrefix(ev.Action, "exec_") {
					return nil
				}
				emit("docker", Event{Type: ev.Type, Action: ev.Action, ID: ev.Actor.ID, Name: ev.Actor.Attributes["name"]})
				backoff = time.Second
				return nil
			})
			if err != nil {
				p.Log.Debug("events stream ended", "host", h.ID, "err", err)
			}
			if !sleep(ctx, backoff) {
				return
			}
			backoff = min(backoff*2, 30*time.Second)
		}
	}
}

// ---- stats ----

// Brief is a container's CPU and memory for the list page.
type Brief struct {
	CPU      float64 `json:"cpu"`
	Mem      uint64  `json:"mem"`
	MemLimit uint64  `json:"memLimit"`
}

// follow keeps a stats stream open for one container, storing the latest sample.
func follow(ctx context.Context, h *hosts.Host, id string, store func(docker.Sample)) {
	for ctx.Err() == nil {
		_ = ndjson(ctx, h, "/containers/"+url.PathEscape(id)+"/stats", func(raw json.RawMessage) error {
			if isPing(raw) {
				return nil
			}
			var s docker.Sample
			if json.Unmarshal(raw, &s) == nil {
				store(s)
			}
			return nil
		})
		if !sleep(ctx, 3*time.Second) {
			return
		}
	}
}

func (p *Producers) allStats(h *hosts.Host) stream.RunFunc {
	return func(ctx context.Context, emit stream.Emit) {
		var mu sync.Mutex
		latest := map[string]Brief{}
		running := map[string]context.CancelFunc{}
		refresh := func() {
			var list []agent.Container
			if err := h.GetJSON(ctx, "/containers", &list); err != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			seen := map[string]bool{}
			for _, c := range list {
				if c.State != "running" {
					continue
				}
				seen[c.ID] = true
				if _, ok := running[c.ID]; ok {
					continue
				}
				cctx, cancel := context.WithCancel(ctx)
				running[c.ID] = cancel
				id := c.ID
				go follow(cctx, h, id, func(s docker.Sample) {
					mu.Lock()
					latest[id] = Brief{CPU: s.CPU, Mem: s.Mem, MemLimit: s.MemLimit}
					mu.Unlock()
				})
			}
			for id, cancel := range running {
				if !seen[id] {
					cancel()
					delete(running, id)
					delete(latest, id)
				}
			}
		}
		refresh()
		tick := time.NewTicker(p.every())
		defer tick.Stop()
		n := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			n++
			if n%5 == 0 { // pick up started and stopped containers every 10 s
				refresh()
			}
			mu.Lock()
			snap := make(map[string]Brief, len(latest))
			for k, v := range latest {
				snap[k] = v
			}
			mu.Unlock()
			emit("stats", snap)
		}
	}
}

func (p *Producers) oneStats(h *hosts.Host, id string) stream.RunFunc {
	return func(ctx context.Context, emit stream.Emit) {
		var mu sync.Mutex
		var latest *docker.Sample
		go follow(ctx, h, id, func(s docker.Sample) {
			mu.Lock()
			latest = &s
			mu.Unlock()
		})
		tick := time.NewTicker(p.every())
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			mu.Lock()
			s := latest
			mu.Unlock()
			if s != nil {
				emit("sample", map[string]any{"t": time.Now().UnixMilli(), "s": s})
			}
		}
	}
}

// ---- logs ----

// RunInfo is what the logs topic says when a container stops ("ended") and starts
// again ("resumed"), for the markers pages draw between runs: "Restarted · exit 1 ·
// try 4 of ∞". MaxRetries is on-failure's limit; 0 means no limit.
type RunInfo struct {
	ExitCode   int    `json:"exitCode"`
	OOMKilled  bool   `json:"oomKilled,omitempty"`
	Restarts   int    `json:"restarts"`
	Policy     string `json:"policy,omitempty"`
	MaxRetries int    `json:"maxRetries,omitempty"`
	running    bool
}

// runInfo inspects the container for its RunInfo.
func runInfo(ctx context.Context, h *hosts.Host, id string) (*RunInfo, error) {
	var c struct {
		State struct {
			Running   bool
			ExitCode  int
			OOMKilled bool
		}
		RestartCount int
		HostConfig   struct {
			RestartPolicy struct {
				Name              string
				MaximumRetryCount int
			}
		}
	}
	if err := h.GetJSON(ctx, "/docker/containers/"+url.PathEscape(id)+"/json", &c); err != nil {
		return nil, err
	}
	return &RunInfo{
		ExitCode:   c.State.ExitCode,
		OOMKilled:  c.State.OOMKilled,
		Restarts:   c.RestartCount,
		Policy:     c.HostConfig.RestartPolicy.Name,
		MaxRetries: c.HostConfig.RestartPolicy.MaximumRetryCount,
		running:    c.State.Running,
	}, nil
}

func isGone(err error) bool {
	var ae *hosts.AgentError
	return errors.As(err, &ae) && ae.Status == 404
}

// logs follows a container's logs. Lines are batched (at most every 100 ms). When the
// container stops the stream ends with an "ended" event carrying its RunInfo (exit
// code, restarts, policy; none when the container can't be inspected); when it starts
// again a "resumed" event carries the new restart count, and the producer picks up
// from the last timestamp it saw. A request the agent refuses (4xx) ends the topic
// with an "error" event.
func (p *Producers) logs(h *hosts.Host, id, tail string) stream.RunFunc {
	return func(ctx context.Context, emit stream.Emit) {
		var mu sync.Mutex
		var batch []docker.Line
		since := ""
		flush := func() {
			mu.Lock()
			b := batch
			batch = nil
			mu.Unlock()
			if len(b) > 0 {
				emit("lines", b)
			}
		}
		go func() {
			t := time.NewTicker(100 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					flush()
				}
			}
		}()
		first := true
		for ctx.Err() == nil {
			q := url.Values{"follow": {"1"}, "timestamps": {"1"}, "format": {"ndjson"}}
			if first {
				q.Set("tail", tail)
			} else {
				q.Set("tail", "all")
				q.Set("since", since)
			}
			wasFirst := first
			open := func() {
				if wasFirst {
					emit("open", nil)
				}
			}
			err := ndjsonOpen(ctx, h, "/containers/"+url.PathEscape(id)+"/logs?"+q.Encode(), open, func(raw json.RawMessage) error {
				var l docker.Line
				if json.Unmarshal(raw, &l) != nil {
					return nil
				}
				if l.Time != "" {
					if !first && l.Time <= since {
						return nil // already sent before the restart
					}
					since = l.Time
				}
				mu.Lock()
				batch = append(batch, l)
				mu.Unlock()
				return nil
			})
			flush()
			if ctx.Err() != nil {
				return
			}
			var ae *hosts.AgentError
			if errors.As(err, &ae) && ae.Status == 404 {
				emit("gone", map[string]string{"message": "The container was removed."})
				return
			}
			if errors.As(err, &ae) && ae.Status >= 400 && ae.Status < 500 {
				// Docker refused the request itself: asking again would only repeat that.
				emit("error", map[string]string{"message": err.Error()})
				return
			}
			if err != nil && first {
				emit("error", map[string]string{"message": err.Error()})
			}
			first = false
			info, err := runInfo(ctx, h, id)
			if isGone(err) {
				emit("gone", map[string]string{"message": "The container was removed."})
				return
			}
			emit("ended", info) // null when it couldn't be inspected
			// Wait for the container to run again.
			for ctx.Err() == nil {
				if !sleep(ctx, 2*time.Second) {
					return
				}
				info, err := runInfo(ctx, h, id)
				if err != nil {
					if isGone(err) {
						emit("gone", map[string]string{"message": "The container was removed."})
						return
					}
					continue
				}
				if info.running {
					emit("resumed", info)
					break
				}
			}
		}
	}
}

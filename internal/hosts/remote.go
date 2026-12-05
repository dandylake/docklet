package hosts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"docklet/internal/tunnel"
)

// Protocol is the agent link's protocol version. The panel refuses agents with an
// older one, saying which image to pull.
const Protocol = 1

// Headers an agent sends when it connects, and the panel's answers in its 101.
const (
	HeaderAgentVersion = "Docklet-Agent-Version"
	HeaderProtocol     = "Docklet-Protocol"
	HeaderEngineID     = "Docklet-Engine-Id"
	HeaderAgentName    = "Docklet-Agent-Name" // the --name it was started with, for the logs
	HeaderHostID       = "Docklet-Host-Id"
	HeaderHostName     = "Docklet-Host-Name"
	HeaderCredential   = "Docklet-Credential" // only when it joined
)

// CloseRevoked is the close code a revoked agent's link ends with.
const CloseRevoked = 4001

// OfflineAfter is how long a remote host may be without its link before it counts as
// offline rather than reconnecting: the activity log's "no heartbeat for 5 min".
const OfflineAfter = 5 * time.Minute

// Link states, as the hosts list reports them.
const (
	StateLocal        = "local"
	StateOnline       = "online"
	StateReconnecting = "reconnecting"
	StateOffline      = "offline"
)

// Link is what a Remote needs of an agent link (a *tunnel.Link).
type Link interface {
	http.RoundTripper
	Done() <-chan struct{}
	Close() error
	CloseWith(code uint16, reason string)
}

// Hello is what an agent says about itself when it connects.
type Hello struct {
	AgentVersion string
	Protocol     int
	EngineID     string
	Addr         string // where it connected from
}

// Remote is a remote host's link and what the panel knows about it. It is the host's
// Transport: requests go over the current link and fail at once with agent_offline
// when there is none. While the link is up it keeps the last good answer to a few
// list reads, which it serves while the host is offline (see keep.go).
type Remote struct {
	ID string

	mu          sync.Mutex
	link        Link
	hello       Hello
	connectedAt time.Time
	lastSeen    time.Time // the link last opened or closed; or the record's, before
	since       time.Time // when the panel started waiting, for a host not yet seen this run
	reported    bool      // "Agent offline" was logged and not yet followed by "back online"
	latency     time.Duration
	status      json.RawMessage // the agent's last /status answer
	answers     map[string]keptAnswer
}

// NewRemote is a remote host as the panel starts: not connected yet. lastSeen is
// from its record; offline says whether it was reported offline before.
func NewRemote(id string, lastSeen, now time.Time, offline bool) *Remote {
	return &Remote{ID: id, lastSeen: lastSeen, since: now, reported: offline}
}

// Attach makes l the host's link, closing any older one (the agent reconnected
// before the panel noticed the old link drop).
func (r *Remote) Attach(l Link, hello Hello, now time.Time) {
	r.mu.Lock()
	old := r.link
	r.link, r.hello, r.connectedAt, r.lastSeen = l, hello, now, now
	r.latency = 0
	r.mu.Unlock()
	if old != nil {
		old.CloseWith(4000, "replaced by a newer connection")
	}
}

// Detach forgets l if it's still the host's link, and reports whether it was.
func (r *Remote) Detach(l Link, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.link != l {
		return false
	}
	r.link, r.lastSeen = nil, now
	return true
}

// Disconnect closes the current link with a reason the agent sees.
func (r *Remote) Disconnect(code uint16, reason string) {
	r.mu.Lock()
	l := r.link
	r.mu.Unlock()
	if l != nil {
		l.CloseWith(code, reason)
	}
}

// Connected reports whether the link is up.
func (r *Remote) Connected() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.link != nil
}

// State is online, reconnecting or offline at now.
func (r *Remote) State(now time.Time) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stateLocked(now)
}

func (r *Remote) stateLocked(now time.Time) string {
	if r.link != nil {
		return StateOnline
	}
	if now.Sub(r.downSince()) < OfflineAfter {
		return StateReconnecting
	}
	return StateOffline
}

// downSince is when the host's absence started counting: its last sighting, or the
// panel's start if that was later (agents redial a restarted panel within a minute).
func (r *Remote) downSince() time.Time {
	if r.since.After(r.lastSeen) {
		return r.since
	}
	return r.lastSeen
}

// Report says whether an offline or back-online entry is due at now, and marks it
// made: "offline" once a host is offline, "online" when one that was reported
// offline is back. "" means nothing is due.
func (r *Remote) Report(now time.Time) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch st := r.stateLocked(now); {
	case st == StateOffline && !r.reported:
		r.reported = true
		return StateOffline
	case st == StateOnline && r.reported:
		r.reported = false
		return StateOnline
	}
	return ""
}

// Reported says whether the host stands reported offline.
func (r *Remote) Reported() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reported
}

// Measured records the latency of a status read and its answer.
func (r *Remote) Measured(l Link, d time.Duration, status json.RawMessage, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.link != l {
		return
	}
	r.latency = d
	if status != nil {
		r.status = status
	}
}

// CurrentLink is the link, or nil while there's none.
func (r *Remote) CurrentLink() Link {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.link
}

// Info is a remote host's connection as the hosts list shows it.
type Info struct {
	State        string
	ConnectedAt  time.Time
	LastSeen     time.Time
	Latency      time.Duration
	AgentVersion string
	Status       json.RawMessage // the agent's last /status answer, nil if none yet
}

// Info reports the connection at now.
func (r *Remote) Info(now time.Time) Info {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := Info{State: r.stateLocked(now), LastSeen: r.lastSeen, Latency: r.latency, AgentVersion: r.hello.AgentVersion, Status: r.status}
	if r.link != nil {
		i.ConnectedAt = r.connectedAt
	}
	return i
}

// OfflineError is the agent_offline answer for a request to a host with no link.
const OfflineError = "agent_offline"

// RoundTrip sends req over the link, or answers agent_offline (or the kept answer
// for a list read) when there's none.
func (r *Remote) RoundTrip(req *http.Request) (*http.Response, error) {
	l := r.CurrentLink()
	if l == nil {
		return r.offline(req), nil
	}
	res, err := l.RoundTrip(req)
	if errors.Is(err, tunnel.ErrClosed) {
		return r.offline(req), nil
	}
	if err != nil {
		return nil, err
	}
	return r.keep(req, res), nil
}

// offline answers a request while the host has no link.
func (r *Remote) offline(req *http.Request) *http.Response {
	if req.Body != nil {
		req.Body.Close()
	}
	if res := r.kept(req); res != nil {
		return res
	}
	b, _ := json.Marshal(map[string]string{"error": "This host is offline, so this can't be done now. It reconnects on its own when it can.",
		"code": OfflineError})
	return &http.Response{
		Status:        "503 Service Unavailable",
		StatusCode:    http.StatusServiceUnavailable,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        http.Header{"Content-Type": {"application/json; charset=utf-8"}, "Cache-Control": {"no-store"}},
		Body:          io.NopCloser(bytes.NewReader(b)),
		ContentLength: int64(len(b)),
		Request:       req,
	}
}

// IsOffline reports whether err is a host's agent_offline answer.
func IsOffline(err error) bool {
	var ae *AgentError
	return errors.As(err, &ae) && ae.Code == OfflineError
}

// versionLess compares dotted versions ("0.9.2" < "1.0.0"); anything unparsable is
// never older.
func VersionLess(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < 3; i++ {
		x, okx := num(pa, i)
		y, oky := num(pb, i)
		if !okx || !oky {
			return false
		}
		if x != y {
			return x < y
		}
	}
	return false
}

func num(parts []string, i int) (int, bool) {
	if i >= len(parts) {
		return 0, true
	}
	p, _, _ := strings.Cut(parts[i], "-")
	n := 0
	if p == "" {
		return 0, false
	}
	for _, c := range p {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

// Package agentmode runs Docklet as a remote agent: it dials out to the panel, joins
// with a single-use token the first time, keeps the credential it gets back, and
// serves its machine's agent over the link, redialing whenever the link drops.
package agentmode

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"docklet/internal/hosts"
	"docklet/internal/tunnel"
)

// CredentialFile is where the agent keeps its credential, in its state folder.
const CredentialFile = "agent.json"

// RefusedWait is how long an agent the panel refused (revoked, a used or expired
// token, too old) waits before it tries again, so a container that restarts unless
// stopped doesn't spin.
const RefusedWait = 30 * time.Minute

// Options configure Run.
type Options struct {
	Panel    string // the panel's address, http(s):// or ws(s)://
	Token    string // a join token, for the first connection
	Name     string // this machine's name, as given in the join command (for the logs)
	StateDir string // where the credential is kept
	Version  string // this agent's version
	Handler  http.Handler
	// EngineID asks Docker for its engine ID, so the panel can refuse a machine that
	// is already a host; "" if Docker can't be reached.
	EngineID func(context.Context) string
	TLS      *tls.Config // nil means the system's trusted roots
	Log      *slog.Logger
	// HealthFile, when set, is kept fresh while the agent is connected, for the
	// image's health check: an agent that can't reach its panel turns unhealthy.
	HealthFile string
	// RefusedWait and Backoff override the waits, for tests.
	RefusedWait time.Duration
	Backoff     *tunnel.Backoff

	// revoked: the panel refused this agent's credential, so a spent join token
	// tried after it is reported as the revocation it is.
	revoked bool
}

// HealthFile is where the image's health check looks in agent mode. Its being there
// says the container is an agent; it's touched every HealthEvery while connected,
// and the check fails once it's two minutes old.
const (
	HealthFile  = "/tmp/docklet-agent-alive"
	HealthEvery = 30 * time.Second
)

// touch marks the agent alive now.
func (o *Options) touch() {
	if o.HealthFile == "" {
		return
	}
	now := time.Now()
	if err := os.Chtimes(o.HealthFile, now, now); err != nil {
		if f, err := os.Create(o.HealthFile); err == nil {
			f.Close()
		}
	}
}

// Saved is the credential file.
type Saved struct {
	Panel      string    `json:"panel"`
	HostID     string    `json:"hostId"`
	Name       string    `json:"name"`
	Credential string    `json:"credential"`
	JoinedAt   time.Time `json:"joinedAt"`
}

// ErrNoCredential means there's neither a saved credential nor a token to join with.
var ErrNoCredential = errors.New("this agent hasn't joined a panel yet: give it the join token from Settings · Hosts with --token")

// ConnectURL is the panel's agent endpoint for a panel address.
func ConnectURL(panel string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(panel))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q is not a panel address like https://docklet.example.com", panel)
	}
	switch u.Scheme {
	case "https", "wss":
		u.Scheme = "wss"
	case "http", "ws":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("%q is not a panel address like https://docklet.example.com", panel)
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/api/agent/connect"
	u.RawQuery, u.Fragment = "", ""
	return u.String(), nil
}

// Run keeps the agent connected until ctx ends.
func Run(ctx context.Context, o Options) error {
	connect, err := ConnectURL(o.Panel)
	if err != nil {
		return err
	}
	if o.RefusedWait == 0 {
		o.RefusedWait = RefusedWait
	}
	if o.Backoff == nil {
		o.Backoff = &tunnel.Backoff{}
	}
	token := strings.TrimSpace(o.Token)
	// Starting counts as alive: the health check allows the first connection two minutes.
	o.touch()
	for ctx.Err() == nil {
		saved, _ := Load(o.StateDir)
		if saved != nil && saved.Panel != "" && saved.Panel != o.Panel {
			o.Log.Info("the saved credential is for another panel; joining this one", "saved", saved.Panel)
			saved = nil
		}
		if saved != nil && o.revoked && token != "" {
			// Its credential was refused: try the join command's token instead.
			saved = nil
		}
		cred := token
		if saved != nil {
			cred = saved.Credential
		}
		if cred == "" {
			return ErrNoCredential
		}
		wait, err := o.connect(ctx, connect, cred, saved != nil, token != "")
		if errors.Is(err, errRetryNow) {
			continue
		}
		if errors.Is(err, errJoinUsed) {
			token = "" // don't keep presenting a spent token
		}
		if ctx.Err() != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
	return nil
}

const revokedMsg = "This agent was revoked from the panel. To add this machine again, add it on Settings · Hosts and run the new command."

var (
	errRetryNow = errors.New("retry now")
	errJoinUsed = errors.New("join token spent")
)

// connect makes one connection and serves it until it drops. It returns how long to
// wait before the next.
func (o *Options) connect(ctx context.Context, connect, cred string, saved, canJoin bool) (time.Duration, error) {
	hdr := http.Header{
		"Authorization":          {"Bearer " + cred},
		hosts.HeaderAgentVersion: {o.Version},
		hosts.HeaderProtocol:     {strconv.Itoa(hosts.Protocol)},
		"User-Agent":             {"docklet-agent/" + o.Version},
		hosts.HeaderAgentName:    {o.Name},
		hosts.HeaderEngineID:     {""},
	}
	if o.EngineID != nil {
		ectx, cancel := context.WithTimeout(ctx, 10*time.Second)
		hdr.Set(hosts.HeaderEngineID, o.EngineID(ectx))
		cancel()
	}
	dctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	ws, res, err := tunnel.Dial(dctx, connect, tunnel.DialOptions{Header: hdr, TLS: o.TLS})
	cancel()
	if err != nil {
		return o.refused(err, saved, canJoin)
	}
	if c := res.Header.Get(hosts.HeaderCredential); c != "" {
		s := Saved{Panel: o.Panel, HostID: res.Header.Get(hosts.HeaderHostID), Name: res.Header.Get(hosts.HeaderHostName),
			Credential: c, JoinedAt: time.Now().UTC()}
		if err := save(o.StateDir, s); err != nil {
			// Without the file the agent would need a new token after a restart.
			o.Log.Error("can't save this agent's credential; it will need a new join token if it restarts", "dir", o.StateDir, "err", err)
		}
		o.revoked = false
		o.Log.Info("joined the panel", "panel", o.Panel, "name", s.Name, "host", s.HostID)
	} else {
		o.Log.Info("connected to the panel", "panel", o.Panel, "name", res.Header.Get(hosts.HeaderHostName))
	}
	o.Backoff.Reset()
	o.touch()
	alive := time.NewTicker(HealthEvery)
	served := make(chan struct{})
	go func() {
		for {
			select {
			case <-served:
				return
			case <-alive.C:
				o.touch()
			}
		}
	}()
	err = tunnel.Serve(ctx, ws, o.Handler)
	alive.Stop()
	close(served)
	if ctx.Err() != nil {
		return 0, nil
	}
	var ce *tunnel.CloseError
	if errors.As(err, &ce) && ce.Code == hosts.CloseRevoked {
		o.revoked = true
		// The credential stays: after a restart the panel says "revoked" again, so
		// the log stays clear and the container waits instead of exiting over and over.
		o.Log.Error(revokedMsg)
		return o.RefusedWait, nil
	}
	d := o.Backoff.Next()
	if err == nil {
		// The panel closed the link (it's restarting, say).
		o.Log.Info("the panel closed the connection; reconnecting", "in", d.Round(time.Second))
	} else {
		o.Log.Warn("lost the panel; reconnecting", "err", err, "in", d.Round(time.Second))
	}
	return d, nil
}

// refused decides what to do after a failed dial. saved says cred was the saved
// credential; canJoin, that there's a join token to try.
func (o *Options) refused(err error, saved, canJoin bool) (time.Duration, error) {
	var he *tunnel.HandshakeError
	if !errors.As(err, &he) {
		d := o.Backoff.Next()
		o.Log.Warn("can't reach the panel", "panel", o.Panel, "err", err, "retry in", d.Round(time.Second))
		return d, nil
	}
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	json.Unmarshal(he.Body, &body)
	msg := body.Error
	if msg == "" {
		msg = he.Error()
	}
	switch body.Code {
	case "revoked":
		// The credential is kept until a join replaces it, so that after a restart the
		// panel says "revoked" again rather than the agent forgetting it ever joined.
		o.revoked = true
		if saved && canJoin {
			// A new join command run over an old agent's state: join with its token.
			o.Log.Info("the saved credential no longer works; joining with the token")
			return 0, errRetryNow
		}
		o.Log.Error(revokedMsg)
		return o.RefusedWait, nil
	case "join_invalid", "join_expired":
		if o.revoked {
			// The join command's token, tried again after a revocation.
			msg = revokedMsg
		}
		o.Log.Error(msg)
		return o.RefusedWait, errJoinUsed
	case "already_host", "agent_too_old", "no_credential":
		o.Log.Error(msg)
		return o.RefusedWait, nil
	}
	d := o.Backoff.Next()
	if ra, _ := strconv.Atoi(he.Header.Get("Retry-After")); ra > 0 {
		d = max(d, time.Duration(ra)*time.Second)
	}
	o.Log.Warn("the panel refused the connection", "status", he.Status, "err", msg, "retry in", d.Round(time.Second))
	return d, nil
}

// Load reads the saved credential; nil if there's none.
func Load(dir string) (*Saved, error) {
	b, err := os.ReadFile(filepath.Join(dir, CredentialFile))
	if err != nil {
		return nil, err
	}
	var s Saved
	if err := json.Unmarshal(b, &s); err != nil || s.Credential == "" {
		return nil, fmt.Errorf("%s is damaged", CredentialFile)
	}
	return &s, nil
}

func save(dir string, s Saved) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp, err := os.CreateTemp(dir, ".agent-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, CredentialFile))
}

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sync"

	"docklet/internal/httpx"
)

// Docklet doesn't update or stop itself. Each agent (the panel's own included)
// guards its own container: the panel can't stop, pause, kill, remove, rename,
// reconfigure or update it, run console commands in it, change its files or its
// state volume's, take it off a network, or redeploy its Compose project. Starting
// and restarting are allowed: Docker brings it back. Those changes are made on the
// host, with docker or docker compose.

// Self names Docklet's own container: a reference Docker resolves (its ID, or its
// hostname when the ID can't be read) and the folder its state is kept in.
type Self struct {
	Ref      string
	StateDir string
}

// SetSelf tells the agent which container it runs in. Without it (Docklet running
// straight on the host) nothing is guarded.
func (a *Agent) SetSelf(s Self) {
	a.selfMu.Lock()
	a.selfCfg, a.selfInfo = s, nil
	a.selfMu.Unlock()
}

// selfFacts is what the guards compare against, found once from Docker.
type selfFacts struct {
	ID      string // the full container ID
	Name    string
	Project string // its Compose project, if any
	Volume  string // the volume mounted at its state folder, if any
}

// self returns Docklet's own container, or nil when it isn't in one or Docker
// can't say. A failed look is tried again next time.
func (a *Agent) self(ctx context.Context) *selfFacts {
	a.selfMu.Lock()
	defer a.selfMu.Unlock()
	if a.selfInfo != nil || a.selfCfg.Ref == "" {
		return a.selfInfo
	}
	ins, err := a.dc.Inspect(ctx, a.selfCfg.Ref)
	if err != nil {
		return nil
	}
	f := &selfFacts{ID: ins.ID, Name: trimSlash(ins.Name), Project: ins.Config.Labels[composeProject]}
	if dir := a.selfCfg.StateDir; dir != "" {
		for _, m := range ins.Mounts {
			if m.Type == "volume" && path.Clean(m.Destination) == path.Clean(dir) {
				f.Volume = m.Name
			}
		}
	}
	a.selfInfo = f
	return f
}

// isSelf says whether ref (a name, an ID or an ID's start) is Docklet's own container.
func (a *Agent) isSelf(ctx context.Context, ref string) bool {
	s := a.self(ctx)
	if s == nil || ref == "" {
		return false
	}
	if ref == s.ID || ref == s.Name || ref == "/"+s.Name {
		return true
	}
	ins, err := a.dc.Inspect(ctx, ref)
	return err == nil && ins.ID == s.ID
}

// isSelfProject says whether project is the Compose project Docklet's own container
// belongs to: deploying it would recreate Docklet.
func (a *Agent) isSelfProject(ctx context.Context, project string) bool {
	s := a.self(ctx)
	return s != nil && s.Project != "" && project == s.Project
}

// selfError is the refusal for one of the guarded changes: "Docklet can't stop its
// own container."
func selfError(what string) error {
	return httpx.Errorf(http.StatusForbidden, "docklet_self", "Docklet can't "+what+". Do it on the host, with docker or docker compose.")
}

// OwnContainer is the reference to the container this process runs in: its full ID,
// read from the files Docker mounts into every container
// (/var/lib/docker/containers/<id>/hostname and the like), so a custom hostname
// doesn't matter; failing that, the hostname, which is the ID's start by default.
// "" outside a container.
func OwnContainer() string {
	if _, err := os.Stat("/.dockerenv"); err != nil {
		return ""
	}
	if b, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		if m := containerMount.FindSubmatch(b); m != nil {
			return string(m[1])
		}
	}
	h, _ := os.Hostname()
	return h
}

var containerMount = regexp.MustCompile(`/containers/([0-9a-f]{64})/(?:hostname|hosts|resolv\.conf)\s`)

func trimSlash(s string) string {
	if len(s) > 0 && s[0] == '/' {
		return s[1:]
	}
	return s
}

// selfState holds SetSelf's answer and what Docker said about it.
type selfState struct {
	selfMu   sync.Mutex
	selfCfg  Self
	selfInfo *selfFacts
}

// guardDocker refuses the Docker API calls that would stop or change Docklet's own
// container. p is the Docker path, without /docker.
func (a *Agent) guardDocker(r *http.Request, p string) error {
	ctx := r.Context()
	if a.self(ctx) == nil {
		return nil
	}
	if m := containerOp.FindStringSubmatch(p); m != nil {
		ref, op := m[2], m[3]
		what := ""
		switch {
		case r.Method == http.MethodDelete && op == "":
			what = "remove its own container"
		case r.Method == http.MethodPost && (op == "stop" || op == "kill"):
			what = op + " its own container"
		case r.Method == http.MethodPost && op == "pause":
			what = "pause its own container"
		case r.Method == http.MethodPost && op == "rename":
			what = "rename its own container"
		case r.Method == http.MethodPost && op == "update":
			what = "change its own container's settings"
		case r.Method == http.MethodPost && op == "exec":
			what = "run commands in its own container"
		case r.Method == http.MethodPut && op == "archive":
			what = "change files in its own container"
		}
		if what != "" && a.isSelf(ctx, unescape(ref)) {
			return selfError(what)
		}
		return nil
	}
	if r.Method == http.MethodPost && networkDisconnect.MatchString(p) {
		var body struct{ Container string }
		if err := peekJSON(r, &body); err == nil && a.isSelf(ctx, body.Container) {
			return selfError("take its own container off a network")
		}
	}
	return nil
}

var (
	containerOp       = regexp.MustCompile(`^(/v[\d.]+)?/containers/([^/]+)(?:/([a-z]+))?$`)
	networkDisconnect = regexp.MustCompile(`^(/v[\d.]+)?/networks/[^/]+/disconnect$`)
)

func unescape(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}

// peekJSON decodes a small JSON body and puts it back for the proxy to send on.
func peekJSON(r *http.Request, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(b))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

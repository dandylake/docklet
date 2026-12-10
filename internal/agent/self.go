package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sync"

	"docklet/internal/httpx"
)

// Docklet doesn't stop itself, or update itself the way it updates other containers
// (Update Docklet, in self_update.go, is the one way it moves to a new image, with a
// helper that can put the old one back). Each agent (the panel's own included)
// guards its own container, and the others in its Compose project (Caddy in front
// of it, say: stopping that cuts the panel off just the same). The panel can't stop,
// pause, kill, remove, rename, reconfigure or update them, run console commands in
// them, change their files or Docklet's state volume's, take them off a network, or
// redeploy the project. Starting and restarting are allowed: Docker brings them back.
// Those changes are made on the host, with docker or docker compose.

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
	Image   string // the image ID it runs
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
	f := &selfFacts{ID: ins.ID, Name: trimSlash(ins.Name), Project: ins.Config.Labels[composeProject], Image: ins.Image}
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

// part is one of Docklet's containers: its own (name "") or another in its Compose
// project.
type part struct {
	name string
}

// partOf says whether ref (a name, an ID or an ID's start) is one of Docklet's
// containers.
func (a *Agent) partOf(ctx context.Context, ref string) (part, bool) {
	s := a.self(ctx)
	if s == nil || ref == "" {
		return part{}, false
	}
	if ref == s.ID || ref == s.Name || ref == "/"+s.Name {
		return part{}, true
	}
	ins, err := a.dc.Inspect(ctx, ref)
	if err != nil {
		return part{}, false
	}
	return a.partByFacts(ctx, ins.ID, ins.Name, ins.Config.Labels)
}

// partByFacts is partOf for a container already inspected.
func (a *Agent) partByFacts(ctx context.Context, id, name string, labels map[string]string) (part, bool) {
	s := a.self(ctx)
	switch {
	case s == nil:
		return part{}, false
	case id == s.ID:
		return part{}, true
	case s.Project != "" && labels[composeProject] == s.Project:
		return part{name: trimSlash(name)}, true
	}
	return part{}, false
}

// refuse is the refusal for one of the guarded changes. what has a %s for the
// container: "stop %s" reads "Docklet can't stop its own container." or "Docklet
// can't stop docklet-caddy-1: it's part of Docklet's Compose project."
func (p part) refuse(what string) error {
	if p.name == "" {
		return selfError(fmt.Sprintf(what, "its own container"))
	}
	return httpx.Errorf(http.StatusForbidden, "docklet_self", "Docklet can't "+fmt.Sprintf(what, p.name)+": it's part of Docklet's Compose project. Do it on the host, with docker or docker compose.")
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
			what = "remove %s"
		case r.Method == http.MethodPost && (op == "stop" || op == "kill" || op == "pause" || op == "rename"):
			what = op + " %s"
		case r.Method == http.MethodPost && op == "update":
			what = "change the settings of %s"
		case r.Method == http.MethodPost && op == "exec":
			what = "run commands in %s"
		case r.Method == http.MethodPut && op == "archive":
			what = "change files in %s"
		}
		if what == "" {
			return nil
		}
		if pt, ok := a.partOf(ctx, unescape(ref)); ok {
			return pt.refuse(what)
		}
		return nil
	}
	if r.Method == http.MethodPost && networkDisconnect.MatchString(p) {
		var body struct{ Container string }
		if err := peekJSON(r, &body); err == nil {
			if pt, ok := a.partOf(ctx, body.Container); ok {
				return pt.refuse("take %s off a network")
			}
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

package server

import (
	"context"
	"sync"
	"time"

	"docklet/internal/hosts"
)

// HostNames names hosts for the activity log, "homelab-01" rather than "local".
// A remote host is called what it was named at Add host. The local host is called
// what it was renamed to, or else the name Docker reports, kept for a few minutes;
// when Docker can't be asked it keeps the last name it gave.
type HostNames struct {
	reg   *hosts.Registry
	mu    sync.Mutex
	m     map[string]hostName
	now   func() time.Time
	local func() string // the local host's chosen name, "" if none
}

type hostName struct {
	name string
	at   time.Time
}

// hostNameTTL is how long a name is used before the agent is asked again.
const hostNameTTL = 5 * time.Minute

// NewHostNames names the hosts in reg.
func NewHostNames(reg *hosts.Registry) *HostNames {
	return &HostNames{reg: reg, m: map[string]hostName{}, now: time.Now}
}

// Name is the host's name; "" for no host.
func (n *HostNames) Name(id string) string {
	if n == nil || id == "" {
		return id
	}
	n.mu.Lock()
	c, ok := n.m[id]
	local := n.local
	n.mu.Unlock()
	h, found := n.reg.Get(id)
	if found && !h.Local {
		return h.Name
	}
	if found && local != nil {
		if name := local(); name != "" {
			return name
		}
	}
	if ok && n.now().Sub(c.at) < hostNameTTL {
		return c.name
	}
	if !found {
		if ok {
			return c.name
		}
		return id
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var st struct {
		Name string `json:"name"`
	}
	if err := h.GetJSON(ctx, "/status", &st); err != nil || st.Name == "" {
		if ok {
			return c.name
		}
		return h.Name
	}
	n.Saw(id, st.Name)
	return st.Name
}

// SetLocal gives the local host's chosen name, which wins over Docker's.
func (n *HostNames) SetLocal(fn func() string) {
	n.mu.Lock()
	n.local = fn
	n.mu.Unlock()
}

// Saw records a name read elsewhere (the hosts list asks every agent anyway).
func (n *HostNames) Saw(id, name string) {
	if n == nil || name == "" {
		return
	}
	n.mu.Lock()
	n.m[id] = hostName{name, n.now()}
	n.mu.Unlock()
}

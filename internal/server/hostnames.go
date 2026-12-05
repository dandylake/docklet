package server

import (
	"context"
	"sync"
	"time"

	"docklet/internal/hosts"
)

// HostNames names hosts for the activity log, "homelab-01" rather than "local":
// the name each agent reports in its status, kept for a few minutes. A host that
// can't be asked keeps the last name it gave, or its registry name.
type HostNames struct {
	reg *hosts.Registry
	mu  sync.Mutex
	m   map[string]hostName
	now func() time.Time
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
	n.mu.Unlock()
	if ok && n.now().Sub(c.at) < hostNameTTL {
		return c.name
	}
	h, found := n.reg.Get(id)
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

// Saw records a name read elsewhere (the hosts list asks every agent anyway).
func (n *HostNames) Saw(id, name string) {
	if n == nil || name == "" {
		return
	}
	n.mu.Lock()
	n.m[id] = hostName{name, n.now()}
	n.mu.Unlock()
}

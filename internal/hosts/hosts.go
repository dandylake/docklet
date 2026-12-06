// Package hosts keeps the machines the panel manages. Each host is reached through an
// http.RoundTripper to its agent: the built-in local agent is called in-process, and
// remote agents (milestone 5) go over their WebSocket. Panel code never cares which.
package hosts

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"sync"
)

// LocalID is the id of the built-in local agent.
const LocalID = "local"

// Host is one managed machine.
type Host struct {
	ID        string
	Name      string
	Local     bool
	Transport http.RoundTripper
	// Remote is a remote host's link and status; nil for the local host.
	Remote *Remote
}

// Client returns an http.Client whose requests go to the host's agent. Request URLs are
// agent paths, e.g. "http://agent/containers".
func (h *Host) Client() *http.Client { return &http.Client{Transport: h.Transport} }

// Get sends a GET for an agent path and returns the response; status >= 400 is an error.
func (h *Host) Get(ctx context.Context, path string) (*http.Response, error) {
	return h.Do(ctx, http.MethodGet, path, nil)
}

// Do sends a request for an agent path (a JSON body if body isn't nil); status >= 400
// is an error.
func (h *Host) Do(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://agent"+path, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := h.Transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 400 {
		defer res.Body.Close()
		var e struct {
			Error   string `json:"error"`
			Message string `json:"message"`
			Code    string `json:"code"`
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		_ = json.Unmarshal(b, &e)
		msg := e.Error
		if msg == "" {
			msg = e.Message
		}
		if msg == "" {
			msg = res.Status
		}
		return nil, &AgentError{Status: res.StatusCode, Code: e.Code, Message: msg}
	}
	return res, nil
}

// GetJSON fetches an agent path and decodes the JSON response into out.
func (h *Host) GetJSON(ctx context.Context, path string, out any) error {
	res, err := h.Get(ctx, path)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(res.Body).Decode(out)
}

// AgentError is an error response from an agent.
type AgentError struct {
	Status  int
	Code    string
	Message string
}

func (e *AgentError) Error() string { return fmt.Sprintf("%s", e.Message) }

// Registry holds the hosts. Hosts come and go while the panel runs: agents join and
// are revoked, links open and drop. Watchers hear of each change.
type Registry struct {
	mu       sync.RWMutex
	hosts    map[string]*Host
	watchers map[int]func(Change)
	nextW    int
	wmu      sync.Mutex // delivers changes one at a time, in order
}

// Change kinds.
const (
	Added   = "added"
	Removed = "removed"
	Renamed = "renamed"
	Status  = "status" // a remote host's link opened or dropped, or its status changed
)

// Change is a change to the registry.
type Change struct {
	Kind string
	Host *Host // as it is now; for Removed, as it was
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{hosts: map[string]*Host{}, watchers: map[int]func(Change){}}
}

// Add registers a host, replacing one with the same id.
func (r *Registry) Add(h *Host) {
	r.mu.Lock()
	r.hosts[h.ID] = h
	r.mu.Unlock()
	r.notify(Change{Kind: Added, Host: h})
}

// Remove takes a host out; false if there was none.
func (r *Registry) Remove(id string) bool {
	r.mu.Lock()
	h, ok := r.hosts[id]
	delete(r.hosts, id)
	r.mu.Unlock()
	if ok {
		r.notify(Change{Kind: Removed, Host: h})
	}
	return ok
}

// Rename gives a host a new name. Hosts are shared and read without locks, so the
// registry swaps in a renamed copy.
func (r *Registry) Rename(id, name string) bool {
	r.mu.Lock()
	h, ok := r.hosts[id]
	if ok {
		c := *h
		c.Name = name
		h = &c
		r.hosts[id] = h
	}
	r.mu.Unlock()
	if ok {
		r.notify(Change{Kind: Renamed, Host: h})
	}
	return ok
}

// Changed tells watchers a host's status changed.
func (r *Registry) Changed(id string) {
	if h, ok := r.Get(id); ok {
		r.notify(Change{Kind: Status, Host: h})
	}
}

// Watch calls fn for every change from now on, one at a time, until the returned
// function is called. fn mustn't call Watch or its cancel function.
func (r *Registry) Watch(fn func(Change)) (cancel func()) {
	r.wmu.Lock()
	defer r.wmu.Unlock()
	id := r.nextW
	r.nextW++
	r.watchers[id] = fn
	return func() {
		r.wmu.Lock()
		defer r.wmu.Unlock()
		delete(r.watchers, id)
	}
}

func (r *Registry) notify(c Change) {
	r.wmu.Lock()
	defer r.wmu.Unlock()
	for _, fn := range r.watchers {
		fn(c)
	}
}

// Get returns a host by id.
func (r *Registry) Get(id string) (*Host, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, ok := r.hosts[id]
	return h, ok
}

// List returns hosts, local first, then by name.
func (r *Registry) List() []*Host {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Host, 0, len(r.hosts))
	for _, h := range r.hosts {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Local != out[j].Local {
			return out[i].Local
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Has reports whether a host is registered.
func (r *Registry) Has(id string) bool {
	_, ok := r.Get(id)
	return ok
}

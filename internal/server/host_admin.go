package server

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"docklet/internal/activity"
	"docklet/internal/clientip"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
)

// Mounts the Add host panel offers for the join command. docker.sock is required.
var joinMounts = []string{"docker.sock", "volumes", "srv", "machine"}

func (s *Server) hostAdminRoutes() {
	s.mux.Handle("POST /api/hosts", s.authed(s.handleAddHost))
	s.mux.Handle("GET /api/hosts/joins/{id}", s.authed(s.handleJoinState))
	s.mux.Handle("DELETE /api/hosts/joins/{id}", s.authed(s.handleCancelJoin))
	s.mux.Handle("PATCH /api/hosts/{id}", s.authed(s.handleRenameHost))
	s.mux.Handle("DELETE /api/hosts/{id}", s.authed(s.handleRevokeHost))
}

// nameTaken reports whether a name is another host's, ignoring case. except is the
// host being renamed.
func (s *Server) nameTaken(except string) func(string) bool {
	return func(name string) bool {
		for _, h := range s.hosts.List() {
			if h.ID != except && strings.EqualFold(s.names.Name(h.ID), name) {
				return true
			}
		}
		return false
	}
}

// namesInUse lists every host's name.
func (s *Server) namesInUse() []string {
	var out []string
	for _, h := range s.hosts.List() {
		out = append(out, s.names.Name(h.ID))
	}
	return out
}

func (s *Server) checkName(name, except string) error {
	if err := hosts.ValidName(name); err != nil {
		return &httpx.Error{Status: http.StatusBadRequest, Code: "invalid", Field: "name", Message: err.Error()}
	}
	if s.nameTaken(except)(name) {
		return &httpx.Error{Status: http.StatusConflict, Code: "name_taken", Field: "name", Message: "There's already a host called " + name + "."}
	}
	return nil
}

// AddHostRequest starts adding a host.
type AddHostRequest struct {
	Name   string   `json:"name"`
	Mounts []string `json:"mounts"`
}

// AddHostView is a new join: the token (shown this once) and what the join command
// needs. The page builds the command, so it follows the name and mounts as they're
// changed; the agent's --name is the host's name when it joins.
type AddHostView struct {
	ID        string    `json:"id"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expiresAt"`
	Panel     string    `json:"panel"` // the address agents dial
	// PanelFrom says where Panel came from: "settings" (General's Public URL) or
	// "browser" (the address this request came to).
	PanelFrom string `json:"panelFrom"`
	Image     string `json:"image"`
}

func (s *Server) handleAddHost(w http.ResponseWriter, r *http.Request) {
	var req AddHostRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if err := s.checkName(req.Name, ""); err != nil {
		httpx.Fail(w, err)
		return
	}
	for _, m := range req.Mounts {
		if !slices.Contains(joinMounts, m) {
			httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Unknown mount "+m+"."))
			return
		}
	}
	token, j, err := s.hostStore.CreateJoin(req.Name, req.Mounts)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	v := AddHostView{ID: j.ID, Token: token, ExpiresAt: j.ExpiresAt, Image: s.agentImage()}
	if s.settings != nil && s.settings.Get().PublicURL != "" {
		v.Panel, v.PanelFrom = s.settings.Get().PublicURL, "settings"
	} else {
		scheme := "http"
		if clientip.From(r.Context()).Secure {
			scheme = "https"
		}
		v.Panel, v.PanelFrom = scheme+"://"+r.Host, "browser"
	}
	httpx.JSON(w, http.StatusCreated, v)
}

// JoinState is how a join stands: waiting for its agent, joined, or gone (used
// elsewhere, expired or cancelled).
type JoinState struct {
	State     string     `json:"state"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	Host      *HostRef   `json:"host,omitempty"`
}

// HostRef names a host.
type HostRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Server) handleJoinState(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.remotes.mu.Lock()
	hostID, joined := s.remotes.joined[id]
	s.remotes.mu.Unlock()
	if joined {
		if h, ok := s.hosts.Get(hostID); ok {
			httpx.JSON(w, http.StatusOK, JoinState{State: "joined", Host: &HostRef{ID: h.ID, Name: h.Name}})
			return
		}
	}
	if j, ok := s.hostStore.Join(id); ok {
		httpx.JSON(w, http.StatusOK, JoinState{State: "waiting", ExpiresAt: &j.ExpiresAt})
		return
	}
	httpx.JSON(w, http.StatusOK, JoinState{State: "gone"})
}

func (s *Server) handleCancelJoin(w http.ResponseWriter, r *http.Request) {
	s.hostStore.CancelJoin(r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRenameHost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h, ok := s.hosts.Get(id)
	if !ok {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_host", "No such host."))
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	old := s.names.Name(id)
	if name == old {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := s.checkName(name, id); err != nil {
		httpx.Fail(w, err)
		return
	}
	if err := s.hostStore.Rename(id, name); err != nil {
		if errors.Is(err, hosts.ErrNoHost) {
			err = httpx.Errorf(http.StatusNotFound, "no_host", "No such host.")
		}
		httpx.Fail(w, err)
		return
	}
	s.hosts.Rename(h.ID, name)
	s.act.Add(activity.Entry{Who: "admin", Type: "hosts", Action: "Renamed host", Result: "ok", Target: name, Host: name,
		IP: clientip.String(clientip.From(r.Context()).IP), Detail: "From " + old + "."})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRevokeHost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	h, ok := s.hosts.Get(id)
	if !ok {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_host", "No such host."))
		return
	}
	if h.Remote == nil {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "local", "This machine's built-in agent can't be revoked."))
		return
	}
	var req passwordBody
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	if err := s.auth.ConfirmPassword(s.client(r), req.Password); err != nil {
		httpx.Fail(w, err)
		return
	}
	rec, err := s.revokeHost(id)
	if err != nil {
		if errors.Is(err, hosts.ErrNoHost) {
			err = httpx.Errorf(http.StatusNotFound, "no_host", "No such host.")
		}
		httpx.Fail(w, err)
		return
	}
	s.act.Add(activity.Entry{Who: "admin", Type: "hosts", Action: "Revoked host", Result: "ok", Target: rec.Name, Host: rec.Name,
		IP: clientip.String(clientip.From(r.Context()).IP)})
	w.WriteHeader(http.StatusNoContent)
}

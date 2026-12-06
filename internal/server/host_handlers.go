package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"docklet/internal/agent"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/version"
)

func (s *Server) hostRoutes() {
	s.mux.Handle("GET /api/hosts", s.authed(s.handleHosts))
	s.mux.Handle("/api/hosts/{host}/{rest...}", s.authed(s.handleHostProxy))
}

// HostView is one entry of GET /api/hosts.
type HostView struct {
	ID     string       `json:"id"`
	Name   string       `json:"name"`
	Local  bool         `json:"local"`
	Status agent.Status `json:"status"`
	// State is local for the built-in agent; online, reconnecting or offline for a
	// remote one.
	State           string     `json:"state"`
	ConnectedAt     *time.Time `json:"connectedAt,omitempty"`
	LastSeen        *time.Time `json:"lastSeen,omitempty"`
	LatencyMs       *float64   `json:"latencyMs,omitempty"`
	JoinedAt        *time.Time `json:"joinedAt,omitempty"`
	UpdateAvailable bool       `json:"updateAvailable,omitempty"`
}

func (s *Server) handleHosts(w http.ResponseWriter, r *http.Request) {
	list := s.hosts.List()
	out := make([]HostView, len(list))
	now := s.now()
	var wg sync.WaitGroup
	for i, h := range list {
		out[i] = HostView{ID: h.ID, Name: h.Name, Local: h.Local, State: hosts.StateLocal}
		if h.Remote != nil {
			s.remoteView(&out[i], h, now)
			if out[i].State != hosts.StateOnline {
				continue
			}
		}
		wg.Add(1)
		go func(v *HostView, h *hosts.Host) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			defer cancel()
			var st agent.Status
			if err := h.GetJSON(ctx, "/status", &st); err != nil {
				if v.Status.AgentVersion == "" { // nothing kept from earlier either
					v.Status.Error = err.Error()
				}
				if h.Local {
					v.Name = s.names.Name(h.ID)
				}
				return
			}
			v.Status = st
			if h.Local && st.Name != "" {
				s.names.Saw(h.ID, st.Name)
				v.Name = s.names.Name(h.ID)
			}
		}(&out[i], h)
	}
	wg.Wait()
	for i := range out {
		if !out[i].Local {
			out[i].UpdateAvailable = hosts.VersionLess(out[i].Status.AgentVersion, version.Version)
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// remoteView fills in a remote host's connection, and its last known status.
func (s *Server) remoteView(v *HostView, h *hosts.Host, now time.Time) {
	info := h.Remote.Info(now)
	v.State = info.State
	if !info.ConnectedAt.IsZero() {
		v.ConnectedAt = &info.ConnectedAt
	}
	if !info.LastSeen.IsZero() {
		v.LastSeen = &info.LastSeen
	}
	if info.Latency > 0 {
		ms := float64(info.Latency.Microseconds()) / 1000
		v.LatencyMs = &ms
	}
	if info.Status != nil {
		json.Unmarshal(info.Status, &v.Status)
	}
	if s.hostStore != nil {
		if rec, ok := s.hostStore.Host(h.ID); ok {
			v.JoinedAt = &rec.JoinedAt
			if info.Status == nil { // nothing heard since the panel started
				v.Status.AgentVersion, v.Status.DockerVersion = rec.AgentVersion, rec.DockerVersion
			}
		}
	}
	if info.AgentVersion != "" {
		v.Status.AgentVersion = info.AgentVersion
	}
	if v.State != hosts.StateOnline {
		v.Status.Reachable = false
	}
}

// handleHostProxy forwards /api/hosts/{host}/<path> to that host's agent as /<path>.
// The same code path serves the built-in agent and (later) remote agents.
func (s *Server) handleHostProxy(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hosts.Get(r.PathValue("host"))
	if !ok {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_host", "No such host."))
		return
	}
	prefix := "/api/hosts/" + h.ID
	w = &agentCSP{ResponseWriter: w}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(&url.URL{Scheme: "http", Host: "agent"})
			pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, prefix)
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Del("Cookie")
		},
		Transport:     h.Transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return
			}
			httpx.Fail(w, &httpx.Error{Status: http.StatusBadGateway, Code: "agent_unreachable", Message: "Can't reach this host's agent: " + err.Error()})
		},
	}
	if s.act != nil {
		if ch := s.hostChange(r, h); ch != nil {
			s.proxyChange(w, r, h, ch, rp)
			return
		}
	}
	rp.ServeHTTP(w, r)
}

// FileTarget names a path for the activity log: "files:/www/index.html",
// "volume pg_data:/conf", "container 4f2a1c9e0b3d:/etc/nginx".
func FileTarget(t, p string) string {
	kind, name, _ := strings.Cut(t, ":")
	switch kind {
	case "vol":
		return "volume " + name + ":" + p
	case "ctr":
		if len(name) > 12 {
			name = name[:12]
		}
		return "container " + name + ":" + p
	}
	return name + ":" + p
}

func fileDetail(r *http.Request) string {
	q := r.URL.Query()
	switch r.PathValue("rest") {
	case "fs/rename":
		return "To " + q.Get("name") + "."
	case "fs/chmod":
		var parts []string
		if m := q.Get("mode"); m != "" {
			parts = append(parts, "mode "+m)
		}
		if u := q.Get("uid"); u != "" {
			parts = append(parts, "owner "+u)
		}
		if g := q.Get("gid"); g != "" {
			parts = append(parts, "group "+g)
		}
		d := strings.Join(parts, ", ")
		if q.Get("recursive") == "1" {
			d += ", including everything inside"
		}
		if d != "" {
			d = strings.ToUpper(d[:1]) + d[1:] + "."
		}
		return d
	}
	return ""
}

// agentCSP lets the agent's security headers replace the panel's own (the proxy
// adds them after securityHeaders set them): downloads and previews carry a
// stricter Content-Security-Policy (a sandbox), and PDFs one their viewer accepts.
// Otherwise the browser would enforce both, and the rest would be sent twice.
type agentCSP struct {
	http.ResponseWriter
	wrote bool
}

func (w *agentCSP) WriteHeader(code int) {
	if !w.wrote {
		w.wrote = true
		for _, k := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy", "Cross-Origin-Opener-Policy"} {
			if v := w.Header().Values(k); len(v) > 1 {
				w.Header().Set(k, v[len(v)-1])
			}
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *agentCSP) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach Flush on the real writer.
func (w *agentCSP) Unwrap() http.ResponseWriter { return w.ResponseWriter }

package server

import (
	"context"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"docklet/internal/agent"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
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
}

func (s *Server) handleHosts(w http.ResponseWriter, r *http.Request) {
	list := s.hosts.List()
	out := make([]HostView, len(list))
	var wg sync.WaitGroup
	for i, h := range list {
		out[i] = HostView{ID: h.ID, Name: h.Name, Local: h.Local}
		wg.Add(1)
		go func(v *HostView, h *hosts.Host) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			defer cancel()
			if err := h.GetJSON(ctx, "/status", &v.Status); err != nil {
				v.Status.Error = err.Error()
			}
			if v.Status.Name != "" {
				v.Name = v.Status.Name
			}
		}(&out[i], h)
	}
	wg.Wait()
	httpx.JSON(w, http.StatusOK, out)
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
	rp.ServeHTTP(w, r)
}

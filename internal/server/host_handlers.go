package server

import (
	"context"
	"docklet/internal/activity"
	"docklet/internal/clientip"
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
	action, logged := fileChanges[r.Method+" "+r.PathValue("rest")]
	upload := strings.HasPrefix(r.PathValue("rest"), "fs/upload") && (r.Method == http.MethodPost || r.Method == http.MethodPatch)
	if upload {
		action, logged = "Uploaded file", true
	}
	if !logged || s.act == nil {
		rp.ServeHTTP(w, r)
		return
	}
	sw := &statusWriter{ResponseWriter: w}
	rp.ServeHTTP(sw, r)
	q := r.URL.Query()
	t, p := q.Get("t"), q.Get("path")
	if upload { // only the request that finishes an upload names it
		t, p = sw.Header().Get(agent.HeaderUploadedT), sw.Header().Get(agent.HeaderUploadedPath)
		if p == "" {
			return
		}
	}
	if sw.status >= 200 && sw.status < 300 {
		s.act.Add(activity.Entry{Who: "admin", Type: "files", Host: h.ID, Action: action, Result: "ok",
			Target: FileTarget(t, p), IP: clientip.String(clientip.From(r.Context()).IP), Detail: fileDetail(r)})
	}
}

// fileChanges are the single Files operations the agent serves directly, and what
// the activity log calls them. Longer ones run as jobs (file_jobs.go).
var fileChanges = map[string]string{
	"PUT fs/write":    "Saved file",
	"POST fs/mkdir":   "Created folder",
	"POST fs/newfile": "Created file",
	"POST fs/rename":  "Renamed",
	"POST fs/chmod":   "Changed permissions",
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

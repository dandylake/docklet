// Package server is Docklet's HTTP front: the API, the SSE stream and the embedded UI.
package server

import (
	"io/fs"
	"log/slog"
	"net/http"

	"docklet/internal/clientip"
	"docklet/internal/config"
	"docklet/internal/httpx"
	"docklet/internal/version"
)

// Server holds the panel's dependencies.
type Server struct {
	cfg *config.Config
	log *slog.Logger
	ip  *clientip.Resolver
	ui  fs.FS
	mux *http.ServeMux
}

// Options are the dependencies New needs.
type Options struct {
	Config *config.Config
	Log    *slog.Logger
	UI     fs.FS
}

// New builds the server and its routes.
func New(o Options) *Server {
	s := &Server{
		cfg: o.Config,
		log: o.Log,
		ip:  clientip.New(o.Config.TrustedProxies),
		ui:  o.UI,
		mux: http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version.Version})
	})
	s.mux.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "not_found", "No such API endpoint."))
	}))
	s.mux.Handle("/", staticHandler(s.ui))
}

// Handler returns the full middleware chain.
func (s *Server) Handler() http.Handler {
	var h http.Handler = s.mux
	h = securityHeaders(h)
	h = logRequests(s.log)(h)
	h = s.ip.Middleware(h)
	h = recoverPanics(s.log)(h)
	return h
}

package server

import (
	"net/http"

	"docklet/internal/httpx"
	"docklet/internal/stream"
)

func (s *Server) streamRoutes() {
	s.mux.Handle("GET /api/stream", s.authed(s.handleStream))
	s.mux.Handle("POST /api/stream/subscriptions", s.authed(s.handleSubscriptions))
}

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request) {
	se := sessionFrom(r.Context())
	cookie := cookieValue(r, cookieSession)
	c := s.client(r)
	alive := func() bool {
		_, err := s.auth.Authenticate(cookie, c)
		return err == nil
	}
	s.hub.Serve(w, r, se.ID, alive)
}

func (s *Server) handleSubscriptions(w http.ResponseWriter, r *http.Request) {
	var sub stream.Subscription
	if err := httpx.Decode(r, &sub); err != nil {
		httpx.Fail(w, err)
		return
	}
	if err := s.hub.Subscribe(sessionFrom(r.Context()).ID, sub); err != nil {
		httpx.Fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

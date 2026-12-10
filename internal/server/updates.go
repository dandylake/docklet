package server

import (
	"net/http"

	"docklet/internal/httpx"
	"docklet/internal/updates"
)

func (s *Server) updateRoutes() {
	s.mux.Handle("GET /api/updates", s.authed(s.handleUpdates))
	s.mux.Handle("POST /api/updates", s.authed(s.handleCheckUpdates))
	s.dockletUpdateRoutes()
}

func (s *Server) updateStatus() updates.Status {
	if s.updates == nil {
		return updates.Status{State: updates.Unchecked}
	}
	return s.updates.Status()
}

func (s *Server) handleUpdates(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, s.updateStatus())
}

// handleCheckUpdates is Check now: it asks GitHub even when the daily check is off,
// since pressing it is asking.
func (s *Server) handleCheckUpdates(w http.ResponseWriter, r *http.Request) {
	if s.updates == nil {
		httpx.JSON(w, http.StatusOK, s.updateStatus())
		return
	}
	httpx.JSON(w, http.StatusOK, s.updates.Check(r.Context()))
}

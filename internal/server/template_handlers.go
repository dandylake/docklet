package server

// Compose templates: reusable Compose files with values to fill in, kept on the
// panel and deployed to any host from the Run page.

import (
	"errors"
	"net/http"

	"docklet/internal/activity"
	"docklet/internal/httpx"
	"docklet/internal/run"
	"docklet/internal/templates"
)

func (s *Server) templateRoutes() {
	s.mux.Handle("GET /api/templates", s.authed(s.handleTemplates))
	s.mux.Handle("GET /api/templates/{id}", s.authed(s.handleTemplate))
	s.mux.Handle("POST /api/templates", s.authed(s.handleCreateTemplate))
	s.mux.Handle("POST /api/templates/detect", s.authed(s.handleDetectTemplate))
	s.mux.Handle("POST /api/templates/{id}/duplicate", s.authed(s.handleDuplicateTemplate))
	s.mux.Handle("DELETE /api/templates/{id}", s.authed(s.handleDeleteTemplate))
}

func (s *Server) handleTemplates(w http.ResponseWriter, r *http.Request) {
	list, err := s.templates.List()
	if err != nil {
		httpx.Fail(w, templateErr(err))
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"templates": list, "dir": s.templates.Dir()})
}

func (s *Server) handleTemplate(w http.ResponseWriter, r *http.Request) {
	t, err := s.templates.Get(r.PathValue("id"))
	if err != nil {
		httpx.Fail(w, templateErr(err))
		return
	}
	httpx.JSON(w, http.StatusOK, t)
}

// handleDetectTemplate suggests the values in a Compose file to turn into fill-ins.
func (s *Server) handleDetectTemplate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		YAML string `json:"yaml"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"candidates": nonNil(templates.Detect(req.YAML)),
		"services": nonNil(templates.Services(req.YAML)), "vars": nonNil(templates.Names(req.YAML))})
}

// handleCreateTemplate saves a Compose file as a template, with the chosen
// values turned into fill-ins.
func (s *Server) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string             `json:"name"`
		Description string             `json:"description"`
		YAML        string             `json:"yaml"`
		FillIns     []templates.Choice `json:"fillIns"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	y, meta, err := templates.Apply(req.YAML, req.FillIns)
	if err != nil {
		httpx.Fail(w, templateErr(err))
		return
	}
	t, err := s.templates.Create(req.Name, req.Description, y, meta)
	if err != nil {
		httpx.Fail(w, templateErr(err))
		return
	}
	s.templateActivity(r, "Saved template", t)
	httpx.JSON(w, http.StatusCreated, t)
}

func (s *Server) handleDuplicateTemplate(w http.ResponseWriter, r *http.Request) {
	t, err := s.templates.Duplicate(r.PathValue("id"))
	if err != nil {
		httpx.Fail(w, templateErr(err))
		return
	}
	s.templateActivity(r, "Saved template", t)
	httpx.JSON(w, http.StatusCreated, t)
}

func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	t, err := s.templates.Delete(r.PathValue("id"))
	if err != nil {
		httpx.Fail(w, templateErr(err))
		return
	}
	s.templateActivity(r, "Deleted template", t)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) templateActivity(r *http.Request, action string, t templates.Template) {
	if s.act == nil {
		return
	}
	s.act.Add(activity.Entry{Who: "admin", Type: "settings", Action: action, Result: "ok", Target: t.Name,
		Host: activity.PanelHost, IP: requestIP(r)})
}

func templateErr(err error) error {
	var re *run.Error
	switch {
	case errors.Is(err, templates.ErrNotFound):
		return httpx.Errorf(http.StatusNotFound, "no_template", "That template doesn't exist. It may have been deleted.")
	case errors.As(err, &re):
		return httpx.Errorf(http.StatusBadRequest, "invalid_template", re.Msg)
	}
	return httpx.Errorf(http.StatusInternalServerError, "template_failed", "Couldn't use the templates folder: "+err.Error())
}

// nonNil keeps an empty list a JSON [] rather than null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

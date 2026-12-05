package server

import (
	"errors"
	"net/http"
	"strings"
	"unicode"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/hostmetrics"
	"docklet/internal/httpx"
	"docklet/internal/settings"
)

func (s *Server) settingsRoutes() {
	s.mux.Handle("GET /api/settings", s.authed(s.handleGetSettings))
	s.mux.Handle("PUT /api/settings", s.authed(s.handlePutSettings))
}

// Storage is the History and storage section: facts, not settings.
type Storage struct {
	MetricsHours int            `json:"metricsHours"`
	Events       int            `json:"events"`
	Activity     activity.Facts `json:"activity"`
}

// SettingsAnswer is GET /api/settings.
type SettingsAnswer struct {
	Settings settings.Settings `json:"settings"`
	// DefaultDisplayName is what an empty display name means: Docker's host name.
	DefaultDisplayName string `json:"defaultDisplayName"`
	// Fixed names the environment variable that sets a field, by field.
	Fixed   map[string]string `json:"fixed"`
	Storage Storage           `json:"storage"`
}

// currentSettings are the stored settings with the environment's fixed values in place.
func (s *Server) currentSettings() settings.Settings {
	cur := settings.Defaults()
	if s.settings != nil {
		cur = s.settings.Get()
	}
	if s.cfg.MaxEditMBSet {
		cur.MaxEditMB = s.cfg.MaxEditMB
	}
	return cur
}

// displayName is the name in the tab title and on the sign-in page.
func (s *Server) displayName() string {
	if n := s.currentSettings().DisplayName; n != "" {
		return n
	}
	return s.hostName()
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	a := SettingsAnswer{
		Settings:           s.currentSettings(),
		DefaultDisplayName: s.hostName(),
		Fixed:              map[string]string{},
		Storage: Storage{
			MetricsHours: int(hostmetrics.CoarseKeep / 60),
			Events:       agent.EventLogKeep,
		},
	}
	if s.cfg.MaxEditMBSet {
		a.Fixed["maxEditMB"] = "DOCKLET_MAX_EDIT_MB"
	}
	if s.act != nil {
		a.Storage.Activity = s.act.Facts()
	}
	httpx.JSON(w, http.StatusOK, a)
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	if s.settings == nil {
		httpx.Fail(w, httpx.Errorf(http.StatusServiceUnavailable, "no_settings", "Settings aren't available."))
		return
	}
	var next settings.Settings
	if err := httpx.Decode(r, &next); err != nil {
		httpx.Fail(w, err)
		return
	}
	if s.cfg.MaxEditMBSet { // fixed by the environment: keep what's stored
		next.MaxEditMB = s.settings.Get().MaxEditMB
	}
	changed, err := s.settings.Put(next)
	var fe *settings.Error
	if errors.As(err, &fe) {
		e := httpx.Errorf(http.StatusBadRequest, "invalid_setting", fe.Reason)
		e.Field = fe.Field
		httpx.Fail(w, e)
		return
	}
	if err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusInternalServerError, "save_failed", "Couldn't save the settings: "+err.Error()))
		return
	}
	if len(changed) > 0 {
		s.act.Add(activity.Entry{Who: "admin", Type: "settings", Action: "Changed settings", Result: "ok", Host: activity.PanelHost,
			IP: requestIP(r), Detail: fieldList(changed)})
	}
	s.handleGetSettings(w, r)
}

// fieldList reads as one phrase: "Display name, public URL, time zone".
func fieldList(labels []string) string {
	out := make([]string, len(labels))
	for i, l := range labels {
		if i > 0 && len(l) > 1 && unicode.IsUpper(rune(l[0])) && unicode.IsLower(rune(l[1])) {
			l = strings.ToLower(l[:1]) + l[1:]
		}
		out[i] = l
	}
	return strings.Join(out, ", ")
}

package server

import (
	"net/http"
	"slices"
	"strings"

	"docklet/internal/activity"
	"docklet/internal/alerts"
	"docklet/internal/httpx"
)

func (s *Server) channelRoutes() {
	s.mux.Handle("PUT /api/alerts/channels/{kind}", s.authed(s.handleSetChannel))
	s.mux.Handle("DELETE /api/alerts/channels/{kind}", s.authed(s.handleRemoveChannel))
	s.mux.Handle("POST /api/alerts/channels/{kind}/test", s.authed(s.handleTestChannel))
}

// ChannelView is a channel as its card and form show it: never the secret.
type ChannelView struct {
	Kind      string            `json:"kind"`
	Summary   string            `json:"summary"`
	Settings  map[string]string `json:"settings"`
	HasSecret bool              `json:"hasSecret"`
}

func (s *Server) channelViews() map[string]ChannelView {
	out := map[string]ChannelView{}
	for kind := range s.alertStore.Channels() {
		ch, _, _ := s.alertStore.Channel(kind)
		out[kind] = ChannelView{Kind: kind, Summary: alerts.Summary(ch), Settings: ch.Settings, HasSecret: ch.Secret != ""}
	}
	return out
}

// absURL makes a link absolute with Settings › General's public URL.
func (s *Server) absURL(path string) string {
	if s.settings == nil {
		return ""
	}
	base := strings.TrimRight(s.settings.Get().PublicURL, "/")
	if base == "" {
		return ""
	}
	return base + path
}

// channelFrom reads a channel from a request, keeping the saved secret when the
// form leaves it empty.
func (s *Server) channelFrom(w http.ResponseWriter, r *http.Request) (alerts.Channel, bool) {
	kind := r.PathValue("kind")
	if !slices.Contains(alerts.ChannelKinds, kind) {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_channel", "There's no channel called "+kind+"."))
		return alerts.Channel{}, false
	}
	var req struct {
		Settings map[string]string `json:"settings"`
		Secret   string            `json:"secret"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return alerts.Channel{}, false
	}
	ch := alerts.Channel{Kind: kind, Settings: map[string]string{}, Secret: strings.TrimSpace(req.Secret)}
	for k, v := range req.Settings {
		ch.Settings[k] = strings.TrimSpace(v)
	}
	if err := alerts.CheckChannel(ch); err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", err.Error()))
		return ch, false
	}
	if ch.Secret == "" {
		if saved, ok, _ := s.alertStore.Channel(kind); ok {
			ch.Secret = saved.Secret
		}
	}
	if kind == alerts.Discord && ch.Secret == "" {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Paste the channel's webhook URL from Discord."))
		return ch, false
	}
	return ch, true
}

func (s *Server) handleSetChannel(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.channelFrom(w, r)
	if !ok {
		return
	}
	if err := s.alertStore.SetChannel(ch); err != nil {
		httpx.Fail(w, err)
		return
	}
	s.act.Add(activity.Entry{Who: "admin", Type: "settings", Action: "Set up alert channel", Result: "ok", Target: alerts.DestNames[ch.Kind], IP: requestIP(r)})
	s.publishAlertsChanged()
	httpx.JSON(w, http.StatusOK, s.alertsView(r))
}

func (s *Server) handleRemoveChannel(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if err := s.alertStore.RemoveChannel(kind); err != nil {
		httpx.Fail(w, err)
		return
	}
	s.act.Add(activity.Entry{Who: "admin", Type: "settings", Action: "Removed alert channel", Result: "ok", Target: alerts.DestNames[kind], IP: requestIP(r)})
	s.publishAlertsChanged()
	httpx.JSON(w, http.StatusOK, s.alertsView(r))
}

// testMessage is what Send test sends.
func (s *Server) testMessage() alerts.Message {
	return alerts.Message{Title: "Test from Docklet", Body: "Alerts from " + s.hostLabelOr() + " will arrive like this.", URL: "/settings/notifications", Priority: alerts.Normal}
}

func (s *Server) hostLabelOr() string {
	if s.settings != nil {
		if n := s.settings.Get().DisplayName; n != "" {
			return n
		}
	}
	if s.hostLabel != nil {
		if n := s.hostLabel(); n != "" {
			return n
		}
	}
	return "Docklet"
}

// handleTestChannel sends a test through the channel as the form has it, saved or not.
func (s *Server) handleTestChannel(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.channelFrom(w, r)
	if !ok {
		return
	}
	if err := alerts.SendChannel(r.Context(), ch, s.testMessage(), s.absURL); err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusBadGateway, "not_sent", "Not sent: "+err.Error()))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

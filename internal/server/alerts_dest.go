package server

import "net/http"

// DeviceView is a push device as the settings page shows it.
type DeviceView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
	This   bool   `json:"this"` // the browser asking
}

// PushState says whether push can work from here.
type PushState struct {
	Key    string `json:"key,omitempty"` // the VAPID public key
	Reason string `json:"reason,omitempty"`
}

func (s *Server) channelRoutes()                           {}
func (s *Server) pushRoutes()                              {}
func (s *Server) deviceViews(r *http.Request) []DeviceView { return []DeviceView{} }
func (s *Server) pushState(r *http.Request) PushState {
	return PushState{Reason: "Push isn't built yet."}
}

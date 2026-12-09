package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"docklet/internal/activity"
	"docklet/internal/alerts"
	"docklet/internal/alerts/webpush"
	"docklet/internal/httpx"
)

func (s *Server) pushRoutes() {
	s.mux.Handle("GET /api/push/key", s.authed(s.handlePushKey))
	s.mux.Handle("POST /api/push/devices", s.authed(s.handleAddDevice))
	s.mux.Handle("DELETE /api/push/devices/{id}", s.authed(s.handleRemoveDevice))
	s.mux.Handle("POST /api/push/devices/{id}/test", s.authed(s.handleTestDevice))
}

// DeviceView is a push device as the settings page shows it.
type DeviceView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`   // iPhone, Android, MacBook, Chrome on Windows
	Detail   string `json:"detail"` // Docklet app on the Home Screen · iOS 18
	Endpoint string `json:"endpoint"`
	Added    int64  `json:"added"`
	LastSent int64  `json:"lastSent,omitempty"`
}

// PushState is the panel's side of push: its public key.
type PushState struct {
	Key string `json:"key,omitempty"`
}

type pushKeys struct {
	once sync.Once
	keys *webpush.Keys
	err  error
}

// vapid loads the panel's push keys, making them the first time.
func (s *Server) vapid() (*webpush.Keys, error) {
	s.push.once.Do(func() {
		st := s.alertStore
		if sealed := st.VAPID(); sealed != "" {
			priv := sealed
			if st.Open != nil {
				priv, s.push.err = st.Open(sealed)
				if s.push.err != nil {
					return
				}
			}
			s.push.keys, s.push.err = webpush.ParseKeys(priv)
			return
		}
		k, err := webpush.NewKeys()
		if err != nil {
			s.push.err = err
			return
		}
		sealed := k.Private
		if st.Seal != nil {
			if sealed, err = st.Seal(k.Private); err != nil {
				s.push.err = err
				return
			}
		}
		s.push.keys, s.push.err = k, st.SetVAPID(sealed)
	})
	return s.push.keys, s.push.err
}

func (s *Server) pushState(r *http.Request) PushState {
	k, err := s.vapid()
	if err != nil {
		return PushState{}
	}
	return PushState{Key: k.Public}
}

func (s *Server) deviceViews(r *http.Request) []DeviceView {
	out := []DeviceView{}
	for _, d := range s.alertStore.Devices() {
		out = append(out, DeviceView{ID: d.ID, Name: d.Name, Detail: d.Detail, Endpoint: d.Endpoint, Added: d.Added, LastSent: d.LastSent})
	}
	return out
}

func (s *Server) handlePushKey(w http.ResponseWriter, r *http.Request) {
	k, err := s.vapid()
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"key": k.Public})
}

var (
	reIOS     = regexp.MustCompile(`OS (\d+)[_\d]* like Mac OS X`)
	reAndroid = regexp.MustCompile(`Android (\d+)`)
)

// deviceName names a browser for the device list: phones by what they are, other
// browsers by browser and system.
func deviceName(ua string, standalone bool) (name, detail string) {
	app := ""
	if standalone {
		app = "Docklet app on the Home Screen · "
	}
	switch {
	case strings.Contains(ua, "iPhone"):
		name, detail = "iPhone", app+"iOS"
		if m := reIOS.FindStringSubmatch(ua); m != nil {
			detail += " " + m[1]
		}
	case strings.Contains(ua, "iPad"):
		name, detail = "iPad", app+"iPadOS"
		if m := reIOS.FindStringSubmatch(ua); m != nil {
			detail += " " + m[1]
		}
	case strings.Contains(ua, "Android"):
		name, detail = "Android", app+"Android"
		if m := reAndroid.FindStringSubmatch(ua); m != nil {
			detail += " " + m[1]
		}
	default:
		d := strings.SplitN(authDescribe(ua), " on ", 2)
		browser := strings.Fields(d[0])[0]
		name = browser + " on " + d[1]
		detail = strings.TrimSuffix(app, " · ")
	}
	return name, strings.TrimSuffix(detail, " · ")
}

func (s *Server) handleAddDevice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Endpoint   string `json:"endpoint"`
		Keys       struct{ P256dh, Auth string }
		Standalone bool `json:"standalone"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	if !strings.HasPrefix(req.Endpoint, "https://") || req.Keys.P256dh == "" || req.Keys.Auth == "" {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "That isn't a push subscription."))
		return
	}
	name, detail := deviceName(r.UserAgent(), req.Standalone)
	d := alerts.Device{ID: newID(), Name: name, Detail: detail, Endpoint: req.Endpoint, P256dh: req.Keys.P256dh, Auth: req.Keys.Auth, Added: s.now().UnixMilli()}
	if err := s.alertStore.AddDevice(d); err != nil {
		httpx.Fail(w, err)
		return
	}
	s.act.Add(activity.Entry{Who: "admin", Type: "settings", Action: "Turned on push", Result: "ok", Target: name, IP: requestIP(r)})
	s.publishAlertsChanged()
	httpx.JSON(w, http.StatusOK, s.alertsView(r))
}

func (s *Server) handleRemoveDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	name := id
	for _, d := range s.alertStore.Devices() {
		if d.ID == id {
			name = d.Name
		}
	}
	if err := s.alertStore.RemoveDevice(id); err != nil {
		httpx.Fail(w, err)
		return
	}
	s.act.Add(activity.Entry{Who: "admin", Type: "settings", Action: "Removed push device", Result: "ok", Target: name, IP: requestIP(r)})
	s.publishAlertsChanged()
	httpx.JSON(w, http.StatusOK, s.alertsView(r))
}

func (s *Server) handleTestDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	for _, d := range s.alertStore.Devices() {
		if d.ID == id {
			if err := s.pushTo(r.Context(), d, s.testMessage()); err != nil {
				httpx.Fail(w, httpx.Errorf(http.StatusBadGateway, "not_sent", "Not sent: "+err.Error()))
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_device", "That device isn't getting push any more."))
}

// pushPayload is what the service worker gets.
type pushPayload struct {
	Title    string `json:"title"`
	Body     string `json:"body"`
	URL      string `json:"url"`
	Tag      string `json:"tag,omitempty"`
	Priority string `json:"priority"`
}

var pushUrgency = map[string]webpush.Urgency{alerts.Critical: webpush.High, alerts.Normal: webpush.Normal, alerts.Digest: webpush.Low}

// pushTo sends one device a message, forgetting it when its subscription is gone.
func (s *Server) pushTo(ctx context.Context, d alerts.Device, m alerts.Message) error {
	k, err := s.vapid()
	if err != nil {
		return err
	}
	subject := "https://github.com/dandylake/docklet"
	if s.settings != nil && strings.HasPrefix(s.settings.Get().PublicURL, "https://") {
		subject = s.settings.Get().PublicURL
	}
	c := &webpush.Client{Keys: k, Subject: subject}
	payload, _ := json.Marshal(pushPayload{Title: m.Title, Body: m.Body, URL: m.URL, Tag: m.Tag, Priority: m.Priority})
	ttl := 24 * time.Hour
	if m.Priority == alerts.Critical {
		ttl = time.Hour
	}
	err = c.Send(ctx, webpush.Subscription{Endpoint: d.Endpoint, P256dh: d.P256dh, Auth: d.Auth}, payload, pushUrgency[m.Priority], ttl)
	if errors.Is(err, webpush.ErrGone) {
		_ = s.alertStore.RemoveDevice(d.ID)
		s.publishAlertsChanged()
	}
	if err == nil {
		s.alertStore.TouchDevice(d.ID, s.now().UnixMilli())
	}
	return err
}

// sendPush is the push destination: every device; it worked if any got it.
func (s *Server) sendPush(ctx context.Context, m alerts.Message) error {
	devs := s.alertStore.Devices()
	if len(devs) == 0 {
		return alerts.ErrNowhere
	}
	var last error
	ok := false
	for _, d := range devs {
		if err := s.pushTo(ctx, d, m); err != nil {
			last = err
			continue
		}
		ok = true
	}
	if ok {
		return nil
	}
	return last
}

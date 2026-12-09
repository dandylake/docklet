package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/alerts"
	"docklet/internal/auth"
	"docklet/internal/hostmetrics"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/jobs"
)

// AlertsTopic carries new and changed alerts to Settings › Notifications.
const AlertsTopic = "alerts"

// cookieBrowser marks a browser that has signed in, for New sign-in alerts.
const cookieBrowser = "docklet_browser"

func (s *Server) alertRoutes() {
	if s.alerts == nil {
		return
	}
	s.mux.Handle("GET /api/alerts", s.authed(s.handleAlerts))
	s.mux.Handle("PUT /api/alerts", s.authed(s.handleSetAlerts))
	s.mux.Handle("GET /api/alerts/recent", s.authed(s.handleRecentAlerts))
	s.channelRoutes()
	s.pushRoutes()
}

// AlertRule is a rule as the settings page shows it.
type AlertRule struct {
	alerts.RuleInfo
	alerts.RuleConfig
}

// AlertsView is GET /api/alerts.
type AlertsView struct {
	Rules    []AlertRule            `json:"rules"`
	Quiet    alerts.Quiet           `json:"quiet"`
	Bundle   bool                   `json:"bundle"`
	Remind   bool                   `json:"remind"`
	Zone     string                 `json:"zone"`
	Channels map[string]ChannelView `json:"channels"`
	Devices  []DeviceView           `json:"devices"`
	// Push says whether this panel can send push at all, and why not.
	Push PushState `json:"push"`
}

func (s *Server) alertsView(r *http.Request) AlertsView {
	cfg := s.alertStore.Config()
	v := AlertsView{Quiet: cfg.Quiet, Bundle: cfg.Bundle, Remind: cfg.Remind, Zone: s.zone().String(), Channels: s.channelViews(),
		Devices: s.deviceViews(r), Push: s.pushState(r)}
	if v.Zone == "Local" {
		v.Zone = ""
	}
	for _, info := range alerts.Rules {
		v.Rules = append(v.Rules, AlertRule{RuleInfo: info, RuleConfig: cfg.Rules[info.Key]})
	}
	return v
}

func (s *Server) handleAlerts(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, s.alertsView(r))
}

func (s *Server) handleSetAlerts(w http.ResponseWriter, r *http.Request) {
	cfg := s.alertStore.Config()
	if err := httpx.Decode(r, &cfg); err != nil {
		httpx.Fail(w, err)
		return
	}
	if err := s.alertStore.SetConfig(cfg); err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", err.Error()))
		return
	}
	s.act.Add(activity.Entry{Who: "admin", Type: "settings", Action: "Changed alert settings", Result: "ok", IP: requestIP(r)})
	s.publishAlertsChanged()
	httpx.JSON(w, http.StatusOK, s.alertsView(r))
}

func (s *Server) handleRecentAlerts(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, s.alerts.Recent())
}

func (s *Server) publishAlertsChanged() {
	if s.hub != nil {
		s.hub.Publish(AlertsTopic, "changed", nil)
	}
}

// onAlert tells the settings page and writes the activity log.
func (s *Server) onAlert(a alerts.Alert) {
	if s.hub != nil {
		s.hub.Publish(AlertsTopic, "alert", a)
	}
	if a.Held == "bundled" {
		return // it's logged when the bundle goes
	}
	where := strings.Join(a.Sent, " · ")
	action, result := "Sent alert", "ok"
	switch {
	case a.Held != "":
		action, where = "Held alert", a.Held
	case len(a.Failed) > 0:
		action, result = "Alert not sent", "failed"
		where = "failed: " + strings.Join(a.Failed, ", ")
	case where == "":
		action, where = "Alert with nowhere to go", "no push device or channel"
	}
	s.act.Add(activity.Entry{Who: "system", Type: "alerts", Host: a.HostName, Action: action, Result: result, Target: a.Title, Detail: where})
}

// ---- where alerts come from ----

// WireAlerts connects the engine to what the panel sees. Call it once, before Run.
func (s *Server) WireAlerts(ctx context.Context) {
	if s.alerts == nil {
		return
	}
	s.alerts.Zone = s.zone
	s.alerts.OnAlert = s.onAlert
	s.alerts.Still = s.stillTrue
	s.onUpdatesFound = func(host string, n int) {
		if n == 0 {
			return
		}
		name := s.names.Name(host)
		s.alerts.Raise(alerts.Event{Rule: alerts.Updates, Host: host, HostName: name, Key: "updates/" + host + "/" + s.now().Format("2006-01-02"),
			Title: plural(n, "image update") + " on " + name, Body: "Found by the daily check. Open Image updates to see what changes.",
			URL: "/images/updates?host=" + url.QueryEscape(host)})
	}
	s.alerts.Register("push", s.sendPush)
	for _, kind := range alerts.ChannelKinds {
		s.alerts.Register(kind, func(ctx context.Context, m alerts.Message) error {
			ch, ok, err := s.alertStore.Channel(kind)
			if err != nil || !ok {
				return fmt.Errorf("%s isn't set up", kind)
			}
			return alerts.SendChannel(ctx, ch, m, s.absURL)
		})
	}
	go s.watchDisks(ctx)
}

func containerURL(host, name, tab string) string {
	u := "/containers/" + url.PathEscape(name)
	if tab != "" {
		u += "/" + tab
	}
	return u + "?host=" + url.QueryEscape(host)
}

// noticeAlert raises (or clears) the alert a container notice stands for.
func (s *Server) noticeAlert(h *hosts.Host, an agent.Notice) {
	if s.alerts == nil || an.Name == "" {
		return
	}
	name := s.names.Name(h.ID)
	body := name
	if an.Body != "" {
		body += " · " + an.Body
	}
	key := func(rule string) string { return rule + "/" + h.ID + "/" + an.Name }
	ev := alerts.Event{Host: h.ID, HostName: name, Body: body}
	switch an.Kind {
	case "crashloop":
		ev.Rule, ev.Key, ev.Title, ev.URL = alerts.CrashLoop, key(alerts.CrashLoop), an.Name+" is crash-looping", containerURL(h.ID, an.Name, "logs")
	case "oom":
		ev.Rule, ev.Key, ev.Title, ev.URL = alerts.OOM, key(alerts.OOM), an.Name+" ran out of memory", containerURL(h.ID, an.Name, "logs")
	case "unhealthy":
		ev.Rule, ev.Key, ev.Title, ev.URL = alerts.Unhealthy, key(alerts.Unhealthy), an.Name+" unhealthy for 2 min", containerURL(h.ID, an.Name, "")
	case "exited", "killed":
		ev.Rule, ev.Key, ev.Title, ev.URL = alerts.Stopped, key(alerts.Stopped)+"/"+fmt.Sprint(an.At), an.Name+" stopped unexpectedly", containerURL(h.ID, an.Name, "logs")
	case "healthy":
		s.alerts.Clear(key(alerts.Unhealthy), nil)
		return
	default:
		return
	}
	s.alerts.Raise(ev)
}

// hostStateAlert raises Host offline when a remote host stops answering, and sends
// the recovery when it's back.
func (s *Server) hostStateAlert(h *hosts.Host, state string) {
	if s.alerts == nil {
		return
	}
	key := alerts.HostOffline + "/" + h.ID
	if state == hosts.StateOnline {
		s.offlineSince.Lock()
		since := s.offlineSince.m[h.ID]
		delete(s.offlineSince.m, h.ID)
		s.offlineSince.Unlock()
		mins := int(s.now().Sub(since).Minutes())
		s.alerts.Clear(key, &alerts.Event{Title: fmt.Sprintf("%s is back online after %d min", h.Name, max(1, mins)), URL: "/settings/hosts"})
		return
	}
	s.offlineSince.Lock()
	if s.offlineSince.m == nil {
		s.offlineSince.m = map[string]time.Time{}
	}
	if _, ok := s.offlineSince.m[h.ID]; !ok {
		s.offlineSince.m[h.ID] = s.now()
	}
	s.offlineSince.Unlock()
	s.alerts.Raise(alerts.Event{Rule: alerts.HostOffline, Host: h.ID, HostName: h.Name, Key: key, Title: h.Name + " is offline",
		Body: "Its agent stopped answering. Containers keep running; Docklet can't see or change them until it's back.", URL: "/settings/hosts"})
}

type offlineSince struct {
	sync.Mutex
	m map[string]time.Time
}

// watchDisks checks each host's disk every minute for Disk almost full.
func (s *Server) watchDisks(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		for _, h := range s.hosts.List() {
			if h.Remote != nil && !h.Remote.Connected() {
				continue
			}
			pct, free, ok := diskUse(ctx, h)
			if !ok {
				continue
			}
			key := alerts.DiskFull + "/" + h.ID
			if pct < alerts.DiskPercent {
				s.alerts.Clear(key, nil)
				continue
			}
			name := s.names.Name(h.ID)
			s.alerts.Raise(alerts.Event{Rule: alerts.DiskFull, Host: h.ID, HostName: name, Key: key, Title: "Disk almost full on " + name,
				Body: fmt.Sprintf("%d%% used · %s free. Review and prune can free some.", pct, humanBytes(int64(free))), URL: "/?host=" + url.QueryEscape(h.ID)})
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func diskUse(ctx context.Context, h *hosts.Host) (pct int, free uint64, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := h.Get(ctx, "/metrics?range=15m")
	if err != nil {
		return 0, 0, false
	}
	defer res.Body.Close()
	var sr hostmetrics.Series
	if json.NewDecoder(res.Body).Decode(&sr) != nil || sr.Now == nil || sr.Now.Disk == nil || sr.Now.Disk.Total == 0 {
		return 0, 0, false
	}
	d := sr.Now.Disk
	return int(100 - d.Free*100/d.Total), d.Free, true
}

// stillTrue checks a critical condition before its hourly reminder.
func (s *Server) stillTrue(ev alerts.Event) bool {
	h, ok := s.hosts.Get(ev.Host)
	if !ok {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	switch ev.Rule {
	case alerts.HostOffline:
		return h.Remote != nil && !h.Remote.Connected()
	case alerts.DiskFull:
		pct, _, ok := diskUse(ctx, h)
		return ok && pct >= alerts.DiskPercent
	case alerts.CrashLoop, alerts.OOM:
		name := ev.Key[strings.LastIndexByte(ev.Key, '/')+1:]
		res, err := h.Get(ctx, "/attention")
		if err != nil {
			return true // can't tell: keep reminding
		}
		defer res.Body.Close()
		var list []agent.Issue
		if json.NewDecoder(res.Body).Decode(&list) != nil {
			return true
		}
		for _, it := range list {
			if it.Name == name && (it.Kind == "crashloop" || it.Kind == "oom") {
				return true
			}
		}
		return false
	}
	return false
}

// JobAlerts wraps a jobs Finished callback so failed jobs raise A job failed.
func (s *Server) JobAlerts(next func(jobs.Job)) func(jobs.Job) {
	return func(j jobs.Job) {
		if next != nil {
			next(j)
		}
		if s.alerts == nil || j.State != jobs.Failed || j.Quiet {
			return
		}
		name := s.names.Name(j.Host)
		body := j.Error
		if name != "" {
			body = name + " · " + body
		}
		s.alerts.Raise(alerts.Event{Rule: alerts.JobFailed, Host: j.Host, HostName: name, Key: "jobfailed/" + j.ID,
			Title: j.Title + " failed", Body: body, URL: "/settings/activity"})
	}
}

// signedIn marks this browser and raises New sign-in when it's one Docklet hasn't
// seen sign in before.
func (s *Server) signedIn(w http.ResponseWriter, r *http.Request) {
	if s.alertStore == nil {
		return
	}
	id := cookieValue(r, cookieBrowser)
	if len(id) != 32 {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		id = hex.EncodeToString(b)
	}
	s.setCookie(w, r, cookieBrowser, id, 400*24*time.Hour)
	isNew, first := s.alertStore.KnowBrowser(id)
	if !isNew || first || s.alerts == nil {
		return
	}
	ua := auth.Describe(r.UserAgent())
	ip := requestIP(r)
	s.alerts.Raise(alerts.Event{Rule: alerts.SignIn, Key: "signin/" + id, Title: "New sign-in from " + ua,
		Body: "From " + ip + ". If it wasn't you, change the password and sign out everywhere.", URL: "/settings/security"})
}

func authDescribe(ua string) string { return auth.Describe(ua) }

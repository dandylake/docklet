package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"docklet/internal/activity"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/imageupdates"
	"docklet/internal/jobs"
)

// UpdatesTopic is the live-stream topic that says a host's image updates changed.
const UpdatesTopic = "updates"

// When the daily check runs, in the panel's time zone.
const updateCheckHour = 4

// How soon after the panel starts it checks every host, so remote agents have
// time to connect first.
const startupCheckDelay = 2 * time.Minute

func (s *Server) imageUpdateRoutes() {
	if s.imgUpdates == nil {
		return
	}
	s.mux.Handle("GET /api/updates/summary", s.authed(s.handleUpdatesSummary))
	s.mux.Handle("GET /api/hosts/{host}/updates/status", s.authed(s.handleImageUpdates))
	s.mux.Handle("POST /api/hosts/{host}/updates/check", s.authed(s.handleUpdateCheckJob))
	s.mux.Handle("POST /api/hosts/{host}/updates/skip", s.authed(s.handleUpdateSkip))
	s.mux.Handle("POST /api/hosts/{host}/updates/unskip", s.authed(s.handleUpdateUnskip))
	s.mux.Handle("GET /api/hosts/{host}/updates/notes", s.authed(s.handleUpdateNotes))
	s.imageUpdateApplyRoutes()
}

// UpdatesView is GET /api/hosts/{host}/updates/status: the store's view plus when the next
// daily check runs and whether a check is running now.
type UpdatesView struct {
	imageupdates.View
	Next     int64 `json:"next"`
	Checking bool  `json:"checking"`
}

func (s *Server) handleImageUpdates(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	_, running := s.jobs.Running(h.ID, "updatecheck")
	httpx.JSON(w, http.StatusOK, UpdatesView{View: s.imgUpdates.View(h.ID), Next: s.nextUpdateCheck(s.now()).UnixMilli(), Checking: running})
}

// handleUpdatesSummary counts updates per host, for the Images page's link.
func (s *Server) handleUpdatesSummary(w http.ResponseWriter, r *http.Request) {
	out := map[string]int{}
	for _, h := range s.hosts.List() {
		out[h.ID] = len(s.imgUpdates.View(h.ID).Updates)
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleUpdateCheckJob(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	httpx.JSON(w, http.StatusAccepted, s.startUpdateCheck(h, requestIP(r)))
}

// startUpdateCheck checks a host's images as a job, or joins the check under way.
func (s *Server) startUpdateCheck(h *hosts.Host, ip string) jobs.Job {
	if j, ok := s.jobs.Running(h.ID, "updatecheck"); ok {
		return j
	}
	who := ip
	j := s.jobs.Start(jobs.Job{Host: h.ID, Kind: "updatecheck", Title: "Checking for image updates", IP: who, Quiet: who == ""},
		func(ctx context.Context, _ jobs.Progress) (jobs.Outcome, error) {
			c, err := checkHost(ctx, h)
			if err != nil {
				_ = s.imgUpdates.SetError(h.ID, err.Error())
				s.publishUpdates(h.ID)
				return jobs.Outcome{}, err
			}
			if err := s.imgUpdates.SetCheck(h.ID, c); err != nil {
				return jobs.Outcome{}, err
			}
			s.publishUpdates(h.ID)
			n := len(s.imgUpdates.View(h.ID).Updates)
			s.updatesFound(h, n)
			msg := "No updates"
			if n > 0 {
				msg = plural(n, "update") + " found"
			}
			return jobs.Outcome{Message: msg}, nil
		})
	s.publishUpdates(h.ID)
	return j
}

// updatesFound is called after a host's check with how many updates it has; the
// alerts' daily digest reads it. Set by the alerts.
func (s *Server) updatesFound(h *hosts.Host, n int) {
	if s.onUpdatesFound != nil {
		s.onUpdatesFound(h.ID, n)
	}
}

func checkHost(ctx context.Context, h *hosts.Host) (*imageupdates.Check, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	res, err := h.Do(ctx, http.MethodPost, "/updates/check", nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var c imageupdates.Check
	if err := json.NewDecoder(res.Body).Decode(&c); err != nil {
		return nil, fmt.Errorf("reading the check: %w", err)
	}
	return &c, nil
}

func (s *Server) publishUpdates(host string) {
	if s.hub != nil {
		s.hub.Publish(UpdatesTopic, "changed", map[string]string{"host": host})
	}
}

// findUpdate is a container's update in the host's last check.
func (s *Server) findUpdate(host, container string) (imageupdates.Update, bool) {
	for _, u := range s.imgUpdates.View(host).Updates {
		if u.Container == container {
			return u, true
		}
	}
	return imageupdates.Update{}, false
}

func (s *Server) handleUpdateSkip(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var req struct{ Container string }
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	u, ok := s.findUpdate(h.ID, req.Container)
	if !ok {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_update", req.Container+" has no update to skip."))
		return
	}
	if err := s.imgUpdates.SkipUpdate(h.ID, u); err != nil {
		httpx.Fail(w, err)
		return
	}
	s.updateActivity(r, h, "Skipped an image version", u.Container, u.Image+" → "+u.Avail, "ok")
	s.publishUpdates(h.ID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleUpdateUnskip(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var req struct{ Image string }
	if err := httpx.Decode(r, &req); err != nil || req.Image == "" {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Which image?"))
		return
	}
	if err := s.imgUpdates.Unskip(h.ID, req.Image); err != nil {
		httpx.Fail(w, err)
		return
	}
	s.updateActivity(r, h, "Undid a skipped version", req.Image, "", "ok")
	s.publishUpdates(h.ID)
	w.WriteHeader(http.StatusNoContent)
}

// ---- release notes ----

// ReleaseNotes are the GitHub release notes for an update, as an excerpt.
type ReleaseNotes struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

var githubRepo = regexp.MustCompile(`^(?:https?://|git@)github\.com[/:]([\w.-]+)/([\w.-]+?)(?:\.git)?/?$`)

type notesCache struct {
	mu sync.Mutex
	m  map[string]*ReleaseNotes // owner/repo@tag → notes, nil when there are none
}

func (s *Server) handleUpdateNotes(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	u, ok := s.findUpdate(h.ID, r.URL.Query().Get("container"))
	if !ok {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_update", "No such update."))
		return
	}
	notes := s.releaseNotes(r.Context(), u.Source, u.ToTag, u.Avail)
	if notes == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	httpx.JSON(w, http.StatusOK, notes)
}

// releaseNotes reads GitHub's release for a version, trying the tag, the version
// label, and each with a "v" in front. Only images whose source label is on GitHub
// have notes.
func (s *Server) releaseNotes(ctx context.Context, source string, tags ...string) *ReleaseNotes {
	m := githubRepo.FindStringSubmatch(strings.TrimSpace(source))
	if m == nil {
		return nil
	}
	repo := m[1] + "/" + m[2]
	var tries []string
	for _, t := range tags {
		if t == "" {
			continue
		}
		tries = append(tries, t)
		if !strings.HasPrefix(t, "v") {
			tries = append(tries, "v"+t)
		}
	}
	for _, t := range tries {
		key := repo + "@" + t
		s.notes.mu.Lock()
		n, seen := s.notes.m[key]
		s.notes.mu.Unlock()
		if !seen {
			n = s.fetchNotes(ctx, repo, t)
			s.notes.mu.Lock()
			if s.notes.m == nil {
				s.notes.m = map[string]*ReleaseNotes{}
			}
			s.notes.m[key] = n
			s.notes.mu.Unlock()
		}
		if n != nil {
			return n
		}
	}
	return nil
}

func (s *Server) fetchNotes(ctx context.Context, repo, tag string) *ReleaseNotes {
	base := "https://api.github.com"
	if s.cfg != nil && s.cfg.GitHubAPI != "" {
		base = strings.TrimSuffix(s.cfg.GitHubAPI, "/")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/repos/"+repo+"/releases/tags/"+url.PathEscape(tag), nil)
	req.Header.Set("User-Agent", "Docklet")
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	var body struct {
		Body    string `json:"body"`
		HTMLURL string `json:"html_url"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body) != nil {
		return nil
	}
	text := notesExcerpt(body.Body)
	if text == "" {
		return nil
	}
	return &ReleaseNotes{Text: text, URL: body.HTMLURL}
}

var (
	mdLink   = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdMarks  = regexp.MustCompile("[*_`]+")
	mdBullet = regexp.MustCompile(`^\s*(?:[-*+]|\d+\.)\s+`)
)

// notesExcerpt is the first paragraph of release notes as plain text, cut at about
// 280 characters: headings, images and HTML comments are left out.
func notesExcerpt(md string) string {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(l)
		switch {
		case t == "" && len(lines) > 0:
			goto done
		case t == "", strings.HasPrefix(t, "#"), strings.HasPrefix(t, "<"), strings.HasPrefix(t, "!["), strings.HasPrefix(t, "---"):
			continue
		}
		t = mdBullet.ReplaceAllString(t, "")
		t = mdLink.ReplaceAllString(t, "$1")
		t = mdMarks.ReplaceAllString(t, "")
		lines = append(lines, t)
	}
done:
	text := strings.Join(lines, " ")
	if r := []rune(text); len(r) > 280 {
		cut := string(r[:280])
		if i := strings.LastIndexByte(cut, ' '); i > 200 {
			cut = cut[:i]
		}
		text = strings.TrimRight(cut, ",.;: ") + "…"
	}
	return text
}

// ---- the daily check ----

// zone is the panel's time zone: Settings › General's, or the server's own.
func (s *Server) zone() *time.Location {
	if s.settings != nil {
		if tz := s.settings.Get().TimeZone; tz != "" {
			if loc, err := time.LoadLocation(tz); err == nil {
				return loc
			}
		}
	}
	return time.Local
}

// nextUpdateCheck is the next 04:00 after t, in the panel's time zone.
func (s *Server) nextUpdateCheck(t time.Time) time.Time {
	t = t.In(s.zone())
	next := time.Date(t.Year(), t.Month(), t.Day(), updateCheckHour, 0, 0, 0, t.Location())
	if !next.After(t) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// RunUpdateChecks checks every host's images each day at 04:00 until ctx ends, and
// once soon after starting: the last check may be from before Docklet itself was
// updated, and would still offer the update just made, or miss what the new version
// knows, such as Docklet's own containers. It also removes kept images whose week
// of Roll back is over.
func (s *Server) RunUpdateChecks(ctx context.Context) {
	if s.imgUpdates == nil {
		return
	}
	t := time.NewTimer(startupCheckDelay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.checkAllHosts()
		s.sweepKeptImages(ctx)
		t.Reset(time.Until(s.nextUpdateCheck(s.now())))
	}
}

func (s *Server) checkAllHosts() {
	for _, h := range s.hosts.List() {
		if h.Remote != nil && !h.Remote.Connected() {
			continue
		}
		s.startUpdateCheck(h, "")
	}
}

// updateActivity writes an image update action to the activity log.
func (s *Server) updateActivity(r *http.Request, h *hosts.Host, action, target, detail, result string) {
	if s.act == nil {
		return
	}
	ip := ""
	if r != nil {
		ip = requestIP(r)
	}
	who := "admin"
	if r == nil {
		who = "system"
	}
	s.act.Add(activityEntryFor(who, "updates", s.names.Name(h.ID), ip, action, target, detail, result))
}

func activityEntryFor(who, typ, host, ip, action, target, detail, result string) activity.Entry {
	return activity.Entry{Who: who, Type: typ, Host: host, IP: ip, Action: action, Target: target, Detail: detail, Result: result}
}

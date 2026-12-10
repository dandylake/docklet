package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/version"
)

// Update Docklet is one button on Settings · General that moves every Docklet
// container to the newest image: each online remote agent in turn, then the panel
// itself, last, since it runs the update. Each agent pulls the image and hands the
// swap to a helper container (see agent/self_update.go); the panel waits for the
// agent to come back over a new link and checks it runs the new image.
//
// The run is kept in the state folder: the panel's own restart ends this process,
// and the new one (or the old one, put back) reads it on start and finishes it.

// DockletUpdate is a run of Update Docklet.
type DockletUpdate struct {
	// State is running, done (every host updated or already current, some maybe
	// skipped) or failed (at least one host wasn't updated).
	State string `json:"state"`
	// Target is the newest release, which agents on an exact release tag move to.
	// Empty when GitHub couldn't be asked: then each image's own tag is pulled again.
	Target     string       `json:"target,omitempty"`
	From       string       `json:"from"` // the panel's version when it started
	StartedAt  time.Time    `json:"startedAt"`
	FinishedAt *time.Time   `json:"finishedAt,omitempty"`
	IP         string       `json:"ip,omitempty"`
	Hosts      []HostUpdate `json:"hosts"`
}

// HostUpdate is one host's part of a run.
type HostUpdate struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Local bool   `json:"local,omitempty"`
	// State is waiting, pulling, restarting, done, current (already the newest
	// image), skipped (offline, or it can't update itself) or failed.
	State   string `json:"state"`
	From    string `json:"from,omitempty"` // image references
	To      string `json:"to,omitempty"`
	Version string `json:"version,omitempty"` // what it runs once it's back
	Message string `json:"message,omitempty"`
	// The image IDs it ran and moves to, to tell whether the new one took.
	OldImage string `json:"oldImage,omitempty"`
	Image    string `json:"image,omitempty"`
}

// How long a host gets to come back once its helper has started (the helper waits up
// to 10 minutes for Docker's health verdict), and how often the panel looks.
var (
	dockletUpdateWait = 12 * time.Minute
	dockletUpdatePoll = 2 * time.Second
	dockletPullWait   = 15 * time.Minute
)

const dockletUpdateFile = "docklet-update.json"

// dockletUpdates holds the current or last run.
type dockletUpdates struct {
	mu  sync.Mutex
	cur *DockletUpdate
}

func (s *Server) dockletUpdateRoutes() {
	s.mux.Handle("GET /api/updates/docklet", s.authed(s.handleDockletUpdate))
	s.mux.Handle("POST /api/updates/docklet", s.authed(s.handleStartDockletUpdate))
}

// dockletUpdateView is GET /api/updates/docklet: the run, and the version this panel
// runs, so a page can tell when the panel came back on a new one.
type dockletUpdateView struct {
	Version string         `json:"version"`
	Run     *DockletUpdate `json:"run"`
}

func (s *Server) handleDockletUpdate(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, dockletUpdateView{Version: version.Version, Run: s.dockletRun()})
}

func (s *Server) handleStartDockletUpdate(w http.ResponseWriter, r *http.Request) {
	s.dupd.mu.Lock()
	if s.dupd.cur != nil && s.dupd.cur.State == "running" {
		s.dupd.mu.Unlock()
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "busy", "Docklet is already updating."))
		return
	}
	run := &DockletUpdate{State: "running", From: version.Version, StartedAt: s.now(), IP: requestIP(r)}
	var local *hosts.Host
	var list []*hosts.Host
	if s.hosts != nil {
		list = s.hosts.List()
	}
	for _, h := range list { // by name; the panel goes last
		if h.Local {
			local = h
			continue
		}
		run.Hosts = append(run.Hosts, HostUpdate{ID: h.ID, Name: h.Name, State: "waiting"})
	}
	if local != nil {
		run.Hosts = append(run.Hosts, HostUpdate{ID: local.ID, Name: local.Name, Local: true, State: "waiting"})
	}
	s.dupd.cur = run
	s.dupd.mu.Unlock()
	s.saveDockletRun()
	go s.runDockletUpdate(context.Background())
	httpx.JSON(w, http.StatusAccepted, dockletUpdateView{Version: version.Version, Run: s.dockletRun()})
}

// dockletRun is a copy of the current run, nil if there's none.
func (s *Server) dockletRun() *DockletUpdate {
	s.dupd.mu.Lock()
	defer s.dupd.mu.Unlock()
	if s.dupd.cur == nil {
		return nil
	}
	c := *s.dupd.cur
	c.Hosts = append([]HostUpdate(nil), c.Hosts...)
	return &c
}

// setHost changes host i's part of the run and saves it.
func (s *Server) setHost(i int, fn func(*HostUpdate)) {
	s.dupd.mu.Lock()
	fn(&s.dupd.cur.Hosts[i])
	s.dupd.mu.Unlock()
	s.saveDockletRun()
}

func (s *Server) dockletRunFile() string {
	if s.cfg == nil || s.cfg.StateDir == "" {
		return ""
	}
	return filepath.Join(s.cfg.StateDir, dockletUpdateFile)
}

func (s *Server) saveDockletRun() {
	file := s.dockletRunFile()
	run := s.dockletRun()
	if file == "" || run == nil {
		return
	}
	b, _ := json.MarshalIndent(run, "", "  ")
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err == nil {
		err = os.Rename(tmp, file)
		if err != nil && s.log != nil {
			s.log.Warn("can't save the Docklet update's progress", "err", err)
		}
	}
}

func (s *Server) loadDockletRun() {
	file := s.dockletRunFile()
	if file == "" {
		return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return
	}
	var run DockletUpdate
	if json.Unmarshal(b, &run) == nil && run.State != "" {
		s.dupd.cur = &run
	}
}

// runDockletUpdate updates each host in turn: the run's order has the panel last.
func (s *Server) runDockletUpdate(ctx context.Context) {
	target := s.releaseTarget(ctx)
	s.dupd.mu.Lock()
	s.dupd.cur.Target = target
	hostsOf := append([]HostUpdate(nil), s.dupd.cur.Hosts...)
	s.dupd.mu.Unlock()
	for i, hu := range hostsOf {
		h, ok := s.hosts.Get(hu.ID)
		if !ok {
			s.setHost(i, func(u *HostUpdate) { u.State, u.Message = "skipped", "It was removed while Docklet updated." })
			continue
		}
		if !s.updateHost(ctx, i, h, target) {
			return // the panel is restarting: the new process finishes the run
		}
	}
	s.finishDockletRun()
}

// releaseTarget is the newest release, asking GitHub now when the last check
// didn't work or never ran: pressing Update Docklet is asking.
func (s *Server) releaseTarget(ctx context.Context) string {
	if s.updates == nil {
		return ""
	}
	st := s.updates.Status()
	if st.Latest == "" || st.Error != "" {
		st = s.updates.Check(ctx)
	}
	return st.Latest
}

// updateHost updates host i. It returns false when the host is the panel and its
// helper has started: this process is about to be replaced.
func (s *Server) updateHost(ctx context.Context, i int, h *hosts.Host, target string) bool {
	if h.Remote != nil && !h.Remote.Connected() {
		s.setHost(i, func(u *HostUpdate) { u.State, u.Message = "skipped", "Offline. Update it once it's back." })
		return true
	}
	var old hosts.Link
	if h.Remote != nil {
		old = h.Remote.CurrentLink()
	}
	s.setHost(i, func(u *HostUpdate) { u.State = "pulling" })
	res, err := s.startHostUpdate(ctx, h, target)
	if err != nil {
		state, msg := "failed", err.Error()
		var ae *hosts.AgentError
		if errors.As(err, &ae) {
			switch ae.Code {
			case "not_found":
				state, msg = "skipped", "This agent is older than Update Docklet. Update it on its host once; later updates can come from here."
			case "not_container", "no_socket", "pinned":
				state = "skipped"
			}
		}
		s.setHost(i, func(u *HostUpdate) { u.State, u.Message = state, msg })
		return true
	}
	s.setHost(i, func(u *HostUpdate) {
		u.From, u.To, u.OldImage, u.Image = res.From, res.To, res.OldImage, res.Image
		u.State = "restarting"
		if res.State == "current" {
			u.State, u.Version, u.Message = "current", s.agentVersion(ctx, h), "Already on the newest "+res.To+"."
		}
	})
	if res.State == "current" {
		return true
	}
	if h.Local {
		// This process ends when the helper stops its container. If it's still here
		// after a while, the helper failed before it got that far.
		s.awaitLocalHelper(ctx, i, h)
		return false
	}
	s.awaitRemote(ctx, i, h, old, res.Image)
	return true
}

func (s *Server) startHostUpdate(ctx context.Context, h *hosts.Host, target string) (agent.SelfUpdate, error) {
	ctx, cancel := context.WithTimeout(ctx, dockletPullWait)
	defer cancel()
	body, _ := json.Marshal(agent.SelfUpdateRequest{Version: target})
	res, err := h.Do(ctx, http.MethodPost, "/self/update", bytes.NewReader(body))
	if err != nil {
		return agent.SelfUpdate{}, err
	}
	defer res.Body.Close()
	var out agent.SelfUpdate
	err = json.NewDecoder(res.Body).Decode(&out)
	return out, err
}

// awaitRemote waits for a remote agent to come back over a new link, then checks
// that it runs the new image.
func (s *Server) awaitRemote(ctx context.Context, i int, h *hosts.Host, old hosts.Link, image string) {
	deadline := time.Now().Add(dockletUpdateWait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(dockletUpdatePoll):
		}
		l := h.Remote.CurrentLink()
		if l == nil {
			continue
		}
		if l == old {
			// Still the old agent: a helper that failed before it stopped it says so.
			if hr := s.helperResult(ctx, h); hr.State == "failed" {
				s.setHost(i, func(u *HostUpdate) { u.State, u.Message = "failed", hr.Message+" It's still on "+u.From+"." })
				return
			}
			continue
		}
		s.checkBack(ctx, i, h, image)
		return
	}
	s.setHost(i, func(u *HostUpdate) {
		u.State = "failed"
		u.Message = "It didn't come back within " + plural(int(dockletUpdateWait.Minutes()), "minute") + ". Look at its container on the host."
	})
}

// checkBack records how a host that came back went: on the new image, or put back
// on the old one, with the helper's reason.
func (s *Server) checkBack(ctx context.Context, i int, h *hosts.Host, image string) {
	var st agent.Status
	err := h.GetJSON(ctx, "/status", &st)
	hr := s.helperResult(ctx, h)
	for hr.State == "running" && err == nil { // the helper waits for Docker's health verdict
		select {
		case <-ctx.Done():
			return
		case <-time.After(dockletUpdatePoll):
		}
		hr = s.helperResult(ctx, h)
		err = h.GetJSON(ctx, "/status", &st)
	}
	s.setHost(i, func(u *HostUpdate) {
		switch {
		case err != nil:
			u.State, u.Message = "failed", "It came back but didn't answer: "+err.Error()
		case st.SelfImage == image && hr.State != "failed":
			u.State, u.Version, u.Message = "done", st.AgentVersion, ""
		default:
			u.State, u.Version = "failed", st.AgentVersion
			u.Message = "The new image didn't take, so Docklet put the old one back."
			if hr.Message != "" {
				u.Message = hr.Message + " Docklet put the old one back."
			}
		}
	})
}

func (s *Server) helperResult(ctx context.Context, h *hosts.Host) agent.HelperResult {
	var hr agent.HelperResult
	_ = h.GetJSON(ctx, "/self/update", &hr)
	return hr
}

func (s *Server) agentVersion(ctx context.Context, h *hosts.Host) string {
	var st agent.Status
	if h.GetJSON(ctx, "/status", &st) != nil {
		return ""
	}
	return st.AgentVersion
}

// awaitLocalHelper is the panel's wait for its own helper, which stops this
// process once it has the new container ready. Still here, the helper failed early.
func (s *Server) awaitLocalHelper(ctx context.Context, i int, h *hosts.Host) {
	deadline := time.Now().Add(dockletUpdateWait)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(dockletUpdatePoll):
		}
		if hr := s.helperResult(ctx, h); hr.State == "failed" || hr.State == "" {
			msg := hr.Message
			if msg == "" {
				msg = "The helper that updates Docklet ended without restarting it."
			}
			s.setHost(i, func(u *HostUpdate) { u.State, u.Message = "failed", msg+" It's still on "+u.From+"." })
			s.finishDockletRun()
			return
		}
	}
	s.setHost(i, func(u *HostUpdate) {
		u.State, u.Message = "failed", "Docklet didn't restart. Look at its container on the host."
	})
	s.finishDockletRun()
}

// ResumeDockletUpdate finishes a run the panel's own restart cut short: it reads how
// the panel's update went, from its helper and the image it runs now. Hosts left
// mid-update by a restart that wasn't the update's are marked unknown.
func (s *Server) ResumeDockletUpdate(ctx context.Context) {
	run := s.dockletRun()
	if run == nil || run.State != "running" {
		return
	}
	for i, hu := range run.Hosts {
		switch hu.State {
		case "waiting":
			s.setHost(i, func(u *HostUpdate) { u.State, u.Message = "skipped", "Docklet restarted before it got here." })
		case "pulling", "restarting":
			h, ok := s.hosts.Get(hu.ID)
			if !hu.Local || hu.State != "restarting" || !ok {
				s.setHost(i, func(u *HostUpdate) {
					u.State, u.Message = "failed", "Docklet restarted while this host updated. See Settings · Hosts for what it runs."
				})
				continue
			}
			s.checkBack(ctx, i, h, hu.Image)
		}
	}
	s.finishDockletRun()
}

// finishDockletRun ends the run and records it in the activity log.
func (s *Server) finishDockletRun() {
	s.dupd.mu.Lock()
	run := s.dupd.cur
	if run == nil || run.State != "running" {
		s.dupd.mu.Unlock()
		return
	}
	now := s.now()
	run.FinishedAt, run.State = &now, "done"
	var parts []string
	for _, h := range run.Hosts {
		if h.State == "failed" {
			run.State = "failed"
		}
		parts = append(parts, h.Name+": "+hostOutcome(h))
	}
	entry := activity.Entry{Who: "admin", Type: "updates", Action: "Updated Docklet", Result: "ok", Host: activity.PanelHost, IP: run.IP,
		Target: run.Target, Detail: strings.Join(parts, "; ")}
	if run.State == "failed" {
		entry.Result = "failed"
	}
	s.dupd.mu.Unlock()
	s.saveDockletRun()
	if s.act != nil {
		s.act.Add(entry)
	}
}

// hostOutcome is a host's line in the activity entry: "0.5.0", "already current",
// "skipped: Offline…".
func hostOutcome(h HostUpdate) string {
	switch h.State {
	case "done":
		if h.Version != "" {
			return "now " + h.Version
		}
		return "updated"
	case "current":
		return "already current"
	}
	return h.State + ": " + h.Message
}

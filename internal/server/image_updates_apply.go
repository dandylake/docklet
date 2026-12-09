package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"docklet/internal/agent"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/imageupdates"
	"docklet/internal/jobs"
)

func (s *Server) imageUpdateApplyRoutes() {
	s.mux.Handle("POST /api/hosts/{host}/updates/apply", s.authed(s.handleUpdateApply))
	s.mux.Handle("POST /api/hosts/{host}/updates/rollback", s.authed(s.handleUpdateRollback))
	s.mux.Handle("POST /api/hosts/{host}/updates/unpin", s.authed(s.handleUpdateUnpin))
}

// UpdateStep is one container's line in an update job.
type UpdateStep struct {
	Container string `json:"container"`
	// State is waiting, running, done, rolledBack or failed.
	State   string `json:"state"`
	Step    string `json:"step,omitempty"` // what's under way, as words
	Message string `json:"message,omitempty"`
}

// UpdateJobResult is an update job's Result: a line per container.
type UpdateJobResult struct {
	Steps []UpdateStep `json:"steps"`
}

// stepWords say what an update is doing, for the row that shows it.
var stepWords = map[string]string{
	"dump":     "Saving a database dump",
	"keep":     "Keeping the old image",
	"pull":     "Pulling",
	"compose":  "Changing compose.yaml",
	"recreate": "Recreating",
	"health":   "Waiting until it's healthy",
	"rollback": "Rolling back",
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var req struct {
		Items []struct {
			Container string `json:"container"`
			Rollback  bool   `json:"rollback"`
		} `json:"items"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	var list []imageupdates.Update
	rollback := map[string]bool{}
	for _, it := range req.Items {
		u, ok := s.findUpdate(h.ID, it.Container)
		if !ok {
			httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_update", it.Container+" has no update. Check again."))
			return
		}
		if u.Blocked != "" {
			httpx.Fail(w, httpx.Errorf(http.StatusConflict, "blocked", u.Container+": "+u.Blocked))
			return
		}
		list = append(list, u)
		rollback[u.Container] = it.Rollback
	}
	if len(list) == 0 {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Nothing to update."))
		return
	}
	if _, busy := s.jobs.Running(h.ID, "update"); busy {
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "busy", "An update is already running on this host. This one can start when it ends."))
		return
	}
	title := "Updating " + list[0].Container
	if len(list) > 1 {
		title = "Updating " + plural(len(list), "container")
	}
	ip := requestIP(r)
	j := s.jobs.Start(jobs.Job{Host: h.ID, Kind: "update", Title: title, IP: ip},
		func(ctx context.Context, progress jobs.Progress) (jobs.Outcome, error) {
			return s.runUpdates(ctx, h, list, rollback, ip, progress)
		})
	httpx.JSON(w, http.StatusAccepted, j)
}

// runUpdates updates each container in turn, then checks the host again.
func (s *Server) runUpdates(ctx context.Context, h *hosts.Host, list []imageupdates.Update, rollback map[string]bool, ip string, progress jobs.Progress) (jobs.Outcome, error) {
	steps := make([]UpdateStep, len(list))
	for i, u := range list {
		steps[i] = UpdateStep{Container: u.Container, State: "waiting"}
	}
	show := func(i int, frac float64) {
		cp := slices.Clone(steps)
		progress(func(j *jobs.Job) {
			j.Progress = (float64(i) + frac) / float64(len(list))
			j.Step = cp[min(i, len(cp)-1)].Container
			if st := cp[min(i, len(cp)-1)].Step; st != "" {
				j.Step += " · " + strings.ToLower(st[:1]) + st[1:]
			}
			j.Result = UpdateJobResult{Steps: cp}
		})
	}
	var done, back, failed []string
	for i, u := range list {
		steps[i].State = "running"
		show(i, 0)
		end, err := applyOnHost(ctx, h, agent.ApplyRequest{Container: u.Container, To: u.To, Kind: u.Kind, Rollback: rollback[u.Container]}, func(step string) {
			steps[i].Step = stepWords[step]
			show(i, 0.5)
		})
		if err != nil {
			end = agent.ApplyLine{State: "failed", Message: err.Error()}
		}
		steps[i].State, steps[i].Step, steps[i].Message = end.State, "", end.Message
		show(i+1, 0)
		result := "ok"
		switch end.State {
		case "done":
			done = append(done, u.Container)
		case "rolledBack":
			back = append(back, u.Container)
			result = "failed"
		default:
			failed = append(failed, u.Container)
			result = "failed"
		}
		if end.State == "done" || end.State == "rolledBack" {
			state := imageupdates.Updated
			if end.State == "rolledBack" {
				state = imageupdates.RolledBack
			}
			_ = s.imgUpdates.AddApplied(imageupdates.Applied{ID: newID(), Host: h.ID, Container: u.Container, Project: end.Project, Service: end.Service, File: end.File,
				Kind: u.Kind, From: end.From, To: u.To, FromLabel: u.Current, ToLabel: u.Avail, OldImage: end.OldImage, Keep: end.Keep, At: s.now().UnixMilli(), State: state})
		}
		detail := u.Current + " → " + u.Avail
		if end.Message != "" && end.State != "done" {
			detail += ". " + end.Message
		}
		if end.Dump != "" {
			detail += ". Database dump: " + end.Dump
		}
		s.updateActivityIP(ip, h, "Updated image", u.Container, detail, result)
		s.publishUpdates(h.ID)
	}
	s.startUpdateCheck(h, "")
	res := UpdateJobResult{Steps: steps}
	switch {
	case len(failed)+len(back) == 0:
		return jobs.Outcome{Message: "Updated " + joinAnd(done), Result: res}, nil
	case len(done) == 0 && len(list) == 1:
		msg := steps[0].Message
		return jobs.Outcome{Result: res}, errors.New(msg)
	}
	var parts []string
	if len(done) > 0 {
		parts = append(parts, "Updated "+joinAnd(done))
	}
	if len(back) > 0 {
		parts = append(parts, "rolled back "+joinAnd(back))
	}
	if len(failed) > 0 {
		parts = append(parts, "failed: "+joinAnd(failed))
	}
	msg := strings.Join(parts, "; ")
	return jobs.Outcome{Result: res}, errors.New(strings.ToUpper(msg[:1]) + msg[1:])
}

// applyOnHost runs one container's update on its agent, reporting each step.
func applyOnHost(ctx context.Context, h *hosts.Host, req agent.ApplyRequest, step func(string)) (agent.ApplyLine, error) {
	body, _ := json.Marshal(req)
	res, err := h.Do(ctx, http.MethodPost, "/updates/apply", bytes.NewReader(body))
	if err != nil {
		return agent.ApplyLine{}, err
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		var l agent.ApplyLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		switch l.T {
		case "step":
			step(l.Step)
		case "end":
			return l, nil
		case "error":
			return agent.ApplyLine{}, errors.New(l.Message)
		}
	}
	if err := sc.Err(); err != nil {
		return agent.ApplyLine{}, err
	}
	return agent.ApplyLine{}, errors.New("the agent stopped answering before the update finished")
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) handleUpdateRollback(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var req struct{ Container string }
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	ap, ok := s.imgUpdates.Rollbackable(h.ID, req.Container)
	if !ok {
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "too_late", "There's no update of "+req.Container+" from the last 7 days to roll back."))
		return
	}
	ip := requestIP(r)
	j := s.jobs.Start(jobs.Job{Host: h.ID, Kind: "update", Title: "Rolling back " + ap.Container, IP: ip},
		func(ctx context.Context, progress jobs.Progress) (jobs.Outcome, error) {
			progress(func(j *jobs.Job) {
				j.Result = UpdateJobResult{Steps: []UpdateStep{{Container: ap.Container, State: "running", Step: "Rolling back"}}}
			})
			body, _ := json.Marshal(agent.RollbackRequest{Container: ap.Container, From: ap.From, OldImage: ap.OldImage, Keep: ap.Keep})
			res, err := h.Do(ctx, http.MethodPost, "/updates/rollback", bytes.NewReader(body))
			if err != nil {
				s.updateActivityIP(ip, h, "Rolled back image", ap.Container, err.Error(), "failed")
				return jobs.Outcome{}, err
			}
			res.Body.Close()
			_ = s.imgUpdates.UpdateApplied(ap.ID, func(a *imageupdates.Applied) { a.State = imageupdates.Reverted })
			s.updateActivityIP(ip, h, "Rolled back image", ap.Container, ap.ToLabel+" → "+ap.FromLabel, "ok")
			s.publishUpdates(h.ID)
			s.startUpdateCheck(h, "")
			return jobs.Outcome{Message: fmt.Sprintf("%s is back on %s", ap.Container, ap.FromLabel),
				Result: UpdateJobResult{Steps: []UpdateStep{{Container: ap.Container, State: "done"}}}}, nil
		})
	httpx.JSON(w, http.StatusAccepted, j)
}

func (s *Server) handleUpdateUnpin(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var req struct{ Container string }
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	body, _ := json.Marshal(req)
	res, err := h.Do(r.Context(), http.MethodPost, "/updates/unpin", bytes.NewReader(body))
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	var out struct{ Image string }
	_ = json.NewDecoder(res.Body).Decode(&out)
	res.Body.Close()
	s.updateActivity(r, h, "Unpinned image", req.Container, out.Image, "ok")
	s.startUpdateCheck(h, "")
	httpx.JSON(w, http.StatusOK, out)
}

// sweepKeptImages removes the tags that kept old images once their week of Roll
// back is over, so prune can take them.
func (s *Server) sweepKeptImages(ctx context.Context) {
	byHost := map[string][]imageupdates.Applied{}
	for _, a := range s.imgUpdates.Expired() {
		byHost[a.Host] = append(byHost[a.Host], a)
	}
	for id, list := range byHost {
		h, ok := s.hosts.Get(id)
		if !ok {
			continue
		}
		var tags []string
		for _, a := range list {
			tags = append(tags, a.Keep)
		}
		body, _ := json.Marshal(map[string][]string{"tags": tags})
		res, err := h.Do(ctx, http.MethodPost, "/updates/sweep", bytes.NewReader(body))
		if err != nil {
			continue
		}
		var out struct{ Removed []string }
		_ = json.NewDecoder(res.Body).Decode(&out)
		res.Body.Close()
		for _, a := range list {
			if slices.Contains(out.Removed, a.Keep) {
				_ = s.imgUpdates.UpdateApplied(a.ID, func(x *imageupdates.Applied) { x.Swept = true })
			}
		}
	}
}

// updateActivityIP is updateActivity for work that outlives its request.
func (s *Server) updateActivityIP(ip string, h *hosts.Host, action, target, detail, result string) {
	if s.act == nil {
		return
	}
	s.act.Add(activityEntryFor("admin", "updates", s.names.Name(h.ID), ip, action, target, detail, result))
}

package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/clientip"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/jobs"
)

// JobsTopic is the live-stream topic job changes are published on.
const JobsTopic = "jobs"

func (s *Server) jobRoutes() {
	s.mux.Handle("GET /api/jobs", s.authed(s.handleJobs))
	s.mux.Handle("GET /api/notices", s.authed(s.handleNotices))
	s.mux.Handle("POST /api/jobs/{id}/cancel", s.authed(s.handleCancelJob))
	s.mux.Handle("POST /api/hosts/{host}/prune", s.authed(s.handlePruneJob))
	s.mux.Handle("POST /api/hosts/{host}/diskusage", s.authed(s.handleDiskUsageJob))
	s.mux.Handle("POST /api/hosts/{host}/pull", s.authed(s.handlePullJob))
	s.fileJobRoutes()
	s.transferRoutes()
	s.runJobRoutes()
	s.imageUpdateRoutes()
	s.alertRoutes()
}

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, s.jobs.List())
}

// handleCancelJob stops a running pull. The job's own change says when it has.
func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	j, err := s.jobs.Cancel(r.PathValue("id"))
	switch {
	case errors.Is(err, jobs.ErrNotFound):
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_job", "That job isn't known. It may have finished more than an hour ago."))
	case errors.Is(err, jobs.ErrNotCancellable):
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "not_cancellable", "This job can't be cancelled."))
	case errors.Is(err, jobs.ErrFinished):
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "finished", "It has already finished."))
	default:
		httpx.JSON(w, http.StatusAccepted, j)
	}
}

func (s *Server) hostFor(w http.ResponseWriter, r *http.Request) (*hosts.Host, bool) {
	h, ok := s.hosts.Get(r.PathValue("host"))
	if !ok {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_host", "There's no host called "+r.PathValue("host")+"."))
	}
	return h, ok
}

// handleDiskUsageJob recalculates disk usage in the background. A calculation already
// running on the host is shared rather than started twice.
func (s *Server) handleDiskUsageJob(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	httpx.JSON(w, http.StatusAccepted, s.startDiskUsage(h))
}

func (s *Server) startDiskUsage(h *hosts.Host) jobs.Job {
	if j, ok := s.jobs.Running(h.ID, "diskusage"); ok {
		return j
	}
	return s.jobs.Start(jobs.Job{Host: h.ID, Kind: "diskusage", Title: "Calculating disk usage", Quiet: true},
		func(ctx context.Context, _ jobs.Progress) (jobs.Outcome, error) {
			res, err := h.Do(ctx, http.MethodPost, "/diskusage", nil)
			if err != nil {
				return jobs.Outcome{}, err
			}
			res.Body.Close()
			return jobs.Outcome{}, nil
		})
}

// handlePruneJob prunes the selected categories as one job, then recalculates.
func (s *Server) handlePruneJob(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var req agent.PruneRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	if req.Empty() {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Nothing selected to prune."))
		return
	}
	if _, busy := s.jobs.Running(h.ID, "prune"); busy {
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "busy", "A prune is already running on this host."))
		return
	}
	body, _ := json.Marshal(req)
	j := s.jobs.Start(jobs.Job{Host: h.ID, Kind: "prune", Title: "Pruning unused data", IP: requestIP(r)},
		func(ctx context.Context, progress jobs.Progress) (jobs.Outcome, error) {
			out, err := runPrune(ctx, h, body, progress)
			s.startDiskUsage(h)
			return out, err
		})
	httpx.JSON(w, http.StatusAccepted, j)
}

// PruneResult is a prune job's result: the totals once it ends, and each step done so
// far, so the review dialog can show a line per category while it runs.
type PruneResult struct {
	agent.PruneStep
	Steps   []agent.PruneStep `json:"steps"`
	Running string            `json:"running,omitempty"` // the step under way
}

// runPrune drives the agent's POST /prune and turns its steps into job progress.
func runPrune(ctx context.Context, h *hosts.Host, body []byte, progress jobs.Progress) (jobs.Outcome, error) {
	res, err := h.Do(ctx, http.MethodPost, "/prune", bytes.NewReader(body))
	if err != nil {
		return jobs.Outcome{}, err
	}
	defer res.Body.Close()
	done := []agent.PruneStep{}
	labels := map[string]string{}
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		var st agent.PruneStep
		if json.Unmarshal(sc.Bytes(), &st) != nil {
			continue
		}
		switch st.T {
		case "step":
			labels[st.Key] = st.Label
			steps := slices.Clone(done)
			progress(func(j *jobs.Job) {
				j.Progress = float64(st.N-1) / float64(st.Of)
				j.Step = fmt.Sprintf("%s · step %d of %d", st.Label, st.N, st.Of)
				j.Result = PruneResult{Steps: steps, Running: st.Key}
			})
		case "done":
			st.Label = labels[st.Key]
			done = append(done, st)
			steps := slices.Clone(done)
			progress(func(j *jobs.Job) {
				j.Progress = float64(len(steps)) / float64(max(len(labels), len(steps)))
				j.Result = PruneResult{Steps: steps}
			})
		case "end":
			msg := "Freed " + humanBytes(st.Freed)
			if st.Freed == 0 {
				msg = "Pruned" // networks take no space: "Freed 0 B" reads as nothing happened
			}
			return jobs.Outcome{Message: msg, Detail: pruneDetail(done, st.Failed), Result: PruneResult{PruneStep: st, Steps: done}}, nil
		case "error":
			var e struct{ Message string }
			_ = json.Unmarshal(sc.Bytes(), &e)
			return jobs.Outcome{}, errors.New(e.Message)
		}
	}
	if err := sc.Err(); err != nil {
		return jobs.Outcome{}, err
	}
	return jobs.Outcome{}, errors.New("the agent stopped answering before the prune finished")
}

// pruneDetail says what went: "Dangling images, build cache and 1 stopped container."
func pruneDetail(done []agent.PruneStep, failed []agent.PruneFailure) string {
	var parts []string
	for _, d := range done {
		if d.Removed == 0 && d.Freed == 0 {
			continue
		}
		switch d.Key {
		case "stopped":
			parts = append(parts, plural(d.Removed, "stopped container"))
		case "networks":
			parts = append(parts, plural(d.Removed, "network"))
		case "volumes":
			parts = append(parts, plural(d.Removed, "volume"))
		case "tagged":
			parts = append(parts, plural(d.Removed, "tagged image"))
		case "images":
			parts = append(parts, plural(d.Removed, "unused image"))
		case "buildCache":
			parts = append(parts, "build cache") // the label may add ", older than 7 days": too many commas here
		default:
			parts = append(parts, strings.ToLower(d.Label))
		}
	}
	out := "Nothing needed removing."
	if len(parts) > 0 {
		out = joinAnd(parts) + "."
		out = strings.ToUpper(out[:1]) + out[1:]
	}
	if len(failed) > 0 {
		var names []string
		for _, f := range failed {
			names = append(names, f.Name+": "+f.Message)
		}
		out += " Left alone: " + strings.Join(names, "; ")
	}
	return out
}

func plural(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func joinAnd(p []string) string {
	if len(p) <= 1 {
		return strings.Join(p, "")
	}
	return strings.Join(p[:len(p)-1], ", ") + " and " + p[len(p)-1]
}

// humanBytes matches the UI's sizes: whole KB and MB, GB with one decimal.
func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i < 3 && v+0.5 >= 1024 {
		v /= 1024
		i++
	}
	if i >= 3 {
		return fmt.Sprintf("%.1f %s", v, units[i])
	}
	return fmt.Sprintf("%.0f %s", v, units[i])
}

// JobFinished writes finished jobs people asked for to the activity log, with
// their hosts' names.
func JobFinished(act *activity.Log, names *HostNames) func(jobs.Job) {
	return func(j jobs.Job) {
		if j.Quiet || j.Kind == "update" { // updates write a line per container themselves
			return
		}
		e := activity.Entry{Who: "admin", Type: "containers", Host: names.Name(j.Host), IP: j.IP, Action: j.Title, Result: "ok", Detail: strings.TrimSpace(j.Message + ". " + j.Detail)}
		switch j.Kind {
		case "updatecheck":
			e.Type, e.Action = "updates", "Checked for image updates"
		case "prune":
			e.Action = "Pruned unused data"
			if st, ok := j.Result.(PruneResult); ok && st.Freed == 0 {
				e.Detail = j.Detail
			}
		case "files":
			if fj, ok := j.Result.(FileJob); ok {
				e.Type = "files"
				e.Action = fileJobOps[fj.Op].did + " " + itemsLabel(fj.Request.Names)
				e.Target = FileTarget(fj.Request.T, fj.Request.Dir)
				if fj.Request.To != nil {
					e.Target += " → "
					if fj.ToHost != "" {
						e.Target += names.Name(fj.ToHost) + " · "
					}
					e.Target += FileTarget(fj.Request.To.T, fj.Request.To.Dir)
				}
				if fj.Op == "compress" || (fj.Op == "extract" && fj.Request.Name != "") {
					e.Target += " → " + fj.Request.Name
				}
			}
		case "deploy":
			if d, ok := j.Result.(Deploy); ok {
				switch d.Mode {
				case ModeRun:
					// The container and its image, never the command: it can hold secrets.
					e.Action, e.Target, e.Detail = "Ran container", d.Name, d.Image
					if d.Name == "" {
						e.Target, e.Detail = d.Image, ""
					}
				case ModeCompose:
					e.Action, e.Target, e.Detail = "Deployed project", d.Name, plural(d.Containers, "container")
					if d.TemplateName != "" {
						e.Detail += " · from template " + d.TemplateName
					}
				default:
					e.Action, e.Target, e.Detail = "Redeployed project", d.Name, plural(d.Containers, "container")
				}
			}
		case "pull":
			e.Action = "Pulled images"
			if st, ok := j.Result.(PullState); ok {
				if len(st.Refs) == 1 {
					e.Action = "Pulled image"
				}
				e.Target = strings.Join(st.Refs, ", ")
			}
		}
		switch j.State {
		case jobs.Failed:
			e.Result, e.Detail = "failed", j.Error
		case jobs.Cancelled:
			e.Result, e.Detail = "cancelled", "Cancelled before it finished."
			if j.Kind == "deploy" {
				e.Detail += " Some containers may have started."
			}
		}
		act.Add(e)
	}
}

// requestIP is the client's address as the activity log records it.
func requestIP(r *http.Request) string { return clientip.String(clientip.From(r.Context()).IP) }

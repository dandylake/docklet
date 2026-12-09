package server

// Run and Redeploy as background jobs: the agent runs the CLI, the job keeps its
// output and publishes it on the "job/{id}" topic, and the Run dialog and the
// notifications are views of the job.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"docklet/internal/agent"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/jobs"
	"docklet/internal/run"
	"docklet/internal/templates"
)

// JobTopicPrefix starts the topic a job's output is published on: "job/<id>".
const JobTopicPrefix = "job/"

var jobIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// PublishedTopic says whether topic is one the panel publishes to itself, with
// nothing to run for it: job changes, a job's output, and notices.
func PublishedTopic(topic string) bool {
	id, ok := strings.CutPrefix(topic, JobTopicPrefix)
	return topic == JobsTopic || topic == NoticesTopic || topic == HostsTopic || topic == UpdatesTopic || topic == AlertsTopic || (ok && jobIDRe.MatchString(id))
}

// Deploy modes.
const (
	ModeRun      = "run"
	ModeCompose  = "compose"
	ModeRedeploy = "redeploy"
)

// Deploy is a deploy job's Result.
type Deploy struct {
	Mode     string `json:"mode"`
	Name     string `json:"name,omitempty"`  // the container (empty when Docker named it) or the project
	Image    string `json:"image,omitempty"` // docker run
	File     string `json:"file,omitempty"`  // compose: the project's file
	OpenPort int    `json:"openPort,omitempty"`
	// Once it has finished:
	Code        int    `json:"code"`
	ContainerID string `json:"containerId,omitempty"`
	Containers  int    `json:"containers,omitempty"`
	// Template is the template a compose deploy was made from, and its name.
	Template     string `json:"template,omitempty"`
	TemplateName string `json:"templateName,omitempty"`
}

// RunRequest is the body of POST /api/hosts/{host}/run.
type RunRequest struct {
	agent.PreviewRequest
	// After is a failed deploy of the same project from the same page: its file
	// may be replaced.
	After string `json:"after,omitempty"`
	// Values fill in the Compose file's ${NAME} fill-ins before the agent sees it;
	// Template is the template the file came from, to count its use.
	Values   map[string]string `json:"values,omitempty"`
	Template string            `json:"template,omitempty"`
}

// deploying reserves a project while it deploys: one deploy per project at a time.
type deploying struct {
	mu   sync.Mutex
	keys map[string]bool
}

func (d *deploying) take(key string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.keys == nil {
		d.keys = map[string]bool{}
	}
	if d.keys[key] {
		return false
	}
	d.keys[key] = true
	return true
}

func (d *deploying) give(key string) {
	d.mu.Lock()
	delete(d.keys, key)
	d.mu.Unlock()
}

func (s *Server) runJobRoutes() {
	s.mux.Handle("GET /api/jobs/{id}", s.authed(s.handleJob))
	s.mux.Handle("POST /api/hosts/{host}/run", s.authed(s.handleRun))
	s.mux.Handle("POST /api/hosts/{host}/run/preview", s.authed(s.handleRunPreview))
	s.mux.Handle("POST /api/hosts/{host}/stacks/{project}/redeploy", s.authed(s.handleRedeploy))
}

// handleJob returns one job with its latest output, for a page that opens a
// deploy's output after the fact ("View output").
func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	j, lines, ok := s.jobs.Get(r.PathValue("id"))
	if !ok {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_job", "That job isn't known. It may have finished more than an hour ago."))
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"job": j, "lines": lines})
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var req RunRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	d := Deploy{Mode: req.Mode, Name: req.Project}
	if req.Mode == ModeCompose {
		y, err := templates.Fill(req.YAML, req.Values)
		var re *run.Error
		if errors.As(err, &re) {
			httpx.Fail(w, httpx.Errorf(http.StatusConflict, "not_ready", re.Msg))
			return
		}
		req.YAML = y
		if req.Template != "" && s.templates != nil {
			if t, err := s.templates.Get(req.Template); err == nil {
				d.Template, d.TemplateName = t.ID, t.Name
			}
		}
	}
	req.Replace = false // only the panel says so, below
	if req.Mode == ModeCompose {
		if prev, _, ok := s.jobs.Get(req.After); ok && prev.Host == h.ID && prev.Kind == "deploy" &&
			(prev.State == jobs.Failed || prev.State == jobs.Cancelled) {
			if pd, ok := prev.Result.(Deploy); ok && pd.Mode == ModeCompose && pd.Name == req.Project {
				req.Replace = true
			}
		}
	}
	body, _ := json.Marshal(req.PreviewRequest)
	s.startDeploy(w, r, h, "/run/exec", body, d)
}

// handleRunPreview previews a run on the host's agent, filling in a Compose
// file's values first. Until every value without a default is filled in, it
// says which are missing instead of asking the agent.
func (s *Server) handleRunPreview(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var req RunRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	filled := ""
	if req.Mode == ModeCompose && len(templates.Vars(req.YAML)) > 0 {
		blocked := func(msg string) {
			httpx.JSON(w, http.StatusOK, agent.Preview{Rows: []agent.Row{},
				Checks: []agent.Check{{Level: agent.CheckError, Text: msg}}})
		}
		if m := templates.Missing(req.YAML, req.Values); len(m) > 0 {
			blocked("Fill in " + strings.Join(m, ", ") + ": these values have no default.")
			return
		}
		y, err := templates.Fill(req.YAML, req.Values)
		var re *run.Error
		if errors.As(err, &re) {
			blocked(re.Msg)
			return
		}
		req.YAML, filled = y, "All template values are filled in"
	}
	body, _ := json.Marshal(req.PreviewRequest)
	areq, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, "http://agent/run/preview", bytes.NewReader(body))
	areq.Header.Set("Content-Type", "application/json")
	res, err := h.Transport.RoundTrip(areq)
	if err != nil {
		httpx.Fail(w, &httpx.Error{Status: http.StatusBadGateway, Code: "agent_unreachable", Message: "Can't reach this host's agent: " + err.Error()})
		return
	}
	defer res.Body.Close()
	var p agent.Preview
	if res.StatusCode != http.StatusOK || filled == "" || json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&p) != nil {
		if filled != "" && res.StatusCode == http.StatusOK {
			httpx.Fail(w, &httpx.Error{Status: http.StatusBadGateway, Code: "agent_unreachable", Message: "This host's agent sent a preview that can't be read."})
			return
		}
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.WriteHeader(res.StatusCode)
		io.Copy(w, io.LimitReader(res.Body, 4<<20))
		return
	}
	if p.Error == "" {
		p.Checks = append([]agent.Check{{Level: agent.CheckOK, Text: filled}}, p.Checks...)
	}
	httpx.JSON(w, http.StatusOK, p)
}

func (s *Server) handleRedeploy(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	project := r.PathValue("project")
	s.startDeploy(w, r, h, "/stacks/"+project+"/up", nil, Deploy{Mode: ModeRedeploy, Name: project})
}

// startDeploy opens the agent's stream and, once it's running, follows it as a job.
// Problems the agent finds first (the checks) come back as it sent them.
func (s *Server) startDeploy(w http.ResponseWriter, r *http.Request, h *hosts.Host, agentPath string, body []byte, d Deploy) {
	key := ""
	if d.Mode != ModeRun && d.Name != "" {
		key = h.ID + "/" + d.Name
		if !s.deploying.take(key) {
			httpx.Fail(w, httpx.Errorf(http.StatusConflict, "already_deploying", d.Name+" is already deploying."))
			return
		}
	}
	give := func() {
		if key != "" {
			s.deploying.give(key)
		}
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	areq, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://agent"+agentPath, bytes.NewReader(body))
	areq.Header.Set("Content-Type", "application/json")
	res, err := h.Transport.RoundTrip(areq)
	if err != nil {
		cancel()
		give()
		httpx.Fail(w, &httpx.Error{Status: http.StatusBadGateway, Code: "agent_unreachable", Message: "Can't reach this host's agent: " + err.Error()})
		return
	}
	if res.StatusCode != http.StatusOK {
		defer cancel()
		defer res.Body.Close()
		give()
		w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
		w.WriteHeader(res.StatusCode)
		io.Copy(w, io.LimitReader(res.Body, 1<<20))
		return
	}
	title := map[string]string{ModeRun: "Running a container", ModeCompose: "Deploying " + d.Name, ModeRedeploy: "Redeploying " + d.Name}[d.Mode]
	j := s.jobs.StartWithOutput(jobs.Job{Host: h.ID, Kind: "deploy", Title: title, Cancellable: true, Result: d,
		IP: requestIP(r)},
		func(jctx context.Context, progress jobs.Progress, out jobs.Output) (jobs.Outcome, error) {
			stop := context.AfterFunc(jctx, cancel)
			defer stop()
			defer cancel()
			defer res.Body.Close()
			defer give()
			o, err := followDeploy(res.Body, d, progress, out)
			if err != nil && jctx.Err() != nil {
				return jobs.Outcome{}, jctx.Err()
			}
			if err == nil && d.Template != "" && s.templates != nil {
				if uerr := s.templates.Use(d.Template); uerr != nil && !errors.Is(uerr, templates.ErrNotFound) {
					s.log.Warn("couldn't count a template's use", "template", d.Template, "err", uerr)
				}
			}
			return o, err
		})
	httpx.JSON(w, http.StatusAccepted, j)
}

// followDeploy turns the agent's stream into output lines, the Result, and the
// finished notification's text.
func followDeploy(body io.Reader, d Deploy, progress jobs.Progress, out jobs.Output) (jobs.Outcome, error) {
	lastErr := ""
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var l agent.ExecLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		switch l.T {
		case "start":
			d.Name, d.Image, d.File, d.OpenPort = l.Name, l.Image, l.File, l.OpenPort
			if d.Mode == ModeRun {
				title := "Running " + runLabel(d)
				progress(func(j *jobs.Job) { j.Result, j.Title = d, title })
			} else {
				progress(func(j *jobs.Job) { j.Result = d })
			}
		case "line":
			out(l.S, l.X)
			if l.S == "err" && strings.TrimSpace(l.X) != "" {
				lastErr = strings.TrimSpace(l.X)
			}
			if l.S != "cmd" && strings.TrimSpace(l.X) != "" {
				progress(func(j *jobs.Job) { j.Step = strings.TrimSpace(l.X) })
			}
		case "end":
			d.Code, d.ContainerID, d.Containers = l.Code, l.ID, l.Containers
			progress(func(j *jobs.Job) { j.Result, j.Step = d, "" })
			if l.Code != 0 {
				what := map[string]string{ModeRun: "docker run"}[d.Mode]
				if what == "" {
					what = "docker compose up"
				}
				msg := fmt.Sprintf("%s exited with code %d", what, l.Code)
				if lastErr != "" {
					msg += ": " + lastErr
				}
				return jobs.Outcome{}, errors.New(msg)
			}
			switch d.Mode {
			case ModeRun:
				return jobs.Outcome{Message: runLabel(d) + " is running", Result: d}, nil
			case ModeCompose:
				return jobs.Outcome{Message: "Project " + d.Name + " is up · " + plural(d.Containers, "container"), Result: d}, nil
			default:
				return jobs.Outcome{Message: "Redeployed " + d.Name + " · " + plural(d.Containers, "container"), Result: d}, nil
			}
		case "error":
			return jobs.Outcome{}, errors.New(l.Message)
		}
	}
	if err := sc.Err(); err != nil {
		return jobs.Outcome{}, err
	}
	return jobs.Outcome{}, errors.New("the agent stopped answering before the deploy finished")
}

// runLabel names a docker run: its container, or its image when Docker picks the name.
func runLabel(d Deploy) string {
	if d.Name != "" {
		return d.Name
	}
	return d.Image
}

package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"docklet/internal/agent"
	"docklet/internal/httpx"
	"docklet/internal/jobs"
)

// FileJob is a Files job's result: what was asked, and once done, what happened.
type FileJob struct {
	Op      string               `json:"op"`
	Request agent.FileJobRequest `json:"request"`
	// ToHost is the host a copy or move between hosts writes to; the job's own host
	// is where the items came from.
	ToHost string               `json:"toHost,omitempty"`
	Done   *agent.FileJobResult `json:"done,omitempty"`
}

var fileJobOps = map[string]struct{ doing, did string }{
	"copy":     {"Copying", "Copied"},
	"move":     {"Moving", "Moved"},
	"delete":   {"Deleting", "Deleted"},
	"extract":  {"Extracting", "Extracted"},
	"compress": {"Compressing", "Compressed"},
}

func (s *Server) fileJobRoutes() {
	for op := range fileJobOps {
		s.mux.Handle("POST /api/hosts/{host}/fs/"+op, s.authed(s.handleFileJob(op)))
	}
}

// handleFileJob asks the agent to start the work. Problems it finds first (names
// already there, a folder into itself, no space) come back as the agent sent them,
// for the dialog to show; once the agent is streaming, the work is a job.
func (s *Server) handleFileJob(op string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h, ok := s.hostFor(w, r)
		if !ok {
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "bad_request", "Couldn't read the request."))
			return
		}
		var req agent.FileJobRequest
		if json.Unmarshal(body, &req) != nil {
			httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "bad_request", "The request body isn't valid JSON for this endpoint."))
			return
		}
		ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
		areq, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://agent/fs/"+op, bytes.NewReader(body))
		areq.Header.Set("Content-Type", "application/json")
		res, err := h.Transport.RoundTrip(areq)
		if err != nil {
			cancel()
			httpx.Fail(w, &httpx.Error{Status: http.StatusBadGateway, Code: "agent_unreachable", Message: "Can't reach this host's agent: " + err.Error()})
			return
		}
		if res.StatusCode != http.StatusOK {
			defer cancel()
			defer res.Body.Close()
			w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
			w.WriteHeader(res.StatusCode)
			io.Copy(w, io.LimitReader(res.Body, 1<<20))
			return
		}
		info := FileJob{Op: op, Request: req}
		j := s.jobs.Start(jobs.Job{Host: h.ID, Kind: "files", Title: fileJobTitle(op, req), Cancellable: op != "delete", Result: info, IP: requestIP(r)},
			func(jctx context.Context, progress jobs.Progress) (jobs.Outcome, error) {
				stop := context.AfterFunc(jctx, cancel)
				defer stop()
				defer cancel()
				defer res.Body.Close()
				done, err := readFileJob(res.Body, progress)
				if err != nil {
					if jctx.Err() != nil {
						return jobs.Outcome{}, jctx.Err()
					}
					return jobs.Outcome{}, err
				}
				info.Done = done
				msg, detail := fileJobSummary(op, req, done)
				return jobs.Outcome{Message: msg, Detail: detail, Result: info}, nil
			})
		httpx.JSON(w, http.StatusAccepted, j)
	}
}

// readFileJob follows the agent's stream, turning it into job progress.
func readFileJob(body io.Reader, progress jobs.Progress) (*agent.FileJobResult, error) {
	var total agent.FileJobLine
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var l agent.FileJobLine
		if json.Unmarshal(sc.Bytes(), &l) != nil {
			continue
		}
		switch l.T {
		case "total":
			total = l
		case "progress":
			progress(func(j *jobs.Job) {
				switch {
				case total.TotalBytes > 0 && l.Bytes > 0:
					j.Progress = min(float64(l.Bytes)/float64(total.TotalBytes), 1)
					j.Step = humanBytes(l.Bytes) + " of " + humanBytes(total.TotalBytes)
				case total.TotalFiles > 0:
					j.Progress = min(float64(l.Files)/float64(total.TotalFiles), 1)
					j.Step = fmt.Sprintf("%d of %d", l.Files, total.TotalFiles)
				}
			})
		case "end":
			if l.Result == nil {
				return nil, errors.New("the agent ended the job without a result")
			}
			return l.Result, nil
		case "error":
			return nil, errors.New(l.Error)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("the agent stopped answering before the job finished")
}

// fileJobTitle: "Copying index.html to /www/archive", "Deleting 3 items".
func fileJobTitle(op string, req agent.FileJobRequest) string {
	what := itemsLabel(req.Names)
	verb := fileJobOps[op].doing
	switch op {
	case "copy", "move":
		if req.To != nil {
			return fmt.Sprintf("%s %s to %s", verb, what, req.To.Dir)
		}
	case "compress":
		return fmt.Sprintf("%s %s into %s", verb, what, req.Name)
	case "extract":
		if req.Name != "" {
			return fmt.Sprintf("%s %s into %s", verb, what, req.Name)
		}
	}
	return verb + " " + what
}

func itemsLabel(names []string) string {
	if len(names) == 1 {
		return names[0]
	}
	return fmt.Sprintf("%d items", len(names))
}

// fileJobSummary is the finished toast: what was done, and what was left out.
func fileJobSummary(op string, req agent.FileJobRequest, r *agent.FileJobResult) (string, string) {
	msg := fileJobOps[op].did + " " + itemsLabel(req.Names)
	switch op {
	case "compress":
		msg = fmt.Sprintf("Made %s (%s)", path.Base(r.Output), humanBytes(r.Bytes))
	case "extract":
		msg = fmt.Sprintf("Extracted %s", plural(r.Files, "file"))
	case "copy", "move":
		if r.Bytes > 0 {
			msg += " (" + humanBytes(r.Bytes) + ")"
		}
	}
	var parts []string
	if r.Replaced > 0 {
		parts = append(parts, fmt.Sprintf("Replaced %s that %s already there.", plural(r.Replaced, "item"), map[bool]string{true: "was", false: "were"}[r.Replaced == 1]))
	}
	if n := len(r.Skipped); n > 0 {
		var ex []string
		for _, s := range r.Skipped[:min(n, 3)] {
			ex = append(ex, s.Name+" ("+s.Why+")")
		}
		more := ""
		if n > 3 {
			more = fmt.Sprintf(" and %d more", n-3)
		}
		parts = append(parts, fmt.Sprintf("Skipped %s: %s%s.", plural(n, "item"), strings.Join(ex, ", "), more))
	}
	if len(r.Kept) > 0 {
		parts = append(parts, "Left in place, since parts weren't copied: "+strings.Join(r.Kept, ", ")+".")
	}
	if len(r.Failed) > 0 {
		var ex []string
		for _, f := range r.Failed {
			ex = append(ex, f.Name+": "+f.Error)
		}
		parts = append(parts, "Couldn't handle "+strings.Join(ex, "; "))
	}
	return msg, strings.Join(parts, " ")
}

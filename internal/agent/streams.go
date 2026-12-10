package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"docklet/internal/docker"
	"docklet/internal/httpx"
)

func boolParam(r *http.Request, name string, def bool) bool {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	return err == nil && b || v == "1"
}

// handleLogs serves logs as plain text (default, and download=1 as a file) or as
// NDJSON lines with their stream (format=ndjson).
func (a *Agent) handleLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	q := r.URL.Query()
	tail := q.Get("tail")
	if tail == "" {
		tail = "500"
	}
	if tail != "all" {
		if n, err := strconv.Atoi(tail); err != nil || n < 0 {
			httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "tail must be a number or all"))
			return
		}
	}
	opts := docker.LogOptions{
		Tail:       tail,
		Follow:     boolParam(r, "follow", false),
		Timestamps: boolParam(r, "timestamps", false),
		Stdout:     boolParam(r, "stdout", true),
		Stderr:     boolParam(r, "stderr", true),
		Since:      q.Get("since"),
	}
	// Check the container exists before committing to a 200.
	ins, err := a.dc.Inspect(r.Context(), id)
	if err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	asJSON := q.Get("format") == "ndjson"
	// The 200 goes out only once Docker has accepted the request, so that a refusal
	// (a bad since, say) reaches the caller as Docker's error, not as an empty log.
	opened := false
	opts.Opened = func() {
		opened = true
		if asJSON {
			w.Header().Set("Content-Type", "application/x-ndjson")
		} else {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Accel-Buffering", "no")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if boolParam(r, "download", false) {
			name := strings.TrimPrefix(ins.Name, "/")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.log"`, name, time.Now().UTC().Format("20060102-150405")))
		}
		w.WriteHeader(http.StatusOK)
		if opts.Follow {
			httpx.Flush(w) // a quiet container still shows as open
		}
	}
	enc := json.NewEncoder(w)
	pending := 0
	lastFlush := time.Now()
	err = a.dc.Logs(r.Context(), id, opts, func(l docker.Line) error {
		var werr error
		if asJSON {
			werr = enc.Encode(l)
		} else {
			line := l.Text
			if l.Time != "" {
				line = l.Time + " " + line
			}
			_, werr = io.WriteString(w, line+"\n")
		}
		pending++
		if opts.Follow && (pending > 200 || time.Since(lastFlush) > 100*time.Millisecond) {
			httpx.Flush(w)
			pending, lastFlush = 0, time.Now()
		}
		return werr
	})
	if !opened {
		if err == nil {
			err = errors.New("Docker sent no logs")
		}
		httpx.Fail(w, dockerError(err))
		return
	}
	if opts.Follow {
		httpx.Flush(w)
	}
	if err != nil && r.Context().Err() == nil {
		a.log.Debug("logs ended with error", "container", id, "err", err)
	}
}

// ExecRequest is the body of POST /containers/{id}/exec.
type ExecRequest struct {
	Cmd  string `json:"cmd"`
	User string `json:"user"`
	Dir  string `json:"dir"`
}

// ExecTimeout limits one-shot console commands.
const ExecTimeout = 2 * time.Minute

// handleExec runs a one-shot command with sh -c and streams NDJSON:
// {"t":"out","d":"..."} {"t":"err","d":"..."} {"t":"ping"} … then {"t":"exit","code":0}
// or {"t":"error","message":"..."}. Keep-alives stop proxies from cutting slow commands.
func (a *Agent) handleExec(w http.ResponseWriter, r *http.Request) {
	var req ExecRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	req.Cmd = strings.TrimSpace(req.Cmd)
	if req.Cmd == "" {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Type a command to run."))
		return
	}
	id := r.PathValue("id")
	ins, err := a.dc.Inspect(r.Context(), id)
	if err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	// Its console could stop it (kill 1) or change it.
	if pt, ok := a.partByFacts(r.Context(), ins.ID, ins.Name, ins.Config.Labels); ok {
		httpx.Fail(w, pt.refuse("run console commands in %s"))
		return
	}
	if !ins.State.Running || ins.State.Paused {
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "not_running", "The container isn't running, so it can't run commands."))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), ExecTimeout)
	defer cancel()
	lines := make(chan any, 64)
	errc := make(chan error, 1)
	go func() {
		var output strings.Builder
		code, err := a.dc.Exec(ctx, id, docker.ExecConfig{Cmd: []string{"sh", "-c", req.Cmd}, User: req.User, WorkingDir: req.Dir},
			func(f docker.Frame) error {
				t := "out"
				if f.Stream == docker.Stderr || f.Stream == docker.SysErr {
					t = "err"
				}
				if output.Len() < 4096 {
					output.Write(f.Data)
				}
				select {
				case lines <- map[string]string{"t": t, "d": string(f.Data)}:
				case <-ctx.Done():
				}
				return nil
			})
		var last any
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			last = map[string]any{"t": "error", "message": "Stopped after 2 minutes. The console is for short commands."}
		case err != nil:
			last = map[string]any{"t": "error", "message": dockerError(err).Error()}
		case noShell(code, output.String()):
			last = map[string]any{"t": "error", "message": "This image has no shell (sh), so the console can't run commands in it."}
		default:
			last = map[string]any{"t": "exit", "code": code}
		}
		select {
		case lines <- last:
		case <-r.Context().Done():
		}
		errc <- nil
	}()
	ndjson(w, r, lines, errc)
}

func noShell(code int, out string) bool {
	if strings.Contains(out, `"sh": executable file not found`) {
		return true
	}
	return code == 126 && strings.TrimSpace(out) == ""
}

// handleStats streams computed samples as NDJSON (about one a second).
func (a *Agent) handleStats(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := a.dc.Inspect(r.Context(), id); err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	lines := make(chan any, 8)
	errc := make(chan error, 1)
	go func() {
		errc <- a.dc.Stats(r.Context(), id, func(s docker.Sample) {
			select {
			case lines <- s:
			default: // a slow reader skips samples rather than stalling Docker
			}
		})
	}()
	ndjson(w, r, lines, errc)
}

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"docklet/internal/agent"
	"docklet/internal/files"
	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/jobs"
)

// Copy and move between hosts: the panel reads a tar of the items from the source
// agent (GET /fs/download?format=tar) and streams it into the target agent
// (POST /fs/untar), with the conflict rules copies on one host have. A move then
// deletes from the source what arrived whole.

// TransferRequest is POST /api/hosts/{host}/fs/transfer's body: Names in folder Dir
// of location T on {host}, to folder To.Dir of location To.T on host To.Host.
type TransferRequest struct {
	T        string       `json:"t"`
	Dir      string       `json:"dir"`
	Names    []string     `json:"names"`
	To       TransferDest `json:"to"`
	Conflict string       `json:"conflict,omitempty"`
	Move     bool         `json:"move,omitempty"`
}

// TransferDest is a folder on another host.
type TransferDest struct {
	Host string `json:"host"`
	T    string `json:"t"`
	Dir  string `json:"dir"`
}

func (s *Server) transferRoutes() {
	s.mux.Handle("POST /api/hosts/{host}/fs/transfer", s.authed(s.handleTransfer))
}

func (s *Server) handleTransfer(w http.ResponseWriter, r *http.Request) {
	src, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var req TransferRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	dst, ok := s.hosts.Get(req.To.Host)
	if !ok {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_host", "There's no host called "+req.To.Host+"."))
		return
	}
	if dst.ID == src.ID {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "same_host", "Both folders are on "+s.names.Name(src.ID)+": copy or move there instead."))
		return
	}
	if len(req.Names) == 0 {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Nothing selected."))
		return
	}
	op := "copy"
	if req.Move {
		op = "move"
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	// The answer is read before the request's context ends, which would cut it off.
	fail := func(res *http.Response) {
		relay(w, res)
		cancel()
	}

	// The target first: names already there are asked about before anything moves.
	into := url.Values{"t": {req.To.T}, "dir": {req.To.Dir}, "name": req.Names, "conflict": {req.Conflict}}
	res, err := agentRequest(ctx, dst, http.MethodPost, "/fs/untar?check=1&"+into.Encode(), nil)
	if err != nil {
		cancel()
		httpx.Fail(w, err)
		return
	}
	if res.StatusCode != http.StatusOK {
		fail(res)
		return
	}
	res.Body.Close()

	// What's being sent, for progress.
	var count int
	var size int64
	for _, n := range req.Names {
		q := url.Values{"t": {req.T}, "path": {path.Join("/", req.Dir, n)}, "deep": {"1"}}
		res, err := agentRequest(ctx, src, http.MethodGet, "/fs/stat?"+q.Encode(), nil)
		if err != nil {
			cancel()
			httpx.Fail(w, err)
			return
		}
		if res.StatusCode != http.StatusOK {
			fail(res)
			return
		}
		var st agent.StatResult
		err = json.NewDecoder(res.Body).Decode(&st)
		res.Body.Close()
		if err != nil {
			cancel()
			httpx.Fail(w, httpx.Errorf(http.StatusBadGateway, "agent_unreachable", "The agent's answer couldn't be read."))
			return
		}
		if st.Deep != nil {
			count, size = count+st.Deep.Files, size+st.Deep.Bytes
		} else {
			count, size = count+1, size+st.Size
		}
	}

	out, err := agentRequest(ctx, src, http.MethodGet, "/fs/download?"+url.Values{"t": {req.T}, "dir": {req.Dir}, "name": req.Names, "format": {"tar"}}.Encode(), nil)
	if err != nil {
		cancel()
		httpx.Fail(w, err)
		return
	}
	if out.StatusCode != http.StatusOK {
		fail(out)
		return
	}

	info := FileJob{Op: op, ToHost: dst.ID,
		Request: agent.FileJobRequest{T: req.T, Dir: req.Dir, Names: req.Names, To: &agent.FileDest{T: req.To.T, Dir: req.To.Dir}, Conflict: req.Conflict}}
	title := fmt.Sprintf("%s %s to %s:%s", fileJobOps[op].doing, itemsLabel(req.Names), s.names.Name(dst.ID), req.To.Dir)
	j := s.jobs.Start(jobs.Job{Host: src.ID, Kind: "files", Title: title, Cancellable: true, Result: info, IP: requestIP(r)},
		func(jctx context.Context, progress jobs.Progress) (jobs.Outcome, error) {
			stop := context.AfterFunc(jctx, cancel)
			defer stop()
			defer cancel()
			defer out.Body.Close()
			into.Set("files", strconv.Itoa(count))
			into.Set("bytes", strconv.FormatInt(size, 10))
			res, err := agentRequest(ctx, dst, http.MethodPost, "/fs/untar?"+into.Encode(), out.Body)
			if err != nil {
				return jobs.Outcome{}, ifCancelled(jctx, err)
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return jobs.Outcome{}, agentError(res)
			}
			done, err := readFileJob(res.Body, progress)
			if err != nil {
				return jobs.Outcome{}, ifCancelled(jctx, err)
			}
			done.Op = op
			if req.Move {
				// Only what arrived whole leaves the source; a delete always finishes.
				var gone []string
				for _, n := range req.Names {
					if partly(done.Skipped, n) {
						done.Kept = append(done.Kept, n)
					} else {
						gone = append(gone, n)
					}
				}
				if len(gone) > 0 {
					progress(func(j *jobs.Job) { j.Step = "Removing the originals" })
					del, _ := json.Marshal(agent.FileJobRequest{T: req.T, Dir: req.Dir, Names: gone})
					res, err := agentRequest(context.WithoutCancel(ctx), src, http.MethodPost, "/fs/delete", bytes.NewReader(del))
					if err == nil && res.StatusCode != http.StatusOK {
						err = agentError(res)
					}
					var deleted *agent.FileJobResult
					if err == nil {
						deleted, err = readFileJob(res.Body, func(func(*jobs.Job)) {})
						res.Body.Close()
					}
					if err != nil {
						for _, n := range gone {
							done.Failed = append(done.Failed, agent.FileFailure{Name: n, Error: "copied, but not removed from " + s.names.Name(src.ID) + ": " + err.Error()})
						}
					} else {
						done.Failed = append(done.Failed, deleted.Failed...)
					}
				}
			}
			info.Done = done
			msg, detail := fileJobSummary(op, info.Request, done)
			return jobs.Outcome{Message: msg, Detail: detail, Result: info}, nil
		})
	httpx.JSON(w, http.StatusAccepted, j)
}

// agentRequest sends one request to a host's agent; the caller reads the answer,
// whatever its status.
func agentRequest(ctx context.Context, h *hosts.Host, method, target string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://agent"+target, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(target, "/fs/untar") {
			req.Header.Set("Content-Type", "application/x-tar")
		}
	}
	res, err := h.Transport.RoundTrip(req)
	if err != nil {
		return nil, &httpx.Error{Status: http.StatusBadGateway, Code: "agent_unreachable", Message: "Can't reach this host's agent: " + err.Error()}
	}
	return res, nil
}

// relay passes an agent's refusal on as it was sent, for the dialog to show.
func relay(w http.ResponseWriter, res *http.Response) {
	defer res.Body.Close()
	w.Header().Set("Content-Type", res.Header.Get("Content-Type"))
	w.WriteHeader(res.StatusCode)
	io.Copy(w, io.LimitReader(res.Body, 1<<20))
}

// agentError is an agent's refusal as an error.
func agentError(res *http.Response) error {
	defer res.Body.Close()
	var e struct {
		Error string `json:"error"`
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		return fmt.Errorf("%s", e.Error)
	}
	return fmt.Errorf("the agent answered %s", res.Status)
}

func ifCancelled(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// partly reports whether part of item n was skipped.
func partly(skipped []files.Skipped, n string) bool {
	for _, s := range skipped {
		if s.Name == n || strings.HasPrefix(s.Name, n+"/") {
			return true
		}
	}
	return false
}

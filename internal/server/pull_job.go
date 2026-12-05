package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"docklet/internal/hosts"
	"docklet/internal/httpx"
	"docklet/internal/jobs"
)

// PullRequest is the body of POST /api/hosts/{host}/pull: one image from the Pull
// dialog, or several from "Pull newer".
type PullRequest struct {
	Refs     []string `json:"refs"`
	Platform string   `json:"platform,omitempty"`
}

// PullLayer is one layer's progress, as the Pull dialog draws it.
type PullLayer struct {
	ID      string `json:"id"`
	Status  string `json:"status"`
	Current int64  `json:"current"`
	Total   int64  `json:"total"`
	Done    bool   `json:"done"`
}

// PullFailure is an image that couldn't be pulled. Same shape as a prune failure, so
// the notification can warn about it.
type PullFailure struct {
	Name    string `json:"name"`
	Message string `json:"message"`
}

// PullState is a pull job's Result. It changes while the job runs, so the dialog can
// draw each layer.
type PullState struct {
	Refs     []string      `json:"refs"`
	N        int           `json:"n"`                // index in Refs of the image being pulled
	Layers   []PullLayer   `json:"layers"`           // of that image
	Status   string        `json:"status,omitempty"` // Docker's last status line for it
	UpToDate bool          `json:"upToDate,omitempty"`
	Updated  []string      `json:"updated"` // images that got a newer version
	Current  []string      `json:"current"` // images that were already up to date
	Failed   []PullFailure `json:"failed,omitempty"`
}

func (s PullState) clone() PullState {
	s.Refs, s.Layers = slices.Clone(s.Refs), slices.Clone(s.Layers)
	s.Updated, s.Current, s.Failed = slices.Clone(s.Updated), slices.Clone(s.Current), slices.Clone(s.Failed)
	return s
}

// pullMsg is one line of Docker's pull progress.
type pullMsg struct {
	Status         string `json:"status"`
	ID             string `json:"id"`
	ProgressDetail struct {
		Current int64 `json:"current"`
		Total   int64 `json:"total"`
	} `json:"progressDetail"`
	Error       string `json:"error"`
	ErrorDetail struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
}

var (
	layerID    = regexp.MustCompile(`^[0-9a-f]{12}$`)
	layerDone  = regexp.MustCompile(`^(Pull complete|Already exists|Download complete)$`)
	upToDateRe = regexp.MustCompile(`^Status: Image is up to date`)
)

// apply folds one progress line into the state of the image being pulled. It returns
// Docker's error when the line is one.
func (s *PullState) apply(m pullMsg) error {
	if msg := m.ErrorDetail.Message; msg != "" {
		return errors.New(msg)
	}
	if m.Error != "" {
		return errors.New(m.Error)
	}
	switch {
	case upToDateRe.MatchString(m.Status):
		s.UpToDate, s.Status = true, strings.TrimPrefix(m.Status, "Status: ")
		return nil
	case strings.HasPrefix(m.Status, "Status: "), strings.HasPrefix(m.Status, "Digest: "):
		s.Status = strings.TrimPrefix(m.Status, "Status: ")
		return nil
	}
	// Layer lines have a 12-character hex id; the first "Pulling from x" line uses the tag.
	if !layerID.MatchString(m.ID) {
		if m.Status != "" {
			s.Status = m.Status
		}
		return nil
	}
	i := slices.IndexFunc(s.Layers, func(l PullLayer) bool { return l.ID == m.ID })
	if i < 0 {
		s.Layers = append(s.Layers, PullLayer{ID: m.ID})
		i = len(s.Layers) - 1
	}
	l := &s.Layers[i]
	l.Status = m.Status
	if m.Status == "Downloading" && m.ProgressDetail.Total > 0 {
		l.Current, l.Total = m.ProgressDetail.Current, m.ProgressDetail.Total
	}
	if m.Status == "Download complete" && l.Total > 0 {
		l.Current = l.Total
	}
	if layerDone.MatchString(m.Status) {
		l.Done = m.Status != "Download complete"
	}
	return nil
}

// totals is what the image being pulled has downloaded so far, out of what it needs.
// Layers already on the machine don't count.
func (s *PullState) totals() (have, total int64) {
	for _, l := range s.Layers {
		if l.Status == "Already exists" {
			continue
		}
		total += l.Total
		if l.Done {
			have += l.Total
		} else {
			have += l.Current
		}
	}
	return have, total
}

// parseRef splits "ghcr.io/owner/app:1.2" or "app@sha256:…" for /images/create.
// A missing tag means latest.
func parseRef(ref string) (image, tag, digest string) {
	r := strings.TrimSpace(ref)
	if i := strings.IndexByte(r, '@'); i >= 0 {
		return r[:i], "", r[i+1:]
	}
	if i := strings.LastIndexByte(r, ':'); i > strings.LastIndexByte(r, '/') {
		tag = r[i+1:]
		r = r[:i]
	}
	if tag == "" {
		tag = "latest"
	}
	return r, tag, ""
}

// refName is the name a pull is shown under: "nginx:latest", "app@sha256:…".
func refName(ref string) string {
	image, tag, digest := parseRef(ref)
	if digest != "" {
		return image + "@" + digest
	}
	return image + ":" + tag
}

const maxPullRefs = 200

// handlePullJob pulls one or more images as one job.
func (s *Server) handlePullJob(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostFor(w, r)
	if !ok {
		return
	}
	var req PullRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	var refs []string
	for _, ref := range req.Refs {
		ref = strings.TrimSpace(ref)
		switch {
		case ref == "":
			continue
		case strings.ContainsAny(ref, " \t\r\n") || len(ref) > 512:
			httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Image names can't contain spaces."))
			return
		}
		if name := refName(ref); !slices.Contains(refs, name) {
			refs = append(refs, name)
		}
	}
	if len(refs) == 0 {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Enter an image name, like nginx:1.27 or ghcr.io/owner/image:tag."))
		return
	}
	if len(refs) > maxPullRefs {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", fmt.Sprintf("Pull at most %d images at once.", maxPullRefs)))
		return
	}
	platform := strings.TrimSpace(req.Platform)
	title := "Pulling " + refs[0]
	if len(refs) > 1 {
		title = fmt.Sprintf("Pulling %d images", len(refs))
	}
	j := s.jobs.Start(jobs.Job{Host: h.ID, Kind: "pull", Title: title, Cancellable: true, IP: requestIP(r)},
		func(ctx context.Context, progress jobs.Progress) (jobs.Outcome, error) {
			return runPull(ctx, h, refs, platform, progress)
		})
	httpx.JSON(w, http.StatusAccepted, j)
}

// pullEvery is how often a pull's progress is published; Docker reports many times a second.
const pullEvery = 250 * time.Millisecond

// runPull pulls the images one after another through the agent's Docker passthrough.
func runPull(ctx context.Context, h *hosts.Host, refs []string, platform string, progress jobs.Progress) (jobs.Outcome, error) {
	st := PullState{Refs: refs, Updated: []string{}, Current: []string{}}
	var last time.Time
	publish := func(force bool) {
		if !force && time.Since(last) < pullEvery {
			return
		}
		last = time.Now()
		snap := st.clone()
		have, total := st.totals()
		part := 0.0
		if total > 0 {
			part = float64(have) / float64(total)
		}
		step := "Starting…"
		if total > 0 {
			step = humanBytes(have) + " of " + humanBytes(total)
		}
		if len(refs) > 1 {
			step = fmt.Sprintf("%s · %d of %d", refs[st.N], st.N+1, len(refs))
		}
		progress(func(j *jobs.Job) {
			j.Result, j.Step = snap, step
			j.Progress = (float64(st.N) + part) / float64(len(refs))
		})
	}
	var downloaded int64
	for i, ref := range refs {
		st.N, st.Layers, st.Status, st.UpToDate = i, nil, "", false
		publish(true)
		err := pullOne(ctx, h, ref, platform, func(m pullMsg) error {
			if err := st.apply(m); err != nil {
				return err
			}
			publish(false)
			return nil
		})
		if ctx.Err() != nil {
			return jobs.Outcome{}, errors.New("Docklet stopped before the pull finished")
		}
		switch {
		case err != nil:
			st.Failed = append(st.Failed, PullFailure{Name: ref, Message: err.Error()})
		case st.UpToDate:
			st.Current = append(st.Current, ref)
		default:
			st.Updated = append(st.Updated, ref)
			_, total := st.totals()
			downloaded += total
		}
	}
	publish(true)
	return pullOutcome(st, downloaded)
}

// pullOne runs one /images/create and hands each progress line to fn.
func pullOne(ctx context.Context, h *hosts.Host, ref, platform string, fn func(pullMsg) error) error {
	image, tag, digest := parseRef(ref)
	q := url.Values{}
	if digest != "" {
		q.Set("fromImage", image+"@"+digest)
	} else {
		q.Set("fromImage", image)
		q.Set("tag", tag)
	}
	if platform != "" {
		q.Set("platform", platform)
	}
	res, err := h.Do(ctx, http.MethodPost, "/docker/images/create?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var m pullMsg
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if err := fn(m); err != nil {
			return err
		}
	}
	return sc.Err()
}

// pullOutcome words the result: "Pulled nginx:1.27", "Pulled 2 of 3 images".
func pullOutcome(st PullState, downloaded int64) (jobs.Outcome, error) {
	n, failed := len(st.Refs), len(st.Failed)
	if n == 1 {
		if failed == 1 {
			return jobs.Outcome{}, errors.New(st.Failed[0].Message)
		}
		if len(st.Current) == 1 {
			return jobs.Outcome{Message: st.Refs[0] + " is up to date", Result: st}, nil
		}
		out := jobs.Outcome{Message: "Pulled " + st.Refs[0], Result: st}
		if downloaded > 0 {
			out.Detail = humanBytes(downloaded)
		}
		return out, nil
	}
	var why []string
	for _, f := range st.Failed {
		why = append(why, f.Name+": "+f.Message)
	}
	if failed == n {
		return jobs.Outcome{}, fmt.Errorf("Couldn't pull any of the %d images. %s", n, strings.Join(why, "; "))
	}
	out := jobs.Outcome{Message: fmt.Sprintf("Pulled %d images", n), Result: st}
	if failed > 0 {
		out.Message = fmt.Sprintf("Pulled %d of %d images", n-failed, n)
	}
	switch {
	case len(st.Updated) > 0:
		out.Detail = "Newer: " + strings.Join(st.Updated, ", ") + "."
	default:
		out.Detail = "All were up to date."
		if failed > 0 {
			out.Detail = "The others were up to date."
		}
	}
	if failed > 0 {
		out.Detail += " Couldn't pull " + strings.Join(why, "; ")
	}
	return out, nil
}

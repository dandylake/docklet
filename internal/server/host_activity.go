package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/hosts"
)

// A change made through the host proxy, as the activity log will record it.
type change struct {
	e activity.Entry
	// failures: a refused change is logged too, with the reason.
	failures bool
	// fill completes the entry from the response headers; false skips it.
	fill func(http.Header, *activity.Entry) bool
}

// fileChanges are the single Files operations the agent serves directly, and what
// the activity log calls them. Longer ones run as jobs (file_jobs.go).
var fileChanges = map[string]string{
	"PUT fs/write":    "Saved file",
	"POST fs/mkdir":   "Created folder",
	"POST fs/newfile": "Created file",
	"POST fs/rename":  "Renamed",
	"POST fs/chmod":   "Changed permissions",
}

// containerVerbs are POST /containers/{id}/<verb> and what the log calls them.
var containerVerbs = map[string]string{
	"start":   "Started",
	"stop":    "Stopped",
	"restart": "Restarted",
	"pause":   "Paused",
	"unpause": "Resumed",
	"kill":    "Killed",
	"rename":  "Renamed container",
}

var (
	apiVersion = regexp.MustCompile(`^v[\d.]+/`)
	imageID    = regexp.MustCompile(`^(sha256:)?[0-9a-f]{12,64}$`)
)

// maxCommand is how much of a console command the log keeps.
const maxCommand = 500

// hostChange tells what a request through the host proxy changes, or nil for one
// that changes nothing (or isn't logged). Names are looked up now, before the
// change: a removed container's name can't be asked afterwards.
func (s *Server) hostChange(r *http.Request, h *hosts.Host) *change {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return nil
	}
	rest := r.PathValue("rest")
	if action, ok := fileChanges[r.Method+" "+rest]; ok {
		q := r.URL.Query()
		return &change{e: activity.Entry{Type: "files", Action: action, Target: FileTarget(q.Get("t"), q.Get("path")), Detail: fileDetail(r)}}
	}
	if strings.HasPrefix(rest, "fs/upload") && (r.Method == http.MethodPost || r.Method == http.MethodPatch) {
		// Only the request that finishes an upload names it.
		return &change{e: activity.Entry{Type: "files", Action: "Uploaded file"}, fill: func(hdr http.Header, e *activity.Entry) bool {
			t, p := hdr.Get(agent.HeaderUploadedT), hdr.Get(agent.HeaderUploadedPath)
			e.Target = FileTarget(t, p)
			if hdr.Get(agent.HeaderUploadedReplaced) == "1" {
				e.Detail = "Replaced the file that was there."
			}
			return p != ""
		}}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	ctr := func(id string) string { return containerName(ctx, h, id) }
	seg := strings.Split(rest, "/")
	if r.Method == http.MethodPost && len(seg) == 3 && seg[0] == "containers" && seg[2] == "exec" {
		var body agent.ExecRequest
		peekJSON(r, &body)
		cmd := strings.TrimSpace(body.Cmd)
		if cmd == "" {
			return nil
		}
		return &change{failures: true, e: activity.Entry{Type: "containers", Action: "Ran command", Target: ctr(seg[1]), Detail: clip(activity.MaskCommand(cmd), maxCommand)}}
	}

	p, ok := strings.CutPrefix(rest, "docker/")
	if !ok {
		return nil
	}
	p = apiVersion.ReplaceAllString(p, "")
	seg = strings.Split(p, "/")
	q := r.URL.Query()
	e := activity.Entry{Type: "containers"}
	switch {
	case r.Method == http.MethodPost && len(seg) == 3 && seg[0] == "containers" && containerVerbs[seg[2]] != "":
		e.Action, e.Target = containerVerbs[seg[2]], ctr(seg[1])
		switch seg[2] {
		case "rename":
			e.Detail = "To " + q.Get("name") + "."
		case "kill":
			if sig := q.Get("signal"); sig != "" {
				e.Detail = "Signal " + sig + "."
			}
		}
	case r.Method == http.MethodDelete && len(seg) == 2 && seg[0] == "containers":
		e.Action, e.Target = "Removed container", ctr(seg[1])
		var parts []string
		if truthy(q.Get("force")) {
			parts = append(parts, "forced")
		}
		if truthy(q.Get("v")) {
			parts = append(parts, "with its anonymous volumes")
		}
		e.Detail = sentence(strings.Join(parts, ", "))
	case r.Method == http.MethodDelete && len(seg) >= 2 && seg[0] == "images":
		e.Action, e.Target = "Removed image", imageName(ctx, h, strings.Join(seg[1:], "/"))
		if truthy(q.Get("force")) {
			e.Detail = "Forced."
		}
	case r.Method == http.MethodPost && p == "volumes/create":
		var body struct{ Name, Driver string }
		peekJSON(r, &body)
		e.Action, e.Target = "Created volume", body.Name
		if body.Name == "" {
			e.Target = "anonymous volume"
		}
		if body.Driver != "" && body.Driver != "local" {
			e.Detail = "Driver " + body.Driver + "."
		}
	case r.Method == http.MethodDelete && len(seg) == 2 && seg[0] == "volumes":
		e.Action, e.Target = "Removed volume", seg[1]
	case r.Method == http.MethodPost && p == "networks/create":
		var body struct{ Name, Driver string }
		peekJSON(r, &body)
		e.Action, e.Target = "Created network", body.Name
		if body.Driver != "" {
			e.Detail = "Driver " + body.Driver + "."
		}
	case r.Method == http.MethodDelete && len(seg) == 2 && seg[0] == "networks":
		e.Action, e.Target = "Removed network", networkName(ctx, h, seg[1])
	case r.Method == http.MethodPost && len(seg) == 3 && seg[0] == "networks" && (seg[2] == "connect" || seg[2] == "disconnect"):
		var body struct{ Container string }
		peekJSON(r, &body)
		e.Action = "Connected to network"
		if seg[2] == "disconnect" {
			e.Action = "Disconnected from network"
		}
		e.Target, e.Detail = ctr(body.Container), "Network "+networkName(ctx, h, seg[1])+"."
	default:
		return nil
	}
	return &change{e: e, failures: true}
}

// containerName is a container's name, or its short ID if it can't be found.
func containerName(ctx context.Context, h *hosts.Host, id string) string {
	var v struct{ Name string }
	if id != "" && h.GetJSON(ctx, "/docker/containers/"+url.PathEscape(id)+"/json", &v) == nil && v.Name != "" {
		return strings.TrimPrefix(v.Name, "/")
	}
	return shortID(id)
}

// imageName is what a removed image is called: the reference used, or for an ID
// its one tag, else the short ID.
func imageName(ctx context.Context, h *hosts.Host, ref string) string {
	if !imageID.MatchString(ref) {
		return ref
	}
	var v struct{ RepoTags []string }
	if h.GetJSON(ctx, "/docker/images/"+url.PathEscape(ref)+"/json", &v) == nil && len(v.RepoTags) == 1 {
		return v.RepoTags[0]
	}
	return shortID(ref)
}

func networkName(ctx context.Context, h *hosts.Host, id string) string {
	var v struct{ Name string }
	if h.GetJSON(ctx, "/docker/networks/"+url.PathEscape(id), &v) == nil && v.Name != "" {
		return v.Name
	}
	return shortID(id)
}

// shortID shortens a 64-hex ID to Docker's 12; names stay as they are.
func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 && imageID.MatchString(id) {
		return id[:12]
	}
	return id
}

func truthy(v string) bool { return v == "1" || v == "true" }

// sentence capitalises s and ends it with a full stop; "" stays "".
func sentence(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

// clip shortens s to n runes, marking the cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

// peekJSON decodes a JSON request body and puts it back for the proxy.
func peekJSON(r *http.Request, v any) {
	if r.Body == nil {
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(b))
	if err == nil && len(b) <= 1<<20 {
		_ = json.Unmarshal(b, v)
	}
}

// changeWriter logs a change before the browser hears the outcome: on a success
// as soon as the status is known (a console command streams for minutes after),
// and on a failure once its short body, which has the reason, has been read.
type changeWriter struct {
	http.ResponseWriter
	status  int
	ok      func(http.Header)
	failed  func() // nil: failures aren't logged
	holding bool   // a failure's body is being kept until it's logged
	body    bytes.Buffer
}

// maxHeld is how much of a failure's body is held back; longer ones are logged
// with what came so far.
const maxHeld = 64 << 10

func (w *changeWriter) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	w.status = code
	switch {
	case code >= 200 && code < 300:
		w.ok(w.Header())
	case code >= 400 && w.failed != nil:
		w.holding = true
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *changeWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.holding {
		w.body.Write(b)
		if w.body.Len() > maxHeld {
			w.release()
		}
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

// release logs the held failure and sends it on.
func (w *changeWriter) release() {
	if !w.holding {
		return
	}
	w.holding = false
	w.failed()
	w.ResponseWriter.WriteHeader(w.status)
	_, _ = w.ResponseWriter.Write(w.body.Bytes())
}

// FlushError flushes the real writer, except while a failure is held: that would
// send a 200 before the status.
func (w *changeWriter) FlushError() error {
	if w.holding {
		return nil
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap lets http.ResponseController reach the real writer.
func (w *changeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// reason is a failure's message: the agent's {"error"} or Docker's {"message"}.
func (w *changeWriter) reason() string {
	var e struct{ Error, Message string }
	_ = json.Unmarshal(w.body.Bytes(), &e)
	msg := strings.TrimSpace(e.Error + e.Message)
	if msg == "" {
		msg = http.StatusText(w.status)
	}
	if !strings.HasSuffix(msg, ".") {
		msg += "."
	}
	// Docker's messages start in lower case.
	if r, n := utf8.DecodeRuneInString(msg); unicode.IsLower(r) {
		msg = string(unicode.ToUpper(r)) + msg[n:]
	}
	return clip(msg, 300)
}

// proxyChange forwards a request that makes a change, and logs it.
func (s *Server) proxyChange(w http.ResponseWriter, r *http.Request, h *hosts.Host, ch *change, proxy http.Handler) {
	ch.e.Who, ch.e.Host, ch.e.IP = "admin", s.names.Name(h.ID), requestIP(r)
	cw := &changeWriter{ResponseWriter: w, ok: func(hdr http.Header) {
		e := ch.e
		if ch.fill != nil && !ch.fill(hdr, &e) {
			return
		}
		e.Result = "ok"
		s.act.Add(e)
	}}
	if ch.failures {
		cw.failed = func() {
			e := ch.e
			e.Result = "failed"
			if e.Action == "Ran command" { // keep the command, add why it didn't run
				e.Detail += " · " + cw.reason()
			} else {
				e.Detail = cw.reason()
			}
			s.act.Add(e)
		}
	}
	proxy.ServeHTTP(cw, r)
	cw.release()
}

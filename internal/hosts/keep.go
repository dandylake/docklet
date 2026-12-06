package hosts

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"time"
)

// HeaderOfflineSince marks an answer kept from before a host went offline: the time
// its link closed, RFC 3339. Pages show it under the Remote host offline banner.
const HeaderOfflineSince = "Docklet-Offline-Since"

// keptReads are the list reads whose last good answers a remote host keeps, by agent
// path and query: what the dashboard and the lists show.
var keptReads = map[string]bool{
	"/status":                       true,
	"/attention":                    true,
	"/containers":                   true,
	"/events/recent?n=50":           true,
	"/docker/images/json":           true,
	"/docker/volumes":               true,
	"/docker/networks":              true,
	"/docker/containers/json?all=1": true,
}

// keepMax is the largest answer kept; a bigger one isn't.
const keepMax = 8 << 20

// keptAnswer is a list read's last good answer.
type keptAnswer struct {
	body        []byte
	contentType string
	at          time.Time
}

func keepKey(req *http.Request) (string, bool) {
	if req.Method != http.MethodGet {
		return "", false
	}
	k := req.URL.Path
	if req.URL.RawQuery != "" {
		k += "?" + req.URL.RawQuery
	}
	return k, keptReads[k]
}

// keep passes res through, keeping a copy of a good answer to a list read as it's
// read. The memory goes with the panel: after a restart an offline host has none.
func (r *Remote) keep(req *http.Request, res *http.Response) *http.Response {
	key, ok := keepKey(req)
	if !ok || res.StatusCode != http.StatusOK {
		return res
	}
	res.Body = &keeper{rc: res.Body, done: func(b []byte) {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.answers == nil {
			r.answers = map[string]keptAnswer{}
		}
		r.answers[key] = keptAnswer{body: b, contentType: res.Header.Get("Content-Type"), at: time.Now()}
	}}
	return res
}

// keeper copies a body as it's read, and hands the copy over once it was read whole.
type keeper struct {
	rc   io.ReadCloser
	buf  bytes.Buffer
	over bool
	done func([]byte)
}

func (k *keeper) Read(p []byte) (int, error) {
	n, err := k.rc.Read(p)
	if !k.over {
		if k.buf.Len()+n > keepMax {
			k.over = true
			k.buf = bytes.Buffer{}
		} else {
			k.buf.Write(p[:n])
		}
	}
	if err == io.EOF && !k.over && k.done != nil {
		k.done(bytes.Clone(k.buf.Bytes()))
		k.done = nil
	}
	return n, err
}

func (k *keeper) Close() error { return k.rc.Close() }

// kept is the last good answer to req, marked with when the host went offline; nil
// if there's none.
func (r *Remote) kept(req *http.Request) *http.Response {
	key, ok := keepKey(req)
	if !ok {
		return nil
	}
	r.mu.Lock()
	a, found := r.answers[key]
	since := r.lastSeen
	r.mu.Unlock()
	if !found {
		return nil
	}
	h := http.Header{"Cache-Control": {"no-store"}, HeaderOfflineSince: {since.UTC().Format(time.RFC3339)}}
	if a.contentType != "" {
		h.Set("Content-Type", a.contentType)
	}
	return &http.Response{
		Status:        "200 OK",
		StatusCode:    http.StatusOK,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        h,
		Body:          io.NopCloser(bytes.NewReader(a.body)),
		ContentLength: int64(len(a.body)),
		Request:       req,
	}
}

// IsKept reports whether res is a kept answer rather than a live one.
func IsKept(res *http.Response) bool {
	return res != nil && strings.TrimSpace(res.Header.Get(HeaderOfflineSince)) != ""
}

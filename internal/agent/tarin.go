package agent

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"docklet/internal/files"
	"docklet/internal/httpx"
)

// POST /fs/untar writes a tar stream into a folder: the receiving end of a copy or
// move between hosts, which the panel runs by reading a tar from one agent
// (GET /fs/download?format=tar) and sending it here.
//
// The query names the folder (t, dir), the items the stream holds (name, repeated:
// what's checked against what's already there), the conflict rule (fail, skip or
// overwrite, as for copies on one host) and, for progress, the totals the panel
// counted at the source (files, bytes). With check=1 nothing is read: the answer
// says whether the copy can go ahead, as 409 "exists" or {"replaced": n}.
//
// The work streams back as a Files job's NDJSON lines. Owners in the stream are kept.
func (a *Agent) untarRoutes() {
	a.mux.HandleFunc("POST /fs/untar", a.handleUntar)
}

// UntarCheck is POST /fs/untar?check=1's answer.
type UntarCheck struct {
	Replaced int `json:"replaced"`
}

func (a *Agent) handleUntar(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	names := q["name"]
	if len(names) == 0 {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Nothing selected."))
		return
	}
	for _, n := range names {
		if files.ValidName(n) != nil {
			httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Items are names in one folder, not paths."))
			return
		}
	}
	conflict, err := parseConflict(q.Get("conflict"))
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	to, err := files.Clean(q.Get("dir"))
	if err != nil {
		httpx.Fail(w, fsError(err))
		return
	}
	dst, err := a.openLocation(r.Context(), q.Get("t"))
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	defer dst.done()
	if e, err := dst.Stat(r.Context(), to); err != nil {
		httpx.Fail(w, fsError(err))
		return
	} else if !e.IsDir() {
		httpx.Fail(w, fsError(&files.PathError{Op: "copy", Path: to, Err: files.ErrNotDir}))
		return
	}
	replaced := 0
	if conflict != files.Skip {
		have, err := dst.Existing(r.Context(), to, names)
		if err != nil {
			httpx.Fail(w, fsError(err))
			return
		}
		if len(have) > 0 && conflict == files.Fail {
			ex := newExists(have).(*existsError)
			httpx.JSON(w, http.StatusConflict, map[string]any{"code": "exists", "names": ex.names, "count": ex.count, "error": ex.Error()})
			return
		}
		replaced = len(have)
	}
	if q.Get("check") == "1" {
		httpx.JSON(w, http.StatusOK, UntarCheck{Replaced: replaced})
		return
	}
	if conflict == files.Fail {
		conflict = files.Overwrite // nothing was there; anything new meanwhile is replaced
	}
	totalFiles, _ := strconv.Atoi(q.Get("files"))
	totalBytes, _ := strconv.ParseInt(q.Get("bytes"), 10, 64)

	lines := make(chan any, 64)
	errc := make(chan error, 1)
	p := &jobProgress{lines: lines, every: 250 * time.Millisecond}
	go func() {
		p.total(totalFiles, totalBytes)
		res, err := dst.TarIn(r.Context(), to, r.Body, files.TarInOptions{Conflict: conflict, KeepOwner: true,
			Progress: func(n int64) { p.update(func(l *FileJobLine) { l.Bytes = n }) }})
		if err != nil {
			msg := err.Error()
			var he *httpx.Error
			if errors.As(fsError(err), &he) {
				msg = he.Message
			}
			p.send(FileJobLine{T: "error", Error: msg})
		} else {
			p.flush()
			p.send(FileJobLine{T: "end", Result: &FileJobResult{Op: "copy", Files: res.Files, Bytes: res.Bytes, Skipped: res.Skipped, Replaced: replaced}})
		}
		errc <- nil
	}()
	ndjson(w, r, lines, errc)
}

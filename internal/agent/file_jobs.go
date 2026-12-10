package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"docklet/internal/files"
	"docklet/internal/httpx"
)

// FileJobRequest is the body of the Files job routes: POST /fs/copy, /fs/move,
// /fs/delete, /fs/extract and /fs/compress. The items are Names in the folder Dir of
// location T: what's selected in one folder of the explorer.
type FileJobRequest struct {
	T     string   `json:"t"`
	Dir   string   `json:"dir"`
	Names []string `json:"names"` // extract: the one archive
	// To is where copy, move and extract write; extract defaults to the archive's folder.
	To *FileDest `json:"to,omitempty"`
	// Conflict, for copy, move and extract: "fail" (the default; the answer lists the
	// names already there, so the page can ask), "skip" or "overwrite".
	Conflict string `json:"conflict,omitempty"`
	// Name is the archive to make (compress), or a new folder to extract into.
	Name string `json:"name,omitempty"`
	// Format, for compress: zip, tar.gz or tar.
	Format string `json:"format,omitempty"`
}

// FileDest is a folder in a location.
type FileDest struct {
	T   string `json:"t"`
	Dir string `json:"dir"`
}

// FileJobLine is one line of a Files job's NDJSON stream.
type FileJobLine struct {
	T          string         `json:"t"` // total, progress, end, error
	Bytes      int64          `json:"bytes,omitempty"`
	Files      int            `json:"files,omitempty"`
	TotalBytes int64          `json:"totalBytes,omitempty"`
	TotalFiles int            `json:"totalFiles,omitempty"`
	Step       string         `json:"step,omitempty"`
	Result     *FileJobResult `json:"result,omitempty"`
	Error      string         `json:"error,omitempty"`
}

// FileJobResult is what a Files job did.
type FileJobResult struct {
	Op      string          `json:"op"`
	Files   int             `json:"files"` // written, or deleted
	Bytes   int64           `json:"bytes"`
	Skipped []files.Skipped `json:"skipped,omitempty"`
	Failed  []FileFailure   `json:"failed,omitempty"`
	// Kept lists items a move left in place because parts of them weren't copied.
	Kept []string `json:"kept,omitempty"`
	// Output is the archive made, or the folder extracted into.
	Output string `json:"output,omitempty"`
	// Replaced counts the items that were there and were overwritten (folders merge).
	Replaced int `json:"replaced,omitempty"`
}

// FileFailure is an item a job couldn't handle.
type FileFailure struct {
	Name  string `json:"name"`
	Error string `json:"error"`
}

func (a *Agent) fileJobRoutes() {
	a.mux.HandleFunc("POST /fs/copy", a.fileJob(a.prepareCopy))
	a.mux.HandleFunc("POST /fs/move", a.fileJob(a.prepareMove))
	a.mux.HandleFunc("POST /fs/delete", a.fileJob(a.prepareDelete))
	a.mux.HandleFunc("POST /fs/extract", a.fileJob(a.prepareExtract))
	a.mux.HandleFunc("POST /fs/compress", a.fileJob(a.prepareCompress))
}

// jobRun does a job's work once it's been checked, reporting through p.
type jobRun func(ctx context.Context, p *jobProgress) (*FileJobResult, error)

// fileJob checks a request (answering problems as plain HTTP errors, so the page
// can show them in the dialog) and then streams the work as NDJSON. Closing the
// request cancels it, except deletes, which always finish.
func (a *Agent) fileJob(prepare func(ctx context.Context, req FileJobRequest) (jobRun, func(), error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req FileJobRequest
		if err := httpx.Decode(r, &req); err != nil {
			httpx.Fail(w, err)
			return
		}
		if len(req.Names) == 0 {
			httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Nothing selected."))
			return
		}
		for _, n := range req.Names {
			if files.ValidName(n) != nil {
				httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Items are names in one folder, not paths."))
				return
			}
		}
		dir, err := files.Clean(req.Dir)
		if err != nil {
			httpx.Fail(w, fsError(err))
			return
		}
		req.Dir = dir
		run, done, err := prepare(r.Context(), req)
		if err != nil {
			var ex *existsError
			if errors.As(err, &ex) {
				httpx.JSON(w, http.StatusConflict, map[string]any{"code": "exists", "names": ex.names, "count": ex.count,
					"error": ex.Error()})
				return
			}
			httpx.Fail(w, fsError(err))
			return
		}
		defer done()
		lines := make(chan any, 64)
		errc := make(chan error, 1)
		p := &jobProgress{lines: lines, every: 250 * time.Millisecond}
		go func() {
			res, err := run(r.Context(), p)
			if err != nil {
				msg := err.Error()
				var he *httpx.Error
				if errors.As(fsError(err), &he) {
					msg = he.Message
				}
				p.send(FileJobLine{T: "error", Error: msg})
			} else {
				p.flush()
				p.send(FileJobLine{T: "end", Result: res})
			}
			errc <- nil
		}()
		ndjson(w, r, lines, errc)
	}
}

// existsError lists items already at the destination.
type existsError struct {
	names []string
	count int
}

func (e *existsError) Error() string {
	if e.count == 1 {
		return e.names[0] + " is already there."
	}
	return fmt.Sprintf("%d items are already there.", e.count)
}

func newExists(names []string) error {
	e := &existsError{names: names, count: len(names)}
	if len(e.names) > 20 {
		e.names = e.names[:20]
	}
	return e
}

// jobProgress sends a job's lines: totals once, progress at most every 250 ms.
type jobProgress struct {
	lines chan<- any
	every time.Duration
	mu    sync.Mutex
	last  time.Time
	cur   FileJobLine
	dirty bool
}

// send queues a line, waiting if the stream is behind; a stream that has gone away
// (the request ended) never blocks the work.
func (p *jobProgress) send(l FileJobLine) {
	select {
	case p.lines <- l:
	case <-time.After(5 * time.Second):
	}
}

func (p *jobProgress) total(files int, bytes int64) {
	p.send(FileJobLine{T: "total", TotalFiles: files, TotalBytes: bytes})
}

func (p *jobProgress) update(fn func(l *FileJobLine)) {
	p.mu.Lock()
	fn(&p.cur)
	p.cur.T, p.dirty = "progress", true
	if time.Since(p.last) < p.every {
		p.mu.Unlock()
		return
	}
	l := p.cur
	p.last, p.dirty = time.Now(), false
	p.mu.Unlock()
	select {
	case p.lines <- l:
	default: // behind: the next one carries it
	}
}

func (p *jobProgress) flush() {
	p.mu.Lock()
	l, dirty := p.cur, p.dirty
	p.dirty = false
	p.mu.Unlock()
	if dirty {
		p.send(l)
	}
}

// ---- copy and move ----

type transfer struct {
	src, dst *opened
	dir, to  string
	names    []string
	conflict files.Conflict
	replaced int // items already there that "overwrite" replaces
}

func (a *Agent) prepareTransfer(ctx context.Context, req FileJobRequest, verb string) (*transfer, func(), error) {
	if req.To == nil {
		return nil, nil, httpx.Errorf(http.StatusBadRequest, "invalid", "Choose where to "+verb+" to.")
	}
	to, err := files.Clean(req.To.Dir)
	if err != nil {
		return nil, nil, err
	}
	conflict, err := parseConflict(req.Conflict)
	if err != nil {
		return nil, nil, err
	}
	src, err := a.openLocation(ctx, req.T)
	if err != nil {
		return nil, nil, err
	}
	dst := src
	if req.To.T != req.T {
		if dst, err = a.openLocation(ctx, req.To.T); err != nil {
			src.done()
			return nil, nil, err
		}
	}
	done := func() {
		src.done()
		if dst != src {
			dst.done()
		}
	}
	fail := func(err error) (*transfer, func(), error) { done(); return nil, nil, err }
	if files.IsProtected(dst.Location) || verb == "move" && files.IsProtected(src.Location) {
		return fail(files.ErrProtected)
	}
	if e, err := dst.Stat(ctx, to); err != nil {
		return fail(err)
	} else if !e.IsDir() {
		return fail(&files.PathError{Op: verb, Path: to, Err: files.ErrNotDir})
	}
	for _, n := range req.Names {
		p := path.Join(req.Dir, n)
		if _, err := src.Stat(ctx, p); err != nil {
			return fail(err)
		}
		if src.ref == dst.ref && (to == p || strings.HasPrefix(to, p+"/")) {
			return fail(httpx.Errorf(http.StatusBadRequest, "into_itself", "A folder can't be "+map[string]string{"copy": "copied", "move": "moved"}[verb]+" into itself."))
		}
	}
	if src.ref == dst.ref && to == req.Dir {
		return fail(httpx.Errorf(http.StatusBadRequest, "same_folder", "That's the folder they're already in. Choose another one."))
	}
	replaced := 0
	if conflict != files.Skip {
		have, err := dst.Existing(ctx, to, req.Names)
		if err != nil {
			return fail(err)
		}
		if len(have) > 0 && conflict == files.Fail {
			return fail(newExists(have))
		}
		replaced = len(have)
	}
	if conflict == files.Fail {
		conflict = files.Overwrite // nothing is there; anything new meanwhile is replaced
	}
	return &transfer{src: src, dst: dst, dir: req.Dir, to: to, names: req.Names, conflict: conflict, replaced: replaced}, done, nil
}

func parseConflict(s string) (files.Conflict, error) {
	switch s {
	case "", "fail":
		return files.Fail, nil
	case "skip":
		return files.Skip, nil
	case "overwrite":
		return files.Overwrite, nil
	}
	return 0, httpx.Errorf(http.StatusBadRequest, "invalid", "conflict must be fail, skip or overwrite.")
}

func (a *Agent) prepareCopy(ctx context.Context, req FileJobRequest) (jobRun, func(), error) {
	t, done, err := a.prepareTransfer(ctx, req, "copy")
	if err != nil {
		return nil, nil, err
	}
	return func(ctx context.Context, p *jobProgress) (*FileJobResult, error) {
		return t.copy(ctx, p, "copy")
	}, done, nil
}

// copy streams the items from src to dst as tar, keeping their owners.
func (t *transfer) copy(ctx context.Context, p *jobProgress, op string) (*FileJobResult, error) {
	var count Count
	for _, n := range t.names {
		e, err := t.src.Stat(ctx, path.Join(t.dir, n))
		if err != nil {
			return nil, err
		}
		if e.Type == "dir" {
			c := countTree(ctx, t.src, path.Join(t.dir, n))
			count.Files, count.Bytes = count.Files+c.Files, count.Bytes+c.Bytes
		} else {
			count.Files++
			count.Bytes += e.Size
		}
	}
	p.total(count.Files, count.Bytes)
	r, err := t.src.TarOut(ctx, t.dir, t.names)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	res, err := t.dst.TarIn(ctx, t.to, r, files.TarInOptions{Conflict: t.conflict, KeepOwner: true,
		Progress: func(n int64) { p.update(func(l *FileJobLine) { l.Bytes = n }) }})
	if err != nil {
		return nil, err
	}
	return &FileJobResult{Op: op, Files: res.Files, Bytes: res.Bytes, Skipped: res.Skipped, Replaced: t.replaced}, nil
}

func (a *Agent) prepareMove(ctx context.Context, req FileJobRequest) (jobRun, func(), error) {
	t, done, err := a.prepareTransfer(ctx, req, "move")
	if err != nil {
		return nil, nil, err
	}
	return func(ctx context.Context, p *jobProgress) (*FileJobResult, error) {
		if t.src.ref == t.dst.ref {
			return t.rename(ctx, p)
		}
		res, err := t.copy(ctx, p, "move")
		if err != nil {
			return nil, err
		}
		// Only items copied whole are removed from where they were.
		for _, n := range t.names {
			partial := false
			for _, s := range res.Skipped {
				partial = partial || s.Name == n || strings.HasPrefix(s.Name, n+"/")
			}
			if partial {
				res.Kept = append(res.Kept, n)
				continue
			}
			if err := t.src.Remove(context.WithoutCancel(ctx), path.Join(t.dir, n)); err != nil {
				res.Failed = append(res.Failed, FileFailure{Name: n, Error: fsError(err).Error()})
			}
		}
		return res, nil
	}, done, nil
}

// rename moves items within one location: no data is copied.
func (t *transfer) rename(ctx context.Context, p *jobProgress) (*FileJobResult, error) {
	res := &FileJobResult{Op: "move"}
	p.total(len(t.names), 0)
	for i, n := range t.names {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		from, to := path.Join(t.dir, n), path.Join(t.to, n)
		if _, err := t.dst.Stat(ctx, to); err == nil {
			if t.conflict == files.Skip {
				res.Skipped = append(res.Skipped, files.Skipped{Name: n, Why: "already exists"})
				continue
			}
			if err := t.dst.Remove(ctx, to); err != nil {
				res.Failed = append(res.Failed, FileFailure{Name: n, Error: fsError(err).Error()})
				continue
			}
			res.Replaced++
		}
		if err := t.src.Rename(ctx, from, to); err != nil {
			res.Failed = append(res.Failed, FileFailure{Name: n, Error: fsError(err).Error()})
			continue
		}
		res.Files++
		p.update(func(l *FileJobLine) { l.Files = i + 1 })
	}
	return res, nil
}

// ---- delete ----

func (a *Agent) prepareDelete(ctx context.Context, req FileJobRequest) (jobRun, func(), error) {
	loc, err := a.openLocation(ctx, req.T)
	if err != nil {
		return nil, nil, err
	}
	if files.IsProtected(loc.Location) {
		loc.done()
		return nil, nil, files.ErrProtected
	}
	return func(ctx context.Context, p *jobProgress) (*FileJobResult, error) {
		// A delete always finishes: half a delete is worse than a whole one.
		ctx = context.WithoutCancel(ctx)
		res := &FileJobResult{Op: "delete"}
		p.total(len(req.Names), 0)
		for i, n := range req.Names {
			p.update(func(l *FileJobLine) { l.Files, l.Step = i, n })
			if err := loc.Remove(ctx, path.Join(req.Dir, n)); err != nil {
				res.Failed = append(res.Failed, FileFailure{Name: n, Error: fsError(err).Error()})
				continue
			}
			res.Files++
		}
		return res, nil
	}, loc.done, nil
}

// ---- archives ----

func (a *Agent) prepareExtract(ctx context.Context, req FileJobRequest) (jobRun, func(), error) {
	if len(req.Names) != 1 {
		return nil, nil, httpx.Errorf(http.StatusBadRequest, "invalid", "Extract one archive at a time.")
	}
	name := req.Names[0]
	format, ok := files.FormatOf(name)
	if !ok {
		return nil, nil, httpx.Errorf(http.StatusBadRequest, "not_archive", name+" isn't an archive Docklet can open (zip, tar, tar.gz, tar.bz2, gz or bz2).")
	}
	conflict, err := parseConflict(req.Conflict)
	if err != nil {
		return nil, nil, err
	}
	dest := FileDest{T: req.T, Dir: req.Dir}
	if req.To != nil {
		dest = *req.To
	}
	t, done, err := a.prepareTransfer(ctx, FileJobRequest{T: req.T, Dir: req.Dir, Names: req.Names, To: &dest, Conflict: "overwrite"}, "extract")
	if err != nil && !isSameFolder(err) {
		return nil, nil, err
	}
	if t == nil { // extracting next to the archive: allowed
		src, err := a.openLocation(ctx, req.T)
		if err != nil {
			return nil, nil, err
		}
		to, _ := files.Clean(dest.Dir)
		t, done = &transfer{src: src, dst: src, dir: req.Dir, to: to, names: req.Names}, src.done
	}
	t.replaced = 0 // counted below against what the archive holds
	fail := func(err error) (jobRun, func(), error) { done(); return nil, nil, err }
	archive := path.Join(req.Dir, name)
	summary, err := summarize(ctx, t.src, archive, format)
	if err != nil {
		return fail(err)
	}
	target := t.to
	if req.Name != "" {
		if err := files.ValidName(req.Name); err != nil {
			return fail(err)
		}
		target = path.Join(t.to, req.Name)
		if _, err := t.dst.Stat(ctx, target); err == nil {
			return fail(newExists([]string{req.Name}))
		}
	} else if conflict != files.Skip {
		have, err := t.dst.Existing(ctx, t.to, summary.Top)
		if err != nil {
			return fail(err)
		}
		if len(have) > 0 && conflict == files.Fail {
			return fail(newExists(have))
		}
		t.replaced = len(have)
	}
	if free, _, ok := t.dst.Free(ctx); ok && uint64(summary.Size) > free {
		return fail(httpx.Errorf(http.StatusInsufficientStorage, "no_space",
			fmt.Sprintf("Extracting needs %s and only %s is free there.", humanSize(summary.Size), humanSize(int64(free)))))
	}
	if conflict == files.Fail {
		conflict = files.Overwrite
	}
	return func(ctx context.Context, p *jobProgress) (*FileJobResult, error) {
		p.total(summary.Files, summary.Size)
		if req.Name != "" {
			if err := t.dst.Mkdir(ctx, target); err != nil {
				return nil, err
			}
		}
		rc, _, err := t.src.Open(ctx, archive)
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		tr, err := files.ToTar(ctx, rc, name, format)
		if err != nil {
			return nil, err
		}
		defer tr.Close()
		res, err := t.dst.TarIn(ctx, target, tr, files.TarInOptions{Conflict: conflict,
			Progress: func(n int64) { p.update(func(l *FileJobLine) { l.Bytes = n }) }})
		if err != nil {
			return nil, err
		}
		return &FileJobResult{Op: "extract", Files: res.Files, Bytes: res.Bytes, Skipped: res.Skipped, Output: target, Replaced: t.replaced}, nil
	}, done, nil
}

func isSameFolder(err error) bool {
	var he *httpx.Error
	return errors.As(err, &he) && he.Code == "same_folder"
}

func summarize(ctx context.Context, loc files.Location, p string, f files.Format) (files.Summary, error) {
	rc, _, err := loc.Open(ctx, p)
	if err != nil {
		return files.Summary{}, err
	}
	defer rc.Close()
	s, err := files.Summarize(ctx, rc, path.Base(p), f)
	if errors.Is(err, files.ErrInvalid) {
		return s, httpx.Errorf(http.StatusBadRequest, "bad_archive", path.Base(p)+" is damaged or isn't really an archive.")
	}
	return s, err
}

func (a *Agent) prepareCompress(ctx context.Context, req FileJobRequest) (jobRun, func(), error) {
	f := files.Format(req.Format)
	if !files.Writable(f) {
		return nil, nil, httpx.Errorf(http.StatusBadRequest, "invalid", "Docklet makes zip, tar.gz and tar archives.")
	}
	if err := files.ValidName(req.Name); err != nil {
		return nil, nil, err
	}
	loc, err := a.openLocation(ctx, req.T)
	if err != nil {
		return nil, nil, err
	}
	if files.IsProtected(loc.Location) {
		loc.done()
		return nil, nil, files.ErrProtected
	}
	out := path.Join(req.Dir, req.Name)
	if _, err := loc.Stat(ctx, out); err == nil {
		loc.done()
		return nil, nil, newExists([]string{req.Name})
	}
	for _, n := range req.Names {
		if _, err := loc.Stat(ctx, path.Join(req.Dir, n)); err != nil {
			loc.done()
			return nil, nil, err
		}
	}
	return func(ctx context.Context, p *jobProgress) (*FileJobResult, error) {
		var count Count
		for _, n := range req.Names {
			e, _ := loc.Stat(ctx, path.Join(req.Dir, n))
			if e.Type == "dir" {
				c := countTree(ctx, loc, path.Join(req.Dir, n))
				count.Files, count.Bytes = count.Files+c.Files, count.Bytes+c.Bytes
			} else {
				count.Files, count.Bytes = count.Files+1, count.Bytes+e.Size
			}
		}
		p.total(count.Files, count.Bytes)
		src, err := loc.TarOut(ctx, req.Dir, req.Names)
		if err != nil {
			return nil, err
		}
		defer src.Close()
		read := &countingReader{r: src, fn: func(n int64) { p.update(func(l *FileJobLine) { l.Bytes = n }) }}
		pr, pw := io.Pipe()
		go func() { pw.CloseWithError(files.FromTar(ctx, pw, read, f)) }()
		e, err := loc.Write(ctx, out, pr, files.WriteOptions{Create: true})
		pr.CloseWithError(errors.New("stopped"))
		if err != nil {
			loc.Remove(context.WithoutCancel(ctx), out) // no half-written archive
			return nil, err
		}
		return &FileJobResult{Op: "compress", Files: count.Files, Bytes: e.Size, Output: out}, nil
	}, loc.done, nil
}

// countingReader reports how much has been read through it.
type countingReader struct {
	r  io.Reader
	n  int64
	fn func(int64)
}

func (c *countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.n += int64(n)
	if n > 0 {
		c.fn(c.n)
	}
	return n, err
}

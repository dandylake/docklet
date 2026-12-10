package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"time"

	"docklet/internal/files"
	"docklet/internal/httpx"
)

// DefaultChunk is the largest chunk an upload takes: under the 100 MB a proxy such as
// Cloudflare allows per request.
const DefaultChunk = 50 << 20

// Response headers naming a finished upload, which the panel uses for its activity log.
const (
	HeaderUploadedT    = "Docklet-Uploaded-Location"
	HeaderUploadedPath = "Docklet-Uploaded-Path"
	// HeaderUploadedReplaced is "1" when the upload replaced a file that was there.
	HeaderUploadedReplaced = "Docklet-Uploaded-Replaced"
)

func (a *Agent) uploadRoutes() {
	a.mux.HandleFunc("POST /fs/upload", a.handleUploadCreate)
	a.mux.HandleFunc("PATCH /fs/upload/{id}", a.withUpload(a.handleUploadChunk))
	a.mux.HandleFunc("HEAD /fs/upload/{id}", a.withUpload(a.handleUploadHead))
	a.mux.HandleFunc("DELETE /fs/upload/{id}", a.withUpload(a.handleUploadCancel))
}

// uploads is the session store, opened in the state folder on first use.
func (a *Agent) uploads() *files.Uploads {
	a.fs.mu.Lock()
	defer a.fs.mu.Unlock()
	if a.fs.uploads != nil {
		return a.fs.uploads
	}
	dir := filepath.Join(os.TempDir(), "docklet-uploads")
	if a.fs.cfg.StateDir != "" {
		dir = filepath.Join(a.fs.cfg.StateDir, "uploads")
	}
	u, err := files.OpenUploads(dir)
	if err != nil {
		a.log.Warn("uploads can't be kept between restarts", "dir", dir, "err", err)
		u, _ = files.OpenUploads(filepath.Join(os.TempDir(), "docklet-uploads"))
	}
	a.fs.uploads = u
	return u
}

// UploadRequest starts an upload: POST /fs/upload.
type UploadRequest struct {
	T         string `json:"t"`
	Dir       string `json:"dir"`
	Name      string `json:"name"` // may hold subfolders, for dropped folders
	Size      int64  `json:"size"`
	MTime     int64  `json:"mtime"`
	Overwrite bool   `json:"overwrite"`
}

// UploadState answers create, chunk and cancel requests.
type UploadState struct {
	ID        string       `json:"id"`
	Offset    int64        `json:"offset"`
	Size      int64        `json:"size"`
	ChunkSize int64        `json:"chunkSize"`
	Done      bool         `json:"done,omitempty"`
	Entry     *files.Entry `json:"entry,omitempty"` // once done
}

func (a *Agent) handleUploadCreate(w http.ResponseWriter, r *http.Request) {
	var req UploadRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	if err := a.createUpload(w, r, req); err != nil {
		var ex *existsError
		if errors.As(err, &ex) {
			httpx.JSON(w, http.StatusConflict, map[string]any{"code": "exists", "names": ex.names, "count": ex.count, "error": ex.Error()})
			return
		}
		httpx.Fail(w, fsError(err))
	}
}

func (a *Agent) createUpload(w http.ResponseWriter, r *http.Request, req UploadRequest) error {
	ctx := r.Context()
	dir, err := files.Clean(req.Dir)
	if err != nil {
		return err
	}
	name, ok := files.SafeName(req.Name)
	if !ok || req.Size < 0 || path.Base(name) == "." {
		return httpx.Errorf(http.StatusBadRequest, "invalid", "That isn't a valid file name or size.")
	}
	if files.ValidName(path.Base(name)) != nil || len(path.Base(name)) > len(files.PartialPrefix) && path.Base(name)[:len(files.PartialPrefix)] == files.PartialPrefix {
		return httpx.Errorf(http.StatusBadRequest, "invalid", "That isn't a valid file name.")
	}
	loc, err := a.openLocation(ctx, req.T)
	if err != nil {
		return err
	}
	defer loc.done()
	if files.IsProtected(loc.Location) {
		return files.ErrProtected
	}
	if e, err := loc.Stat(ctx, dir); err != nil {
		return err
	} else if !e.IsDir() {
		return &files.PathError{Op: "upload", Path: dir, Err: files.ErrNotDir}
	}
	target := path.Join(dir, name)
	if e, err := loc.Stat(ctx, target); err == nil {
		if e.IsDir() {
			return &files.PathError{Op: "upload", Path: target, Err: files.ErrIsDir}
		}
		if !req.Overwrite {
			return newExists([]string{name})
		}
	}
	host, direct := loc.Location.(*files.Host)
	u := a.uploads().Find(loc.ref.String(), dir, name, req.Size, req.MTime)
	if u != nil && u.Staged == direct { // the volume is reached another way now: start over
		a.dropUpload(ctx, u)
		u = nil
	}
	offset := int64(0)
	if u != nil {
		u.Overwrite = req.Overwrite
		a.uploads().Save(u)
		offset = a.uploadOffset(u, host)
	} else {
		have := req.Size
		if free, _, ok := loc.Free(ctx); ok && uint64(have) > free {
			return httpx.Errorf(http.StatusInsufficientStorage, "no_space",
				fmt.Sprintf("%s needs %s and only %s is free there.", path.Base(name), humanSize(req.Size), humanSize(int64(free))))
		}
		// Folders of a dropped folder are made up front: the partial file goes in them.
		if sub := path.Dir(target); sub != dir {
			if err := mkdirAll(ctx, loc, sub); err != nil {
				return err
			}
		}
		u = &files.Upload{T: loc.ref.String(), Dir: dir, Name: name, Size: req.Size, MTime: req.MTime, Overwrite: req.Overwrite, Staged: !direct}
		if err := a.uploads().Add(u); err != nil {
			return err
		}
		var f *os.File
		if direct {
			f, err = host.OpenPartial(u.Partial())
		} else {
			f, err = os.OpenFile(a.uploads().StagedPath(u.ID), os.O_RDWR|os.O_CREATE, 0o600)
		}
		if err != nil {
			a.uploads().Forget(u.ID)
			return err
		}
		f.Close()
	}
	st := UploadState{ID: u.ID, Offset: offset, Size: u.Size, ChunkSize: a.fs.cfg.ChunkSize}
	if offset == u.Size { // empty, or all there before a reload
		e, replaced, err := a.finishUpload(ctx, u, loc)
		if err != nil {
			return err
		}
		st.Done, st.Entry = true, &e
		uploaded(w, u, replaced)
	}
	w.Header().Set("Upload-Offset", strconv.FormatInt(st.Offset, 10))
	httpx.JSON(w, http.StatusCreated, st)
	return nil
}

func mkdirAll(ctx context.Context, loc *opened, dir string) error {
	if h, ok := loc.Location.(*files.Host); ok {
		return h.MkdirAll(ctx, dir)
	}
	if dir == "/" {
		return nil
	}
	if e, err := loc.Stat(ctx, dir); err == nil {
		if !e.IsDir() {
			return &files.PathError{Op: "mkdir", Path: dir, Err: files.ErrNotDir}
		}
		return nil
	}
	if err := mkdirAll(ctx, loc, path.Dir(dir)); err != nil {
		return err
	}
	if err := loc.Mkdir(ctx, dir); err != nil && !errors.Is(err, files.ErrExists) {
		return err
	}
	return nil
}

func uploaded(w http.ResponseWriter, u *files.Upload, replaced bool) {
	w.Header().Set(HeaderUploadedT, u.T)
	w.Header().Set(HeaderUploadedPath, u.Target())
	if replaced {
		w.Header().Set(HeaderUploadedReplaced, "1")
	}
}

// uploadOffset is how much has arrived: the partial file's size.
func (a *Agent) uploadOffset(u *files.Upload, host *files.Host) int64 {
	if u.Staged {
		fi, err := os.Stat(a.uploads().StagedPath(u.ID))
		if err != nil {
			return 0
		}
		return fi.Size()
	}
	if host == nil {
		return 0
	}
	return host.PartialSize(u.Partial())
}

type uploadHandler func(w http.ResponseWriter, r *http.Request, u *files.Upload, loc *opened) error

// withUpload finds the session and opens its location.
func (a *Agent) withUpload(fn uploadHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := a.uploads().Get(r.PathValue("id"))
		if u == nil {
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_upload", "That upload has finished, was cancelled, or expired."))
			return
		}
		loc, err := a.openLocation(r.Context(), u.T)
		if err != nil {
			httpx.Fail(w, err)
			return
		}
		defer loc.done()
		if _, direct := loc.Location.(*files.Host); direct == u.Staged {
			httpx.Fail(w, httpx.Errorf(http.StatusConflict, "upload_moved", "This volume is reached differently since the upload began. Start it again."))
			return
		}
		if err := fn(w, r, u, loc); err != nil {
			httpx.Fail(w, fsError(err))
		}
	}
}

func (a *Agent) handleUploadHead(w http.ResponseWriter, r *http.Request, u *files.Upload, loc *opened) error {
	host, _ := loc.Location.(*files.Host)
	w.Header().Set("Upload-Offset", strconv.FormatInt(a.uploadOffset(u, host), 10))
	w.Header().Set("Upload-Length", strconv.FormatInt(u.Size, 10))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	return nil
}

// handleUploadChunk appends one chunk at Upload-Offset. A chunk cut off midway keeps
// what arrived; HEAD then says where to go on.
func (a *Agent) handleUploadChunk(w http.ResponseWriter, r *http.Request, u *files.Upload, loc *opened) error {
	if !u.TryLock() {
		return httpx.Errorf(http.StatusConflict, "busy", "Another chunk of this upload is still arriving.")
	}
	defer u.Unlock()
	host, _ := loc.Location.(*files.Host)
	cur := a.uploadOffset(u, host)
	w.Header().Set("Upload-Offset", strconv.FormatInt(cur, 10))
	at, err := strconv.ParseInt(r.Header.Get("Upload-Offset"), 10, 64)
	if err != nil || at != cur {
		httpx.JSON(w, http.StatusConflict, map[string]any{"code": "offset", "offset": cur,
			"error": fmt.Sprintf("The upload is at byte %d, not %s.", cur, r.Header.Get("Upload-Offset"))})
		return nil
	}
	n := r.ContentLength
	switch {
	case n < 0:
		return httpx.Errorf(http.StatusLengthRequired, "no_length", "Chunks need a Content-Length.")
	case n > a.fs.cfg.ChunkSize:
		return httpx.Errorf(http.StatusRequestEntityTooLarge, "chunk_too_large", fmt.Sprintf("Chunks are at most %s.", humanSize(a.fs.cfg.ChunkSize)))
	case cur+n > u.Size:
		return httpx.Errorf(http.StatusRequestEntityTooLarge, "past_end", "That chunk goes past the end of the file.")
	}
	var f *os.File
	if u.Staged {
		f, err = os.OpenFile(a.uploads().StagedPath(u.ID), os.O_RDWR, 0)
	} else {
		f, err = host.OpenPartial(u.Partial())
	}
	if err != nil {
		if os.IsNotExist(err) {
			return httpx.Errorf(http.StatusGone, "no_upload", "The upload's partial file is gone. Start it again.")
		}
		return err
	}
	if _, err := f.Seek(cur, io.SeekStart); err != nil {
		f.Close()
		return err
	}
	_, cerr := io.Copy(f, io.LimitReader(r.Body, n))
	if err := f.Close(); err != nil && cerr == nil {
		cerr = err
	}
	a.uploads().Save(u)
	if cerr != nil {
		return httpx.Errorf(http.StatusBadRequest, "chunk_cut", "The chunk was cut off: "+cerr.Error())
	}
	off := cur + n
	w.Header().Set("Upload-Offset", strconv.FormatInt(off, 10))
	st := UploadState{ID: u.ID, Offset: off, Size: u.Size, ChunkSize: a.fs.cfg.ChunkSize}
	if off < u.Size {
		httpx.JSON(w, http.StatusOK, st)
		return nil
	}
	e, replaced, err := a.finishUpload(r.Context(), u, loc)
	if err != nil {
		return err
	}
	st.Done, st.Entry = true, &e
	uploaded(w, u, replaced)
	httpx.JSON(w, http.StatusCreated, st)
	return nil
}

// finishUpload puts the file in place and ends the session. replaced says a file
// was there and was overwritten.
func (a *Agent) finishUpload(ctx context.Context, u *files.Upload, loc *opened) (e files.Entry, replaced bool, err error) {
	if u.Overwrite {
		_, serr := loc.Stat(ctx, u.Target())
		replaced = serr == nil
	}
	if host, ok := loc.Location.(*files.Host); ok && !u.Staged {
		e, err = host.FinishPartial(ctx, u.Partial(), u.Target(), u.Overwrite)
	} else {
		var f *os.File
		if f, err = os.Open(a.uploads().StagedPath(u.ID)); err != nil {
			return e, false, err
		}
		e, err = loc.Write(ctx, u.Target(), f, files.WriteOptions{Create: !u.Overwrite, Size: u.Size})
		f.Close()
	}
	if err != nil {
		return e, false, err
	}
	a.uploads().Forget(u.ID)
	return e, replaced, nil
}

func (a *Agent) handleUploadCancel(w http.ResponseWriter, r *http.Request, u *files.Upload, loc *opened) error {
	if !u.TryLock() {
		return httpx.Errorf(http.StatusConflict, "busy", "A chunk of this upload is still arriving.")
	}
	defer u.Unlock()
	a.dropUpload(r.Context(), u)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// dropUpload removes a session and whatever arrived.
func (a *Agent) dropUpload(ctx context.Context, u *files.Upload) {
	if !u.Staged {
		if loc, err := a.openLocation(ctx, u.T); err == nil {
			if host, ok := loc.Location.(*files.Host); ok {
				host.Remove(ctx, u.Partial())
			}
			loc.done()
		}
	}
	a.uploads().Forget(u.ID)
}

// reapUploads drops uploads untouched for a day, now and then hourly.
func (a *Agent) reapUploads(ctx context.Context) {
	reap := func() {
		for _, u := range a.uploads().Expired() {
			if u.TryLock() {
				a.dropUpload(ctx, u)
				u.Unlock()
			}
		}
	}
	reap()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			reap()
		}
	}
}

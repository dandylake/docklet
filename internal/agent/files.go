package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"docklet/internal/docker"
	"docklet/internal/files"
	"docklet/internal/httpx"
)

// NamedDir is a host folder offered in Files.
type NamedDir struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// FilesConfig sets up the Files routes.
type FilesConfig struct {
	Roots  []NamedDir // DOCKLET_ROOTS
	Stacks string     // DOCKLET_STACKS, offered as "stacks" when it exists
	// MaxEdit is the largest file the editor opens, in bytes.
	MaxEdit int64
	// VolumesDir, when set, is where this process sees Docker's volumes folder, if not
	// at the path Docker reports.
	VolumesDir string
	// HelperImage runs helper containers for volumes this process can't reach, when
	// Docklet's own image can't be found (it isn't running in a container).
	HelperImage string
	// HelperIdle is how long an unused helper is kept; 0 means 10 minutes.
	HelperIdle time.Duration
	// StateDir keeps upload sessions, and the bytes of uploads into containers.
	StateDir string
	// ChunkSize is the largest upload chunk; 0 means DefaultChunk.
	ChunkSize int64
}

// fileState is the agent's Files state.
type fileState struct {
	cfg     FilesConfig
	mu      sync.Mutex
	roots   map[string]*files.Host // opened on first use
	helpers *helpers
	uploads *files.Uploads
	probeMu sync.Mutex
	probed  map[string]bool // container id → can be browsed
}

// EnableFiles turns on the Files routes. Without it they still serve volumes and
// containers, with no host folders.
func (a *Agent) EnableFiles(cfg FilesConfig) {
	if cfg.MaxEdit <= 0 {
		cfg.MaxEdit = 5 << 20
	}
	if cfg.HelperIdle <= 0 {
		cfg.HelperIdle = 10 * time.Minute
	}
	if cfg.ChunkSize <= 0 {
		cfg.ChunkSize = DefaultChunk
	}
	a.fs.cfg = cfg
	a.fs.mu.Lock()
	a.fs.uploads = nil // opened in StateDir on first use
	a.fs.mu.Unlock()
	a.fs.helpers.idle = cfg.HelperIdle
	a.fs.helpers.fallback = cfg.HelperImage
}

func (a *Agent) fileRoutes() {
	a.fs = &fileState{roots: map[string]*files.Host{}, probed: map[string]bool{},
		helpers: newHelpers(a.dc, a.log)}
	a.fs.cfg.MaxEdit, a.fs.cfg.ChunkSize = 5<<20, DefaultChunk
	a.mux.HandleFunc("GET /fs/locations", a.handleLocations)
	a.mux.HandleFunc("GET /fs/list", a.fsHandler(a.handleList))
	a.mux.HandleFunc("GET /fs/stat", a.fsHandler(a.handleFsStat))
	a.mux.HandleFunc("GET /fs/read", a.fsHandler(a.handleRead))
	a.mux.HandleFunc("PUT /fs/write", a.fsHandler(a.handleWrite))
	a.mux.HandleFunc("POST /fs/mkdir", a.fsHandler(a.handleMkdir))
	a.mux.HandleFunc("POST /fs/newfile", a.fsHandler(a.handleNewFile))
	a.mux.HandleFunc("POST /fs/rename", a.fsHandler(a.handleRename))
	a.mux.HandleFunc("POST /fs/chmod", a.fsHandler(a.handleChmod))
	a.fileJobRoutes()
	a.uploadRoutes()
	a.downloadRoutes()
	a.searchRoutes()
	a.untarRoutes()
}

// ---- locations ----

// LocationRef is how the API names a location: "host:files", "vol:pg_data", "ctr:<id>".
type LocationRef struct{ Kind, Name string }

// ParseLocation reads a location reference.
func ParseLocation(t string) (LocationRef, error) {
	kind, name, ok := strings.Cut(t, ":")
	if !ok || name == "" || (kind != "host" && kind != "vol" && kind != "ctr") || strings.ContainsAny(name, "/\x00") {
		return LocationRef{}, httpx.Errorf(http.StatusBadRequest, "bad_location", "Unknown location "+strconv.Quote(t)+".")
	}
	return LocationRef{kind, name}, nil
}

func (r LocationRef) String() string { return r.Kind + ":" + r.Name }

// opened is a location ready for one request.
type opened struct {
	files.Location
	ref     LocationRef
	display string // the real path shown for "/" ("/data", the volume's mount point); "" for containers
	release func()
}

func (o *opened) done() {
	if o.release != nil {
		o.release()
	}
}

// RealPath is where p is on its machine, for the status bar and Move to: the
// location's name never appears in it (known issue 2 of the mockups).
func (o *opened) RealPath(p string) string {
	if o.display == "" {
		return p
	}
	return path.Join(o.display, p)
}

func (a *Agent) hostDirs() []NamedDir {
	dirs := append([]NamedDir(nil), a.fs.cfg.Roots...)
	if s := a.fs.cfg.Stacks; s != "" {
		taken := false
		for _, d := range dirs {
			taken = taken || d.Name == "stacks" || path.Clean(d.Path) == path.Clean(s)
		}
		if fi, err := os.Stat(s); err == nil && fi.IsDir() && !taken {
			dirs = append(dirs, NamedDir{"stacks", s})
		}
	}
	return dirs
}

// openLocation opens t for one request. Call done when finished.
func (a *Agent) openLocation(ctx context.Context, t string) (*opened, error) {
	ref, err := ParseLocation(t)
	if err != nil {
		return nil, err
	}
	switch ref.Kind {
	case "host":
		for _, d := range a.hostDirs() {
			if d.Name != ref.Name {
				continue
			}
			a.fs.mu.Lock()
			defer a.fs.mu.Unlock()
			h := a.fs.roots[d.Name]
			if h == nil {
				if h, err = files.OpenHost("host", d.Path); err != nil {
					return nil, httpx.Errorf(http.StatusNotFound, "no_folder", fmt.Sprintf("The folder %s (%s) can't be opened: %v.", d.Name, d.Path, errors.Unwrap(err)))
				}
				a.fs.roots[d.Name] = h
			}
			return &opened{Location: h, ref: ref, display: d.Path}, nil
		}
		return nil, httpx.Errorf(http.StatusNotFound, "no_location", "There's no folder called "+ref.Name+" on this host.")
	case "vol":
		o, err := a.openVolume(ctx, ref)
		// Docklet's state: its account, sessions and hosts' credentials.
		if s := a.self(ctx); err == nil && s != nil && s.Volume == ref.Name {
			o.Location = files.Protected(o.Location)
		}
		return o, err
	default:
		c, err := files.OpenContainer(ctx, a.dc, ref.Name)
		if err != nil {
			return nil, fsError(err)
		}
		o := &opened{Location: c, ref: ref}
		if _, ok := a.partOf(ctx, c.ID()); ok {
			o.Location = files.Protected(c)
		}
		return o, nil
	}
}

type volumeJSON struct {
	Name       string            `json:"Name"`
	Driver     string            `json:"Driver"`
	Mountpoint string            `json:"Mountpoint"`
	Options    map[string]string `json:"Options"`
	Labels     map[string]string `json:"Labels"`
}

// openVolume opens a volume's folder directly when this process can see it, and
// through a helper container when it can't (Docker Desktop, rootless Docker, or
// Docklet without the volumes mount).
func (a *Agent) openVolume(ctx context.Context, ref LocationRef) (*opened, error) {
	var v volumeJSON
	if err := a.dc.JSON(ctx, http.MethodGet, "/volumes/"+url.PathEscape(ref.Name), nil, nil, &v); err != nil {
		var de *docker.Error
		if errors.As(err, &de) && de.Status == http.StatusNotFound {
			return nil, httpx.Errorf(http.StatusNotFound, "no_location", "There's no volume called "+ref.Name+".")
		}
		return nil, dockerError(err)
	}
	if dir := a.volumeDir(v); dir != "" {
		if h, err := files.OpenHost("vol", dir); err == nil {
			return &opened{Location: h, ref: ref, display: v.Mountpoint, release: func() { h.Close() }}, nil
		}
	}
	id, release, err := a.fs.helpers.get(ctx, v.Name)
	if err != nil {
		return nil, err
	}
	c, err := files.OpenContainerDir(ctx, a.dc, id, "vol", helperMount)
	if err != nil {
		release()
		return nil, fsError(err)
	}
	return &opened{Location: c, ref: ref, display: v.Mountpoint, release: release}, nil
}

// volumeDir is where this process can reach a volume's files, or "". Only plain
// local volumes qualify: others (NFS, bind options, plugins) are mounted only while
// a container uses them.
func (a *Agent) volumeDir(v volumeJSON) string {
	if v.Driver != "local" || len(v.Options) > 0 || v.Mountpoint == "" {
		return ""
	}
	dir := v.Mountpoint
	if vd := a.fs.cfg.VolumesDir; vd != "" {
		root := a.DockerRootDir()
		if root == "" {
			root = "/var/lib/docker"
		}
		rest, ok := strings.CutPrefix(dir, path.Join(root, "volumes")+"/")
		if !ok {
			return ""
		}
		dir = path.Join(vd, rest)
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return ""
	}
	return dir
}

// Locations is GET /fs/locations: the Locations panel.
type Locations struct {
	Folders    []FolderLocation    `json:"folders"`
	Volumes    []VolumeLocation    `json:"volumes"`
	Containers []ContainerLocation `json:"containers"`
	// Docker is why volumes and containers are missing: Docker can't be reached. Host
	// folders don't need it, so they're still listed.
	Docker string `json:"docker,omitempty"`
}

type FolderLocation struct {
	T     string `json:"t"`
	Name  string `json:"name"`
	Path  string `json:"path"`
	Free  uint64 `json:"free,omitempty"`
	Total uint64 `json:"total,omitempty"`
	Error string `json:"error,omitempty"`
}

type VolumeLocation struct {
	T      string `json:"t"`
	Name   string `json:"name"`
	Driver string `json:"driver"`
	Size   int64  `json:"size"` // -1 while unknown: only unused volumes' sizes are kept
	// InUse says whether any container, running or not, mounts it.
	InUse bool `json:"inUse"`
	// Project is the compose project that made it, if any.
	Project string `json:"project,omitempty"`
}

type ContainerLocation struct {
	T       string `json:"t"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	Project string `json:"project,omitempty"`
	// Browsable is false when the container has no find or stat; nil while unknown.
	Browsable *bool `json:"browsable"`
}

func (a *Agent) handleLocations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	out := Locations{Folders: []FolderLocation{}, Volumes: []VolumeLocation{}, Containers: []ContainerLocation{}}
	for _, d := range a.hostDirs() {
		f := FolderLocation{T: "host:" + d.Name, Name: d.Name, Path: d.Path}
		if o, err := a.openLocation(ctx, f.T); err != nil {
			f.Error = err.Error()
		} else {
			f.Free, f.Total, _ = o.Free(ctx)
			o.done()
		}
		out.Folders = append(out.Folders, f)
	}
	var vols struct{ Volumes []volumeJSON }
	err := a.dc.JSON(ctx, http.MethodGet, "/volumes", nil, nil, &vols)
	var all []docker.ContainerSummary
	if err == nil {
		all, err = a.dc.Containers(ctx, true)
	}
	if err != nil {
		var un *docker.Unreachable
		if !errors.As(err, &un) {
			httpx.Fail(w, dockerError(err))
			return
		}
		out.Docker = un.Error()
		httpx.JSON(w, http.StatusOK, out)
		return
	}
	used := map[string]bool{}
	for _, c := range all {
		if c.Labels[HelperLabel] == "true" {
			continue
		}
		for _, m := range c.Mounts {
			if m.Type == "volume" {
				used[m.Name] = true
			}
		}
	}
	// Calculated disk usage keeps the sizes of unused volumes, the ones it offers to
	// prune; the others stay unknown here.
	sizes := map[string]int64{}
	a.usageMu.Lock()
	if a.usage != nil {
		for _, it := range a.usage.Volumes.Items {
			sizes[it.Name] = it.Size
		}
	}
	a.usageMu.Unlock()
	for _, v := range vols.Volumes {
		size, ok := sizes[v.Name]
		if !ok || used[v.Name] {
			size = -1
		}
		out.Volumes = append(out.Volumes, VolumeLocation{T: "vol:" + v.Name, Name: v.Name, Driver: v.Driver, Size: size, InUse: used[v.Name],
			Project: v.Labels["com.docker.compose.project"]})
	}
	sort.Slice(out.Volumes, func(i, j int) bool { return out.Volumes[i].Name < out.Volumes[j].Name })
	for _, s := range all {
		if s.Labels[HelperLabel] == "true" || s.State != "running" {
			continue
		}
		name := ""
		if len(s.Names) > 0 {
			name = strings.TrimPrefix(s.Names[0], "/")
		}
		out.Containers = append(out.Containers, ContainerLocation{T: "ctr:" + s.ID, ID: s.ID, Name: name, Image: s.Image,
			Project: s.Labels["com.docker.compose.project"]})
	}
	var wg sync.WaitGroup
	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	sem := make(chan struct{}, 8)
	for i := range out.Containers {
		wg.Add(1)
		go func(c *ContainerLocation) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c.Browsable = a.probe(pctx, c.ID)
		}(&out.Containers[i])
	}
	wg.Wait()
	sort.Slice(out.Containers, func(i, j int) bool { return out.Containers[i].Name < out.Containers[j].Name })
	httpx.JSON(w, http.StatusOK, out)
}

// probe says whether a container can be browsed, remembering the answer per container.
func (a *Agent) probe(ctx context.Context, id string) *bool {
	a.fs.probeMu.Lock()
	ok, seen := a.fs.probed[id]
	a.fs.probeMu.Unlock()
	if seen {
		return &ok
	}
	c, err := files.OpenContainer(ctx, a.dc, id)
	if err == nil {
		_, err = c.Stat(ctx, "/")
	}
	switch {
	case err == nil:
		ok = true
	case errors.Is(err, files.ErrNoTools):
		ok = false
	default:
		return nil // stopped meanwhile, slow, or unreachable: unknown
	}
	a.fs.probeMu.Lock()
	a.fs.probed[id] = ok
	a.fs.probeMu.Unlock()
	return &ok
}

// ---- requests ----

// fsRequest is a Files request with its location open and its path checked.
type fsRequest struct {
	loc  *opened
	path string
	q    url.Values
}

func (a *Agent) fsHandler(fn func(w http.ResponseWriter, r *http.Request, req fsRequest) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		p, err := files.Clean(q.Get("path"))
		if err != nil {
			httpx.Fail(w, fsError(err))
			return
		}
		loc, err := a.openLocation(r.Context(), q.Get("t"))
		if err != nil {
			httpx.Fail(w, err)
			return
		}
		defer loc.done()
		if err := fn(w, r, fsRequest{loc: loc, path: p, q: q}); err != nil {
			httpx.Fail(w, fsError(err))
		}
	}
}

// Listing is GET /fs/list.
type Listing struct {
	Path    string        `json:"path"`
	Real    string        `json:"real"` // the real path, for the status bar
	Entries []files.Entry `json:"entries"`
}

func (a *Agent) handleList(w http.ResponseWriter, r *http.Request, req fsRequest) error {
	es, err := req.loc.List(r.Context(), req.path)
	if err != nil {
		return err
	}
	if es == nil {
		es = []files.Entry{}
	}
	sort.Slice(es, func(i, j int) bool { return es[i].Name < es[j].Name })
	httpx.JSON(w, http.StatusOK, Listing{Path: req.path, Real: req.loc.RealPath(req.path), Entries: es})
	return nil
}

// StatResult is GET /fs/stat. With deep=1 it counts what's inside a folder; with
// archive=1 it says what an archive holds, for the Extract dialog.
type StatResult struct {
	files.Entry
	Real    string       `json:"real"`
	Deep    *Count       `json:"deep,omitempty"`
	Archive *ArchiveInfo `json:"archive,omitempty"`
}

// ArchiveInfo is what an archive holds once unpacked. Error says why it couldn't
// be read (damaged, or reading took too long); the counts are then zero.
type ArchiveInfo struct {
	Format string `json:"format"`
	files.Summary
	Error string `json:"error,omitempty"`
}

// Count is what a folder holds. Partial is set when counting stopped early.
type Count struct {
	Files   int   `json:"files"`
	Dirs    int   `json:"dirs"`
	Bytes   int64 `json:"bytes"`
	Partial bool  `json:"partial,omitempty"`
}

// Counting stops at these, so the Delete dialog never waits long.
const (
	countMaxFiles = 100_000
	countMaxTime  = 5 * time.Second
)

func (a *Agent) handleFsStat(w http.ResponseWriter, r *http.Request, req fsRequest) error {
	e, err := req.loc.Stat(r.Context(), req.path)
	if err != nil {
		return err
	}
	out := StatResult{Entry: e, Real: req.loc.RealPath(req.path)}
	if r.URL.Query().Get("deep") == "1" && e.Type == "dir" {
		c := countTree(r.Context(), req.loc, req.path)
		out.Deep = &c
	}
	if f, ok := files.FormatOf(e.Name); ok && r.URL.Query().Get("archive") == "1" && e.Type == "file" {
		ctx, cancel := context.WithTimeout(r.Context(), countMaxTime)
		s, err := summarize(ctx, req.loc, req.path, f)
		slow := errors.Is(ctx.Err(), context.DeadlineExceeded)
		cancel()
		out.Archive = &ArchiveInfo{Format: string(f), Summary: s}
		if err != nil {
			out.Archive.Summary = files.Summary{}
			out.Archive.Error = fsError(err).Error()
			if slow {
				out.Archive.Error = "It's too large to look inside quickly."
			}
		}
	}
	httpx.JSON(w, http.StatusOK, out)
	return nil
}

// countTree counts files, folders and bytes under dir. Links are counted, not followed.
func countTree(ctx context.Context, loc files.Location, dir string) Count {
	ctx, cancel := context.WithTimeout(ctx, countMaxTime)
	defer cancel()
	var c Count
	queue := []string{dir}
	for len(queue) > 0 {
		if ctx.Err() != nil || c.Files+c.Dirs >= countMaxFiles {
			c.Partial = true
			return c
		}
		d := queue[0]
		queue = queue[1:]
		es, err := loc.List(ctx, d)
		if err != nil {
			if ctx.Err() != nil {
				c.Partial = true
				return c
			}
			continue
		}
		for _, e := range es {
			if e.Type == "dir" {
				c.Dirs++
				queue = append(queue, path.Join(d, e.Name))
			} else {
				c.Files++
				c.Bytes += e.Size
			}
		}
	}
	return c
}

// EditCap is the largest editor limit a browser can ask for: Settings' largest choice.
const EditCap = 50 << 20

// editCeiling is the most the editor reads or saves: the cap, or the configured
// limit when that's larger (DOCKLET_MAX_EDIT_MB).
func (a *Agent) editCeiling() int64 { return max(EditCap, a.fs.cfg.MaxEdit) }

func (a *Agent) handleRead(w http.ResponseWriter, r *http.Request, req fsRequest) error {
	q := r.URL.Query()
	if n, _ := strconv.Atoi(q.Get("tail")); n > 0 {
		t, err := files.TailText(r.Context(), req.loc, req.path, min(n, 10_000))
		if err != nil {
			return err
		}
		httpx.JSON(w, http.StatusOK, t)
		return nil
	}
	limit := a.fs.cfg.MaxEdit
	if n, err := strconv.ParseInt(q.Get("max"), 10, 64); err == nil && n > 0 { // Settings · General's editor limit
		limit = min(n, a.editCeiling())
	}
	t, err := files.ReadText(r.Context(), req.loc, req.path, limit, q.Get("force") == "1")
	switch {
	case errors.Is(err, files.ErrTooLarge):
		httpx.JSON(w, http.StatusRequestEntityTooLarge, map[string]any{"code": "too_large", "entry": t.Entry, "limit": limit,
			"error": fmt.Sprintf("%s is larger than the editor's limit of %s.", path.Base(req.path), humanSize(limit))})
		return nil
	case errors.Is(err, files.ErrBinary):
		httpx.JSON(w, http.StatusUnsupportedMediaType, map[string]any{"code": "binary", "entry": t.Entry,
			"error": path.Base(req.path) + " looks like a binary file."})
		return nil
	case err != nil:
		return err
	}
	httpx.JSON(w, http.StatusOK, ReadResult{Text: t, Stack: a.stackOf(req.loc, req.path)})
	return nil
}

// ReadResult is GET /fs/read: the text, and what the editor can do with it.
type ReadResult struct {
	files.Text
	// Stack is set for the Compose file of a project in the stacks folder.
	Stack *StackFile `json:"stack,omitempty"`
}

// WriteRequest is the body of PUT /fs/write.
type WriteRequest struct {
	Text     string `json:"text"`
	Encoding string `json:"encoding"` // as read; "" is UTF-8
	EOL      string `json:"eol"`      // LF or CRLF; "" keeps the text's own
}

// Saved answers a save.
type Saved struct {
	Version string      `json:"version"`
	Entry   files.Entry `json:"entry"`
}

// handleWrite saves editor text. If-Match must carry the version the editor read;
// a file changed since gets 409 with its current version.
//
// Saving is held to the editor's ceiling rather than the browser's limit: a file
// opened under a larger limit must still save after the limit is lowered.
func (a *Agent) handleWrite(w http.ResponseWriter, r *http.Request, req fsRequest) error {
	match := r.Header.Get("If-Match")
	if match == "" {
		return httpx.Errorf(http.StatusPreconditionRequired, "no_version", "Saving needs the version the file was opened at (If-Match).")
	}
	var body WriteRequest
	ceiling := a.editCeiling()
	dec := io.LimitReader(r.Body, ceiling*4+1<<20) // JSON escaping can grow text
	if err := decodeJSON(dec, &body); err != nil {
		return err
	}
	text := body.Text
	switch strings.ToUpper(body.EOL) {
	case "LF":
		text = strings.ReplaceAll(text, "\r\n", "\n")
	case "CRLF":
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
	}
	b, err := files.Encode(text, body.Encoding)
	if err != nil {
		return httpx.Errorf(http.StatusBadRequest, "encoding", err.Error())
	}
	if int64(len(b)) > ceiling {
		return httpx.Errorf(http.StatusRequestEntityTooLarge, "too_large", "The text is larger than the editor's limit of "+humanSize(ceiling)+".")
	}
	cur, err := files.ReadText(r.Context(), req.loc, req.path, ceiling, true)
	if err != nil && !errors.Is(err, files.ErrTooLarge) {
		return err
	}
	if err != nil || cur.Version != strings.Trim(match, `"`) {
		version := cur.Version
		httpx.JSON(w, http.StatusConflict, map[string]any{"code": "conflict", "version": version, "entry": cur.Entry,
			"error": path.Base(req.path) + " changed since you opened it."})
		return nil
	}
	e, err := req.loc.Write(r.Context(), req.path, strings.NewReader(string(b)), files.WriteOptions{Size: int64(len(b))})
	if err != nil {
		return err
	}
	w.Header().Set("ETag", `"`+files.Version(e, b)+`"`)
	httpx.JSON(w, http.StatusOK, Saved{Version: files.Version(e, b), Entry: e})
	return nil
}

func (a *Agent) handleMkdir(w http.ResponseWriter, r *http.Request, req fsRequest) error {
	if err := files.ValidName(path.Base(req.path)); err != nil {
		return err
	}
	if err := req.loc.Mkdir(r.Context(), req.path); err != nil {
		return err
	}
	return a.created(w, r, req)
}

func (a *Agent) handleNewFile(w http.ResponseWriter, r *http.Request, req fsRequest) error {
	if err := files.ValidName(path.Base(req.path)); err != nil {
		return err
	}
	if _, err := req.loc.Write(r.Context(), req.path, strings.NewReader(""), files.WriteOptions{Create: true}); err != nil {
		return err
	}
	return a.created(w, r, req)
}

func (a *Agent) created(w http.ResponseWriter, r *http.Request, req fsRequest) error {
	e, err := req.loc.Stat(r.Context(), req.path)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusCreated, e)
	return nil
}

// handleRename renames path to name, in the same folder.
func (a *Agent) handleRename(w http.ResponseWriter, r *http.Request, req fsRequest) error {
	name := req.q.Get("name")
	if err := files.ValidName(name); err != nil {
		return err
	}
	to := path.Join(path.Dir(req.path), name)
	if err := req.loc.Rename(r.Context(), req.path, to); err != nil {
		return err
	}
	req.path = to
	return a.created(w, r, req)
}

// handleChmod sets the mode, and the owner and group when given.
func (a *Agent) handleChmod(w http.ResponseWriter, r *http.Request, req fsRequest) error {
	recursive := req.q.Get("recursive") == "1"
	if m := req.q.Get("mode"); m != "" {
		mode, err := strconv.ParseUint(m, 8, 32)
		if err != nil || mode > 0o7777 {
			return httpx.Errorf(http.StatusBadRequest, "bad_mode", "The mode must be octal, like 0755.")
		}
		if err := req.loc.Chmod(r.Context(), req.path, fs.FileMode(mode&0o777)|specialBits(uint32(mode)), recursive); err != nil {
			return err
		}
	}
	uid, gid := -1, -1
	for _, f := range []struct {
		key string
		to  *int
	}{{"uid", &uid}, {"gid", &gid}} {
		if v := req.q.Get(f.key); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return httpx.Errorf(http.StatusBadRequest, "bad_owner", "Owner and group are numeric ids.")
			}
			*f.to = n
		}
	}
	if uid >= 0 || gid >= 0 {
		if err := req.loc.Chown(r.Context(), req.path, uid, gid, recursive); err != nil {
			return err
		}
	}
	e, err := req.loc.Stat(r.Context(), req.path)
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, e)
	return nil
}

func specialBits(m uint32) fs.FileMode {
	var out fs.FileMode
	if m&0o4000 != 0 {
		out |= fs.ModeSetuid
	}
	if m&0o2000 != 0 {
		out |= fs.ModeSetgid
	}
	if m&0o1000 != 0 {
		out |= fs.ModeSticky
	}
	return out
}

// ---- errors ----

// fsError turns a files error into an API error with a sentence for the page.
func fsError(err error) error {
	var he *httpx.Error
	if errors.As(err, &he) {
		return he
	}
	p := ""
	var pe *files.PathError
	if errors.As(err, &pe) {
		p = pe.Path
	}
	name := p
	if name == "" {
		name = "That"
	}
	e := func(status int, code, msg string) error { return httpx.Errorf(status, code, msg) }
	switch {
	case errors.Is(err, files.ErrNotFound):
		return e(http.StatusNotFound, "not_found", name+" isn't there.")
	case errors.Is(err, files.ErrExists):
		return e(http.StatusConflict, "exists", "Something called "+path.Base(name)+" is already there.")
	case errors.Is(err, files.ErrPermission):
		return e(http.StatusForbidden, "permission", "Permission denied for "+name+".")
	case errors.Is(err, files.ErrNotDir):
		return e(http.StatusBadRequest, "not_dir", name+" isn't a folder.")
	case errors.Is(err, files.ErrIsDir):
		return e(http.StatusBadRequest, "is_dir", name+" is a folder.")
	case errors.Is(err, files.ErrOutside):
		return e(http.StatusForbidden, "outside", name+" leads outside this location.")
	case errors.Is(err, files.ErrInvalid):
		return e(http.StatusBadRequest, "invalid", "That isn't a valid name or path.")
	case errors.Is(err, files.ErrRoot):
		return e(http.StatusBadRequest, "root", "The top of a location can't be renamed or deleted.")
	case errors.Is(err, files.ErrProtected):
		return httpx.Errorf(http.StatusForbidden, "docklet_self", "These files belong to Docklet, which can't change them from the panel. Do it on the host.")
	case errors.Is(err, files.ErrReadOnly):
		return e(http.StatusConflict, "read_only", name+" is on a read-only filesystem.")
	case errors.Is(err, files.ErrNotRunning):
		return e(http.StatusConflict, "not_running", "The container isn't running. Start it to browse its files.")
	case errors.Is(err, files.ErrNoTools):
		return e(http.StatusUnprocessableEntity, "no_tools", "This container has no find or stat program, so its files can't be browsed. You can download its whole filesystem as a .tar instead.")
	case errors.Is(err, files.ErrMounted):
		src := ""
		if pe != nil && pe.Cause != nil {
			src = " (" + pe.Cause.Error() + ")"
		}
		return e(http.StatusConflict, "mounted", name+" is a single file mounted from the host"+src+", so Docker can't replace it. Edit it on the host instead.")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return e(499, "canceled", "The request was cancelled.")
	}
	var de *docker.Error
	var un *docker.Unreachable
	if errors.As(err, &de) || errors.As(err, &un) {
		return dockerError(err)
	}
	if pe != nil && pe.Cause != nil {
		return e(http.StatusInternalServerError, "fs", pe.Cause.Error())
	}
	return e(http.StatusInternalServerError, "fs", err.Error())
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

func decodeJSON(r io.Reader, v any) error {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return httpx.Errorf(http.StatusBadRequest, "bad_request", "The request body isn't valid JSON for this endpoint.")
	}
	return nil
}

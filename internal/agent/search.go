package agent

import (
	"context"
	"net/http"
	"path"
	"strings"
	"time"

	"docklet/internal/files"
	"docklet/internal/httpx"
)

// The limits of the two searches. A folder search is one location, asked for on
// the Files page; the header's search walks every host folder and volume on every
// keystroke pause, so it stops much sooner.
// Looking inside files reads them, so it gets longer and a cap on bytes read.
var (
	folderSearch   = searchBudget{matches: 500, time: 10 * time.Second}
	hostSearch     = searchBudget{matches: 50, entries: 200_000, time: 3 * time.Second}
	contentsSearch = searchBudget{matches: 50, entries: 200_000, bytes: 32 << 20, time: 5 * time.Second}
)

type searchBudget struct {
	matches, entries int
	bytes            int64
	time             time.Duration
}

// maxSearchFile is the largest file a contents search reads.
const maxSearchFile = 1 << 20

func (a *Agent) searchRoutes() {
	a.mux.HandleFunc("GET /fs/search", a.fsHandler(a.handleFolderSearch))
	a.mux.HandleFunc("GET /fs/find", a.handleHostFind)
}

// FolderSearch is GET /fs/search?t=&path=&q=[&hidden=1]: names below one folder.
type FolderSearch struct {
	Path    string        `json:"path"`
	Matches []files.Match `json:"matches"`
	// Stopped says a limit was hit: there may be more matches.
	Stopped bool `json:"stopped"`
}

func searchQuery(r *http.Request) (string, error) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		return "", httpx.Errorf(http.StatusBadRequest, "bad_query", "Type something to search for.")
	}
	return q, nil
}

func (a *Agent) handleFolderSearch(w http.ResponseWriter, r *http.Request, req fsRequest) error {
	q, err := searchQuery(r)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), folderSearch.time)
	defer cancel()
	o := files.SearchOptions{Query: q, Hidden: req.q.Get("hidden") == "1", MaxMatches: folderSearch.matches}
	var res files.SearchResult
	if s, ok := req.loc.Location.(files.Searcher); ok {
		res, err = s.Search(ctx, req.path, o)
	} else {
		res, err = files.Search(ctx, req.loc.List, req.path, o)
	}
	if err != nil {
		return err
	}
	httpx.JSON(w, http.StatusOK, FolderSearch{Path: req.path, Matches: res.Matches, Stopped: res.Stopped})
	return nil
}

// HostFind is GET /fs/find?q=[&contents=1][&hidden=1]: names, and with contents
// the text inside files, in every host folder and every volume this process
// reaches directly. Volumes behind a helper container are left out: starting
// helpers for a search would be far too slow.
type HostFind struct {
	Matches []FoundFile `json:"matches"`
	Stopped bool        `json:"stopped"`
	// StoppedBy names the limit hit: matches, entries, bytes or time.
	StoppedBy string `json:"stoppedBy,omitempty"`
	// Contents says files were searched inside, so a page can tell an agent that
	// ignores contents=1 from one that found nothing.
	Contents bool `json:"contents,omitempty"`
}

// FoundFile is a match and the location it is in.
type FoundFile struct {
	T string `json:"t"`
	files.Match
}

// searchPlace is one location to walk, with the folders inside it to leave out.
type searchPlace struct {
	t, dir string
	skip   []string
}

func (a *Agent) handleHostFind(w http.ResponseWriter, r *http.Request) {
	q, err := searchQuery(r)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	contents := r.URL.Query().Get("contents") == "1"
	budget := hostSearch
	if contents {
		budget = contentsSearch
	}
	ctx, cancel := context.WithTimeout(r.Context(), budget.time)
	defer cancel()
	out := HostFind{Matches: []FoundFile{}, Contents: contents}
	stop := func(by string) {
		out.Stopped, out.StoppedBy = true, by
	}
	matches, entries, bytes := budget.matches, budget.entries, budget.bytes
	for _, p := range a.searchPlaces(ctx) {
		if entries <= 0 {
			stop(files.StoppedByEntries)
			break
		}
		if ctx.Err() != nil {
			stop(files.StoppedByTime)
			break
		}
		h, err := files.OpenHost("search", p.dir)
		if err != nil {
			continue
		}
		o := files.SearchOptions{Query: q, Hidden: r.URL.Query().Get("hidden") == "1", Skip: p.skip, MaxMatches: matches, MaxEntries: entries}
		if contents {
			o.Contents, o.Open, o.MaxFileSize, o.MaxBytes = true, h.Open, maxSearchFile, max(bytes, 1)
		}
		if matches == 0 {
			// The budget is spent: only look for one more match, which means stopped.
			o.MaxMatches = 1
		}
		res, err := files.Search(ctx, h.List, "/", o)
		h.Close()
		if err != nil {
			continue
		}
		if matches == 0 {
			if len(res.Matches) > 0 {
				stop(files.StoppedByMatches)
				break
			}
			if res.Stopped {
				stop(res.StoppedBy)
				break
			}
			entries -= res.Walked
			bytes -= res.Read
			continue
		}
		for _, m := range res.Matches {
			out.Matches = append(out.Matches, FoundFile{T: p.t, Match: m})
		}
		matches -= len(res.Matches)
		entries -= res.Walked
		bytes -= res.Read
		if res.Stopped {
			stop(res.StoppedBy)
			break
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

// searchPlaces lists the host folders, then the volumes this process can reach.
// Docker's volumes folder is left out of any host folder holding it, so a
// volume's files are found once, as the volume's.
func (a *Agent) searchPlaces(ctx context.Context) []searchPlace {
	vd := a.fs.cfg.VolumesDir
	if vd == "" {
		root := a.DockerRootDir()
		if root == "" {
			root = "/var/lib/docker"
		}
		vd = path.Join(root, "volumes")
	}
	var places []searchPlace
	for _, d := range a.hostDirs() {
		p := searchPlace{t: "host:" + d.Name, dir: d.Path}
		if path.Clean(vd) == path.Clean(d.Path) {
			continue
		}
		if rel, ok := pathInside(d.Path, vd); ok {
			p.skip = []string{rel}
		}
		places = append(places, p)
	}
	var vols struct{ Volumes []volumeJSON }
	if err := a.dc.JSON(ctx, http.MethodGet, "/volumes", nil, nil, &vols); err == nil {
		for _, v := range vols.Volumes {
			if dir := a.volumeDir(v); dir != "" {
				places = append(places, searchPlace{t: "vol:" + v.Name, dir: dir})
			}
		}
	}
	return places
}

// pathInside gives p's path inside folder dir ("/var/lib" in "/" is "/var/lib"), when p
// is below it.
func pathInside(dir, p string) (string, bool) {
	dir, p = path.Clean(dir), path.Clean(p)
	if dir == "/" {
		return p, p != "/"
	}
	rest, ok := strings.CutPrefix(p, dir+"/")
	return "/" + rest, ok
}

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
var (
	folderSearch = searchBudget{matches: 500, time: 10 * time.Second}
	hostSearch   = searchBudget{matches: 50, entries: 200_000, time: 3 * time.Second}
)

type searchBudget struct {
	matches, entries int
	time             time.Duration
}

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

// HostFind is GET /fs/find?q=: names in every host folder and every volume this
// process reaches directly. Volumes behind a helper container are left out:
// starting helpers for a search would be far too slow.
type HostFind struct {
	Matches []FoundFile `json:"matches"`
	Stopped bool        `json:"stopped"`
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
	ctx, cancel := context.WithTimeout(r.Context(), hostSearch.time)
	defer cancel()
	out := HostFind{Matches: []FoundFile{}}
	matches, entries := hostSearch.matches, hostSearch.entries
	for _, p := range a.searchPlaces(ctx) {
		if entries <= 0 || ctx.Err() != nil {
			out.Stopped = true
			break
		}
		h, err := files.OpenHost("search", p.dir)
		if err != nil {
			continue
		}
		o := files.SearchOptions{Query: q, Skip: p.skip, MaxMatches: matches, MaxEntries: entries}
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
			if len(res.Matches) > 0 || res.Stopped {
				out.Stopped = true
				break
			}
			entries -= res.Walked
			continue
		}
		for _, m := range res.Matches {
			out.Matches = append(out.Matches, FoundFile{T: p.t, Match: m})
		}
		matches -= len(res.Matches)
		entries -= res.Walked
		if res.Stopped {
			out.Stopped = true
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

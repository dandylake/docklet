package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"

	"docklet/internal/docker"
	"docklet/internal/httpx"
)

// PruneRequest says what to remove. Lists name exactly what the dialog showed; each
// item is checked again before it goes, so nothing that started being used since the
// sizes were calculated is removed.
type PruneRequest struct {
	Dangling bool     `json:"dangling"`
	Tagged   []string `json:"tagged"` // image IDs
	// Images are unused images picked one by one, tagged or not (the review's
	// Unused images).
	Images     []string `json:"images"`
	BuildCache bool     `json:"buildCache"`
	// BuildCacheOld removes only build cache not used in the last 7 days. BuildCache
	// wins when both are set.
	BuildCacheOld bool     `json:"buildCacheOld"`
	Containers    []string `json:"containers"` // stopped container IDs
	Networks      []string `json:"networks"`   // network IDs
	Volumes       []string `json:"volumes"`    // volume names
}

// PruneFailure is an item that wasn't removed, and why.
type PruneFailure struct {
	Name    string `json:"name"`
	Message string `json:"message"`
	Size    int64  `json:"size,omitempty"` // what it takes, from the last calculation
}

// Empty is whether the request names nothing to remove.
func (r PruneRequest) Empty() bool {
	return !r.Dangling && !r.BuildCache && !r.BuildCacheOld && len(r.Tagged)+len(r.Images)+len(r.Containers)+len(r.Networks)+len(r.Volumes) == 0
}

// Skip messages, for things that started being used after the review listed them.
const (
	usedNow    = "A container started using it while this ran."
	startedNow = "It started again while this ran."
)

// PruneStep is one progress line of POST /prune:
//
//	{"t":"step","key":"buildCache","label":"Build cache","n":2,"of":4}
//	{"t":"done","key":"buildCache","freed":1946000000,"removed":12,"failed":[...]}
//	... then {"t":"end","freed":...,"removed":...}
type PruneStep struct {
	T       string         `json:"t"`
	Key     string         `json:"key,omitempty"`
	Label   string         `json:"label,omitempty"`
	N       int            `json:"n,omitempty"`
	Of      int            `json:"of,omitempty"`
	Freed   int64          `json:"freed"`
	Removed int            `json:"removed"`
	Failed  []PruneFailure `json:"failed,omitempty"`
}

type pruneStep struct {
	key, label string
	run        func(ctx context.Context) (freed int64, removed int, failed []PruneFailure)
}

func (a *Agent) handlePrune(w http.ResponseWriter, r *http.Request) {
	var req PruneRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	steps := a.pruneSteps(req)
	if len(steps) == 0 {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Nothing selected to prune."))
		return
	}
	// Finish even if the caller goes away: half a prune is worse than a whole one.
	ctx := context.WithoutCancel(r.Context())
	lines := make(chan any, len(steps)*2+2)
	errc := make(chan error, 1)
	go func() {
		total := PruneStep{T: "end"}
		for i, s := range steps {
			lines <- PruneStep{T: "step", Key: s.key, Label: s.label, N: i + 1, Of: len(steps)}
			freed, removed, failed := s.run(ctx)
			lines <- PruneStep{T: "done", Key: s.key, Freed: freed, Removed: removed, Failed: failed}
			total.Freed += freed
			total.Removed += removed
			total.Failed = append(total.Failed, failed...)
		}
		a.forgetUsage()
		lines <- total
		errc <- nil
	}()
	ndjson(w, r, lines, errc)
}

// forgetUsage marks the kept disk usage as out of date after a prune.
func (a *Agent) forgetUsage() {
	a.usageMu.Lock()
	if a.usage != nil {
		u := *a.usage
		u.Stale = true
		a.usage = &u
	}
	a.usageMu.Unlock()
}

func fail(name string, err error) PruneFailure {
	return PruneFailure{Name: name, Message: dockerError(err).Error()}
}

func (a *Agent) pruneSteps(req PruneRequest) []pruneStep {
	var steps []pruneStep
	if req.Dangling {
		steps = append(steps, pruneStep{"dangling", "Dangling images", func(ctx context.Context) (int64, int, []PruneFailure) {
			var res struct {
				ImagesDeleted  []json.RawMessage `json:"ImagesDeleted"`
				SpaceReclaimed int64             `json:"SpaceReclaimed"`
			}
			f, _ := json.Marshal(map[string][]string{"dangling": {"true"}})
			if err := a.dc.JSON(ctx, http.MethodPost, "/images/prune", url.Values{"filters": {string(f)}}, nil, &res); err != nil {
				return 0, 0, []PruneFailure{fail("Dangling images", err)}
			}
			return res.SpaceReclaimed, len(res.ImagesDeleted), nil
		}})
	}
	if len(req.Images) > 0 {
		steps = append(steps, pruneStep{"images", "Unused images", func(ctx context.Context) (int64, int, []PruneFailure) {
			return a.removeImages(ctx, req.Images)
		}})
	}
	if len(req.Tagged) > 0 {
		steps = append(steps, pruneStep{"tagged", "Unused tagged images", func(ctx context.Context) (int64, int, []PruneFailure) {
			return a.removeImages(ctx, req.Tagged)
		}})
	}
	if req.BuildCache || req.BuildCacheOld {
		label := "Build cache"
		q := url.Values{"all": {"true"}}
		if !req.BuildCache {
			// BuildKit's until keeps records used more recently than this.
			label = "Build cache, older than 7 days"
			f, _ := json.Marshal(map[string][]string{"until": {RecentCache.String()}})
			q.Set("filters", string(f))
		}
		steps = append(steps, pruneStep{"buildCache", label, func(ctx context.Context) (int64, int, []PruneFailure) {
			var res struct {
				CachesDeleted  []string `json:"CachesDeleted"`
				SpaceReclaimed int64    `json:"SpaceReclaimed"`
			}
			if err := a.dc.JSON(ctx, http.MethodPost, "/build/prune", q, nil, &res); err != nil {
				return 0, 0, []PruneFailure{fail(label, err)}
			}
			return res.SpaceReclaimed, len(res.CachesDeleted), nil
		}})
	}
	if len(req.Containers) > 0 {
		steps = append(steps, pruneStep{"stopped", "Stopped containers", func(ctx context.Context) (int64, int, []PruneFailure) {
			return a.removeContainers(ctx, req.Containers)
		}})
	}
	if len(req.Networks) > 0 {
		steps = append(steps, pruneStep{"networks", "Unused networks", func(ctx context.Context) (int64, int, []PruneFailure) {
			return a.removeNetworks(ctx, req.Networks)
		}})
	}
	if len(req.Volumes) > 0 {
		steps = append(steps, pruneStep{"volumes", "Unused volumes", func(ctx context.Context) (int64, int, []PruneFailure) {
			var freed int64
			var n int
			var failed []PruneFailure
			for _, name := range req.Volumes {
				a.fs.helpers.drop(ctx, name)
				size := a.sizeOf(volumeItems, name)
				err := a.dc.JSON(ctx, http.MethodDelete, "/volumes/"+url.PathEscape(name), nil, nil, nil)
				if err != nil {
					f := fail(name, err) // Docker refuses volumes in use
					if docker.IsConflict(err) {
						f.Message = usedNow
					}
					f.Size = size
					failed = append(failed, f)
					continue
				}
				freed += size
				n++
			}
			return freed, n, failed
		}})
	}
	return steps
}

// removeContainers removes stopped containers that are still stopped with a clean exit.
func (a *Agent) removeContainers(ctx context.Context, ids []string) (int64, int, []PruneFailure) {
	var freed int64
	var n int
	var failed []PruneFailure
	for _, id := range ids {
		ins, err := a.dc.Inspect(ctx, id)
		if err != nil {
			if !docker.IsNotFound(err) {
				failed = append(failed, fail(id, err))
			}
			continue
		}
		name := nameOf(ins.Name)
		size := a.sizeOf(stoppedItems, id)
		if kind, _ := Classify(ins.State); kind != "exited" && kind != "created" {
			failed = append(failed, PruneFailure{Name: name, Message: startedNow, Size: size})
			continue
		}
		if err := a.dc.JSON(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id), nil, nil, nil); err != nil {
			f := fail(name, err)
			f.Size = size
			failed = append(failed, f)
			continue
		}
		freed += size
		n++
	}
	return freed, n, failed
}

func nameOf(s string) string {
	if len(s) > 0 && s[0] == '/' {
		return s[1:]
	}
	return s
}

// removeNetworks removes networks no container uses, running or stopped.
func (a *Agent) removeNetworks(ctx context.Context, ids []string) (int64, int, []PruneFailure) {
	used, err := a.usedNetworks(ctx)
	if err != nil {
		return 0, 0, []PruneFailure{fail("Unused networks", err)}
	}
	var n int
	var failed []PruneFailure
	for _, id := range ids {
		var net networkEntry
		if err := a.dc.JSON(ctx, http.MethodGet, "/networks/"+url.PathEscape(id), nil, nil, &net); err != nil {
			if !docker.IsNotFound(err) {
				failed = append(failed, fail(id, err))
			}
			continue
		}
		if used[net.ID] || used[net.Name] || builtinNetwork(net) {
			failed = append(failed, PruneFailure{Name: net.Name, Message: usedNow})
			continue
		}
		if err := a.dc.JSON(ctx, http.MethodDelete, "/networks/"+url.PathEscape(net.ID), nil, nil, nil); err != nil {
			failed = append(failed, fail(net.Name, err))
			continue
		}
		n++
	}
	return 0, n, failed
}

// removeImages removes tagged images no container uses, one tag at a time and without
// force, so Docker refuses anything still in use.
func (a *Agent) removeImages(ctx context.Context, ids []string) (int64, int, []PruneFailure) {
	list, err := a.dc.Containers(ctx, true)
	if err != nil {
		return 0, 0, []PruneFailure{fail("Unused images", err)}
	}
	inUse := map[string]bool{}
	for _, c := range list {
		inUse[c.ImageID] = true
	}
	var freed int64
	var n int
	var failed []PruneFailure
	for _, id := range ids {
		var im struct {
			ID       string   `json:"Id"`
			RepoTags []string `json:"RepoTags"`
		}
		if err := a.dc.JSON(ctx, http.MethodGet, "/images/"+url.PathEscape(id)+"/json", nil, nil, &im); err != nil {
			if !docker.IsNotFound(err) {
				failed = append(failed, fail(id, err))
			}
			continue
		}
		name := shortImageID(im.ID)
		if !dangling(im.RepoTags) {
			name = im.RepoTags[0]
		}
		size := a.sizeOf(imageItems, id)
		if inUse[im.ID] {
			failed = append(failed, PruneFailure{Name: name, Message: usedNow, Size: size})
			continue
		}
		refs := im.RepoTags
		if dangling(refs) {
			refs = []string{im.ID}
		}
		var rmErr error
		for _, ref := range refs {
			if rmErr = a.dc.JSON(ctx, http.MethodDelete, "/images/"+url.PathEscape(ref), nil, nil, nil); rmErr != nil {
				break
			}
		}
		if rmErr != nil {
			f := fail(name, rmErr)
			if docker.IsConflict(rmErr) {
				f.Message = usedNow
			}
			f.Size = size
			failed = append(failed, f)
			continue
		}
		freed += size
		n++
	}
	return freed, n, failed
}

func imageItems(u *DiskUsage) []DUItem   { return slices.Concat(u.Dangling.Items, u.Tagged.Items) }
func stoppedItems(u *DiskUsage) []DUItem { return u.Stopped.Items }
func volumeItems(u *DiskUsage) []DUItem  { return u.Volumes.Items }

// shortImageID is "sha256:3f9a21c0e8b4": an untagged image's name in a report.
func shortImageID(id string) string {
	if len(id) > 19 {
		return id[:19]
	}
	return id
}

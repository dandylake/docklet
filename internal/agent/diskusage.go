package agent

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"docklet/internal/httpx"
)

// DUItem is one thing a prune would remove.
type DUItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	At        int64  `json:"at,omitempty"`        // stopped containers: when they exited (unix ms)
	Anonymous bool   `json:"anonymous,omitempty"` // volumes
	// What the review shows under each item's name.
	Created   int64  `json:"created,omitempty"`   // images, volumes, networks (unix ms)
	Started   int64  `json:"started,omitempty"`   // stopped containers: their last start (unix ms)
	Image     string `json:"image,omitempty"`     // stopped containers
	Scheduled bool   `json:"scheduled,omitempty"` // stopped containers that look started on a schedule
	Project   string `json:"project,omitempty"`   // volumes: the Compose project that made it
	Driver    string `json:"driver,omitempty"`    // networks
	Subnet    string `json:"subnet,omitempty"`    // networks
	Count     int    `json:"count,omitempty"`     // build cache: records in the group
	LastUsed  int64  `json:"lastUsed,omitempty"`  // build cache: the group's latest use (unix ms)
}

// DUGroup is a category of reclaimable space.
type DUGroup struct {
	Count int      `json:"count"`
	Size  int64    `json:"size"`
	Items []DUItem `json:"items"`
}

// DiskUsage is the dashboard's Reclaimable space and the prune dialog's rows. It comes
// from /system/df, which can take minutes on a busy machine, so it's only calculated
// when asked and then kept.
type DiskUsage struct {
	At         int64   `json:"at"`              // unix ms; 0 when never calculated
	Stale      bool    `json:"stale,omitempty"` // something was pruned since
	Images     DUGroup `json:"images"`
	Dangling   DUGroup `json:"dangling"`
	Tagged     DUGroup `json:"tagged"`
	BuildCache DUGroup `json:"buildCache"`
	Stopped    DUGroup `json:"stopped"`
	Networks   DUGroup `json:"networks"`
	Volumes    DUGroup `json:"volumes"`
}

type systemDF struct {
	LayersSize int64 `json:"LayersSize"`
	// ImageUsage is Docker's own summary (API 1.52, Docker 29): its Reclaimable is
	// what `docker system df` shows. Older engines leave it out.
	ImageUsage *struct {
		Reclaimable int64 `json:"Reclaimable"`
	} `json:"ImageUsage"`
	Images []struct {
		ID         string   `json:"Id"`
		RepoTags   []string `json:"RepoTags"`
		Size       int64    `json:"Size"`
		SharedSize int64    `json:"SharedSize"`
		Containers int64    `json:"Containers"`
		Created    int64    `json:"Created"` // unix seconds
	} `json:"Images"`
	Containers []struct {
		ID     string `json:"Id"`
		SizeRw int64  `json:"SizeRw"`
	} `json:"Containers"`
	Volumes []struct {
		Name      string            `json:"Name"`
		Labels    map[string]string `json:"Labels"`
		CreatedAt string            `json:"CreatedAt"`
		UsageData *struct {
			Size     int64 `json:"Size"`
			RefCount int64 `json:"RefCount"`
		} `json:"UsageData"`
	} `json:"Volumes"`
	BuildCache []struct {
		ID         string `json:"ID"`
		Size       int64  `json:"Size"`
		InUse      bool   `json:"InUse"`
		Shared     bool   `json:"Shared"`
		CreatedAt  string `json:"CreatedAt"`
		LastUsedAt string `json:"LastUsedAt"`
	} `json:"BuildCache"`
}

type containerNets struct {
	ID              string `json:"Id"`
	NetworkSettings struct {
		Networks map[string]struct {
			NetworkID string `json:"NetworkID"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

type networkEntry struct {
	ID      string `json:"Id"`
	Name    string `json:"Name"`
	Driver  string `json:"Driver"`
	Scope   string `json:"Scope"`
	Created string `json:"Created"`
	IPAM    struct {
		Config []struct {
			Subnet string `json:"Subnet"`
		} `json:"Config"`
	} `json:"IPAM"`
}

// RecentCache is how recently build cache must have been used to count as recent: the
// review ticks only what's older.
const RecentCache = 7 * 24 * time.Hour

// scheduledAfter is how long after it was made a stopped container must have been
// started again to look like something starts it on a schedule.
const scheduledAfter = 6 * time.Hour

// unixMilli is t in unix ms, or 0 for no time.
func unixMilli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

func dangling(tags []string) bool {
	return len(tags) == 0 || len(tags) == 1 && tags[0] == "<none>:<none>"
}

// builtinNetwork is a network Docker makes itself and never prunes.
func builtinNetwork(n networkEntry) bool {
	return n.Name == "bridge" || n.Name == "host" || n.Name == "none" || n.Name == "ingress" || n.Name == "docker_gwbridge" || n.Scope == "swarm"
}

// usedNetworks is every network any container (running or not) is attached to.
func (a *Agent) usedNetworks(ctx context.Context) (map[string]bool, error) {
	var list []containerNets
	if err := a.dc.JSON(ctx, http.MethodGet, "/containers/json", map[string][]string{"all": {"1"}}, nil, &list); err != nil {
		return nil, err
	}
	used := map[string]bool{}
	for _, c := range list {
		for name, n := range c.NetworkSettings.Networks {
			used[name] = true
			used[n.NetworkID] = true
		}
	}
	return used, nil
}

// calcDiskUsage asks Docker and sorts what it says into the dashboard's categories.
func (a *Agent) calcDiskUsage(ctx context.Context) (*DiskUsage, error) {
	var df systemDF
	if err := a.dc.JSON(ctx, http.MethodGet, "/system/df", nil, nil, &df); err != nil {
		return nil, err
	}
	u := &DiskUsage{At: time.Now().UnixMilli()}
	group := func(g *DUGroup, it DUItem) {
		g.Count++
		g.Size += it.Size
		g.Items = append(g.Items, it)
	}

	// Images. The total follows `docker system df` (imagesReclaimable). The split into
	// dangling and tagged uses each image's own (unshared) size.
	var used int64
	for _, im := range df.Images {
		own := im.Size
		if im.SharedSize > 0 {
			own -= im.SharedSize
		}
		if im.Containers > 0 {
			used += own
			continue
		}
		name := ""
		if !dangling(im.RepoTags) {
			name = strings.Join(im.RepoTags, ", ")
		}
		it := DUItem{ID: im.ID, Name: name, Size: own}
		if im.Created > 0 {
			it.Created = im.Created * 1000
		}
		if dangling(im.RepoTags) {
			group(&u.Dangling, it)
		} else {
			group(&u.Tagged, it)
		}
	}
	u.Images.Count = u.Dangling.Count + u.Tagged.Count
	u.Images.Size = imagesReclaimable(df, used, u.Dangling.Size+u.Tagged.Size)
	u.Tagged.Size = max(0, u.Images.Size-u.Dangling.Size) // the two rows add up to the total

	// Build cache in two groups, by when it was last used: the review ticks the old one.
	old := DUItem{ID: "old", Name: "Not used in the last 7 days"}
	recent := DUItem{ID: "recent", Name: "Used in the last 7 days"}
	cutoff := time.Now().Add(-RecentCache)
	for _, bc := range df.BuildCache {
		if bc.InUse || bc.Shared {
			continue
		}
		u.BuildCache.Count++
		u.BuildCache.Size += bc.Size
		used := parseTime(bc.LastUsedAt)
		if used.IsZero() {
			used = parseTime(bc.CreatedAt)
		}
		g := &old
		if used.After(cutoff) {
			g = &recent
		}
		g.Count++
		g.Size += bc.Size
		g.LastUsed = max(g.LastUsed, unixMilli(used))
	}
	u.BuildCache.Items = []DUItem{}
	for _, g := range []DUItem{old, recent} {
		if g.Count > 0 {
			u.BuildCache.Items = append(u.BuildCache.Items, g)
		}
	}

	// Stopped containers: clean exits and never-started ones. Crashes stay for people to
	// look at; they're in Needs attention.
	sizes := map[string]int64{}
	for _, c := range df.Containers {
		sizes[c.ID] = c.SizeRw
	}
	list, err := a.Containers(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if c.Kind != "exited" && c.Kind != "created" {
			continue
		}
		it := DUItem{ID: c.ID, Name: c.Name, Size: sizes[c.ID], Image: c.Image}
		if t := parseTime(c.FinishedAt); !t.IsZero() {
			it.At = t.UnixMilli()
		}
		started := parseTime(c.StartedAt)
		it.Started = unixMilli(started)
		// Started again long after it was made: something (cron, a timer) likely runs it.
		it.Scheduled = c.Kind == "exited" && c.Created > 0 && started.Sub(time.Unix(c.Created, 0)) > scheduledAfter
		group(&u.Stopped, it)
	}

	// Docklet's helpers don't count as using a volume.
	all, err := a.dc.Containers(ctx, true)
	if err != nil {
		return nil, err
	}
	helping := helperRefs(all)
	for _, v := range df.Volumes {
		if v.UsageData == nil || v.UsageData.RefCount-helping[v.Name] > 0 {
			continue
		}
		_, anonLabel := v.Labels["com.docker.volume.anonymous"]
		group(&u.Volumes, DUItem{ID: v.Name, Name: v.Name, Size: max(0, v.UsageData.Size), Anonymous: anonLabel || hex64.MatchString(v.Name),
			Created: unixMilli(parseTime(v.CreatedAt)), Project: v.Labels["com.docker.compose.project"]})
	}

	var nets []networkEntry
	if err := a.dc.JSON(ctx, http.MethodGet, "/networks", nil, nil, &nets); err != nil {
		return nil, err
	}
	usedNets, err := a.usedNetworks(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range nets {
		if !builtinNetwork(n) && !usedNets[n.ID] && !usedNets[n.Name] {
			it := DUItem{ID: n.ID, Name: n.Name, Driver: n.Driver, Created: unixMilli(parseTime(n.Created))}
			if len(n.IPAM.Config) > 0 {
				it.Subnet = n.IPAM.Config[0].Subnet
			}
			group(&u.Networks, it)
		}
	}

	for _, g := range []*DUGroup{&u.Dangling, &u.Tagged, &u.Stopped, &u.Volumes, &u.Networks} {
		if g.Items == nil {
			g.Items = []DUItem{}
		}
		sort.SliceStable(g.Items, func(i, j int) bool { return g.Items[i].Size > g.Items[j].Size })
	}
	u.Images.Items = []DUItem{}
	return u, nil
}

// DiskUsage returns the kept calculation, recalculating first when refresh is set. Two
// callers asking at once share one calculation.
func (a *Agent) DiskUsage(ctx context.Context, refresh bool) (*DiskUsage, error) {
	a.usageMu.Lock()
	if !refresh || a.usageCh != nil {
		ch := a.usageCh
		u := a.usage
		a.usageMu.Unlock()
		if ch == nil {
			if u == nil {
				return &DiskUsage{}, nil
			}
			return u, nil
		}
		select { // a calculation is running: wait for it
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		a.usageMu.Lock()
		defer a.usageMu.Unlock()
		if a.usage == nil {
			return nil, errUsageFailed
		}
		return a.usage, nil
	}
	ch := make(chan struct{})
	a.usageCh = ch
	a.usageMu.Unlock()

	u, err := a.calcDiskUsage(context.WithoutCancel(ctx))
	a.usageMu.Lock()
	if err == nil {
		a.usage = u
	}
	a.usageCh = nil
	close(ch)
	a.usageMu.Unlock()
	return u, err
}

var errUsageFailed = httpx.Errorf(http.StatusBadGateway, "diskusage_failed", "Calculating disk usage failed. Try again.")

func (a *Agent) handleDiskUsage(w http.ResponseWriter, r *http.Request) {
	u, err := a.DiskUsage(r.Context(), false)
	if err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	httpx.JSON(w, http.StatusOK, u)
}

func (a *Agent) handleDiskUsageRefresh(w http.ResponseWriter, r *http.Request) {
	u, err := a.DiskUsage(r.Context(), true)
	if err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	httpx.JSON(w, http.StatusOK, u)
}

// sizeOf looks up an item's size in the kept calculation, for reporting space freed.
func (a *Agent) sizeOf(pick func(*DiskUsage) []DUItem, id string) int64 {
	a.usageMu.Lock()
	defer a.usageMu.Unlock()
	if a.usage == nil {
		return 0
	}
	for _, it := range pick(a.usage) {
		if it.ID == id || it.Name == id {
			return it.Size
		}
	}
	return 0
}

// imagesReclaimable is the space unused images take, as `docker system df` reports it:
// Docker's own figure when the engine gives one; otherwise all layers minus what images
// in use need (the CLI's formula before Docker 29), or failing that the sum of the
// unused images' own sizes. With the containerd image store LayersSize counts more
// than layers, so the old formula overstates it there.
func imagesReclaimable(df systemDF, used, own int64) int64 {
	switch {
	case df.ImageUsage != nil:
		return max(0, df.ImageUsage.Reclaimable)
	case df.LayersSize > 0:
		return max(0, df.LayersSize-used)
	default:
		return own
	}
}

package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"docklet/internal/docker"
	"docklet/internal/httpx"
)

// Helper containers reach volumes this process can't see on disk. Each one mounts
// one volume at helperMount, runs sleep, and goes once unused for a while.
const (
	HelperLabel       = "docklet.helper"
	helperVolumeLabel = "docklet.helper.volume"
	helperMount       = "/v"
	helperPrefix      = "docklet-helper-"
)

type helpers struct {
	dc       *docker.Client
	log      *slog.Logger
	idle     time.Duration
	fallback string // image when Docklet's own can't be found
	now      func() time.Time

	mu    sync.Mutex
	byVol map[string]*helper
	image string // Docklet's own image, found once
}

type helper struct {
	id    string
	users int
	last  time.Time
	ready chan struct{} // closed once started (or failed)
	err   error
}

func newHelpers(dc *docker.Client, log *slog.Logger) *helpers {
	return &helpers{dc: dc, log: log, idle: 10 * time.Minute, now: time.Now, byVol: map[string]*helper{}}
}

// get returns a running helper for vol. Call release when done with it.
func (p *helpers) get(ctx context.Context, vol string) (string, func(), error) {
	p.mu.Lock()
	h := p.byVol[vol]
	if h == nil {
		h = &helper{ready: make(chan struct{})}
		p.byVol[vol] = h
		go p.start(vol, h)
	}
	h.users++
	p.mu.Unlock()
	release := func() {
		p.mu.Lock()
		h.users--
		h.last = p.now()
		p.mu.Unlock()
	}
	select {
	case <-h.ready:
	case <-ctx.Done():
		release()
		return "", nil, ctx.Err()
	}
	if h.err != nil {
		release()
		p.mu.Lock()
		if p.byVol[vol] == h {
			delete(p.byVol, vol) // try again next time
		}
		p.mu.Unlock()
		return "", nil, h.err
	}
	return h.id, release, nil
}

func (p *helpers) start(vol string, h *helper) {
	defer close(h.ready)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	image, err := p.ownImage(ctx)
	if err != nil {
		h.err = err
		return
	}
	name := helperPrefix + vol
	// One left from before a restart is replaced.
	p.remove(ctx, name)
	var created struct{ ID string }
	err = p.dc.JSON(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, map[string]any{
		"Image":           image,
		"Entrypoint":      []string{"sleep"},
		"Cmd":             []string{"86400"},
		"Labels":          map[string]string{HelperLabel: "true", helperVolumeLabel: vol},
		"Healthcheck":     map[string]any{"Test": []string{"NONE"}},
		"NetworkDisabled": true,
		"HostConfig": map[string]any{
			"NetworkMode": "none",
			"Mounts":      []map[string]any{{"Type": "volume", "Source": vol, "Target": helperMount}},
		},
	}, &created)
	if err != nil {
		var de *docker.Error
		if errors.As(err, &de) && de.Status == http.StatusNotFound {
			h.err = httpx.Errorf(http.StatusServiceUnavailable, "no_helper_image",
				fmt.Sprintf("Docklet can't see this volume's folder, and the image it uses to reach it (%s) isn't on this host. Pull it, or mount Docker's volumes folder into Docklet.", image))
			return
		}
		h.err = dockerError(err)
		return
	}
	res, err := p.dc.Do(ctx, http.MethodPost, "/containers/"+created.ID+"/start", nil, nil, "")
	if err != nil {
		p.remove(ctx, created.ID)
		h.err = dockerError(err)
		return
	}
	res.Body.Close()
	h.id, h.last = created.ID, p.now()
	p.log.Debug("helper container started", "volume", vol, "id", created.ID[:12])
}

// ownImage is the image Docklet runs from, read from its own container; outside a
// container it's the configured fallback.
func (p *helpers) ownImage(ctx context.Context) (string, error) {
	p.mu.Lock()
	img := p.image
	p.mu.Unlock()
	if img != "" {
		return img, nil
	}
	if host, err := os.Hostname(); err == nil {
		if ins, err := p.dc.Inspect(ctx, host); err == nil && ins.Image != "" {
			img = ins.Image
		}
	}
	if img == "" {
		img = p.fallback
	}
	if img == "" {
		return "", httpx.Errorf(http.StatusServiceUnavailable, "no_helper_image", "Docklet can't see this volume's folder and has no image to reach it with.")
	}
	p.mu.Lock()
	p.image = img
	p.mu.Unlock()
	return img, nil
}

func (p *helpers) remove(ctx context.Context, ref string) {
	res, err := p.dc.Do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(ref), url.Values{"force": {"1"}, "v": {"0"}}, nil, "")
	if err == nil {
		res.Body.Close()
	}
}

// drop removes the helper holding vol, if any, so Docker can remove the volume:
// a helper's mount would make it refuse ("volume is in use"). A browse in progress
// in that volume fails, as it would once the volume is gone anyway.
func (p *helpers) drop(ctx context.Context, vol string) {
	p.mu.Lock()
	h := p.byVol[vol]
	delete(p.byVol, vol)
	p.mu.Unlock()
	if h != nil {
		<-h.ready
		if h.id != "" {
			p.remove(ctx, h.id)
		}
	}
	// And any left by an earlier run.
	list, err := p.dc.Containers(ctx, true)
	if err != nil {
		return
	}
	for _, c := range list {
		if c.Labels[HelperLabel] == "true" && c.Labels[helperVolumeLabel] == vol {
			p.remove(ctx, c.ID)
		}
	}
}

// helperRefs counts the helpers mounting each volume, so disk usage can tell
// volumes only a helper holds from ones containers use.
func helperRefs(list []docker.ContainerSummary) map[string]int64 {
	refs := map[string]int64{}
	for _, c := range list {
		if c.Labels[HelperLabel] == "true" {
			refs[c.Labels[helperVolumeLabel]]++
		}
	}
	return refs
}

// reap removes helpers unused for the idle time (all of them when all is set), and
// any helper container this process doesn't know about, left by an earlier run.
func (p *helpers) reap(ctx context.Context, all bool) {
	p.mu.Lock()
	var gone []string
	kept, starting := map[string]bool{}, map[string]bool{}
	for vol, h := range p.byVol {
		select {
		case <-h.ready:
		default:
			starting[vol] = true
			continue
		}
		if all || (h.users == 0 && p.now().Sub(h.last) >= p.idle) {
			delete(p.byVol, vol)
			gone = append(gone, h.id)
		} else {
			kept[h.id] = true
		}
	}
	p.mu.Unlock()
	for _, id := range gone {
		if id != "" {
			p.remove(ctx, id)
		}
	}
	list, err := p.dc.Containers(ctx, true)
	if err != nil {
		return
	}
	for _, c := range list {
		if c.Labels[HelperLabel] == "true" && !kept[c.ID] && !starting[c.Labels[helperVolumeLabel]] {
			p.remove(ctx, c.ID)
		}
	}
}

// run reaps once a minute until ctx ends, then removes every helper.
func (p *helpers) run(ctx context.Context) {
	p.reap(ctx, true)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			p.reap(c, true)
			cancel()
			return
		case <-t.C:
			p.reap(ctx, false)
		}
	}
}

package agent

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"docklet/internal/docker"
	"docklet/internal/httpx"
	"docklet/internal/imageupdates"
	"docklet/internal/registry"
)

// The check's types live in imageupdates, which the panel shares.
type (
	UpdateCheck    = imageupdates.Check
	ImageUpdate    = imageupdates.Update
	UpdateNotCheck = imageupdates.NotChecked
)

// Labels images carry their version and source in.
const (
	labelVersion = "org.opencontainers.image.version"
	labelSource  = "org.opencontainers.image.source"
)

func (a *Agent) updateRoutes() {
	a.mux.HandleFunc("POST /updates/check", a.handleUpdateCheck)
	a.updateApplyRoutes()
}

func (a *Agent) registry() *registry.Client {
	if a.run != nil && a.run.Registry != nil {
		return a.run.Registry
	}
	return &registry.Client{}
}

func (a *Agent) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	res, err := a.CheckUpdates(r.Context())
	if err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

type ctrInspect struct {
	ID     string `json:"Id"`
	Name   string
	Image  string // the image ID
	Config struct {
		Image       string
		Labels      map[string]string
		Healthcheck *struct{ Test []string }
	}
	State struct {
		Running bool
		Health  *docker.Health
	}
}

type imgInspect struct {
	ID          string `json:"Id"`
	RepoTags    []string
	RepoDigests []string
	Config      struct{ Labels map[string]string }
}

// one container's facts, gathered before the registry is asked.
type checkItem struct {
	c   ctrInspect
	im  imgInspect
	ref registry.Ref
}

// CheckUpdates asks the registries about every container's image, without pulling.
func (a *Agent) CheckUpdates(ctx context.Context) (*UpdateCheck, error) {
	var list []docker.ContainerSummary
	if err := a.dc.JSON(ctx, http.MethodGet, "/containers/json", url.Values{"all": {"1"}}, nil, &list); err != nil {
		return nil, err
	}
	out := &UpdateCheck{At: time.Now().UnixMilli(), Updates: []ImageUpdate{}, NotChecked: []UpdateNotCheck{}, Backups: a.backupsDir()}
	var items []checkItem
	self := a.self(ctx)
	for _, s := range list {
		if s.Labels[HelperLabel] == "true" {
			continue
		}
		var c ctrInspect
		if err := a.dc.JSON(ctx, http.MethodGet, "/containers/"+s.ID+"/json", nil, nil, &c); err != nil {
			continue // removed meanwhile
		}
		var im imgInspect
		_ = a.dc.JSON(ctx, http.MethodGet, "/images/"+url.PathEscape(c.Image)+"/json", nil, nil, &im)
		nc := UpdateNotCheck{Container: strings.TrimPrefix(c.Name, "/"), ID: c.ID, Image: c.Config.Image, Project: c.Config.Labels[composeProject]}
		ref, err := registry.Parse(c.Config.Image)
		switch {
		case self != nil && (c.ID == self.ID || self.Project != "" && c.Config.Labels[composeProject] == self.Project):
			// Part of Docklet: never updated as a container from the panel. Docklet's own
			// moves with Update Docklet (Detail "self"); the rest of its project on the host.
			nc.Reason = "docklet"
			if c.ID == self.ID {
				nc.Detail = "self"
			}
		case err != nil || strings.HasPrefix(c.Config.Image, "sha256:"):
			nc.Reason, nc.Detail = "local", "Runs an image by its ID, with no name to check"
		case ref.Digest != "":
			nc.Reason = "pinned"
		case digestFor(im.RepoDigests, ref) == "":
			nc.Reason = "local"
		default:
			items = append(items, checkItem{c: c, im: im, ref: ref})
			continue
		}
		out.NotChecked = append(out.NotChecked, nc)
	}

	// One registry visit per image, a few at a time.
	type answer struct {
		digest string
		tags   []string
		err    error
	}
	answers := map[string]*answer{}
	for _, it := range items {
		answers[it.ref.String()] = &answer{}
	}
	reg := a.registry()
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for key, ans := range answers {
		ref, _ := registry.Parse(key)
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ans.digest, ans.err = reg.Digest(ctx, ref)
			if ans.err == nil {
				if tags, err := reg.Tags(ctx, ref); err == nil {
					ans.tags = tags
				}
			}
		}()
	}
	wg.Wait()

	images := map[string]registry.Image{} // reference → what the registry says about it
	imageOf := func(ref string) registry.Image {
		if im, ok := images[ref]; ok {
			return im
		}
		r, _ := registry.Parse(ref)
		im, _ := reg.Image(ctx, r)
		images[ref] = im
		return im
	}
	for _, it := range items {
		ans := answers[it.ref.String()]
		name := strings.TrimPrefix(it.c.Name, "/")
		if ans.err != nil {
			nc := UpdateNotCheck{Container: name, ID: it.c.ID, Image: it.c.Config.Image, Project: it.c.Config.Labels[composeProject], Reason: "failed", Detail: ans.err.Error()}
			switch {
			case errors.Is(ans.err, registry.ErrRefused):
				nc.Reason, nc.Detail = "login", ""
			case errors.Is(ans.err, registry.ErrNotFound):
				nc.Reason, nc.Detail = "local", "Not in "+it.ref.Registry
			}
			out.NotChecked = append(out.NotChecked, nc)
			continue
		}
		u := ImageUpdate{Container: name, ID: it.c.ID, Image: it.c.Config.Image,
			Project: it.c.Config.Labels[composeProject], Service: it.c.Config.Labels[composeService],
			Current: it.ref.Tag, CurDig: digestFor(it.im.RepoDigests, it.ref), Health: it.c.Config.Healthcheck != nil && len(it.c.Config.Healthcheck.Test) > 0 && it.c.Config.Healthcheck.Test[0] != "NONE",
			DB: dbKind(it.ref)}
		if v := it.im.Config.Labels[labelVersion]; v != "" {
			u.Current = v
		}
		if tag, kind, ok := imageupdates.Newer(it.ref.Tag, ans.tags); ok {
			u.Kind, u.ToTag, u.To = kind, tag, it.ref.WithTag(tag)
		} else if ans.digest != u.CurDig {
			u.Kind, u.ToTag, u.To, u.NewDig = imageupdates.Build, it.ref.Tag, it.ref.String(), ans.digest
		} else {
			out.UpToDate++
			continue
		}
		ri := imageOf(u.To)
		u.Avail = u.ToTag
		if v := ri.Labels[labelVersion]; v != "" {
			u.Avail = v
		}
		if !ri.Created.IsZero() {
			u.Released = ri.Created.UnixMilli()
		}
		if u.NewDig == "" {
			u.NewDig = ri.Digest
		}
		u.Source = ri.Labels[labelSource]
		if u.Source == "" {
			u.Source = it.im.Config.Labels[labelSource]
		}
		if u.Project != "" {
			u.File = a.composeFileOf(it.c.Config.Labels)
			if u.File == "" {
				u.Blocked = "Docklet can't reach this project's compose.yaml, so it can't recreate it with the new image."
			} else if u.Kind != imageupdates.Build {
				u.Diff, u.Blocked = a.imageDiff(u.File, u.Service, u.To)
			}
		}
		out.Updates = append(out.Updates, u)
	}
	slices.SortFunc(out.Updates, func(x, y ImageUpdate) int { return strings.Compare(x.Container, y.Container) })
	slices.SortFunc(out.NotChecked, func(x, y UpdateNotCheck) int { return strings.Compare(x.Container, y.Container) })
	return out, nil
}

// Compose's container labels.
const (
	composeProject     = "com.docker.compose.project"
	composeService     = "com.docker.compose.service"
	composeConfigFiles = "com.docker.compose.project.config_files"
)

// digestFor finds the registry digest an image was pulled at for ref's repository.
func digestFor(repoDigests []string, ref registry.Ref) string {
	for _, rd := range repoDigests {
		name, d, ok := strings.Cut(rd, "@")
		if !ok {
			continue
		}
		r, err := registry.Parse(name)
		if err == nil && r.Registry == ref.Registry && r.Repo == ref.Repo {
			return d
		}
	}
	return ""
}

// dbKind names the database an image runs, for the dump before an update.
func dbKind(r registry.Ref) string {
	base := r.Repo[strings.LastIndexByte(r.Repo, '/')+1:]
	switch {
	case base == "postgres" || base == "postgresql" || strings.HasPrefix(base, "postgres-") || base == "postgis":
		return "postgres"
	case base == "mysql":
		return "mysql"
	case base == "mariadb":
		return "mariadb"
	}
	return ""
}

// composeFileOf finds the Compose file a container came from: the first file in
// its config_files label when Docklet sees that path, or else its project's file
// in the stacks folder.
func (a *Agent) composeFileOf(labels map[string]string) string {
	if files := labels[composeConfigFiles]; files != "" {
		first, _, _ := strings.Cut(files, ",")
		if fi, err := os.Stat(first); err == nil && fi.Mode().IsRegular() {
			return first
		}
	}
	if a.fs == nil || a.fs.cfg.Stacks == "" {
		return ""
	}
	if f, ok := stackFile(a.fs.cfg.Stacks, labels[composeProject]); ok {
		return filepath.Clean(f)
	}
	return ""
}

// imageDiff is the compose.yaml line a new tag changes, or why it can't be changed.
func (a *Agent) imageDiff(file, service, to string) (*imageupdates.Diff, string) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, "Docklet can't read " + file + "."
	}
	il, err := imageupdates.FindImageLine(b, service)
	if err != nil {
		return nil, "Docklet can't change the image line in " + filepath.Base(file) + ": " + err.Error() + "."
	}
	return &imageupdates.Diff{File: a.shortStackPath(file), Line: il.N, Old: strings.TrimRight(il.Text, "\r"), New: strings.TrimRight(il.NewLine(to), "\r")}, ""
}

// shortStackPath names a file below the stacks folder from there: monitoring/compose.yaml.
func (a *Agent) shortStackPath(file string) string {
	if a.fs != nil && a.fs.cfg.Stacks != "" {
		if rel, err := filepath.Rel(a.fs.cfg.Stacks, file); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return file
}

// backupsDir is where database dumps go, when that folder is there.
func (a *Agent) backupsDir() string {
	if a.run == nil || a.run.Backups == "" {
		return ""
	}
	if fi, err := os.Stat(a.run.Backups); err != nil || !fi.IsDir() {
		return ""
	}
	return a.run.Backups
}

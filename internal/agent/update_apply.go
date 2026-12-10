package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"docklet/internal/cli"
	"docklet/internal/docker"
	"docklet/internal/httpx"
	"docklet/internal/imageupdates"
	"docklet/internal/registry"
)

// ApplyRequest is POST /updates/apply: one container to move to a newer image.
type ApplyRequest struct {
	Container string `json:"container"`
	To        string `json:"to"` // the reference to run: grafana/grafana:11.3.1
	Kind      string `json:"kind"`
	Rollback  bool   `json:"rollback"` // put the old image back if the new one isn't healthy
}

// ApplyLine is one line of the NDJSON an update streams.
type ApplyLine struct {
	T    string `json:"t"`              // step, end or error
	Step string `json:"step,omitempty"` // dump, keep, pull, compose, recreate, health, rollback
	// End: done, rolledBack or failed, and what happened.
	State   string `json:"state,omitempty"`
	Message string `json:"message,omitempty"`
	// End: what Roll back needs later.
	From     string `json:"from,omitempty"` // the reference it ran
	OldImage string `json:"oldImage,omitempty"`
	Keep     string `json:"keep,omitempty"`
	Project  string `json:"project,omitempty"`
	Service  string `json:"service,omitempty"`
	File     string `json:"file,omitempty"`
	Dump     string `json:"dump,omitempty"`
}

// How long an updated container without a health check has to keep running; the
// longest Docklet waits for Docker to decide whether one with a health check is
// healthy (Docker always does, after its start period and retries, so this only
// guards against one that never does); and how often it looks.
var (
	RunningWait    = 10 * time.Second
	HealthBackstop = 30 * time.Minute
	healthPoll     = 500 * time.Millisecond
)

// KeepRepo is where old images are tagged for Roll back: docklet-rollback/<container>:<when>.
const KeepRepo = "docklet-rollback"

func (a *Agent) updateApplyRoutes() {
	a.mux.HandleFunc("POST /updates/apply", a.handleUpdateApply)
	a.mux.HandleFunc("POST /updates/rollback", a.handleUpdateRollback)
	a.mux.HandleFunc("POST /updates/unpin", a.handleUpdateUnpin)
	a.mux.HandleFunc("POST /updates/sweep", a.handleUpdateSweep)
}

// inspected is the part of a container's inspect an update reads.
type inspected struct {
	ID     string `json:"Id"`
	Name   string
	Image  string
	Config struct {
		Image       string
		Hostname    string
		Labels      map[string]string
		Env         []string
		Healthcheck *struct{ Test []string }
	}
	State struct {
		Running    bool
		Restarting bool
		Health     *docker.Health
	}
	RestartCount int
}

func (c *inspected) name() string { return strings.TrimPrefix(c.Name, "/") }
func (c *inspected) hasHealth() bool {
	return c.Config.Healthcheck != nil && len(c.Config.Healthcheck.Test) > 0 && c.Config.Healthcheck.Test[0] != "NONE"
}

func (a *Agent) inspect(ctx context.Context, ref string) (*inspected, error) {
	var c inspected
	if err := a.dc.JSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(ref)+"/json", nil, nil, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (a *Agent) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	var req ApplyRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	if _, err := registry.Parse(req.To); err != nil || req.Container == "" {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Which container, and which image?"))
		return
	}
	if pt, ok := a.partOf(r.Context(), req.Container); ok {
		httpx.Fail(w, pt.refuse("update %s"))
		return
	}
	// Finish even if the caller goes away: half an update is worse than a whole one.
	ctx := context.WithoutCancel(r.Context())
	lines := make(chan any, 16)
	errc := make(chan error, 1)
	go func() {
		end := a.applyUpdate(ctx, req, func(step string) { lines <- ApplyLine{T: "step", Step: step} })
		end.T = "end"
		lines <- end
		errc <- nil
	}()
	ndjson(w, r, lines, errc)
}

// applyUpdate moves one container to req.To: dump a database, keep the old image,
// pull, change compose.yaml, recreate, and wait until it's healthy, putting the old
// image back when it isn't and req.Rollback is set.
func (a *Agent) applyUpdate(ctx context.Context, req ApplyRequest, step func(string)) ApplyLine {
	fail := func(format string, args ...any) ApplyLine {
		return ApplyLine{State: "failed", Message: fmt.Sprintf(format, args...)}
	}
	c, err := a.inspect(ctx, req.Container)
	if err != nil {
		return fail("Can't find %s: %v", req.Container, err)
	}
	from := c.Config.Image
	end := ApplyLine{From: from, OldImage: c.Image, Project: c.Config.Labels[composeProject], Service: c.Config.Labels[composeService]}
	to, _ := registry.Parse(req.To)
	if end.Project != "" {
		end.File = a.composeFileOf(c.Config.Labels)
		if end.File == "" {
			return fail("Docklet can't reach the compose.yaml of project %s.", end.Project)
		}
	}

	if db := dbKind(to); db != "" {
		if dir := a.backupsDir(); dir != "" {
			step("dump")
			p, err := a.dumpDatabase(ctx, c, db, dir)
			if err != nil {
				return fail("The database dump failed, so %s wasn't updated: %v", c.name(), err)
			}
			end.Dump = p
		}
	}

	step("keep")
	end.Keep = KeepRepo + "/" + safeTag(c.name()) + ":" + time.Now().UTC().Format("20060102-150405")
	if err := a.tag(ctx, c.Image, end.Keep); err != nil {
		return fail("Couldn't keep the old image: %v", err)
	}

	step("pull")
	if err := a.pull(ctx, to); err != nil {
		return fail("Couldn't pull %s: %v", req.To, err)
	}

	var oldYAML []byte
	if end.File != "" && req.To != from {
		step("compose")
		b, err := os.ReadFile(end.File)
		if err != nil {
			return fail("Can't read %s: %v", end.File, err)
		}
		next, _, err := imageupdates.ReplaceImage(b, end.Service, req.To)
		if err != nil {
			return fail("Can't change the image line in %s: %v", filepath.Base(end.File), err)
		}
		if err := writeKeepingMode(end.File, next); err != nil {
			return fail("Can't save %s: %v", end.File, err)
		}
		oldYAML = b
	}

	step("recreate")
	newID, err := a.recreate(ctx, c, end, req.To)
	if err == nil {
		step("health")
		err = a.waitHealthy(ctx, newID)
	}
	if err == nil {
		a.dropOld(ctx, c)
		end.State, end.Message = "done", c.name()+" is running "+req.To+"."
		return end
	}

	reason := err.Error()
	if !req.Rollback {
		end.State, end.Message = "failed", reason
		return end
	}
	step("rollback")
	if rerr := a.putBack(ctx, c, end, oldYAML); rerr != nil {
		end.State, end.Message = "failed", reason+" Rolling back failed too: "+rerr.Error()
		return end
	}
	end.State, end.Message = "rolledBack", reason+" Docklet put "+from+" back."
	return end
}

// safeTag makes a container name usable in a tag's repository part.
func safeTag(s string) string {
	s = strings.ToLower(s)
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' {
			return r
		}
		return '-'
	}, s)
}

func (a *Agent) tag(ctx context.Context, image, ref string) error {
	r, err := registry.Parse(ref)
	if err != nil {
		return err
	}
	q := url.Values{"repo": {r.Name()}, "tag": {r.Tag}}
	res, err := a.dc.Do(ctx, http.MethodPost, "/images/"+url.PathEscape(image)+"/tag", q, nil, "")
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

// pull pulls a reference and reads Docker's progress to its end, failing on an
// error line.
func (a *Agent) pull(ctx context.Context, r registry.Ref) error {
	q := url.Values{"fromImage": {r.Name()}, "tag": {r.Tag}}
	res, err := a.dc.Do(ctx, http.MethodPost, "/images/create", q, nil, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var l struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(sc.Bytes(), &l) == nil && l.Error != "" {
			return errors.New(l.Error)
		}
	}
	return sc.Err()
}

func writeKeepingMode(file string, b []byte) error {
	fi, err := os.Stat(file)
	if err != nil {
		return err
	}
	tmp := file + ".docklet-tmp"
	if err := os.WriteFile(tmp, b, fi.Mode().Perm()); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// oldName is what a standalone container is called while its replacement starts.
func oldName(name string) string { return name + "-docklet-old" }

// recreate starts the container again from image: Compose projects with Compose,
// standalone containers from their own settings, keeping the old one stopped and
// renamed until the new one is healthy. It returns the new container's ID.
func (a *Agent) recreate(ctx context.Context, c *inspected, end ApplyLine, image string) (string, error) {
	if end.Project != "" {
		if err := a.composeService(ctx, end.Project, end.File, end.Service); err != nil {
			return "", err
		}
		n, err := a.inspect(ctx, c.name())
		if err != nil {
			return "", err
		}
		return n.ID, nil
	}
	return a.recreateStandalone(ctx, c, image)
}

// composeService recreates one service of a project from its file as it is now.
func (a *Agent) composeService(ctx context.Context, project, file, service string) error {
	if a.run == nil || a.run.CLI == nil {
		return errors.New("this agent can't run the docker command")
	}
	args := []string{"compose", "-p", project, "-f", file, "up", "-d", "--no-deps", "--force-recreate", "--pull", "never", service}
	var last []string
	code, err := a.run.CLI.Run(ctx, filepath.Dir(file), args, func(l cli.Line) {
		last = append(last, l.Text)
		if len(last) > 5 {
			last = last[1:]
		}
	})
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("docker compose up failed: %s", strings.Join(last, " "))
	}
	return nil
}

func (a *Agent) recreateStandalone(ctx context.Context, c *inspected, image string) (string, error) {
	var full map[string]any
	if err := a.dc.JSON(ctx, http.MethodGet, "/containers/"+c.ID+"/json", nil, nil, &full); err != nil {
		return "", err
	}
	cfg, _ := full["Config"].(map[string]any)
	if cfg == nil {
		cfg = map[string]any{}
	}
	cfg["Image"] = image
	if h, _ := cfg["Hostname"].(string); len(c.ID) >= 12 && h == c.ID[:12] {
		delete(cfg, "Hostname") // the old container's ID: the new one gets its own
	}
	var old struct{ Config map[string]any }
	if err := a.dc.JSON(ctx, http.MethodGet, "/images/"+url.PathEscape(c.Image)+"/json", nil, nil, &old); err == nil {
		dropImageDefaults(cfg, old.Config)
	}
	body := map[string]any{}
	for k, v := range cfg {
		body[k] = v
	}
	hc, _ := full["HostConfig"].(map[string]any)
	if hc != nil {
		var mounts []docker.Mount
		if b, err := json.Marshal(full["Mounts"]); err == nil {
			_ = json.Unmarshal(b, &mounts)
		}
		keepAnonymousVolumes(hc, mounts)
	}
	body["HostConfig"] = hc
	if ns, ok := full["NetworkSettings"].(map[string]any); ok {
		eps := map[string]any{}
		if nets, ok := ns["Networks"].(map[string]any); ok {
			for n, v := range nets {
				m, _ := v.(map[string]any)
				ep := map[string]any{}
				if m != nil {
					for _, k := range []string{"Aliases", "IPAMConfig", "Links", "DriverOpts", "MacAddress"} {
						if m[k] != nil {
							ep[k] = m[k]
						}
					}
				}
				eps[n] = ep
			}
		}
		body["NetworkingConfig"] = map[string]any{"EndpointsConfig": eps}
	}
	name := c.name()
	if err := a.post(ctx, "/containers/"+c.ID+"/rename", url.Values{"name": {oldName(name)}}); err != nil {
		return "", fmt.Errorf("couldn't rename the old container: %w", err)
	}
	if c.State.Running {
		if err := a.post(ctx, "/containers/"+c.ID+"/stop", nil); err != nil {
			_ = a.post(ctx, "/containers/"+c.ID+"/rename", url.Values{"name": {name}})
			return "", fmt.Errorf("couldn't stop the old container: %w", err)
		}
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := a.dc.JSON(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, body, &created); err != nil {
		a.restoreOld(ctx, c)
		return "", fmt.Errorf("couldn't create the new container: %w", err)
	}
	if err := a.post(ctx, "/containers/"+created.ID+"/start", nil); err != nil {
		return created.ID, fmt.Errorf("the new container didn't start: %w", err)
	}
	return created.ID, nil
}

func (a *Agent) post(ctx context.Context, path string, q url.Values) error {
	res, err := a.dc.Do(ctx, http.MethodPost, path, q, nil, "")
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

// restoreOld gives a standalone container its name back and starts it.
func (a *Agent) restoreOld(ctx context.Context, c *inspected) {
	_ = a.post(ctx, "/containers/"+c.ID+"/rename", url.Values{"name": {c.name()}})
	if c.State.Running {
		_ = a.post(ctx, "/containers/"+c.ID+"/start", nil)
	}
}

// dropOld removes a standalone container's old self once the new one is healthy.
func (a *Agent) dropOld(ctx context.Context, c *inspected) {
	if c.Config.Labels[composeProject] != "" {
		return // Compose already replaced it
	}
	res, err := a.dc.Do(ctx, http.MethodDelete, "/containers/"+c.ID, url.Values{"force": {"1"}}, nil, "")
	if err == nil {
		res.Body.Close()
	}
}

// waitHealthy waits for a recreated container. With a health check it takes Docker's
// verdict: healthy, or unhealthy once the check has failed its retries after its start
// period, however long the container's own settings make that. Without one, it must
// still be running, without restarts, after RunningWait.
func (a *Agent) waitHealthy(ctx context.Context, id string) error {
	var deadline time.Time
	first, health := -1, false
	for {
		c, err := a.inspect(ctx, id)
		if err != nil {
			return fmt.Errorf("the new container is gone: %v", err)
		}
		if first < 0 {
			first, health = c.RestartCount, c.hasHealth()
			deadline = time.Now().Add(RunningWait)
			if health {
				deadline = time.Now().Add(HealthBackstop)
			}
		}
		switch {
		case !c.State.Running && !c.State.Restarting:
			return errors.New("The new container stopped.")
		case c.RestartCount > first || c.State.Restarting:
			return errors.New("The new container keeps restarting.")
		case health && c.State.Health != nil && c.State.Health.Status == "healthy":
			return nil
		case health && c.State.Health != nil && c.State.Health.Status == "unhealthy":
			return errors.New("The new container is unhealthy.")
		}
		if time.Now().After(deadline) {
			if health {
				return fmt.Errorf("Docker still hadn't said whether it's healthy after %d minutes.", int(HealthBackstop.Minutes()))
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(healthPoll):
		}
	}
}

// putBack undoes a failed update: the old compose.yaml, the old image under its
// old name, and the container recreated from it.
func (a *Agent) putBack(ctx context.Context, c *inspected, end ApplyLine, oldYAML []byte) error {
	if oldYAML != nil {
		if err := writeKeepingMode(end.File, oldYAML); err != nil {
			return err
		}
	}
	if err := a.tag(ctx, c.Image, end.From); err != nil {
		return err
	}
	if end.Project != "" {
		return a.composeService(ctx, end.Project, end.File, end.Service)
	}
	if n, err := a.inspect(ctx, c.name()); err == nil && n.ID != c.ID {
		res, err := a.dc.Do(ctx, http.MethodDelete, "/containers/"+n.ID, url.Values{"force": {"1"}}, nil, "")
		if err == nil {
			res.Body.Close()
		}
	}
	a.restoreOld(ctx, c)
	return nil
}

// ---- database dumps ----

// keepDumps is how many dumps are kept per container.
const keepDumps = 3

// dumpDatabase writes a dump of every database in the container to
// <backups>/<container>/<container>-<time>.sql and keeps the last three.
func (a *Agent) dumpDatabase(ctx context.Context, c *inspected, db, backups string) (string, error) {
	var cmd []string
	switch db {
	case "postgres":
		user := envOf(c.Config.Env, "POSTGRES_USER")
		if user == "" {
			user = "postgres"
		}
		cmd = []string{"pg_dumpall", "-U", user}
	case "mysql":
		cmd = []string{"sh", "-c", `exec mysqldump --all-databases --single-transaction -uroot -p"$MYSQL_ROOT_PASSWORD"`}
	case "mariadb":
		cmd = []string{"sh", "-c", `exec mariadb-dump --all-databases --single-transaction -uroot -p"${MARIADB_ROOT_PASSWORD:-$MYSQL_ROOT_PASSWORD}"`}
	default:
		return "", fmt.Errorf("no dump for %s", db)
	}
	dir := filepath.Join(backups, safeTag(c.name()))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	p := filepath.Join(dir, safeTag(c.name())+"-"+time.Now().UTC().Format("20060102-150405")+".sql")
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	var stderr strings.Builder
	code, err := a.dc.Exec(ctx, c.ID, docker.ExecConfig{Cmd: cmd}, func(fr docker.Frame) error {
		if fr.Stream == 2 {
			if stderr.Len() < 2000 {
				stderr.Write(fr.Data)
			}
			return nil
		}
		_, err := f.Write(fr.Data)
		return err
	})
	cerr := f.Close()
	if err == nil && code != 0 {
		err = fmt.Errorf("%s exited with %d: %s", cmd[0], code, strings.TrimSpace(stderr.String()))
	}
	if err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
		return "", err
	}
	pruneDumps(dir)
	return p, nil
}

func envOf(env []string, key string) string {
	for _, e := range env {
		if k, v, ok := strings.Cut(e, "="); ok && k == key {
			return v
		}
	}
	return ""
}

func pruneDumps(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names) // the times in the names sort oldest first
	for len(names) > keepDumps {
		os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}

// ---- Roll back, Unpin and the sweep ----

// RollbackRequest is POST /updates/rollback: an earlier update to undo.
type RollbackRequest struct {
	Container string `json:"container"`
	From      string `json:"from"` // the reference to go back to
	OldImage  string `json:"oldImage"`
	Keep      string `json:"keep"`
}

func (a *Agent) handleUpdateRollback(w http.ResponseWriter, r *http.Request) {
	var req RollbackRequest
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	ctx := context.WithoutCancel(r.Context())
	if pt, ok := a.partOf(ctx, req.Container); ok {
		httpx.Fail(w, pt.refuse("roll back %s"))
		return
	}
	c, err := a.inspect(ctx, req.Container)
	if err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	end := ApplyLine{From: req.From, Project: c.Config.Labels[composeProject], Service: c.Config.Labels[composeService]}
	image := req.OldImage
	if req.Keep != "" {
		image = req.Keep
	}
	if err := a.tag(ctx, image, req.From); err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "no_image", "The kept image is gone: "+err.Error()))
		return
	}
	var newID string
	if end.Project != "" {
		end.File = a.composeFileOf(c.Config.Labels)
		if end.File == "" {
			httpx.Fail(w, httpx.Errorf(http.StatusConflict, "no_file", "Docklet can't reach this project's compose.yaml."))
			return
		}
		if c.Config.Image != req.From {
			b, err := os.ReadFile(end.File)
			if err == nil {
				b, _, err = imageupdates.ReplaceImage(b, end.Service, req.From)
			}
			if err == nil {
				err = writeKeepingMode(end.File, b)
			}
			if err != nil {
				httpx.Fail(w, httpx.Errorf(http.StatusConflict, "compose", "Can't put the image line back: "+err.Error()))
				return
			}
		}
	}
	newID, err = a.recreate(ctx, c, end, req.From)
	if err == nil {
		err = a.waitHealthy(ctx, newID)
	}
	if err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusBadGateway, "rollback", err.Error()))
		return
	}
	a.dropOld(ctx, c)
	httpx.JSON(w, http.StatusOK, map[string]string{"container": c.name(), "image": req.From})
}

// handleUpdateUnpin changes a pinned image line (name:tag@sha256:…) to its tag in
// the container's compose.yaml, and recreates it from there.
func (a *Agent) handleUpdateUnpin(w http.ResponseWriter, r *http.Request) {
	var req struct{ Container string }
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	ctx := r.Context()
	if pt, ok := a.partOf(ctx, req.Container); ok {
		httpx.Fail(w, pt.refuse("recreate %s"))
		return
	}
	c, err := a.inspect(ctx, req.Container)
	if err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	project, service := c.Config.Labels[composeProject], c.Config.Labels[composeService]
	file := a.composeFileOf(c.Config.Labels)
	if project == "" || file == "" {
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "no_file", "Only a container from a compose.yaml Docklet can reach can be unpinned."))
		return
	}
	b, err := os.ReadFile(file)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	il, err := imageupdates.FindImageLine(b, service)
	if err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "compose", err.Error()))
		return
	}
	ref, err := registry.Parse(il.Value)
	if err != nil || ref.Digest == "" || !strings.Contains(strings.Split(il.Value, "@")[0], ":") {
		httpx.Fail(w, httpx.Errorf(http.StatusConflict, "no_tag", "The image line has no tag to go back to."))
		return
	}
	tagged := strings.Split(il.Value, "@")[0]
	if b, _, err = imageupdates.ReplaceImage(b, service, tagged); err == nil {
		err = writeKeepingMode(file, b)
	}
	if err == nil {
		if r, perr := registry.Parse(tagged); perr == nil {
			_ = a.tag(ctx, c.Image, r.String()) // the image it runs is that tag's image
		}
		err = a.composeService(ctx, project, file, service)
	}
	if err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusBadGateway, "unpin", err.Error()))
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"container": c.name(), "image": tagged})
}

// handleUpdateSweep removes the tags that kept old images for Roll back.
func (a *Agent) handleUpdateSweep(w http.ResponseWriter, r *http.Request) {
	var req struct{ Tags []string }
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	done := []string{}
	for _, t := range req.Tags {
		if !strings.HasPrefix(t, KeepRepo+"/") {
			continue
		}
		res, err := a.dc.Do(r.Context(), http.MethodDelete, "/images/"+url.PathEscape(t), url.Values{"noprune": {"0"}}, nil, "")
		if err == nil {
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
		}
		// Gone already, or still in use (a container went back to it): either way, done.
		if err == nil || docker.IsNotFound(err) || docker.IsConflict(err) {
			done = append(done, t)
		}
	}
	httpx.JSON(w, http.StatusOK, map[string][]string{"removed": done})
}

// dropImageDefaults takes out of a container's settings what it only has because its
// old image set it: the old image's environment, labels, command, entry point and
// the like. The new container then gets the new image's own, as a fresh docker run
// would: postgres:17 shouldn't keep postgres:16's PG_VERSION and PATH, nor an image's
// version label its old version. What the container set itself stays.
func dropImageDefaults(cfg, img map[string]any) {
	if img == nil {
		return
	}
	if env, ok := cfg["Env"].([]any); ok {
		def := map[string]bool{}
		if ie, ok := img["Env"].([]any); ok {
			for _, e := range ie {
				if s, ok := e.(string); ok {
					def[s] = true
				}
			}
		}
		keep := []any{}
		for _, e := range env {
			if s, ok := e.(string); !ok || !def[s] {
				keep = append(keep, e)
			}
		}
		cfg["Env"] = keep
	}
	for _, k := range []string{"Labels", "ExposedPorts", "Volumes"} {
		m, ok := cfg[k].(map[string]any)
		im, _ := img[k].(map[string]any)
		if !ok || im == nil {
			continue
		}
		keep := map[string]any{}
		for key, v := range m {
			if iv, ok := im[key]; !ok || !reflect.DeepEqual(iv, v) {
				keep[key] = v
			}
		}
		cfg[k] = keep
	}
	same := func(k string) bool { return reflect.DeepEqual(cfg[k], img[k]) }
	// The image's command goes with its entry point: one set on the container
	// clears the image's command.
	if same("Entrypoint") {
		if same("Cmd") {
			delete(cfg, "Cmd")
		}
		delete(cfg, "Entrypoint")
	}
	for _, k := range []string{"WorkingDir", "User", "Healthcheck", "StopSignal", "Shell", "OnBuild"} {
		if same(k) {
			delete(cfg, k)
		}
	}
}

// keepAnonymousVolumes adds the container's anonymous volumes (from an image's VOLUME,
// with nothing mounted there) to its binds by name, so its replacement mounts the
// same ones rather than fresh, empty volumes: a database run without -v keeps its data.
func keepAnonymousVolumes(hc map[string]any, mounts []docker.Mount) {
	covered := map[string]bool{}
	binds, _ := hc["Binds"].([]any)
	for _, b := range binds {
		if s, ok := b.(string); ok {
			if parts := strings.Split(s, ":"); len(parts) >= 2 {
				covered[filepath.Clean(parts[1])] = true
			}
		}
	}
	if ms, ok := hc["Mounts"].([]any); ok {
		for _, m := range ms {
			if mm, ok := m.(map[string]any); ok {
				if t, ok := mm["Target"].(string); ok {
					covered[filepath.Clean(t)] = true
				}
			}
		}
	}
	for _, m := range mounts {
		if m.Type != "volume" || m.Name == "" || covered[filepath.Clean(m.Destination)] {
			continue
		}
		bind := m.Name + ":" + m.Destination
		if !m.RW {
			bind += ":ro"
		}
		binds = append(binds, bind)
	}
	if len(binds) > 0 {
		hc["Binds"] = binds
	}
}

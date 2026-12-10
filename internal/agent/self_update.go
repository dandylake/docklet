package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"

	"docklet/internal/docker"
	"docklet/internal/httpx"
	"docklet/internal/registry"
	"docklet/internal/updates"
)

// Update Docklet: an agent moves its own container (the panel's, for the built-in
// agent) to a newer Docklet image. A process can't replace the container it runs in,
// since stopping that stops it, so the agent pulls the new image and hands the swap
// to a helper: a short-lived container started from the image the agent runs now
// (so the helper's code is known to be there), with Docker's socket, running
// `docklet self-replace`. The helper waits a moment for the agent's answer to reach
// the panel, then renames and stops the old container, creates the new one with the
// same settings, and waits for Docker's health check. When the new one isn't healthy
// it removes it and starts the old one again. Its last log line says how it went;
// the agent reads it back (GET /self/update) and removes the helper.

// ReplaceLabel marks the update helper; its value is the name of the container it
// replaces. Not HelperLabel: the volume helpers' reaper would remove it mid-swap.
const ReplaceLabel = "docklet.self-replace"

// SelfUpdateRequest is POST /self/update.
type SelfUpdateRequest struct {
	// Version is the release to move to when the container's tag names an exact
	// release (0.4.0, as the join command's agents do). A tag that follows a line
	// (latest, 0.4) is pulled again as it is.
	Version string `json:"version"`
}

// SelfUpdate is POST /self/update's answer.
type SelfUpdate struct {
	// State is started (the helper is on its way) or current (the image is
	// already the newest for its tag).
	State    string `json:"state"`
	From     string `json:"from"`     // the image reference it runs
	To       string `json:"to"`       // the one it moves to
	OldImage string `json:"oldImage"` // the image ID it runs
	Image    string `json:"image"`    // the new image's ID
}

// HelperResult is the last helper's outcome, from GET /self/update.
type HelperResult struct {
	// State is running, done or failed; "" when there's no helper.
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

// ReplaceGrace is how long the helper waits before it stops the old container.
var ReplaceGrace = 3 * time.Second

func (a *Agent) selfUpdateRoutes() {
	a.mux.HandleFunc("POST /self/update", a.handleSelfUpdate)
	a.mux.HandleFunc("GET /self/update", a.handleSelfUpdateResult)
}

// exactRelease is a tag that names one release: 0.4.0, v0.4.0, 0.5.0-rc.1.
var exactRelease = regexp.MustCompile(`^v?\d+\.\d+\.\d+(-[0-9A-Za-z.]+)?$`)

// updateTarget is the reference to move ref to: an exact release tag older than
// version becomes version's, written the same way (with its v or without); any
// other tag stays. A tag is never moved back to an older release.
func updateTarget(ref, version string) (string, error) {
	r, err := registry.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("Docklet's image %q isn't a reference Docklet understands", ref)
	}
	if r.Digest != "" {
		return "", fmt.Errorf("Docklet's image is pinned to a digest (%s). Change it on the host", ref)
	}
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if version == "" || !exactRelease.MatchString(r.Tag) || !updates.Newer(r.Tag, version) {
		return r.String(), nil
	}
	if strings.HasPrefix(r.Tag, "v") {
		version = "v" + version
	}
	return r.WithTag(version), nil
}

func (a *Agent) handleSelfUpdate(w http.ResponseWriter, r *http.Request) {
	var req SelfUpdateRequest
	if r.ContentLength != 0 {
		if err := httpx.Decode(r, &req); err != nil {
			httpx.Fail(w, err)
			return
		}
	}
	res, err := a.startSelfUpdate(r.Context(), req)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

// startSelfUpdate pulls the new image and starts the helper.
func (a *Agent) startSelfUpdate(ctx context.Context, req SelfUpdateRequest) (SelfUpdate, error) {
	s := a.self(ctx)
	if s == nil {
		return SelfUpdate{}, httpx.Errorf(http.StatusConflict, "not_container", "Docklet isn't running in a container here, so it can't update itself. Update it on the host.")
	}
	ins, err := a.dc.Inspect(ctx, s.ID)
	if err != nil {
		return SelfUpdate{}, dockerError(err)
	}
	out := SelfUpdate{From: ins.Config.Image, OldImage: ins.Image}
	if out.To, err = updateTarget(out.From, req.Version); err != nil {
		return SelfUpdate{}, httpx.Errorf(http.StatusConflict, "pinned", err.Error()+".")
	}
	sock, err := a.socketBind(ins)
	if err != nil {
		return SelfUpdate{}, httpx.Errorf(http.StatusConflict, "no_socket", err.Error())
	}
	helper := s.Name + "-update"
	if h, err := a.inspect(ctx, helper); err == nil {
		if h.State.Running {
			return SelfUpdate{}, httpx.Errorf(http.StatusConflict, "busy", "An update of Docklet is already under way here.")
		}
		a.removeContainer(ctx, h.ID) // an earlier run's, never read back
	}

	to, _ := registry.Parse(out.To)
	if err := a.pull(ctx, to); err != nil {
		return SelfUpdate{}, httpx.Errorf(http.StatusBadGateway, "pull", fmt.Sprintf("Couldn't pull %s: %v", out.To, err))
	}
	var im struct {
		ID string `json:"Id"`
	}
	if err := a.dc.JSON(ctx, http.MethodGet, "/images/"+url.PathEscape(out.To)+"/json", nil, nil, &im); err != nil {
		return SelfUpdate{}, dockerError(err)
	}
	out.Image = im.ID
	if out.Image == out.OldImage {
		out.State = "current"
		return out, nil
	}

	body := map[string]any{
		"Image":       out.OldImage,
		"Entrypoint":  []string{"docklet"},
		"Cmd":         []string{"self-replace", "--container", s.ID, "--image", out.To},
		"Env":         []string{"DOCKER_HOST=" + a.dc.Host()},
		"Labels":      map[string]string{ReplaceLabel: s.Name},
		"Healthcheck": map[string]any{"Test": []string{"NONE"}},
		"HostConfig":  map[string]any{"Binds": []string{sock}, "NetworkMode": "none"},
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := a.dc.JSON(ctx, http.MethodPost, "/containers/create", url.Values{"name": {helper}}, body, &created); err != nil {
		return SelfUpdate{}, httpx.Errorf(http.StatusBadGateway, "helper", "Couldn't create the container that updates Docklet: "+err.Error())
	}
	if err := a.post(ctx, "/containers/"+created.ID+"/start", nil); err != nil {
		a.removeContainer(ctx, created.ID)
		return SelfUpdate{}, httpx.Errorf(http.StatusBadGateway, "helper", "Couldn't start the container that updates Docklet: "+err.Error())
	}
	a.log.Info("updating docklet", "from", out.From, "to", out.To, "helper", helper)
	out.State = "started"
	return out, nil
}

// socketBind is the bind that gives the helper the Docker socket this container
// has, as source:target.
func (a *Agent) socketBind(ins docker.ContainerJSON) (string, error) {
	host := a.dc.Host()
	p, ok := strings.CutPrefix(host, "unix://")
	if !ok {
		return "", fmt.Errorf("Docklet reaches Docker at %s, not through its socket, so it can't hand the update to a helper. Update it on the host.", host)
	}
	for _, m := range ins.Mounts {
		if m.Type == "bind" && path.Clean(m.Destination) == path.Clean(p) {
			return m.Source + ":" + m.Destination, nil
		}
	}
	return "", fmt.Errorf("Docklet can't find how Docker's socket (%s) is mounted into its container. Update it on the host.", p)
}

func (a *Agent) removeContainer(ctx context.Context, id string) {
	res, err := a.dc.Do(ctx, http.MethodDelete, "/containers/"+url.PathEscape(id), url.Values{"force": {"1"}}, nil, "")
	if err == nil {
		res.Body.Close()
	}
}

// handleSelfUpdateResult says how the last helper went, and removes it once it's done.
func (a *Agent) handleSelfUpdateResult(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s := a.self(ctx)
	if s == nil {
		httpx.JSON(w, http.StatusOK, HelperResult{})
		return
	}
	h, err := a.inspect(ctx, s.Name+"-update")
	if err != nil || h.Config.Labels[ReplaceLabel] != s.Name {
		httpx.JSON(w, http.StatusOK, HelperResult{})
		return
	}
	if h.State.Running || h.State.Restarting {
		httpx.JSON(w, http.StatusOK, HelperResult{State: "running"})
		return
	}
	res := HelperResult{State: "failed", Message: "The helper stopped without saying how it went."}
	_ = a.dc.Logs(ctx, h.ID, docker.LogOptions{Tail: "20", Stdout: true, Stderr: true}, func(l docker.Line) error {
		var out struct {
			Outcome string `json:"outcome"`
			Message string `json:"message"`
		}
		if json.Unmarshal([]byte(l.Text), &out) == nil && out.Outcome != "" {
			res.State, res.Message = out.Outcome, out.Message
		}
		return nil
	})
	a.removeContainer(ctx, h.ID)
	httpx.JSON(w, http.StatusOK, res)
}

// ReplaceBackstop is the longest the helper waits for the new container to be healthy.
var ReplaceBackstop = 10 * time.Minute

// Replace is the helper's work: move container id to image, putting the old
// container back when the new one isn't healthy. Run by `docklet self-replace`.
func (a *Agent) Replace(ctx context.Context, id, image string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(ReplaceGrace):
	}
	c, err := a.inspect(ctx, id)
	if err != nil {
		return fmt.Errorf("can't find Docklet's container: %w", err)
	}
	newID, err := a.recreateStandalone(ctx, c, image)
	if err == nil {
		wctx, cancel := context.WithTimeout(ctx, ReplaceBackstop)
		err = a.waitHealthy(wctx, newID)
		cancel()
		if errors.Is(err, context.DeadlineExceeded) {
			err = fmt.Errorf("Docker still hadn't said whether it's healthy after %d minutes.", int(ReplaceBackstop.Minutes()))
		}
	}
	if err == nil {
		a.removeContainer(ctx, c.ID)
		return nil
	}
	// Put the old one back: the new container goes, the old gets its name and starts.
	if newID != "" {
		a.removeContainer(ctx, newID)
	} else if n, ierr := a.inspect(ctx, c.name()); ierr == nil && n.ID != c.ID {
		a.removeContainer(ctx, n.ID)
	}
	// A tag pulled again (latest) now names the new image: give it back to the old
	// one, so docker compose up on the host doesn't bring the new one back.
	if image == c.Config.Image {
		_ = a.tag(ctx, c.Image, image)
	}
	a.restoreOld(ctx, c)
	return err
}

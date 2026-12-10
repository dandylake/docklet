package agent

// Running what the Run dialog previewed, and redeploying stacks: the CLI's output
// streams back as NDJSON for the panel's deploy jobs. Closing the request kills
// the CLI.

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"

	"docklet/internal/cli"
	"docklet/internal/files"
	"docklet/internal/httpx"
	"docklet/internal/run"
)

// ExecLine is one line of /run/exec's and /stacks/{project}/up's stream.
type ExecLine struct {
	T string `json:"t"` // start, line, end, error, ping
	// start: what is being run.
	Name     string `json:"name,omitempty"` // the container (empty when Docker picks one) or the project
	Image    string `json:"image,omitempty"`
	File     string `json:"file,omitempty"` // the project's Compose file
	OpenPort int    `json:"openPort,omitempty"`
	// line: one line of output; S is "cmd" for the command itself, then "out" or "err".
	S string `json:"s,omitempty"`
	X string `json:"x,omitempty"`
	// end: the exit code, and what's there afterwards.
	Code       int    `json:"code"`
	ID         string `json:"id,omitempty"`         // docker run: the new container
	Containers int    `json:"containers,omitempty"` // compose: the project's containers
	// error: why it couldn't run to the end.
	Message string `json:"message,omitempty"`
}

func (a *Agent) runExecRoutes() {
	a.mux.HandleFunc("POST /run/exec", a.handleRunExec)
	a.mux.HandleFunc("POST /stacks/{project}/up", a.handleStackUp)
}

// handleRunExec runs a docker run command or deploys a Compose file, after the
// same checks as the preview: a request the preview would refuse is refused here.
// A Compose file is saved to the stacks folder first, owned like the folder.
func (a *Agent) handleRunExec(w http.ResponseWriter, r *http.Request) {
	var req PreviewRequest
	if err := decodeJSON(r.Body, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	if a.run == nil {
		httpx.Fail(w, httpx.Errorf(http.StatusNotImplemented, "no_run", "This agent can't run commands."))
		return
	}
	if req.Mode == "compose" && a.isSelfProject(r.Context(), req.Project) {
		httpx.Fail(w, selfError("deploy over its own Compose project"))
		return
	}
	var p *Preview
	var err error
	switch req.Mode {
	case "run":
		p, err = a.previewRun(r.Context(), req.Command)
	case "compose":
		p, err = a.previewCompose(r.Context(), req)
	default:
		err = httpx.Errorf(http.StatusBadRequest, "bad_mode", `mode must be "run" or "compose".`)
	}
	if err != nil {
		httpx.Fail(w, dockerError(err))
		return
	}
	p.finish()
	if p.Error != "" {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", p.Error))
		return
	}
	if !p.Ready {
		for _, c := range p.Checks {
			if c.Level == CheckError {
				httpx.Fail(w, httpx.Errorf(http.StatusConflict, "not_ready", c.Text+"."))
				return
			}
		}
	}

	start := ExecLine{T: "start", Name: p.Name, OpenPort: p.OpenPort}
	dir := ""
	if req.Mode == "run" {
		dr, _ := PrepareRun(req.Command) // the preview has parsed it already
		start.Image = dr.Image
	} else {
		if err := a.saveStack(r.Context(), req.Project, req.YAML, req.Replace); err != nil {
			httpx.Fail(w, err)
			return
		}
		start.File, dir = p.File, filepath.Dir(p.File)
	}
	a.streamCLI(w, r, dir, p.Args, p.Display, start, func(ctx context.Context, end *ExecLine, out []cli.Line) {
		if req.Mode == "run" {
			end.ID = containerID(out)
		} else {
			end.Containers = a.projectContainers(ctx, req.Project)
		}
	})
}

// handleStackUp redeploys a project in the stacks folder from its file as it is:
// `docker compose up -d --remove-orphans`, without pulling newer images.
func (a *Agent) handleStackUp(w http.ResponseWriter, r *http.Request) {
	if a.run == nil {
		httpx.Fail(w, httpx.Errorf(http.StatusNotImplemented, "no_run", "This agent can't run commands."))
		return
	}
	project := r.PathValue("project")
	if err := run.ValidProject(project); err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", err.Error()))
		return
	}
	if a.isSelfProject(r.Context(), project) {
		httpx.Fail(w, selfError("redeploy its own Compose project"))
		return
	}
	stacks, err := a.stacksDir()
	if err != nil {
		httpx.Fail(w, httpx.Errorf(http.StatusServiceUnavailable, "no_stacks", err.Error()))
		return
	}
	file, ok := stackFile(stacks, project)
	if !ok {
		httpx.Fail(w, httpx.Errorf(http.StatusNotFound, "no_stack", project+" isn't a project in the stacks folder."))
		return
	}
	args := composeUp(project, file, false)
	start := ExecLine{T: "start", Name: project, File: file}
	a.streamCLI(w, r, filepath.Dir(file), args, "docker "+strings.Join(args, " "), start, func(ctx context.Context, end *ExecLine, _ []cli.Line) {
		end.Containers = a.projectContainers(ctx, project)
	})
}

// saveStack writes a project's Compose file. New folders and files take the
// stacks folder's owner. Without replace, a file already there is refused.
func (a *Agent) saveStack(ctx context.Context, project, yaml string, replace bool) error {
	stacks, err := a.stacksDir()
	if err != nil {
		return httpx.Errorf(http.StatusServiceUnavailable, "no_stacks", err.Error())
	}
	h, err := files.OpenHost("host", stacks)
	if err != nil {
		return err
	}
	defer h.Close()
	if err := h.Mkdir(ctx, "/"+project); err != nil && !errors.Is(err, files.ErrExists) {
		return fsError(err)
	}
	_, err = h.Write(ctx, "/"+project+"/"+run.ComposeFile, strings.NewReader(yaml), files.WriteOptions{Create: !replace, Size: int64(len(yaml))})
	if errors.Is(err, files.ErrExists) {
		return httpx.Errorf(http.StatusConflict, "not_ready", project+" already exists in the stacks folder.")
	}
	if err != nil {
		return fsError(err)
	}
	return nil
}

// streamCLI runs docker with args and streams the start line, the command, the
// output and the end line. finish fills in the end line once docker has exited.
func (a *Agent) streamCLI(w http.ResponseWriter, r *http.Request, dir string, args []string, display string, start ExecLine,
	finish func(ctx context.Context, end *ExecLine, out []cli.Line)) {
	lines := make(chan any, 256)
	errc := make(chan error, 1)
	lines <- start
	lines <- ExecLine{T: "line", S: "cmd", X: "$ " + display}
	go func() {
		var out []cli.Line
		code, err := a.run.CLI.Run(r.Context(), dir, args, func(l cli.Line) {
			if l.Stream == cli.Stdout {
				out = append(out, l)
				if len(out) > 50 {
					out = out[1:]
				}
			}
			select {
			case lines <- ExecLine{T: "line", S: l.Stream, X: l.Text}:
			case <-r.Context().Done():
			}
		})
		switch {
		case errors.Is(err, cli.ErrNoCLI):
			errc <- errors.New("the docker command-line tool isn't installed where Docklet runs")
			return
		case err != nil:
			errc <- err
			return
		}
		end := ExecLine{T: "end", Code: code}
		if code == 0 {
			finish(r.Context(), &end, out)
		}
		lines <- end
		errc <- nil
	}()
	ndjson(w, r, lines, errc)
}

var idRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// containerID is the ID docker run -d prints last.
func containerID(out []cli.Line) string {
	for i := len(out) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(out[i].Text); idRe.MatchString(t) {
			return t
		}
	}
	return ""
}

// projectContainers counts a Compose project's containers, running or not.
func (a *Agent) projectContainers(ctx context.Context, project string) int {
	ctrs, err := a.dc.Containers(ctx, true)
	if err != nil {
		return 0
	}
	n := 0
	for _, c := range ctrs {
		if c.Labels["com.docker.compose.project"] == project {
			n++
		}
	}
	return n
}

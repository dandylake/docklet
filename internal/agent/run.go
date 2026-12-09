package agent

// The Run dialog's preview: what a pasted docker run command or Compose file will
// do on this machine, and the pre-flight checks. Nothing runs here but `docker
// compose config`, which reads the file and talks to no engine.

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"docklet/internal/cli"
	"docklet/internal/docker"
	"docklet/internal/httpx"
	"docklet/internal/registry"
	"docklet/internal/run"
)

// CLI runs the docker command-line tool; *cli.Runner is the real one.
type CLI interface {
	Run(ctx context.Context, dir string, args []string, onLine func(cli.Line)) (int, error)
}

// RunConfig sets up the Run routes.
type RunConfig struct {
	CLI CLI
	// HostProc is the host's /proc, to see which ports are listened on outside
	// containers. Empty: only containers are checked.
	HostProc string
	// Self is Docklet's own container, whose mounts tell how host paths map to the
	// paths Docklet sees. Empty when Docklet runs straight on the host.
	Self string
	// TempDir holds Compose files while they're previewed; empty means the system's.
	TempDir string
	// Registry checks images for updates; nil means the public registries.
	Registry *registry.Client
	// Backups is where database dumps go before an update (DOCKLET_BACKUPS); empty
	// or missing means no dumps.
	Backups string
}

// EnableRun turns on the Run routes. The stacks folder comes from EnableFiles.
func (a *Agent) EnableRun(cfg RunConfig) { a.run = &cfg }

func (a *Agent) runRoutes() {
	a.mux.HandleFunc("POST /run/preview", a.handleRunPreview)
	a.runExecRoutes()
}

// PreviewRequest is what the Run dialog sends as it's typed in.
type PreviewRequest struct {
	Mode    string `json:"mode"` // "run" or "compose"
	Command string `json:"command,omitempty"`
	Project string `json:"project,omitempty"`
	YAML    string `json:"yaml,omitempty"`
	Pull    bool   `json:"pull,omitempty"` // compose: pull newer images first
	// Replace lets a deploy overwrite the project a failed deploy from the same
	// dialog left behind. The panel sets it only after checking that job.
	Replace bool `json:"replace,omitempty"`
}

// Check levels, worst last.
const (
	CheckInfo  = "info"
	CheckOK    = "ok"
	CheckWarn  = "warn"
	CheckError = "error" // blocks the run
)

// Check is one line under "What will happen".
type Check struct {
	Level string    `json:"level"`
	Text  string    `json:"text"`
	Open  *FileLink `json:"open,omitempty"` // a file the check is about, for the editor
	// A published port that's taken, and the next one up that's free.
	Port    int `json:"port,omitempty"`
	Suggest int `json:"suggest,omitempty"`
}

// FileLink names a file in Files.
type FileLink struct {
	Location string `json:"t"` // "host:stacks"
	Path     string `json:"path"`
}

// Row is one fact of the preview: "Image", "jellyfin/jellyfin:10.10 · will be pulled".
type Row struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// Preview is what will happen. When Error is set, what was pasted can't run as it
// is and only Error is shown.
type Preview struct {
	Error  string  `json:"error,omitempty"`
	Rows   []Row   `json:"rows"`
	Checks []Check `json:"checks"`
	// Ready is true when no check is an error: the button can be pressed.
	Ready bool `json:"ready"`
	// Args is what runs after "docker"; Display is the first line of the output,
	// shortened: "docker run -d --name jellyfin … jellyfin/jellyfin:10.10".
	Args    []string `json:"args,omitempty"`
	Display string   `json:"display,omitempty"`
	// Name is the container's name (empty when Docker picks one) or the project's.
	Name string `json:"name,omitempty"`
	// File is where the Compose file is saved, as this machine's path.
	File string `json:"file,omitempty"`
	// OpenPort is the first published TCP port reachable from outside, for the
	// finished view's link; 0 when there's none.
	OpenPort int `json:"openPort,omitempty"`
}

func (a *Agent) handleRunPreview(w http.ResponseWriter, r *http.Request) {
	var req PreviewRequest
	if err := decodeJSON(r.Body, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	if a.run == nil {
		httpx.Fail(w, httpx.Errorf(http.StatusNotImplemented, "no_run", "This agent can't run commands."))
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
	httpx.JSON(w, http.StatusOK, p)
}

func (p *Preview) finish() {
	if p.Rows == nil {
		p.Rows = []Row{}
	}
	if p.Checks == nil {
		p.Checks = []Check{}
	}
	p.Ready = p.Error == "" && !slices.ContainsFunc(p.Checks, func(c Check) bool { return c.Level == CheckError })
}

// failed turns a problem with what was pasted into a preview; other errors pass.
func failed(err error) (*Preview, error) {
	var re *run.Error
	if errors.As(err, &re) {
		return &Preview{Error: re.Msg}, nil
	}
	return nil, err
}

// ---- docker run ----

// PrepareRun reads a pasted docker run command: the words that will run.
func PrepareRun(command string) (*run.DockerRun, error) {
	words, err := run.Words(command)
	if err != nil {
		return nil, err
	}
	return run.ParseDockerRun(words)
}

func (a *Agent) previewRun(ctx context.Context, command string) (*Preview, error) {
	dr, err := PrepareRun(command)
	if err != nil {
		return failed(err)
	}
	ctrs, err := a.dc.Containers(ctx, true)
	if err != nil {
		return nil, err
	}
	host := a.hostName(ctx)
	p := &Preview{Args: dr.Args, Display: shortCommand(dr.Args, dr.Image), Name: dr.Name}

	img := dr.Image
	if have, err := a.exists(ctx, "/images/"+url.PathEscape(dr.Image)+"/json"); err != nil {
		return nil, err
	} else if !have {
		img += " · will be pulled"
	}
	p.Rows = append(p.Rows, Row{"Image", img})
	if dr.Name != "" {
		p.Rows = append(p.Rows, Row{"Container", dr.Name})
	} else {
		p.Rows = append(p.Rows, Row{"Container", "named by Docker"})
	}
	hostNet := dr.Network == "host"
	if rows := portRows(dr.Ports); len(rows) > 0 && !hostNet {
		p.Rows = append(p.Rows, Row{"Ports", strings.Join(rows, "\n")})
	}
	if dr.PublishAll && !hostNet {
		p.Rows = append(p.Rows, Row{"Ports", "every port the image exposes, on ports Docker picks"})
	}
	if len(dr.Mounts) > 0 {
		var lines []string
		for _, m := range dr.Mounts {
			line, err := a.mountLine(ctx, m)
			if err != nil {
				return nil, err
			}
			lines = append(lines, line)
		}
		p.Rows = append(p.Rows, Row{"Volumes", strings.Join(lines, "\n")})
	}
	if dr.Restart != "" {
		p.Rows = append(p.Rows, Row{"Restart", dr.Restart})
	}
	if dr.Network != "" {
		p.Rows = append(p.Rows, Row{"Network", dr.Network})
	}

	if dr.Note != "" {
		p.Checks = append(p.Checks, Check{Level: CheckInfo, Text: dr.Note})
	}
	if !hostNet {
		p.Checks = append(p.Checks, a.portChecks(ctrs, dr.Ports, "", host)...)
		p.OpenPort = openPort(dr.Ports)
	}
	mounts, err := a.selfMounts(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range dr.Mounts {
		if m.Type == run.Bind {
			p.Checks = append(p.Checks, bindCheck(mounts, m.Source, host))
		}
	}
	if dr.Name != "" {
		if c := byName(ctrs, dr.Name); c != nil {
			p.Checks = append(p.Checks, Check{Level: CheckError, Text: fmt.Sprintf("Name %s is used by another container", dr.Name)})
		} else {
			p.Checks = append(p.Checks, Check{Level: CheckOK, Text: fmt.Sprintf("Name %s is not in use", dr.Name)})
		}
	}
	for _, r := range dr.Risks {
		p.Checks = append(p.Checks, Check{Level: CheckWarn, Text: r.Why})
	}
	return p, nil
}

// shortCommand is the command as the output's first line shows it: up to the
// name, then the image.
func shortCommand(args []string, image string) string {
	words := []string{"docker"}
	for i, w := range args {
		if w == image {
			break
		}
		words = append(words, w)
		if (w == "--name" && i+1 < len(args)) || strings.HasPrefix(w, "--name=") {
			if w == "--name" {
				words = append(words, args[i+1])
			}
			if i+2 < len(args) && args[i+2] != image {
				words = append(words, "…")
			}
			break
		}
		if len(words) >= 4 {
			words = append(words, "…")
			break
		}
	}
	return strings.Join(append(words, image), " ")
}

func portRows(ports []run.Port) []string {
	var out []string
	for _, p := range ports {
		host := p.Host
		if host == "" {
			host = "any free port"
		}
		if p.HostIP != "" {
			ip := p.HostIP
			if strings.Contains(ip, ":") {
				ip = "[" + ip + "]"
			}
			host = ip + ":" + host
		}
		out = append(out, host+" → "+p.Container+"/"+p.Proto)
	}
	return out
}

// openPort is the first TCP port published on every address (not only the
// loopback), for "Open http://host:port".
func openPort(ports []run.Port) int {
	for _, p := range ports {
		if p.Proto != "tcp" || p.Host == "" || strings.Contains(p.Host, "-") {
			continue
		}
		if ip := p.HostIP; ip == "127.0.0.1" || ip == "::1" || strings.HasPrefix(ip, "127.") {
			continue
		}
		n, _ := strconv.Atoi(p.Host)
		return n
	}
	return 0
}

// mountLine is a mount as the preview shows it: "jellyfin_config (new) → /config".
func (a *Agent) mountLine(ctx context.Context, m run.Mount) (string, error) {
	src := m.Source
	switch {
	case m.Type == run.Volume && src == "":
		src = "new volume"
	case m.Type == run.Volume:
		have, err := a.exists(ctx, "/volumes/"+url.PathEscape(src))
		if err != nil {
			return "", err
		}
		if !have {
			src += " (new)"
		}
	}
	line := src + " → " + m.Target
	if m.ReadOnly {
		line += ", read-only"
	}
	return line, nil
}

// exists asks the engine whether an object is there: true for 200, false for 404.
func (a *Agent) exists(ctx context.Context, p string) (bool, error) {
	res, err := a.dc.Do(ctx, http.MethodGet, p, nil, nil, "")
	if err != nil {
		if docker.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	res.Body.Close()
	return true, nil
}

func byName(ctrs []docker.ContainerSummary, name string) *docker.ContainerSummary {
	for i, c := range ctrs {
		for _, n := range c.Names {
			if strings.TrimPrefix(n, "/") == name {
				return &ctrs[i]
			}
		}
	}
	return nil
}

func (a *Agent) hostName(ctx context.Context) string {
	if st := a.Status(ctx); st.Name != "" {
		return st.Name
	}
	if h, err := os.Hostname(); err == nil {
		return h
	}
	return "this host"
}

// ---- ports ----

// portChecks says whether each published port is free: no running container
// publishes it (other than those of the project being redeployed) and, when the
// host's /proc is visible, nothing on the host listens on it.
func (a *Agent) portChecks(ctrs []docker.ContainerSummary, ports []run.Port, project, host string) []Check {
	var listening map[string]bool
	if a.run.HostProc != "" {
		listening = hostListening(a.run.HostProc)
	}
	// busy says what holds port n, or "" when it's free.
	busy := func(n int, proto string) string {
		for _, c := range ctrs {
			if c.State != "running" || (project != "" && c.Labels["com.docker.compose.project"] == project) {
				continue
			}
			for _, cp := range c.Ports {
				if cp.PublicPort == n && cp.Type == proto {
					return fmt.Sprintf("Port %d is used by %s", n, strings.TrimPrefix(first(c.Names), "/"))
				}
			}
		}
		if listening[fmt.Sprintf("%s/%d", proto, n)] {
			return fmt.Sprintf("Port %d is in use on %s", n, host)
		}
		return ""
	}
	// Ports this file publishes itself aren't suggested for another of its ports.
	asked := map[int]bool{}
	for _, p := range ports {
		lo, hi := portRange(p.Host)
		for n := lo; n <= hi && lo > 0; n++ {
			asked[n] = true
		}
	}
	var checks []Check
	var free []string
	seen := map[string]bool{}
	for _, p := range ports {
		if p.Host == "" || seen[p.Host+"/"+p.Proto] {
			continue
		}
		seen[p.Host+"/"+p.Proto] = true
		lo, hi := portRange(p.Host)
		problem := ""
		for n := lo; n <= hi && problem == ""; n++ {
			problem = busy(n, p.Proto)
		}
		if problem == "" {
			free = append(free, p.Host)
			continue
		}
		c := Check{Level: CheckError, Text: problem}
		if lo == hi {
			c.Port = lo
			for n := lo + 1; n <= min(lo+200, 65535); n++ {
				if !asked[n] && busy(n, p.Proto) == "" {
					c.Suggest = n
					break
				}
			}
		}
		checks = append(checks, c)
	}
	if len(free) > 0 {
		text := "Port " + free[0] + " is free"
		if len(free) > 1 || strings.Contains(free[0], "-") {
			text = "Ports " + andList(free) + " are free"
		}
		if listening == nil {
			text += " (only containers were checked)"
		}
		checks = append([]Check{{Level: CheckOK, Text: text}}, checks...)
	}
	return checks
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

func portRange(s string) (int, int) {
	lo, hi, ok := strings.Cut(s, "-")
	a, _ := strconv.Atoi(lo)
	if !ok {
		return a, a
	}
	b, _ := strconv.Atoi(hi)
	return a, min(b, a+1000)
}

func andList(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// hostListening reads which ports the host listens on, from the host's /proc/1/net
// (its own network namespace): "tcp/8096", "udp/53". Nil when it can't be read.
func hostListening(proc string) map[string]bool {
	out := map[string]bool{}
	read := false
	for _, f := range []struct{ file, proto, state string }{
		{"tcp", "tcp", "0A"}, {"tcp6", "tcp", "0A"}, // LISTEN
		{"udp", "udp", "07"}, {"udp6", "udp", "07"}, // bound
	} {
		fh, err := os.Open(filepath.Join(proc, "1", "net", f.file))
		if err != nil {
			continue
		}
		read = true
		sc := bufio.NewScanner(fh)
		sc.Scan() // header
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 4 || fields[3] != f.state {
				continue
			}
			_, hexPort, ok := strings.Cut(fields[1], ":")
			if n, err := strconv.ParseUint(hexPort, 16, 16); ok && err == nil {
				out[fmt.Sprintf("%s/%d", f.proto, n)] = true
			}
		}
		fh.Close()
	}
	if !read {
		return nil
	}
	return out
}

// ---- host paths ----

// selfMounts are Docklet's own bind mounts; nil when it isn't in a container.
func (a *Agent) selfMounts(ctx context.Context) ([]docker.Mount, error) {
	if a.run.Self == "" {
		return nil, nil
	}
	ins, err := a.dc.Inspect(ctx, a.run.Self)
	if err != nil {
		if docker.IsNotFound(err) {
			return []docker.Mount{}, nil
		}
		return nil, err
	}
	out := []docker.Mount{}
	for _, m := range ins.Mounts {
		if m.Type == "bind" {
			out = append(out, m)
		}
	}
	return out, nil
}

// seenAt is where Docklet sees a host path: through the bind mount that covers it,
// or as it is when Docklet isn't in a container (mounts nil).
func seenAt(mounts []docker.Mount, hostPath string) (string, bool) {
	if mounts == nil {
		return hostPath, true
	}
	best := -1
	for i, m := range mounts {
		if under(hostPath, m.Source) && (best < 0 || len(m.Source) > len(mounts[best].Source)) {
			best = i
		}
	}
	if best < 0 {
		return "", false
	}
	return path.Join(mounts[best].Destination, strings.TrimPrefix(hostPath, mounts[best].Source)), true
}

// hostPathOf is the reverse: where a path Docklet sees is on the host.
func hostPathOf(mounts []docker.Mount, seen string) (string, bool) {
	if mounts == nil {
		return seen, true
	}
	best := -1
	for i, m := range mounts {
		if under(seen, m.Destination) && (best < 0 || len(m.Destination) > len(mounts[best].Destination)) {
			best = i
		}
	}
	if best < 0 {
		return "", false
	}
	return path.Join(mounts[best].Source, strings.TrimPrefix(seen, mounts[best].Destination)), true
}

// under says whether p is dir or inside it.
func under(p, dir string) bool {
	p, dir = path.Clean(p), path.Clean(dir)
	return p == dir || dir == "/" || strings.HasPrefix(p, dir+"/")
}

func bindCheck(mounts []docker.Mount, hostPath, host string) Check {
	local, ok := seenAt(mounts, hostPath)
	if !ok {
		return Check{Level: CheckInfo, Text: fmt.Sprintf("Docklet can't see %s, so it didn't check that it exists", hostPath)}
	}
	if _, err := os.Stat(local); err != nil {
		return Check{Level: CheckWarn, Text: fmt.Sprintf("%s doesn't exist on %s; Docker will create it as an empty folder owned by root", hostPath, host)}
	}
	return Check{Level: CheckOK, Text: fmt.Sprintf("%s exists on %s", hostPath, host)}
}

// ---- compose ----

// stacksDir is the stacks folder as Docklet sees it, or an error saying why there's none.
func (a *Agent) stacksDir() (string, error) {
	dir := a.fs.cfg.Stacks
	if dir == "" {
		return "", &run.Error{Msg: "Docklet has no stacks folder. Set DOCKLET_STACKS and mount it."}
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return "", &run.Error{Msg: fmt.Sprintf("The stacks folder %s isn't there. Mount it at the same path on both sides: -v %s:%s", dir, dir, dir)}
	}
	return dir, nil
}

// stackFile is the Compose file of a project in the stacks folder, if it has one.
func stackFile(stacks, project string) (string, bool) {
	for _, name := range run.ComposeFiles {
		p := filepath.Join(stacks, project, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, true
		}
	}
	return "", false
}

// StackFile marks a file the editor can Save & redeploy: a Compose file directly
// in a project's folder of the stacks folder.
type StackFile struct {
	Project string `json:"project"`
	// Uses is the file Compose reads in that folder (compose.yaml before
	// docker-compose.yml). Redeploy deploys that one, whichever file is open.
	Uses string `json:"uses"`
}

// stackOf tells whether p in o is a stack's Compose file, reached through any
// host folder that holds the stacks folder.
func (a *Agent) stackOf(o *opened, p string) *StackFile {
	stacks := a.fs.cfg.Stacks
	if a.run == nil || stacks == "" || o.ref.Kind != "host" || o.display == "" {
		return nil
	}
	file := path.Join(o.display, p)
	dir := path.Dir(file)
	if path.Dir(dir) != path.Clean(stacks) || !slices.Contains(run.ComposeFiles, path.Base(file)) {
		return nil
	}
	project := path.Base(dir)
	if run.ValidProject(project) != nil {
		return nil
	}
	uses, ok := stackFile(stacks, project)
	if !ok {
		return nil
	}
	return &StackFile{Project: project, Uses: filepath.Base(uses)}
}

// stacksLink names a file under the stacks folder for the editor.
func (a *Agent) stacksLink(file string) *FileLink {
	for _, d := range a.hostDirs() {
		if under(file, d.Path) {
			return &FileLink{Location: "host:" + d.Name, Path: "/" + strings.TrimPrefix(strings.TrimPrefix(file, path.Clean(d.Path)), "/")}
		}
	}
	return nil
}

var warnMsg = regexp.MustCompile(`level=warning msg=("(?:[^"\\]|\\.)*")`)

func (a *Agent) previewCompose(ctx context.Context, req PreviewRequest) (*Preview, error) {
	if err := run.ValidProject(req.Project); err != nil {
		return failed(err)
	}
	stacks, err := a.stacksDir()
	if err != nil {
		return failed(err)
	}
	if strings.TrimSpace(req.YAML) == "" {
		return &Preview{Error: "Paste a Compose file."}, nil
	}
	dir := filepath.Join(stacks, req.Project)
	file := filepath.Join(dir, run.ComposeFile)
	p := &Preview{Name: req.Project, File: file, Args: composeUp(req.Project, file, req.Pull)}
	p.Display = "docker " + strings.Join(composeUp(req.Project, file, false), " ")

	if existing, ok := stackFile(stacks, req.Project); ok && !req.Replace {
		p.Checks = append(p.Checks, Check{Level: CheckError, Text: req.Project + " already exists in the stacks folder", Open: a.stacksLink(existing)})
	}
	ctrs, err := a.dc.Containers(ctx, true)
	if err != nil {
		return nil, err
	}
	if len(p.Checks) == 0 && !req.Replace && slices.ContainsFunc(ctrs, func(c docker.ContainerSummary) bool {
		return c.Labels["com.docker.compose.project"] == req.Project
	}) {
		p.Checks = append(p.Checks, Check{Level: CheckError, Text: "A Compose project named " + req.Project + " already has containers on this host. Pick another name."})
	}

	c, warnings, problem, err := a.composeConfig(ctx, req.Project, dir, req.YAML)
	if err != nil {
		return nil, err
	}
	if problem != "" {
		p.Checks = append(p.Checks, Check{Level: CheckError, Text: problem})
		return p, nil
	}
	host := a.hostName(ctx)

	// Rows.
	var images, ports, vols, nets []string
	var allPorts []run.Port
	for _, s := range c.Services {
		switch {
		case s.Image != "":
			images = append(images, s.Image)
		case s.Build:
			images = append(images, s.Name+" (build)")
		}
		for _, pt := range s.Ports {
			allPorts = append(allPorts, pt)
			if pt.Host != "" && !slices.Contains(ports, pt.Host) {
				ports = append(ports, pt.Host)
			}
		}
	}
	for _, v := range c.Volumes {
		line := v.Name
		if have, err := a.exists(ctx, "/volumes/"+url.PathEscape(v.Name)); err != nil {
			return nil, err
		} else if !have && !v.External {
			line += " (new)"
		} else if !have {
			p.Checks = append(p.Checks, Check{Level: CheckError, Text: "Volume " + v.Name + " is marked external, and it doesn't exist"})
		}
		vols = append(vols, line)
	}
	binds := map[string]bool{}
	for _, s := range c.Services {
		for _, m := range s.Mounts {
			if m.Type != run.Bind {
				continue
			}
			line := m.Source + " → " + m.Target
			if m.ReadOnly {
				line += ", read-only"
			}
			if !binds[line] {
				binds[line] = true
				vols = append(vols, line)
			}
		}
	}
	for _, n := range c.Networks {
		line := n.Name
		if have, err := a.exists(ctx, "/networks/"+url.PathEscape(n.Name)); err != nil {
			return nil, err
		} else if !have && !n.External {
			line += " (new)"
		} else if !have {
			p.Checks = append(p.Checks, Check{Level: CheckError, Text: "Network " + n.Name + " is marked external, and it doesn't exist"})
		}
		nets = append(nets, line)
	}
	p.Rows = append(p.Rows, Row{"Project", req.Project + " · " + plural(len(c.Services), "service")})
	if len(images) > 0 {
		p.Rows = append(p.Rows, Row{"Images", strings.Join(images, ", ")})
	}
	if len(ports) > 0 {
		p.Rows = append(p.Rows, Row{"Ports", strings.Join(ports, ", ")})
	}
	if len(vols) > 0 {
		p.Rows = append(p.Rows, Row{"Volumes", strings.Join(vols, "\n")})
	}
	if len(nets) > 0 {
		label := "Network"
		if len(nets) > 1 {
			label = "Networks"
		}
		p.Rows = append(p.Rows, Row{label, strings.Join(nets, ", ")})
	}

	// Checks.
	p.Checks = append(p.Checks, a.portChecks(ctrs, allPorts, "", host)...)
	p.OpenPort = openPort(allPorts)
	p.Checks = append(p.Checks, Check{Level: CheckOK, Text: "compose.yaml is valid"})
	for _, w := range warnings {
		p.Checks = append(p.Checks, Check{Level: CheckWarn, Text: w})
	}
	var noLimit []string
	for _, s := range c.Services {
		if s.Build {
			p.Checks = append(p.Checks, Check{Level: CheckError, Text: s.Name + " has a build: section. Docklet can't build images; build it elsewhere and use image:"})
		}
		if !s.MemLimit {
			noLimit = append(noLimit, s.Name)
		}
	}
	if len(noLimit) > 0 {
		verb := "has"
		if len(noLimit) > 1 {
			verb = "have"
		}
		p.Checks = append(p.Checks, Check{Level: CheckWarn, Text: andList(noLimit) + " " + verb + " no memory limit; consider adding mem_limit"})
	}
	mounts, err := a.selfMounts(ctx)
	if err != nil {
		return nil, err
	}
	samePath := true
	if hp, ok := hostPathOf(mounts, stacks); !ok || path.Clean(hp) != path.Clean(stacks) {
		samePath = false
	}
	checked := map[string]bool{}
	for _, s := range c.Services {
		for _, m := range s.Mounts {
			if m.Type != run.Bind || checked[m.Source] {
				continue
			}
			checked[m.Source] = true
			if under(m.Source, dir) {
				// ./data: Compose made it absolute against the project folder as Docklet sees it.
				if !samePath {
					rel := "./" + strings.TrimPrefix(strings.TrimPrefix(m.Source, dir), "/")
					p.Checks = append(p.Checks, Check{Level: CheckWarn, Text: rel + " won't point to the stacks folder on this host; use a named volume or an absolute path"})
				}
				continue
			}
			p.Checks = append(p.Checks, bindCheck(mounts, m.Source, host))
		}
	}
	for _, s := range c.Services {
		for _, r := range s.Risks {
			p.Checks = append(p.Checks, Check{Level: CheckWarn, Text: r.Why})
		}
	}
	return p, nil
}

// composeUp is what deploys a project: the words after "docker".
func composeUp(project, file string, pull bool) []string {
	args := []string{"compose", "-p", project, "-f", file, "up", "-d", "--remove-orphans"}
	if pull {
		args = append(args, "--pull", "always")
	}
	return args
}

// composeConfig has Compose resolve the file as it will live in dir. problem is set,
// and c nil, when Compose refuses it.
func (a *Agent) composeConfig(ctx context.Context, project, dir, yaml string) (c *run.Compose, warnings []string, problem string, err error) {
	tmp, err := os.MkdirTemp(a.run.TempDir, "docklet-compose-")
	if err != nil {
		return nil, nil, "", err
	}
	defer os.RemoveAll(tmp)
	file := filepath.Join(tmp, run.ComposeFile)
	if err := os.WriteFile(file, []byte(yaml), 0o600); err != nil {
		return nil, nil, "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var out strings.Builder
	var errs []string
	tidy := func(s string) string { return strings.ReplaceAll(s, file, run.ComposeFile) }
	code, err := a.run.CLI.Run(ctx, tmp, []string{"compose", "-p", project, "--project-directory", dir, "-f", file, "config", "--format", "json"}, func(l cli.Line) {
		if l.Stream == cli.Stdout {
			out.WriteString(l.Text)
			out.WriteByte('\n')
			return
		}
		if m := warnMsg.FindStringSubmatch(l.Text); m != nil {
			if msg, err := strconv.Unquote(m[1]); err == nil {
				warnings = append(warnings, tidy(msg))
			}
			return
		}
		if t := strings.TrimSpace(l.Text); t != "" {
			errs = append(errs, tidy(t))
		}
	})
	switch {
	case errors.Is(err, cli.ErrNoCLI):
		return nil, nil, "", httpx.Errorf(http.StatusServiceUnavailable, "no_cli", "The docker command-line tool isn't installed where Docklet runs.")
	case err != nil:
		return nil, nil, "", err
	case code != 0:
		msg := strings.Join(errs, " ")
		if msg == "" {
			msg = fmt.Sprintf("docker compose config exited with %d", code)
		}
		return nil, warnings, "compose.yaml isn't valid: " + msg, nil
	}
	c, err = run.ParseComposeConfig([]byte(out.String()))
	if err != nil {
		return nil, nil, "", err
	}
	return c, warnings, "", nil
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

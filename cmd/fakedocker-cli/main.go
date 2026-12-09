// Command fakedocker-cli is a stand-in `docker` for `make dev-fake`: it does what
// the Run dialog and redeploys ask of the real CLI against the fake engine at
// DOCKER_HOST, and prints output shaped like Docker's own.
//
//	docker run …                          parsed like Docklet does; pulls, creates and starts
//	docker compose … config …             handed to the real docker on PATH (it reads files only)
//	docker compose -p P -f F up -d …      networks, volumes and containers from that config
//
// Anything else fails with a message saying it isn't faked.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"docklet/internal/docker"
	"docklet/internal/run"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fail(1, "usage: docker run … | docker compose …")
	}
	switch args[0] {
	case "version", "--version":
		fmt.Println("Docker version 29.4.0-fake, build fakedocker-cli")
	case "run", "container":
		os.Exit(dockerRun(args))
	case "compose":
		os.Exit(compose(args[1:]))
	default:
		fail(1, "fakedocker-cli: docker %s isn't faked", args[0])
	}
}

func fail(code int, format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	os.Exit(code)
}

func client() *docker.Client {
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		fail(1, "fakedocker-cli: DOCKER_HOST isn't set")
	}
	dc, err := docker.New(host)
	if err != nil {
		fail(1, "fakedocker-cli: %v", err)
	}
	return dc
}

// daemonError prints an engine error the way the CLI does and returns the exit code.
func daemonError(err error) int {
	fmt.Fprintf(os.Stderr, "docker: Error response from daemon: %v\n", err)
	return 125
}

// ---- docker run ----

func dockerRun(args []string) int {
	dr, err := run.ParseDockerRun(append([]string{"docker"}, args...))
	if err != nil {
		fmt.Fprintln(os.Stderr, "docker:", err)
		return 125
	}
	dc := client()
	dr.Image = withTag(dr.Image)
	if err := pullIfMissing(dc, dr.Image, true); err != nil {
		return daemonError(err)
	}
	hc := hostConfig{RestartPolicy: map[string]string{"Name": dr.Restart}, NetworkMode: dr.Network, PortBindings: map[string][]map[string]string{}}
	for _, p := range dr.Ports {
		if p.Proto == "tcp" && !strings.Contains(p.Container, "-") {
			hc.PortBindings[p.Container+"/tcp"] = append(hc.PortBindings[p.Container+"/tcp"], map[string]string{"HostIp": p.HostIP, "HostPort": p.Host})
		}
	}
	for _, m := range dr.Mounts {
		if m.Source != "" {
			hc.Binds = append(hc.Binds, m.Source+":"+m.Target)
		}
	}
	id, err := create(dc, dr.Name, dr.Image, dr.Command, nil, hc)
	if err != nil {
		return daemonError(err)
	}
	if err := start(dc, id); err != nil {
		return daemonError(err)
	}
	fmt.Println(id)
	return 0
}

type hostConfig struct {
	Binds         []string                       `json:",omitempty"`
	PortBindings  map[string][]map[string]string `json:",omitempty"`
	RestartPolicy map[string]string              `json:",omitempty"`
	NetworkMode   string                         `json:",omitempty"`
	Memory        int64                          `json:",omitempty"`
}

func create(dc *docker.Client, name, image string, cmd []string, labels map[string]string, hc hostConfig) (string, error) {
	body := map[string]any{"Image": image, "Labels": labels, "HostConfig": hc}
	if len(cmd) > 0 {
		body["Cmd"] = cmd
	}
	q := url.Values{}
	if name != "" {
		q.Set("name", name)
	}
	var out struct{ Id string }
	err := dc.JSON(bg(), http.MethodPost, "/containers/create", q, body, &out)
	return out.Id, err
}

func start(dc *docker.Client, id string) error {
	res, err := dc.Do(bg(), http.MethodPost, "/containers/"+id+"/start", nil, nil, "")
	if err == nil {
		res.Body.Close()
	}
	return err
}

func exists(dc *docker.Client, p string) bool {
	res, err := dc.Do(bg(), http.MethodGet, p, nil, nil, "")
	if err != nil {
		return false
	}
	res.Body.Close()
	return true
}

// pullIfMissing pulls an image the engine doesn't have, printing what docker run
// prints (verbose) or Compose's one line per image.
func pullIfMissing(dc *docker.Client, image string, verbose bool) error {
	if exists(dc, "/images/"+url.PathEscape(image)+"/json") {
		return nil
	}
	if verbose {
		fmt.Fprintf(os.Stderr, "Unable to find image '%s' locally\n", image)
	} else {
		fmt.Printf(" Image %s Pulling\n", image)
	}
	res, err := dc.Do(bg(), http.MethodPost, "/images/create", url.Values{"fromImage": {image}}, nil, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		var m struct{ Status, ID, Error string }
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.Error != "" {
			return errors.New(m.Error)
		}
		if !verbose || m.Status == "Downloading" || m.Status == "Pulling fs layer" {
			continue
		}
		if m.ID != "" {
			fmt.Printf("%s: %s\n", m.ID, m.Status)
		} else {
			fmt.Println(m.Status)
		}
	}
	if !verbose {
		fmt.Printf(" Image %s Pulled\n", image)
	}
	return sc.Err()
}

// ---- compose ----

func compose(args []string) int {
	var project, file string
	var rest []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case (a == "-p" || a == "--project-name") && i+1 < len(args):
			project, i = args[i+1], i+1
		case (a == "-f" || a == "--file") && i+1 < len(args):
			file, i = args[i+1], i+1
		case a == "--project-directory" && i+1 < len(args):
			i++
		case a == "--progress" && i+1 < len(args):
			i++
		default:
			rest = append(rest, a)
		}
	}
	switch {
	case len(rest) > 0 && (rest[0] == "config" || rest[0] == "version"):
		realDocker(append([]string{"compose"}, args...)) // doesn't return
	case len(rest) > 0 && rest[0] == "up":
		return composeUp(project, file, rest[1:])
	}
	fmt.Fprintf(os.Stderr, "fakedocker-cli: docker compose %s isn't faked\n", strings.Join(rest, " "))
	return 1
}

// realDocker runs the real docker on PATH in this process's place.
func realDocker(args []string) {
	self, _ := os.Executable()
	self, _ = filepath.EvalSymlinks(self)
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		p := filepath.Join(dir, "docker")
		real, err := filepath.EvalSymlinks(p)
		if err != nil || real == self {
			continue
		}
		if fi, err := os.Stat(real); err == nil && fi.Mode()&0o111 != 0 {
			err := syscall.Exec(p, append([]string{"docker"}, args...), os.Environ())
			fail(1, "fakedocker-cli: %v", err)
		}
	}
	fail(1, "fakedocker-cli: docker compose %s needs the real docker CLI on PATH; the fake only runs what it reads", args[1])
}

func composeUp(project, file string, flags []string) int {
	if project == "" || file == "" {
		fmt.Fprintln(os.Stderr, "fakedocker-cli: compose up needs -p and -f")
		return 1
	}
	out, err := exec.Command(os.Args[0], "compose", "-p", project, "-f", file, "config", "--format", "json").Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			os.Stderr.Write(ee.Stderr)
		}
		return 1
	}
	c, err := run.ParseComposeConfig(out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	dc := client()
	for _, s := range c.Services {
		if s.Build {
			fmt.Fprintf(os.Stderr, "service %q has a build section, and the fake can't build\n", s.Name)
			return 1
		}
	}
	step := func(kind, name, doing, done string, fn func() error) error {
		fmt.Printf(" %s %s %s\n", kind, name, doing)
		time.Sleep(150 * time.Millisecond) // long enough to watch it stream
		if err := fn(); err != nil {
			fmt.Fprintf(os.Stderr, " %s %s Error %v\n", kind, name, err)
			return err
		}
		fmt.Printf(" %s %s %s\n", kind, name, done)
		return nil
	}
	for _, n := range c.Networks {
		if n.External || exists(dc, "/networks/"+url.PathEscape(n.Name)) {
			continue
		}
		if step("Network", n.Name, "Creating", "Created", func() error {
			return dc.JSON(bg(), http.MethodPost, "/networks/create", nil, map[string]any{"Name": n.Name,
				"Labels": map[string]string{"com.docker.compose.project": project, "com.docker.compose.network": n.Name}}, nil)
		}) != nil {
			return 1
		}
	}
	for _, v := range c.Volumes {
		if v.External || exists(dc, "/volumes/"+url.PathEscape(v.Name)) {
			continue
		}
		if step("Volume", `"`+v.Name+`"`, "Creating", "Created", func() error {
			return dc.JSON(bg(), http.MethodPost, "/volumes/create", nil, map[string]any{"Name": v.Name,
				"Labels": map[string]string{"com.docker.compose.project": project, "com.docker.compose.volume": v.Name}}, nil)
		}) != nil {
			return 1
		}
	}
	pull := slices.Contains(flags, "always")
	// Services named after the flags limit what's brought up: up -d --no-deps grafana.
	var only []string
	for i := 0; i < len(flags); i++ {
		switch f := flags[i]; {
		case f == "--pull" || f == "--timeout" || f == "-t":
			i++
		case !strings.HasPrefix(f, "-"):
			only = append(only, f)
		}
	}
	if len(only) > 0 {
		c.Services = slices.DeleteFunc(c.Services, func(s run.Service) bool { return !slices.Contains(only, s.Name) })
	}
	for i := range c.Services {
		c.Services[i].Image = withTag(c.Services[i].Image)
	}
	for _, s := range c.Services {
		if pull || !exists(dc, "/images/"+url.PathEscape(s.Image)+"/json") {
			if err := pullIfMissing(dc, s.Image, false); err != nil {
				fmt.Fprintf(os.Stderr, " Image %s Error %v\n", s.Image, err)
				return 1
			}
		}
	}
	for _, s := range c.Services {
		name := project + "-" + s.Name + "-1"
		if s.ContainerName != "" {
			name = s.ContainerName
		}
		labels := map[string]string{
			"com.docker.compose.project": project, "com.docker.compose.service": s.Name,
			"com.docker.compose.project.config_files": file, "com.docker.compose.project.working_dir": filepath.Dir(file),
		}
		hc := hostConfig{RestartPolicy: map[string]string{"Name": s.Restart}, PortBindings: map[string][]map[string]string{}}
		for _, p := range s.Ports {
			if p.Proto == "tcp" && p.Host != "" {
				hc.PortBindings[p.Container+"/tcp"] = append(hc.PortBindings[p.Container+"/tcp"], map[string]string{"HostIp": p.HostIP, "HostPort": p.Host})
			}
		}
		for _, m := range s.Mounts {
			if m.Source != "" {
				hc.Binds = append(hc.Binds, m.Source+":"+m.Target)
			}
		}
		if len(c.Networks) > 0 {
			hc.NetworkMode = c.Networks[0].Name
		}
		doing, done := "Creating", "Created"
		if exists(dc, "/containers/"+name+"/json") {
			doing, done = "Recreate", "Recreated"
		}
		var id string
		if step("Container", name, doing, done, func() error {
			if doing == "Recreate" {
				if res, err := dc.Do(bg(), http.MethodDelete, "/containers/"+name, url.Values{"force": {"1"}}, nil, ""); err == nil {
					res.Body.Close()
				}
			}
			var err error
			id, err = create(dc, name, s.Image, nil, labels, hc)
			return err
		}) != nil {
			return 1
		}
		if step("Container", name, "Starting", "Started", func() error { return start(dc, id) }) != nil {
			return 1
		}
	}
	return 0
}

func bg() context.Context { return context.Background() }

// withTag adds :latest to an image without a tag or digest, as Docker does.
func withTag(ref string) string {
	last := ref[strings.LastIndexByte(ref, '/')+1:]
	if strings.ContainsAny(last, ":@") {
		return ref
	}
	return ref + ":latest"
}

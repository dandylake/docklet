// Package fakedocker is a fake Docker Engine API seeded with the design boards' sample
// data. Tests use it, and `make dev-fake` serves it on a Unix socket so the UI can be
// built and compared with the boards without touching a real engine.
package fakedocker

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/rand"
	"net"
	"net/http"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"docklet/internal/registry/fakeregistry"
)

// Engine is the fake engine's state.
type Engine struct {
	mu         sync.Mutex
	now        func() time.Time
	start      time.Time
	containers []*ctr
	images     []*img
	volumes    []*vol
	networks   []*netw
	execs      map[string]*execRun
	events     []chan map[string]any
	history    []map[string]any       // recent events, replayed for ?since=
	cache      []cacheRec             // build cache
	volFS      map[string]*node       // volume contents, shared by the containers mounting them
	reg        *fakeregistry.Registry // see UseRegistry
	// Unreachable makes every request fail, to show the "Docker unreachable" state.
	Unreachable bool
	// Name and ID are the engine's host name and ID in /info; empty means the
	// sample's homelab-01. A second engine needs its own, as a second machine would.
	Name, ID string
}

func (e *Engine) hostName() string {
	if e.Name != "" {
		return e.Name
	}
	return "homelab-01"
}

func (e *Engine) engineID() string {
	if e.ID != "" {
		return e.ID
	}
	return "FAKE:" + e.hostName()
}

type execRun struct {
	ctr      *ctr
	cmd      []string
	exitCode int
	running  bool
	dir      string
	user     string
}

// New returns an engine with the sample data.
func New() *Engine {
	e := &Engine{now: time.Now, start: time.Now(), execs: map[string]*execRun{}, cache: seedCache()}
	e.containers, e.images, e.volumes, e.networks = seed(e.now())
	for _, c := range e.containers {
		if im := e.imageFor(c); im != nil {
			c.ImageID = im.ID // a container keeps the image it was made from, whatever its tag says later
		}
	}
	e.seedHistory()
	return e
}

// Serve listens on a Unix socket until the listener fails.
func (e *Engine) Serve(socket string) error {
	_ = os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	return http.Serve(l, e)
}

var versionPrefix = regexp.MustCompile(`^/v1\.\d+`)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"message": msg})
}

// ServeHTTP routes Engine API requests.
func (e *Engine) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if e.Unreachable {
		hj, ok := w.(http.Hijacker)
		if ok {
			c, _, _ := hj.Hijack()
			c.Close()
			return
		}
	}
	p := versionPrefix.ReplaceAllString(r.URL.Path, "")
	seg := strings.Split(strings.Trim(p, "/"), "/")
	m := r.Method
	switch {
	case p == "/_ping":
		w.Write([]byte("OK"))
	case p == "/version":
		writeJSON(w, 200, map[string]any{"Version": "27.3.1", "ApiVersion": "1.47", "MinAPIVersion": "1.24", "Os": "linux", "Arch": "amd64", "GoVersion": "go1.22.7"})
	case p == "/info":
		writeJSON(w, 200, map[string]any{"ID": e.engineID(), "Name": e.hostName(), "NCPU": 8, "MemTotal": 16 << 30, "DockerRootDir": "/var/lib/docker",
			"ServerVersion": "27.3.1", "Containers": e.count(), "ContainersRunning": e.running(), "Images": len(e.images)})
	case p == "/events":
		e.serveEvents(w, r)
	case p == "/system/df":
		e.systemDF(w)
	case p == "/images/prune" && m == "POST":
		e.pruneImages(w, r)
	case p == "/build/prune" && m == "POST":
		e.pruneBuildCache(w, r)
	case p == "/containers/json":
		e.listContainers(w, r)
	case p == "/containers/create" && m == "POST":
		e.createContainer(w, r)
	case len(seg) >= 2 && seg[0] == "containers":
		e.container(w, r, seg[1], strings.Join(seg[2:], "/"))
	case len(seg) == 3 && seg[0] == "exec" && seg[2] == "start" && m == "POST":
		e.execStart(w, r, seg[1])
	case len(seg) == 3 && seg[0] == "exec" && seg[2] == "json":
		e.execInspect(w, seg[1])
	case p == "/images/json":
		e.listImages(w)
	case p == "/images/create" && m == "POST":
		e.pull(w, r)
	case len(seg) >= 2 && seg[0] == "images":
		e.image(w, r, strings.Join(seg[1:], "/"))
	case p == "/volumes" && m == "GET":
		e.listVolumes(w)
	case p == "/volumes/create" && m == "POST":
		e.createVolume(w, r)
	case len(seg) == 2 && seg[0] == "volumes":
		e.volume(w, r, seg[1])
	case p == "/networks" && m == "GET":
		e.listNetworks(w)
	case p == "/networks/create" && m == "POST":
		e.createNetwork(w, r)
	case len(seg) >= 2 && seg[0] == "networks":
		e.network(w, r, seg[1], strings.Join(seg[2:], "/"))
	default:
		fail(w, 404, "page not found")
	}
}

// ---- containers ----

func (e *Engine) find(ref string) *ctr {
	for _, c := range e.containers {
		if c.ID == ref || c.Name == ref || (len(ref) >= 6 && strings.HasPrefix(c.ID, ref)) {
			return c
		}
	}
	return nil
}

func (c *ctr) running() bool { return c.Kind == "running" || c.Kind == "unhealthy" }

func (c *ctr) state() string {
	switch c.Kind {
	case "running", "unhealthy":
		return "running"
	case "restarting":
		return "restarting"
	case "paused":
		return "paused"
	case "created":
		return "created"
	}
	return "exited"
}

func human(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "Less than a second"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

func (e *Engine) status(c *ctr) string {
	switch c.Kind {
	case "running":
		return "Up " + human(c.Up)
	case "unhealthy":
		return "Up " + human(c.Up) + " (unhealthy)"
	case "restarting":
		return fmt.Sprintf("Restarting (%d) 4 seconds ago", c.ExitCode)
	case "paused":
		return "Up " + human(c.Up) + " (Paused)"
	case "created":
		return "Created"
	}
	return fmt.Sprintf("Exited (%d) 2 hours ago", c.ExitCode)
}

func (e *Engine) imageFor(c *ctr) *img {
	if c.ImageID != "" {
		for _, im := range e.images {
			if im.ID == c.ImageID {
				return im
			}
		}
	}
	return e.findImage(c.Image)
}

func (c *ctr) labels() map[string]string {
	l := map[string]string{}
	if c.Project != "" {
		l["com.docker.compose.project"] = c.Project
		l["com.docker.compose.service"] = c.Service
		l["com.docker.compose.project.config_files"] = "/srv/stacks/" + c.Project + "/compose.yaml"
		l["com.docker.compose.project.working_dir"] = "/srv/stacks/" + c.Project
	}
	maps.Copy(l, c.Labels)
	return l
}

func (e *Engine) mounts(c *ctr) []map[string]any {
	out := []map[string]any{}
	for _, m := range c.Mounts {
		src := m.Source
		if m.Type == "volume" {
			src = "/var/lib/docker/volumes/" + m.Name + "/_data"
		}
		out = append(out, map[string]any{"Type": m.Type, "Name": m.Name, "Source": src, "Destination": m.Dest,
			"Driver": map[bool]string{true: "local"}[m.Type == "volume"], "Mode": "", "RW": true, "Propagation": map[bool]string{true: "rprivate"}[m.Type == "bind"]})
	}
	return out
}

func (e *Engine) ports(c *ctr) []map[string]any {
	out := []map[string]any{}
	for _, p := range c.Ports {
		if c.running() {
			out = append(out, map[string]any{"IP": "0.0.0.0", "PrivatePort": p[1], "PublicPort": p[0], "Type": "tcp"})
		} else {
			out = append(out, map[string]any{"PrivatePort": p[1], "Type": "tcp"})
		}
	}
	return out
}

func (e *Engine) listContainers(w http.ResponseWriter, r *http.Request) {
	e.mu.Lock()
	defer e.mu.Unlock()
	all := r.URL.Query().Get("all") == "1" || r.URL.Query().Get("all") == "true"
	out := []map[string]any{}
	for _, c := range e.containers {
		if !all && !c.running() {
			continue
		}
		imgID := ""
		if im := e.imageFor(c); im != nil {
			imgID = "sha256:" + im.ID
		}
		nets := map[string]any{}
		for n, ip := range c.Nets {
			nets[n] = map[string]any{"IPAddress": ip, "NetworkID": fakeID("net:" + n)}
		}
		out = append(out, map[string]any{
			"Id": c.ID, "Names": []string{"/" + c.Name}, "Image": c.Image, "ImageID": imgID,
			"Command": strings.Join(append(append([]string{}, c.Entrypoint...), c.Cmd...), " "),
			"Created": e.start.Add(-c.Up - day).Unix(), "State": c.state(), "Status": e.status(c),
			"Ports": e.ports(c), "Labels": c.labels(), "Mounts": e.mounts(c),
			"NetworkSettings": map[string]any{"Networks": nets}, "HostConfig": map[string]any{"NetworkMode": "default"},
		})
	}
	writeJSON(w, 200, out)
}

func rfc(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func (e *Engine) inspect(c *ctr) map[string]any {
	now := e.now()
	started := e.start.Add(-c.Up)
	state := map[string]any{"Status": c.state(), "Running": c.running() || c.Kind == "paused", "Paused": c.Kind == "paused",
		"Restarting": c.Kind == "restarting", "OOMKilled": c.Kind == "oom", "Dead": false, "Pid": 0,
		"ExitCode": 0, "Error": "", "StartedAt": rfc(started), "FinishedAt": "0001-01-01T00:00:00Z"}
	if !c.running() {
		// The same story the seeded event history tells.
		fin := now.Add(-2 * time.Hour)
		switch {
		case c.Kind == "restarting":
			fin = now.Add(-4 * time.Second)
		case c.Kind == "oom":
			fin = e.start.Add(-27 * time.Minute)
		case c.Name == "backup-job" && c.Kind == "exited":
			fin = e.start.Add(-4*time.Hour + 5*time.Minute)
		}
		run := time.Hour
		if c.Kind == "restarting" {
			run = 3 * time.Second
		}
		state["ExitCode"] = c.ExitCode
		state["StartedAt"] = rfc(fin.Add(-run))
		state["FinishedAt"] = rfc(fin)
	}
	if c.Health != nil {
		logs := []map[string]any{}
		streak := 0
		for _, l := range c.Health.Log {
			ago, _ := time.ParseDuration(l[1])
			code := 0
			if l[0] == "fail" {
				code = 1
				streak++
			} else {
				streak = 0
			}
			logs = append(logs, map[string]any{"Start": rfc(now.Add(-ago)), "End": rfc(now.Add(-ago + 80*time.Millisecond)), "ExitCode": code, "Output": l[2]})
		}
		status := "healthy"
		if c.Kind == "unhealthy" {
			status = "unhealthy"
		}
		state["Health"] = map[string]any{"Status": status, "FailingStreak": streak, "Log": logs}
	}
	exposed := map[string]any{}
	bindings := map[string]any{}
	netPorts := map[string]any{}
	for _, p := range c.Ports {
		k := strconv.Itoa(p[1]) + "/tcp"
		exposed[k] = map[string]any{}
		b := []map[string]string{{"HostIp": "", "HostPort": strconv.Itoa(p[0])}}
		bindings[k] = b
		if c.running() {
			netPorts[k] = []map[string]string{{"HostIp": "0.0.0.0", "HostPort": strconv.Itoa(p[0])}}
		} else {
			netPorts[k] = nil
		}
	}
	nets := map[string]any{}
	for n, ip := range c.Nets {
		gw := ""
		if ip != "" {
			gw = ip[:strings.LastIndexByte(ip, '.')] + ".1"
		}
		nets[n] = map[string]any{"IPAddress": ip, "Gateway": gw, "NetworkID": fakeID("net:" + n), "Aliases": []string{c.Service}}
	}
	var hc any
	if c.Health != nil {
		hc = map[string]any{"Test": c.Health.Test, "Interval": int64(c.Health.Interval)}
	}
	imgID := ""
	if im := e.imageFor(c); im != nil {
		imgID = "sha256:" + im.ID
	}
	netMode := "bridge"
	if _, ok := c.Nets["host"]; ok {
		netMode = "host"
	} else if c.Project != "" {
		netMode = c.Project + "_default"
	}
	return map[string]any{
		"Id": c.ID, "Name": "/" + c.Name, "Created": rfc(e.start.Add(-c.Up - 12*day)), "Path": first(c.Entrypoint, c.Cmd), "Args": c.Cmd,
		"Image": imgID, "State": state, "RestartCount": c.Restarts, "Driver": "overlay2", "Platform": "linux",
		"HostConfig": map[string]any{"Binds": binds(c), "RestartPolicy": map[string]any{"Name": c.Policy, "MaximumRetryCount": 0}, "Memory": c.LimitMB * mb,
			"NanoCpus": 0, "PortBindings": bindings, "NetworkMode": netMode, "Privileged": false},
		"Config": map[string]any{"Hostname": c.ID[:12], "User": c.User, "WorkingDir": c.WorkDir, "Image": c.Image, "Tty": false,
			"Env": append([]string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}, c.Env...), "Cmd": c.Cmd, "Entrypoint": c.Entrypoint,
			"Labels": c.labels(), "ExposedPorts": exposed, "Healthcheck": hc},
		"Mounts":          e.mounts(c),
		"NetworkSettings": map[string]any{"Ports": netPorts, "Networks": nets},
	}
}

// binds are a container's mounts as HostConfig.Binds: source:target.
func binds(c *ctr) []string {
	out := []string{}
	for _, m := range c.Mounts {
		src := m.Source
		if m.Type == "volume" {
			src = m.Name
		}
		out = append(out, src+":"+m.Dest)
	}
	return out
}

func first(a, b []string) string {
	if len(a) > 0 {
		return a[0]
	}
	if len(b) > 0 {
		return b[0]
	}
	return ""
}

func (e *Engine) container(w http.ResponseWriter, r *http.Request, ref, action string) {
	e.mu.Lock()
	c := e.find(ref)
	e.mu.Unlock()
	if c == nil {
		fail(w, 404, "No such container: "+ref)
		return
	}
	switch {
	case action == "json":
		e.mu.Lock()
		v := e.inspect(c)
		e.mu.Unlock()
		writeJSON(w, 200, v)
	case action == "logs":
		e.logs(w, r, c)
	case action == "stats":
		e.stats(w, r, c)
	case action == "exec" && r.Method == "POST":
		e.execCreate(w, r, c)
	case action == "archive":
		e.fs(c).archive(w, r, c.Name, e.now())
	case r.Method == "DELETE" && action == "":
		e.mu.Lock()
		if c.running() && r.URL.Query().Get("force") != "1" && r.URL.Query().Get("force") != "true" {
			e.mu.Unlock()
			fail(w, 409, "cannot remove container \"/"+c.Name+"\": container is running: stop the container before removing or force remove")
			return
		}
		e.containers = slices.DeleteFunc(e.containers, func(x *ctr) bool { return x == c })
		e.mu.Unlock()
		e.emit("container", "destroy", c.ID, map[string]string{"name": c.Name, "image": c.Image})
		w.WriteHeader(204)
	case r.Method == "POST" && action == "rename":
		name := r.URL.Query().Get("name")
		e.mu.Lock()
		if other := e.find(name); other != nil && other != c {
			e.mu.Unlock()
			fail(w, 409, fmt.Sprintf("Conflict. The container name \"/%s\" is already in use by container %q.", name, other.ID))
			return
		}
		old := c.Name
		c.Name = name
		e.mu.Unlock()
		e.emit("container", "rename", c.ID, map[string]string{"name": name, "oldName": "/" + old, "image": c.Image})
		w.WriteHeader(204)
	case r.Method == "POST" && (action == "start" || action == "stop" || action == "restart" || action == "kill" || action == "pause" || action == "unpause"):
		e.transition(w, c, action)
	default:
		fail(w, 404, "page not found")
	}
}

func (e *Engine) transition(w http.ResponseWriter, c *ctr, action string) {
	e.mu.Lock()
	var events []string
	switch action {
	case "start":
		if c.running() {
			e.mu.Unlock()
			w.WriteHeader(304)
			return
		}
		c.Kind, c.Up = "running", 0
		if c.Name == "nextcloud" {
			c.Kind = "unhealthy"
		}
		events = []string{"start"}
	case "stop", "kill":
		if !c.running() && c.Kind != "restarting" && c.Kind != "paused" {
			e.mu.Unlock()
			w.WriteHeader(304)
			return
		}
		c.Kind, c.ExitCode = "exited", 0
		events = []string{"kill", "stop", "die"} // Docker 29's order; older engines send die before stop
		if action == "kill" {                    // docker kill: no stop event, as with the real engine
			c.ExitCode = 137
			events = []string{"kill", "die"}
		}
	case "restart":
		c.Kind, c.Up = "running", 0
		events = []string{"kill", "stop", "die", "start", "restart"}
	case "pause":
		c.Kind = "paused"
		events = []string{"pause"}
	case "unpause":
		c.Kind = "running"
		events = []string{"unpause"}
	}
	e.mu.Unlock()
	for _, ev := range events {
		attrs := map[string]string{"name": c.Name, "image": c.Image}
		if ev == "die" {
			attrs["exitCode"] = strconv.Itoa(c.ExitCode)
		}
		e.emit("container", ev, c.ID, attrs)
	}
	w.WriteHeader(204)
}

// mux writes one frame of Docker's multiplexed stream.
func mux(w http.ResponseWriter, stream byte, s string) {
	var hdr [8]byte
	hdr[0] = stream
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(s)))
	w.Write(hdr[:])
	w.Write([]byte(s))
}

func (e *Engine) logLines(c *ctr) [][2]string {
	if c.Name == "nextcloud" {
		return nextcloudLogs
	}
	out := [][2]string{}
	for i := 0; i < 40; i++ {
		out = append(out, [2]string{"out", fmt.Sprintf("%s: handled request %d in %dms", c.Name, 1000+i, 3+i%17)})
	}
	if c.Kind == "restarting" {
		out = append(out, [2]string{"err", "Error: connect ECONNREFUSED 172.21.0.9:5672"}, [2]string{"err", "    at TCPConnectWrap.afterConnect [as oncomplete] (node:net:1607:16)"})
	}
	if c.Kind == "oom" {
		out = append(out, [2]string{"err", "fatal error: runtime: out of memory"})
	}
	return out
}

// As in the real image, Apache's own messages (notices too) go to stderr and the
// access log to stdout.
var nextcloudLogs = [][2]string{
	{"err", "[Thu Dec 03 10:01:12 2026] [mpm_prefork:notice] AH00163: Apache/2.4.62 configured -- resuming normal operations"},
	{"err", "[core:notice] AH00094: Command line: 'apache2 -D FOREGROUND'"},
	{"out", `172.18.0.4 - - "GET /index.php/apps/files/ HTTP/1.1" 200 6114`},
	{"out", `172.18.0.4 - - "PROPFIND /remote.php/dav/files/admin/ HTTP/1.1" 207 1840`},
	{"err", "[php:error] PHP Fatal error: Allowed memory size of 536870912 bytes exhausted (tried to allocate 20480 bytes) in /var/www/html/lib/private/Files/View.php on line 1347"},
	{"out", `172.18.0.4 - - "GET /status.php HTTP/1.1" 500 0`},
	{"err", "[php:error] PHP Fatal error: Allowed memory size of 536870912 bytes exhausted in /var/www/html/lib/private/Preview/Generator.php on line 212"},
	{"out", `127.0.0.1 - - "GET /status.php HTTP/1.1" 500 0`},
	{"out", `127.0.0.1 - - "GET /status.php HTTP/1.1" 500 0`},
	{"out", `172.18.0.4 - - "GET /index.php/core/preview?fileId=48213&x=250&y=250 HTTP/1.1" 500 0`},
	{"err", "[php:warn] PHP Warning: Redis::connect(): connect() timeout in /var/www/html/lib/private/RedisFactory.php on line 137"},
	{"out", `127.0.0.1 - - "GET /status.php HTTP/1.1" 500 0`},
	{"out", `127.0.0.1 - - "GET /status.php HTTP/1.1" 500 0`},
	{"out", `172.18.0.4 - - "GET /ocs/v2.php/apps/notifications/api/v2/notifications HTTP/1.1" 200 74`},
}

func (e *Engine) logs(w http.ResponseWriter, r *http.Request, c *ctr) {
	q := r.URL.Query()
	ts := q.Get("timestamps") == "true" || q.Get("timestamps") == "1"
	wantOut := q.Get("stdout") != "false" && q.Get("stdout") != "0"
	wantErr := q.Get("stderr") != "false" && q.Get("stderr") != "0"
	follow := q.Get("follow") == "true" || q.Get("follow") == "1"
	// Like Docker, since is a Unix time ("1764941875.123456789"), not RFC 3339.
	var since time.Time
	if v := q.Get("since"); v != "" {
		sec, frac, _ := strings.Cut(v, ".")
		s, err := strconv.ParseInt(sec, 10, 64)
		ns, nerr := int64(0), error(nil)
		if frac != "" {
			ns, nerr = strconv.ParseInt((frac + "000000000")[:9], 10, 64)
		}
		if err != nil || nerr != nil {
			fail(w, 400, fmt.Sprintf("invalid value for \"since\": invalid timestamp %q", v))
			return
		}
		since = time.Unix(s, ns)
	}
	w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
	w.WriteHeader(200)
	lines := e.logLines(c)
	if t, err := strconv.Atoi(q.Get("tail")); err == nil && t < len(lines) {
		lines = lines[len(lines)-t:]
	}
	base := e.now().Add(-time.Duration(len(lines)) * 7 * time.Second)
	write := func(i int, l [2]string, at time.Time) {
		if (l[0] == "out" && !wantOut) || (l[0] == "err" && !wantErr) || at.Before(since) {
			return
		}
		text := l[1] + "\n"
		if ts {
			text = at.UTC().Format("2006-01-02T15:04:05.000000000Z") + " " + text
		}
		stream := byte(1)
		if l[0] == "err" {
			stream = 2
		}
		mux(w, stream, text)
	}
	for i, l := range lines {
		write(i, l, base.Add(time.Duration(i)*7*time.Second))
	}
	http.NewResponseController(w).Flush()
	e.mu.Lock()
	up := c.running()
	e.mu.Unlock()
	if !follow || !up {
		return
	}
	tick := time.NewTicker(1500 * time.Millisecond)
	defer tick.Stop()
	n := 0
	for {
		select {
		case <-r.Context().Done():
			return
		case t := <-tick.C:
			e.mu.Lock()
			up := c.running()
			e.mu.Unlock()
			if !up {
				return // like Docker, a followed log ends when the container stops
			}
			n++
			l := [2]string{"out", fmt.Sprintf(`172.18.0.4 - - "GET /index.php/apps/dashboard/ HTTP/1.1" 200 %d`, 4000+n)}
			if c.Name == "nextcloud" && n%5 == 0 {
				l = [2]string{"out", `127.0.0.1 - - "GET /status.php HTTP/1.1" 500 0`}
			}
			if c.Name != "nextcloud" {
				l[1] = fmt.Sprintf("%s: handled request %d in %dms", c.Name, 2000+n, 2+n%13)
			}
			write(0, l, t)
			http.NewResponseController(w).Flush()
		}
	}
}

func (e *Engine) stats(w http.ResponseWriter, r *http.Request, c *ctr) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	stream := r.URL.Query().Get("stream") != "0" && r.URL.Query().Get("stream") != "false"
	enc := json.NewEncoder(w)
	const ncpu = 8
	var cpuTotal, sysTotal uint64 = 1e12, 1e15
	var rx, tx uint64 = 4100 * mb, 890 * mb
	i := 0
	for {
		e.mu.Lock()
		running := c.running()
		target, memMB, limitMB := c.CPU, c.MemMB, c.LimitMB
		e.mu.Unlock()
		prevCPU, prevSys := cpuTotal, sysTotal
		sysDelta := uint64(1e9 * ncpu)
		jitter := 1 + 0.25*math.Sin(float64(i)/2.7) + 0.1*(rand.Float64()-0.5)
		sysTotal += sysDelta
		if running {
			cpuTotal += uint64(float64(sysDelta) * target / 100 * jitter)
			rx += uint64(1.8 * mb * jitter)
			tx += uint64(0.4 * mb * jitter)
		}
		mem := uint64(0)
		if running {
			mem = uint64(float64(memMB*mb) * (1 + 0.01*math.Sin(float64(i)/5)))
		}
		limit := uint64(limitMB * mb)
		if limit == 0 {
			limit = 16 << 30
		}
		sample := map[string]any{
			"read":         rfc(e.now()),
			"cpu_stats":    map[string]any{"cpu_usage": map[string]any{"total_usage": cpuTotal}, "system_cpu_usage": sysTotal, "online_cpus": ncpu},
			"precpu_stats": map[string]any{"cpu_usage": map[string]any{"total_usage": prevCPU}, "system_cpu_usage": prevSys},
			"memory_stats": map[string]any{"usage": mem + 20*mb*map[bool]uint64{true: 1}[running], "limit": limit, "stats": map[string]any{"inactive_file": 20 * mb * map[bool]uint64{true: 1}[running]}},
			"networks":     map[string]any{"eth0": map[string]any{"rx_bytes": rx, "tx_bytes": tx}},
			"blkio_stats":  map[string]any{"io_service_bytes_recursive": []map[string]any{{"op": "read", "value": 120 * mb}, {"op": "write", "value": 48 * mb}}},
		}
		if err := enc.Encode(sample); err != nil || !stream {
			return
		}
		http.NewResponseController(w).Flush()
		i++
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Second):
		}
	}
}

// ---- exec ----

// fs is a container's filesystem, made on first use.
func (e *Engine) fs(c *ctr) *memFS {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c.files == nil {
		c.files = newMemFS(c.Name, e.now())
		// A volume is one tree, seen by every container that mounts it.
		for _, m := range c.Mounts {
			if m.Type != "volume" {
				continue
			}
			c.files.mkdirs(path.Dir(m.Dest), e.now())
			parent, base, err := c.files.parent(m.Dest)
			if err != nil {
				continue
			}
			if e.volFS == nil {
				e.volFS = map[string]*node{}
			}
			if e.volFS[m.Name] == nil {
				e.volFS[m.Name] = parent.kids[base] // the first container's folder seeds it
				if e.volFS[m.Name] == nil || !e.volFS[m.Name].isDir() {
					e.volFS[m.Name] = &node{mode: sIFDIR | 0o755, mtime: e.now(), kids: map[string]*node{}}
				}
			}
			parent.kids[base] = e.volFS[m.Name]
		}
	}
	return c.files
}

// createContainer makes a stopped container: enough for Docklet's helper containers.
func (e *Engine) createContainer(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Image      string
		Cmd        []string
		Entrypoint []string
		Labels     map[string]string
		HostConfig struct {
			Mounts        []struct{ Type, Source, Target string }
			Binds         []string
			PortBindings  map[string][]struct{ HostIp, HostPort string }
			RestartPolicy struct{ Name string }
			NetworkMode   string
			Memory        int64
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, 400, err.Error())
		return
	}
	name := r.URL.Query().Get("name")
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.findImage(body.Image) == nil {
		fail(w, 404, "No such image: "+body.Image)
		return
	}
	if name != "" && e.find(name) != nil {
		fail(w, 409, "Conflict. The container name \"/"+name+"\" is already in use")
		return
	}
	c := &ctr{ID: fakeID("ctr:" + name + e.now().String()), Name: name, Image: body.Image, ImageID: e.findImage(body.Image).ID, Kind: "created",
		Cmd: body.Cmd, Entrypoint: body.Entrypoint, Labels: body.Labels, Nets: map[string]string{}, Policy: "no"}
	for _, m := range body.HostConfig.Mounts {
		c.Mounts = append(c.Mounts, mnt{Type: m.Type, Name: m.Source, Source: m.Source, Dest: m.Target})
	}
	for _, b := range body.HostConfig.Binds { // source:target[:options]
		parts := strings.Split(b, ":")
		if len(parts) < 2 {
			continue
		}
		if strings.HasPrefix(parts[0], "/") {
			c.Mounts = append(c.Mounts, mnt{Type: "bind", Source: parts[0], Dest: parts[1]})
		} else {
			c.Mounts = append(c.Mounts, mnt{Type: "volume", Name: parts[0], Dest: parts[1]})
		}
	}
	for port, binds := range body.HostConfig.PortBindings { // "80/tcp": [{HostPort: "8080"}]
		inner, _ := strconv.Atoi(strings.TrimSuffix(port, "/tcp"))
		for _, b := range binds {
			if outer, err := strconv.Atoi(b.HostPort); err == nil && inner > 0 {
				c.Ports = append(c.Ports, [2]int{outer, inner})
			}
		}
	}
	if p := body.HostConfig.RestartPolicy.Name; p != "" {
		c.Policy = p
	}
	if n := body.HostConfig.NetworkMode; n != "" && n != "default" {
		c.Nets[n] = ""
	} else {
		c.Nets["bridge"] = ""
	}
	c.LimitMB = body.HostConfig.Memory / mb
	c.Project, c.Service = body.Labels["com.docker.compose.project"], body.Labels["com.docker.compose.service"]
	e.containers = append(e.containers, c)
	go e.emit("container", "create", c.ID, map[string]string{"name": c.Name, "image": c.Image})
	writeJSON(w, 201, map[string]any{"Id": c.ID, "Warnings": []string{}})
}

func (e *Engine) execCreate(w http.ResponseWriter, r *http.Request, c *ctr) {
	var body struct {
		Cmd        []string
		User       string
		WorkingDir string
	}
	json.NewDecoder(r.Body).Decode(&body)
	if !c.running() {
		fail(w, 409, "container "+c.ID+" is not running")
		return
	}
	id := fakeID(fmt.Sprintf("exec:%d", time.Now().UnixNano()))
	e.mu.Lock()
	e.execs[id] = &execRun{ctr: c, cmd: body.Cmd, dir: body.WorkingDir, user: body.User, running: true}
	e.mu.Unlock()
	writeJSON(w, 201, map[string]string{"Id": id})
}

func (e *Engine) execStart(w http.ResponseWriter, r *http.Request, id string) {
	e.mu.Lock()
	x := e.execs[id]
	e.mu.Unlock()
	if x == nil {
		fail(w, 404, "No such exec instance: "+id)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
	w.WriteHeader(200)
	out, errOut, code := fakeCommand(x)
	cmd, pid := x.cmd, ""
	if !x.ctr.NoShell && len(cmd) > 5 && cmd[0] == "sh" && cmd[2] == WatchScript {
		// Docklet's search: print a process id, then run the command.
		cmd, pid = cmd[5:], "4242\n"
	}
	if !x.ctr.NoShell && len(cmd) > 0 && isFSCommand(cmd[0]) {
		out, errOut, code = e.fs(x.ctr).exec(cmd, e.now())
		out = pid + out
	}
	if !x.ctr.NoShell && strings.Contains(strings.Join(cmd, " "), "sleep") {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
	}
	if out != "" {
		mux(w, 1, out)
	}
	if errOut != "" {
		mux(w, 2, errOut)
	}
	e.mu.Lock()
	x.exitCode, x.running = code, false
	e.mu.Unlock()
}

// WatchScript is the shell line Docklet's container search runs find through.
const WatchScript = `t=$1; shift; "$@" & p=$!; echo $p; (while [ "$t" -gt 0 ] && kill -0 $p; do sleep 1; t=$((t-1)); done; kill $p) >/dev/null 2>&1 & wait $p`

func fakeCommand(x *execRun) (string, string, int) {
	if x.ctr.NoShell {
		return "", "", 126
	}
	line := strings.Join(x.cmd, " ")
	if len(x.cmd) == 3 && x.cmd[0] == "sh" && x.cmd[1] == "-c" {
		line = x.cmd[2]
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return "", "", 0
	}
	dir := x.dir
	if dir == "" {
		dir = "/"
	}
	user := x.user
	if user == "" {
		user = "root"
	}
	switch {
	case line == "php occ status":
		return "  - installed: true\n  - version: 29.0.9.2\n  - maintenance: false\n  - needsDbUpgrade: false\n", "", 0
	case strings.HasPrefix(line, "grep memory_limit"):
		return "/usr/local/etc/php/conf.d/nextcloud.ini:memory_limit=512M\n", "", 0
	case fields[0] == "echo":
		return strings.Join(fields[1:], " ") + "\n", "", 0
	case fields[0] == "pwd":
		return dir + "\n", "", 0
	case fields[0] == "whoami":
		return user + "\n", "", 0
	case fields[0] == "hostname":
		return x.ctr.ID[:12] + "\n", "", 0
	case fields[0] == "ls":
		return "config\ndata\nindex.php\nlib\nstatus.php\n", "", 0
	case fields[0] == "date":
		return time.Now().UTC().Format("Mon Jan  2 15:04:05 UTC 2006") + "\n", "", 0
	case fields[0] == "sleep":
		return "", "", 0
	case fields[0] == "kill":
		return "", "", 0
	case fields[0] == "false" || fields[0] == "exit":
		return "", "", 1
	case fields[0] == "pg_dumpall" || fields[0] == "exec" && len(fields) > 1 && (fields[1] == "mysqldump" || fields[1] == "mariadb-dump"):
		return "--\n-- Database dump from the fake engine (" + x.ctr.Name + ")\n--\n\nCREATE DATABASE nextcloud;\n", "", 0
	}
	return "", "sh: 1: " + fields[0] + ": not found\n", 127
}

func (e *Engine) execInspect(w http.ResponseWriter, id string) {
	e.mu.Lock()
	x := e.execs[id]
	e.mu.Unlock()
	if x == nil {
		fail(w, 404, "No such exec instance: "+id)
		return
	}
	if x.ctr.NoShell {
		writeJSON(w, 200, map[string]any{"Running": false, "ExitCode": 126})
		return
	}
	writeJSON(w, 200, map[string]any{"Running": x.running, "ExitCode": x.exitCode})
}

// ---- events ----

// Emit sends an event as if Docker had, for tests of what follows events.
func (e *Engine) Emit(typ, action, id string, attrs map[string]string) {
	e.emit(typ, action, id, attrs)
}

func (e *Engine) emit(typ, action, id string, attrs map[string]string) {
	e.record(e.now(), typ, action, id, attrs)
}

// record sends an event at t and keeps it for replays, like the daemon's buffer.
func (e *Engine) record(t time.Time, typ, action, id string, attrs map[string]string) {
	ev := map[string]any{"Type": typ, "Action": action, "Actor": map[string]any{"ID": id, "Attributes": attrs},
		"scope": "local", "time": t.Unix(), "timeNano": t.UnixNano()}
	e.mu.Lock()
	e.history = append(e.history, ev)
	if len(e.history) > 256 {
		e.history = e.history[len(e.history)-256:]
	}
	subs := slices.Clone(e.events)
	e.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// seedHistory writes the past the Events board shows, ending a few minutes ago.
func (e *Engine) seedHistory() {
	now := e.now()
	id := func(name string) string { return fakeID("ctr:" + name) }
	c := func(ago time.Duration, action, name string, kv ...string) {
		attrs := map[string]string{"name": name}
		for i := 0; i+1 < len(kv); i += 2 {
			attrs[kv[i]] = kv[i+1]
		}
		e.record(now.Add(-ago), "container", action, id(name), attrs)
	}
	c(7*time.Hour, "health_status: healthy", "grafana")
	c(6*time.Hour, "destroy", "old-builder")
	e.record(now.Add(-5*time.Hour), "volume", "create", "app_data", map[string]string{"driver": "local"})
	c(4*time.Hour, "start", "backup-job")
	c(4*time.Hour-5*time.Minute, "die", "backup-job", "exitCode", "0")
	e.record(now.Add(-62*time.Minute), "image", "pull", "postgres:16", map[string]string{"name": "postgres"})
	c(27*time.Minute+200*time.Millisecond, "oom", "imgproxy")
	c(27*time.Minute, "die", "imgproxy", "exitCode", "137")
	for i := 0; i < 4; i++ {
		at := 10*time.Minute - time.Duration(i)*2*time.Minute
		c(at, "die", "worker", "exitCode", "1")
		c(at-3*time.Second, "start", "worker")
	}
	c(3*time.Minute, "health_status: unhealthy", "nextcloud")
}

func (e *Engine) serveEvents(w http.ResponseWriter, r *http.Request) {
	ch := make(chan map[string]any, 64)
	e.mu.Lock()
	e.events = append(e.events, ch)
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.events = slices.DeleteFunc(e.events, func(c chan map[string]any) bool { return c == ch })
		e.mu.Unlock()
	}()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	enc := json.NewEncoder(w)
	if since := r.URL.Query().Get("since"); since != "" {
		sec, frac, _ := strings.Cut(since, ".")
		s, _ := strconv.ParseInt(sec, 10, 64)
		n, _ := strconv.ParseInt((frac + "000000000")[:9], 10, 64)
		from := s*int64(time.Second) + n
		e.mu.Lock()
		past := slices.Clone(e.history)
		e.mu.Unlock()
		for _, ev := range past {
			if ev["timeNano"].(int64) >= from {
				enc.Encode(ev)
			}
		}
	}
	http.NewResponseController(w).Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			enc.Encode(ev)
			http.NewResponseController(w).Flush()
		}
	}
}

// running counts the containers that are up.
func (e *Engine) running() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, c := range e.containers {
		if c.Kind != "exited" && c.Kind != "oom" {
			n++
		}
	}
	return n
}

func (e *Engine) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.containers)
}

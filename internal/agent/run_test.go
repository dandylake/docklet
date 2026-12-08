package agent

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"docklet/internal/cli"
	"docklet/internal/docker"
)

// scriptCLI stands in for docker: it records each call and plays back its script.
type scriptCLI struct {
	calls  [][]string
	stdout string
	stderr []string
	code   int
}

func (s *scriptCLI) Run(_ context.Context, _ string, args []string, onLine func(cli.Line)) (int, error) {
	s.calls = append(s.calls, args)
	// The file Compose would read must be there while it runs.
	if i := slices.Index(args, "-f"); i >= 0 {
		if _, err := os.Stat(args[i+1]); err != nil {
			return -1, err
		}
		for j, l := range s.stderr {
			s.stderr[j] = strings.ReplaceAll(l, "$FILE", args[i+1])
		}
	}
	for _, l := range strings.Split(strings.TrimSuffix(s.stdout, "\n"), "\n") {
		onLine(cli.Line{Stream: cli.Stdout, Text: l})
	}
	for _, l := range s.stderr {
		onLine(cli.Line{Stream: cli.Stderr, Text: l})
	}
	return s.code, nil
}

type runEnv struct {
	a      *Agent
	cli    *scriptCLI
	stacks string
	proc   string
}

func runAgent(t *testing.T) *runEnv {
	t.Helper()
	a, _ := fakeAgent(t)
	dir := t.TempDir()
	e := &runEnv{a: a, cli: &scriptCLI{}, stacks: filepath.Join(dir, "stacks"), proc: filepath.Join(dir, "proc")}
	os.MkdirAll(e.stacks, 0o755)
	os.MkdirAll(filepath.Join(e.proc, "1", "net"), 0o755)
	// The host listens on 18096 (tcp) and 5353 (udp); 9999 is a connection, not a listener.
	os.WriteFile(filepath.Join(e.proc, "1", "net", "tcp"), []byte(
		"  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
			"   0: 00000000:46B0 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1\n"+
			"   1: 0100007F:270F 0100007F:9C40 01 00000000:00000000 00:00000000 00000000     0        0 2\n"), 0o644)
	os.WriteFile(filepath.Join(e.proc, "1", "net", "udp"), []byte(
		"  sl  local_address rem_address   st\n   0: 00000000:14E9 00000000:0000 07 0\n"), 0o644)
	a.EnableFiles(FilesConfig{Stacks: e.stacks})
	a.EnableRun(RunConfig{CLI: e.cli, HostProc: e.proc, TempDir: dir})
	return e
}

func (e *runEnv) preview(t *testing.T, req PreviewRequest) Preview {
	t.Helper()
	b, _ := json.Marshal(req)
	w := call(t, e.a, "POST", "/run/preview", string(b))
	if w.Code != 200 {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	var p Preview
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *runEnv) cmd(t *testing.T, command string) Preview {
	t.Helper()
	return e.preview(t, PreviewRequest{Mode: "run", Command: command})
}

func row(p Preview, label string) string {
	for _, r := range p.Rows {
		if r.Label == label {
			return r.Value
		}
	}
	return "(none)"
}

func checks(p Preview) []string {
	var out []string
	for _, c := range p.Checks {
		out = append(out, c.Level+": "+c.Text)
	}
	return out
}

func hasCheck(p Preview, want string) bool {
	return slices.ContainsFunc(checks(p), func(c string) bool { return strings.Contains(c, want) })
}

func TestRunPreviewBoardExample(t *testing.T) {
	e := runAgent(t)
	media := filepath.Join(t.TempDir(), "media")
	os.Mkdir(media, 0o755)
	p := e.cmd(t, `docker run -d --name jellyfin \
  -p 8096:8096 \
  -v jellyfin_config:/config \
  -v `+media+`:/media:ro \
  --restart unless-stopped \
  jellyfin/jellyfin:10.10`)
	for label, want := range map[string]string{
		"Image":     "jellyfin/jellyfin:10.10 · will be pulled",
		"Container": "jellyfin",
		"Ports":     "8096 → 8096/tcp",
		"Volumes":   "jellyfin_config (new) → /config\n" + media + " → /media, read-only",
		"Restart":   "unless-stopped",
	} {
		if got := row(p, label); got != want {
			t.Errorf("%s = %q, want %q", label, got, want)
		}
	}
	host := e.a.hostName(context.Background())
	want := []string{"ok: Port 8096 is free", "ok: " + media + " exists on " + host, "ok: Name jellyfin is not in use"}
	if !slices.Equal(checks(p), want) {
		t.Errorf("checks %q, want %q", checks(p), want)
	}
	if !p.Ready || p.Error != "" || p.Name != "jellyfin" || p.OpenPort != 8096 {
		t.Errorf("ready %v error %q name %q openPort %d", p.Ready, p.Error, p.Name, p.OpenPort)
	}
	if p.Display != "docker run -d --name jellyfin … jellyfin/jellyfin:10.10" {
		t.Errorf("display %q", p.Display)
	}
	if p.Args[0] != "run" || p.Args[len(p.Args)-1] != "jellyfin/jellyfin:10.10" {
		t.Errorf("args %q", p.Args)
	}
	if len(e.cli.calls) != 0 {
		t.Errorf("the preview ran docker: %q", e.cli.calls)
	}
}

func TestRunPreviewChecks(t *testing.T) {
	e := runAgent(t)
	host := e.a.hostName(context.Background())
	for _, tc := range []struct {
		cmd   string
		ready bool
		want  []string
	}{
		{"docker run -p 8080:80 nginx:alpine", false, []string{"error: Port 8080 is used by nextcloud"}},
		{"docker run -p 18096:80 nginx:alpine", false, []string{"error: Port 18096 is in use on " + host}},
		{"docker run -p 5353:53/udp -p 5353:53 nginx:alpine", false, []string{"error: Port 5353 is in use on " + host, "ok: Port 5353 is free"}},
		{"docker run -p 9999:80 -p 127.0.0.1::81 nginx:alpine", true, []string{"ok: Port 9999 is free"}},
		{"docker run -p 1000:1000 -p 2000-2002:2000-2002 nginx:alpine", true, []string{"ok: Ports 1000 and 2000-2002 are free"}},
		{"docker run --network host -p 8080:80 nginx:alpine", true, nil}, // ports don't apply
		{"docker run --name postgres nginx:alpine", false, []string{"error: Name postgres is used by another container"}},
		{"docker run -v /nowhere/at/all:/x nginx:alpine", true, []string{"warn: /nowhere/at/all doesn't exist on " + host}},
		{"docker run -it alpine", true, []string{"info: Runs in the background: -d added, -it removed"}},
		{"docker run --privileged -v /var/run/docker.sock:/s alpine", true, []string{"warn: --privileged gives", "warn: Mounts the Docker socket"}},
	} {
		p := e.cmd(t, tc.cmd)
		if p.Ready != tc.ready {
			t.Errorf("%s: ready %v, checks %q", tc.cmd, p.Ready, checks(p))
		}
		for _, w := range tc.want {
			if !hasCheck(p, w) {
				t.Errorf("%s: no %q in %q", tc.cmd, w, checks(p))
			}
		}
		if tc.want == nil && hasCheck(p, "Port") {
			t.Errorf("%s: port checks %q", tc.cmd, checks(p))
		}
	}
}

// A taken single port says which port it was and the next free one, for the
// phone's port field ("8080 is used by nextcloud — 8081 is free").
func TestRunPreviewSuggestsAFreePort(t *testing.T) {
	e := runAgent(t)
	p := e.cmd(t, "docker run -p 8080:80 -p 2000-2002:2000-2002 nginx:alpine")
	var taken *Check
	for i := range p.Checks {
		if strings.HasPrefix(p.Checks[i].Text, "Port 8080") {
			taken = &p.Checks[i]
		}
	}
	if taken == nil || taken.Port != 8080 || taken.Suggest != 8081 {
		t.Fatalf("checks %+v", p.Checks)
	}
	p = e.cmd(t, "docker run -p 18096:80 -p 18097:81 nginx:alpine")
	for _, c := range p.Checks {
		// 18097 is asked for by this command, so it isn't offered for 18096.
		if c.Port == 18096 && (c.Suggest == 0 || c.Suggest == 18097) {
			t.Errorf("suggest %d for 18096", c.Suggest)
		}
	}
}

func TestRunPreviewOnlyContainersWithoutHostProc(t *testing.T) {
	e := runAgent(t)
	e.a.run.HostProc = ""
	p := e.cmd(t, "docker run -p 18096:80 nginx:alpine")
	if !p.Ready || !hasCheck(p, "ok: Port 18096 is free (only containers were checked)") {
		t.Errorf("%v %q", p.Ready, checks(p))
	}
}

func TestRunPreviewRows(t *testing.T) {
	e := runAgent(t)
	p := e.cmd(t, "docker run -v pg_data:/x -v /y -P --network proxy -p [::1]:80:80 postgres:16")
	if got := row(p, "Image"); got != "postgres:16" {
		t.Errorf("an image that's there: %q", got)
	}
	if got := row(p, "Volumes"); got != "pg_data → /x\nnew volume → /y" {
		t.Errorf("volumes %q", got)
	}
	if got := row(p, "Container"); got != "named by Docker" {
		t.Errorf("container %q", got)
	}
	if got := row(p, "Network"); got != "proxy" {
		t.Errorf("network %q", got)
	}
	if p.OpenPort != 0 {
		t.Errorf("a loopback-only port is offered: %d", p.OpenPort)
	}
	if !slices.ContainsFunc(p.Rows, func(r Row) bool { return r.Value == "[::1]:80 → 80/tcp" }) ||
		!slices.ContainsFunc(p.Rows, func(r Row) bool { return strings.HasPrefix(r.Value, "every port") }) {
		t.Errorf("ports %+v", p.Rows)
	}
}

func TestRunPreviewRefusals(t *testing.T) {
	e := runAgent(t)
	for cmd, want := range map[string]string{
		"docker run x | tee":   "pipe",
		"docker ps":            "Only docker run",
		"docker run -v ./d:/d": "relative",
		"":                     "Paste",
	} {
		p := e.cmd(t, cmd)
		if !strings.Contains(p.Error, want) || p.Ready || len(p.Rows) != 0 {
			t.Errorf("%q: error %q ready %v rows %v", cmd, p.Error, p.Ready, p.Rows)
		}
	}
	w := call(t, e.a, "POST", "/run/preview", `{"mode":"shell"}`)
	if w.Code != 400 {
		t.Errorf("unknown mode: %d", w.Code)
	}
}

func TestShortCommand(t *testing.T) {
	for _, tc := range []struct{ args, image, want string }{
		{"run -d --name jellyfin -p 1:1 img", "img", "docker run -d --name jellyfin … img"},
		{"run -d --name=web img", "img", "docker run -d --name=web img"},
		{"run -d img", "img", "docker run -d img"},
		{"run -d -p 1:1 -v a:/a -e X=1 img sh", "img", "docker run -d -p … img"},
		{"container run -d --name x img", "img", "docker container run -d … img"},
	} {
		if got := shortCommand(strings.Fields(tc.args), tc.image); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestHostPaths(t *testing.T) {
	mounts := []docker.Mount{
		{Type: "bind", Source: "/srv", Destination: "/data"},
		{Type: "bind", Source: "/srv/stacks", Destination: "/srv/stacks"},
		{Type: "bind", Source: "/var/run/docker.sock", Destination: "/var/run/docker.sock"},
	}
	for host, want := range map[string]string{
		"/srv/media":         "/data/media",
		"/srv":               "/data",
		"/srv/stacks/a/data": "/srv/stacks/a/data", // the longer mount wins
		"/srvx":              "",
		"/opt/app":           "",
	} {
		got, ok := seenAt(mounts, host)
		if got != want || ok != (want != "") {
			t.Errorf("seenAt(%s) = %q %v, want %q", host, got, ok, want)
		}
	}
	if got, ok := seenAt(nil, "/opt/app"); got != "/opt/app" || !ok {
		t.Errorf("outside a container: %q %v", got, ok)
	}
	for seen, want := range map[string]string{"/data/x": "/srv/x", "/srv/stacks": "/srv/stacks", "/state": ""} {
		got, ok := hostPathOf(mounts, seen)
		if got != want || ok != (want != "") {
			t.Errorf("hostPathOf(%s) = %q %v, want %q", seen, got, ok, want)
		}
	}
	if c := bindCheck(mounts, "/opt/app", "box"); c.Level != CheckInfo || !strings.Contains(c.Text, "can't see /opt/app") {
		t.Errorf("unseen path: %+v", c)
	}
}

func TestHostListening(t *testing.T) {
	e := runAgent(t)
	got := hostListening(e.proc)
	if !got["tcp/18096"] || !got["udp/5353"] || got["tcp/9999"] || len(got) != 2 {
		t.Errorf("%v", got)
	}
	if hostListening(t.TempDir()) != nil {
		t.Error("an empty /proc reads as nothing listening")
	}
}

// ---- compose ----

const tvConfig = `{
  "name": "tv",
  "networks": {"default": {"name": "tv_default"}, "proxy": {"name": "proxy", "external": true}},
  "services": {
    "sonarr": {
      "image": "linuxserver/sonarr:4",
      "mem_limit": "536870912",
      "networks": {"default": null, "proxy": null},
      "ports": [{"mode": "ingress", "target": 8989, "published": "8989", "protocol": "tcp"}],
      "volumes": [
        {"type": "volume", "source": "config", "target": "/config", "volume": {}},
        {"type": "bind", "source": "$MEDIA", "target": "/tv", "read_only": true, "bind": {}},
        {"type": "bind", "source": "$STACKS/tv/data", "target": "/data", "bind": {}}
      ]
    },
    "web": {
      "image": "nginx:alpine",
      "networks": {"default": null},
      "ports": [{"mode": "ingress", "target": 80, "published": "18080", "protocol": "tcp"}]
    }
  },
  "volumes": {"config": {"name": "tv_config"}}
}`

func (e *runEnv) compose(t *testing.T, project string) Preview {
	t.Helper()
	return e.preview(t, PreviewRequest{Mode: "compose", Project: project, YAML: "services: {}\n", Pull: true})
}

func TestComposePreview(t *testing.T) {
	e := runAgent(t)
	media := t.TempDir()
	e.cli.stdout = strings.NewReplacer("$MEDIA", media, "$STACKS", e.stacks).Replace(tvConfig)
	e.cli.stderr = []string{`time="2026-12-05T01:48:46-05:00" level=warning msg="$FILE: the attribute ` + "`version`" + ` is obsolete, it will be ignored"`}
	p := e.compose(t, "tv")

	file := filepath.Join(e.stacks, "tv", "compose.yaml")
	want := []string{"compose", "-p", "tv", "--project-directory", filepath.Join(e.stacks, "tv"), "-f", "", "config", "--format", "json"}
	if len(e.cli.calls) != 1 || len(e.cli.calls[0]) != len(want) {
		t.Fatalf("calls %q", e.cli.calls)
	}
	got := e.cli.calls[0]
	if tmp := got[6]; filepath.Base(tmp) != "compose.yaml" || strings.HasPrefix(tmp, e.stacks) {
		t.Errorf("previewed %s, not a temporary copy", tmp)
	}
	got[6] = ""
	if !slices.Equal(got, want) {
		t.Errorf("ran %q, want %q", got, want)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("the preview saved the file")
	}

	for label, want := range map[string]string{
		"Project":  "tv · 2 services",
		"Images":   "linuxserver/sonarr:4, nginx:alpine",
		"Ports":    "8989, 18080",
		"Volumes":  "tv_config (new)\n" + media + " → /tv, read-only\n" + e.stacks + "/tv/data → /data",
		"Networks": "tv_default (new), proxy",
	} {
		if got := row(p, label); got != want {
			t.Errorf("%s = %q, want %q", label, got, want)
		}
	}
	host := e.a.hostName(context.Background())
	wantChecks := []string{
		"ok: Ports 8989 and 18080 are free",
		"ok: compose.yaml is valid",
		"warn: compose.yaml: the attribute `version` is obsolete, it will be ignored",
		"warn: web has no memory limit; consider adding mem_limit",
		"ok: " + media + " exists on " + host,
	}
	if !slices.Equal(checks(p), wantChecks) {
		t.Errorf("checks\n%q\nwant\n%q", checks(p), wantChecks)
	}
	if !p.Ready || p.File != file || p.Name != "tv" || p.OpenPort != 8989 {
		t.Errorf("ready %v file %q name %q openPort %d", p.Ready, p.File, p.Name, p.OpenPort)
	}
	if strings.Join(p.Args, " ") != "compose -p tv -f "+file+" up -d --remove-orphans --pull always" {
		t.Errorf("args %q", p.Args)
	}
	if p.Display != "docker compose -p tv -f "+file+" up -d --remove-orphans" {
		t.Errorf("display %q", p.Display)
	}
}

func TestComposePreviewProblems(t *testing.T) {
	e := runAgent(t)
	// Real Compose output for a file with a build: section, a missing external
	// network and a port nextcloud already has.
	b, err := os.ReadFile("../run/testdata/media.json")
	if err != nil {
		t.Fatal(err)
	}
	e.cli.stdout = strings.NewReplacer(`"8096"`, `"8080"`, `"name": "proxy"`, `"name": "elsewhere"`).Replace(string(b))
	p := e.compose(t, "media")
	for _, want := range []string{
		"error: A Compose project named media already has containers",
		"error: Network elsewhere is marked external, and it doesn't exist",
		"error: Port 8080 is used by nextcloud",
		"error: web has a build: section",
		"warn: web has no memory limit",
	} {
		if !hasCheck(p, want) {
			t.Errorf("no %q in %q", want, checks(p))
		}
	}
	if p.Ready {
		t.Error("ready")
	}
}

func TestComposePreviewExistingProject(t *testing.T) {
	e := runAgent(t)
	os.MkdirAll(filepath.Join(e.stacks, "tv"), 0o755)
	os.WriteFile(filepath.Join(e.stacks, "tv", "docker-compose.yml"), []byte("services: {}\n"), 0o644)
	e.cli.stdout = `{"name":"tv","services":{}}`
	p := e.compose(t, "tv")
	if p.Ready || len(p.Checks) == 0 || p.Checks[0].Text != "tv already exists in the stacks folder" {
		t.Fatalf("%v %q", p.Ready, checks(p))
	}
	if o := p.Checks[0].Open; o == nil || *o != (FileLink{Location: "host:stacks", Path: "/tv/docker-compose.yml"}) {
		t.Errorf("open %+v", o)
	}
}

func TestComposePreviewInvalid(t *testing.T) {
	e := runAgent(t)
	e.cli.code = 1
	e.cli.stderr = []string{"failed to parse $FILE: yaml: line 3, column 4: did not find expected key"}
	p := e.compose(t, "tv")
	want := "error: compose.yaml isn't valid: failed to parse compose.yaml: yaml: line 3, column 4: did not find expected key"
	if p.Ready || !slices.Equal(checks(p), []string{want}) || len(p.Rows) != 0 {
		t.Errorf("%v %q rows %v", p.Ready, checks(p), p.Rows)
	}
}

func TestComposePreviewRefusals(t *testing.T) {
	e := runAgent(t)
	for _, tc := range []struct{ project, yaml, want string }{
		{"", "services: {}", "Give the project a name"},
		{"My App", "services: {}", "lowercase"},
		{"tv", "  \n", "Paste a Compose file"},
	} {
		p := e.preview(t, PreviewRequest{Mode: "compose", Project: tc.project, YAML: tc.yaml})
		if !strings.Contains(p.Error, tc.want) || p.Ready {
			t.Errorf("%q: %q", tc.project, p.Error)
		}
	}
	os.RemoveAll(e.stacks)
	p := e.preview(t, PreviewRequest{Mode: "compose", Project: "tv", YAML: "services: {}"})
	if !strings.Contains(p.Error, "stacks folder") {
		t.Errorf("no stacks folder: %q", p.Error)
	}
	if len(e.cli.calls) != 0 {
		t.Errorf("ran docker: %q", e.cli.calls)
	}
}

// Against the real Compose: relative paths resolve against the stacks folder,
// variables warn, and a broken file is reported in Compose's words.
func TestRealDockerComposePreview(t *testing.T) {
	host := os.Getenv("DOCKER_HOST")
	if os.Getenv("DOCKLET_TEST_DOCKER") == "" {
		t.Skip("set DOCKLET_TEST_DOCKER=1 to run against the local docker CLI")
	}
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	e := runAgent(t)
	e.a.run.CLI = &cli.Runner{DockerHost: host, ConfigDir: filepath.Join(t.TempDir(), "docker")}
	p := e.preview(t, PreviewRequest{Mode: "compose", Project: "docklet-test-preview", YAML: `services:
  web:
    image: nginx:${NGINX_TAG:-alpine}
    mem_limit: 64m
    ports: ["${NOPE}18085:80"]
    volumes: ["./html:/usr/share/nginx/html:ro"]
`})
	if !p.Ready || row(p, "Images") != "nginx:alpine" || row(p, "Ports") != "18085" {
		t.Fatalf("ready %v rows %+v checks %q", p.Ready, p.Rows, checks(p))
	}
	if want := filepath.Join(e.stacks, "docklet-test-preview", "html") + " → /usr/share/nginx/html, read-only"; row(p, "Volumes") != want {
		t.Errorf("volumes %q, want %q", row(p, "Volumes"), want)
	}
	if !hasCheck(p, `warn: The "NOPE" variable is not set`) {
		t.Errorf("checks %q", checks(p))
	}
	p = e.preview(t, PreviewRequest{Mode: "compose", Project: "docklet-test-preview", YAML: "services:\n  a:\n    image: x\n   bad: indent\n"})
	if p.Ready || !hasCheck(p, "error: compose.yaml isn't valid: failed to parse compose.yaml: yaml:") {
		t.Errorf("checks %q", checks(p))
	}
}

// ---- exec ----

func execLines(t *testing.T, e *runEnv, path string, req any) []ExecLine {
	t.Helper()
	b, _ := json.Marshal(req)
	w := call(t, e.a, "POST", path, string(b))
	if w.Code != 200 {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	var out []ExecLine
	for _, l := range strings.Split(strings.TrimSpace(w.Body.String()), "\n") {
		var x ExecLine
		json.Unmarshal([]byte(l), &x)
		out = append(out, x)
	}
	return out
}

func TestRunExecStreams(t *testing.T) {
	e := runAgent(t)
	id := strings.Repeat("ab", 32)
	e.cli.stdout = "Status: Downloaded newer image for nginx:alpine\n" + id
	got := execLines(t, e, "/run/exec", PreviewRequest{Mode: "run", Command: "docker run --name web -p 9999:80 nginx:alpine"})
	want := []ExecLine{
		{T: "start", Name: "web", Image: "nginx:alpine", OpenPort: 9999},
		{T: "line", S: "cmd", X: "$ docker run -d --name web … nginx:alpine"},
		{T: "line", S: "out", X: "Status: Downloaded newer image for nginx:alpine"},
		{T: "line", S: "out", X: id},
		{T: "end", ID: id},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%+v\nwant\n%+v", got, want)
	}
	e.cli.code = 125
	got = execLines(t, e, "/run/exec", PreviewRequest{Mode: "run", Command: "docker run nginx:alpine"})
	if end := got[len(got)-1]; end != (ExecLine{T: "end", Code: 125}) {
		t.Errorf("failed run ends with %+v", end)
	}
	w := call(t, e.a, "POST", "/run/exec", `{"mode":"run","command":"docker run --name postgres x"}`)
	if w.Code != 409 || !strings.Contains(w.Body.String(), "Name postgres is used by another container.") {
		t.Errorf("not ready: %d %s", w.Code, w.Body)
	}
}

func TestComposeExecSavesTheFileLikeTheStacksFolder(t *testing.T) {
	e := runAgent(t)
	e.cli.stdout = `{"name":"tv","services":{"web":{"image":"nginx:alpine","mem_limit":"1"}}}`
	yaml := "services:\n  web:\n    image: nginx:alpine\n"
	got := execLines(t, e, "/run/exec", PreviewRequest{Mode: "compose", Project: "tv", YAML: yaml})
	file := filepath.Join(e.stacks, "tv", "compose.yaml")
	if got[0] != (ExecLine{T: "start", Name: "tv", File: file}) || got[len(got)-1].T != "end" {
		t.Errorf("stream %+v", got)
	}
	b, err := os.ReadFile(file)
	if err != nil || string(b) != yaml {
		t.Fatalf("saved %q %v", b, err)
	}
	// New folders and files take the stacks folder's owner (best effort without root).
	want := ownerOf(t, e.stacks)
	if o := ownerOf(t, filepath.Dir(file)); o != want {
		t.Errorf("folder owned by %v, stacks folder by %v", o, want)
	}
	if o := ownerOf(t, file); o != want {
		t.Errorf("file owned by %v, stacks folder by %v", o, want)
	}
	if w := call(t, e.a, "POST", "/stacks/nope/up", ""); w.Code != 404 {
		t.Errorf("unknown stack: %d", w.Code)
	}
	got = execLines(t, e, "/stacks/tv/up", nil)
	if got[1].X != "$ docker compose -p tv -f "+file+" up -d --remove-orphans" {
		t.Errorf("redeploy ran %q", got[1].X)
	}
}

func ownerOf(t *testing.T, p string) [2]uint32 {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	return [2]uint32{st.Uid, st.Gid}
}

// The done criteria's path on the local Docker: deploy a project, change its file
// and redeploy, with throwaway docklet-test-* names.
func TestRealDockerDeployAndRedeploy(t *testing.T) {
	if os.Getenv("DOCKLET_TEST_DOCKER") == "" {
		t.Skip("set DOCKLET_TEST_DOCKER=1 to run against the local Docker")
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	dc, err := docker.New(host)
	if err != nil {
		t.Fatal(err)
	}
	e := &runEnv{a: New(dc, slog.New(slog.NewTextHandler(io.Discard, nil))), stacks: filepath.Join(t.TempDir(), "stacks")}
	os.MkdirAll(e.stacks, 0o755)
	runner := &cli.Runner{DockerHost: host, ConfigDir: filepath.Join(t.TempDir(), "docker")}
	e.a.EnableFiles(FilesConfig{Stacks: e.stacks})
	e.a.EnableRun(RunConfig{CLI: runner})
	const project = "docklet-test-deploy"
	t.Cleanup(func() {
		runner.Run(context.Background(), "", []string{"compose", "-p", project, "down", "-v"}, nil)
	})
	yaml := "services:\n  app:\n    image: alpine:3.22\n    command: [sleep, \"300\"]\n    mem_limit: 32m\n    ports: [\"18093:80\"]\n"
	lines := execLines(t, e, "/run/exec", PreviewRequest{Mode: "compose", Project: project, YAML: yaml})
	if end := lines[len(lines)-1]; end.T != "end" || end.Code != 0 || end.Containers != 1 {
		t.Fatalf("deploy: %+v", lines)
	}
	port := func() int {
		ctrs, _ := dc.Containers(context.Background(), true)
		for _, c := range ctrs {
			if c.Labels["com.docker.compose.project"] == project {
				for _, p := range c.Ports {
					if p.PublicPort != 0 {
						return p.PublicPort
					}
				}
			}
		}
		return 0
	}
	if p := port(); p != 18093 {
		t.Fatalf("published %d", p)
	}
	file := filepath.Join(e.stacks, project, "compose.yaml")
	os.WriteFile(file, []byte(strings.Replace(yaml, "18093", "18094", 1)), 0o644)
	lines = execLines(t, e, "/stacks/"+project+"/up", nil)
	if end := lines[len(lines)-1]; end.T != "end" || end.Code != 0 || end.Containers != 1 {
		t.Fatalf("redeploy: %+v", lines)
	}
	if p := port(); p != 18094 {
		t.Fatalf("after redeploy published %d", p)
	}
}

// The editor offers Save & redeploy for a stack's Compose file, however the
// stacks folder is reached: as its own location or inside another host folder.
func TestReadMarksStackFiles(t *testing.T) {
	e := runAgent(t)
	parent := filepath.Dir(e.stacks)
	write := func(rel, text string) {
		p := filepath.Join(e.stacks, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	write("media/compose.yaml", "services: {}\n")
	write("media/docker-compose.yml", "services: {}\n")
	write("media/conf/compose.yaml", "services: {}\n")
	write("legacy/docker-compose.yml", "services: {}\n")
	write("Bad_Name/compose.yaml", "services: {}\n")
	write("media/notes.yaml", "x: 1\n")
	write("compose.yaml", "services: {}\n")
	e.a.EnableFiles(FilesConfig{Stacks: e.stacks, Roots: []NamedDir{{"srv", parent}}})

	stack := func(loc, p string) string {
		t.Helper()
		w := call(t, e.a, "GET", "/fs/read?t="+loc+"&path="+p, "")
		if w.Code != 200 {
			t.Fatalf("%s %s: %d %s", loc, p, w.Code, w.Body)
		}
		var r ReadResult
		json.Unmarshal(w.Body.Bytes(), &r)
		if r.Text.Text == "" {
			t.Fatalf("%s %s: no text in %s", loc, p, w.Body)
		}
		if r.Stack == nil {
			return "-"
		}
		return r.Stack.Project + " uses " + r.Stack.Uses
	}
	for _, c := range []struct{ loc, path, want string }{
		{"host:srv", "/stacks/media/compose.yaml", "media uses compose.yaml"},
		{"host:srv", "/stacks/media/docker-compose.yml", "media uses compose.yaml"}, // Compose reads compose.yaml first
		{"host:srv", "/stacks/legacy/docker-compose.yml", "legacy uses docker-compose.yml"},
		{"host:srv", "/stacks/media/conf/compose.yaml", "-"},
		{"host:srv", "/stacks/Bad_Name/compose.yaml", "-"},
		{"host:srv", "/stacks/media/notes.yaml", "-"},
		{"host:srv", "/stacks/compose.yaml", "-"},
	} {
		if got := stack(c.loc, c.path); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.loc, c.path, got, c.want)
		}
	}

	// The stacks folder as its own location, when no other folder covers it.
	e.a.EnableFiles(FilesConfig{Stacks: e.stacks})
	if got := stack("host:stacks", "/media/compose.yaml"); got != "media uses compose.yaml" {
		t.Errorf("host:stacks: %s", got)
	}

	// An agent that can't run commands can't redeploy either.
	e.a.run = nil
	if got := stack("host:stacks", "/media/compose.yaml"); got != "-" {
		t.Errorf("without run: %s", got)
	}
}

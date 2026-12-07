package files

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"docklet/internal/docker"
	"docklet/internal/docker/fakedocker"
)

func fakeDocker(t *testing.T) *docker.Client {
	t.Helper()
	eng := fakedocker.New()
	sock := filepath.Join(t.TempDir(), "docker.sock")
	go eng.Serve(sock)
	dc, _ := docker.New("unix://" + sock)
	for i := 0; dc.Ping(ctx) != nil; i++ {
		if i > 100 {
			t.Fatal("fake engine didn't start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return dc
}

func read(t *testing.T, loc Location, p string) string {
	t.Helper()
	rc, _, err := loc.Open(ctx, p)
	if err != nil {
		t.Fatalf("open %s: %v", p, err)
	}
	defer rc.Close()
	b, _ := io.ReadAll(rc)
	return string(b)
}

func listNames(t *testing.T, loc Location, dir string) []string {
	t.Helper()
	es, err := loc.List(ctx, dir)
	if err != nil {
		t.Fatalf("list %s: %v", dir, err)
	}
	var n []string
	for _, e := range es {
		n = append(n, e.Name)
	}
	sort.Strings(n)
	return n
}

// ctrSuite exercises a container location from an empty /suite folder. It runs on
// the fake engine and, with DOCKLET_TEST_DOCKER=1, on real Docker.
func ctrSuite(t *testing.T, c *Ctr) {
	if err := c.Mkdir(ctx, "/suite"); err != nil {
		t.Fatal(err)
	}
	if err := c.Mkdir(ctx, "/suite"); !errors.Is(err, ErrExists) {
		t.Fatalf("mkdir twice: %v", err)
	}

	// The done criterion: a saved file keeps its mode and owner.
	if _, err := c.Write(ctx, "/suite/a.txt", strings.NewReader("one\n"), WriteOptions{Create: true}); err != nil {
		t.Fatal(err)
	}
	if e, _ := c.Stat(ctx, "/suite/a.txt"); e.Mode != 0o644 || e.UID != 0 || e.Owner != "root" {
		t.Fatalf("new files are root's, 0644: %+v", e)
	}
	if err := c.Chmod(ctx, "/suite/a.txt", 0o640, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Chown(ctx, "/suite/a.txt", 1000, 1000, false); err != nil {
		t.Fatal(err)
	}
	e, err := c.Write(ctx, "/suite/a.txt", strings.NewReader("two\n"), WriteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if e.Mode != 0o640 || e.UID != 1000 || e.GID != 1000 || e.Size != 4 || e.Perm != "-rw-r-----" {
		t.Fatalf("after saving: %+v", e)
	}
	if got := read(t, c, "/suite/a.txt"); got != "two\n" {
		t.Fatalf("content: %q", got)
	}
	if _, err := c.Write(ctx, "/suite/a.txt", strings.NewReader("x"), WriteOptions{Create: true}); !errors.Is(err, ErrExists) {
		t.Fatalf("create over existing: %v", err)
	}
	if _, err := c.Write(ctx, "/suite", strings.NewReader("x"), WriteOptions{}); !errors.Is(err, ErrIsDir) {
		t.Fatalf("writing a folder: %v", err)
	}
	// A known size skips the spool.
	if _, err := c.Write(ctx, "/suite/sized.txt", strings.NewReader("12345"), WriteOptions{Size: 5}); err != nil {
		t.Fatal(err)
	}

	// Odd names and links.
	if _, err := c.Write(ctx, "/suite/we ird\ttab.txt", strings.NewReader("x"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, _, code, err := c.run(ctx, "ln", "-s", "a.txt", "/suite/lnk"); err != nil || code != 0 {
		t.Fatalf("ln: %v %d", err, code)
	}
	if _, _, code, err := c.run(ctx, "ln", "-s", "/nope", "/suite/broken"); err != nil || code != 0 {
		t.Fatalf("ln: %v %d", err, code)
	}
	es, err := c.List(ctx, "/suite")
	if err != nil {
		t.Fatal(err)
	}
	if got := names(es); got != "a.txt:file: broken:link: lnk:link:file sized.txt:file: we ird\ttab.txt:file:" {
		t.Fatalf("list: %q", got)
	}
	if e, err := c.Stat(ctx, "/suite/lnk"); err != nil || e.Target != "a.txt" || e.TargetType != "file" {
		t.Fatalf("link stat: %+v %v", e, err)
	}
	if got := read(t, c, "/suite/lnk"); got != "two\n" {
		t.Fatalf("read through link: %q", got)
	}
	// Saving through a link writes the file it points to and keeps the link.
	if _, err := c.Write(ctx, "/suite/lnk", strings.NewReader("three\n"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	if e, _ := c.Stat(ctx, "/suite/lnk"); e.Type != "link" {
		t.Fatal("the link was replaced by a file")
	}
	if e, _ := c.Stat(ctx, "/suite/a.txt"); e.Mode != 0o640 || e.UID != 1000 || read(t, c, "/suite/a.txt") != "three\n" {
		t.Fatalf("through the link: %+v", e)
	}

	// Errors.
	if _, err := c.List(ctx, "/suite/a.txt"); !errors.Is(err, ErrNotDir) {
		t.Fatalf("list a file: %v", err)
	}
	if _, err := c.List(ctx, "/suite/nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("list missing: %v", err)
	}
	if _, _, err := c.Open(ctx, "/suite"); !errors.Is(err, ErrIsDir) {
		t.Fatalf("open a folder: %v", err)
	}
	if _, _, err := c.Open(ctx, "/suite/nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open missing: %v", err)
	}

	// Rename, chmod -R, delete.
	if err := c.Mkdir(ctx, "/suite/sub"); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename(ctx, "/suite/sized.txt", "/suite/sub/moved.txt"); err != nil {
		t.Fatal(err)
	}
	if err := c.Rename(ctx, "/suite/a.txt", "/suite/sub"); !errors.Is(err, ErrExists) {
		t.Fatalf("rename onto existing: %v", err)
	}
	if err := c.Rename(ctx, "/suite", "/suite/sub/suite"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("folder into itself: %v", err)
	}
	if got := listNames(t, c, "/suite/sub"); strings.Join(got, ",") != "moved.txt" {
		t.Fatalf("after move: %v", got)
	}
	// Recursive: folders get the mode, files Run only where they had it.
	if err := c.Chmod(ctx, "/suite/sub/moved.txt", 0o644, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Mkdir(ctx, "/suite/sub/bin"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write(ctx, "/suite/sub/bin/run.sh", strings.NewReader("#!/bin/sh\n"), WriteOptions{Create: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.Chmod(ctx, "/suite/sub/bin/run.sh", 0o700, false); err != nil {
		t.Fatal(err)
	}
	if err := c.Chmod(ctx, "/suite/sub", 0o750, true); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]uint32{"/suite/sub": 0o750, "/suite/sub/bin": 0o750, "/suite/sub/moved.txt": 0o640, "/suite/sub/bin/run.sh": 0o750} {
		if e, _ := c.Stat(ctx, p); e.Mode != want {
			t.Fatalf("chmod -R %s: %o, want %o", p, e.Mode, want)
		}
	}
	if err := c.Remove(ctx, "/suite/sub"); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove(ctx, "/suite/sub"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
	if err := c.Remove(ctx, "/"); !errors.Is(err, ErrRoot) {
		t.Fatalf("remove root: %v", err)
	}
	if free, total, ok := c.Free(ctx); !ok || total == 0 || free > total {
		t.Fatalf("free: %d %d %v", free, total, ok)
	}
}

func TestContainerFilesOnTheFakeEngine(t *testing.T) {
	dc := fakeDocker(t)
	c, err := OpenContainer(ctx, dc, "nginx-proxy")
	if err != nil {
		t.Fatal(err)
	}
	ctrSuite(t, c)
	if got := read(t, c, "/etc/nginx/conf.d/default.conf"); !strings.Contains(got, "server_name site.example.com") {
		t.Fatalf("seeded file: %q", got)
	}
	n, _ := OpenContainer(ctx, dc, "nextcloud")
	es, _ := n.List(ctx, "/var/www/html")
	for _, e := range es {
		if e.Name == "config" && (e.Owner != "www-data" || e.Perm != "drwxr-x---") {
			t.Fatalf("owner names come from the container: %+v", e)
		}
	}
}

func TestContainersThatCantBeBrowsed(t *testing.T) {
	dc := fakeDocker(t)
	if _, err := OpenContainer(ctx, dc, "backup-job"); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("stopped: %v", err)
	}
	if _, err := OpenContainer(ctx, dc, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	// imgproxy has no shell or tools; start it first.
	res, err := dc.Do(ctx, http.MethodPost, "/containers/imgproxy/start", nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	c, err := OpenContainer(ctx, dc, "imgproxy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.List(ctx, "/"); !errors.Is(err, ErrNoTools) {
		t.Fatalf("no find or stat: %v", err)
	}
}

func TestHelperLocationStaysInItsFolder(t *testing.T) {
	dc := fakeDocker(t)
	// nginx-proxy's html folder has "escape" -> /etc/nginx.
	c, err := OpenContainerDir(ctx, dc, "nginx-proxy", "vol", "/usr/share/nginx/html")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(listNames(t, c, "/"), ","); got != "escape,index.html" {
		t.Fatalf("list: %s", got)
	}
	es, _ := c.List(ctx, "/")
	for _, e := range es {
		if e.Name == "escape" && e.TargetType != "" {
			t.Fatalf("a link out of the folder should look broken: %+v", e)
		}
	}
	for name, err := range map[string]error{
		"list": func() error { _, err := c.List(ctx, "/escape"); return err }(),
		"open": func() error { _, _, err := c.Open(ctx, "/escape/nginx.conf"); return err }(),
		"write": func() error {
			_, err := c.Write(ctx, "/escape/x.conf", strings.NewReader("x"), WriteOptions{})
			return err
		}(),
		"mkdir": c.Mkdir(ctx, "/escape/new"),
		"rm":    c.Remove(ctx, "/escape/nginx.conf"),
		"chmod": c.Chmod(ctx, "/escape/nginx.conf", 0o777, false),
		"mv":    c.Rename(ctx, "/index.html", "/escape/index.html"),
	} {
		if !errors.Is(err, ErrOutside) {
			t.Errorf("%s through a link out: %v", name, err)
		}
	}
	if got := read(t, c, "/index.html"); !strings.Contains(got, "Site v2") {
		t.Fatalf("read inside: %q", got)
	}
	if _, err := c.Write(ctx, "/new.txt", strings.NewReader("ok"), WriteOptions{Create: true}); err != nil {
		t.Fatal(err)
	}
	whole, _ := OpenContainer(ctx, dc, "nginx-proxy")
	if got := read(t, whole, "/usr/share/nginx/html/new.txt"); got != "ok" {
		t.Fatalf("written under the base: %q", got)
	}
}

func TestParseStat(t *testing.T) {
	e, name, ok := parseStat("81a0\t3\t1796362573\t1000\t1000\tUNKNOWN\tUNKNOWN\t/t/./we ird\ttab.txt")
	if !ok || name != "/t/./we ird\ttab.txt" || e.Name != "we ird\ttab.txt" || e.Owner != "1000" || e.Mode != 0o640 || e.Type != "file" || e.MTime != 1796362573000 {
		t.Fatalf("%+v %q", e, name)
	}
	if e, _, _ := parseStat("41ed\t4096\t1\t0\t0\troot\troot\t/x"); e.Type != "dir" || e.Size != 0 || e.Perm != "drwxr-xr-x" {
		t.Fatalf("dir: %+v", e)
	}
	if _, _, ok := parseStat("garbage"); ok {
		t.Fatal("garbage parsed")
	}
}

// Real Docker: DOCKLET_TEST_DOCKER=1 go test ./internal/files/ (or make test-docker).
// It uses throwaway containers named docklet-test-files*.
func TestContainerFilesOnRealDocker(t *testing.T) {
	if os.Getenv("DOCKLET_TEST_DOCKER") == "" {
		t.Skip("set DOCKLET_TEST_DOCKER=1 to run against the local Docker")
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	dc, err := docker.New(host)
	if err != nil || dc.Ping(ctx) != nil {
		t.Fatalf("docker: %v", err)
	}
	bind := filepath.Join(t.TempDir(), "app.conf")
	os.WriteFile(bind, []byte("orig\n"), 0o644)
	run := func(name string, readOnly bool, binds ...string) *Ctr {
		t.Helper()
		dc.Do(context.Background(), http.MethodDelete, "/containers/"+name, map[string][]string{"force": {"1"}}, nil, "")
		var created struct{ Id string }
		err := dc.JSON(ctx, http.MethodPost, "/containers/create", map[string][]string{"name": {name}}, map[string]any{
			"Image": "alpine:3.22", "Cmd": []string{"sleep", "600"},
			"HostConfig": map[string]any{"ReadonlyRootfs": readOnly, "Binds": binds},
		}, &created)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			dc.Do(context.Background(), http.MethodDelete, "/containers/"+created.Id, map[string][]string{"force": {"1"}}, nil, "")
		})
		if res, err := dc.Do(ctx, http.MethodPost, "/containers/"+created.Id+"/start", nil, nil, ""); err != nil {
			t.Fatal(err)
		} else {
			res.Body.Close()
		}
		c, err := OpenContainer(ctx, dc, created.Id)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := run("docklet-test-files", false, bind+":/etc/app.conf")
	ctrSuite(t, c)
	searchSuite(t, c)
	// A search stopped at its limit kills its find instead of leaving it walking.
	if r, err := c.Search(ctx, "/", SearchOptions{Query: "e", Hidden: true, MaxMatches: 1}); err != nil || !r.Stopped {
		t.Fatalf("stopped search: %+v, %v", r, err)
	}
	time.Sleep(200 * time.Millisecond)
	if ps, _, _, _ := c.run(ctx, "ps", "-o", "args"); strings.Contains("\n"+ps, "\nfind ") {
		t.Fatalf("find still running after the search stopped:\n%s", ps)
	}
	// A search whose output is closed before its process id arrives can't be killed
	// by id: the container's own watchdog ends it when its time is up.
	gone, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	c.dc.Exec(gone, c.id, docker.ExecConfig{Cmd: watchedCmd(1, "sleep", "37"), User: "0"}, func(docker.Frame) error { return errSearchDone })
	time.Sleep(2500 * time.Millisecond)
	if ps, _, _, _ := c.run(ctx, "ps", "-o", "args"); strings.Contains(ps, "sleep 37") {
		t.Fatalf("the watchdog didn't end the command:\n%s", ps)
	}
	// Searches that finished leave nothing behind once their watchdog has looked.
	if ps, _, _, _ := c.run(ctx, "ps", "-o", "args"); strings.Contains(ps, "kill -0") || strings.Count(ps, "\nsh -c t=") > 0 {
		t.Fatalf("watchdogs left behind:\n%s", ps)
	}
	if _, err := c.Write(ctx, "/etc/app.conf", strings.NewReader("new\n"), WriteOptions{}); !errors.Is(err, ErrMounted) {
		t.Fatalf("single-file bind mount: %v", err)
	}
	ro := run("docklet-test-files-ro", true)
	if _, err := ro.Write(ctx, "/etc/motd", strings.NewReader("x"), WriteOptions{}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only container: %v", err)
	}
	h, err := OpenContainerDir(ctx, dc, c.id, "vol", "/etc")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, code, _ := c.run(ctx, "ln", "-s", "/root", "/etc/escape"); code != 0 {
		t.Fatal("ln")
	}
	if _, err := h.List(ctx, "/escape"); !errors.Is(err, ErrOutside) {
		t.Fatalf("based location through a link out: %v", err)
	}
	tarSuite(t, c, false)
	ctrOwnerSuite(t, c)
	tarSuite(t, h, true)
}

func TestTarStreamsInContainers(t *testing.T) {
	dc := fakeDocker(t)
	c, err := OpenContainer(ctx, dc, "nginx-proxy")
	if err != nil {
		t.Fatal(err)
	}
	tarSuite(t, c, false)
	ctrOwnerSuite(t, c)
	b, err := OpenContainerDir(ctx, dc, "nginx-proxy", "vol", "/usr/share/nginx/html")
	if err != nil {
		t.Fatal(err)
	}
	tarSuite(t, b, true)
}

// ctrOwnerSuite: new items in containers are root's; copies keep their owner.
func ctrOwnerSuite(t *testing.T, c *Ctr) {
	t.Helper()
	c.Mkdir(ctx, "/owners")
	t.Cleanup(func() { c.Remove(ctx, "/owners") })
	in := func(name string, keep bool) Entry {
		t.Helper()
		if _, err := c.TarIn(ctx, "/owners", bytes.NewReader(mkTar(t, entry{name: name, body: "x", uid: 33})), TarInOptions{KeepOwner: keep}); err != nil {
			t.Fatal(err)
		}
		return stat(t, c, "/owners/"+name)
	}
	if e := in("upload.txt", false); e.UID != 0 || e.GID != 0 {
		t.Fatalf("upload owner: %d:%d", e.UID, e.GID)
	}
	if e := in("copy.txt", true); e.UID != 33 || e.GID != 33 {
		t.Fatalf("copy owner: %d:%d", e.UID, e.GID)
	}
}

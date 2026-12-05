package agent

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"docklet/internal/docker"
)

// filesAgent is the fake engine's agent with a host folder "files":
//
//	www/index.html   "<h1>hi</h1>\n"
//	big.log          2 KB (over the 1 KB edit limit)
//	blob.bin         binary
func filesAgent(t *testing.T) (*Agent, string) {
	t.Helper()
	a, _ := fakeAgent(t)
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "www"), 0o755)
	os.WriteFile(filepath.Join(root, "www", "index.html"), []byte("<h1>hi</h1>\n"), 0o644)
	os.WriteFile(filepath.Join(root, "big.log"), []byte(strings.Repeat("line\n", 400)), 0o644)
	os.WriteFile(filepath.Join(root, "blob.bin"), []byte{1, 0, 2}, 0o644)
	a.EnableFiles(FilesConfig{Roots: []NamedDir{{"files", root}}, MaxEdit: 1024, HelperImage: "postgres:16", StateDir: t.TempDir(), ChunkSize: 8,
		VolumesDir: t.TempDir()}) // nothing there: volumes go through helpers
	return a, root
}

func req(t *testing.T, a *Agent, method, target, body string, hdr ...string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	a.ServeHTTP(w, r)
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	return w, m
}

func TestLocationsWithoutDocker(t *testing.T) {
	dc, _ := docker.New("unix://" + filepath.Join(t.TempDir(), "gone.sock"))
	a := New(dc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	root := t.TempDir()
	a.EnableFiles(FilesConfig{Roots: []NamedDir{{"files", root}}, StateDir: t.TempDir(), VolumesDir: t.TempDir()})
	w := call(t, a, "GET", "/fs/locations", "")
	var l Locations
	json.Unmarshal(w.Body.Bytes(), &l)
	if w.Code != 200 || len(l.Folders) != 1 || l.Folders[0].Path != root || l.Docker == "" || len(l.Volumes)+len(l.Containers) != 0 {
		t.Fatalf("host folders should still list when Docker is unreachable: %d %s", w.Code, w.Body)
	}
}

func TestLocations(t *testing.T) {
	a, root := filesAgent(t)
	w := call(t, a, "GET", "/fs/locations", "")
	var l Locations
	json.Unmarshal(w.Body.Bytes(), &l)
	if len(l.Folders) != 1 || l.Folders[0].T != "host:files" || l.Folders[0].Path != root || l.Folders[0].Total == 0 {
		t.Fatalf("folders: %+v", l.Folders)
	}
	var vols []string
	for _, v := range l.Volumes {
		vols = append(vols, v.Name)
		if v.Size != -1 {
			t.Fatalf("sizes are unknown before disk usage runs: %+v", v)
		}
	}
	if !strings.Contains(strings.Join(vols, ","), "pg_data") {
		t.Fatalf("volumes: %v", vols)
	}
	inUse := map[string]bool{}
	for _, v := range l.Volumes {
		inUse[v.Name] = v.InUse
	}
	if !inUse["pg_data"] || inUse["old_cache"] {
		t.Fatalf("in use: %v", inUse)
	}

	// Calculated disk usage gives unused volumes their size; the others stay
	// unknown rather than showing 0.
	a.usageMu.Lock()
	a.usage = &DiskUsage{At: 1, Volumes: DUGroup{Items: []DUItem{{ID: "old_cache", Name: "old_cache", Size: 4096}}}}
	a.usageMu.Unlock()
	w = call(t, a, "GET", "/fs/locations", "")
	l = Locations{}
	json.Unmarshal(w.Body.Bytes(), &l)
	for _, v := range l.Volumes {
		if want := map[bool]int64{true: 4096, false: -1}[v.Name == "old_cache"]; v.Size != want {
			t.Fatalf("%s: size %d, want %d", v.Name, v.Size, want)
		}
	}
	byName := map[string]ContainerLocation{}
	for _, c := range l.Containers {
		byName[c.Name] = c
	}
	if c := byName["nginx-proxy"]; c.Browsable == nil || !*c.Browsable {
		t.Fatalf("nginx-proxy: %+v", c)
	}
	if _, ok := byName["backup-job"]; ok {
		t.Fatal("stopped containers aren't locations")
	}
}

func TestBrowseReadAndSave(t *testing.T) {
	a, root := filesAgent(t)
	w, m := req(t, a, "GET", "/fs/list?t=host:files&path=/", "")
	if w.Code != 200 || m["real"] != root {
		t.Fatalf("list: %d %v", w.Code, m)
	}
	var l Listing
	json.Unmarshal(w.Body.Bytes(), &l)
	if len(l.Entries) != 3 || l.Entries[0].Name != "big.log" || l.Entries[2].Name != "www" {
		t.Fatalf("entries are sorted by name: %+v", l.Entries)
	}
	for target, code := range map[string]string{
		"/fs/list?t=host:files&path=/../etc": "not_found", // cleaned to /etc inside the location
		"/fs/list?t=host:files&path=www":     "invalid",
		"/fs/list?t=host:nope&path=/":        "no_location",
		"/fs/list?t=weird&path=/":            "bad_location",
		"/fs/list?t=host:files&path=/nope":   "not_found",
		"/fs/list?t=vol:nope&path=/":         "no_location",
	} {
		if _, m := req(t, a, "GET", target, ""); m["code"] != code {
			t.Errorf("%s: %v", target, m)
		}
	}

	// Read, then save with the version read.
	w, m = req(t, a, "GET", "/fs/read?t=host:files&path=/www/index.html", "")
	if w.Code != 200 || m["text"] != "<h1>hi</h1>\n" || m["eol"] != "LF" {
		t.Fatalf("read: %d %v", w.Code, m)
	}
	version := m["version"].(string)
	if w, _ := req(t, a, "PUT", "/fs/write?t=host:files&path=/www/index.html", `{"text":"x"}`); w.Code != 428 {
		t.Fatalf("save without a version: %d", w.Code)
	}
	w, m = req(t, a, "PUT", "/fs/write?t=host:files&path=/www/index.html", `{"text":"<h1>bye</h1>\n","eol":"CRLF"}`, "If-Match", `"`+version+`"`)
	if w.Code != 200 || m["version"] == version {
		t.Fatalf("save: %d %v", w.Code, m)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "www", "index.html")); string(b) != "<h1>bye</h1>\r\n" {
		t.Fatalf("saved: %q", b)
	}
	// The old version now conflicts, and says what the current one is.
	w, m = req(t, a, "PUT", "/fs/write?t=host:files&path=/www/index.html", `{"text":"lost"}`, "If-Match", version)
	if w.Code != 409 || m["code"] != "conflict" || m["version"] == "" || m["version"] == version {
		t.Fatalf("conflict: %d %v", w.Code, m)
	}

	if w, m := req(t, a, "GET", "/fs/read?t=host:files&path=/big.log", ""); w.Code != 413 || m["code"] != "too_large" || m["entry"] == nil || m["limit"] != 1024.0 {
		t.Fatalf("too large: %d %v", w.Code, m)
	}
	// The browser's limit (Settings · General) wins, up to the 50 MB cap.
	if w, m := req(t, a, "GET", "/fs/read?t=host:files&path=/big.log&max=4096", ""); w.Code != 200 || m["text"] == nil {
		t.Fatalf("under a larger limit: %d %v", w.Code, m)
	}
	if w, m := req(t, a, "GET", "/fs/read?t=host:files&path=/big.log&max=100", ""); w.Code != 413 || m["limit"] != 100.0 || m["error"] != "big.log is larger than the editor's limit of 100 bytes." {
		t.Fatalf("under a smaller limit: %d %v", w.Code, m)
	}
	if w, m := req(t, a, "GET", "/fs/read?t=host:files&path=/big.log&max=999999999999", ""); w.Code != 200 {
		t.Fatalf("a limit past the cap: %d %v", w.Code, m)
	}
	if a.editCeiling() != EditCap {
		t.Fatalf("ceiling %d", a.editCeiling())
	}
	if w, m := req(t, a, "GET", "/fs/read?t=host:files&path=/big.log&tail=3", ""); w.Code != 200 || m["text"] != "line\nline\nline\n" || m["tail"] != true {
		t.Fatalf("tail: %d %v", w.Code, m)
	}
	if w, m := req(t, a, "GET", "/fs/read?t=host:files&path=/blob.bin", ""); w.Code != 415 || m["code"] != "binary" {
		t.Fatalf("binary: %d %v", w.Code, m)
	}
	if w, _ := req(t, a, "GET", "/fs/read?t=host:files&path=/blob.bin&force=1", ""); w.Code != 200 {
		t.Fatalf("binary, forced: %d", w.Code)
	}
}

func TestSingleOperations(t *testing.T) {
	a, root := filesAgent(t)
	if w, m := req(t, a, "POST", "/fs/mkdir?t=host:files&path=/www/new", ""); w.Code != 201 || m["type"] != "dir" {
		t.Fatalf("mkdir: %d %v", w.Code, m)
	}
	if w, m := req(t, a, "POST", "/fs/newfile?t=host:files&path=/www/new/a.txt", ""); w.Code != 201 || m["size"] != 0.0 {
		t.Fatalf("newfile: %d %v", w.Code, m)
	}
	if _, m := req(t, a, "POST", "/fs/newfile?t=host:files&path=/www/new/a.txt", ""); m["code"] != "exists" {
		t.Fatalf("newfile again: %v", m)
	}
	if _, m := req(t, a, "POST", "/fs/rename?t=host:files&path=/www/new/a.txt&name=../b.txt", ""); m["code"] != "invalid" {
		t.Fatalf("rename to a path: %v", m)
	}
	if w, m := req(t, a, "POST", "/fs/rename?t=host:files&path=/www/new/a.txt&name=b.txt", ""); w.Code != 201 || m["name"] != "b.txt" {
		t.Fatalf("rename: %d %v", w.Code, m)
	}
	if _, m := req(t, a, "POST", "/fs/rename?t=host:files&path=/&name=x", ""); m["code"] != "root" {
		t.Fatalf("rename the root: %v", m)
	}
	if w, m := req(t, a, "POST", "/fs/chmod?t=host:files&path=/www&mode=0700&recursive=1", ""); w.Code != 200 || m["perm"] != "drwx------" {
		t.Fatalf("chmod: %d %v", w.Code, m)
	}
	// Inside: folders get the mode; files without Run don't gain it.
	for p, want := range map[string]os.FileMode{"www/new": 0o700, "www/new/b.txt": 0o600} {
		if fi, _ := os.Stat(filepath.Join(root, p)); fi.Mode().Perm() != want {
			t.Fatalf("recursive chmod %s: %v", p, fi.Mode())
		}
	}
	if _, m := req(t, a, "POST", "/fs/chmod?t=host:files&path=/www&mode=999", ""); m["code"] != "bad_mode" {
		t.Fatalf("bad mode: %v", m)
	}
	if _, m := req(t, a, "POST", "/fs/chmod?t=host:files&path=/www&uid=bob", ""); m["code"] != "bad_owner" {
		t.Fatalf("bad owner: %v", m)
	}
	w, m := req(t, a, "GET", "/fs/stat?t=host:files&path=/www&deep=1", "")
	deep, _ := m["deep"].(map[string]any)
	if w.Code != 200 || deep["files"] != 2.0 || deep["dirs"] != 1.0 || deep["bytes"] != 12.0 {
		t.Fatalf("deep stat: %d %v", w.Code, m)
	}
}

func TestContainerFilesThroughTheAgent(t *testing.T) {
	a, _ := filesAgent(t)
	w, m := req(t, a, "GET", "/fs/read?t=ctr:nginx-proxy&path=/etc/nginx/conf.d/default.conf", "")
	if w.Code != 200 || !strings.Contains(m["text"].(string), "site.example.com") {
		t.Fatalf("read: %d %v", w.Code, m)
	}
	if _, m := req(t, a, "GET", "/fs/list?t=ctr:backup-job&path=/", ""); m["code"] != "not_running" {
		t.Fatalf("stopped: %v", m)
	}
	if w, m := req(t, a, "GET", "/fs/list?t=ctr:nginx-proxy&path=/", ""); w.Code != 200 || m["real"] != "/" {
		t.Fatalf("container real path: %v", m)
	}
}

func TestVolumesThroughHelpers(t *testing.T) {
	a, _ := filesAgent(t)
	ctx := context.Background()
	// postgres mounts pg_data; reading it first seeds the shared volume tree.
	if w, _ := req(t, a, "GET", "/fs/list?t=ctr:postgres&path=/var/lib/postgresql/data", ""); w.Code != 200 {
		t.Fatalf("postgres: %d", w.Code)
	}
	w, m := req(t, a, "GET", "/fs/list?t=vol:pg_data&path=/", "")
	if w.Code != 200 || m["real"] != "/var/lib/docker/volumes/pg_data/_data" || !strings.Contains(w.Body.String(), "PG_VERSION") {
		t.Fatalf("volume through a helper: %d %s", w.Code, w.Body)
	}
	helpers := func() []string {
		list, _ := a.dc.Containers(ctx, true)
		var ids []string
		for _, c := range list {
			if c.Labels[HelperLabel] == "true" {
				ids = append(ids, c.ID)
				if c.Labels[helperVolumeLabel] != "pg_data" || c.Names[0] != "/docklet-helper-pg_data" {
					t.Fatalf("helper: %+v", c)
				}
			}
		}
		return ids
	}
	first := helpers()
	if len(first) != 1 {
		t.Fatalf("helpers: %v", first)
	}
	// Writes land in the volume, which the app's container sees.
	req(t, a, "POST", "/fs/newfile?t=vol:pg_data&path=/hello.txt", "")
	if w, _ := req(t, a, "GET", "/fs/stat?t=ctr:postgres&path=/var/lib/postgresql/data/hello.txt", ""); w.Code != 200 {
		t.Fatalf("written through the helper: %d", w.Code)
	}
	if ids := helpers(); len(ids) != 1 || ids[0] != first[0] {
		t.Fatalf("the helper is reused: %v %v", first, ids)
	}
	// Hidden from the Containers page and the Locations panel.
	cs, _ := a.Containers(ctx)
	for _, c := range cs {
		if strings.HasPrefix(c.Name, "docklet-helper") {
			t.Fatal("helper listed on the Containers page")
		}
	}
	if w := call(t, a, "GET", "/fs/locations", ""); strings.Contains(w.Body.String(), "docklet-helper") {
		t.Fatal("helper listed in Locations")
	}
	// Kept while recently used, removed once idle.
	a.fs.helpers.reap(ctx, false)
	if len(helpers()) != 1 {
		t.Fatal("reaped while fresh")
	}
	a.fs.helpers.now = func() time.Time { return time.Now().Add(11 * time.Minute) }
	a.fs.helpers.reap(ctx, false)
	if len(helpers()) != 0 {
		t.Fatal("idle helper kept")
	}
	// A helper left from an earlier run is removed too.
	a.fs.helpers.now = time.Now
	req(t, a, "GET", "/fs/list?t=vol:pg_data&path=/", "")
	a.fs.helpers.byVol = map[string]*helper{}
	a.fs.helpers.reap(ctx, false)
	if len(helpers()) != 0 {
		t.Fatal("stray helper kept")
	}
}

func TestHelperImageMissing(t *testing.T) {
	a, _ := filesAgent(t)
	a.fs.helpers.fallback = "nope:1"
	w, m := req(t, a, "GET", "/fs/list?t=vol:pg_data&path=/", "")
	if w.Code != http.StatusServiceUnavailable || m["code"] != "no_helper_image" || !strings.Contains(m["error"].(string), "nope:1") {
		t.Fatalf("%d %v", w.Code, m)
	}
}

func TestVolumesReachedDirectly(t *testing.T) {
	a, _ := filesAgent(t)
	vd := t.TempDir()
	os.MkdirAll(filepath.Join(vd, "pg_data", "_data"), 0o755)
	os.WriteFile(filepath.Join(vd, "pg_data", "_data", "direct.txt"), []byte("d"), 0o644)
	a.fs.cfg.VolumesDir = vd
	w, m := req(t, a, "GET", "/fs/list?t=vol:pg_data&path=/", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "direct.txt") || m["real"] != "/var/lib/docker/volumes/pg_data/_data" {
		t.Fatalf("direct: %d %s", w.Code, w.Body)
	}
	list, _ := a.dc.Containers(context.Background(), true)
	for _, c := range list {
		if c.Labels[HelperLabel] == "true" {
			t.Fatal("a helper was started for a reachable volume")
		}
	}
}

// A helper doesn't make a volume look used, and doesn't stop it being removed.
func TestHelpersStayOutOfTheWay(t *testing.T) {
	a, _ := filesAgent(t)
	ctx := context.Background()
	if w, _ := req(t, a, "GET", "/fs/list?t=vol:old_cache&path=/", ""); w.Code != 200 {
		t.Fatalf("browse: %d", w.Code)
	}
	all, _ := a.dc.Containers(ctx, true)
	if len(helperRefs(all)) != 1 {
		t.Fatal("no helper started")
	}
	// The Volumes and Networks pages read the passthrough's list.
	w := call(t, a, "GET", "/docker/containers/json?all=1", "")
	var list []struct{ Names []string }
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) == 0 {
		t.Fatalf("list: %v %s", err, w.Body)
	}
	for _, c := range list {
		if strings.HasPrefix(c.Names[0], "/docklet-helper") {
			t.Fatalf("helper in the containers list: %v", c.Names)
		}
	}
	// Disk usage still offers it as unused.
	u, err := a.calcDiskUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range u.Volumes.Items {
		found = found || it.Name == "old_cache"
	}
	if !found {
		t.Fatalf("old_cache not offered as unused: %+v", u.Volumes.Items)
	}
	// Removing it takes the helper away first.
	if w, m := req(t, a, "DELETE", "/docker/volumes/old_cache", ""); w.Code != http.StatusNoContent {
		t.Fatalf("remove: %d %v", w.Code, m)
	}
	all, _ = a.dc.Containers(ctx, true)
	if len(helperRefs(all)) != 0 {
		t.Fatal("helper left behind")
	}
}

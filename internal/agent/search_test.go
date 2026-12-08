package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"docklet/internal/files"
)

func matchList(t *testing.T, body []byte) (string, bool) {
	t.Helper()
	var res struct {
		Matches []struct{ T, Path string }
		Stopped bool
	}
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	var out []string
	for _, m := range res.Matches {
		out = append(out, strings.TrimPrefix(m.T+" ", " ")+m.Path)
	}
	sort.Strings(out)
	return strings.Join(out, ", "), res.Stopped
}

func TestFolderSearch(t *testing.T) {
	a, _ := filesAgent(t)
	w := call(t, a, "GET", "/fs/search?t=host:files&path=/www&q=INDEX", "")
	if got, stopped := matchList(t, w.Body.Bytes()); w.Code != 200 || got != "/www/index.html" || stopped {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := call(t, a, "GET", "/fs/search?t=host:files&path=/&q=", ""); w.Code != 400 {
		t.Fatalf("an empty query: %d %s", w.Code, w.Body)
	}
}

func TestFolderSearchInContainers(t *testing.T) {
	a, _ := filesAgent(t)
	w := call(t, a, "GET", "/fs/search?t=ctr:nginx-proxy&path=/etc&q=default.conf", "")
	if got, _ := matchList(t, w.Body.Bytes()); w.Code != 200 || got != "/etc/nginx/conf.d/default.conf" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	call(t, a, "POST", "/docker/containers/imgproxy/start", "")
	if w := call(t, a, "GET", "/fs/search?t=ctr:imgproxy&path=/&q=x", ""); w.Code != 422 || !strings.Contains(w.Body.String(), "no_tools") {
		t.Fatalf("a container without find: %d %s", w.Code, w.Body)
	}
}

func TestFolderSearchStopsAt500(t *testing.T) {
	a, root := filesAgent(t)
	os.MkdirAll(filepath.Join(root, "many"), 0o755)
	for i := range 501 {
		os.WriteFile(filepath.Join(root, "many", fmt.Sprintf("n%03d.txt", i)), nil, 0o644)
	}
	w := call(t, a, "GET", "/fs/search?t=host:files&path=/many&q=n", "")
	if got, stopped := matchList(t, w.Body.Bytes()); strings.Count(got, ",") != 499 || !stopped {
		t.Fatalf("%d: %d matches, stopped %v", w.Code, strings.Count(got, ",")+1, stopped)
	}
}

// The header's search: every host folder and every volume this process can reach.
func TestHostWideFind(t *testing.T) {
	a, root := filesAgent(t)
	// The volumes folder sits inside the host folder: its files are found once, as the volume's.
	vd := filepath.Join(root, "docker", "volumes")
	os.MkdirAll(filepath.Join(vd, "pg_data", "_data"), 0o755)
	os.WriteFile(filepath.Join(vd, "pg_data", "_data", "index.bak"), nil, 0o644)
	a.fs.cfg.VolumesDir = vd
	w := call(t, a, "GET", "/fs/find?q=index", "")
	if got, stopped := matchList(t, w.Body.Bytes()); w.Code != 200 || got != "host:files /www/index.html, vol:pg_data /index.bak" || stopped {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// Volumes reached only through helper containers aren't searched.
	list, _ := a.dc.Containers(t.Context(), true)
	for _, c := range list {
		if c.Labels[HelperLabel] == "true" {
			t.Fatal("a search started a helper")
		}
	}
}

func TestHostWideFindStopsAt50(t *testing.T) {
	a, root := filesAgent(t)
	for i := range 51 {
		os.WriteFile(filepath.Join(root, fmt.Sprintf("n%02d.txt", i)), nil, 0o644)
	}
	w := call(t, a, "GET", "/fs/find?q=n", "")
	if got, stopped := matchList(t, w.Body.Bytes()); strings.Count(got, ",") != 49 || !stopped {
		t.Fatalf("%d: %s, stopped %v", w.Code, got, stopped)
	}
}

var _ files.Searcher = (*files.Ctr)(nil)

// A host folder at / still leaves Docker's volumes folder to the volumes.
func TestHostFolderAtRootSkipsTheVolumesFolder(t *testing.T) {
	a, _ := filesAgent(t)
	a.fs.cfg.Roots = []NamedDir{{"root", "/"}}
	a.fs.cfg.VolumesDir = "/var/lib/docker/volumes"
	for _, p := range a.searchPlaces(t.Context()) {
		if p.t == "host:root" && strings.Join(p.skip, ",") != "/var/lib/docker/volumes" {
			t.Fatalf("skip = %v", p.skip)
		}
	}
}

// Using up the match budget exactly is a finished search, not a stopped one.
func TestHostWideFindAtExactlyTheBudget(t *testing.T) {
	a, root := filesAgent(t)
	for i := range 50 {
		os.WriteFile(filepath.Join(root, fmt.Sprintf("zq%02d.txt", i)), nil, 0o644)
	}
	a.fs.cfg.Roots = append(a.fs.cfg.Roots, NamedDir{"other", t.TempDir()})
	if _, stopped := matchList(t, call(t, a, "GET", "/fs/find?q=zq", "").Body.Bytes()); stopped {
		t.Fatal("50 matches and nothing else reported as stopped early")
	}
	os.WriteFile(filepath.Join(a.fs.cfg.Roots[1].Path, "zq99.txt"), nil, 0o644)
	if _, stopped := matchList(t, call(t, a, "GET", "/fs/find?q=zq", "").Body.Bytes()); !stopped {
		t.Fatal("a 51st match in the next folder should stop it")
	}
}

// With contents=1, Global search finds text inside files in host folders and
// volumes, and says it looked.
func TestHostWideFindInsideFiles(t *testing.T) {
	a, root := filesAgent(t)
	vd := filepath.Join(root, "docker", "volumes")
	os.MkdirAll(filepath.Join(vd, "pg_data", "_data"), 0o755)
	os.WriteFile(filepath.Join(vd, "pg_data", "_data", "pg_hba.conf"), []byte("# hi there\nlocal all all trust\n"), 0o644)
	os.WriteFile(filepath.Join(root, ".env"), []byte("HI=1\n"), 0o644)
	a.fs.cfg.VolumesDir = vd
	var res HostFind
	body := call(t, a, "GET", "/fs/find?q=hi&contents=1", "").Body.Bytes()
	if err := json.Unmarshal(body, &res); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range res.Matches {
		got[m.T+" "+m.Path] = m.By + fmt.Sprint(m.Lines)
	}
	want := map[string]string{
		"host:files /www/index.html": "contents[{1 <h1>hi</h1>}]",
		"vol:pg_data /pg_hba.conf":   "contents[{1 # hi there}]",
	}
	if fmt.Sprint(got) != fmt.Sprint(want) || !res.Contents || res.Stopped {
		t.Fatalf("got %v (contents %v, stopped %v), want %v: %s", got, res.Contents, res.Stopped, want, body)
	}
	// hidden=1 looks in dot files too.
	if got, _ := matchList(t, call(t, a, "GET", "/fs/find?q=hi&contents=1&hidden=1", "").Body.Bytes()); !strings.Contains(got, "host:files /.env") {
		t.Fatalf("hidden: %s", got)
	}
	// Names only says nothing about contents.
	if body := call(t, a, "GET", "/fs/find?q=hi", "").Body.String(); strings.Contains(body, `"contents"`) || strings.Contains(body, "index.html") {
		t.Fatalf("names only: %s", body)
	}
}

func TestHostWideFindSaysWhyItStopped(t *testing.T) {
	a, root := filesAgent(t)
	for i := range 51 {
		os.WriteFile(filepath.Join(root, fmt.Sprintf("n%02d.txt", i)), nil, 0o644)
	}
	var res HostFind
	json.Unmarshal(call(t, a, "GET", "/fs/find?q=n", "").Body.Bytes(), &res)
	if !res.Stopped || res.StoppedBy != "matches" {
		t.Fatalf("stopped %v by %q", res.Stopped, res.StoppedBy)
	}
}

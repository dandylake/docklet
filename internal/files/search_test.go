package files

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// fakeTree is a location described as "dir/" and "file" paths, listed through a ListFunc.
type fakeTree struct {
	entries map[string][]Entry
	listed  []string
}

func newFakeTree(paths ...string) *fakeTree {
	ft := &fakeTree{entries: map[string][]Entry{"/": nil}}
	for _, p := range paths {
		typ := "file"
		if strings.HasSuffix(p, "/") {
			typ, p = "dir", strings.TrimSuffix(p, "/")
		}
		if strings.Contains(p, "->") {
			typ = "link"
			p = strings.TrimSpace(strings.Split(p, "->")[0])
		}
		p = "/" + strings.TrimPrefix(p, "/")
		dir := path.Dir(p)
		ft.entries[dir] = append(ft.entries[dir], Entry{Name: path.Base(p), Type: typ, TargetType: map[bool]string{true: "dir"}[typ == "link"]})
		if typ == "dir" {
			if _, ok := ft.entries[p]; !ok {
				ft.entries[p] = nil
			}
		}
	}
	return ft
}

func (ft *fakeTree) List(_ context.Context, dir string) ([]Entry, error) {
	ft.listed = append(ft.listed, dir)
	return ft.entries[dir], nil
}

func search(t *testing.T, list ListFunc, dir string, o SearchOptions) SearchResult {
	t.Helper()
	r, err := Search(ctx, list, dir, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func matchPaths(r SearchResult) string {
	var out []string
	for _, m := range r.Matches {
		out = append(out, m.Path)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func TestSearchMatchesNamesIgnoringCase(t *testing.T) {
	ft := newFakeTree("stacks/", "stacks/web/", "stacks/web/Compose.yaml", "stacks/media/", "stacks/media/compose.yml", "stacks/notes.txt")
	r := search(t, ft.List, "/", SearchOptions{Query: "COMPOSE"})
	if got, want := matchPaths(r), "/stacks/media/compose.yml /stacks/web/Compose.yaml"; got != want {
		t.Fatalf("matches = %q, want %q", got, want)
	}
	if r.Stopped {
		t.Fatal("a finished walk reported stopped early")
	}
}

func TestSearchMatchesLinksButNeverFollowsThem(t *testing.T) {
	ft := newFakeTree("www/", "www/site.conf", "site-link -> www")
	r := search(t, ft.List, "/", SearchOptions{Query: "site"})
	if got, want := matchPaths(r), "/site-link /www/site.conf"; got != want {
		t.Fatalf("matches = %q, want %q", got, want)
	}
	for _, d := range ft.listed {
		if d == "/site-link" {
			t.Fatal("the walk followed a link")
		}
	}
}

func TestSearchSkipsHiddenNamesUnlessAskedFor(t *testing.T) {
	ft := newFakeTree(".git/", ".git/config", ".env", "app/", "app/config.env", "app/.cache/", "app/.cache/env.bin")
	cases := []struct {
		name string
		o    SearchOptions
		want string
	}{
		{"hidden names are neither matched nor entered", SearchOptions{Query: "env"}, "/app/config.env"},
		{"a query starting with a dot includes them", SearchOptions{Query: ".env"}, "/.env /app/config.env"},
		{"Hidden includes them", SearchOptions{Query: "env", Hidden: true}, "/.env /app/.cache/env.bin /app/config.env"},
		{"Hidden enters hidden folders", SearchOptions{Query: "config", Hidden: true}, "/.git/config /app/config.env"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := matchPaths(search(t, ft.List, "/", c.o)); got != c.want {
				t.Fatalf("matches = %q, want %q", got, c.want)
			}
		})
	}
}

func TestSearchNeverEntersSkippedFolders(t *testing.T) {
	ft := newFakeTree("lib/", "lib/docker/", "lib/docker/volumes/", "lib/docker/volumes/pg/", "lib/docker/volumes/pg/pg.conf", "lib/pg.txt")
	r := search(t, ft.List, "/", SearchOptions{Query: "pg", Skip: []string{"/lib/docker/volumes"}})
	if got, want := matchPaths(r), "/lib/pg.txt"; got != want {
		t.Fatalf("matches = %q, want %q", got, want)
	}
}

func TestSearchStopsEarlyAtItsLimits(t *testing.T) {
	ft := newFakeTree("a/", "a/log1", "a/log2", "b/", "b/log3", "c/", "c/notes")
	t.Run("matches: exactly the limit is a finished search", func(t *testing.T) {
		r := search(t, ft.List, "/", SearchOptions{Query: "log", MaxMatches: 3})
		if len(r.Matches) != 3 || r.Stopped {
			t.Fatalf("got %d matches, stopped %v; want 3, false", len(r.Matches), r.Stopped)
		}
	})
	t.Run("matches: one more than the limit stops it", func(t *testing.T) {
		r := search(t, ft.List, "/", SearchOptions{Query: "log", MaxMatches: 2})
		if len(r.Matches) != 2 || !r.Stopped {
			t.Fatalf("got %d matches, stopped %v; want 2, true", len(r.Matches), r.Stopped)
		}
	})
	t.Run("entries walked", func(t *testing.T) {
		r := search(t, ft.List, "/", SearchOptions{Query: "notes", MaxEntries: 4})
		if len(r.Matches) != 0 || !r.Stopped {
			t.Fatalf("got %v, stopped %v; want nothing, true", matchPaths(r), r.Stopped)
		}
	})
	t.Run("the context ends", func(t *testing.T) {
		c, cancel := context.WithCancel(ctx)
		n := 0
		list := func(ctx context.Context, dir string) ([]Entry, error) {
			if n++; n == 2 {
				cancel()
			}
			return ft.List(ctx, dir)
		}
		r, _ := Search(c, list, "/", SearchOptions{Query: "log"})
		if !r.Stopped || n != 2 {
			t.Fatalf("stopped %v after %d listings; want stopped after 2", r.Stopped, n)
		}
	})
}

// searchSuite checks a container's own search from an empty /search folder. It runs
// on the fake engine and, with DOCKLET_TEST_DOCKER=1, on real Docker.
func searchSuite(t *testing.T, c *Ctr) {
	t.Helper()
	for _, d := range []string{"/search", "/search/sub", "/search/.hidden"} {
		if err := c.Mkdir(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"/search/Alpha.txt", "/search/sub/alpha.log", "/search/.hidden/alpha", "/search/.alpha", "/search/a*b.txt"} {
		if _, err := c.Write(ctx, f, strings.NewReader("12345"), WriteOptions{Create: true}); err != nil {
			t.Fatal(err)
		}
	}
	var s Searcher = c
	// The watchdog left behind in the container doesn't hold the search open.
	began := time.Now()
	if _, err := s.Search(ctx, "/search", SearchOptions{Query: "alpha"}); err != nil || time.Since(began) > 5*time.Second {
		t.Fatalf("search took %v: %v", time.Since(began), err)
	}
	cases := []struct {
		name string
		o    SearchOptions
		want string
	}{
		{"names, case ignored", SearchOptions{Query: "ALPHA"}, "/search/Alpha.txt /search/sub/alpha.log"},
		{"a dot query includes hidden names", SearchOptions{Query: ".alpha"}, "/search/.alpha"},
		{"Hidden includes them all", SearchOptions{Query: "alpha", Hidden: true}, "/search/.alpha /search/.hidden/alpha /search/Alpha.txt /search/sub/alpha.log"},
		{"pattern characters are plain text", SearchOptions{Query: "*"}, "/search/a*b.txt"},
	}
	for _, tc := range cases {
		r, err := s.Search(ctx, "/search", tc.o)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := matchPaths(r); got != tc.want || r.Stopped {
			t.Errorf("%s: matches %q (stopped %v), want %q", tc.name, got, r.Stopped, tc.want)
		}
		for _, m := range r.Matches {
			if m.Type != "file" || m.Size != 5 || m.MTime == 0 {
				t.Errorf("%s: %+v should be a 5-byte file with a time", tc.name, m)
			}
		}
	}
	r, err := s.Search(ctx, "/search", SearchOptions{Query: "alpha", MaxMatches: 1})
	if err != nil || len(r.Matches) != 1 || !r.Stopped {
		t.Fatalf("over the match limit: %+v, %v; want 1 match, stopped", r, err)
	}
	r, err = s.Search(ctx, "/search", SearchOptions{Query: "sub"})
	if err != nil || matchPaths(r) != "/search/sub" || r.Matches[0].Type != "dir" {
		t.Fatalf("folders match too: %+v, %v", r, err)
	}
	// From the container's root, the kernel's folders are left out. The fake engine
	// has no /proc: give it one.
	if c.Mkdir(ctx, "/proc") == nil {
		c.Write(ctx, "/proc/uevent", strings.NewReader("x"), WriteOptions{Create: true})
	}
	if r, err := s.Search(ctx, "/", SearchOptions{Query: "uevent"}); err != nil || len(r.Matches) != 0 {
		t.Fatalf("searched /proc, /sys or /dev: %v, %v", matchPaths(r), err)
	}
	based, err := OpenContainerDir(ctx, c.dc, c.id, "vol", "/search")
	if err != nil {
		t.Fatal(err)
	}
	if r, err := based.Search(ctx, "/", SearchOptions{Query: "alpha"}); err != nil || matchPaths(r) != "/Alpha.txt /sub/alpha.log" {
		t.Fatalf("paths in a based location: %+v, %v", r, err)
	}
}

func TestContainerSearchOnTheFakeEngine(t *testing.T) {
	dc := fakeDocker(t)
	c, err := OpenContainer(ctx, dc, "nginx-proxy")
	if err != nil {
		t.Fatal(err)
	}
	searchSuite(t, c)
}

func TestContainerSearchNeedsTools(t *testing.T) {
	dc := fakeDocker(t)
	res, err := dc.Do(ctx, "POST", "/containers/imgproxy/start", nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	c, err := OpenContainer(ctx, dc, "imgproxy")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Search(ctx, "/", SearchOptions{Query: "x"}); !errors.Is(err, ErrNoTools) {
		t.Fatalf("no shell or find: %v", err)
	}
}

func TestSearchFailsWhenItsFolderCantBeListed(t *testing.T) {
	h, _, _ := tree(t)
	if _, err := Search(ctx, h.List, "/nope", SearchOptions{Query: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing folder: %v", err)
	}
	r, err := Search(ctx, h.List, "/", SearchOptions{Query: "zzz"})
	if err != nil || r.Walked < 6 {
		t.Fatalf("walked %d entries (%v); want every entry in the tree counted", r.Walked, err)
	}
}

func TestSearchThatTimesOutOnItsFirstFolderStops(t *testing.T) {
	c, cancel := context.WithCancel(ctx)
	list := func(ctx context.Context, dir string) ([]Entry, error) {
		cancel()
		return nil, ctx.Err()
	}
	r, err := Search(c, list, "/", SearchOptions{Query: "x"})
	if err != nil || !r.Stopped {
		t.Fatalf("got %+v, %v; want stopped, no error", r, err)
	}
}

// contentsTree is a host folder with text, binary, large and linked files to search inside.
func contentsTree(t *testing.T) (*Host, string) {
	t.Helper()
	root := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("stacks/cloud/compose.yaml", "services:\n  postgres:\n    image: Postgres:16\r\n  web:\n    image: nginx\n      - POSTGRES_HOST=postgres\n      - PG=postgres\n")
	write("stacks/media/config.yaml", "dsn: x\n")
	write("stacks/postgres.env", "PASSWORD=x\n")
	write("dump.bin", "postgres\x00\x01")
	write("big.sql", strings.Repeat("-- postgres\n", 100))
	write(".hidden/notes", "postgres\n")
	if err := os.Symlink("stacks/cloud/compose.yaml", filepath.Join(root, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	h, err := OpenHost("host", root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	return h, root
}

func TestSearchInsideFiles(t *testing.T) {
	h, _ := contentsTree(t)
	o := SearchOptions{Query: "POSTGRES", Contents: true, Open: h.Open, MaxFileSize: 1000}
	r := search(t, h.List, "/", o)
	// The name match isn't read; binary files, files over the size limit, links and
	// hidden files aren't searched inside.
	if got, want := matchPaths(r), "/stacks/cloud/compose.yaml /stacks/postgres.env"; got != want {
		t.Fatalf("matches = %q, want %q", got, want)
	}
	for _, m := range r.Matches {
		switch m.Path {
		case "/stacks/postgres.env":
			if m.By != "name" || m.Lines != nil {
				t.Errorf("a name match: %+v", m)
			}
		case "/stacks/cloud/compose.yaml":
			want := []Line{{2, "  postgres:"}, {3, "    image: Postgres:16"}, {6, "      - POSTGRES_HOST=postgres"}}
			if m.By != "contents" || fmt.Sprint(m.Lines) != fmt.Sprint(want) {
				t.Errorf("a contents match: %+v, want the first three lines %v", m, want)
			}
		}
	}
	if r.Read == 0 || r.Read > 200 {
		t.Errorf("read %d bytes; want only the small text files", r.Read)
	}
	if got := matchPaths(search(t, h.List, "/", SearchOptions{Query: "postgres", Contents: true, Open: h.Open, Hidden: true, MaxFileSize: 2000})); !strings.Contains(got, "/.hidden/notes") || !strings.Contains(got, "/big.sql") {
		t.Fatalf("with Hidden and a larger limit: %q", got)
	}
	if got := matchPaths(search(t, h.List, "/", SearchOptions{Query: "postgres", Open: h.Open})); got != "/stacks/postgres.env" {
		t.Fatalf("without Contents, names only: %q", got)
	}
}

func TestSearchInsideFilesStopsAtItsByteBudget(t *testing.T) {
	h, _ := contentsTree(t)
	r := search(t, h.List, "/", SearchOptions{Query: "nothing-here", Contents: true, Open: h.Open, MaxBytes: 20})
	if !r.Stopped || r.StoppedBy != StoppedByBytes || r.Read > 20 {
		t.Fatalf("stopped %v by %q after %d bytes; want stopped by bytes, at most 20", r.Stopped, r.StoppedBy, r.Read)
	}
	r = search(t, h.List, "/", SearchOptions{Query: "postgres", Contents: true, Open: h.Open, MaxMatches: 1})
	if !r.Stopped || r.StoppedBy != StoppedByMatches {
		t.Fatalf("over the match limit: stopped %v by %q", r.Stopped, r.StoppedBy)
	}
}

func TestExcerptCutsLongLinesAroundTheMatch(t *testing.T) {
	line := strings.Repeat("é", 200) + "postgres" + strings.Repeat("x", 300)
	got := excerpt(line, strings.Index(line, "postgres"))
	if !strings.Contains(got, "postgres") || !strings.HasPrefix(got, "…") || !strings.HasSuffix(got, "…") || !utf8.ValidString(got) || len(got) > lineCut+10 {
		t.Fatalf("excerpt = %q (%d bytes)", got, len(got))
	}
	if excerpt("short", 0) != "short" {
		t.Fatal("a short line is kept whole")
	}
}

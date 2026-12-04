package files

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

// entry is one archive member for mkTar.
type entry struct {
	name, body, link string
	typ              byte
	uid              int
}

func mkTar(t *testing.T, es ...entry) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	for _, e := range es {
		typ := e.typ
		if typ == 0 {
			typ = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Typeflag: typ, Linkname: e.link, Mode: 0o644, Size: int64(len(e.body)), ModTime: time.Unix(1700000000, 0), Uid: e.uid, Gid: e.uid}
		if typ == tar.TypeDir {
			h.Mode = 0o755
		}
		if typ != tar.TypeReg {
			h.Size = 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			io.WriteString(tw, e.body)
		}
	}
	tw.Close()
	return b.Bytes()
}

func skippedNames(r TarInResult) string {
	var n []string
	for _, s := range r.Skipped {
		n = append(n, s.Name+"="+s.Why)
	}
	sort.Strings(n)
	return strings.Join(n, "|")
}

func stat(t *testing.T, loc Location, p string) Entry {
	t.Helper()
	e, err := loc.Stat(ctx, p)
	if err != nil {
		t.Fatalf("stat %s: %v", p, err)
	}
	return e
}

// tarSuite checks TarOut and TarIn on any location. It works in /tartest.
func tarSuite(t *testing.T, loc Location, confined bool) {
	t.Helper()
	must := func(err error) {
		if err != nil {
			_, _, line, _ := runtime.Caller(1)
			t.Fatalf("line %d: %v", line, err)
		}
	}
	loc.Remove(ctx, "/tartest")
	must(loc.Mkdir(ctx, "/tartest"))
	t.Cleanup(func() { loc.Remove(ctx, "/tartest") })
	must(loc.Mkdir(ctx, "/tartest/dst"))

	// A tree in, then out and back in elsewhere: content, folders and links survive.
	res, err := loc.TarIn(ctx, "/tartest", bytes.NewReader(mkTar(t,
		entry{name: "src/", typ: tar.TypeDir},
		entry{name: "src/a.txt", body: "alpha"},
		entry{name: "src/deep/er/b.txt", body: "beta"}, // parents missing from the archive
		entry{name: "src/link", typ: tar.TypeSymlink, link: "a.txt"},
		entry{name: "src/hard", typ: tar.TypeLink, link: "src/a.txt"},
	)), TarInOptions{})
	must(err)
	if res.Files != 4 || res.Bytes != 9 || len(res.Skipped) != 0 {
		t.Fatalf("first TarIn: %+v", res)
	}
	if got := read(t, loc, "/tartest/src/hard"); got != "alpha" {
		t.Fatalf("hard link: %q", got)
	}
	out, err := loc.TarOut(ctx, "/tartest", []string{"src"})
	must(err)
	var progress int64
	res, err = loc.TarIn(ctx, "/tartest/dst", out, TarInOptions{KeepOwner: true, Progress: func(n int64) { progress = n }})
	out.Close()
	must(err)
	if res.Files < 4 || progress != res.Bytes || res.Bytes < 9 {
		t.Fatalf("copy: %+v progress %d", res, progress)
	}
	if got := read(t, loc, "/tartest/dst/src/deep/er/b.txt"); got != "beta" {
		t.Fatalf("copied file: %q", got)
	}
	if e := stat(t, loc, "/tartest/dst/src/link"); e.Type != "link" || e.Target != "a.txt" {
		t.Fatalf("copied link: %+v", e)
	}
	if _, err := loc.TarOut(ctx, "/tartest", []string{"nope"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("TarOut of a missing name: %v", err)
	}
	if _, err := loc.TarOut(ctx, "/tartest", []string{"../x"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("TarOut of a path: %v", err)
	}

	// Conflicts.
	again := func(c Conflict) (TarInResult, error) {
		return loc.TarIn(ctx, "/tartest", bytes.NewReader(mkTar(t,
			entry{name: "src/a.txt", body: "ALPHA"},
			entry{name: "src/new.txt", body: "new"},
		)), TarInOptions{Conflict: c})
	}
	if _, err := again(Fail); !errors.Is(err, ErrExists) {
		t.Fatalf("Fail: %v", err)
	}
	res, err = again(Skip)
	must(err)
	if skippedNames(res) != "src/a.txt="+whyExists || read(t, loc, "/tartest/src/a.txt") != "alpha" || read(t, loc, "/tartest/src/new.txt") != "new" {
		t.Fatalf("Skip: %+v", res)
	}
	res, err = again(Overwrite)
	must(err)
	if res.Files != 2 || read(t, loc, "/tartest/src/a.txt") != "ALPHA" {
		t.Fatalf("Overwrite: %+v", res)
	}
	got, err := loc.Existing(ctx, "/tartest", []string{"src/a.txt", "src/zzz", "src", "../etc"})
	must(err)
	if strings.Join(got, ",") != "src/a.txt,src" {
		t.Fatalf("Existing: %v", got)
	}

	// Hostile names never land anywhere; links out are refused where the location is
	// a folder (a container's whole filesystem has no outside).
	must(loc.Mkdir(ctx, "/tartest/h"))
	res, err = loc.TarIn(ctx, "/tartest/h", bytes.NewReader(mkTar(t,
		entry{name: "../evil.txt", body: "x"},
		entry{name: "/abs.txt", body: "x"},
		entry{name: "ok/../../up.txt", body: "x"},
		entry{name: `..\win.txt`, body: "x"},
		entry{name: "C:/drive.txt", body: "x"},
		entry{name: "hard", typ: tar.TypeLink, link: "../../etc/passwd"},
		entry{name: "fifo", typ: tar.TypeFifo},
		entry{name: "esc", typ: tar.TypeSymlink, link: "../../.."},
		entry{name: "abs", typ: tar.TypeSymlink, link: "/etc"},
		entry{name: "dot", typ: tar.TypeSymlink, link: "."},
		entry{name: "dot/esc2", typ: tar.TypeSymlink, link: "../.."},
		entry{name: "ok.txt", body: "fine"},
	)), TarInOptions{})
	must(err)
	bad := []string{"../evil.txt=" + whyUnsafe, "/abs.txt=" + whyUnsafe, "ok/../../up.txt=" + whyUnsafe, `..\win.txt=` + whyUnsafe,
		"C:/drive.txt=" + whyUnsafe, "hard=" + whyUnsafe, "fifo=" + whyType}
	if _, isHost := loc.(*Host); confined || !isHost {
		// Containers refuse links that climb above the folder unpacked into.
		bad = append(bad, "esc="+whyOutside, "dot/esc2="+whyOutside)
	}
	if confined {
		bad = append(bad, "abs="+whyOutside)
	}
	sort.Strings(bad)
	want := strings.Join(bad, "|")
	if got := skippedNames(res); got != want {
		t.Fatalf("hostile archive skipped:\n got %s\nwant %s", got, want)
	}
	if read(t, loc, "/tartest/h/ok.txt") != "fine" {
		t.Fatal("the safe entry wasn't written")
	}
	for _, p := range []string{"/tartest/evil.txt", "/abs.txt", "/tartest/up.txt", "/tartest/win.txt"} {
		if _, err := loc.Stat(ctx, p); err == nil {
			t.Errorf("%s was written", p)
		}
	}

	// A file over a folder is refused: skipped in folders Docklet writes itself,
	// the whole archive in containers, which Docker unpacks.
	res, err = loc.TarIn(ctx, "/tartest", bytes.NewReader(mkTar(t, entry{name: "src/deep", body: "not a folder"})), TarInOptions{})
	if _, isHost := loc.(*Host); isHost && (err != nil || skippedNames(res) != "src/deep="+whyDirFile) {
		t.Fatalf("file over folder: %+v %v", res, err)
	} else if !isHost && !errors.Is(err, ErrIsDir) {
		t.Fatalf("file over folder in a container: %v", err)
	}
	if stat(t, loc, "/tartest/src/deep").Type != "dir" {
		t.Fatal("the folder was replaced")
	}
	// A file arriving where a link is replaces the link, not what it points to.
	_, err = loc.TarIn(ctx, "/tartest", bytes.NewReader(mkTar(t, entry{name: "src/link", body: "now a file"})), TarInOptions{})
	must(err)
	if e := stat(t, loc, "/tartest/src/link"); e.Type != "file" || read(t, loc, "/tartest/src/a.txt") != "ALPHA" {
		t.Fatalf("a file over a link: %+v", e)
	}
}

func TestTarStreamsOnAHostFolder(t *testing.T) {
	h, root, outside := tree(t)
	tarSuite(t, h, true)
	// Nothing appeared next to the location or in the folder a link points out to.
	es, _ := os.ReadDir(filepath.Dir(root))
	if len(es) != 2 {
		t.Fatalf("beside the location: %v", es)
	}
	if es, _ := os.ReadDir(outside); len(es) != 1 {
		t.Fatalf("outside: %v", es)
	}
	// Links out of the location aren't followed when writing into them either.
	if _, err := h.TarIn(ctx, "/out", bytes.NewReader(mkTar(t, entry{name: "x", body: "x"})), TarInOptions{}); !errors.Is(err, ErrOutside) {
		t.Fatalf("TarIn into a link out: %v", err)
	}
	if _, err := h.TarOut(ctx, "/", []string{"out"}); err != nil {
		t.Fatal(err)
	}
	r, _ := h.TarOut(ctx, "/", []string{"out", "abs"})
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err != nil {
			break
		}
		if hdr.Typeflag != tar.TypeSymlink {
			t.Fatalf("TarOut followed a link out: %s", hdr.Name)
		}
	}
}

func TestNewItemsTakeTheFoldersOwner(t *testing.T) {
	h, root, _ := tree(t)
	// Without root the only owner a test can give is its own, so check the policy
	// through the uid the archive claims: it's ignored unless KeepOwner.
	if _, err := h.TarIn(ctx, "/www", bytes.NewReader(mkTar(t, entry{name: "up/new.txt", body: "x", uid: 4242})), TarInOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"www/up", "www/up/new.txt"} {
		fi, _ := os.Stat(filepath.Join(root, p))
		if uid, _ := ownerOf(fi); uid != os.Getuid() {
			t.Fatalf("%s owned by %d", p, uid)
		}
	}
	if os.Getuid() != 0 {
		t.Skip("keeping another owner needs root")
	}
	h.TarIn(ctx, "/www", bytes.NewReader(mkTar(t, entry{name: "kept.txt", body: "x", uid: 4242})), TarInOptions{KeepOwner: true})
	fi, _ := os.Stat(filepath.Join(root, "www/kept.txt"))
	if uid, _ := ownerOf(fi); uid != 4242 {
		t.Fatalf("KeepOwner: %d", uid)
	}
}

func TestLinkEscapes(t *testing.T) {
	for _, c := range []struct {
		at, target string
		out        bool
	}{
		{"/a", "b", false},
		{"/a", "..", true},
		{"/a", "/etc", true},
		{"/a", "", true},
		{"/d/a", "..", false},
		{"/d/a", "../..", true},
		{"/d/a", "x/../../..", true},
		{"/d/e/a", "../../f", false},
		{"/d/a", "./../b/./c", false},
	} {
		if got := linkEscapes(c.at, c.target); got != c.out {
			t.Errorf("%s -> %s: %v", c.at, c.target, got)
		}
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"a/b":       "a/b",
		"./a//b/":   "a/b",
		`dir\f.txt`: "dir/f.txt",
		"../a":      "",
		"a/../../b": "",
		"a/../b":    "", // ".." anywhere
		"/etc":      "",
		"C:/x":      "",
		"":          "",
		".":         "",
		"a\x00b":    "",
	} {
		got, ok := SafeName(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
}

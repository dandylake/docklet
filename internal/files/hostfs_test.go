package files

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
)

var ctx = context.Background()

// tree builds:
//
//	outside/secret.txt          (not in the location)
//	root/www/index.html  0640
//	root/www/css/
//	root/in   -> www            (a link inside: usable)
//	root/out  -> ../outside     (a relative link that climbs out)
//	root/abs  -> <tmp>/outside  (an absolute link out)
//	root/gone -> nowhere        (broken)
func tree(t *testing.T) (*Host, string, string) {
	t.Helper()
	tmp := t.TempDir()
	root, outside := filepath.Join(tmp, "root"), filepath.Join(tmp, "outside")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "www", "css"), 0o755))
	must(os.MkdirAll(outside, 0o755))
	must(os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600))
	must(os.WriteFile(filepath.Join(root, "www", "index.html"), []byte("<h1>hi</h1>\n"), 0o640))
	must(os.Symlink("www", filepath.Join(root, "in")))
	must(os.Symlink("../outside", filepath.Join(root, "out")))
	must(os.Symlink(outside, filepath.Join(root, "abs")))
	must(os.Symlink("nowhere", filepath.Join(root, "gone")))
	h, err := OpenHost("host", root)
	must(err)
	t.Cleanup(func() { h.Close() })
	return h, root, outside
}

func names(es []Entry) string {
	var n []string
	for _, e := range es {
		n = append(n, e.Name+":"+e.Type+":"+e.TargetType)
	}
	sort.Strings(n)
	return strings.Join(n, " ")
}

func TestListShowsLinksAndWhereTheyLead(t *testing.T) {
	h, _, _ := tree(t)
	es, err := h.List(ctx, "/")
	if err != nil {
		t.Fatal(err)
	}
	// Links out of the location and broken links have no target type.
	if got := names(es); got != "abs:link: gone:link: in:link:dir out:link: www:dir:" {
		t.Fatalf("got %s", got)
	}
	es, _ = h.List(ctx, "/in") // through the inside link
	if names(es) != "css:dir: index.html:file:" {
		t.Fatalf("through link: %s", names(es))
	}
	for _, e := range es {
		if e.Name == "index.html" && (e.Perm != "-rw-r-----" || e.Mode != 0o640 || e.Size != 12 || e.Owner == "") {
			t.Fatalf("entry: %+v", e)
		}
	}
	if _, err := h.List(ctx, "/www/index.html"); !errors.Is(err, ErrNotDir) {
		t.Fatalf("listing a file: %v", err)
	}
	if _, err := h.List(ctx, "/nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing folder: %v", err)
	}
}

func TestNothingReachesOutsideTheLocation(t *testing.T) {
	h, _, outside := tree(t)
	for _, p := range []string{"/out/secret.txt", "/abs/secret.txt", "/../outside/secret.txt", "/www/../../outside/secret.txt"} {
		if rc, _, err := h.Open(ctx, p); err == nil {
			b, _ := io.ReadAll(rc)
			rc.Close()
			t.Fatalf("read %s through the location: %q", p, b)
		}
	}
	// Lexical ".." stops at the root: "/../x" is "/x", which doesn't exist.
	if _, _, err := h.Open(ctx, "/../outside/secret.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("dot-dot: %v", err)
	}
	if _, _, err := h.Open(ctx, "/out/secret.txt"); !errors.Is(err, ErrOutside) {
		t.Fatalf("link out: %v", err)
	}
	if _, err := h.Write(ctx, "/out/new.txt", strings.NewReader("x"), WriteOptions{}); err == nil {
		t.Fatal("wrote through a link out")
	}
	if _, err := h.Write(ctx, "/out/secret.txt", strings.NewReader("pwned"), WriteOptions{}); err == nil {
		t.Fatal("overwrote a file outside")
	}
	if err := h.Mkdir(ctx, "/abs/dir"); err == nil {
		t.Fatal("made a folder outside")
	}
	if err := h.Rename(ctx, "/www/index.html", "/out/index.html"); err == nil {
		t.Fatal("moved a file outside")
	}
	if _, err := h.List(ctx, "/out"); !errors.Is(err, ErrOutside) {
		t.Fatalf("listing through a link out: %v", err)
	}
	// Chmod -R over the root leaves what links point to alone.
	if err := h.Chmod(ctx, "/", 0o700, true); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(outside, "secret.txt")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("chmod followed a link out: %v", fi.Mode())
	}
	// Deleting a link removes the link, never its target.
	if err := h.Remove(ctx, "/out"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "secret.txt")); err != nil {
		t.Fatal("deleting the link deleted what it pointed to")
	}
	if b, _ := os.ReadFile(filepath.Join(outside, "secret.txt")); string(b) != "secret" {
		t.Fatalf("outside file changed: %q", b)
	}
}

func TestPathsMustBeAbsoluteAndClean(t *testing.T) {
	h, _, _ := tree(t)
	for _, p := range []string{"", "www", "www/index.html", "/www\x00/x"} {
		if _, err := h.Stat(ctx, p); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", p, err)
		}
	}
	if e, err := h.Stat(ctx, "/www/./css/../index.html"); err != nil || e.Name != "index.html" {
		t.Fatalf("clean path: %+v %v", e, err)
	}
	for _, err := range []error{h.Remove(ctx, "/"), h.Mkdir(ctx, "/"), h.Rename(ctx, "/", "/x"), h.Rename(ctx, "/www", "/")} {
		if !errors.Is(err, ErrRoot) {
			t.Errorf("changing the root: %v", err)
		}
	}
	for _, n := range []string{"", ".", "..", "a/b", "a\x00"} {
		if ValidName(n) == nil {
			t.Errorf("name %q accepted", n)
		}
	}
}

func TestWriteKeepsModeOwnerAndInode(t *testing.T) {
	h, root, _ := tree(t)
	p := filepath.Join(root, "www", "index.html")
	before, _ := os.Stat(p)
	e, err := h.Write(ctx, "/www/index.html", strings.NewReader("<h1>new</h1>\n"), WriteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(p)
	if e.Mode != 0o640 || after.Mode().Perm() != 0o640 {
		t.Fatalf("mode changed: %v", after.Mode())
	}
	if before.Sys().(*syscall.Stat_t).Ino != after.Sys().(*syscall.Stat_t).Ino {
		t.Fatal("the file was replaced, not written in place")
	}
	if b, _ := os.ReadFile(p); string(b) != "<h1>new</h1>\n" {
		t.Fatalf("content: %q", b)
	}
	// Through the inside link too.
	if _, err := h.Write(ctx, "/in/index.html", strings.NewReader("x"), WriteOptions{}); err != nil {
		t.Fatal(err)
	}
	// Create refuses an existing name; a new file gets 0644 or the given mode.
	if _, err := h.Write(ctx, "/www/index.html", strings.NewReader("x"), WriteOptions{Create: true}); !errors.Is(err, ErrExists) {
		t.Fatalf("create over existing: %v", err)
	}
	if e, err := h.Write(ctx, "/www/robots.txt", strings.NewReader("ok"), WriteOptions{Create: true}); err != nil || e.Mode != 0o644 {
		t.Fatalf("new file: %+v %v", e, err)
	}
	if _, err := h.Write(ctx, "/www", strings.NewReader("x"), WriteOptions{}); !errors.Is(err, ErrIsDir) {
		t.Fatalf("writing a folder: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := h.Write(cancelled, "/www/late.txt", strings.NewReader("x"), WriteOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled write: %v", err)
	}
}

func TestMkdirRenameRemove(t *testing.T) {
	h, root, _ := tree(t)
	if err := h.Mkdir(ctx, "/www/archive"); err != nil {
		t.Fatal(err)
	}
	if err := h.Mkdir(ctx, "/www/archive"); !errors.Is(err, ErrExists) {
		t.Fatalf("mkdir twice: %v", err)
	}
	if err := h.Mkdir(ctx, "/no/such/parent"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("mkdir without parent: %v", err)
	}
	if err := h.Rename(ctx, "/www/index.html", "/www/css"); !errors.Is(err, ErrExists) {
		t.Fatalf("rename onto an existing name: %v", err)
	}
	if err := h.Rename(ctx, "/www", "/www/archive/www"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("folder into itself: %v", err)
	}
	if err := h.Rename(ctx, "/www/index.html", "/www/archive/index.html"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "www", "archive", "index.html")); err != nil {
		t.Fatal("not moved")
	}
	if err := h.Remove(ctx, "/www"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "www")); !os.IsNotExist(err) {
		t.Fatal("folder still there")
	}
	if err := h.Remove(ctx, "/www"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removing twice: %v", err)
	}
}

func TestInsideMode(t *testing.T) {
	for _, c := range []struct {
		mode, old fs.FileMode
		dir       bool
		want      fs.FileMode
	}{
		{0o755, 0o700, true, 0o755},
		{0o644, 0o755, true, 0o644},
		{0o755, 0o644, false, 0o644},
		{0o755, 0o700, false, 0o755},
		{0o750, 0o100, false, 0o750},
		{0o644, 0o755, false, 0o644},
		{0o755, 0o755 | fs.ModeSetuid, false, 0o755 | fs.ModeSetuid},
		{0o755 | fs.ModeSetuid, 0o644, false, 0o644},
		{0o755 | fs.ModeSetgid, 0o700, true, 0o755},
		{0o750, 0o700 | fs.ModeSetgid, true, 0o750 | fs.ModeSetgid},
	} {
		if got := InsideMode(c.mode, c.dir, c.old); got != c.want {
			t.Errorf("InsideMode(%o, dir %v, had %o) = %o, want %o", c.mode, c.dir, c.old, got, c.want)
		}
	}
	for mode, want := range map[fs.FileMode]string{
		0o750: "a-rw,u+rw,g+r,u+X,g+X,o-x",
		0o644: "a-rw,u+rw,g+r,o+r,u-x,g-x,o-x",
		0o711: "a-rw,u+rw,u+X,g+X,o+X",
	} {
		if got := insideSpec(mode); got != want {
			t.Errorf("insideSpec(%o) = %s, want %s", mode, got, want)
		}
	}
}

func TestChmodAndChown(t *testing.T) {
	h, root, _ := tree(t)
	if err := h.Chmod(ctx, "/www/index.html", 0o600, false); err != nil {
		t.Fatal(err)
	}
	if e, _ := h.Stat(ctx, "/www/index.html"); e.Perm != "-rw-------" {
		t.Fatalf("chmod: %s", e.Perm)
	}
	// Recursive: folders get the mode, files Run only where they had it.
	if err := os.WriteFile(filepath.Join(root, "www/run.sh"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := h.Chmod(ctx, "/www", 0o750|fs.ModeSetgid, true); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{"www": 0o750 | os.ModeSetgid, "www/css": 0o750, "www/index.html": 0o640, "www/run.sh": 0o750} {
		if fi, _ := os.Stat(filepath.Join(root, p)); fi.Mode()&(os.ModePerm|os.ModeSetgid) != want {
			t.Fatalf("%s: %v, want %v", p, fi.Mode(), want)
		}
	}
	// Owner changes need root; changing to what it already is works for anyone.
	uid, gid := os.Getuid(), os.Getgid()
	if err := h.Chown(ctx, "/www", uid, gid, true); err != nil {
		t.Fatal(err)
	}
	if err := h.Chown(ctx, "/www/index.html", -1, -1, false); err != nil {
		t.Fatal(err)
	}
	if uid != 0 {
		if err := h.Chown(ctx, "/www/index.html", 0, 0, false); !errors.Is(err, ErrPermission) {
			t.Fatalf("chown to root as a user: %v", err)
		}
	}
}

func TestStatOpenAndFree(t *testing.T) {
	h, _, _ := tree(t)
	e, err := h.Stat(ctx, "/in")
	if err != nil || e.Type != "link" || e.Target != "www" || !e.IsDir() {
		t.Fatalf("link stat: %+v %v", e, err)
	}
	if e, _ := h.Stat(ctx, "/"); e.Type != "dir" || e.Name != "/" {
		t.Fatalf("root stat: %+v", e)
	}
	rc, e, err := h.Open(ctx, "/www/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := rc.(io.ReadSeeker); !ok {
		t.Fatal("host files should seek, for Range downloads")
	}
	rc.Close()
	if _, _, err := h.Open(ctx, "/www"); !errors.Is(err, ErrIsDir) {
		t.Fatalf("open a folder: %v", err)
	}
	if free, total, ok := h.Free(ctx); !ok || total == 0 || free > total {
		t.Fatalf("free: %d of %d (%v)", free, total, ok)
	}
}

func TestPermString(t *testing.T) {
	for _, c := range []struct {
		typ  string
		mode uint32
		want string
	}{
		{"dir", 0o755, "drwxr-xr-x"}, {"file", 0o644, "-rw-r--r--"}, {"link", 0o777, "lrwxrwxrwx"},
		{"file", 0o4755, "-rwsr-xr-x"}, {"file", 0o2644, "-rw-r-Sr--"}, {"dir", 0o1777, "drwxrwxrwt"},
	} {
		if got := PermString(c.typ, c.mode); got != c.want {
			t.Errorf("%s %o: %s, want %s", c.typ, c.mode, got, c.want)
		}
	}
	if goMode(unixMode(goMode(0o4755))) != goMode(0o4755) {
		t.Error("mode round trip")
	}
}

package files

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFormatOf(t *testing.T) {
	for name, want := range map[string]Format{
		"site.tar.gz": TarGz, "SITE.TGZ": TarGz, "a.tar.bz2": TarBz2, "a.tbz2": TarBz2,
		"a.zip": Zip, "app.jar": Zip, "a.tar": Tar, "dump.sql.gz": Gz, "x.bz2": Bz2,
		"notes.txt": "", ".zip": "",
	} {
		got, ok := FormatOf(name)
		if got != want || ok != (want != "") {
			t.Errorf("%s: %q %v", name, got, ok)
		}
	}
	for in, want := range map[string]string{"site.tar.gz": "site", "Backup.ZIP": "Backup", "dump.sql.gz": "dump.sql", "plain": "plain"} {
		if got := StripExt(in); got != want {
			t.Errorf("StripExt(%s) = %s", in, got)
		}
	}
}

// extract writes an archive into a fresh host folder, as the Extract job will.
func extract(t *testing.T, data []byte, name string) (*Host, string, TarInResult) {
	t.Helper()
	f, ok := FormatOf(name)
	if !ok {
		t.Fatalf("format of %s", name)
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	os.Mkdir(root, 0o755)
	h, err := OpenHost("vol", root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	// A plain reader, as a container archive would arrive: zip has to spool it.
	rc, err := ToTar(ctx, io.MultiReader(bytes.NewReader(data)), name, f)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	res, err := h.TarIn(ctx, "/", rc, TarInOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return h, dir, res
}

func TestArchiveRoundTrips(t *testing.T) {
	src, _, _ := tree(t)
	for _, f := range []Format{Zip, TarGz, Tar} {
		t.Run(string(f), func(t *testing.T) {
			if !Writable(f) {
				t.Fatal("not writable")
			}
			out, err := src.TarOut(ctx, "/", []string{"www", "in"})
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := FromTar(ctx, &buf, out, f); err != nil {
				t.Fatal(err)
			}
			s, err := Summarize(ctx, bytes.NewReader(buf.Bytes()), "a."+string(f), f)
			if err != nil || s.Files != 2 || s.Dirs != 2 || strings.Join(s.Top, ",") != "www,in" {
				t.Fatalf("summary: %+v %v", s, err)
			}
			h, _, res := extract(t, buf.Bytes(), "a."+string(f))
			if res.Files != 2 || len(res.Skipped) != 0 {
				t.Fatalf("extract: %+v", res)
			}
			if got := read(t, h, "/www/index.html"); got != "<h1>hi</h1>\n" {
				t.Fatalf("content: %q", got)
			}
			e := stat(t, h, "/www/index.html")
			if e.Perm != "-rw-r-----" {
				t.Fatalf("mode: %s", e.Perm)
			}
			if l := stat(t, h, "/in"); l.Type != "link" || l.Target != "www" {
				t.Fatalf("link: %+v", l)
			}
		})
	}
	if err := FromTar(ctx, io.Discard, strings.NewReader(""), Bz2); !errors.Is(err, ErrInvalid) {
		t.Fatalf("writing bz2: %v", err)
	}
}

type zipEntry struct {
	name, body string
	mode       fs.FileMode
}

func mkZip(t *testing.T, es ...zipEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, e := range es {
		fh := &zip.FileHeader{Name: e.name, Method: zip.Deflate, Modified: time.Unix(1700000000, 0)}
		if e.mode == 0 {
			e.mode = 0o644
		}
		fh.SetMode(e.mode)
		w, err := zw.CreateHeader(fh)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, e.body)
	}
	zw.Close()
	return b.Bytes()
}

func TestHostileZip(t *testing.T) {
	data := mkZip(t,
		zipEntry{name: "../../evil.txt", body: "x"},
		zipEntry{name: "/etc/cron.d/evil", body: "x"},
		zipEntry{name: `..\..\win.txt`, body: "x"},
		zipEntry{name: "C:\\Windows\\evil.txt", body: "x"},
		zipEntry{name: "link", body: "../../..", mode: fs.ModeSymlink | 0o777},
		zipEntry{name: "abs", body: "/etc/passwd", mode: fs.ModeSymlink | 0o777},
		zipEntry{name: "here", body: ".", mode: fs.ModeSymlink | 0o777},
		zipEntry{name: "here/up", body: "..", mode: fs.ModeSymlink | 0o777},
		zipEntry{name: "link/through.txt", body: "x"},
		zipEntry{name: "ok/", mode: fs.ModeDir | 0o755},
		zipEntry{name: "ok/fine.txt", body: "fine"},
	)
	h, dir, res := extract(t, data, "evil.zip")
	if read(t, h, "/ok/fine.txt") != "fine" {
		t.Fatal("the safe entry is missing")
	}
	got := skippedNames(res)
	for _, want := range []string{"../../evil.txt=" + whyUnsafe, "/etc/cron.d/evil=" + whyUnsafe, `..\..\win.txt=` + whyUnsafe,
		`C:\Windows\evil.txt=` + whyUnsafe, "link=" + whyOutside, "abs=" + whyOutside, "here/up=" + whyOutside} {
		if !strings.Contains(got, want) {
			t.Errorf("not skipped: %s (got %s)", want, got)
		}
	}
	// Nothing outside the location: the temp dir holds only "root".
	es, _ := os.ReadDir(dir)
	if len(es) != 1 {
		t.Fatalf("written beside the location: %v", es)
	}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if d != nil && d.Type()&fs.ModeSymlink != 0 {
			if target, _ := os.Readlink(p); filepath.IsAbs(target) {
				t.Errorf("absolute link written: %s -> %s", p, target)
			}
		}
		return nil
	})
}

func TestZipThatLiesAboutItsSize(t *testing.T) {
	// The directory says 4 bytes; the data holds far more. Only 4 are written.
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.CreateRaw(&zip.FileHeader{Name: "bomb.txt", Method: zip.Store, CompressedSize64: 1 << 16, UncompressedSize64: 4})
	w.Write(bytes.Repeat([]byte("A"), 1<<16))
	zw.Close()
	s, _ := Summarize(ctx, bytes.NewReader(b.Bytes()), "x.zip", Zip)
	if s.Size != 4 {
		t.Fatalf("summary: %+v", s)
	}
	rc, err := ToTar(ctx, bytes.NewReader(b.Bytes()), "x.zip", Zip)
	if err != nil {
		t.Fatal(err)
	}
	h, _, _ := tree(t)
	h.TarIn(ctx, "/", rc, TarInOptions{})
	if e, err := h.Stat(ctx, "/bomb.txt"); err == nil && e.Size > 4 {
		t.Fatalf("wrote %d bytes", e.Size)
	}
}

func TestSingleFileArchives(t *testing.T) {
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	zw.Name = "dump.sql"
	io.WriteString(zw, "SELECT 1;\n")
	zw.Close()
	h, _, res := extract(t, b.Bytes(), "backup-2026.sql.gz")
	if res.Files != 1 || read(t, h, "/dump.sql") != "SELECT 1;\n" {
		t.Fatalf("gz with a stored name: %+v", res)
	}
	// A stored name that climbs out falls back to the file's own name.
	b.Reset()
	zw = gzip.NewWriter(&b)
	zw.Name = "../../etc/passwd"
	io.WriteString(zw, "x")
	zw.Close()
	h, _, _ = extract(t, b.Bytes(), "notes.txt.gz")
	if read(t, h, "/notes.txt") != "x" {
		t.Fatal("gz with a hostile stored name")
	}
	s, err := Summarize(ctx, bytes.NewReader(b.Bytes()), "notes.txt.gz", Gz)
	if err != nil || s.Files != 1 || s.Size != 1 {
		t.Fatalf("summary: %+v %v", s, err)
	}
	if _, err := ToTar(ctx, strings.NewReader("not gzip"), "x.gz", Gz); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad gz: %v", err)
	}
	if _, err := ToTar(ctx, strings.NewReader("not zip"), "x.zip", Zip); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad zip: %v", err)
	}

	// bzip2: Go reads it but can't write it, so use the tool when it's there.
	bz, err := exec.LookPath("bzip2")
	if err != nil {
		t.Skip("no bzip2 to make a test file")
	}
	cmd := exec.Command(bz, "-c")
	cmd.Stdin = strings.NewReader("compressed\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	h, _, _ = extract(t, out, "readme.bz2")
	if read(t, h, "/readme") != "compressed\n" {
		t.Fatal("bz2")
	}
}

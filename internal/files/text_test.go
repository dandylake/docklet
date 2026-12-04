package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadTextRefusesBinaryAndLargeFiles(t *testing.T) {
	h, root, _ := tree(t)
	os.WriteFile(filepath.Join(root, "photos.db"), []byte("SQLite format 3\x00\x10\x00"), 0o644)
	os.WriteFile(filepath.Join(root, "big.log"), []byte(strings.Repeat("x", 2000)), 0o644)
	if _, err := ReadText(ctx, h, "/photos.db", 1<<20, false); !errors.Is(err, ErrBinary) {
		t.Fatalf("binary: %v", err)
	}
	if tx, err := ReadText(ctx, h, "/photos.db", 1<<20, true); err != nil || !strings.HasPrefix(tx.Text, "SQLite") {
		t.Fatalf("open as text anyway: %v", err)
	}
	tx, err := ReadText(ctx, h, "/big.log", 1000, false)
	if !errors.Is(err, ErrTooLarge) || tx.Entry.Size != 2000 {
		t.Fatalf("too large: %v %+v", err, tx.Entry)
	}
	if _, err := ReadText(ctx, h, "/www", 1000, false); !errors.Is(err, ErrIsDir) {
		t.Fatalf("folder: %v", err)
	}
}

func TestEncodingsRoundTrip(t *testing.T) {
	h, root, _ := tree(t)
	cases := map[string]struct {
		raw      string
		encoding string
		eol      string
	}{
		"utf8.txt":   {"héllo\nworld\n", "UTF-8", "LF"},
		"bom.txt":    {"\xEF\xBB\xBFhi\r\nthere\r\n", "UTF-8 BOM", "CRLF"},
		"latin1.txt": {"caf\xe9\n", "Latin-1", "LF"},
		"one.txt":    {"no newline", "UTF-8", ""},
	}
	for name, c := range cases {
		os.WriteFile(filepath.Join(root, name), []byte(c.raw), 0o644)
		tx, err := ReadText(ctx, h, "/"+name, 1<<20, false)
		if err != nil || tx.Encoding != c.encoding || tx.EOL != c.eol {
			t.Fatalf("%s: %+v %v", name, tx, err)
		}
		back, err := Encode(tx.Text, tx.Encoding)
		if err != nil || string(back) != c.raw {
			t.Fatalf("%s round trip: %q %v", name, back, err)
		}
	}
	if tx, _ := ReadText(ctx, h, "/latin1.txt", 1<<20, false); tx.Text != "café\n" {
		t.Fatalf("latin-1 text: %q", tx.Text)
	}
	if _, err := Encode("€", "Latin-1"); err == nil {
		t.Fatal("€ isn't Latin-1")
	}
}

func TestVersionChangesWithContentEvenAtTheSameTime(t *testing.T) {
	e := Entry{Size: 3, MTimeNS: 1700000000000000000}
	if Version(e, []byte("abc")) == Version(e, []byte("abd")) {
		t.Fatal("same size and mtime, different content, same version")
	}
	if Version(e, []byte("abc")) != Version(e, []byte("abc")) {
		t.Fatal("version isn't stable")
	}
}

func TestTailReadsTheLastLines(t *testing.T) {
	h, root, _ := tree(t)
	var b strings.Builder
	for i := 1; i <= 5000; i++ {
		b.WriteString("line " + strings.Repeat("x", i%50) + "\n")
	}
	os.WriteFile(filepath.Join(root, "access.log"), []byte(b.String()), 0o644)
	all := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	want := strings.Join(all[len(all)-1000:], "\n") + "\n"
	tx, err := TailText(ctx, h, "/access.log", 1000)
	if err != nil || !tx.Tail || tx.Text != want {
		t.Fatalf("seek tail: %v, %d lines", err, strings.Count(tx.Text, "\n"))
	}
	got, err := tailStream(strings.NewReader(b.String()), 1000)
	if err != nil || string(got) != want {
		t.Fatalf("stream tail: %d lines", strings.Count(string(got), "\n"))
	}
	if string(lastLines([]byte("a\nb\n"), 5)) != "a\nb\n" {
		t.Fatal("fewer lines than asked for")
	}
}

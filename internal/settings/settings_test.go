package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"docklet/internal/state"
)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(st), dir
}

func TestMissingFieldsReadAsDefaults(t *testing.T) {
	if got := Decode(nil); got != Defaults() {
		t.Fatalf("empty: %+v", got)
	}
	got := Decode(json.RawMessage(`{"timeFormat":"12h","showHidden":true}`))
	want := Defaults()
	want.TimeFormat, want.ShowHidden = "12h", true
	if got != want {
		t.Fatalf("partial:\n got %+v\nwant %+v", got, want)
	}
	// A hand-edited file keeps its good fields and drops the bad ones.
	got = Decode(json.RawMessage(`{"timeZone":"Mars/Olympus","maxEditMB":7,"downloadFormat":"tar","checkUpdates":"yes"}`))
	want = Defaults()
	want.DownloadFormat = "tar"
	if got != want {
		t.Fatalf("damaged:\n got %+v\nwant %+v", got, want)
	}
}

func TestOlderStateFileReadsFine(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, state.FileName), []byte(`{"version":1,"admin":{"email":"a@b.co"}}`), 0o600)
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := NewStore(st).Get(); got != Defaults() {
		t.Fatalf("%+v", got)
	}
}

func TestValidation(t *testing.T) {
	cases := []struct {
		field string
		edit  func(*Settings)
	}{
		{"displayName", func(s *Settings) { s.DisplayName = strings.Repeat("x", 65) }},
		{"displayName", func(s *Settings) { s.DisplayName = "a\nb" }},
		{"publicUrl", func(s *Settings) { s.PublicURL = "docklet.example.com" }},
		{"publicUrl", func(s *Settings) { s.PublicURL = "ftp://docklet.example.com" }},
		{"publicUrl", func(s *Settings) { s.PublicURL = "https://user:pw@docklet.example.com" }},
		{"publicUrl", func(s *Settings) { s.PublicURL = "https://docklet.example.com/?a=1" }},
		{"timeZone", func(s *Settings) { s.TimeZone = "Mars/Olympus" }},
		{"timeZone", func(s *Settings) { s.TimeZone = "Local" }},
		{"timeFormat", func(s *Settings) { s.TimeFormat = "am/pm" }},
		{"maxEditMB", func(s *Settings) { s.MaxEditMB = 10 }},
		{"downloadFormat", func(s *Settings) { s.DownloadFormat = "7z" }},
	}
	for _, c := range cases {
		s := Defaults()
		c.edit(&s)
		e, ok := s.Clean().(*Error)
		if !ok || e.Field != c.field || e.Reason == "" {
			t.Errorf("%+v: got %v, want an error on %s", s, e, c.field)
		}
	}
	s := Defaults()
	s.DisplayName, s.PublicURL, s.TimeZone = "  homelab-01 ", " https://docklet.example.com/ ", "America/Toronto"
	if err := s.Clean(); err != nil {
		t.Fatal(err)
	}
	if s.DisplayName != "homelab-01" || s.PublicURL != "https://docklet.example.com" {
		t.Fatalf("not trimmed: %+v", s)
	}
}

func TestPutIsAllOrNothing(t *testing.T) {
	store, dir := open(t)
	next := Defaults()
	next.TimeZone, next.ShowHidden, next.MaxEditMB = "Europe/Warsaw", true, 20
	changed, err := store.Put(next)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(changed, []string{"Time zone", "Show hidden files", "Largest file the editor opens"}) {
		t.Fatalf("changed %v", changed)
	}
	before, _ := os.ReadFile(filepath.Join(dir, state.FileName))

	bad := next
	bad.DisplayName, bad.DownloadFormat = "nas", "rar"
	if _, err := store.Put(bad); err == nil {
		t.Fatal("bad settings saved")
	}
	after, _ := os.ReadFile(filepath.Join(dir, state.FileName))
	if string(before) != string(after) {
		t.Fatal("a rejected save changed the file")
	}
	if got := store.Get(); got != next {
		t.Fatalf("got %+v", got)
	}
	if changed, _ := store.Put(next); len(changed) != 0 {
		t.Fatalf("saving the same settings changed %v", changed)
	}
}

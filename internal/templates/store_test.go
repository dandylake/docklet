package templates

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func openStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "templates"))
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC) }
	return s
}

func TestStore(t *testing.T) {
	s := openStore(t)
	a, err := s.Create("Media stack", "Jellyfin with Jellyseerr requests", media, map[string]Meta{
		"MEDIA_DIR": {Label: "Media folder"}, "SEERR_API_KEY": {Label: "API key", Secret: true}})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != "media-stack" || a.Name != "Media stack" || a.YAML != media {
		t.Fatalf("Create = %+v", a)
	}
	if !reflect.DeepEqual(a.Services, []string{"jellyfin", "jellyseerr"}) {
		t.Errorf("Services = %v", a.Services)
	}
	want := []Info{
		{Name: "JELLYFIN_PORT", Label: "Jellyfin port", Default: "8096", HasDefault: true},
		{Name: "MEDIA_DIR", Label: "Media folder", Default: "/srv/media", HasDefault: true},
		{Name: "TZ", Label: "Time zone", Default: "America/Toronto", HasDefault: true},
		{Name: "SEERR_API_KEY", Label: "API key", Secret: true},
		{Name: "SEERR_PORT", Label: "Seerr port", Default: "5055", HasDefault: true},
	}
	if !reflect.DeepEqual(a.Vars, want) {
		t.Errorf("Vars =\n%+v\nwant\n%+v", a.Vars, want)
	}

	b, err := s.Create("Media stack", "", "services: {}\n", nil)
	if err != nil || b.ID != "media-stack-2" {
		t.Fatalf("second Create = %+v, %v", b, err)
	}
	c, err := s.Duplicate(a.ID)
	if err != nil || c.ID != "media-stack-copy" || c.Name != "Media stack copy" || c.YAML != media || c.Vars[3].Secret != true {
		t.Fatalf("Duplicate = %+v, %v", c, err)
	}
	if err := s.Use(a.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Use(a.ID); err != nil {
		t.Fatal(err)
	}

	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, t := range list {
		names = append(names, t.ID)
	}
	if !reflect.DeepEqual(names, []string{"media-stack", "media-stack-2", "media-stack-copy"}) {
		t.Errorf("List = %v", names)
	}
	if list[0].Used != 2 || list[0].YAML != "" || list[2].Used != 0 {
		t.Errorf("List = %+v", list)
	}

	if _, err := s.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(b.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after Delete = %v", err)
	}
}

func TestStoreFolderMadeInFiles(t *testing.T) {
	s := openStore(t)
	if err := os.MkdirAll(filepath.Join(s.Dir(), "by-hand"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir(), "by-hand", FileName), []byte("services:\n  web:\n    image: nginx:${TAG:-1.27}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(s.Dir(), "empty"), 0o700) // no Compose file: not a template
	list, err := s.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if l := list[0]; l.Name != "by-hand" || l.Vars[0].Label != "Tag" || l.Created.IsZero() {
		t.Errorf("List[0] = %+v", l)
	}
}

func TestStoreRefuses(t *testing.T) {
	s := openStore(t)
	for _, c := range []struct{ name, yaml string }{{"", "services: {}"}, {"x", "  \n"}} {
		if _, err := s.Create(c.name, "", c.yaml, nil); err == nil {
			t.Errorf("Create(%q, %q) succeeded", c.name, c.yaml)
		}
	}
	for _, id := range []string{"", "..", "../x", ".hidden", "a/b"} {
		if _, err := s.Get(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) = %v", id, err)
		}
		if _, err := s.Delete(id); !errors.Is(err, ErrNotFound) {
			t.Errorf("Delete(%q) = %v", id, err)
		}
	}
}

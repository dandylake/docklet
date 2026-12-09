package imageupdates

import (
	"testing"
	"time"
)

func sampleCheck() *Check {
	return &Check{At: 1, Updates: []Update{
		{Container: "pihole", Image: "pihole/pihole:2024.07", Kind: Major, ToTag: "2024.10", Avail: "2024.10.0"},
		{Container: "redis", Image: "redis:7-alpine", Kind: Build, ToTag: "7-alpine", NewDig: "sha256:new"},
	}, NotChecked: []NotChecked{{Container: "worker", Reason: "local"}, {Container: "mosquitto", Reason: "pinned"}}}
}

func TestSkipsHideAVersionUntilANewerOne(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetCheck("local", sampleCheck()); err != nil {
		t.Fatal(err)
	}
	if err := s.SkipUpdate("local", sampleCheck().Updates[0]); err != nil {
		t.Fatal(err)
	}
	v := s.View("local")
	if len(v.Updates) != 1 || v.Updates[0].Container != "redis" {
		t.Fatalf("updates: %+v", v.Updates)
	}
	if v.NotChecked[0].Reason != "skipped" || v.NotChecked[0].SkippedTo != "2024.10.0" || v.NotChecked[1].Reason != "pinned" {
		t.Fatalf("not checked, in the board's order: %+v", v.NotChecked)
	}

	// A newer version is offered again; the store survives a reopen.
	c := sampleCheck()
	c.Updates[0].ToTag = "2024.11"
	_ = s.SetCheck("local", c)
	s2, _ := Open(dir)
	if v := s2.View("local"); len(v.Updates) != 2 {
		t.Fatalf("a newer version than the skipped one is offered: %+v", v.Updates)
	}

	// A new build is skipped by digest.
	_ = s2.SkipUpdate("local", c.Updates[1])
	if v := s2.View("local"); len(v.Updates) != 1 {
		t.Fatalf("skipped build: %+v", v.Updates)
	}
	_ = s2.Unskip("local", "redis")
	if v := s2.View("local"); len(v.Updates) != 2 {
		t.Fatalf("unskipped: %+v", v.Updates)
	}
}

func TestRollbackLastsAWeek(t *testing.T) {
	s, _ := Open(t.TempDir())
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	_ = s.AddApplied(Applied{ID: "a", Host: "local", Container: "nextcloud", State: Updated, Keep: "docklet-rollback/nextcloud:x", At: now.Add(-2 * 24 * time.Hour).UnixMilli()})
	if _, ok := s.Rollbackable("local", "nextcloud"); !ok {
		t.Fatal("two days old: Roll back works")
	}
	if v := s.View("local"); v.Recent == nil || v.Recent.Container != "nextcloud" {
		t.Fatalf("banner: %+v", v.Recent)
	}
	now = now.Add(6 * 24 * time.Hour)
	if _, ok := s.Rollbackable("local", "nextcloud"); ok {
		t.Fatal("eight days old: too late")
	}
	if e := s.Expired(); len(e) != 1 {
		t.Fatalf("expired: %+v", e)
	}
}

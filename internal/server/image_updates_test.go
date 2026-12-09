package server

import (
	"strings"
	"testing"
	"time"
)

func TestNextUpdateCheckIsFourInTheMorning(t *testing.T) {
	s := &Server{}
	at := func(h, m int) time.Time { return time.Date(2026, 12, 9, h, m, 0, 0, time.Local) }
	if got := s.nextUpdateCheck(at(3, 59)); !got.Equal(at(4, 0)) {
		t.Errorf("before 4: %v", got)
	}
	if got := s.nextUpdateCheck(at(4, 0)); !got.Equal(at(4, 0).AddDate(0, 0, 1)) {
		t.Errorf("at 4: %v", got)
	}
}

func TestNotesExcerpt(t *testing.T) {
	md := "## What's new\r\n\r\n<!-- comment -->\r\n- **Scenes**-based dashboards by default, a new [Explore logs](https://x) view,\r\n  and 40 fixes.\r\n\r\n## Bug fixes\r\n- more\r\n"
	if got := notesExcerpt(md); got != "Scenes-based dashboards by default, a new Explore logs view, and 40 fixes." {
		t.Errorf("got %q", got)
	}
	long := strings.Repeat("word ", 100)
	if got := notesExcerpt(long); len([]rune(got)) > 281 || !strings.HasSuffix(got, "…") {
		t.Errorf("long: %q", got)
	}
}

func TestDeviceNames(t *testing.T) {
	cases := []struct {
		ua         string
		standalone bool
		name, det  string
	}{
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", true, "iPhone", "Docklet app on the Home Screen · iOS 18"},
		{"Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Mobile Safari/537.36", false, "Android", "Android 15"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", false, "Chrome on Windows", ""},
	}
	for _, c := range cases {
		if n, d := deviceName(c.ua, c.standalone); n != c.name || d != c.det {
			t.Errorf("%q: %q %q", c.ua[:40], n, d)
		}
	}
}

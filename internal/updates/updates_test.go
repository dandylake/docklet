package updates

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// github stands in for the releases API, answering with tag until fail is set.
func github(t *testing.T, tag string, fail *atomic.Bool, hits *atomic.Int32) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("User-Agent") != "Docklet" || r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("request sends more than it should: %v %q", r.Header, r.URL)
		}
		if fail != nil && fail.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Write([]byte(`{"tag_name":"` + tag + `","html_url":"https://github.com/dandylake/docklet/releases/tag/` + tag + `","body":"notes"}`))
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func checker(current, url string) *Checker {
	c := New(current, func() bool { return true })
	c.URL = url
	return c
}

func TestVersions(t *testing.T) {
	var hits atomic.Int32
	url := github(t, "v0.5.0", nil, &hits)
	cases := []struct {
		current string
		state   string
		dev     bool
	}{
		{"0.4.0", Available, false},
		{"0.5.0", UpToDate, false},
		{"v0.5.0", UpToDate, false},
		{"0.6.0", UpToDate, false},
		{"0.5.0-rc.2", Available, false},
		{"v0.4.0-3-gabc1234-dirty", Available, true},
		{"v0.5.0-3-gabc1234", UpToDate, true},
		{"v0.5.0-dirty", UpToDate, true},
		{"edge-abc1234", Available, true},
		{"dev", Available, true},
	}
	for _, c := range cases {
		st := checker(c.current, url).Check(context.Background())
		if st.State != c.state || st.Dev != c.dev || st.Latest != "0.5.0" || st.NotesURL == "" || st.CheckedAt == nil || st.Error != "" {
			t.Errorf("%s: %+v", c.current, st)
		}
	}
}

func TestPrereleaseOrder(t *testing.T) {
	for _, p := range [][2]string{{"1.0.0-rc.1", "1.0.0"}, {"1.0.0-rc.1", "1.0.0-rc.2"}, {"1.0.0-rc.2", "1.0.0-rc.10"}, {"1.0.0-alpha", "1.0.0-beta"}, {"0.9.9", "1.0.0-rc.1"}} {
		a, _ := parse(p[0])
		b, _ := parse(p[1])
		if !less(a, b) || less(b, a) {
			t.Errorf("%s < %s", p[0], p[1])
		}
	}
}

func TestFailedCheckKeepsLastGoodAnswer(t *testing.T) {
	var fail atomic.Bool
	var hits atomic.Int32
	c := checker("0.4.0", github(t, "v0.5.0", &fail, &hits))
	if st := c.Check(context.Background()); st.State != Available {
		t.Fatalf("%+v", st)
	}
	fail.Store(true)
	st := c.Check(context.Background())
	if st.State != Available || st.Latest != "0.5.0" || st.Error != "GitHub answered 502" || st.FailedAt == nil || st.CheckedAt == nil {
		t.Fatalf("%+v", st)
	}
	fail.Store(false)
	if st := c.Check(context.Background()); st.Error != "" || st.FailedAt != nil {
		t.Fatalf("a good check keeps the old error: %+v", st)
	}

	first := checker("0.4.0", github(t, "v0.5.0", &fail, &hits))
	fail.Store(true)
	if st := first.Check(context.Background()); st.State != Failed || st.Error == "" {
		t.Fatalf("first check failing: %+v", st)
	}
	if st := checker("0.4.0", "http://127.0.0.1:1").Check(context.Background()); st.Error != "couldn't reach GitHub" {
		t.Fatalf("unreachable: %+v", st)
	}
}

func TestNoRequestWhenOff(t *testing.T) {
	var hits atomic.Int32
	c := New("0.4.0", func() bool { return false })
	c.URL = github(t, "v0.5.0", nil, &hits)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	c.Run(ctx)
	if hits.Load() != 0 {
		t.Fatal("checked with the setting off")
	}
	if st := c.Status(); st.State != Unchecked || st.Enabled {
		t.Fatalf("%+v", st)
	}
}

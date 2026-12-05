package server

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"

	"docklet/internal/activity"
)

type activityAnswer struct {
	Entries []activity.Entry
	Total   int
	Next    *time.Time
	File    activity.Facts
	Hosts   []string
}

func (b *browser) activity(t *testing.T, query string) activityAnswer {
	t.Helper()
	res := b.raw("GET", "/api/activity?"+query, "")
	defer res.Body.Close()
	if res.StatusCode != 200 {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("%s: %d %s", query, res.StatusCode, body)
	}
	var p activityAnswer
	json.NewDecoder(res.Body).Decode(&p)
	return p
}

func TestActivityAPI(t *testing.T) {
	h := newHarness(t, "")
	b := h.claim() // writes the setup's sign-in entries
	log := activity.Open(h.dir)
	base := time.Now().Add(-48 * time.Hour).UTC()
	for i := 0; i < 5; i++ {
		log.Add(activity.Entry{Time: base.Add(time.Duration(i) * time.Hour), Who: "admin", Type: "containers", Action: fmt.Sprintf("Restarted %d", i), Target: "grafana", Host: "homelab-01", IP: "203.0.113.24"})
	}
	log.Add(activity.Entry{Who: "system", Type: "containers", Action: "Container exited", Target: "backup-job", Host: "nas-01"})

	all := b.activity(t, "")
	signins := b.activity(t, "type=signin")
	if all.Total != signins.Total+6 || signins.Total == 0 || all.Entries[0].Action != "Container exited" {
		t.Fatalf("all %d, sign-in %d, newest %+v", all.Total, signins.Total, all.Entries[0])
	}
	if all.File.Size == 0 || all.File.Cap != activity.DefaultCap || all.File.Oldest == nil || !strings.HasSuffix(all.File.Path, "activity.jsonl") {
		t.Fatalf("facts %+v", all.File)
	}
	if strings.Join(all.Hosts, ",") != "homelab-01,nas-01,panel" {
		t.Fatalf("hosts %v", all.Hosts)
	}

	p := b.activity(t, "host=homelab-01&limit=2")
	if p.Total != 5 || len(p.Entries) != 2 || p.Entries[0].Action != "Restarted 4" || p.Next == nil {
		t.Fatalf("page 1 %+v", p)
	}
	p = b.activity(t, "host=homelab-01&limit=2&before="+url.QueryEscape(p.Next.Format(time.RFC3339Nano)))
	if p.Entries[0].Action != "Restarted 2" || p.Entries[1].Action != "Restarted 1" {
		t.Fatalf("page 2 %+v", p.Entries)
	}
	since := base.Add(150 * time.Minute).UnixMilli() // after Restarted 2
	if p := b.activity(t, fmt.Sprintf("host=homelab-01&since=%d", since)); p.Total != 2 {
		t.Fatalf("since: %d", p.Total)
	}
	if p := b.activity(t, "q=BACKUP"); p.Total != 1 || p.Entries[0].Target != "backup-job" {
		t.Fatalf("q: %+v", p)
	}
	for _, bad := range []string{"type=docker", "since=yesterday", "before=soon"} {
		if r := b.do("GET", "/api/activity?"+bad, nil); r.status != 400 {
			t.Errorf("%s: %d", bad, r.status)
		}
	}
	if r := h.browser().do("GET", "/api/activity", nil); r.status != 401 {
		t.Errorf("without a session: %d", r.status)
	}
	if r := h.browser().do("GET", "/api/activity.csv", nil); r.status != 401 {
		t.Errorf("CSV without a session: %d", r.status)
	}
}

func TestActivityCSV(t *testing.T) {
	h := newHarness(t, "")
	b := h.claim()
	log := activity.Open(h.dir)
	at := time.Date(2026, 12, 5, 7, 50, 7, 0, time.UTC)
	log.Add(activity.Entry{Time: at, Who: "unknown", Type: "signin", Action: "Failed sign-in", Result: "failed", Host: "panel", IP: "45.155.204.11",
		Detail: `Wrong password for =HYPERLINK("http://x","y")`})
	log.Add(activity.Entry{Time: at.Add(time.Second), Who: "admin", Type: "containers", Action: "Ran command", Result: "ok", Target: "nextcloud", Host: "homelab-01",
		IP: "203.0.113.24", Detail: "-c 'echo a, \"b\"'\nsecond line"})
	log.Add(activity.Entry{Time: at.Add(2 * time.Second), Who: "admin", Type: "containers", Action: "Restarted", Target: "@grafana", Host: "homelab-01"})

	res := b.raw("GET", "/api/activity.csv?type=containers", "")
	defer res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/csv; charset=utf-8" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), `attachment; filename="docklet-activity-`) {
		t.Fatalf("%d %v", res.StatusCode, res.Header)
	}
	rows, err := csv.NewReader(res.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"Time", "Who", "Type", "Action", "Result", "Target", "Host", "IP", "Detail"},
		{"2026-12-05T07:50:09Z", "admin", "Containers", "Restarted", "", "'@grafana", "homelab-01", "", ""},
		{"2026-12-05T07:50:08Z", "admin", "Containers", "Ran command", "ok", "nextcloud", "homelab-01", "203.0.113.24", "'-c 'echo a, \"b\"'\nsecond line"},
	}
	if fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Fatalf("\ngot  %q\nwant %q", rows, want)
	}

	// A formula typed at the sign-in page stays text.
	res2 := b.raw("GET", "/api/activity.csv?q=HYPERLINK", "")
	defer res2.Body.Close()
	rows, _ = csv.NewReader(res2.Body).ReadAll()
	if len(rows) != 2 || rows[1][8] != `Wrong password for =HYPERLINK("http://x","y")` || rows[1][2] != "Sign-in" {
		t.Fatalf("%q", rows)
	}
}

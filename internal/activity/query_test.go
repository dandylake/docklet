package activity

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)

// logAt is a log whose entries are a minute apart from t0.
func logAt(t *testing.T) (*Log, *time.Time) {
	l := Open(t.TempDir())
	now := t0
	l.now = func() time.Time { now = now.Add(time.Minute); return now }
	return l, &now
}

func actions(es []Entry) string {
	var out []string
	for _, e := range es {
		out = append(out, e.Action)
	}
	return strings.Join(out, ",")
}

func seed(l *Log) {
	for _, e := range []Entry{
		{Who: "admin", Type: "signin", Action: "Signed in", Host: PanelHost, IP: "203.0.113.24"},
		{Who: "admin", Type: "containers", Action: "Restarted", Target: "grafana", Host: "homelab-01", IP: "203.0.113.24"},
		{Who: "admin", Type: "files", Action: "Saved file", Target: "stacks:/media/compose.yaml", Host: "homelab-01", IP: "203.0.113.24"},
		{Who: "system", Type: "containers", Action: "Container exited", Target: "backup-job", Host: "nas-01", Detail: "Exit code 0."},
		{Who: "unknown", Type: "signin", Action: "Failed sign-in", Result: "failed", Host: PanelHost, IP: "45.155.204.11", Detail: "Wrong password for admin@example.com"},
	} {
		l.Add(e)
	}
}

func TestPageNewestFirstWithFacts(t *testing.T) {
	l, _ := logAt(t)
	seed(l)
	p, err := l.Page(Query{}, 200)
	if err != nil {
		t.Fatal(err)
	}
	if got := actions(p.Entries); got != "Failed sign-in,Container exited,Saved file,Restarted,Signed in" {
		t.Fatal(got)
	}
	fi, _ := os.Stat(l.path)
	if p.Total != 5 || p.Next != nil || p.File.Size != fi.Size() || p.File.Cap != DefaultCap || p.File.Path != l.path || !p.File.Oldest.Equal(t0.Add(time.Minute)) {
		t.Fatalf("%+v %+v", p, p.File)
	}
	if strings.Join(p.Hosts, ",") != "homelab-01,nas-01,panel" {
		t.Fatal(p.Hosts)
	}
}

func TestEachFilter(t *testing.T) {
	l, _ := logAt(t)
	seed(l)
	for _, c := range []struct {
		q    Query
		want string
	}{
		{Query{Type: "signin"}, "Failed sign-in,Signed in"},
		{Query{Host: "homelab-01"}, "Saved file,Restarted"},
		{Query{Host: PanelHost, Type: "signin"}, "Failed sign-in,Signed in"},
		{Query{Since: t0.Add(3 * time.Minute)}, "Failed sign-in,Container exited,Saved file"},
		{Query{Text: "GRAFANA"}, "Restarted"},          // target, case ignored
		{Query{Text: "45.155"}, "Failed sign-in"},      // IP
		{Query{Text: "exit code"}, "Container exited"}, // detail
		{Query{Text: "system"}, "Container exited"},    // who
		{Query{Text: "nas-01"}, "Container exited"},    // host
		{Query{Text: "saved"}, "Saved file"},           // action
		{Query{Text: "nothing like it"}, ""},           // none
		{Query{Type: "hosts"}, ""},                     // none of that type
		{Query{Before: t0.Add(3 * time.Minute)}, "Restarted,Signed in"},
	} {
		p, _ := l.Page(c.q, 200)
		if got := actions(p.Entries); got != c.want {
			t.Errorf("%+v: %s, want %s", c.q, got, c.want)
		}
		var each []Entry
		l.Each(c.q, func(e Entry) error { each = append(each, e); return nil })
		if got := actions(each); got != c.want {
			t.Errorf("Each %+v: %s, want %s", c.q, got, c.want)
		}
	}
}

// Text JSON escapes is found as well.
func TestSearchEscapedText(t *testing.T) {
	l, _ := logAt(t)
	l.Add(Entry{Type: "files", Action: "Renamed", Target: `C:\data\old`, Detail: `To "new" <now>.`})
	l.Add(Entry{Type: "files", Action: "Other"})
	// A line not written by this package: decoded rather than read field by field.
	f, _ := os.OpenFile(l.path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"action":"Hand","type":"hosts","host":"pi\u002dgarage","time":"2026-12-01T09:00:00Z"}` + "\n")
	f.Close()
	if p, _ := l.Page(Query{Host: "pi-garage", Type: "hosts"}, 10); actions(p.Entries) != "Hand" || !slices.Contains(p.Hosts, "pi-garage") {
		t.Errorf("escaped host: %s %v", actions(p.Entries), p.Hosts)
	}
	for _, q := range []string{`C:\data`, `"new"`, `<now>`, `"NEW" <NOW>`} {
		if p, _ := l.Page(Query{Text: q}, 10); actions(p.Entries) != "Renamed" || p.Total != 1 {
			t.Errorf("%q: %s", q, actions(p.Entries))
		}
	}
}

func TestPagingKeepsTheTotalAndSurvivesATrim(t *testing.T) {
	l, _ := logAt(t)
	for i := 1; i <= 10; i++ {
		l.Add(Entry{Type: "containers", Action: fmt.Sprintf("a%d", i)})
	}
	p1, _ := l.Page(Query{}, 4)
	if actions(p1.Entries) != "a10,a9,a8,a7" || p1.Total != 10 || p1.Next == nil || !p1.Next.Equal(p1.Entries[3].Time) {
		t.Fatalf("page 1: %s %d %v", actions(p1.Entries), p1.Total, p1.Next)
	}
	p2, _ := l.Page(Query{Before: *p1.Next}, 4)
	if actions(p2.Entries) != "a6,a5,a4,a3" || p2.Total != 10 {
		t.Fatalf("page 2: %s", actions(p2.Entries))
	}

	// More entries and a trim between two pages: the oldest half goes, and the next
	// page still starts where the last one ended.
	for i := 11; i <= 20; i++ {
		l.Add(Entry{Type: "containers", Action: fmt.Sprintf("a%d", i)})
	}
	p3, _ := l.Page(Query{}, 4)
	if actions(p3.Entries) != "a20,a19,a18,a17" {
		t.Fatalf("page 1 again: %s", actions(p3.Entries))
	}
	fi, _ := os.Stat(l.path)
	l.cap = fi.Size() + 10
	l.Add(Entry{Type: "containers", Action: "a21"}) // over the cap: trimmed
	all, _ := l.Page(Query{}, 100)
	if all.Total >= 21 || all.Total < 8 || actions(all.Entries[:4]) != "a21,a20,a19,a18" {
		t.Fatalf("after the trim: %s", actions(all.Entries))
	}
	p4, _ := l.Page(Query{Before: *p3.Next}, 4)
	if actions(p4.Entries) != "a16,a15,a14,a13" || p4.Total != all.Total {
		t.Fatalf("page 2 after the trim: %s (%d)", actions(p4.Entries), p4.Total)
	}
	last := all.Entries[len(all.Entries)-1]
	if !all.File.Oldest.Equal(last.Time) {
		t.Fatalf("oldest %v, want %v", all.File.Oldest, last.Time)
	}
}

// Lines cross the reader's chunks, one is longer than a chunk, and the last is
// being written.
func TestScanAcrossChunks(t *testing.T) {
	l, _ := logAt(t)
	l.cap = 1 << 30
	n := 0
	for i := 0; i < 3000; i++ {
		e := Entry{Type: "files", Action: fmt.Sprintf("e%d", i)}
		if i == 1500 {
			e.Detail = strings.Repeat("x", 3*chunk)
		}
		l.Add(e)
		n++
	}
	f, _ := os.OpenFile(l.path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"time":"2026-12-09T00:00:00Z","type":"files","action":"half`)
	f.Close()

	i := n - 1
	err := l.Each(Query{}, func(e Entry) error {
		if want := fmt.Sprintf("e%d", i); e.Action != want {
			return fmt.Errorf("got %s, want %s", e.Action, want)
		}
		if i == 1500 && len(e.Detail) != 3*chunk {
			return fmt.Errorf("the long line came back %d long", len(e.Detail))
		}
		i--
		return nil
	})
	if err != nil || i != -1 {
		t.Fatalf("%v, stopped at %d", err, i)
	}
}

func TestNoFileIsAnEmptyLog(t *testing.T) {
	l, _ := logAt(t)
	p, err := l.Page(Query{}, 10)
	if err != nil || len(p.Entries) != 0 || p.Total != 0 || p.File.Oldest != nil || p.File.Size != 0 {
		t.Fatalf("%+v %v", p, err)
	}
}

// A full log: the plan wants a page well under a second.
func BenchmarkPageFullLog(b *testing.B) {
	dir := b.TempDir()
	l := Open(dir)
	f, _ := os.Create(l.path)
	line := `{"time":"2026-12-01T08:00:00.123456789Z","who":"admin","type":"containers","action":"Restarted","result":"ok","target":"grafana","host":"homelab-01","ip":"203.0.113.24","detail":"Network proxy, 2 containers, something to read."}` + "\n"
	for size := 0; size < DefaultCap; size += len(line) {
		f.WriteString(line)
	}
	f.Close()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if p, _ := l.Page(Query{Text: "nextcloud"}, 200); p.Total != 0 {
			b.Fatal(p.Total)
		}
	}
}

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"docklet/internal/agent"
	"docklet/internal/jobs"
)

// twoHosts is the full harness plus a remote host, nas-02, with a folder "srv".
func twoHosts(t *testing.T) (*harness, *browser, string, string) {
	t.Helper()
	h, _ := fullHarness(t)
	b := h.claim()
	srv := t.TempDir()
	os.MkdirAll(filepath.Join(srv, "data", "logs"), 0o755)
	os.WriteFile(filepath.Join(srv, "data", "a.txt"), []byte("alpha"), 0o644)
	os.WriteFile(filepath.Join(srv, "data", "logs", "b.log"), []byte("bravo bravo"), 0o640)
	a, _ := remoteAgent(t, h, "nas-box", agent.FilesConfig{Roots: []agent.NamedDir{{Name: "srv", Path: srv}}})
	id, _, _ := h.join("nas-02", a, "ENGINE-nas-box")
	return h, b, id, srv
}

func TestCopyBetweenHosts(t *testing.T) {
	h, b, id, srv := twoHosts(t)
	body := map[string]any{"t": "host:files", "dir": "/", "names": []string{"www"}, "to": map[string]any{"host": id, "t": "host:srv", "dir": "/"}}
	r := b.do("POST", "/api/hosts/local/fs/transfer", body)
	if r.status != 202 || r.body["title"] != "Copying www to nas-02:/" || r.body["host"] != "local" {
		t.Fatalf("start: %d %v", r.status, r.body)
	}
	j := waitJob(t, b, r.body["id"].(string))
	if j.State != jobs.Done || j.Message != "Copied www (12 B)" {
		t.Fatalf("done: %+v", j)
	}
	got, err := os.ReadFile(filepath.Join(srv, "www", "index.html"))
	if err != nil || string(got) != "<h1>hi</h1>\n" {
		t.Fatalf("copied file: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "files", "www", "index.html")); err != nil {
		t.Fatal("a copy removed the source")
	}

	// Names already there are asked about first, as on one host.
	r = b.do("POST", "/api/hosts/local/fs/transfer", body)
	if r.status != 409 || r.body["code"] != "exists" || r.body["names"].([]any)[0] != "www" {
		t.Fatalf("conflict: %d %v", r.status, r.body)
	}
	body["conflict"] = "overwrite"
	os.WriteFile(filepath.Join(srv, "www", "index.html"), []byte("changed"), 0o644)
	j = waitJob(t, b, b.do("POST", "/api/hosts/local/fs/transfer", body).body["id"].(string))
	if got, _ := os.ReadFile(filepath.Join(srv, "www", "index.html")); j.State != jobs.Done || string(got) != "<h1>hi</h1>\n" ||
		!strings.Contains(j.Detail, "Replaced 1 item") {
		t.Fatalf("overwrite: %+v %q", j, got)
	}

	es := fileEntries(h)
	if len(es) != 2 || es[0].Action != "Copied www" || es[0].Target != "files:/ → nas-02 · srv:/" || es[0].Host != "homelab-01" {
		t.Fatalf("activity: %+v", es)
	}
}

func TestMoveBetweenHostsDeletesOnlyWhatArrived(t *testing.T) {
	h, b, id, srv := twoHosts(t)
	os.MkdirAll(filepath.Join(h.dir, "files", "archive"), 0o755)
	body := map[string]any{"t": "host:srv", "dir": "/", "names": []string{"data"}, "to": map[string]any{"host": "local", "t": "host:files", "dir": "/archive"}, "move": true}
	r := b.do("POST", "/api/hosts/"+id+"/fs/transfer", body)
	if r.status != 202 {
		t.Fatalf("start: %d %v", r.status, r.body)
	}
	j := waitJob(t, b, r.body["id"].(string))
	if j.State != jobs.Done || j.Message != "Moved data (16 B)" {
		t.Fatalf("done: %+v", j)
	}
	if got, _ := os.ReadFile(filepath.Join(h.dir, "files", "archive", "data", "logs", "b.log")); string(got) != "bravo bravo" {
		t.Fatalf("moved file: %q", got)
	}
	if st, err := os.Stat(filepath.Join(h.dir, "files", "archive", "data", "logs", "b.log")); err != nil || st.Mode().Perm() != 0o640 {
		t.Fatalf("mode: %v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(srv, "data")); !os.IsNotExist(err) {
		t.Fatalf("the source is still there: %v", err)
	}

	// Back again, skipping what's there: data arrives in part, so it stays where it was.
	os.MkdirAll(filepath.Join(srv, "data"), 0o755)
	os.WriteFile(filepath.Join(srv, "data", "a.txt"), []byte("kept"), 0o644)
	body = map[string]any{"t": "host:files", "dir": "/archive", "names": []string{"data"}, "to": map[string]any{"host": id, "t": "host:srv", "dir": "/"}, "move": true, "conflict": "skip"}
	j = waitJob(t, b, b.do("POST", "/api/hosts/local/fs/transfer", body).body["id"].(string))
	if j.State != jobs.Done || !strings.Contains(j.Detail, "Left in place, since parts weren't copied: data.") {
		t.Fatalf("partial move: %+v", j)
	}
	if got, _ := os.ReadFile(filepath.Join(srv, "data", "a.txt")); string(got) != "kept" {
		t.Fatalf("skipped file was replaced: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(srv, "data", "logs", "b.log")); string(got) != "bravo bravo" {
		t.Fatalf("the rest didn't arrive: %q", got)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "files", "archive", "data", "a.txt")); err != nil {
		t.Fatal("a partial move removed the source")
	}
}

func TestTransferRefusals(t *testing.T) {
	_, b, id, _ := twoHosts(t)
	to := func(host, dir string) map[string]any {
		return map[string]any{"host": host, "t": "host:srv", "dir": dir}
	}
	cases := []struct {
		host   string
		body   map[string]any
		status int
		code   string
	}{
		{"local", map[string]any{"t": "host:files", "dir": "/", "names": []string{"www"}, "to": map[string]any{"host": "local", "t": "host:files", "dir": "/x"}}, 400, "same_host"},
		{"local", map[string]any{"t": "host:files", "dir": "/", "names": []string{"www"}, "to": to("nope", "/")}, 404, "no_host"},
		{"local", map[string]any{"t": "host:files", "dir": "/", "names": []string{}, "to": to(id, "/")}, 400, "invalid"},
		{"local", map[string]any{"t": "host:files", "dir": "/", "names": []string{"www"}, "to": to(id, "/missing")}, 404, ""},
		{"local", map[string]any{"t": "host:files", "dir": "/", "names": []string{"gone"}, "to": to(id, "/")}, 404, ""},
		{"local", map[string]any{"t": "host:files", "dir": "/", "names": []string{"../etc"}, "to": to(id, "/")}, 400, "invalid"},
	}
	for i, c := range cases {
		r := b.do("POST", "/api/hosts/"+c.host+"/fs/transfer", c.body)
		if r.status != c.status || (c.code != "" && r.body["code"] != c.code) {
			t.Errorf("case %d: %d %v", i, r.status, r.body)
		}
	}
}

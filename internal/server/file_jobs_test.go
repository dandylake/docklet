package server

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"docklet/internal/activity"
	"docklet/internal/agent"
	"docklet/internal/jobs"
)

func fileEntries(h *harness) []activity.Entry {
	return activity.Open(h.dir).Recent(20, func(e activity.Entry) bool { return e.Type == "files" })
}

func TestFileChangesAreLogged(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	if r := b.do("POST", "/api/hosts/local/fs/mkdir?t=host:files&path=/www/new", nil); r.status != 201 {
		t.Fatalf("mkdir: %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/hosts/local/fs/rename?t=host:files&path=/www/new&name=old", nil); r.status != 201 {
		t.Fatalf("rename: %d", r.status)
	}
	if r := b.do("POST", "/api/hosts/local/fs/chmod?t=host:files&path=/www/old&mode=0750&recursive=1", nil); r.status != 200 {
		t.Fatalf("chmod: %d", r.status)
	}
	// Failures and reads aren't changes.
	if r := b.do("POST", "/api/hosts/local/fs/mkdir?t=host:files&path=/www/old", nil); r.status != 409 {
		t.Fatalf("mkdir again: %d", r.status)
	}
	b.do("GET", "/api/hosts/local/fs/list?t=host:files&path=/", nil)
	es := fileEntries(h)
	if len(es) != 3 {
		t.Fatalf("entries: %+v", es)
	}
	// Newest first.
	if e := es[0]; e.Action != "Changed permissions" || e.Target != "files:/www/old" || e.Detail != "Mode 0750, including everything inside." || e.Host != "homelab-01" {
		t.Fatalf("chmod entry: %+v", e)
	}
	if e := es[1]; e.Action != "Renamed" || e.Detail != "To old." {
		t.Fatalf("rename entry: %+v", e)
	}
	if e := es[2]; e.Action != "Created folder" || e.Target != "files:/www/new" || e.Result != "ok" {
		t.Fatalf("mkdir entry: %+v", e)
	}
}

func TestCopyJob(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	os.MkdirAll(filepath.Join(h.dir, "files", "archive"), 0o755)
	body := map[string]any{"t": "host:files", "dir": "/", "names": []string{"www"}, "to": map[string]any{"t": "host:files", "dir": "/archive"}}
	r := b.do("POST", "/api/hosts/local/fs/copy", body)
	if r.status != 202 || r.body["kind"] != "files" || r.body["title"] != "Copying www to /archive" || r.body["cancellable"] != true {
		t.Fatalf("start: %d %v", r.status, r.body)
	}
	j := waitJob(t, b, r.body["id"].(string))
	if j.State != jobs.Done || j.Message != "Copied www (12 B)" {
		t.Fatalf("done: %+v", j)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "files", "archive", "www", "index.html")); err != nil {
		t.Fatal(err)
	}
	// The second time the names are there: the agent's answer reaches the page as is.
	r = b.do("POST", "/api/hosts/local/fs/copy", body)
	if r.status != 409 || r.body["code"] != "exists" || r.body["names"].([]any)[0] != "www" {
		t.Fatalf("conflict: %d %v", r.status, r.body)
	}
	es := fileEntries(h)
	if len(es) != 1 || es[0].Action != "Copied www" || es[0].Target != "files:/ → files:/archive" || es[0].Result != "ok" {
		t.Fatalf("activity: %+v", es)
	}
}

func TestCancelAFileJob(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	// A sparse 2 GB file: nothing on disk, but slow enough to gzip to cancel midway.
	f, _ := os.Create(filepath.Join(h.dir, "files", "zeros.img"))
	f.Truncate(2 << 30)
	f.Close()
	r := b.do("POST", "/api/hosts/local/fs/compress", map[string]any{"t": "host:files", "dir": "/", "names": []string{"zeros.img"}, "name": "zeros.tar.gz", "format": "tar.gz"})
	if r.status != 202 {
		t.Fatalf("start: %d %v", r.status, r.body)
	}
	id := r.body["id"].(string)
	deadline := time.Now().Add(5 * time.Second)
	for {
		var started bool
		for _, j := range b.jobs(t) {
			started = started || (j.ID == id && j.Progress > 0)
		}
		if started {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no progress")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r := b.do("POST", "/api/jobs/"+id+"/cancel", nil); r.status != 202 {
		t.Fatalf("cancel: %d", r.status)
	}
	if j := waitJob(t, b, id); j.State != jobs.Cancelled {
		t.Fatalf("after cancel: %+v", j)
	}
	// The half-made archive is removed.
	deadline = time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(h.dir, "files", "zeros.tar.gz")); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("partial archive left behind")
		}
		time.Sleep(20 * time.Millisecond)
	}
	es := fileEntries(h)
	if len(es) != 1 || es[0].Result != "cancelled" {
		t.Fatalf("activity: %+v", es)
	}
	// Deletes can't be cancelled.
	r = b.do("POST", "/api/hosts/local/fs/delete", map[string]any{"t": "host:files", "dir": "/", "names": []string{"zeros.img"}})
	if r.body["cancellable"] == true {
		t.Fatalf("delete: %v", r.body)
	}
	if res := b.do("POST", "/api/jobs/"+r.body["id"].(string)+"/cancel", nil); res.status != 409 {
		t.Fatalf("cancelling a delete: %d", res.status)
	}
	raw, _ := json.Marshal(waitJob(t, b, r.body["id"].(string)))
	if j := waitJob(t, b, r.body["id"].(string)); j.State != jobs.Done || j.Message != "Deleted zeros.img" {
		t.Fatalf("delete: %s", raw)
	}
}

func TestUploadThroughThePanel(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	r := b.do("POST", "/api/hosts/local/fs/upload", map[string]any{"t": "host:files", "dir": "/www", "name": "a.txt", "size": 5, "mtime": 1})
	if r.status != 201 || r.body["chunkSize"] != float64(50<<20) {
		t.Fatalf("create: %d %v", r.status, r.body)
	}
	id := r.body["id"].(string)
	if len(fileEntries(h)) != 0 {
		t.Fatal("logged before it finished")
	}
	b.headers = map[string]string{"Upload-Offset": "0"}
	res := b.raw("PATCH", "/api/hosts/local/fs/upload/"+id, "hello")
	res.Body.Close()
	b.headers = map[string]string{}
	if res.StatusCode != 201 {
		t.Fatalf("chunk: %d", res.StatusCode)
	}
	if got, _ := os.ReadFile(filepath.Join(h.dir, "files", "www", "a.txt")); string(got) != "hello" {
		t.Fatalf("content: %q", got)
	}
	es := fileEntries(h)
	if len(es) != 1 || es[0].Action != "Uploaded file" || es[0].Target != "files:/www/a.txt" {
		t.Fatalf("activity: %+v", es)
	}
}

func TestDownloadsThroughThePanel(t *testing.T) {
	h, _ := fullHarness(t)
	b := h.claim()
	os.WriteFile(filepath.Join(h.dir, "files", "cat.png"), []byte("\x89PNG...."), 0o644)
	res := b.raw("GET", "/api/hosts/local/fs/download?t=host:files&inline=1&path=/cat.png", "")
	res.Body.Close()
	if csp := res.Header.Values("Content-Security-Policy"); res.StatusCode != 200 || len(csp) != 1 || csp[0] != "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'" {
		t.Fatalf("preview CSP: %d %q", res.StatusCode, csp)
	}
	if res.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatal("the panel's other headers stay")
	}
	if v := res.Header.Values("X-Content-Type-Options"); len(v) != 1 {
		t.Fatalf("a header both set is sent once: %q", v)
	}
	b.headers = map[string]string{"Range": "bytes=0-3"}
	res = b.raw("GET", "/api/hosts/local/fs/download?t=host:files&path=/cat.png", "")
	b.headers = map[string]string{}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 206 || string(body) != "\x89PNG" {
		t.Fatalf("range through the proxy: %d %q", res.StatusCode, body)
	}
	res = b.raw("GET", "/api/hosts/local/fs/list?t=host:files&path=/", "")
	res.Body.Close()
	if csp := res.Header.Values("Content-Security-Policy"); len(csp) != 1 || !strings.Contains(csp[0], "script-src 'self'") {
		t.Fatalf("API CSP: %q", csp)
	}
}

func TestFileJobSummarySaysWhatWasReplaced(t *testing.T) {
	req := agent.FileJobRequest{Names: []string{"www", "notes.txt"}}
	_, detail := fileJobSummary("copy", req, &agent.FileJobResult{Files: 3, Bytes: 10, Replaced: 2})
	if detail != "Replaced 2 items that were already there." {
		t.Fatalf("%q", detail)
	}
	_, detail = fileJobSummary("extract", req, &agent.FileJobResult{Files: 3, Replaced: 1})
	if detail != "Replaced 1 item that was already there." {
		t.Fatalf("%q", detail)
	}
}

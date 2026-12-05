package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runJob posts a Files job and reads its stream to the end.
func runJob(t *testing.T, a *Agent, op, body string) (int, map[string]any, []FileJobLine) {
	t.Helper()
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("POST", "/fs/"+op, strings.NewReader(body)))
	if w.Code != 200 {
		var m map[string]any
		json.Unmarshal(w.Body.Bytes(), &m)
		return w.Code, m, nil
	}
	var lines []FileJobLine
	sc := bufio.NewScanner(w.Body)
	for sc.Scan() {
		var l FileJobLine
		json.Unmarshal(sc.Bytes(), &l)
		lines = append(lines, l)
	}
	return 200, nil, lines
}

func end(t *testing.T, lines []FileJobLine) *FileJobResult {
	t.Helper()
	if len(lines) == 0 {
		t.Fatal("no lines")
	}
	l := lines[len(lines)-1]
	if l.T != "end" {
		t.Fatalf("ended with %+v", l)
	}
	return l.Result
}

func TestCopyAndMove(t *testing.T) {
	a, root := filesAgent(t)
	os.MkdirAll(filepath.Join(root, "archive"), 0o755)
	code, _, lines := runJob(t, a, "copy", `{"t":"host:files","dir":"/","names":["www","big.log"],"to":{"t":"host:files","dir":"/archive"}}`)
	if code != 200 || lines[0].T != "total" || lines[0].TotalFiles != 2 || lines[0].TotalBytes != 12+2000 {
		t.Fatalf("copy: %d %+v", code, lines)
	}
	if r := end(t, lines); r.Files != 2 || r.Bytes != 2012 {
		t.Fatalf("copy result: %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "archive", "www", "index.html")); string(b) != "<h1>hi</h1>\n" {
		t.Fatalf("copied: %q", b)
	}
	// Again: both are there now, and the answer says which.
	code, m, _ := runJob(t, a, "copy", `{"t":"host:files","dir":"/","names":["www","big.log","blob.bin"],"to":{"t":"host:files","dir":"/archive"}}`)
	if code != 409 || m["code"] != "exists" || m["count"] != 2.0 || m["error"] != "2 items are already there." {
		t.Fatalf("conflict: %d %v", code, m)
	}
	code, _, lines = runJob(t, a, "copy", `{"t":"host:files","dir":"/","names":["www","blob.bin"],"to":{"t":"host:files","dir":"/archive"},"conflict":"skip"}`)
	if r := end(t, lines); code != 200 || r.Files != 1 || len(r.Skipped) != 1 || r.Skipped[0].Name != "www/index.html" || r.Replaced != 0 {
		t.Fatalf("skip: %+v", r)
	}
	// Overwriting counts what was there: www and blob.bin, not big.log.
	code, _, lines = runJob(t, a, "copy", `{"t":"host:files","dir":"/","names":["www","blob.bin","big.log"],"to":{"t":"host:files","dir":"/archive"},"conflict":"overwrite"}`)
	if r := end(t, lines); code != 200 || r.Replaced != 3 {
		t.Fatalf("overwrite: %+v", r)
	}
	for body, want := range map[string]string{
		`{"t":"host:files","dir":"/","names":["www"],"to":{"t":"host:files","dir":"/www"}}`:      "into_itself",
		`{"t":"host:files","dir":"/","names":["www"],"to":{"t":"host:files","dir":"/"}}`:         "same_folder",
		`{"t":"host:files","dir":"/","names":["../x"],"to":{"t":"host:files","dir":"/archive"}}`: "invalid",
		`{"t":"host:files","dir":"/","names":["nope"],"to":{"t":"host:files","dir":"/archive"}}`: "not_found",
		`{"t":"host:files","dir":"/","names":["www"]}`:                                           "invalid",
		`{"t":"host:files","dir":"/","names":["www"],"to":{"t":"host:files","dir":"/big.log"}}`:  "not_dir",
	} {
		if _, m, _ := runJob(t, a, "copy", body); m["code"] != want {
			t.Errorf("%s: %v", body, m)
		}
	}

	// Move inside the location is a rename; across locations it copies and removes.
	code, _, lines = runJob(t, a, "move", `{"t":"host:files","dir":"/archive","names":["big.log"],"to":{"t":"host:files","dir":"/www"}}`)
	if r := end(t, lines); code != 200 || r.Files != 1 || r.Replaced != 0 {
		t.Fatalf("move: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, "www", "big.log")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "archive", "big.log")); err == nil {
		t.Fatal("moved file still there")
	}
	code, _, lines = runJob(t, a, "move", `{"t":"host:files","dir":"/www","names":["big.log"],"to":{"t":"ctr:nginx-proxy","dir":"/tmp"}}`)
	if r := end(t, lines); code != 200 || r.Files != 1 || len(r.Kept) != 0 {
		t.Fatalf("move to a container: %d %+v", code, lines)
	}
	if _, err := os.Stat(filepath.Join(root, "www", "big.log")); err == nil {
		t.Fatal("moved out but still here")
	}
	if w, m := req(t, a, "GET", "/fs/stat?t=ctr:nginx-proxy&path=/tmp/big.log", ""); w.Code != 200 || m["size"] != 2000.0 {
		t.Fatalf("in the container: %v", m)
	}
}

func TestDeleteCompressExtract(t *testing.T) {
	a, root := filesAgent(t)
	code, _, lines := runJob(t, a, "compress", `{"t":"host:files","dir":"/","names":["www","big.log"],"name":"site.zip","format":"zip"}`)
	if r := end(t, lines); code != 200 || r.Output != "/site.zip" || r.Files != 2 {
		t.Fatalf("compress: %d %+v", code, lines)
	}
	if _, m, _ := runJob(t, a, "compress", `{"t":"host:files","dir":"/","names":["www"],"name":"site.zip","format":"zip"}`); m["code"] != "exists" {
		t.Fatalf("compress over an archive: %v", m)
	}
	if _, m, _ := runJob(t, a, "compress", `{"t":"host:files","dir":"/","names":["www"],"name":"s.7z","format":"7z"}`); m["code"] != "invalid" {
		t.Fatalf("unknown format: %v", m)
	}

	// Stat says what the archive holds, for the Extract dialog.
	if w, m := req(t, a, "GET", "/fs/stat?t=host:files&path=/site.zip&archive=1", ""); w.Code != 200 || fmt.Sprint(m["archive"]) != "map[dirs:1 files:2 format:zip size:2012]" {
		t.Fatalf("archive stat: %d %v", w.Code, m)
	}
	os.WriteFile(filepath.Join(root, "fake.zip"), []byte("not a zip"), 0o644)
	if _, m := req(t, a, "GET", "/fs/stat?t=host:files&path=/fake.zip&archive=1", ""); !strings.Contains(fmt.Sprint(m["archive"]), "damaged") {
		t.Fatalf("damaged archive stat: %v", m)
	}

	// Extracting next to the originals asks first, then overwrites or goes into a folder.
	if _, m, _ := runJob(t, a, "extract", `{"t":"host:files","dir":"/","names":["site.zip"]}`); m["code"] != "exists" || m["count"] != 2.0 {
		t.Fatalf("extract over the originals: %v", m)
	}
	code, _, lines = runJob(t, a, "extract", `{"t":"host:files","dir":"/","names":["site.zip"],"name":"site"}`)
	if r := end(t, lines); code != 200 || r.Files != 2 || r.Output != "/site" || lines[0].TotalBytes != 2012 {
		t.Fatalf("extract into a folder: %d %+v", code, lines)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "site", "www", "index.html")); string(b) != "<h1>hi</h1>\n" {
		t.Fatalf("extracted: %q", b)
	}
	code, _, lines = runJob(t, a, "extract", `{"t":"host:files","dir":"/","names":["site.zip"],"conflict":"overwrite"}`)
	if r := end(t, lines); code != 200 || r.Files != 2 || r.Replaced != 2 {
		t.Fatalf("extract, overwriting: %+v", lines)
	}
	if _, m, _ := runJob(t, a, "extract", `{"t":"host:files","dir":"/","names":["big.log"]}`); m["code"] != "not_archive" {
		t.Fatalf("not an archive: %v", m)
	}
	os.WriteFile(filepath.Join(root, "fake.zip"), []byte("nope"), 0o644)
	if _, m, _ := runJob(t, a, "extract", `{"t":"host:files","dir":"/","names":["fake.zip"],"name":"x"}`); m["code"] != "bad_archive" {
		t.Fatalf("damaged archive: %v", m)
	}

	code, _, lines = runJob(t, a, "delete", `{"t":"host:files","dir":"/","names":["site","site.zip","nope"]}`)
	r := end(t, lines)
	if code != 200 || r.Files != 2 || len(r.Failed) != 1 || r.Failed[0].Name != "nope" || r.Failed[0].Error != "/nope isn't there." {
		t.Fatalf("delete: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(root, "site")); err == nil {
		t.Fatal("not deleted")
	}
}

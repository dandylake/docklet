package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func startUpload(t *testing.T, a *Agent, body string) (int, UploadState, map[string]any) {
	t.Helper()
	w, m := req(t, a, "POST", "/fs/upload", body)
	var st UploadState
	json.Unmarshal(w.Body.Bytes(), &st)
	return w.Code, st, m
}

// chunk sends data at offset; Content-Length is set from data unless length >= 0.
func chunk(t *testing.T, a *Agent, id string, offset int64, body io.Reader, length int64) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("PATCH", "/fs/upload/"+id, body)
	r.ContentLength = length
	r.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))
	a.ServeHTTP(w, r)
	var m map[string]any
	json.Unmarshal(w.Body.Bytes(), &m)
	return w, m
}

func send(t *testing.T, a *Agent, id string, offset int64, data string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	return chunk(t, a, id, offset, strings.NewReader(data), int64(len(data)))
}

func head(t *testing.T, a *Agent, id string) (int, string) {
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("HEAD", "/fs/upload/"+id, nil))
	return w.Code, w.Header().Get("Upload-Offset")
}

const content = "0123456789abcdefghij" // 20 bytes: chunks of 8, 8 and 4

func TestUploadInChunks(t *testing.T) {
	a, root := filesAgent(t)
	code, st, _ := startUpload(t, a, `{"t":"host:files","dir":"/www","name":"notes.txt","size":20,"mtime":1700000000000}`)
	if code != 201 || st.Offset != 0 || st.ChunkSize != 8 || st.ID == "" {
		t.Fatalf("create: %d %+v", code, st)
	}
	partial := filepath.Join(root, "www", ".docklet-upload-"+st.ID)
	if _, err := os.Stat(partial); err != nil {
		t.Fatal("no partial file next to the target")
	}
	if w, m := send(t, a, st.ID, 0, content[:8]); w.Code != 200 || m["offset"] != 8.0 || w.Header().Get("Upload-Offset") != "8" {
		t.Fatalf("chunk 1: %d %v", w.Code, m)
	}
	// Wrong offsets are refused and say where the upload is.
	if w, m := send(t, a, st.ID, 0, content[:8]); w.Code != 409 || m["code"] != "offset" || m["offset"] != 8.0 {
		t.Fatalf("repeated chunk: %d %v", w.Code, m)
	}
	if w, _ := send(t, a, st.ID, 12, content[12:16]); w.Code != 409 {
		t.Fatalf("gap: %d", w.Code)
	}
	// Oversized chunks, chunks past the end, and chunks without a length.
	if w, m := send(t, a, st.ID, 8, content[8:17]); w.Code != 413 || m["code"] != "chunk_too_large" {
		t.Fatalf("oversized: %d %v", w.Code, m)
	}
	if w, _ := chunk(t, a, st.ID, 8, strings.NewReader("x"), -1); w.Code != 411 {
		t.Fatalf("no length: %d", w.Code)
	}
	send(t, a, st.ID, 8, content[8:16])
	if w, m := send(t, a, st.ID, 16, content[16:]+"xxxx"); w.Code != 413 || m["code"] != "past_end" {
		t.Fatalf("past the end: %d %v", w.Code, m)
	}
	if _, err := os.Stat(filepath.Join(root, "www", "notes.txt")); err == nil {
		t.Fatal("the target appeared before the last chunk")
	}
	w, m := send(t, a, st.ID, 16, content[16:])
	entry, _ := m["entry"].(map[string]any)
	if w.Code != 201 || m["done"] != true || entry["name"] != "notes.txt" || entry["perm"] != "-rw-r--r--" ||
		w.Header().Get(HeaderUploadedT) != "host:files" || w.Header().Get(HeaderUploadedPath) != "/www/notes.txt" || w.Header().Get(HeaderUploadedReplaced) != "" {
		t.Fatalf("last chunk: %d %v %v", w.Code, m, w.Header())
	}
	if b, _ := os.ReadFile(filepath.Join(root, "www", "notes.txt")); string(b) != content {
		t.Fatalf("content: %q", b)
	}
	if _, err := os.Stat(partial); err == nil {
		t.Fatal("partial file left")
	}
	if w, m := send(t, a, st.ID, 20, "x"); w.Code != 404 || m["code"] != "no_upload" {
		t.Fatalf("after finishing: %d %v", w.Code, m)
	}
}

// cut is a body that breaks after n bytes, like a dropped connection.
type cut struct {
	r io.Reader
	n int
}

func (c *cut) Read(p []byte) (int, error) {
	if c.n <= 0 {
		return 0, errors.New("connection reset")
	}
	if len(p) > c.n {
		p = p[:c.n]
	}
	n, err := c.r.Read(p)
	c.n -= n
	return n, err
}

func TestUploadResumes(t *testing.T) {
	a, root := filesAgent(t)
	_, st, _ := startUpload(t, a, `{"t":"host:files","dir":"/","name":"photos/2026/a.jpg","size":20,"mtime":5}`)
	if fi, err := os.Stat(filepath.Join(root, "photos", "2026")); err != nil || !fi.IsDir() {
		t.Fatal("folders of a dropped folder are made")
	}
	send(t, a, st.ID, 0, content[:8])
	// The second chunk drops after 3 bytes: those are kept.
	if w, _ := chunk(t, a, st.ID, 8, &cut{strings.NewReader(content[8:16]), 3}, 8); w.Code != 400 {
		t.Fatalf("cut chunk: %d", w.Code)
	}
	if code, off := head(t, a, st.ID); code != 200 || off != "11" {
		t.Fatalf("HEAD after a cut: %d %s", code, off)
	}
	// After a reload the page picks the same file again: same session, same offset.
	code, again, _ := startUpload(t, a, `{"t":"host:files","dir":"/","name":"photos/2026/a.jpg","size":20,"mtime":5}`)
	if code != 201 || again.ID != st.ID || again.Offset != 11 {
		t.Fatalf("re-pick: %d %+v", code, again)
	}
	// A different file of the same name is a new upload.
	if _, other, _ := startUpload(t, a, `{"t":"host:files","dir":"/","name":"photos/2026/a.jpg","size":20,"mtime":6}`); other.ID == st.ID {
		t.Fatal("a changed file resumed")
	}
	// Docklet restarts: the session is read back from the state folder.
	b, _ := fakeAgent(t)
	b.dc = a.dc
	b.EnableFiles(a.fs.cfg)
	send(t, b, st.ID, 11, content[11:19])
	if w, _ := send(t, b, st.ID, 19, content[19:]); w.Code != 201 {
		t.Fatalf("finish after a restart: %d", w.Code)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "photos", "2026", "a.jpg")); string(got) != content {
		t.Fatalf("content: %q", got)
	}
}

func TestUploadOverwriteAndCancel(t *testing.T) {
	a, root := filesAgent(t)
	target := filepath.Join(root, "www", "index.html")
	os.Chmod(target, 0o640)
	code, _, m := startUpload(t, a, `{"t":"host:files","dir":"/www","name":"index.html","size":4,"mtime":1}`)
	if code != 409 || m["code"] != "exists" {
		t.Fatalf("over an existing file: %d %v", code, m)
	}
	_, st, _ := startUpload(t, a, `{"t":"host:files","dir":"/www","name":"index.html","size":4,"mtime":1,"overwrite":true}`)
	send(t, a, st.ID, 0, "ne")
	if b, _ := os.ReadFile(target); string(b) != "<h1>hi</h1>\n" {
		t.Fatal("the old file changed before the upload finished")
	}
	if w, _ := send(t, a, st.ID, 2, "w\n"); w.Header().Get(HeaderUploadedReplaced) != "1" {
		t.Fatalf("the finishing chunk doesn't say it replaced a file: %v", w.Header())
	}
	fi, _ := os.Stat(target)
	if b, _ := os.ReadFile(target); string(b) != "new\n" || fi.Mode().Perm() != 0o640 {
		t.Fatalf("replaced: %q %v", b, fi.Mode())
	}
	for body, want := range map[string]string{
		`{"t":"host:files","dir":"/","name":"www","size":4}`:               "is_dir",
		`{"t":"host:files","dir":"/","name":"../x","size":4}`:              "invalid",
		`{"t":"host:files","dir":"/","name":".docklet-upload-x","size":4}`: "invalid",
		`{"t":"host:files","dir":"/","name":"x","size":-1}`:                "invalid",
		`{"t":"host:files","dir":"/","name":"x","size":1000000000000000}`:  "no_space",
		`{"t":"host:files","dir":"/www/index.html","name":"x","size":1}`:   "not_dir",
	} {
		if _, _, m := startUpload(t, a, body); m["code"] != want {
			t.Errorf("%s: %v", body, m)
		}
	}
	// Cancelling removes what arrived.
	_, st, _ = startUpload(t, a, `{"t":"host:files","dir":"/","name":"big.bin","size":20}`)
	send(t, a, st.ID, 0, content[:8])
	if w, _ := req(t, a, "DELETE", "/fs/upload/"+st.ID, ""); w.Code != 204 {
		t.Fatalf("cancel: %d", w.Code)
	}
	if code, _ := head(t, a, st.ID); code != 404 {
		t.Fatalf("HEAD after cancel: %d", code)
	}
	if _, err := os.Stat(filepath.Join(root, ".docklet-upload-"+st.ID)); err == nil {
		t.Fatal("partial left after cancel")
	}
	// An empty file is done at once.
	code, st, _ = startUpload(t, a, `{"t":"host:files","dir":"/","name":"empty.txt","size":0}`)
	if code != 201 || !st.Done || st.Entry == nil || st.Entry.Size != 0 {
		t.Fatalf("empty file: %d %+v", code, st)
	}
}

func TestUploadsExpire(t *testing.T) {
	a, root := filesAgent(t)
	_, st, _ := startUpload(t, a, `{"t":"host:files","dir":"/","name":"old.bin","size":20}`)
	send(t, a, st.ID, 0, content[:8])
	_, staged, _ := startUpload(t, a, `{"t":"ctr:nginx-proxy","dir":"/tmp","name":"old.bin","size":20}`)
	send(t, a, staged.ID, 0, content[:8])
	a.uploads().Now = func() time.Time { return time.Now().Add(23 * time.Hour) }
	if len(a.uploads().Expired()) != 0 {
		t.Fatal("expired too soon")
	}
	a.uploads().Now = func() time.Time { return time.Now().Add(25 * time.Hour) }
	ctx, cancel := contextWithCancel()
	cancel()
	a.reapUploads(ctx)
	if code, _ := head(t, a, st.ID); code != 404 {
		t.Fatal("expired upload still there")
	}
	if _, err := os.Stat(filepath.Join(root, ".docklet-upload-"+st.ID)); err == nil {
		t.Fatal("expired partial left")
	}
	if _, err := os.Stat(a.uploads().StagedPath(staged.ID)); err == nil {
		t.Fatal("expired staged bytes left")
	}
}

func TestUploadIntoAContainer(t *testing.T) {
	a, _ := filesAgent(t)
	_, st, _ := startUpload(t, a, `{"t":"ctr:nginx-proxy","dir":"/usr/share/nginx/html","name":"new.html","size":20}`)
	if _, err := os.Stat(a.uploads().StagedPath(st.ID)); err != nil {
		t.Fatal("container uploads are staged in the state folder")
	}
	send(t, a, st.ID, 0, content[:8])
	send(t, a, st.ID, 8, content[8:16])
	if w, m := send(t, a, st.ID, 16, content[16:]); w.Code != 201 {
		t.Fatalf("finish: %d %v", w.Code, m)
	}
	w, m := req(t, a, "GET", "/fs/read?t=ctr:nginx-proxy&path=/usr/share/nginx/html/new.html", "")
	if w.Code != 200 || m["text"] != content || m["entry"].(map[string]any)["uid"] != 0.0 {
		t.Fatalf("in the container: %v", m)
	}
	if _, err := os.Stat(a.uploads().StagedPath(st.ID)); err == nil {
		t.Fatal("staged bytes left")
	}
}

func contextWithCancel() (context.Context, context.CancelFunc) {
	return context.WithCancel(context.Background())
}

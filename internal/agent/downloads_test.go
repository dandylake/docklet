package agent

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func get(t *testing.T, a *Agent, target string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", target, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	a.ServeHTTP(w, r)
	return w
}

func zipNames(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	var n []string
	for _, f := range zr.File {
		n = append(n, f.Name)
	}
	sort.Strings(n)
	return strings.Join(n, " ")
}

func tgzNames(t *testing.T, b []byte) string {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	var n []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		n = append(n, h.Name)
	}
	sort.Strings(n)
	return strings.Join(n, " ")
}

func TestDownloadAFile(t *testing.T) {
	a, root := filesAgent(t)
	w := get(t, a, "/fs/download?t=host:files&path=/www/index.html")
	h := w.Header()
	if w.Code != 200 || w.Body.String() != "<h1>hi</h1>\n" || h.Get("Content-Type") != "application/octet-stream" ||
		h.Get("Content-Disposition") != `attachment; filename=index.html` || h.Get("Content-Security-Policy") != cspDownload ||
		h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Accept-Ranges") != "bytes" || h.Get("ETag") == "" {
		t.Fatalf("download: %d %v", w.Code, h)
	}
	etag := h.Get("ETag")
	if w := get(t, a, "/fs/download?t=host:files&path=/www/index.html", "Range", "bytes=1-3"); w.Code != 206 || w.Body.String() != "h1>" {
		t.Fatalf("range: %d %q", w.Code, w.Body)
	}
	if w := get(t, a, "/fs/download?t=host:files&path=/www/index.html", "If-None-Match", etag); w.Code != 304 {
		t.Fatalf("unchanged: %d", w.Code)
	}
	// Resuming after the file changed starts over: If-Range doesn't match.
	os.WriteFile(filepath.Join(root, "www", "index.html"), []byte("<h1>changed</h1>\n"), 0o644)
	if w := get(t, a, "/fs/download?t=host:files&path=/www/index.html", "Range", "bytes=1-3", "If-Range", etag); w.Code != 200 {
		t.Fatalf("changed since: %d", w.Code)
	}
	os.WriteFile(filepath.Join(root, "Résumé 2026.txt"), []byte("x"), 0o644)
	if d := get(t, a, "/fs/download?t=host:files&path=/R%C3%A9sum%C3%A9%202026.txt").Header().Get("Content-Disposition"); d != `attachment; filename*=utf-8''R%C3%A9sum%C3%A9%202026.txt` {
		t.Fatalf("non-ASCII name: %s", d)
	}
	if w := get(t, a, "/fs/download?t=host:files&path=/nope"); w.Code != 404 {
		t.Fatalf("missing: %d", w.Code)
	}
}

func TestPreviews(t *testing.T) {
	a, root := filesAgent(t)
	for name, body := range map[string]string{"cat.png": "\x89PNG", "doc.pdf": "%PDF-1.7", "page.html": "<script>alert(1)</script>", "img.svg": "<svg/>"} {
		os.WriteFile(filepath.Join(root, name), []byte(body), 0o644)
	}
	for name, want := range map[string][3]string{
		"cat.png":   {"image/png", "inline; filename=cat.png", cspPreview},
		"img.svg":   {"image/svg+xml", "inline; filename=img.svg", cspPreview},
		"doc.pdf":   {"application/pdf", "inline; filename=doc.pdf", cspPDF},
		"page.html": {"application/octet-stream", "attachment; filename=page.html", cspDownload},
	} {
		h := get(t, a, "/fs/download?t=host:files&inline=1&path=/"+name).Header()
		if got := [3]string{h.Get("Content-Type"), h.Get("Content-Disposition"), h.Get("Content-Security-Policy")}; got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	if !strings.HasPrefix(cspPreview, "sandbox") || !strings.HasPrefix(cspDownload, "sandbox") {
		t.Fatal("previews and downloads are sandboxed")
	}
}

func TestDownloadFoldersAndSelections(t *testing.T) {
	a, _ := filesAgent(t)
	w := get(t, a, "/fs/download?t=host:files&path=/www")
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" || w.Header().Get("Content-Disposition") != "attachment; filename=www.zip" {
		t.Fatalf("folder: %d %v", w.Code, w.Header())
	}
	if got := zipNames(t, w.Body.Bytes()); got != "www/ www/index.html" {
		t.Fatalf("folder zip: %s", got)
	}
	w = get(t, a, "/fs/download?t=host:files&dir=/&name=www&name=big.log&format=tar.gz")
	if w.Header().Get("Content-Disposition") != "attachment; filename=files.tar.gz" {
		t.Fatalf("selection name: %v", w.Header())
	}
	if got := tgzNames(t, w.Body.Bytes()); got != "big.log www/ www/index.html" {
		t.Fatalf("selection: %s", got)
	}
	// The whole location, named after it; partial uploads left out.
	_, st, _ := startUpload(t, a, `{"t":"host:files","dir":"/","name":"up.bin","size":20}`)
	w = get(t, a, "/fs/download?t=host:files&path=/&format=tar")
	if w.Header().Get("Content-Disposition") != "attachment; filename=files.tar" || strings.Contains(w.Body.String(), st.ID) {
		t.Fatalf("root: %v", w.Header())
	}
	for target, code := range map[string]int{
		"/fs/download?t=host:files&dir=/&name=../etc": 400,
		"/fs/download?t=host:files&dir=/&name=nope":   404,
		"/fs/download?t=host:files&path=/&format=rar": 400,
	} {
		if w := get(t, a, target); w.Code != code {
			t.Errorf("%s: %d", target, w.Code)
		}
	}
}

func TestDownloadFromAContainer(t *testing.T) {
	a, _ := filesAgent(t)
	w := get(t, a, "/fs/download?t=ctr:nginx-proxy&path=/etc/nginx/nginx.conf", "Range", "bytes=0-3")
	if w.Code != 200 || w.Header().Get("Accept-Ranges") != "none" || !strings.HasPrefix(w.Body.String(), "user nginx;") ||
		w.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
		t.Fatalf("container file: %d %v %q", w.Code, w.Header(), w.Body)
	}
	if w := get(t, a, "/fs/download?t=ctr:nginx-proxy&path=/etc/nginx&format=tar.gz"); w.Code != 200 || !strings.Contains(tgzNames(t, w.Body.Bytes()), "nginx/conf.d/default.conf") {
		t.Fatalf("container folder: %d", w.Code)
	}
}

func TestVolumeBackups(t *testing.T) {
	a, _ := filesAgent(t)
	vd := t.TempDir()
	for _, v := range []string{"pg_data", "grafana_data"} {
		os.MkdirAll(filepath.Join(vd, v, "_data", "sub"), 0o755)
		os.WriteFile(filepath.Join(vd, v, "_data", "sub", v+".txt"), []byte(v), 0o644)
	}
	a.fs.cfg.VolumesDir = vd
	w := get(t, a, "/volumes/pg_data/backup")
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment; filename=pg_data-") {
		t.Fatalf("backup: %d %v", w.Code, w.Header())
	}
	if got := tgzNames(t, w.Body.Bytes()); got != "sub/ sub/pg_data.txt" {
		t.Fatalf("one volume: %s", got)
	}
	w = get(t, a, "/volumes/backup?name=pg_data&name=grafana_data")
	if got := tgzNames(t, w.Body.Bytes()); got != "grafana_data/ grafana_data/sub/ grafana_data/sub/grafana_data.txt pg_data/ pg_data/sub/ pg_data/sub/pg_data.txt" {
		t.Fatalf("several volumes: %s", got)
	}
	if w := get(t, a, "/volumes/nope/backup"); w.Code != 404 {
		t.Fatalf("missing volume: %d", w.Code)
	}
}

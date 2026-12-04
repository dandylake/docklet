package agent

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"docklet/internal/files"
	"docklet/internal/httpx"
)

func (a *Agent) downloadRoutes() {
	a.mux.HandleFunc("GET /fs/download", a.handleDownload)
	a.mux.HandleFunc("GET /volumes/{name}/backup", a.handleBackup)
	a.mux.HandleFunc("GET /volumes/backup", a.handleBackup)
}

// Content Security Policies for what Downloads serve. Everything is sandboxed: a
// file can't run script with the panel's origin. PDFs are the exception: browsers'
// PDF viewers refuse sandboxed documents, so they get a policy that only lets the
// viewer show the file.
const (
	cspDownload = "sandbox; default-src 'none'"
	cspPreview  = "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'"
	cspPDF      = "default-src 'none'; object-src 'self'; frame-ancestors 'self'"
)

// previewTypes are the files Open shows in a browser tab (inline=1), by extension.
// Anything else downloads.
var previewTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon", ".svg": "image/svg+xml",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".ogv": "video/ogg", ".mov": "video/quicktime",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac", ".ogg": "audio/ogg", ".oga": "audio/ogg",
	".opus": "audio/ogg", ".wav": "audio/wav", ".flac": "audio/flac",
	".pdf": "application/pdf",
}

// PreviewType is the content type a file is previewed as, or "" if it downloads.
func PreviewType(name string) string { return previewTypes[strings.ToLower(path.Ext(name))] }

var archiveTypes = map[files.Format]string{files.Zip: "application/zip", files.TarGz: "application/gzip", files.Tar: "application/x-tar"}

// handleDownload serves GET /fs/download:
//   - path=<file>: the file, with Range and ETag where the location can seek;
//     inline=1 previews images, video, audio and PDF;
//   - path=<folder>, or dir=<folder>&name=a&name=b: an archive streamed as it's made,
//     format=zip (default), tar.gz or tar.
func (a *Agent) handleDownload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	loc, err := a.openLocation(r.Context(), q.Get("t"))
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	defer loc.done()
	format := files.Format(q.Get("format"))
	if format == "" {
		format = files.Zip
	}
	if !files.Writable(format) {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Downloads are zip, tar.gz or tar."))
		return
	}
	if names := q["name"]; len(names) > 0 {
		dir, err := files.Clean(q.Get("dir"))
		if err != nil {
			httpx.Fail(w, fsError(err))
			return
		}
		for _, n := range names {
			if files.ValidName(n) != nil {
				httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Items are names in one folder, not paths."))
				return
			}
			if _, err := loc.Stat(r.Context(), path.Join(dir, n)); err != nil {
				httpx.Fail(w, fsError(err))
				return
			}
		}
		base := path.Base(dir)
		if len(names) == 1 {
			base = names[0]
		} else if dir == "/" {
			base = loc.ref.Name
		}
		streamArchive(w, r, format, base, []archivePart{{loc: loc, dir: dir, names: names}})
		return
	}
	p, err := files.Clean(q.Get("path"))
	if err != nil {
		httpx.Fail(w, fsError(err))
		return
	}
	e, err := loc.Stat(r.Context(), p)
	if err != nil {
		httpx.Fail(w, fsError(err))
		return
	}
	if e.IsDir() {
		part := archivePart{loc: loc, dir: path.Dir(p), names: []string{path.Base(p)}}
		base := path.Base(p)
		if p == "/" {
			names, err := rootNames(r.Context(), loc, "/")
			if err != nil {
				httpx.Fail(w, fsError(err))
				return
			}
			part, base = archivePart{loc: loc, dir: "/", names: names}, loc.ref.Name
		}
		streamArchive(w, r, format, base, []archivePart{part})
		return
	}
	a.serveFile(w, r, loc, p, q.Get("inline") == "1")
}

func (a *Agent) serveFile(w http.ResponseWriter, r *http.Request, loc *opened, p string, inline bool) {
	rc, e, err := loc.Open(r.Context(), p)
	if err != nil {
		httpx.Fail(w, fsError(err))
		return
	}
	defer rc.Close()
	h := w.Header()
	name := path.Base(p)
	ctype, disp, csp := "application/octet-stream", "attachment", cspDownload
	if t := PreviewType(name); inline && t != "" {
		ctype, disp, csp = t, "inline", cspPreview
		if t == "application/pdf" {
			csp = cspPDF
		}
	}
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
	h.Set("Content-Security-Policy", csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-cache")
	etag := fmt.Sprintf(`"%x-%x"`, e.Size, e.MTimeNS)
	h.Set("ETag", etag)
	if rs, ok := rc.(io.ReadSeeker); ok {
		// Range, If-Range, If-None-Match and HEAD.
		http.ServeContent(w, r, "", time.Unix(0, e.MTimeNS), rs)
		return
	}
	// Containers stream through Docker's archive API: whole files only.
	if inm := r.Header.Get("If-None-Match"); inm != "" && strings.Contains(inm, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Accept-Ranges", "none")
	h.Set("Content-Length", strconv.FormatInt(e.Size, 10))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	if _, err := io.Copy(w, rc); err != nil {
		panic(http.ErrAbortHandler) // cut the connection: a short file mustn't look complete
	}
}

// archivePart is items to put in an archive, under prefix when set.
type archivePart struct {
	loc    files.Location
	dir    string
	names  []string
	prefix string
}

// streamArchive sends parts as one archive, starting at once so a proxy never sees a
// silent response. A failure midway cuts the connection, so the browser reports the
// download as failed rather than saving a short archive.
func streamArchive(w http.ResponseWriter, r *http.Request, f files.Format, base string, parts []archivePart) {
	h := w.Header()
	h.Set("Content-Type", archiveTypes[f])
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": base + "." + string(f)}))
	h.Set("Content-Security-Policy", cspDownload)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	httpx.Flush(w)
	if r.Method == http.MethodHead {
		return
	}
	ctx := r.Context()
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(mergeTar(ctx, pw, parts)) }()
	err := files.FromTar(ctx, flushWriter{w}, pr, f)
	pr.CloseWithError(err)
	if err != nil {
		panic(http.ErrAbortHandler)
	}
}

// flushWriter flushes after each write, so the download moves steadily.
type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(b []byte) (int, error) {
	n, err := f.w.Write(b)
	httpx.Flush(f.w)
	return n, err
}

// mergeTar writes the parts' tar streams as one, each under its prefix.
func mergeTar(ctx context.Context, w io.Writer, parts []archivePart) error {
	tw := tar.NewWriter(w)
	for _, p := range parts {
		if p.prefix != "" {
			if err := tw.WriteHeader(&tar.Header{Name: p.prefix + "/", Typeflag: tar.TypeDir, Mode: 0o755, ModTime: time.Now()}); err != nil {
				return err
			}
		}
		if len(p.names) == 0 {
			continue
		}
		rc, err := p.loc.TarOut(ctx, p.dir, p.names)
		if err != nil {
			return err
		}
		tr := tar.NewReader(rc)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				rc.Close()
				return err
			}
			if p.prefix != "" {
				hdr.Name = p.prefix + "/" + hdr.Name
				if hdr.Typeflag == tar.TypeLink {
					hdr.Linkname = p.prefix + "/" + hdr.Linkname
				}
			}
			if err := tw.WriteHeader(hdr); err != nil {
				rc.Close()
				return err
			}
			if _, err := io.Copy(tw, tr); err != nil {
				rc.Close()
				return err
			}
		}
		rc.Close()
	}
	return tw.Close()
}

// rootNames lists a folder's items, for archiving all of it.
func rootNames(ctx context.Context, loc files.Location, dir string) ([]string, error) {
	es, err := loc.List(ctx, dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(es))
	for _, e := range es {
		if !strings.HasPrefix(e.Name, files.PartialPrefix) {
			names = append(names, e.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}

// handleBackup serves a volume as .tar.gz: GET /volumes/{name}/backup has its contents
// at the top; GET /volumes/backup?name=a&name=b has a folder per volume.
func (a *Agent) handleBackup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	names := r.URL.Query()["name"]
	single := r.PathValue("name") != ""
	if single {
		names = []string{r.PathValue("name")}
	}
	if len(names) == 0 {
		httpx.Fail(w, httpx.Errorf(http.StatusBadRequest, "invalid", "Choose the volumes to back up."))
		return
	}
	var parts []archivePart
	for _, n := range names {
		loc, err := a.openLocation(ctx, "vol:"+n)
		if err != nil {
			httpx.Fail(w, err)
			return
		}
		defer loc.done()
		items, err := rootNames(ctx, loc, "/")
		if err != nil {
			httpx.Fail(w, fsError(err))
			return
		}
		part := archivePart{loc: loc, dir: "/", names: items}
		if !single {
			part.prefix = n
		}
		parts = append(parts, part)
	}
	base := "volumes-" + time.Now().Format("2006-01-02")
	if single {
		base = names[0] + "-" + time.Now().Format("2006-01-02")
	}
	streamArchive(w, r, files.TarGz, base, parts)
}

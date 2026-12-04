package files

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"
)

// Conflict says what TarIn does when an item already exists.
type Conflict int

const (
	Overwrite Conflict = iota // replace files; folders merge
	Skip                      // keep what's there
	Fail                      // stop with ErrExists
)

// TarInOptions controls TarIn.
type TarInOptions struct {
	Conflict Conflict
	// KeepOwner keeps the owner and group in the stream (copy and move). Otherwise
	// new items take the folder's owner (host folders and volumes) or root's
	// (containers): uploads and extracted archives.
	KeepOwner bool
	// Progress, when set, is called with the bytes written so far.
	Progress func(bytes int64)
}

// Skipped is an entry TarIn left out, and why.
type Skipped struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// TarInResult reports what TarIn wrote.
type TarInResult struct {
	Files   int       `json:"files"`
	Bytes   int64     `json:"bytes"`
	Skipped []Skipped `json:"skipped,omitempty"`
}

func (r *TarInResult) skip(name, why string) { r.Skipped = append(r.Skipped, Skipped{name, why}) }

// Reasons an entry is skipped.
const (
	whyUnsafe  = "unsafe path"
	whyOutside = "link leads outside"
	whyExists  = "already exists"
	whyType    = "not a file, folder or link"
	whyDirFile = "a folder has that name"
)

// SafeName cleans an archive entry name. Absolute names, ".." anywhere, drive
// letters and empty names are unsafe and dropped, as the spec asks.
func SafeName(name string) (string, bool) {
	n := strings.ReplaceAll(name, "\\", "/")
	if n == "" || strings.HasPrefix(n, "/") || (len(n) > 1 && n[1] == ':') {
		return "", false
	}
	for _, part := range strings.Split(n, "/") {
		if part == ".." {
			return "", false
		}
	}
	c := path.Clean(n)
	if c == "." || strings.ContainsRune(c, 0) {
		return "", false
	}
	return c, true
}

// linkEscapes says whether a link at location path at, pointing to target, leads
// outside the location. Absolute targets always do: they'd mean the host's root.
func linkEscapes(at, target string) bool {
	if target == "" || strings.HasPrefix(target, "/") {
		return true
	}
	depth := strings.Count(strings.Trim(path.Dir(at), "/"), "/") + 1
	if path.Dir(at) == "/" {
		depth = 0
	}
	for _, part := range strings.Split(target, "/") {
		switch part {
		case "", ".":
		case "..":
			if depth--; depth < 0 {
				return true
			}
		default:
			depth++
		}
	}
	return false
}

var errPutEnded = errors.New("docker stopped reading the archive")

// countWriter reports bytes as they're written.
type countWriter struct {
	n  int64
	fn func(int64)
}

func (c *countWriter) add(n int) {
	c.n += int64(n)
	if c.fn != nil {
		c.fn(c.n)
	}
}

// ---- host folders and volumes ----

// TarOut streams names (in dir) and everything inside them as a tar archive.
// Entry names are relative to dir; links are stored as links, never followed.
func (h *Host) TarOut(ctx context.Context, dir string, names []string) (io.ReadCloser, error) {
	dir, err := Clean(dir)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if ValidName(n) != nil {
			return nil, ErrInvalid
		}
		if _, err := h.root.Lstat(rel(path.Join(dir, n))); err != nil {
			return nil, hostErr("read", path.Join(dir, n), err)
		}
	}
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		err := h.writeTar(ctx, tw, dir, names)
		if err == nil {
			err = tw.Close()
		}
		pw.CloseWithError(err)
	}()
	return pr, nil
}

func (h *Host) writeTar(ctx context.Context, tw *tar.Writer, dir string, names []string) error {
	base := rel(dir)
	for _, n := range names {
		top := path.Join(base, n)
		// WalkDir follows its starting point when that's a link; a link is stored as one.
		if fi, err := h.root.Lstat(top); err == nil && !fi.IsDir() {
			if err := h.tarEntry(ctx, tw, base, top, fi); err != nil {
				return hostErr("read", path.Join(dir, n), err)
			}
			continue
		}
		err := fs.WalkDir(h.root.FS(), top, func(rp string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fi, err := d.Info()
			if err != nil {
				return nil // gone meanwhile
			}
			return h.tarEntry(ctx, tw, base, rp, fi)
		})
		if err != nil {
			return hostErr("read", path.Join(dir, n), err)
		}
	}
	return nil
}

// tarEntry writes one item (not what's inside it), named relative to base.
func (h *Host) tarEntry(ctx context.Context, tw *tar.Writer, base, rp string, fi fs.FileInfo) error {
	link := ""
	if fi.Mode()&fs.ModeSymlink != 0 {
		link, _ = h.root.Readlink(rp)
	} else if !fi.Mode().IsRegular() && !fi.IsDir() {
		return nil // sockets, devices, pipes
	}
	hdr, err := tar.FileInfoHeader(fi, link)
	if err != nil {
		return err
	}
	hdr.Name = rp
	if base != "." {
		hdr.Name = rp[len(base)+1:]
	}
	if fi.IsDir() {
		hdr.Name += "/"
	}
	hdr.Uid, hdr.Gid = ownerOf(fi)
	hdr.Uname, hdr.Gname = "", ""
	hdr.Mode = int64(unixMode(fi.Mode()) & 0o7777)
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if hdr.Typeflag == tar.TypeReg {
		f, err := h.root.Open(rp)
		if err != nil {
			return err
		}
		_, err = io.CopyN(tw, ctxReader{ctx, f}, hdr.Size)
		f.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// Existing returns which of rels (relative to dir) are already there.
func (h *Host) Existing(ctx context.Context, dir string, rels []string) ([]string, error) {
	dir, err := Clean(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, r := range rels {
		if n, ok := SafeName(r); ok {
			if _, err := h.root.Lstat(rel(path.Join(dir, n))); err == nil {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

// TarIn writes a tar stream into dir, which must exist. Unsafe names, links that
// lead out of the location and special files are skipped and reported.
func (h *Host) TarIn(ctx context.Context, dir string, r io.Reader, o TarInOptions) (TarInResult, error) {
	var res TarInResult
	dir, err := Clean(dir)
	if err != nil {
		return res, err
	}
	dfi, err := h.root.Stat(rel(dir))
	if err != nil {
		return res, hostErr("write", dir, err)
	}
	if !dfi.IsDir() {
		return res, &PathError{Op: "write", Path: dir, Err: ErrNotDir}
	}
	fuid, fgid := ownerOf(dfi)
	cw := &countWriter{fn: o.Progress}
	owner := func(rp string, hdr *tar.Header) {
		uid, gid := fuid, fgid
		if o.KeepOwner {
			uid, gid = hdr.Uid, hdr.Gid
		}
		if uid >= 0 {
			_ = h.root.Lchown(rp, uid, gid)
		}
	}
	tr := tar.NewReader(r)
	for {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		hdr, err := tr.Next()
		if err == io.EOF {
			return res, nil
		}
		if err != nil {
			return res, fmt.Errorf("reading the archive: %w", err)
		}
		name, ok := SafeName(hdr.Name)
		if !ok {
			res.skip(hdr.Name, whyUnsafe)
			continue
		}
		lp := path.Join(dir, name)
		rp := rel(lp)
		if err := h.parents(rp, owner, hdr); err != nil {
			why := whyDirFile
			if errors.Is(hostErr("write", lp, err), ErrOutside) {
				why = whyOutside
			}
			res.skip(name, why)
			continue
		}
		old, statErr := h.root.Lstat(rp)
		exists := statErr == nil
		mode := goMode(uint32(hdr.Mode) & 0o7777)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if exists && old.IsDir() {
				if o.KeepOwner {
					_ = h.root.Chmod(rp, mode)
					owner(rp, hdr)
				}
				continue
			}
			if exists {
				if skip, err := h.conflict(o.Conflict, lp, &res, name); skip || err != nil {
					if err != nil {
						return res, err
					}
					continue
				}
				if err := h.root.RemoveAll(rp); err != nil {
					return res, hostErr("write", lp, err)
				}
			}
			if mode.Perm() == 0 {
				mode |= 0o755
			}
			if err := h.root.Mkdir(rp, 0o700); err != nil {
				return res, hostErr("write", lp, err)
			}
			_ = h.root.Chmod(rp, mode)
			owner(rp, hdr)
		case tar.TypeReg, tar.TypeRegA:
			if exists && old.IsDir() {
				res.skip(name, whyDirFile)
				continue
			}
			if exists {
				if skip, err := h.conflict(o.Conflict, lp, &res, name); skip || err != nil {
					if err != nil {
						return res, err
					}
					continue
				}
			}
			if mode.Perm() == 0 {
				mode |= 0o644
			}
			if err := h.writeEntry(ctx, rp, tr, old, exists, mode, cw); err != nil {
				return res, hostErr("write", lp, err)
			}
			if !exists || o.KeepOwner {
				owner(rp, hdr)
			}
			_ = h.root.Chtimes(rp, time.Now(), hdr.ModTime)
			res.Files++
		case tar.TypeSymlink:
			if linkEscapes(lp, hdr.Linkname) || h.throughLink(rp) {
				res.skip(name, whyOutside)
				continue
			}
			if exists {
				if old.IsDir() {
					res.skip(name, whyDirFile)
					continue
				}
				if skip, err := h.conflict(o.Conflict, lp, &res, name); skip || err != nil {
					if err != nil {
						return res, err
					}
					continue
				}
				_ = h.root.Remove(rp)
			}
			if err := h.root.Symlink(hdr.Linkname, rp); err != nil {
				return res, hostErr("write", lp, err)
			}
			owner(rp, hdr)
			res.Files++
		case tar.TypeLink:
			target, ok := SafeName(hdr.Linkname)
			if !ok {
				res.skip(name, whyUnsafe)
				continue
			}
			if exists {
				if skip, err := h.conflict(o.Conflict, lp, &res, name); skip || err != nil {
					if err != nil {
						return res, err
					}
					continue
				}
				_ = h.root.Remove(rp)
			}
			// Hard links in a tar name an earlier entry of the same archive.
			if err := h.root.Link(rel(path.Join(dir, target)), rp); err != nil {
				res.skip(name, whyOutside)
				continue
			}
			res.Files++
		default:
			res.skip(name, whyType)
		}
		res.Bytes = cw.n
	}
}

// conflict applies the policy to an existing item: skip it, fail, or go on.
func (h *Host) conflict(c Conflict, lp string, res *TarInResult, name string) (skip bool, err error) {
	switch c {
	case Skip:
		res.skip(name, whyExists)
		return true, nil
	case Fail:
		return false, &PathError{Op: "write", Path: lp, Err: ErrExists}
	}
	return false, nil
}

// throughLink says whether a folder above rp is a link. A link's depth is only
// known when its folder is reached directly, so links placed through one are refused.
func (h *Host) throughLink(rp string) bool {
	parts := strings.Split(rp, "/")
	for i := 1; i < len(parts); i++ {
		fi, err := h.root.Lstat(strings.Join(parts[:i], "/"))
		if err != nil || fi.Mode()&fs.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// parents creates the folders above rp that are missing (archives may leave them out).
func (h *Host) parents(rp string, owner func(string, *tar.Header), hdr *tar.Header) error {
	dir := path.Dir(rp)
	if dir == "." {
		return nil
	}
	if fi, err := h.root.Stat(dir); err == nil {
		if !fi.IsDir() {
			return errors.New(whyDirFile)
		}
		return nil
	}
	parts := strings.Split(dir, "/")
	for i := range parts {
		p := strings.Join(parts[:i+1], "/")
		if _, err := h.root.Lstat(p); err == nil {
			continue
		}
		if err := h.root.Mkdir(p, 0o755); err != nil {
			return err
		}
		owner(p, &tar.Header{Uid: hdr.Uid, Gid: hdr.Gid})
	}
	return nil
}

// writeEntry writes one regular file: existing files in place (unless they're links,
// which are replaced rather than written through), new ones created.
func (h *Host) writeEntry(ctx context.Context, rp string, src io.Reader, old fs.FileInfo, exists bool, mode fs.FileMode, cw *countWriter) error {
	if exists && old.Mode()&fs.ModeSymlink != 0 {
		if err := h.root.Remove(rp); err != nil {
			return err
		}
		exists = false
	}
	flag := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if exists {
		flag = os.O_WRONLY | os.O_TRUNC
	}
	f, err := h.root.OpenFile(rp, flag, 0o600)
	if err != nil {
		return err
	}
	created := !exists
	fail := func(err error) error {
		f.Close()
		if created {
			_ = h.root.Remove(rp) // no half-written new file
		}
		return err
	}
	buf := make([]byte, 256<<10)
	for {
		n, rerr := ctxReader{ctx, src}.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return fail(werr)
			}
			cw.add(n)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fail(rerr)
		}
	}
	if err := f.Close(); err != nil {
		return fail(err)
	}
	if !exists {
		return h.root.Chmod(rp, mode)
	}
	return nil
}

// ---- containers ----

// TarOut streams names (in dir) out of the container as one tar archive, one archive
// request per name.
func (c *Ctr) TarOut(ctx context.Context, dir string, names []string) (io.ReadCloser, error) {
	dir, err := Clean(dir)
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		if ValidName(n) != nil {
			return nil, ErrInvalid
		}
		p := path.Join(dir, n)
		if err := c.confine(ctx, "read", p); err != nil {
			return nil, err
		}
		if _, err := c.statReal(ctx, "read", p, c.full(p)); err != nil {
			return nil, err
		}
	}
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		var err error
		for _, n := range names {
			if err = c.copyOut(ctx, tw, path.Join(dir, n)); err != nil {
				break
			}
		}
		if err == nil {
			err = tw.Close()
		}
		pw.CloseWithError(err)
	}()
	return pr, nil
}

func (c *Ctr) copyOut(ctx context.Context, tw *tar.Writer, p string) error {
	body, _, err := c.dc.ArchiveGet(ctx, c.id, c.full(p))
	if err != nil {
		return dockerErr("read", p, err)
	}
	defer body.Close()
	tr := tar.NewReader(body)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		hdr.Uname, hdr.Gname = "", ""
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
			if _, err := io.Copy(tw, ctxReader{ctx, tr}); err != nil {
				return err
			}
		}
	}
}

// Existing returns which of rels (relative to dir) are already there, checking them
// with stat in batches.
func (c *Ctr) Existing(ctx context.Context, dir string, rels []string) ([]string, error) {
	dir, err := Clean(dir)
	if err != nil {
		return nil, err
	}
	byPath := map[string]string{}
	var paths []string
	for _, r := range rels {
		if n, ok := SafeName(r); ok {
			full := c.full(path.Join(dir, n))
			byPath[full] = r
			paths = append(paths, full)
		}
	}
	var out []string
	for len(paths) > 0 {
		batch := paths[:min(len(paths), 500)]
		paths = paths[len(batch):]
		stdout, _, _, err := c.run(ctx, append([]string{"stat", "-c", "%n", "--"}, batch...)...)
		if err != nil {
			return nil, err
		}
		for _, l := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
			if r, ok := byPath[l]; ok {
				out = append(out, r)
			}
		}
	}
	return out, nil
}

// TarIn filters a tar stream (unsafe names, links out of a based location, special
// files, the owner rule, conflicts) and lets Docker extract it into dir.
func (c *Ctr) TarIn(ctx context.Context, dir string, r io.Reader, o TarInOptions) (TarInResult, error) {
	var res TarInResult
	dir, err := Clean(dir)
	if err != nil {
		return res, err
	}
	if _, e, err := c.target(ctx, "write", dir); err != nil {
		return res, err
	} else if e.Type != "dir" {
		return res, &PathError{Op: "write", Path: dir, Err: ErrNotDir}
	}
	var existing map[string]bool
	if o.Conflict != Overwrite {
		// Spool the stream to learn its names, then ask which exist.
		f, _, err := spool(ctx, r)
		if err != nil {
			return res, err
		}
		defer f.Close()
		var names []string
		tr := tar.NewReader(f)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return res, fmt.Errorf("reading the archive: %w", err)
			}
			if hdr.Typeflag != tar.TypeDir {
				names = append(names, hdr.Name)
			}
		}
		found, err := c.Existing(ctx, dir, names)
		if err != nil {
			return res, err
		}
		if len(found) > 0 && o.Conflict == Fail {
			return res, &PathError{Op: "write", Path: path.Join(dir, found[0]), Err: ErrExists}
		}
		existing = map[string]bool{}
		for _, n := range found {
			existing[n] = true
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return res, err
		}
		r = f
	}
	cw := &countWriter{fn: o.Progress}
	links := map[string]bool{} // links this stream makes
	viaLink := func(name string) bool {
		for d := path.Dir(name); d != "."; d = path.Dir(d) {
			if links[d] {
				return true
			}
		}
		return false
	}
	pr, pw := io.Pipe()
	filterErr := make(chan error, 1)
	go func() {
		tr, tw := tar.NewReader(r), tar.NewWriter(pw)
		err := func() error {
			for {
				hdr, err := tr.Next()
				if err == io.EOF {
					return tw.Close()
				}
				if err != nil {
					return fmt.Errorf("reading the archive: %w", err)
				}
				name, ok := SafeName(hdr.Name)
				switch {
				case !ok:
					res.skip(hdr.Name, whyUnsafe)
					continue
				case existing[hdr.Name]:
					res.skip(name, whyExists)
					continue
				case c.base != "" && viaLink(name):
					res.skip(name, whyOutside)
					continue
				}
				switch hdr.Typeflag {
				case tar.TypeDir, tar.TypeReg, tar.TypeRegA:
				case tar.TypeLink:
					// Hard links name an earlier entry of the same archive.
					target, ok := SafeName(hdr.Linkname)
					if !ok {
						res.skip(name, whyUnsafe)
						continue
					}
					hdr.Linkname = target
				case tar.TypeSymlink:
					// Docker refuses the whole archive if a relative link climbs above
					// the folder it unpacks into; a folder location refuses any way out.
					climbs := !strings.HasPrefix(hdr.Linkname, "/") && linkEscapes("/"+name, hdr.Linkname)
					if climbs || (c.base != "" && linkEscapes(path.Join(dir, name), hdr.Linkname)) {
						res.skip(name, whyOutside)
						continue
					}
					links[name] = true
				default:
					res.skip(name, whyType)
					continue
				}
				hdr.Name = name
				if hdr.Typeflag == tar.TypeDir {
					hdr.Name += "/"
				}
				if !o.KeepOwner {
					hdr.Uid, hdr.Gid = 0, 0
				}
				hdr.Uname, hdr.Gname = "", ""
				if hdr.Mode&0o777 == 0 && hdr.Typeflag != tar.TypeSymlink {
					hdr.Mode |= map[bool]int64{true: 0o755, false: 0o644}[hdr.Typeflag == tar.TypeDir]
				}
				if err := tw.WriteHeader(hdr); err != nil {
					return err
				}
				if hdr.Typeflag == tar.TypeReg || hdr.Typeflag == tar.TypeRegA {
					n, err := io.Copy(tw, ctxReader{ctx, tr})
					cw.add(int(n))
					if err != nil {
						return err
					}
					res.Files++
				} else if hdr.Typeflag != tar.TypeDir {
					res.Files++
				}
			}
		}()
		pw.CloseWithError(err)
		filterErr <- err
	}()
	real, _, _ := c.target(ctx, "write", dir)
	putErr := c.dc.ArchivePut(ctx, c.id, real, pr)
	pr.CloseWithError(errPutEnded) // unblocks the filter if Docker stopped reading
	ferr := <-filterErr
	res.Bytes = cw.n
	switch {
	case ferr != nil && !errors.Is(ferr, errPutEnded):
		return res, ferr
	case putErr != nil:
		return res, dockerErr("write", dir, putErr)
	}
	return res, nil
}

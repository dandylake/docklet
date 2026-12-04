package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
)

// Host is a folder on the machine: a configured root, the stacks folder, or a
// volume's mount point. Every operation goes through os.Root, which resolves paths
// and symlinks without letting them leave the folder.
type Host struct {
	kind string
	dir  string
	root *os.Root
}

// OpenHost opens dir as a location of the given kind ("host" or "vol").
func OpenHost(kind, dir string) (*Host, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, hostErr("open", "/", err)
	}
	return &Host{kind: kind, dir: dir, root: r}, nil
}

func (h *Host) Kind() string { return h.kind }
func (h *Host) Path() string { return h.dir }
func (h *Host) Close() error { return h.root.Close() }

// hostErr maps an operating system error to the package's errors, keeping the path.
func hostErr(op, p string, err error) error {
	if err == nil {
		return nil
	}
	kind := err
	switch {
	case strings.Contains(err.Error(), "path escapes from parent"):
		kind = ErrOutside
	case errors.Is(err, fs.ErrNotExist):
		kind = ErrNotFound
	case errors.Is(err, fs.ErrExist), errors.Is(err, syscall.ENOTEMPTY):
		kind = ErrExists
	case errors.Is(err, syscall.EROFS):
		kind = ErrReadOnly
	case errors.Is(err, fs.ErrPermission):
		kind = ErrPermission
	case errors.Is(err, syscall.ENOTDIR):
		kind = ErrNotDir
	case errors.Is(err, syscall.EISDIR):
		kind = ErrIsDir
	case errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.ELOOP):
		kind = ErrInvalid
	}
	return &PathError{Op: op, Path: p, Err: kind, Cause: err}
}

// PathError says which operation failed on which path. Err is one of the package's
// errors when the cause is known, so errors.Is works on it.
type PathError struct {
	Op, Path string
	Err      error
	Cause    error
}

func (e *PathError) Error() string { return fmt.Sprintf("%s %s: %v", e.Op, e.Path, e.Err) }
func (e *PathError) Unwrap() error { return e.Err }

func idName(id int) string {
	switch {
	case id < 0:
		return ""
	case id == 0:
		return "root"
	}
	return strconv.Itoa(id)
}

// entry describes fi. Host folders show numeric owners (plus root): Docklet runs in
// a container and can't see the host's user names.
func (h *Host) entry(name, rp string, fi fs.FileInfo) Entry {
	typ := typeOf(fi.Mode())
	e := Entry{Name: name, Type: typ, Size: fi.Size(), MTime: fi.ModTime().UnixMilli(), MTimeNS: fi.ModTime().UnixNano(), Mode: unixMode(fi.Mode())}
	if typ == "dir" {
		e.Size = 0
	}
	e.UID, e.GID = ownerOf(fi)
	e.Owner, e.Group = idName(e.UID), idName(e.GID)
	e.Perm = PermString(typ, e.Mode)
	if typ == "link" {
		e.Target, _ = h.root.Readlink(rp)
		if t, err := h.root.Stat(rp); err == nil {
			e.TargetType = "file"
			if t.IsDir() {
				e.TargetType = "dir"
			}
		}
	}
	return e
}

func (h *Host) List(ctx context.Context, dir string) ([]Entry, error) {
	dir, err := Clean(dir)
	if err != nil {
		return nil, err
	}
	f, err := h.root.Open(rel(dir))
	if err != nil {
		return nil, hostErr("list", dir, err)
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && !fi.IsDir() {
		return nil, hostErr("list", dir, syscall.ENOTDIR)
	}
	des, err := f.ReadDir(-1)
	if err != nil {
		return nil, hostErr("list", dir, err)
	}
	out := make([]Entry, 0, len(des))
	for _, d := range des {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		fi, err := d.Info()
		if err != nil {
			continue // removed while listing
		}
		out = append(out, h.entry(d.Name(), rel(path.Join(dir, d.Name())), fi))
	}
	return out, nil
}

func (h *Host) Stat(ctx context.Context, p string) (Entry, error) {
	p, err := Clean(p)
	if err != nil {
		return Entry{}, err
	}
	fi, err := h.root.Lstat(rel(p))
	if err != nil {
		return Entry{}, hostErr("stat", p, err)
	}
	return h.entry(path.Base(p), rel(p), fi), nil
}

func (h *Host) Open(ctx context.Context, p string) (io.ReadCloser, Entry, error) {
	p, err := Clean(p)
	if err != nil {
		return nil, Entry{}, err
	}
	f, err := h.root.Open(rel(p))
	if err != nil {
		return nil, Entry{}, hostErr("open", p, err)
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, Entry{}, hostErr("open", p, err)
	}
	if fi.IsDir() {
		f.Close()
		return nil, Entry{}, hostErr("open", p, syscall.EISDIR)
	}
	e := h.entry(path.Base(p), rel(p), fi)
	return f, e, nil
}

// Write replaces an existing file's content in place: the same inode, so its mode,
// owner and hard links stay, and so does a Docker bind mount of that single file
// (replacing it by rename would leave containers reading the old one).
func (h *Host) Write(ctx context.Context, p string, r io.Reader, o WriteOptions) (Entry, error) {
	p, err := Clean(p)
	if err != nil {
		return Entry{}, err
	}
	if p == "/" {
		return Entry{}, ErrRoot
	}
	flag := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if o.Create {
		flag = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	mode := o.Mode
	if mode == 0 {
		mode = 0o644
	}
	_, statErr := h.root.Lstat(rel(p))
	f, err := h.root.OpenFile(rel(p), flag, mode)
	if err != nil {
		return Entry{}, hostErr("write", p, err)
	}
	if errors.Is(statErr, fs.ErrNotExist) {
		h.inherit(rel(p))
	}
	_, err = io.Copy(f, ctxReader{ctx, r})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return Entry{}, hostErr("write", p, err)
	}
	return h.Stat(ctx, p)
}

func (h *Host) Mkdir(ctx context.Context, p string) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	if p == "/" {
		return ErrRoot
	}
	if err := h.root.Mkdir(rel(p), 0o755); err != nil {
		return hostErr("mkdir", p, err)
	}
	h.inherit(rel(p))
	return nil
}

// inherit gives a newly created item the owner and group of the folder it's in, so
// files Docklet (running as root) creates stay usable by whoever owns the folder.
// It's best effort: without the right to chown, the item keeps Docklet's owner.
func (h *Host) inherit(rp string) {
	dir := path.Dir(rp)
	fi, err := h.root.Stat(dir)
	if err != nil {
		return
	}
	if uid, gid := ownerOf(fi); uid >= 0 {
		_ = h.root.Lchown(rp, uid, gid)
	}
}

func (h *Host) Rename(ctx context.Context, from, to string) error {
	from, err := Clean(from)
	if err != nil {
		return err
	}
	to, err = Clean(to)
	if err != nil {
		return err
	}
	if from == "/" || to == "/" {
		return ErrRoot
	}
	if from == to {
		return nil
	}
	if _, err := h.root.Lstat(rel(to)); err == nil {
		return hostErr("rename", to, fs.ErrExist)
	}
	if strings.HasPrefix(to, from+"/") {
		return hostErr("rename", to, syscall.EINVAL) // a folder into itself
	}
	return hostErr("rename", from, h.root.Rename(rel(from), rel(to)))
}

// Remove deletes p and everything under it. A link is removed, not what it points to.
func (h *Host) Remove(ctx context.Context, p string) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	if p == "/" {
		return ErrRoot
	}
	if _, err := h.root.Lstat(rel(p)); err != nil {
		return hostErr("delete", p, err)
	}
	return hostErr("delete", p, h.root.RemoveAll(rel(p)))
}

// walk calls fn for p and, when recursive, everything under it, without following
// links. The first error stops it.
func (h *Host) walk(ctx context.Context, p string, recursive bool, fn func(rp string, d fs.DirEntry) error) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	if !recursive {
		return fn(rel(p), nil)
	}
	top := rel(p)
	return fs.WalkDir(h.root.FS(), top, func(rp string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if rp == top {
			d = nil // the item itself is treated as when not recursive
		}
		return fn(rp, d)
	})
}

func isLink(d fs.DirEntry) bool { return d != nil && d.Type()&fs.ModeSymlink != 0 }

// Chmod sets the permission bits. Recursive skips links, as chmod -R does, and
// gives what's inside InsideMode: folders the mode as set, files without Run
// unless they had it.
func (h *Host) Chmod(ctx context.Context, p string, mode fs.FileMode, recursive bool) error {
	err := h.walk(ctx, p, recursive, func(rp string, d fs.DirEntry) error {
		switch {
		case d == nil:
			return h.root.Chmod(rp, mode)
		case isLink(d):
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return h.root.Chmod(rp, InsideMode(mode, d.IsDir(), info.Mode()))
	})
	return hostErr("chmod", p, err)
}

// Chown sets owner and group; -1 leaves one as it is. Recursive changes links
// themselves rather than what they point to, as chown -R does.
func (h *Host) Chown(ctx context.Context, p string, uid, gid int, recursive bool) error {
	err := h.walk(ctx, p, recursive, func(rp string, d fs.DirEntry) error {
		if isLink(d) {
			return h.root.Lchown(rp, uid, gid)
		}
		return h.root.Chown(rp, uid, gid)
	})
	return hostErr("chown", p, err)
}

func (h *Host) Free(ctx context.Context) (free, total uint64, ok bool) { return statfs(h.dir) }

// ctxReader stops a copy when the context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

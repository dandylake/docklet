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
	"strconv"
	"strings"
	"time"

	"docklet/internal/docker"
)

// Ctr is a running container's filesystem. Reads and writes use Docker's archive
// API; listing and the other operations run find, stat, mv, rm, mkdir, chmod and
// chown in the container as root, with arguments passed as a list, never through a
// shell. Images without find and stat can't be browsed (ErrNoTools).
//
// With a base, the location is one folder of the container: a helper container
// that mounts a volume Docklet can't reach directly.
type Ctr struct {
	dc     *docker.Client
	id     string
	kind   string
	base   string
	mounts []docker.Mount
}

// ID is the container's full ID.
func (c *Ctr) ID() string { return c.id }

// execTimeout bounds one file operation in a container.
const execTimeout = 30 * time.Second

// OpenContainer opens a running container's filesystem.
func OpenContainer(ctx context.Context, dc *docker.Client, id string) (*Ctr, error) {
	return openCtr(ctx, dc, id, "ctr", "")
}

// OpenContainerDir opens one folder of a running container as a location of the
// given kind (a volume mounted in a helper container).
func OpenContainerDir(ctx context.Context, dc *docker.Client, id, kind, base string) (*Ctr, error) {
	return openCtr(ctx, dc, id, kind, path.Clean(base))
}

func openCtr(ctx context.Context, dc *docker.Client, id, kind, base string) (*Ctr, error) {
	ins, err := dc.Inspect(ctx, id)
	if err != nil {
		if docker.IsNotFound(err) {
			return nil, &PathError{Op: "open", Path: "/", Err: ErrNotFound, Cause: err}
		}
		return nil, err
	}
	if !ins.State.Running || ins.State.Paused {
		return nil, ErrNotRunning
	}
	if base == "/" {
		base = ""
	}
	return &Ctr{dc: dc, id: ins.ID, kind: kind, base: base, mounts: ins.Mounts}, nil
}

func (c *Ctr) Kind() string { return c.kind }
func (c *Ctr) Path() string { return "" }
func (c *Ctr) Close() error { return nil }

// full turns a location path into the container's path.
func (c *Ctr) full(p string) string {
	if c.base == "" {
		return p
	}
	if p == "/" {
		return c.base
	}
	return c.base + p
}

// inside says whether a container path is in the location (always, without a base).
func (c *Ctr) inside(real string) bool {
	return c.base == "" || real == c.base || strings.HasPrefix(real, c.base+"/")
}

// run executes a command and returns its output. A missing program is ErrNoTools.
func (c *Ctr) run(ctx context.Context, args ...string) (stdout, stderr string, code int, err error) {
	ctx, cancel := context.WithTimeout(ctx, execTimeout)
	defer cancel()
	var out, errb strings.Builder
	code, err = c.dc.Exec(ctx, c.id, docker.ExecConfig{Cmd: args, User: "0"}, func(f docker.Frame) error {
		if f.Stream == 2 {
			errb.Write(f.Data)
		} else {
			out.Write(f.Data)
		}
		return nil
	})
	if err != nil {
		var de *docker.Error
		if errors.As(err, &de) && de.Status == 409 {
			return "", "", -1, ErrNotRunning
		}
		return "", "", -1, err
	}
	if code == 126 || code == 127 {
		return "", "", code, ErrNoTools
	}
	return out.String(), errb.String(), code, nil
}

// ctrErr turns a command's error output into the package's errors.
func ctrErr(op, p, stderr string) error {
	msg := strings.ToLower(stderr)
	kind := errors.New(strings.TrimSpace(stderr))
	switch {
	case strings.Contains(msg, "no such file"):
		kind = ErrNotFound
	case strings.Contains(msg, "file exists"), strings.Contains(msg, "directory not empty"):
		kind = ErrExists
	case strings.Contains(msg, "read-only"):
		kind = ErrReadOnly
	case strings.Contains(msg, "permission denied"), strings.Contains(msg, "operation not permitted"):
		kind = ErrPermission
	case strings.Contains(msg, "not a directory"):
		kind = ErrNotDir
	case strings.Contains(msg, "is a directory"), strings.Contains(msg, "overwrite directory"):
		kind = ErrIsDir
	case strings.Contains(msg, "resource busy"):
		kind = ErrMounted
	case strings.Contains(msg, "invalid argument"), strings.Contains(msg, "into itself"), strings.Contains(msg, "subdirectory of itself"):
		kind = ErrInvalid
	}
	return &PathError{Op: op, Path: p, Err: kind, Cause: errors.New(strings.TrimSpace(stderr))}
}

// dockerErr maps an archive API error.
func dockerErr(op, p string, err error) error {
	var de *docker.Error
	if !errors.As(err, &de) {
		return err
	}
	switch {
	case de.Status == 404:
		return &PathError{Op: op, Path: p, Err: ErrNotFound, Cause: err}
	case de.Status == 409:
		return ErrNotRunning
	}
	return ctrErr(op, p, de.Message)
}

// statFormat is the line stat prints per entry: raw mode in hex, size, mtime,
// numeric and named owner and group, then the name last, so a name may contain tabs.
const statFormat = "%f\t%s\t%Y\t%u\t%g\t%U\t%G\t%n"

func parseStat(line string) (Entry, string, bool) {
	f := strings.SplitN(line, "\t", 8)
	if len(f) != 8 {
		return Entry{}, "", false
	}
	raw, err := strconv.ParseUint(f[0], 16, 32)
	if err != nil {
		return Entry{}, "", false
	}
	size, _ := strconv.ParseInt(f[1], 10, 64)
	mtime, _ := strconv.ParseInt(f[2], 10, 64)
	uid, _ := strconv.Atoi(f[3])
	gid, _ := strconv.Atoi(f[4])
	e := Entry{Name: path.Base(f[7]), Size: size, MTime: mtime * 1000, MTimeNS: mtime * 1e9, Mode: uint32(raw) & 0o7777, UID: uid, GID: gid}
	switch raw & 0o170000 {
	case 0o040000:
		e.Type, e.Size = "dir", 0
	case 0o100000:
		e.Type = "file"
	case 0o120000:
		e.Type = "link"
	default:
		e.Type = "other"
	}
	e.Owner, e.Group = f[5], f[6]
	if e.Owner == "" || e.Owner == "UNKNOWN" {
		e.Owner = strconv.Itoa(uid)
	}
	if e.Group == "" || e.Group == "UNKNOWN" {
		e.Group = strconv.Itoa(gid)
	}
	e.Perm = PermString(e.Type, e.Mode)
	return e, f[7], true
}

// dirArg is a folder as find should get it: "dir/." follows a link to a folder and
// fails cleanly on a file.
func dirArg(real string) string {
	if real == "/" {
		return "/."
	}
	return real + "/."
}

func (c *Ctr) List(ctx context.Context, dir string) ([]Entry, error) {
	dir, err := Clean(dir)
	if err != nil {
		return nil, err
	}
	if err := c.confine(ctx, "list", dir); err != nil {
		return nil, err
	}
	real := c.full(dir)
	out, stderr, _, err := c.run(ctx, "find", dirArg(real), "-maxdepth", "1", "-exec", "stat", "-c", statFormat, "{}", "+")
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	first, _, ok := parseStat(lines[0])
	if !ok {
		// find printed nothing for the folder itself: it's missing or not a folder.
		return nil, ctrErr("list", dir, stderr)
	}
	if first.Type != "dir" {
		return nil, &PathError{Op: "list", Path: dir, Err: ErrNotDir}
	}
	var entries []Entry
	links := false
	for _, l := range lines[1:] {
		if e, _, ok := parseStat(l); ok {
			entries = append(entries, e)
			links = links || e.Type == "link"
		}
	}
	if links {
		c.linkTargets(ctx, real, entries)
	}
	return entries, nil
}

// linkTargets fills in what each link in a folder points to. Links that are broken
// (or, with a base, lead outside it) stay without a target type.
func (c *Ctr) linkTargets(ctx context.Context, real string, entries []Entry) {
	out, _, _, err := c.run(ctx, "find", dirArg(real), "-mindepth", "1", "-maxdepth", "1", "-type", "l", "-exec", "stat", "-L", "-c", "%f\t%n", "{}", "+")
	if err != nil {
		return
	}
	types := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.SplitN(l, "\t", 2)
		if len(f) != 2 {
			continue
		}
		raw, _ := strconv.ParseUint(f[0], 16, 32)
		t := "file"
		if raw&0o170000 == 0o040000 {
			t = "dir"
		}
		types[path.Base(f[1])] = t
	}
	for i := range entries {
		if entries[i].Type == "link" {
			entries[i].TargetType = types[entries[i].Name]
		}
	}
	if c.base != "" {
		for i := range entries {
			if entries[i].Type == "link" && entries[i].TargetType != "" {
				if t, err := c.resolve(ctx, path.Join(real, entries[i].Name)); err != nil || !c.inside(t) {
					entries[i].TargetType = ""
				}
			}
		}
	}
}

// confine checks, for a location with a base, that p (or the folder it would be
// created in) resolves inside the base, through links anywhere in the path. Without a
// base the whole container is the location and there's nothing to check.
func (c *Ctr) confine(ctx context.Context, op, p string) error {
	if c.base == "" {
		return nil
	}
	real := c.full(p)
	t, err := c.resolve(ctx, real)
	if errors.Is(err, ErrNotFound) && p != "/" {
		t, err = c.resolve(ctx, path.Dir(real))
	}
	if err != nil {
		return err
	}
	if !c.inside(t) {
		return &PathError{Op: op, Path: p, Err: ErrOutside}
	}
	return nil
}

// statReal stats a container path without following a link at the end.
func (c *Ctr) statReal(ctx context.Context, op, p, real string) (Entry, error) {
	out, stderr, code, err := c.run(ctx, "stat", "-c", statFormat, "--", real)
	if err != nil {
		return Entry{}, err
	}
	e, _, ok := parseStat(strings.TrimSuffix(out, "\n"))
	if code != 0 || !ok {
		return Entry{}, ctrErr(op, p, stderr)
	}
	return e, nil
}

// resolve follows every link in a container path.
func (c *Ctr) resolve(ctx context.Context, real string) (string, error) {
	out, stderr, code, err := c.run(ctx, "readlink", "-f", "--", real)
	if err != nil {
		return "", err
	}
	if code != 0 || strings.TrimSpace(out) == "" {
		if strings.TrimSpace(stderr) == "" {
			return "", &PathError{Op: "resolve", Path: real, Err: ErrNotFound}
		}
		return "", ctrErr("resolve", real, stderr)
	}
	return strings.TrimSuffix(out, "\n"), nil
}

func (c *Ctr) Stat(ctx context.Context, p string) (Entry, error) {
	p, err := Clean(p)
	if err != nil {
		return Entry{}, err
	}
	if err := c.confine(ctx, "stat", p); err != nil {
		return Entry{}, err
	}
	real := c.full(p)
	e, err := c.statReal(ctx, "stat", p, real)
	if err != nil {
		return Entry{}, err
	}
	e.Name = path.Base(p)
	if e.Type == "link" {
		if out, _, code, err := c.run(ctx, "readlink", "--", real); err == nil && code == 0 {
			e.Target = strings.TrimSuffix(out, "\n")
		}
		if t, err := c.resolve(ctx, real); err == nil && c.inside(t) {
			if te, err := c.statReal(ctx, "stat", p, t); err == nil {
				e.TargetType = map[bool]string{true: "dir", false: "file"}[te.Type == "dir"]
			}
		}
	}
	return e, nil
}

// target is the real path behind p, following links, and its entry. Paths that lead
// outside a based location are refused.
func (c *Ctr) target(ctx context.Context, op, p string) (string, Entry, error) {
	if err := c.confine(ctx, op, p); err != nil {
		return "", Entry{}, err
	}
	real := c.full(p)
	e, err := c.statReal(ctx, op, p, real)
	if err != nil {
		return "", Entry{}, err
	}
	if e.Type == "link" {
		t, err := c.resolve(ctx, real)
		if err != nil {
			return "", Entry{}, err
		}
		if !c.inside(t) {
			return "", Entry{}, &PathError{Op: op, Path: p, Err: ErrOutside}
		}
		if e, err = c.statReal(ctx, op, p, t); err != nil {
			return "", Entry{}, err
		}
		real = t
	}
	return real, e, nil
}

// Open streams a file out of the container. Containers can't seek, so downloads from
// them can't resume.
func (c *Ctr) Open(ctx context.Context, p string) (io.ReadCloser, Entry, error) {
	p, err := Clean(p)
	if err != nil {
		return nil, Entry{}, err
	}
	real, e, err := c.target(ctx, "open", p)
	if err != nil {
		return nil, Entry{}, err
	}
	if e.Type == "dir" {
		return nil, Entry{}, &PathError{Op: "open", Path: p, Err: ErrIsDir}
	}
	body, _, err := c.dc.ArchiveGet(ctx, c.id, real)
	if err != nil {
		return nil, Entry{}, dockerErr("open", p, err)
	}
	tr := tar.NewReader(body)
	if _, err := tr.Next(); err != nil {
		body.Close()
		return nil, Entry{}, fmt.Errorf("reading %s from the container: %w", p, err)
	}
	e.Name = path.Base(p)
	return struct {
		io.Reader
		io.Closer
	}{tr, body}, e, nil
}

// mountedAt finds a bind mount of a single file at a container path.
func (c *Ctr) mountedAt(real string) (docker.Mount, bool) {
	for _, m := range c.mounts {
		if m.Destination == real && m.Type == "bind" {
			return m, true
		}
	}
	return docker.Mount{}, false
}

// Write replaces or creates a file with a one-entry tar archive whose header carries
// the file's current mode, owner and group, so they survive the save. New files are
// owned by root.
func (c *Ctr) Write(ctx context.Context, p string, r io.Reader, o WriteOptions) (Entry, error) {
	p, err := Clean(p)
	if err != nil {
		return Entry{}, err
	}
	if p == "/" {
		return Entry{}, ErrRoot
	}
	real := c.full(p)
	mode, uid, gid := uint32(0o644), 0, 0
	if o.Mode != 0 {
		mode = unixMode(o.Mode)
	}
	switch t, e, err := c.target(ctx, "write", p); {
	case err == nil && o.Create:
		return Entry{}, &PathError{Op: "write", Path: p, Err: ErrExists}
	case err == nil && e.Type == "dir":
		return Entry{}, &PathError{Op: "write", Path: p, Err: ErrIsDir}
	case err == nil:
		real, mode, uid, gid = t, e.Mode, e.UID, e.GID
	case !errors.Is(err, ErrNotFound):
		return Entry{}, err
	}
	if m, ok := c.mountedAt(real); ok {
		return Entry{}, &PathError{Op: "write", Path: p, Err: ErrMounted, Cause: errors.New(m.Source)}
	}
	size := o.Size
	if size <= 0 {
		f, n, err := spool(ctx, r)
		if err != nil {
			return Entry{}, err
		}
		defer f.Close()
		r, size = f, n
	}
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: path.Base(real), Size: size, Mode: int64(mode), Uid: uid, Gid: gid, ModTime: time.Now()})
		if err == nil {
			var n int64
			n, err = io.Copy(tw, ctxReader{ctx, r})
			if err == nil && n != size {
				err = fmt.Errorf("expected %d bytes, got %d", size, n)
			}
		}
		if err == nil {
			err = tw.Close()
		}
		pw.CloseWithError(err)
	}()
	if err := c.dc.ArchivePut(ctx, c.id, path.Dir(real), pr); err != nil {
		pr.CloseWithError(err)
		return Entry{}, dockerErr("write", p, err)
	}
	return c.Stat(ctx, p)
}

// spool copies r to a temporary file, to learn its size for the tar header.
func spool(ctx context.Context, r io.Reader) (*tempFile, int64, error) {
	f, err := os.CreateTemp("", "docklet-write-*")
	if err != nil {
		return nil, 0, err
	}
	t := &tempFile{f}
	n, err := io.Copy(f, ctxReader{ctx, r})
	if err == nil {
		_, err = f.Seek(0, io.SeekStart)
	}
	if err != nil {
		t.Close()
		return nil, 0, err
	}
	return t, n, nil
}

type tempFile struct{ *os.File }

func (t *tempFile) Close() error {
	t.File.Close()
	return os.Remove(t.Name())
}

// simple runs a command whose only output that matters is an error.
func (c *Ctr) simple(ctx context.Context, op, p string, args ...string) error {
	_, stderr, code, err := c.run(ctx, args...)
	if err != nil {
		return err
	}
	if code != 0 {
		return ctrErr(op, p, stderr)
	}
	return nil
}

func (c *Ctr) Mkdir(ctx context.Context, p string) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	if p == "/" {
		return ErrRoot
	}
	if err := c.confine(ctx, "mkdir", p); err != nil {
		return err
	}
	return c.simple(ctx, "mkdir", p, "mkdir", "--", c.full(p))
}

func (c *Ctr) Rename(ctx context.Context, from, to string) error {
	from, err := Clean(from)
	if err != nil {
		return err
	}
	if to, err = Clean(to); err != nil {
		return err
	}
	if from == "/" || to == "/" {
		return ErrRoot
	}
	if from == to {
		return nil
	}
	if strings.HasPrefix(to, from+"/") {
		return &PathError{Op: "rename", Path: to, Err: ErrInvalid}
	}
	for _, x := range []string{from, to} {
		if err := c.confine(ctx, "rename", x); err != nil {
			return err
		}
	}
	if _, err := c.statReal(ctx, "rename", to, c.full(to)); err == nil {
		return &PathError{Op: "rename", Path: to, Err: ErrExists}
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	return c.simple(ctx, "rename", from, "mv", "--", c.full(from), c.full(to))
}

func (c *Ctr) Remove(ctx context.Context, p string) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	if p == "/" {
		return ErrRoot
	}
	if err := c.confine(ctx, "delete", p); err != nil {
		return err
	}
	if _, err := c.statReal(ctx, "delete", p, c.full(p)); err != nil {
		return err
	}
	return c.simple(ctx, "delete", p, "rm", "-rf", "--", c.full(p))
}

func (c *Ctr) Chmod(ctx context.Context, p string, mode fs.FileMode, recursive bool) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	if err := c.confine(ctx, "chmod", p); err != nil {
		return err
	}
	if recursive {
		// What's inside: folders get the mode, files Run only if they had it.
		if err := c.simple(ctx, "chmod", p, "chmod", "-R", insideSpec(mode), "--", c.full(p)); err != nil {
			return err
		}
	}
	// The folder itself gets the mode exactly, with any setuid, setgid and sticky bits.
	return c.simple(ctx, "chmod", p, "chmod", strconv.FormatUint(uint64(unixMode(mode)), 8), "--", c.full(p))
}

func (c *Ctr) Chown(ctx context.Context, p string, uid, gid int, recursive bool) error {
	p, err := Clean(p)
	if err != nil {
		return err
	}
	var spec string
	switch {
	case uid >= 0 && gid >= 0:
		spec = fmt.Sprintf("%d:%d", uid, gid)
	case uid >= 0:
		spec = strconv.Itoa(uid)
	case gid >= 0:
		spec = ":" + strconv.Itoa(gid)
	default:
		return nil
	}
	if err := c.confine(ctx, "chown", p); err != nil {
		return err
	}
	args := []string{"chown"}
	if recursive {
		args = append(args, "-R")
	}
	args = append(args, spec, "--", c.full(p))
	return c.simple(ctx, "chown", p, args...)
}

func (c *Ctr) Free(ctx context.Context) (free, total uint64, ok bool) {
	out, _, code, err := c.run(ctx, "stat", "-f", "-c", "%a %S %b", "--", c.full("/"))
	if err != nil || code != 0 {
		return 0, 0, false
	}
	var avail, bsize, blocks uint64
	if _, err := fmt.Sscan(out, &avail, &bsize, &blocks); err != nil {
		return 0, 0, false
	}
	return avail * bsize, blocks * bsize, true
}

// Package files is Docklet's file layer: one Location interface over host folders,
// Docker volumes and container filesystems. Paths are always relative to the
// location and start with "/"; a location never lets a path or a symlink reach
// outside it. There is no HTTP here: the agent's /fs routes sit on top.
package files

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path"
	"strings"
)

// Entry is one file, folder or link as the explorer shows it.
type Entry struct {
	Name  string `json:"name"`
	Type  string `json:"type"` // file, dir, link, other
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"` // unix ms
	// MTimeNS is the full-resolution modification time, for version tags.
	MTimeNS int64  `json:"-"`
	Mode    uint32 `json:"mode"` // permission bits, with setuid, setgid and sticky (07777)
	Perm    string `json:"perm"` // drwxr-xr-x
	UID     int    `json:"uid"`
	GID     int    `json:"gid"`
	Owner   string `json:"owner"` // a name when the location knows it, else the number
	Group   string `json:"group"`
	// For links: where it points, and what is there ("dir", "file", or "" when the
	// target is missing or outside the location).
	Target     string `json:"target,omitempty"`
	TargetType string `json:"targetType,omitempty"`
}

// IsDir says whether the entry is a folder, or a link to one.
func (e Entry) IsDir() bool { return e.Type == "dir" || (e.Type == "link" && e.TargetType == "dir") }

// WriteOptions controls Write.
type WriteOptions struct {
	// Create fails with ErrExists when the file is already there.
	Create bool
	// Mode for a new file; 0 means 0644. An existing file keeps its mode and owner.
	Mode fs.FileMode
	// Size, when above zero, is the content's exact length. Locations that need it
	// up front (containers) otherwise buffer the content to learn it.
	Size int64
}

// Location is one place files live: a host folder, a volume or a container.
type Location interface {
	// Kind is "host", "vol" or "ctr".
	Kind() string
	// List returns a folder's entries, unsorted.
	List(ctx context.Context, dir string) ([]Entry, error)
	Stat(ctx context.Context, p string) (Entry, error)
	// Open reads a file. The reader is an io.ReadSeeker when the location can seek.
	Open(ctx context.Context, p string) (io.ReadCloser, Entry, error)
	// Write replaces a file's content, keeping its mode and owner, or creates it.
	Write(ctx context.Context, p string, r io.Reader, o WriteOptions) (Entry, error)
	Mkdir(ctx context.Context, p string) error
	// Rename moves p to a new path in the same location; it fails if that exists.
	Rename(ctx context.Context, from, to string) error
	// Remove deletes a file, a link (not what it points to) or a folder and everything in it.
	Remove(ctx context.Context, p string) error
	Chmod(ctx context.Context, p string, mode fs.FileMode, recursive bool) error
	Chown(ctx context.Context, p string, uid, gid int, recursive bool) error
	// Free is the free and total space where the location lives, when known.
	Free(ctx context.Context) (free, total uint64, ok bool)
	// TarOut streams names (in dir) and everything in them as a tar archive.
	TarOut(ctx context.Context, dir string, names []string) (io.ReadCloser, error)
	// TarIn writes a tar stream into the folder dir.
	TarIn(ctx context.Context, dir string, r io.Reader, o TarInOptions) (TarInResult, error)
	// Existing returns which of the paths (relative to dir) are already there.
	Existing(ctx context.Context, dir string, rels []string) ([]string, error)
	// Path is the location's real path, for display ("/data"); "" for containers.
	Path() string
	Close() error
}

// Errors locations return. The agent turns them into HTTP statuses.
var (
	ErrNotFound   = errors.New("not found")
	ErrExists     = errors.New("already exists")
	ErrPermission = errors.New("permission denied")
	ErrNotDir     = errors.New("not a folder")
	ErrIsDir      = errors.New("is a folder")
	ErrOutside    = errors.New("outside the location")
	ErrInvalid    = errors.New("invalid path")
	ErrRoot       = errors.New("the location itself can't be changed")
	ErrTooLarge   = errors.New("too large")
	ErrBinary     = errors.New("binary file")
	ErrReadOnly   = errors.New("read-only")
	// Containers.
	ErrNotRunning = errors.New("the container isn't running")
	ErrNoTools    = errors.New("the container has no find or stat program")
	ErrMounted    = errors.New("the file is mounted from the host")
)

// Clean checks a location path ("/www/site-v2") and returns it cleaned. ".." can't
// climb above "/" lexically; symlinks are each location's job.
func Clean(p string) (string, error) {
	if p == "" || p[0] != '/' || strings.ContainsRune(p, 0) {
		return "", ErrInvalid
	}
	return path.Clean(p), nil
}

// rel turns a cleaned location path into the relative form os.Root wants.
func rel(p string) string {
	if p == "/" {
		return "."
	}
	return p[1:]
}

// Join adds a name to a folder path.
func Join(dir, name string) string { return path.Join(dir, name) }

// ValidName checks a single file or folder name as typed in New folder or Rename.
func ValidName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\x00") || len(name) > 255 {
		return ErrInvalid
	}
	return nil
}

// InsideMode is the mode a recursive chmod gives an item inside the folder: a
// folder gets mode's permission bits; a file gets the read and write bits, and
// Run only where mode has it and the file already had Run for someone, as chmod
// -R with X does. So 0755 on a folder doesn't make every file in it executable.
// Both keep their own setuid, setgid and sticky bits.
func InsideMode(mode fs.FileMode, isDir bool, old fs.FileMode) fs.FileMode {
	special := old & (fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	if isDir {
		return mode.Perm() | special
	}
	m := mode.Perm() & 0o666
	if old.Perm()&0o111 != 0 {
		m |= mode.Perm() & 0o111
	}
	return m | special
}

// insideSpec is mode as a symbolic chmod spec that applies InsideMode's rule
// in one chmod -R: "a-rw,u+rw,g+r,u+X,g+X,o-x" for 0750. It avoids "=", since
// BusyBox's chmod clears a class's bits before judging X ("had Run") under "=",
// and puts every +X before any -x so X judges the original bits.
func insideSpec(mode fs.FileMode) string {
	who := []string{"u", "g", "o"}
	bits := func(i int) uint32 { return uint32(mode.Perm()) >> uint(6-3*i) & 7 }
	parts := []string{"a-rw"}
	for i, w := range who {
		rw := ""
		if bits(i)&4 != 0 {
			rw += "r"
		}
		if bits(i)&2 != 0 {
			rw += "w"
		}
		if rw != "" {
			parts = append(parts, w+"+"+rw)
		}
	}
	for i, w := range who {
		if bits(i)&1 != 0 {
			parts = append(parts, w+"+X")
		}
	}
	for i, w := range who {
		if bits(i)&1 == 0 {
			parts = append(parts, w+"-x")
		}
	}
	return strings.Join(parts, ",")
}

// PermString renders a mode as ls does: drwxr-xr-x.
func PermString(typ string, mode uint32) string {
	b := []byte("----------")
	switch typ {
	case "dir":
		b[0] = 'd'
	case "link":
		b[0] = 'l'
	case "other":
		b[0] = '?'
	}
	const rwx = "rwxrwxrwx"
	for i := 0; i < 9; i++ {
		if mode&(1<<uint(8-i)) != 0 {
			b[i+1] = rwx[i]
		}
	}
	if mode&0o4000 != 0 {
		b[3] = map[bool]byte{true: 's', false: 'S'}[b[3] == 'x']
	}
	if mode&0o2000 != 0 {
		b[6] = map[bool]byte{true: 's', false: 'S'}[b[6] == 'x']
	}
	if mode&0o1000 != 0 {
		b[9] = map[bool]byte{true: 't', false: 'T'}[b[9] == 'x']
	}
	return string(b)
}

// unixMode converts Go's FileMode permission and special bits to the 07777 form.
func unixMode(m fs.FileMode) uint32 {
	u := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		u |= 0o4000
	}
	if m&fs.ModeSetgid != 0 {
		u |= 0o2000
	}
	if m&fs.ModeSticky != 0 {
		u |= 0o1000
	}
	return u
}

// goMode is the reverse of unixMode.
func goMode(u uint32) fs.FileMode {
	m := fs.FileMode(u & 0o777)
	if u&0o4000 != 0 {
		m |= fs.ModeSetuid
	}
	if u&0o2000 != 0 {
		m |= fs.ModeSetgid
	}
	if u&0o1000 != 0 {
		m |= fs.ModeSticky
	}
	return m
}

func typeOf(m fs.FileMode) string {
	switch {
	case m.IsDir():
		return "dir"
	case m&fs.ModeSymlink != 0:
		return "link"
	case m.IsRegular():
		return "file"
	}
	return "other"
}

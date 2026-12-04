package files

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Chunked, resumable uploads. A session records where a file is going; its bytes so
// far live in a partial file, whose size is the offset to resume from:
//   - host folders and volumes: next to the target, as .docklet-upload-<id>, so
//     finishing is a rename within the folder and needs no second copy;
//   - containers (and volumes reached through a helper): staged in Docklet's state
//     folder, then written into the container at the end.

// PartialPrefix starts the name of a partial upload next to its target.
const PartialPrefix = ".docklet-upload-"

// UploadTTL is how long an unfinished upload is kept after its last chunk.
const UploadTTL = 24 * time.Hour

// Upload is one session.
type Upload struct {
	ID        string `json:"id"`
	T         string `json:"t"`    // location
	Dir       string `json:"dir"`  // the folder uploaded into
	Name      string `json:"name"` // relative to Dir; may hold subfolders ("photos/a.jpg")
	Size      int64  `json:"size"`
	MTime     int64  `json:"mtime"` // the file's own, from the browser; identifies a re-picked file
	Overwrite bool   `json:"overwrite"`
	// Staged is set when the bytes go to the state folder rather than next to the target.
	Staged  bool      `json:"staged"`
	Updated time.Time `json:"updated"`

	mu sync.Mutex // one chunk at a time
}

// Target is the path the upload ends at.
func (u *Upload) Target() string { return path.Join(u.Dir, u.Name) }

// Partial is the partial file's path in the location, for uploads that aren't staged.
func (u *Upload) Partial() string { return path.Join(path.Dir(u.Target()), PartialPrefix+u.ID) }

// TryLock claims the session for one chunk.
func (u *Upload) TryLock() bool { return u.mu.TryLock() }
func (u *Upload) Unlock()       { u.mu.Unlock() }

// Uploads keeps the sessions, in memory and as JSON files in dir, so they survive a
// restart.
type Uploads struct {
	dir string
	mu  sync.Mutex
	m   map[string]*Upload
	Now func() time.Time
}

// OpenUploads loads the sessions saved in dir.
func OpenUploads(dir string) (*Uploads, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Uploads{dir: dir, m: map[string]*Upload{}, Now: time.Now}
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		var u Upload
		if err != nil || json.Unmarshal(b, &u) != nil || u.ID+".json" != e.Name() {
			continue
		}
		s.m[u.ID] = &u
	}
	return s, nil
}

// StagedPath is where a staged upload's bytes are kept.
func (s *Uploads) StagedPath(id string) string { return filepath.Join(s.dir, id+".part") }

// Find returns the unfinished session for the same file going to the same place:
// the browser picked it again after a reload.
func (s *Uploads) Find(t, dir, name string, size, mtime int64) *Upload {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.m {
		if u.T == t && u.Dir == dir && u.Name == name && u.Size == size && u.MTime == mtime {
			return u
		}
	}
	return nil
}

func (s *Uploads) Get(id string) *Upload {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[id]
}

// Add starts a session.
func (s *Uploads) Add(u *Upload) error {
	b := make([]byte, 12)
	rand.Read(b)
	u.ID = hex.EncodeToString(b)
	u.Updated = s.Now()
	s.mu.Lock()
	s.m[u.ID] = u
	s.mu.Unlock()
	return s.Save(u)
}

// Save writes the session's record, after a chunk or a change.
func (s *Uploads) Save(u *Upload) error {
	s.mu.Lock()
	u.Updated = s.Now()
	b, _ := json.Marshal(u)
	s.mu.Unlock()
	tmp := filepath.Join(s.dir, u.ID+".json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, u.ID+".json"))
}

// Forget drops a session and its staged bytes. The partial file next to a target is
// the caller's to remove.
func (s *Uploads) Forget(id string) {
	s.mu.Lock()
	delete(s.m, id)
	s.mu.Unlock()
	os.Remove(filepath.Join(s.dir, id+".json"))
	os.Remove(s.StagedPath(id))
}

// Expired returns the sessions untouched for UploadTTL.
func (s *Uploads) Expired() []*Upload {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Upload
	for _, u := range s.m {
		if s.Now().Sub(u.Updated) >= UploadTTL {
			out = append(out, u)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ---- host partial files ----

// MkdirAll creates dir and its missing parents, each taking its folder's owner.
func (h *Host) MkdirAll(ctx context.Context, dir string) error {
	dir, err := Clean(dir)
	if err != nil {
		return err
	}
	cur := "/"
	for _, part := range strings.Split(strings.Trim(dir, "/"), "/") {
		if part == "" {
			continue
		}
		cur = path.Join(cur, part)
		fi, err := h.root.Stat(rel(cur))
		if err == nil {
			if !fi.IsDir() {
				return &PathError{Op: "mkdir", Path: cur, Err: ErrNotDir}
			}
			continue
		}
		if err := h.Mkdir(ctx, cur); err != nil && !errors.Is(err, ErrExists) {
			return err
		}
	}
	return nil
}

// OpenPartial opens (creating it if needed) a partial upload file for appending.
func (h *Host) OpenPartial(p string) (*os.File, error) {
	p, err := Clean(p)
	if err != nil {
		return nil, err
	}
	f, err := h.root.OpenFile(rel(p), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, hostErr("upload", p, err)
	}
	return f, nil
}

// PartialSize is how much of an upload has arrived; 0 if the partial file is gone.
func (h *Host) PartialSize(p string) int64 {
	fi, err := h.root.Lstat(rel(p))
	if err != nil || !fi.Mode().IsRegular() {
		return 0
	}
	return fi.Size()
}

// FinishPartial puts a complete partial file in place with one rename. Over an
// existing file it takes that file's mode and owner; a new file gets 0644 and its
// folder's owner.
func (h *Host) FinishPartial(ctx context.Context, partial, target string, overwrite bool) (Entry, error) {
	rp, rt := rel(partial), rel(target)
	mode, uid, gid := fs.FileMode(0o644), -1, -1
	if old, err := h.root.Lstat(rt); err == nil {
		switch {
		case !overwrite:
			return Entry{}, &PathError{Op: "upload", Path: target, Err: ErrExists}
		case old.IsDir():
			return Entry{}, &PathError{Op: "upload", Path: target, Err: ErrIsDir}
		case old.Mode().IsRegular():
			mode = old.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
			uid, gid = ownerOf(old)
		}
	}
	if err := h.root.Chmod(rp, mode); err != nil {
		return Entry{}, hostErr("upload", target, err)
	}
	if uid >= 0 {
		_ = h.root.Lchown(rp, uid, gid)
	} else {
		h.inherit(rp)
	}
	if err := h.root.Rename(rp, rt); err != nil {
		return Entry{}, hostErr("upload", target, err)
	}
	return h.Stat(ctx, target)
}

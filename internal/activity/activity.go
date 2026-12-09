// Package activity writes the activity log: a capped JSON-lines file in the state
// directory. Milestone 1 records sign-in events; later milestones add every
// state-changing action and the viewer.
package activity

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// FileName is the log file inside the state directory.
const FileName = "activity.jsonl"

// PanelHost is the Host of entries about Docklet itself: sign-in and settings.
const PanelHost = "panel"

// DefaultCap is the size at which the oldest half of the log is dropped.
const DefaultCap = 50 << 20

// Entry is one line of the log. Never put secrets in Detail.
type Entry struct {
	Time   time.Time `json:"time"`
	Who    string    `json:"who"`    // "admin" or "system"
	Type   string    `json:"type"`   // signin, containers, files, hosts, settings, updates, alerts
	Action string    `json:"action"` // e.g. "Signed in", "Failed sign-in", "Locked"
	Result string    `json:"result"` // ok, failed, locked, cancelled
	Target string    `json:"target,omitempty"`
	Host   string    `json:"host,omitempty"`
	IP     string    `json:"ip,omitempty"`
	Detail string    `json:"detail,omitempty"`
}

// Log appends entries to the file.
type Log struct {
	mu   sync.Mutex
	path string
	cap  int64
	now  func() time.Time
}

// Open returns a Log writing to dir/activity.jsonl.
func Open(dir string) *Log {
	return &Log{path: filepath.Join(dir, FileName), cap: DefaultCap, now: time.Now}
}

// Add appends e, filling in the time. Errors are swallowed: the activity log must
// never block a sign-in.
func (l *Log) Add(e Entry) {
	if l == nil {
		return
	}
	if e.Time.IsZero() {
		e.Time = l.now().UTC()
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(b, '\n'))
	fi, _ := f.Stat()
	f.Close()
	if fi != nil && fi.Size() > l.cap {
		l.trim()
	}
}

// trim keeps the newest half of the file.
func (l *Log) trim() {
	b, err := os.ReadFile(l.path)
	if err != nil {
		return
	}
	cut := len(b) / 2
	if i := bytes.IndexByte(b[cut:], '\n'); i >= 0 {
		cut += i + 1
	}
	tmp := l.path + ".tmp"
	if os.WriteFile(tmp, b[cut:], 0o600) == nil {
		_ = os.Rename(tmp, l.path)
	}
}

// Facts are the file's path, size and cap, without reading it.
func (l *Log) Facts() Facts {
	if l == nil {
		return Facts{}
	}
	f := Facts{Path: l.path, Cap: l.cap}
	if fi, err := os.Stat(l.path); err == nil {
		f.Size = fi.Size()
	}
	return f
}

// Recent returns up to n newest entries matching keep (nil keeps all), newest first.
func (l *Log) Recent(n int, keep func(Entry) bool) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.Open(l.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var all []Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil && (keep == nil || keep(e)) {
			all = append(all, e)
		}
	}
	out := make([]Entry, 0, n)
	for i := len(all) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, all[i])
	}
	return out
}

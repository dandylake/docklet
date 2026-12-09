package activity

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Query filters the log. Zero fields don't filter.
type Query struct {
	Type  string    // signin, containers, files, hosts, settings, updates, alerts
	Host  string    // a host's name, or PanelHost
	Since time.Time // entries at or after
	Text  string    // in who, action, target, host, IP or detail; case ignored
	// Before pages: only entries older than this (the last one of the page before).
	Before time.Time
}

// Match tells whether e passes the filter, Before aside.
func (q Query) Match(e Entry) bool {
	if q.Type != "" && e.Type != q.Type || q.Host != "" && e.Host != q.Host || !q.Since.IsZero() && e.Time.Before(q.Since) {
		return false
	}
	if q.Text == "" {
		return true
	}
	t := strings.ToLower(q.Text)
	for _, f := range []string{e.Action, e.Target, e.IP, e.Detail, e.Who, e.Host} {
		if strings.Contains(strings.ToLower(f), t) {
			return true
		}
	}
	return false
}

// Page is one page of the log, newest first, with what the viewer's footer says.
type Page struct {
	Entries []Entry `json:"entries"`
	// Total is how many entries match the filter, on every page.
	Total int `json:"total"`
	// Next is the Before of the next page; zero when this is the last.
	Next  *time.Time `json:"next,omitempty"`
	File  Facts      `json:"file"`
	Hosts []string   `json:"hosts"` // every host in the log, for the host filter
}

// Facts describe the log file.
type Facts struct {
	Path   string     `json:"path"`
	Size   int64      `json:"size"`
	Cap    int64      `json:"cap"`
	Oldest *time.Time `json:"oldest,omitempty"`
}

// Page returns up to limit entries matching q, newest first.
func (l *Log) Page(q Query, limit int) (Page, error) {
	p := Page{Entries: []Entry{}, Hosts: []string{}, File: Facts{Path: l.path, Cap: l.cap}}
	hosts := map[string]bool{}
	var oldest time.Time
	more := false
	err := l.scan(func(line []byte, size int64) error {
		p.File.Size = size
		r, ok := readRaw(line)
		if !ok {
			return nil
		}
		oldest = r.time // the scan goes back in time: the last one seen is the oldest
		if r.host != "" && !hosts[r.host] {
			hosts[r.host] = true
			p.Hosts = append(p.Hosts, r.host)
		}
		e, ok := r.match(q)
		if !ok {
			return nil
		}
		p.Total++
		if !q.Before.IsZero() && !r.time.Before(q.Before) {
			return nil
		}
		if len(p.Entries) == limit {
			more = true
			return nil
		}
		if e == nil {
			if e = r.decode(); e == nil {
				return nil
			}
		}
		p.Entries = append(p.Entries, *e)
		return nil
	})
	if !oldest.IsZero() {
		p.File.Oldest = &oldest
	}
	if more {
		next := p.Entries[len(p.Entries)-1].Time
		p.Next = &next
	}
	slices.Sort(p.Hosts)
	return p, err
}

// Each calls fn for every entry matching q, newest first, until fn fails.
func (l *Log) Each(q Query, fn func(Entry) error) error {
	return l.scan(func(line []byte, _ int64) error {
		r, ok := readRaw(line)
		if !ok || !q.Before.IsZero() && !r.time.Before(q.Before) {
			return nil
		}
		e, ok := r.match(q)
		if !ok {
			return nil
		}
		if e == nil {
			if e = r.decode(); e == nil {
				return nil
			}
		}
		return fn(*e)
	})
}

// raw is a line of the log with the fields filters look at read straight from its
// JSON, which is much quicker than decoding every line of a full log. The log's
// own lines always allow it; others are decoded.
type raw struct {
	line      []byte
	time      time.Time
	typ, host string
	e         *Entry // decoded, when it had to be
}

func readRaw(line []byte) (raw, bool) {
	r := raw{line: line}
	t, ok1 := field(line, "time")
	typ, ok2 := field(line, "type")
	host, ok3 := field(line, "host")
	if ok1 && ok2 && ok3 {
		if tt, err := time.Parse(time.RFC3339Nano, t); err == nil {
			r.time, r.typ, r.host = tt, typ, host
			return r, true
		}
	}
	if r.e = r.decode(); r.e == nil {
		return r, false
	}
	r.time, r.typ, r.host = r.e.Time, r.e.Type, r.e.Host
	return r, true
}

func (r *raw) decode() *Entry {
	if r.e != nil {
		return r.e
	}
	var e Entry
	if len(r.line) == 0 || json.Unmarshal(r.line, &e) != nil {
		return nil
	}
	r.e = &e
	return r.e
}

// match applies q (Before aside), decoding only to check the text. The entry is
// returned when it was decoded.
func (r *raw) match(q Query) (*Entry, bool) {
	if q.Type != "" && r.typ != q.Type || q.Host != "" && r.host != q.Host || !q.Since.IsZero() && r.time.Before(q.Since) {
		return nil, false
	}
	if q.Text == "" {
		return r.e, true
	}
	// Text in a field is in the line as written, unless JSON escaped it.
	if r.e == nil && writtenAsIs(q.Text) && !bytes.Contains(bytes.ToLower(r.line), []byte(strings.ToLower(q.Text))) {
		return nil, false
	}
	e := r.decode()
	return e, e != nil && q.Match(*e)
}

// writtenAsIs tells whether encoding/json writes s unchanged inside a string.
func writtenAsIs(s string) bool {
	for _, c := range s {
		if c < 0x20 || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' || c == '\u2028' || c == '\u2029' || c == utf8.RuneError {
			return false
		}
	}
	return true
}

// field reads a string field as encoding/json writes it. ok is false when it's
// missing (as "" when omitted is a fine answer, a missing key reads as "") or
// escaped. A key can't appear inside a value: quotes there are escaped.
func field(line []byte, key string) (string, bool) {
	i := bytes.Index(line, []byte(`"`+key+`":"`))
	if i < 0 {
		return "", !bytes.Contains(line, []byte(`"`+key+`":`))
	}
	v := line[i+len(key)+4:]
	j := bytes.IndexByte(v, '"')
	if j < 0 || bytes.IndexByte(v[:j], '\\') >= 0 {
		return "", false
	}
	return string(v[:j]), true
}

// chunk is how much of the file is read at a time, from the end.
const chunk = 64 << 10

// scan reads the log's lines from the end, newest first, without holding up
// writers. It reads the file as it was when opened: a trim replaces the file and
// leaves the open one whole, and a line half-written at the end is left out.
func (l *Log) scan(fn func(line []byte, size int64) error) error {
	f, err := os.Open(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	size := fi.Size()
	end := size
	var tail []byte // the start of a line whose beginning is further back
	buf := make([]byte, chunk)
	first := true
	for end > 0 {
		n := int64(chunk)
		if end < n {
			n = end
		}
		if _, err := f.ReadAt(buf[:n], end-n); err != nil && err != io.EOF {
			return err
		}
		end -= n
		block := append(append([]byte(nil), buf[:n]...), tail...)
		if first {
			first = false
			// Only whole lines: one being written now ends without a newline.
			if i := bytes.LastIndexByte(block, '\n'); i >= 0 {
				block = block[:i+1]
			} else {
				block = nil
			}
		}
		// Every line but the first in the block is whole; the first may go on further back.
		lines := bytes.Split(bytes.TrimSuffix(block, []byte("\n")), []byte("\n"))
		start := 0
		if end > 0 {
			tail, start = lines[0], 1
		} else {
			tail = nil
		}
		for i := len(lines) - 1; i >= start; i-- {
			if len(lines[i]) == 0 {
				continue
			}
			if err := fn(lines[i], size); err != nil {
				return err
			}
		}
	}
	return nil
}

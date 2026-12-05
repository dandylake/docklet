// Package logring keeps the last lines of Docklet's own log in memory, for the
// diagnostics file on Settings · About.
package logring

import (
	"bytes"
	"sync"
)

// Keep is how many lines a Ring holds by default.
const Keep = 1000

// maxLine cuts very long lines, so a ring stays a few hundred kilobytes.
const maxLine = 4 << 10

// Ring is an io.Writer that keeps the last n complete lines written to it.
type Ring struct {
	mu      sync.Mutex
	lines   []string
	next    int
	full    bool
	partial []byte
}

// New returns a ring of n lines.
func New(n int) *Ring { return &Ring{lines: make([]string, n)} }

// Write splits p into lines; a trailing part waits for the rest of its line.
func (r *Ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := p
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			if len(r.partial) < maxLine {
				r.partial = append(r.partial, b[:min(len(b), maxLine-len(r.partial))]...)
			}
			break
		}
		line := append(r.partial, b[:min(i, maxLine)]...)
		r.partial = nil
		r.add(string(line))
		b = b[i+1:]
	}
	return len(p), nil
}

func (r *Ring) add(s string) {
	if len(r.lines) == 0 {
		return
	}
	r.lines[r.next] = s
	r.next = (r.next + 1) % len(r.lines)
	if r.next == 0 {
		r.full = true
	}
}

// Lines returns the kept lines, oldest first.
func (r *Ring) Lines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.full {
		return append([]string(nil), r.lines[:r.next]...)
	}
	return append(append([]string(nil), r.lines[r.next:]...), r.lines[:r.next]...)
}

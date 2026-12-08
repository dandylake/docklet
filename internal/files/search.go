package files

import (
	"bytes"
	"context"
	"io"
	"path"
	"strings"
	"unicode/utf8"
)

// ListFunc lists one folder of a location: usually Location.List.
type ListFunc func(ctx context.Context, dir string) ([]Entry, error)

// OpenFunc reads one file of a location: usually Location.Open.
type OpenFunc func(ctx context.Context, p string) (io.ReadCloser, Entry, error)

// SearchOptions controls Search. The time limit is the context's deadline.
type SearchOptions struct {
	// Query is matched against names, case ignored.
	Query string
	// Hidden matches and enters dot names. A query starting with "." does too.
	Hidden bool
	// Skip lists folders that are neither matched nor entered.
	Skip []string
	// MaxMatches and MaxEntries (entries looked at) stop the search early; 0 means no limit.
	MaxMatches int
	MaxEntries int

	// Contents also looks for the query inside files whose name doesn't match:
	// regular files of at most MaxFileSize bytes that aren't binary, read through Open.
	Contents bool
	Open     OpenFunc
	// MaxFileSize is the largest file read; 0 means 1 MiB.
	MaxFileSize int64
	// MaxBytes stops the search once this much has been read in all; 0 means no limit.
	MaxBytes int64
}

// Match is one file or folder whose name, or text inside, matched.
type Match struct {
	Path  string `json:"path"` // location path, starting with "/"
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	// By is "name" or "contents"; empty from a container's own search, which matches names.
	By string `json:"by,omitempty"`
	// Lines are the first lines that matched, for a contents match.
	Lines []Line `json:"lines,omitempty"`
}

// Line is one line of a file that holds the query, numbered from 1.
type Line struct {
	N    int    `json:"n"`
	Text string `json:"text"`
}

// Why a search stopped early.
const (
	StoppedByMatches = "matches"
	StoppedByEntries = "entries"
	StoppedByBytes   = "bytes"
	StoppedByTime    = "time"
)

// SearchResult is what a search found.
type SearchResult struct {
	Matches []Match `json:"matches"`
	// Walked counts the entries looked at, and Read the bytes read for contents.
	Walked int   `json:"-"`
	Read   int64 `json:"-"`
	// Stopped says the search hit a limit before it finished: more matches may exist.
	Stopped bool `json:"stopped"`
	// StoppedBy names the limit, one of the StoppedBy constants.
	StoppedBy string `json:"-"`
}

const (
	defaultMaxFileSize = 1 << 20
	// maxLines is how many matched lines a contents match keeps, and lineCut how
	// many bytes of each.
	maxLines = 3
	lineCut  = 240
)

// Search walks the folders below dir, breadth first, collecting entries whose
// name contains the query and, with Contents, files that hold it. Links are
// matched but never followed or read. It fails only when dir itself can't be
// listed; folders below it that can't be, and files that can't be read, are passed over.
func Search(ctx context.Context, list ListFunc, dir string, o SearchOptions) (SearchResult, error) {
	q := strings.ToLower(o.Query)
	hidden := o.Hidden || strings.HasPrefix(q, ".")
	skip := map[string]bool{}
	for _, p := range o.Skip {
		skip[p] = true
	}
	maxFile := o.MaxFileSize
	if maxFile <= 0 {
		maxFile = defaultMaxFileSize
	}
	res := SearchResult{Matches: []Match{}}
	stop := func(by string) (SearchResult, error) {
		res.Stopped, res.StoppedBy = true, by
		return res, nil
	}
	// add reports false when the match limit is already reached.
	add := func(m Match) bool {
		if o.MaxMatches > 0 && len(res.Matches) == o.MaxMatches {
			return false
		}
		res.Matches = append(res.Matches, m)
		return true
	}
	queue := []string{dir}
	for len(queue) > 0 {
		if ctx.Err() != nil {
			return stop(StoppedByTime)
		}
		d := queue[0]
		queue = queue[1:]
		entries, err := list(ctx, d)
		if err != nil && d == dir {
			if ctx.Err() != nil {
				return stop(StoppedByTime)
			}
			return SearchResult{}, err
		}
		for _, e := range entries {
			if res.Walked++; o.MaxEntries > 0 && res.Walked > o.MaxEntries {
				res.Walked--
				return stop(StoppedByEntries)
			}
			if !hidden && strings.HasPrefix(e.Name, ".") {
				continue
			}
			p := path.Join(d, e.Name)
			if skip[p] {
				continue
			}
			m := Match{Path: p, Type: e.Type, Size: e.Size, MTime: e.MTime}
			switch {
			case strings.Contains(strings.ToLower(e.Name), q):
				m.By = "name"
				if !add(m) {
					return stop(StoppedByMatches)
				}
			case o.Contents && o.Open != nil && e.Type == "file" && e.Size <= maxFile:
				if o.MaxBytes > 0 && res.Read+e.Size > o.MaxBytes {
					return stop(StoppedByBytes)
				}
				lines, n := grepFile(ctx, o.Open, p, q, maxFile)
				res.Read += n
				if ctx.Err() != nil {
					return stop(StoppedByTime)
				}
				if len(lines) > 0 {
					m.By, m.Lines = "contents", lines
					if !add(m) {
						return stop(StoppedByMatches)
					}
				}
			}
			if e.Type == "dir" {
				queue = append(queue, p)
			}
		}
	}
	return res, nil
}

// grepFile gives the first lines of a text file that hold q (lower case), and how
// many bytes it read. A binary file, one that grew past limit, or one that can't
// be read holds nothing.
func grepFile(ctx context.Context, open OpenFunc, p, q string, limit int64) ([]Line, int64) {
	rc, e, err := open(ctx, p)
	if err != nil {
		return nil, 0
	}
	defer rc.Close()
	if e.Type != "" && e.Type != "file" {
		return nil, 0
	}
	b, err := io.ReadAll(io.LimitReader(ctxReader{ctx, rc}, limit+1))
	n := int64(len(b))
	if err != nil || n > limit || IsBinary(b) {
		return nil, n
	}
	var out []Line
	for i, line := range bytes.Split(b, []byte("\n")) {
		s := strings.TrimSuffix(string(line), "\r")
		at := strings.Index(strings.ToLower(s), q)
		if at < 0 {
			continue
		}
		out = append(out, Line{N: i + 1, Text: excerpt(s, at)})
		if len(out) == maxLines {
			break
		}
	}
	return out, n
}

// excerpt cuts a long line to about lineCut bytes around byte at, the start of
// the match, marking what was left out with "…".
func excerpt(s string, at int) string {
	if len(s) <= lineCut {
		return s
	}
	from := max(0, at-lineCut/4)
	if from > len(s)-lineCut {
		from = len(s) - lineCut
	}
	to := from + lineCut
	for from > 0 && !utf8.RuneStart(s[from]) {
		from--
	}
	for to < len(s) && !utf8.RuneStart(s[to]) {
		to++
	}
	out := s[from:to]
	if from > 0 {
		out = "…" + out
	}
	if to < len(s) {
		out += "…"
	}
	return out
}

// Searcher is a location that searches its own folders faster than Search can by
// listing them one by one: a container, with one find.
type Searcher interface {
	Search(ctx context.Context, dir string, o SearchOptions) (SearchResult, error)
}

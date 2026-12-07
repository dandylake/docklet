package files

import (
	"context"
	"path"
	"strings"
)

// ListFunc lists one folder of a location: usually Location.List.
type ListFunc func(ctx context.Context, dir string) ([]Entry, error)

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
}

// Match is one file or folder whose name matched.
type Match struct {
	Path  string `json:"path"` // location path, starting with "/"
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

// SearchResult is what a search found.
type SearchResult struct {
	Matches []Match `json:"matches"`
	// Walked counts the entries looked at.
	Walked int `json:"-"`
	// Stopped says the search hit a limit before it finished: more matches may exist.
	Stopped bool `json:"stopped"`
}

// Search walks the folders below dir, breadth first, collecting entries whose
// name contains the query. Links are matched but never followed. It fails only
// when dir itself can't be listed; folders below it that can't be are passed over.
func Search(ctx context.Context, list ListFunc, dir string, o SearchOptions) (SearchResult, error) {
	q := strings.ToLower(o.Query)
	hidden := o.Hidden || strings.HasPrefix(q, ".")
	skip := map[string]bool{}
	for _, p := range o.Skip {
		skip[p] = true
	}
	res := SearchResult{Matches: []Match{}}
	queue := []string{dir}
	for len(queue) > 0 {
		if ctx.Err() != nil {
			res.Stopped = true
			return res, nil
		}
		d := queue[0]
		queue = queue[1:]
		entries, err := list(ctx, d)
		if err != nil && d == dir {
			if ctx.Err() != nil {
				res.Stopped = true
				return res, nil
			}
			return SearchResult{}, err
		}
		for _, e := range entries {
			if res.Walked++; o.MaxEntries > 0 && res.Walked > o.MaxEntries {
				res.Walked--
				res.Stopped = true
				return res, nil
			}
			if !hidden && strings.HasPrefix(e.Name, ".") {
				continue
			}
			p := path.Join(d, e.Name)
			if skip[p] {
				continue
			}
			if strings.Contains(strings.ToLower(e.Name), q) {
				if o.MaxMatches > 0 && len(res.Matches) == o.MaxMatches {
					res.Stopped = true
					return res, nil
				}
				res.Matches = append(res.Matches, Match{Path: p, Type: e.Type, Size: e.Size, MTime: e.MTime})
			}
			if e.Type == "dir" {
				queue = append(queue, p)
			}
		}
	}
	return res, nil
}

// Searcher is a location that searches its own folders faster than Search can by
// listing them one by one: a container, with one find.
type Searcher interface {
	Search(ctx context.Context, dir string, o SearchOptions) (SearchResult, error)
}

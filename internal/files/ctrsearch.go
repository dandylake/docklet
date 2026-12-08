package files

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"
	"time"

	"docklet/internal/docker"
)

// watchScript runs the command in its arguments after a time limit in seconds. It
// prints the command's process id first, so the search can kill it by id, and
// starts a watchdog that kills it when the time is up: an exec keeps running in the
// container after its output is closed, and the id may never have arrived. The
// watchdog checks once a second and goes when the command does; its output goes
// nowhere, so it doesn't hold the exec open. The query only
// ever reaches find as an argument, never as shell text.
const watchScript = `t=$1; shift; "$@" & p=$!; echo $p; (while [ "$t" -gt 0 ] && kill -0 $p; do sleep 1; t=$((t-1)); done; kill $p) >/dev/null 2>&1 & wait $p`

// watchedCmd is the exec command for cmd with a time limit.
func watchedCmd(seconds int, cmd ...string) []string {
	return append([]string{"sh", "-c", watchScript, "sh", strconv.Itoa(seconds)}, cmd...)
}

// errSearchDone stops reading find's output once the search has what it needs.
var errSearchDone = errors.New("search done")

// Search runs one find below dir. It stops at o.MaxMatches or when ctx ends,
// and then kills find: an exec keeps running in the container after its
// output is closed. MaxEntries and Skip don't apply.
func (c *Ctr) Search(ctx context.Context, dir string, o SearchOptions) (SearchResult, error) {
	dir, err := Clean(dir)
	if err != nil {
		return SearchResult{}, err
	}
	if err := c.confine(ctx, "search", dir); err != nil {
		return SearchResult{}, err
	}
	start := dirArg(c.full(dir))
	limit := int(execTimeout / time.Second)
	if dl, ok := ctx.Deadline(); ok {
		limit = max(1, int(time.Until(dl).Seconds())+1)
	}
	args := watchedCmd(limit, "find", start, "-mindepth", "1")
	if start == "/." {
		// The kernel's folders: huge, never what anyone is looking for.
		for _, k := range []string{"/./proc", "/./sys", "/./dev"} {
			args = append(args, "-path", k, "-prune", "-o")
		}
	}
	if !o.Hidden && !strings.HasPrefix(o.Query, ".") {
		args = append(args, "-name", ".*", "-prune", "-o")
	}
	args = append(args, "-iname", "*"+globEscape(o.Query)+"*", "-exec", "stat", "-c", statFormat, "{}", "+")

	res := SearchResult{Matches: []Match{}}
	var pid, buf string
	var stderr strings.Builder
	line := func(l string) error {
		if pid == "" {
			pid = l
			return nil
		}
		e, name, ok := parseStat(l)
		if !ok {
			return nil
		}
		real := path.Clean(name)
		if !c.inside(real) {
			return nil
		}
		if o.MaxMatches > 0 && len(res.Matches) == o.MaxMatches {
			res.Stopped = true
			return errSearchDone
		}
		p := "/" + strings.TrimPrefix(strings.TrimPrefix(real, c.base), "/")
		res.Matches = append(res.Matches, Match{Path: p, Type: e.Type, Size: e.Size, MTime: e.MTime})
		return nil
	}
	code, err := c.dc.Exec(ctx, c.id, docker.ExecConfig{Cmd: args, User: "0"}, func(f docker.Frame) error {
		if f.Stream == 2 {
			stderr.Write(f.Data)
			return nil
		}
		buf += string(f.Data)
		for {
			i := strings.IndexByte(buf, '\n')
			if i < 0 {
				return nil
			}
			l := buf[:i]
			buf = buf[i+1:]
			if err := line(l); err != nil {
				return err
			}
		}
	})
	switch {
	case errors.Is(err, errSearchDone), err != nil && ctx.Err() != nil:
		res.Stopped, res.StoppedBy = true, StoppedByMatches
		if !errors.Is(err, errSearchDone) {
			res.StoppedBy = StoppedByTime
		}
		c.kill(pid)
		return res, nil
	case err != nil:
		var de *docker.Error
		if errors.As(err, &de) && de.Status == 409 {
			return SearchResult{}, ErrNotRunning
		}
		return SearchResult{}, err
	case code == 126 || code == 127:
		return SearchResult{}, ErrNoTools
	case code != 0 && len(res.Matches) == 0 && strings.Contains(stderr.String(), start+":"):
		return SearchResult{}, ctrErr("search", dir, stderr.String())
	}
	return res, nil
}

// kill ends a search's find, whatever happened to the request that started it.
func (c *Ctr) kill(pid string) {
	if pid == "" || strings.Trim(pid, "0123456789") != "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c.dc.Exec(ctx, c.id, docker.ExecConfig{Cmd: []string{"kill", pid}, User: "0"}, func(docker.Frame) error { return nil })
}

// globEscape makes text match itself in a find -name pattern.
func globEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`*?[]\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

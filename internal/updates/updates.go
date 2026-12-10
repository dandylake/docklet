// Package updates checks GitHub once a day for a newer Docklet release.
//
// The check is one GET to GitHub's releases API with a plain "Docklet" user agent:
// no version, no install ID. Turned off, Docklet makes no outside requests of its
// own. The check only says whether a newer image exists; Update Docklet (Settings ·
// General) moves to it, when asked.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LatestURL is the GitHub API address of Docklet's latest release.
const LatestURL = "https://api.github.com/repos/dandylake/docklet/releases/latest"

// Every is how often the daily check runs.
const Every = 24 * time.Hour

// States of a check.
const (
	UpToDate  = "up_to_date"
	Available = "available"
	Failed    = "failed"    // no check has worked yet
	Unchecked = "unchecked" // no check has run yet
)

// Status is what Settings shows.
type Status struct {
	State   string `json:"state"`
	Current string `json:"current"`
	// Dev is a development build: its version isn't a release, so the comparison
	// uses its last tag, or none at all.
	Dev bool `json:"dev"`
	// Latest is the newest release's version and NotesURL its release page.
	Latest    string     `json:"latest,omitempty"`
	NotesURL  string     `json:"notesUrl,omitempty"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"` // the last check that worked
	// Error is why the last check failed; the rest stays as the last good answer.
	Error    string     `json:"error,omitempty"`
	FailedAt *time.Time `json:"failedAt,omitempty"`
	Enabled  bool       `json:"enabled"`
}

// Checker runs the check and remembers its last result.
type Checker struct {
	Current string
	URL     string
	Client  *http.Client
	Enabled func() bool // the "Check daily for new releases" setting
	Now     func() time.Time

	mu   sync.Mutex
	last Status
}

// New returns a checker for the running version.
func New(current string, enabled func() bool) *Checker {
	return &Checker{Current: current, URL: LatestURL, Client: &http.Client{Timeout: 15 * time.Second}, Enabled: enabled, Now: time.Now}
}

// Status is the last result.
func (c *Checker) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.last
	if s.State == "" {
		s.State = Unchecked
	}
	s.Current = c.Current
	_, s.Dev = parseCurrent(c.Current)
	s.Enabled = c.Enabled == nil || c.Enabled()
	return s
}

// Run checks shortly after start and then daily, while the setting is on.
func (c *Checker) Run(ctx context.Context) {
	wait := time.Minute
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = time.Hour // look again soon when the setting is off or the check failed
		if c.Enabled != nil && !c.Enabled() {
			continue
		}
		if st := c.Check(ctx); st.Error == "" {
			wait = Every
		}
	}
}

// Check asks GitHub now and returns the new status. A failed check keeps the last
// good answer and adds the reason.
func (c *Checker) Check(ctx context.Context) Status {
	latest, notes, err := c.fetch(ctx)
	now := c.Now()
	c.mu.Lock()
	if err != nil {
		c.last.Error, c.last.FailedAt = err.Error(), &now
		if c.last.CheckedAt == nil {
			c.last.State = Failed
		}
	} else {
		c.last = Status{Latest: latest, NotesURL: notes, CheckedAt: &now, State: compare(c.Current, latest)}
	}
	c.mu.Unlock()
	return c.Status()
}

func (c *Checker) fetch(ctx context.Context) (version, notes string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "Docklet")
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := c.Client.Do(req)
	if err != nil {
		var ue interface{ Timeout() bool }
		if errors.As(err, &ue) && ue.Timeout() {
			return "", "", errors.New("GitHub didn't answer in time")
		}
		return "", "", errors.New("couldn't reach GitHub")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests {
			return "", "", errors.New("GitHub's rate limit was reached; try again later")
		}
		return "", "", fmt.Errorf("GitHub answered %d", res.StatusCode)
	}
	var rel struct {
		Tag string `json:"tag_name"`
		URL string `json:"html_url"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&rel); err != nil || rel.Tag == "" {
		return "", "", errors.New("GitHub's answer didn't name a release")
	}
	v, ok := parse(rel.Tag)
	if !ok {
		return "", "", fmt.Errorf("the latest release %q isn't a version Docklet understands", rel.Tag)
	}
	if !strings.HasPrefix(rel.URL, "https://github.com/") {
		rel.URL = ""
	}
	return v.String(), rel.URL, nil
}

// compare says whether latest is newer than the running version.
func compare(current, latest string) string {
	cur, _ := parseCurrent(current)
	l, ok := parse(latest)
	if !ok {
		return UpToDate
	}
	if cur == nil || less(*cur, l) {
		return Available
	}
	return UpToDate
}

type semver struct {
	major, minor, patch int
	pre                 string // "rc.1"; empty for a release
}

func (v semver) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch)
	if v.pre != "" {
		s += "-" + v.pre
	}
	return s
}

var (
	semverRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.]+))?$`)
	// git describe without its "-dirty": v0.2.0-3-gabc1234
	describeRe = regexp.MustCompile(`^(v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.]+)?)-\d+-g[0-9a-f]+$`)
)

func parse(s string) (semver, bool) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return semver{}, false
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[2])
	c, _ := strconv.Atoi(m[3])
	return semver{a, b, c, m[4]}, true
}

// parseCurrent reads the running version. A release (1.2.3, 1.2.3-rc.1) isn't dev.
// A git describe of a tag compares by that tag and is dev; anything else (dev,
// edge-abc1234, pr-12) has no version to compare and is dev.
func parseCurrent(s string) (*semver, bool) {
	if v, ok := parse(s); ok && !strings.HasSuffix(s, "-dirty") {
		return &v, false
	}
	tag := strings.TrimSuffix(s, "-dirty")
	if m := describeRe.FindStringSubmatch(tag); m != nil {
		tag = m[1]
	}
	if v, ok := parse(tag); ok {
		return &v, true
	}
	return nil, true
}

// less orders versions as semver does: a prerelease comes before its release.
func less(a, b semver) bool {
	if a.major != b.major {
		return a.major < b.major
	}
	if a.minor != b.minor {
		return a.minor < b.minor
	}
	if a.patch != b.patch {
		return a.patch < b.patch
	}
	switch {
	case a.pre == b.pre:
		return false
	case a.pre == "":
		return false
	case b.pre == "":
		return true
	}
	ap, bp := strings.Split(a.pre, "."), strings.Split(b.pre, ".")
	for i := 0; i < len(ap) && i < len(bp); i++ {
		if ap[i] == bp[i] {
			continue
		}
		an, aerr := strconv.Atoi(ap[i])
		bn, berr := strconv.Atoi(bp[i])
		switch {
		case aerr == nil && berr == nil:
			return an < bn
		case aerr == nil:
			return true
		case berr == nil:
			return false
		}
		return ap[i] < bp[i]
	}
	return len(ap) < len(bp)
}

// Newer says whether release b comes after release a (0.4.0 < 0.5.0-rc.1 < 0.5.0);
// false when either isn't a version.
func Newer(a, b string) bool {
	x, ok := parse(a)
	y, ok2 := parse(b)
	return ok && ok2 && less(x, y)
}

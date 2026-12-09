// Package imageupdates finds newer images for the containers on a host and keeps
// what the panel knows about them: the last check, skipped versions, and the
// updates it made (for Roll back).
//
// Three kinds of update, from the Image updates board:
//   - New build: the tag a container uses points at a newer image (same tag, newer
//     digest). Pull and recreate; compose.yaml doesn't change.
//   - New version: a newer tag in the same line (grafana 11.2 → 11.3.1). The image
//     line in compose.yaml changes.
//   - Major: a newer tag in a later line, which may break things.
package imageupdates

import (
	"regexp"
	"strconv"
	"strings"
)

// Kinds of update.
const (
	Build   = "build"
	Version = "version"
	Major   = "major"
)

// version is a tag read as numbers: "v3.1" is {v, [3 1], ""}, "29-apache" is
// {"", [29], "-apache"}.
type version struct {
	prefix string
	parts  []int
	suffix string
}

var versionRe = regexp.MustCompile(`^(v?)(\d+(?:\.\d+)*)((?:-[A-Za-z][A-Za-z0-9]*)*)$`)

func parseVersion(tag string) (version, bool) {
	m := versionRe.FindStringSubmatch(tag)
	if m == nil {
		return version{}, false
	}
	var v version
	v.prefix, v.suffix = m[1], m[3]
	for _, p := range strings.Split(m[2], ".") {
		n, err := strconv.Atoi(p)
		if err != nil || len(p) > 9 {
			return version{}, false
		}
		v.parts = append(v.parts, n)
	}
	return v, true
}

// cmp compares a and b over their first n parts, missing parts counting as 0.
func cmp(a, b []int, n int) int {
	for i := range n {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// calendar tells a year-first version (2024.11, Home Assistant's), whose second
// part is a release that may break things, as a major version is elsewhere.
func calendar(v version) bool { return len(v.parts) >= 2 && v.parts[0] >= 2000 && v.parts[0] < 2200 }

// line is how many leading parts name a version line: the major (and, for calendar
// versions, the month).
func line(v version) int {
	if calendar(v) {
		return 2
	}
	return 1
}

// Newer picks the tag to offer instead of current among tags: the highest tag
// shaped like it (same "v", same suffix such as -alpine) that is newer over the
// parts current has, so a floating "29-apache" isn't offered "29.0.9-apache".
// A tag in the same line is a New version and is preferred; failing that, the
// highest tag of a later line is a Major. ok is false when there's nothing newer
// or current isn't a version ("latest", "stable", a branch).
func Newer(current string, tags []string) (tag, kind string, ok bool) {
	cur, isVer := parseVersion(current)
	if !isVer {
		return "", "", false
	}
	var best [2]string // same line, later line
	var bestV [2]version
	for _, t := range tags {
		v, ok := parseVersion(t)
		if !ok || v.prefix != cur.prefix || v.suffix != cur.suffix || len(v.parts) < len(cur.parts) {
			continue
		}
		if cmp(v.parts, cur.parts, len(cur.parts)) <= 0 {
			continue
		}
		i := 0
		if cmp(v.parts, cur.parts, min(line(cur), len(cur.parts))) != 0 {
			i = 1
		}
		n := max(len(v.parts), len(bestV[i].parts))
		if best[i] == "" || cmp(v.parts, bestV[i].parts, n) > 0 ||
			(cmp(v.parts, bestV[i].parts, n) == 0 && len(v.parts) > len(bestV[i].parts)) {
			best[i], bestV[i] = t, v
		}
	}
	switch {
	case best[0] != "":
		return best[0], Version, true
	case best[1] != "":
		return best[1], Major, true
	}
	return "", "", false
}

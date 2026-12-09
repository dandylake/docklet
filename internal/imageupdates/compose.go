package imageupdates

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
)

// ImageLine is a service's image line in a Compose file.
type ImageLine struct {
	N     int    `json:"n"`     // line number, from 1
	Text  string `json:"text"`  // the whole line as it is
	Value string `json:"value"` // the reference, without quotes
}

var (
	topKey    = regexp.MustCompile(`^([A-Za-z0-9_.-]+):\s*(#.*)?$`)
	keyLine   = regexp.MustCompile(`^(\s+)(["']?)([A-Za-z0-9_.-]+)(["']?):\s*(#.*)?$`)
	imageLine = regexp.MustCompile(`^(\s+image:\s*)(["']?)([^"'#\s]+)(["']?)(\s*(?:#.*)?)$`)
)

// FindImageLine finds a service's image line by reading the file's indentation:
// the top-level services key, the service's key below it, and the first image key
// inside that service's block. It's not a YAML parser, and doesn't need to be:
// anchors, flow style or an image set by a variable make it give up, and then
// Docklet doesn't change the file.
func FindImageLine(yaml []byte, service string) (ImageLine, error) {
	lines := strings.Split(string(yaml), "\n")
	inServices, inService := false, false
	svcIndent, keyIndent := -1, -1
	for i, raw := range lines {
		l := strings.TrimRight(raw, "\r")
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		indent := len(l) - len(strings.TrimLeft(l, " \t"))
		if indent == 0 {
			m := topKey.FindStringSubmatch(l)
			inServices = m != nil && m[1] == "services"
			inService = false
			continue
		}
		if !inServices {
			continue
		}
		if svcIndent < 0 {
			svcIndent = indent
		}
		if indent == svcIndent {
			m := keyLine.FindStringSubmatch(l)
			inService = m != nil && m[3] == service
			keyIndent = -1
			continue
		}
		if !inService || indent < svcIndent {
			continue
		}
		if keyIndent < 0 {
			keyIndent = indent
		}
		if indent != keyIndent {
			continue
		}
		if m := imageLine.FindStringSubmatch(l); m != nil {
			if strings.ContainsAny(m[3], "${*&") {
				return ImageLine{}, errors.New("the image is set by a variable or anchor")
			}
			return ImageLine{N: i + 1, Text: l, Value: m[3]}, nil
		}
		if strings.HasPrefix(strings.TrimSpace(l), "image:") {
			return ImageLine{}, errors.New("the image line isn't a plain value")
		}
	}
	return ImageLine{}, errors.New("no image line for " + service)
}

// ReplaceImage changes a service's image line to ref and leaves every other byte
// of the file as it was, quotes and comments on that line included.
func ReplaceImage(yaml []byte, service, ref string) ([]byte, ImageLine, error) {
	il, err := FindImageLine(yaml, service)
	if err != nil {
		return nil, il, err
	}
	lines := bytes.Split(yaml, []byte("\n"))
	line := lines[il.N-1]
	cr := bytes.HasSuffix(line, []byte("\r"))
	m := imageLine.FindSubmatch(bytes.TrimSuffix(line, []byte("\r")))
	next := string(m[1]) + string(m[2]) + ref + string(m[4]) + string(m[5])
	if cr {
		next += "\r"
	}
	lines[il.N-1] = []byte(next)
	return bytes.Join(lines, []byte("\n")), il, nil
}

// NewLine is what an image line reads with ref in it.
func (il ImageLine) NewLine(ref string) string {
	m := imageLine.FindStringSubmatch(il.Text)
	if m == nil {
		return il.Text
	}
	return m[1] + m[2] + ref + m[4] + m[5]
}

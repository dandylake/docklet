package templates

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"docklet/internal/run"
)

// Candidate is a value in a Compose file that usually changes between installs:
// a published port, a host folder, the time zone, an image tag or a secret. It
// can be turned into a fill-in.
type Candidate struct {
	ID     string `json:"id"`
	Value  string `json:"value"`
	Where  string `json:"where"` // e.g. "jellyfin · ports"
	Name   string `json:"name"`  // suggested fill-in name
	Label  string `json:"label"`
	Secret bool   `json:"secret,omitempty"`
	On     bool   `json:"on"` // suggested: ticked
	start  int
	end    int
}

// Meta is what a template keeps about one fill-in beyond the YAML itself.
type Meta struct {
	Label  string `json:"label,omitempty"`
	Secret bool   `json:"secret,omitempty"`
}

// Choice turns candidate ID into a fill-in called Name.
type Choice struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Secret bool   `json:"secret,omitempty"`
}

var (
	secretKey = regexp.MustCompile(`(?i)(PASS|SECRET|TOKEN|(^|_)KEY$|APIKEY|PRIVATE)`)
	validName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	portSpec  = regexp.MustCompile(`^(?:(\[[0-9a-fA-F:]*\]|[0-9.]+):)?([0-9]+):([0-9]+)(?:/(tcp|udp|sctp))?$`)
	tagged    = regexp.MustCompile(`^([^@\s]+/)?[^/:@\s]+:([A-Za-z0-9_][A-Za-z0-9_.-]{0,127})$`)
)

// line is one line of a Compose file, read just enough to find values in it.
type line struct {
	indent int
	item   bool   // starts with "- "
	key    string // "key:" after the indent and any "- "; empty when there is none
	keyCol int
	// The scalar after "key: " or "- ", without quotes or a trailing comment, and
	// where it sits in the file. Empty when there is none or it continues on the
	// next lines.
	val        string
	start, end int
}

func readLine(s string, off int) (line, bool) {
	l := line{}
	body := strings.TrimRight(s, "\r\n")
	for l.indent < len(body) && body[l.indent] == ' ' {
		l.indent++
	}
	rest := body[l.indent:]
	if rest == "" || rest[0] == '#' || rest == "---" {
		return l, false
	}
	col := l.indent
	if rest == "-" || strings.HasPrefix(rest, "- ") {
		l.item = true
		n := 1
		for n < len(rest) && rest[n] == ' ' {
			n++
		}
		rest, col = rest[n:], col+n
	}
	l.keyCol = col
	if k, v, ok := keyOf(rest); ok {
		l.key = k
		col += len(rest) - len(v)
		rest = v
	} else if !l.item {
		return l, false
	}
	l.val, l.start, l.end = scalar(rest)
	l.start += off + col
	l.end += off + col
	return l, true
}

// keyOf splits "key: value" or "key:"; a quoted key keeps no quotes.
func keyOf(s string) (key, rest string, ok bool) {
	k := s
	if len(s) > 0 && (s[0] == '"' || s[0] == '\'') {
		end := strings.IndexByte(s[1:], s[0])
		if end < 0 {
			return "", "", false
		}
		k = s[1 : end+1]
		s = s[end+2:]
		if !strings.HasPrefix(s, ":") {
			return "", "", false
		}
		s = s[1:]
	} else {
		i := 0
		for i < len(s) && s[i] != ':' && s[i] != ' ' && s[i] != '{' && s[i] != '[' && s[i] != '"' && s[i] != '\'' {
			i++
		}
		if i == 0 || i == len(s) || s[i] != ':' || (i+1 < len(s) && s[i+1] != ' ') {
			return "", "", false
		}
		k, s = s[:i], s[i+1:]
	}
	if s != "" && s[0] != ' ' {
		return "", "", false
	}
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return k, s[n:], true
}

// scalar reads a one-line scalar from the start of s: the text and its offsets in
// s, without quotes or a trailing comment. Blocks, flows, anchors and aliases
// read as nothing.
func scalar(s string) (string, int, int) {
	if s == "" {
		return "", 0, 0
	}
	switch s[0] {
	case '"', '\'':
		q := s[0]
		for i := 1; i < len(s); i++ {
			switch {
			case q == '"' && s[i] == '\\':
				return "", 0, 0 // escapes: not worth reading
			case s[i] == q && q == '\'' && i+1 < len(s) && s[i+1] == '\'':
				return "", 0, 0
			case s[i] == q:
				return s[1:i], 1, i
			}
		}
		return "", 0, 0
	case '|', '>', '[', '{', '&', '*', '!', '#':
		return "", 0, 0
	}
	end := len(s)
	if i := strings.Index(s, " #"); i >= 0 {
		end = i
	}
	v := strings.TrimRight(s[:end], " \t")
	return v, 0, len(v)
}

type frame struct {
	indent int
	key    string // "-" for a list item
}

// Detect lists the values in a Compose file worth asking for on each deploy.
// It reads the common shapes (short and long port syntax, binds, environment
// lists and maps, image tags); anything else can be made a fill-in by hand.
func Detect(yaml string) []Candidate {
	var out []Candidate
	var st []frame
	off := 0
	for _, raw := range strings.SplitAfter(yaml, "\n") {
		l, ok := readLine(raw, off)
		off += len(raw)
		if !ok {
			continue
		}
		for len(st) > 0 {
			top := st[len(st)-1]
			if top.indent < l.indent || top.indent == l.indent && l.item && top.key != "-" {
				break
			}
			st = st[:len(st)-1]
		}
		if l.item {
			st = append(st, frame{l.indent, "-"})
		}
		var keys []string
		for _, f := range st {
			if f.key != "-" {
				keys = append(keys, f.key)
			}
		}
		if l.key != "" && l.val == "" {
			st = append(st, frame{l.keyCol, l.key})
			continue
		}
		if c, ok := candidate(keys, l); ok {
			c.ID = fmt.Sprintf("c%d", len(out)+1)
			out = append(out, c)
		}
	}
	return dedupe(out)
}

// candidate reads one line's value, given the keys above it.
func candidate(keys []string, l line) (Candidate, bool) {
	if len(keys) < 2 || keys[0] != "services" || l.val == "" || strings.ContainsAny(l.val, "${}") {
		return Candidate{}, false
	}
	svc := keys[1]
	field := l.key
	if len(keys) > 2 {
		field = keys[2]
	}
	c := Candidate{start: l.start, end: l.end, Where: svc + " · " + field}
	switch {
	case len(keys) == 2 && l.key == "image":
		m := tagged.FindStringSubmatch(l.val)
		if m == nil || m[2] == "latest" {
			return c, false
		}
		c.start = l.end - len(m[2])
		c.Value, c.Name, c.Label, c.Where = m[2], envName(svc)+"_TAG", title(svc)+" image tag", svc+" · image tag"
		return c, true

	case field == "ports" && len(keys) == 3 && l.item && l.key == "":
		m := portSpec.FindStringSubmatchIndex(l.val)
		if m == nil {
			return c, false
		}
		c.start, c.end = l.start+m[4], l.start+m[5]
		c.Value = l.val[m[4]:m[5]]
		c.Name, c.Label, c.On = envName(svc)+"_PORT", title(svc)+" port", true
		return c, true
	case field == "ports" && len(keys) == 3 && l.key == "published":
		c.Value, c.Name, c.Label, c.On = l.val, envName(svc)+"_PORT", title(svc)+" port", true
		return c, true

	case field == "volumes" && len(keys) == 3 && l.item && l.key == "":
		src, target, ok := strings.Cut(l.val, ":")
		if !ok || !isPath(src) {
			return c, false
		}
		target, _, _ = strings.Cut(target, ":")
		c.end = l.start + len(src)
		c.Value = src
		c.Name, c.Label, c.On = dirName(target, src), title(path.Base(target))+" folder", true
		return c, true
	case field == "volumes" && len(keys) == 3 && l.key == "source":
		if !isPath(l.val) {
			return c, false
		}
		c.Value, c.Name, c.Label, c.On = l.val, dirName(l.val, l.val), title(path.Base(l.val))+" folder", true
		return c, true

	case field == "environment" && len(keys) == 3 && l.item && l.key == "":
		k, v, ok := strings.Cut(l.val, "=")
		if !ok || v == "" || !validName.MatchString(k) {
			return c, false
		}
		c.start = l.start + len(k) + 1
		c.Value = v
		return env(c, svc, k), true
	case field == "environment" && len(keys) == 3 && l.key != "":
		if !validName.MatchString(l.key) {
			return c, false
		}
		c.Value = l.val
		return env(c, svc, l.key), true
	}
	return c, false
}

func env(c Candidate, svc, key string) Candidate {
	c.Where, c.Name, c.Label = svc+" · "+key, strings.ToUpper(key), label(key)
	switch strings.ToUpper(key) {
	case "TZ":
		c.Label, c.On = "Time zone", true
	case "PUID", "PGID":
		c.On = true
	}
	if secretKey.MatchString(key) {
		c.Secret, c.On = true, true
	}
	return c
}

// dedupe gives candidates with the same suggested name but different values
// names of their own, by service first and then by number.
func dedupe(cs []Candidate) []Candidate {
	byName := map[string][]int{}
	for i, c := range cs {
		byName[c.Name] = append(byName[c.Name], i)
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	sort.Strings(names)
	taken := map[string]bool{}
	for _, name := range names {
		if same(cs, byName[name]) {
			taken[name] = true
		}
	}
	for _, name := range names {
		idx := byName[name]
		if same(cs, idx) {
			continue
		}
		for n, i := range idx {
			c := &cs[i]
			svc, _, _ := strings.Cut(c.Where, " · ")
			try := name
			if !strings.HasPrefix(name, envName(svc)+"_") {
				try = envName(svc) + "_" + name
			}
			for k := 2; taken[try]; k++ {
				try = fmt.Sprintf("%s_%d", name, k)
			}
			if n > 0 && strings.HasSuffix(c.Label, " port") {
				c.Label += " " + fmt.Sprint(n+1)
			}
			c.Name = try
			taken[try] = true
		}
	}
	return cs
}

// same says whether these candidates all hold one value, so one fill-in fits them.
func same(cs []Candidate, idx []int) bool {
	for _, i := range idx[1:] {
		if cs[i].Value != cs[idx[0]].Value {
			return false
		}
	}
	return true
}

// Apply turns the chosen candidates into ${NAME:-value}, or ${NAME} for a secret,
// whose value is never kept, and returns the new file and what to keep about
// each fill-in.
func Apply(yaml string, chosen []Choice) (string, map[string]Meta, error) {
	cands := map[string]Candidate{}
	for _, c := range Detect(yaml) {
		cands[c.ID] = c
	}
	meta := map[string]Meta{}
	valueOf := map[string]string{}
	type edit struct {
		start, end int
		text       string
	}
	var edits []edit
	for _, ch := range chosen {
		c, ok := cands[ch.ID]
		if !ok {
			return "", nil, &run.Error{Msg: "The file changed since its values were found. Look again and choose them again."}
		}
		if !validName.MatchString(ch.Name) {
			return "", nil, &run.Error{Msg: fmt.Sprintf("%q can't be a fill-in name: use letters, digits and _, not starting with a digit.", ch.Name)}
		}
		if v, ok := valueOf[ch.Name]; ok && v != c.Value {
			return "", nil, &run.Error{Msg: fmt.Sprintf("%s is used for two different values. Give each its own name.", ch.Name)}
		}
		valueOf[ch.Name] = c.Value
		if m, ok := meta[ch.Name]; !ok || ch.Secret && !m.Secret {
			meta[ch.Name] = Meta{Label: c.Label, Secret: ch.Secret}
		}
		text := "${" + ch.Name + ":-" + c.Value + "}"
		if ch.Secret {
			text = "${" + ch.Name + "}"
		}
		edits = append(edits, edit{c.start, c.end, text})
	}
	for name, m := range meta {
		if m.Secret {
			for i := range edits {
				if strings.HasPrefix(edits[i].text, "${"+name+":-") {
					edits[i].text = "${" + name + "}" // a secret anywhere is a secret everywhere
				}
			}
		}
	}
	// Later spans first, so earlier offsets stay right.
	for i := 1; i < len(edits); i++ {
		for j := i; j > 0 && edits[j].start > edits[j-1].start; j-- {
			edits[j], edits[j-1] = edits[j-1], edits[j]
		}
	}
	for _, e := range edits {
		yaml = yaml[:e.start] + e.text + yaml[e.end:]
	}
	return yaml, meta, nil
}

// Services lists the service names under the top-level services key.
func Services(yaml string) []string {
	var out []string
	in, indent := false, -1
	for _, raw := range strings.SplitAfter(yaml, "\n") {
		l, ok := readLine(raw, 0)
		if !ok {
			continue
		}
		switch {
		case l.indent == 0:
			in = l.key == "services" && !l.item
			indent = -1
		case in && l.key != "" && !l.item && (indent < 0 || l.indent == indent):
			indent = l.indent
			out = append(out, l.key)
		}
	}
	return out
}

func isPath(s string) bool {
	return strings.HasPrefix(s, "/") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.HasPrefix(s, "~/")
}

func dirName(target, src string) string {
	b := path.Base(strings.TrimRight(target, "/"))
	if b == "." || b == "/" || b == "" {
		b = path.Base(src)
	}
	return envName(b) + "_DIR"
}

// envName makes s a variable name: upper case, other characters as _.
func envName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	n := strings.Trim(b.String(), "_")
	if n == "" || n[0] >= '0' && n[0] <= '9' {
		n = "_" + n
	}
	return n
}

// Label is a fill-in's name as words, for one that has no label of its own:
// MEDIA_DIR is "Media dir".
func Label(name string) string { return label(name) }

func label(name string) string {
	if l, ok := known[strings.ToUpper(name)]; ok {
		return l
	}
	words := strings.Fields(strings.ReplaceAll(name, "_", " "))
	if len(words) == 0 {
		return name
	}
	for i, w := range words {
		if !acronyms[strings.ToUpper(w)] {
			words[i] = strings.ToLower(w)
		} else {
			words[i] = strings.ToUpper(w)
		}
	}
	w := strings.Join(words, " ")
	return strings.ToUpper(w[:1]) + w[1:]
}

// known are labels for names whose words don't say it.
var known = map[string]string{"TZ": "Time zone", "PUID": "User ID", "PGID": "Group ID", "UMASK": "File mode mask"}

// acronyms stay in capitals in a label.
var acronyms = map[string]bool{"API": true, "URL": true, "ID": true, "DB": true, "IP": true, "UI": true,
	"SMTP": true, "HTTP": true, "HTTPS": true, "DNS": true, "SSL": true, "TLS": true, "UID": true, "GID": true}

func title(s string) string {
	s = strings.NewReplacer("-", " ", "_", " ", ".", " ").Replace(s)
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

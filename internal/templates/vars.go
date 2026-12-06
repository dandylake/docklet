// Package templates keeps reusable Compose files on the panel. A template is a
// normal compose.yaml whose values to fill in use Compose's own syntax, such as
// ${MEDIA_DIR:-/srv/media}; at deploy time the panel writes the chosen values into
// the file, so the project's saved compose.yaml holds plain values.
package templates

import (
	"fmt"
	"strings"

	"docklet/internal/run"
)

// Var is one ${NAME…} in a Compose file.
type Var struct {
	Name       string `json:"name"`
	Default    string `json:"default,omitempty"`
	HasDefault bool   `json:"hasDefault,omitempty"`
	// Start and End are byte offsets of the whole ${…}.
	Start int `json:"-"`
	End   int `json:"-"`
	// quote is the scalar it sits in: 0 (plain), '"' or '\''.
	quote byte
	// first is true when nothing but the ${…} comes before it in its scalar.
	first bool
	// flow is true inside a [ … ] or { … } on the same line.
	flow bool
}

// Vars lists every ${NAME}, ${NAME:-default}, ${NAME-default}, ${NAME:?message}
// and ${NAME?message} in yaml, in order, skipping comments and $$ (a literal $).
// Other forms, such as ${NAME:+x}, are left for Compose.
func Vars(yaml string) []Var {
	var out []Var
	off := 0
	for _, line := range strings.SplitAfter(yaml, "\n") {
		out = append(out, lineVars(line, off)...)
		off += len(line)
	}
	return out
}

// Names lists each variable once, in the order first seen, with its first default.
func Names(yaml string) []Var {
	seen := map[string]bool{}
	var out []Var
	for _, v := range Vars(yaml) {
		if !seen[v.Name] {
			seen[v.Name] = true
			out = append(out, v)
		}
	}
	return out
}

func lineVars(line string, off int) []Var {
	var out []Var
	var quote byte
	flow := 0
	scalarStart := true // only spaces, "- " or "key: " so far in this scalar
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote == '\'' && c == '\'':
			if i+1 < len(line) && line[i+1] == '\'' {
				i++
				scalarStart = false
				continue
			}
			quote = 0
		case quote == '"' && c == '\\':
			i++
			scalarStart = false
			continue
		case quote == '"' && c == '"':
			quote = 0
		case quote == 0 && (c == '"' || c == '\'') && scalarStart:
			quote = c
			continue // still the start of the quoted scalar
		case quote == 0 && c == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t'):
			return out
		case quote == 0 && (c == '[' || c == '{'):
			flow++
			scalarStart = true
			continue
		case quote == 0 && (c == ']' || c == '}') && flow > 0:
			flow--
		case quote == 0 && c == ',' && flow > 0:
			scalarStart = true
			continue
		case quote == 0 && c == ':' && (i+1 == len(line) || line[i+1] == ' ' || line[i+1] == '\n' || line[i+1] == '\r'):
			scalarStart = true
			continue
		case quote == 0 && c == '-' && scalarStart && (i+1 == len(line) || line[i+1] == ' '):
			continue
		case c == ' ' || c == '\t':
			if quote == 0 && scalarStart {
				continue
			}
		case c == '$':
			if i+1 < len(line) && line[i+1] == '$' {
				i++
				scalarStart = false
				continue
			}
			if v, n, ok := parseVar(line[i:]); ok {
				v.Start, v.End = off+i, off+i+n
				v.quote, v.first, v.flow = quote, scalarStart, flow > 0
				out = append(out, v)
				i += n - 1
			} else if strings.HasPrefix(line[i:], "${") {
				i += braced(line[i:]) - 1 // a form left to Compose: skip all of it
			}
		}
		scalarStart = false
	}
	return out
}

// parseVar reads a ${…} at the start of s and returns it and its length.
func parseVar(s string) (Var, int, bool) {
	if !strings.HasPrefix(s, "${") {
		return Var{}, 0, false
	}
	i := 2
	for i < len(s) && (s[i] == '_' || s[i] >= 'A' && s[i] <= 'Z' || s[i] >= 'a' && s[i] <= 'z' || i > 2 && s[i] >= '0' && s[i] <= '9') {
		i++
	}
	if i == 2 {
		return Var{}, 0, false
	}
	v := Var{Name: s[2:i]}
	rest := s[i:]
	var op string
	for _, o := range []string{":-", ":?", "-", "?", "}"} {
		if strings.HasPrefix(rest, o) {
			op = o
			break
		}
	}
	if op == "" {
		return Var{}, 0, false
	}
	if op == "}" {
		return v, i + 1, true
	}
	end := strings.IndexByte(rest, '}')
	if end < 0 || strings.Contains(rest[:end], "${") {
		return Var{}, 0, false // nested or unclosed: leave it to Compose
	}
	if op == ":-" || op == "-" {
		v.Default, v.HasDefault = rest[len(op):end], true
	}
	return v, i + end + 1, true
}

// braced is the length of the ${…} at the start of s, nested ones included, or
// all of s when it isn't closed.
func braced(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(s)
}

// Missing lists the variables that have no value and no default, once each.
func Missing(yaml string, values map[string]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range Vars(yaml) {
		if values[v.Name] == "" && !v.HasDefault && !seen[v.Name] {
			seen[v.Name] = true
			out = append(out, v.Name)
		}
	}
	return out
}

// Fill writes values into yaml in place of each ${…}. An empty or missing value
// takes the default; a variable with neither is an error. A value is written so
// that the YAML keeps its meaning: escaped inside quotes, $ doubled so Compose
// leaves it alone, and refused where a plain scalar can't hold it.
func Fill(yaml string, values map[string]string) (string, error) {
	if m := Missing(yaml, values); len(m) > 0 {
		return "", &run.Error{Msg: "Fill in " + list(m) + "."}
	}
	var b strings.Builder
	last := 0
	for _, v := range Vars(yaml) {
		var w string
		if val := values[v.Name]; val != "" {
			var err error
			if w, err = write(v, val); err != nil {
				return "", err
			}
		} else {
			w = v.Default // already written for its place by whoever wrote the template
		}
		b.WriteString(yaml[last:v.Start])
		b.WriteString(w)
		last = v.End
	}
	b.WriteString(yaml[last:])
	return b.String(), nil
}

// write is val as it must appear in v's place.
func write(v Var, val string) (string, error) {
	if strings.ContainsAny(val, "\n\r") {
		return "", &run.Error{Msg: v.Name + " can't contain a line break."}
	}
	val = strings.ReplaceAll(val, "$", "$$")
	switch v.quote {
	case '"':
		return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\t", `\t`).Replace(val), nil
	case '\'':
		return strings.ReplaceAll(val, "'", "''"), nil
	}
	bad := strings.Contains(val, ": ") || strings.Contains(val, " #") || strings.HasSuffix(val, ":") ||
		v.flow && strings.ContainsAny(val, ",[]{}") ||
		v.first && (strings.ContainsAny(val[:1], "-?:,[]{}#&*!|>'\"%@`") || strings.HasPrefix(val, " ")) ||
		strings.HasSuffix(val, " ")
	if bad {
		return "", &run.Error{Msg: fmt.Sprintf("The value for %s would change the meaning of the YAML around it. Put quotes around ${%s} in the template, or use a different value.", v.Name, v.Name)}
	}
	return val, nil
}

func list(s []string) string {
	switch len(s) {
	case 1:
		return s[0]
	case 2:
		return s[0] + " and " + s[1]
	}
	return strings.Join(s[:len(s)-1], ", ") + " and " + s[len(s)-1]
}

// Package run turns what's pasted into the Run dialog into something Docklet can
// preview and run: a docker run command split into words, with the parts the
// preview shows picked out, and a Compose file's resolved configuration. It does no
// I/O; the agent runs the words with the bundled CLI.
package run

import (
	"fmt"
	"strings"
)

// Error is a problem with what was pasted, written for the person who pasted it.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func errorf(format string, args ...any) error { return &Error{Msg: fmt.Sprintf(format, args...)} }

// Words splits a pasted command into words the way a POSIX shell would, but runs
// nothing: single quotes, double quotes, backslash escapes, `\` at the end of a line
// to continue it, and # comments. What only a shell could do is refused with a
// message that names it: pipes, &&, ;, redirections, $VAR, $(…), backticks, a ~ for
// the home folder, and a line break that would start a second command.
func Words(s string) ([]string, error) {
	var (
		words []string
		cur   strings.Builder
		in    bool // inside a word (an empty '' counts)
	)
	end := func() {
		if in {
			words = append(words, cur.String())
			cur.Reset()
			in = false
		}
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == ' ' || c == '\t':
			end()
		case c == '\n' || c == '\r':
			end()
			if len(words) > 0 && strings.TrimSpace(stripComments(string(rs[i:]))) != "" {
				return nil, errorf("A line break without a \\ at the end of the line starts a second command. End the line with \\ to continue it.")
			}
		case c == '#' && !in:
			for i < len(rs) && rs[i] != '\n' { // a comment runs to the end of the line
				i++
			}
			i--
		case c == '\\':
			switch {
			case i+1 < len(rs) && rs[i+1] == '\n':
				i++ // line continuation
			case i+2 < len(rs) && rs[i+1] == '\r' && rs[i+2] == '\n':
				i += 2
			case i+1 < len(rs):
				i++
				cur.WriteRune(rs[i])
				in = true
			default:
				end()
			}
		case c == '\'':
			j := i + 1
			for j < len(rs) && rs[j] != '\'' {
				j++
			}
			if j == len(rs) {
				return nil, errorf("A ' quote isn't closed.")
			}
			cur.WriteString(string(rs[i+1 : j]))
			in, i = true, j
		case c == '"':
			j := i + 1
			for ; j < len(rs) && rs[j] != '"'; j++ {
				switch rs[j] {
				case '\\':
					if j+1 < len(rs) {
						switch rs[j+1] {
						case '$', '`', '"', '\\':
							j++
							cur.WriteRune(rs[j])
							continue
						case '\n':
							j++
							continue
						}
					}
				case '$':
					if err := dollar(rs, j); err != nil {
						return nil, err
					}
				case '`':
					return nil, noShell("`…`", "a command's output")
				}
				cur.WriteRune(rs[j])
			}
			if j == len(rs) {
				return nil, errorf(`A " quote isn't closed.`)
			}
			in, i = true, j
		case c == '$':
			if err := dollar(rs, i); err != nil {
				return nil, err
			}
			cur.WriteRune(c)
			in = true
		case c == '`':
			return nil, noShell("`…`", "a command's output")
		case c == '|':
			if i+1 < len(rs) && rs[i+1] == '|' {
				return nil, noShell("||", "a second command")
			}
			return nil, noShell("|", "a pipe")
		case c == '&':
			if i+1 < len(rs) && rs[i+1] == '&' {
				return nil, noShell("&&", "a second command")
			}
			return nil, noShell("&", "running in the background (Docklet already does)")
		case c == ';':
			return nil, noShell(";", "a second command")
		case c == '<' || c == '>':
			return nil, noShell(string(c), "a redirection")
		case c == '(' || c == ')':
			return nil, noShell(string(c), "a subshell")
		case c == '~' && !in:
			return nil, errorf("~ means your home folder only in a shell. Write the full path, such as /home/you/….")
		default:
			cur.WriteRune(c)
			in = true
		}
	}
	end()
	return words, nil
}

// dollar refuses a $ that a shell would expand; a $ before a space or at the end
// stays as it is, as in a shell.
func dollar(rs []rune, i int) error {
	if i+1 >= len(rs) {
		return nil
	}
	switch n := rs[i+1]; {
	case n == '(':
		return noShell("$(…)", "a command's output")
	case n == '{', n == '_', n >= 'a' && n <= 'z', n >= 'A' && n <= 'Z':
		j := i + 1
		for j < len(rs) && (rs[j] == '_' || rs[j] == '{' || rs[j] >= 'a' && rs[j] <= 'z' || rs[j] >= 'A' && rs[j] <= 'Z' || rs[j] >= '0' && rs[j] <= '9') {
			j++
		}
		if j < len(rs) && rs[j] == '}' {
			j++
		}
		return errorf("%s is a shell variable, and there's no shell to fill it in. Write its value instead.", string(rs[i:j]))
	case n >= '0' && n <= '9', strings.ContainsRune("?$!@*#-", n):
		return errorf("$%c is filled in by a shell, and there's no shell here. Write the value instead.", n)
	}
	return nil
}

func noShell(what, means string) error {
	return errorf("%s is shell syntax for %s. Docklet runs one docker command without a shell, so it can't be used here.", what, means)
}

// stripComments drops # comments, for checking whether anything follows a line break.
func stripComments(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

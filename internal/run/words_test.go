package run

import (
	"slices"
	"strings"
	"testing"
)

func TestWords(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"docker run nginx", []string{"docker", "run", "nginx"}},
		{"  docker\trun   nginx  \n", []string{"docker", "run", "nginx"}},
		{"docker run -d --name jellyfin \\\n  -p 8096:8096 \\\n  jellyfin/jellyfin:10.10\n", []string{"docker", "run", "-d", "--name", "jellyfin", "-p", "8096:8096", "jellyfin/jellyfin:10.10"}},
		{"a \\\r\n b", []string{"a", "b"}},                       // Windows line endings
		{`-e 'A=b c' "D=e f"`, []string{"-e", "A=b c", "D=e f"}}, // quotes
		{`-e A='x'"y"z`, []string{"-e", "A=xyz"}},                // quotes joined to a word
		{`'' ""`, []string{"", ""}},                              // empty words count
		{`'$HOME $(x) ` + "`y`'", []string{"$HOME $(x) `y`"}},    // single quotes keep everything
		{`"a \" b \\ c \$ d \x"`, []string{`a " b \ c $ d \x`}},  // escapes in double quotes
		{`a\ b \"c\"`, []string{"a b", `"c"`}},                   // escapes outside quotes
		{"\"a\\\nb\"", []string{"ab"}},                           // continuation inside double quotes
		{"'a\nb'", []string{"a\nb"}},                             // a line break inside quotes stays
		{"docker run nginx # the web server", []string{"docker", "run", "nginx"}},
		{"# comment\ndocker run x", []string{"docker", "run", "x"}},
		{"docker run x\n# trailing comment\n", []string{"docker", "run", "x"}},
		{"a#b", []string{"a#b"}}, // # inside a word isn't a comment
		{"price $ 5 $", []string{"price", "$", "5", "$"}},
		{"*.txt [ab] {x,y}", []string{"*.txt", "[ab]", "{x,y}"}}, // no globbing or braces
		{"a=~/x", []string{"a=~/x"}},                             // ~ only matters at the start
		{"", nil},
	} {
		got, err := Words(tc.in)
		if err != nil {
			t.Errorf("Words(%q): %v", tc.in, err)
			continue
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("Words(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWordsRefusesShellSyntax(t *testing.T) {
	for _, tc := range []struct{ in, mention string }{
		{"docker run x | grep y", "|"},
		{"docker pull x && docker run x", "&&"},
		{"docker run x || true", "||"},
		{"docker run x &", "&"},
		{"docker run x; docker ps", ";"},
		{"docker run x > out.log", ">"},
		{"docker run x < in", "<"},
		{"docker run -e A=$HOME x", "$HOME"},
		{`docker run -e "A=${HOME}" x`, "${HOME}"},
		{"docker run -e A=$(cat f) x", "$(…)"},
		{`docker run -e "A=$(cat f)" x`, "$(…)"},
		{"docker run -e A=`date` x", "`…`"},
		{"docker run -e A=$1 x", "$1"},
		{"docker run -e A=$? x", "$?"},
		{"docker run (x)", "("},
		{"docker run -v ~/data:/data x", "~"},
		{"docker run x\ndocker ps", "line break"},
		{"docker run 'x", "' quote"},
		{`docker run "x`, `" quote`},
	} {
		_, err := Words(tc.in)
		if err == nil {
			t.Errorf("Words(%q): no error", tc.in)
			continue
		}
		if _, ok := err.(*Error); !ok {
			t.Errorf("Words(%q): %T, want *Error", tc.in, err)
		}
		if !strings.Contains(err.Error(), tc.mention) {
			t.Errorf("Words(%q) = %q, doesn't mention %q", tc.in, err, tc.mention)
		}
	}
}

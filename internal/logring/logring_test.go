package logring

import (
	"fmt"
	"strings"
	"testing"
)

func TestKeepsTheLastLines(t *testing.T) {
	r := New(3)
	fmt.Fprint(r, "one\ntwo\nthr")
	if got := strings.Join(r.Lines(), "|"); got != "one|two" {
		t.Fatalf("%q", got)
	}
	fmt.Fprint(r, "ee\nfour\nfive\n")
	if got := strings.Join(r.Lines(), "|"); got != "three|four|five" {
		t.Fatalf("%q", got)
	}
	fmt.Fprint(r, strings.Repeat("x", 10_000)+"\n")
	if l := r.Lines(); len(l[2]) != maxLine {
		t.Fatalf("long line kept at %d", len(l[2]))
	}
}

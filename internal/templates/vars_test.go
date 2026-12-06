package templates

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"docklet/internal/run"
)

const media = `services:
  jellyfin:
    image: jellyfin/jellyfin:10.10
    restart: unless-stopped
    ports:
      - "${JELLYFIN_PORT:-8096}:8096"
    volumes:
      - jellyfin_config:/config
      - ${MEDIA_DIR:-/srv/media}:/media:ro
  jellyseerr:
    image: fallenbagel/jellyseerr:2.1
    environment:
      - TZ=${TZ:-America/Toronto}
      - API_KEY=${SEERR_API_KEY}
    ports:
      - "${SEERR_PORT:-5055}:5055" # ${NOT_A_VAR}
volumes:
  jellyfin_config:
`

func TestVars(t *testing.T) {
	var got []string
	for _, v := range Vars(media) {
		got = append(got, v.Name+"="+v.Default)
	}
	want := []string{"JELLYFIN_PORT=8096", "MEDIA_DIR=/srv/media", "TZ=America/Toronto", "SEERR_API_KEY=", "SEERR_PORT=5055"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Vars = %v, want %v", got, want)
	}
	for _, v := range Vars(media) {
		if s := media[v.Start:v.End]; !strings.HasPrefix(s, "${"+v.Name) || !strings.HasSuffix(s, "}") {
			t.Errorf("%s spans %q", v.Name, s)
		}
	}
}

func TestVarsForms(t *testing.T) {
	cases := []struct {
		in   string
		want []Var
	}{
		{"a: ${X}", []Var{{Name: "X"}}},
		{"a: ${X-d}", []Var{{Name: "X", Default: "d", HasDefault: true}}},
		{"a: ${X:-}", []Var{{Name: "X", HasDefault: true}}},
		{"a: ${X:?set it}", []Var{{Name: "X"}}},
		{"a: ${X?set it}", []Var{{Name: "X"}}},
		{"a: $${X}", nil},
		{"a: $X", nil},                    // bare form: left for Compose
		{"a: ${X:+y}", nil},               // alternate value: left for Compose
		{"a: ${X:-${Y}}", nil},            // nested: left for Compose
		{"a: ${1X}", nil},                 // not a name
		{"# ${X}", nil},                   // comment
		{"a: b#${X}", []Var{{Name: "X"}}}, // # without a space before it is text
		{"a: '#${X}'", []Var{{Name: "X"}}},
	}
	for _, c := range cases {
		var got []Var
		for _, v := range Vars(c.in) {
			got = append(got, Var{Name: v.Name, Default: v.Default, HasDefault: v.HasDefault})
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Vars(%q) = %+v, want %+v", c.in, got, c.want)
		}
	}
}

func TestNamesAndMissing(t *testing.T) {
	y := "a: ${X:-1}\nb: ${Y}\nc: ${X:-2}\nd: ${Z}\n"
	var names []string
	for _, v := range Names(y) {
		names = append(names, v.Name+"="+v.Default)
	}
	if want := []string{"X=1", "Y=", "Z="}; !reflect.DeepEqual(names, want) {
		t.Errorf("Names = %v, want %v", names, want)
	}
	if got := Missing(y, map[string]string{"Z": "z"}); !reflect.DeepEqual(got, []string{"Y"}) {
		t.Errorf("Missing = %v", got)
	}
}

func TestFill(t *testing.T) {
	got, err := Fill(media, map[string]string{"JELLYFIN_PORT": "8097", "MEDIA_DIR": "/mnt/media", "SEERR_API_KEY": "k$y\"1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`- "8097:8096"`,
		`- /mnt/media:/media:ro`,
		`- TZ=America/Toronto`, // empty: the default
		`- API_KEY=k$$y"1`,     // plain scalar: " is text, $ doubled
		`- "5055:5055" # ${NOT_A_VAR}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("filled file lacks %q:\n%s", want, got)
		}
	}
}

func TestFillQuoting(t *testing.T) {
	cases := []struct{ in, val, want, err string }{
		{`a: "${X}"`, `say "hi" \o/`, `a: "say \"hi\" \\o/"`, ""},
		{`a: '${X}'`, `it's`, `a: 'it''s'`, ""},
		{`a: ${X}`, `p@ss`, `a: p@ss`, ""},
		{`a: x${X}`, `@home`, `a: x@home`, ""}, // not at the start of the scalar
		{`a: ${X}`, `@home`, "", "would change the meaning"},
		{`- ${X}`, `*ref`, "", "would change the meaning"},
		{`a: ${X}`, `a: b`, "", "would change the meaning"},
		{`a: ${X}`, `a #b`, "", "would change the meaning"},
		{`a: [${X}]`, `1,2`, "", "would change the meaning"},
		{`a: ${X}`, "two\nlines", "", "line break"},
	}
	for _, c := range cases {
		got, err := Fill(c.in, map[string]string{"X": c.val})
		switch {
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("Fill(%q, %q) error = %v, want %q", c.in, c.val, err, c.err)
		case c.err == "" && err != nil:
			t.Errorf("Fill(%q, %q) error = %v", c.in, c.val, err)
		case c.err == "" && got != c.want:
			t.Errorf("Fill(%q, %q) = %q, want %q", c.in, c.val, got, c.want)
		}
	}
}

func TestFillMissing(t *testing.T) {
	_, err := Fill("a: ${A}\nb: ${B}\nc: ${C:-c}\n", nil)
	var re *run.Error
	if !errors.As(err, &re) || re.Msg != "Fill in A and B." {
		t.Fatalf("err = %v", err)
	}
}

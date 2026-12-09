package imageupdates

import "testing"

func TestNewer(t *testing.T) {
	cases := []struct {
		current string
		tags    []string
		tag     string
		kind    string
	}{
		// The board's cases.
		{"11.2", []string{"11.1", "11.2", "11.2.0", "11.3", "11.3.1", "11.3.1-ubuntu", "12.0.0-beta1", "latest"}, "11.3.1", Version},
		{"v3.1", []string{"v3.0", "v3.1", "v3.1.6", "v3.2", "v3.2.1", "3.2.1", "latest"}, "v3.2.1", Version},
		{"2024.11", []string{"2024.11", "2024.11.3", "2024.12.0", "2024.12.1", "stable"}, "2024.12.1", Major},
		// Floating tags only get new builds within their own number.
		{"29-apache", []string{"29-apache", "29.0.9-apache", "29.0.9", "28-apache"}, "", ""},
		{"7-alpine", []string{"7-alpine", "7.4.1-alpine", "7.4-alpine", "8-alpine", "8.0.1-alpine"}, "8.0.1-alpine", Major},
		{"1", []string{"1", "1.23.15", "2", "2.0.0-beta.1"}, "2", Major},
		{"16", []string{"16", "16.6", "17", "17.2"}, "17.2", Major},
		// Prefer a same-line version over a major.
		{"1.23.13", []string{"1.23.15", "2.0.0"}, "1.23.15", Version},
		{"1.23.13", []string{"2.0.0"}, "2.0.0", Major},
		// Not versions.
		{"latest", []string{"1", "2"}, "", ""},
		{"stable", []string{"1"}, "", ""},
		{"2.3", []string{"2.3", "2.2"}, "", ""},
	}
	for _, c := range cases {
		tag, kind, ok := Newer(c.current, c.tags)
		if tag != c.tag || kind != c.kind || ok != (c.tag != "") {
			t.Errorf("Newer(%q) = %q %q %v; want %q %q", c.current, tag, kind, ok, c.tag, c.kind)
		}
	}
}

package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDefaults(t *testing.T) {
	c, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Addr != ":9000" || c.StateDir != "/state" || c.MaxEditMB != 5 || c.Stacks != "/srv/stacks" {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if len(c.Roots) != 1 || c.Roots[0] != (Root{"files", "/data"}) {
		t.Fatalf("roots: %+v", c.Roots)
	}
}

func TestPresetPassword(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"DOCKLET_PASSWORD": "long-enough-password"}, "needs DOCKLET_EMAIL"},
		{map[string]string{"DOCKLET_EMAIL": "a@b.co"}, "needs DOCKLET_PASSWORD"},
		{map[string]string{"DOCKLET_EMAIL": "a@b.co", "DOCKLET_PASSWORD": "change-me"}, "at least 12"},
		{map[string]string{"DOCKLET_EMAIL": "nope", "DOCKLET_PASSWORD": "long-enough-password"}, "not a valid email"},
		{map[string]string{"DOCKLET_EMAIL": "Admin@Example.com", "DOCKLET_PASSWORD": "long-enough-password"}, ""},
	}
	for _, tc := range cases {
		c, err := Load(env(tc.env))
		if tc.want == "" {
			if err != nil {
				t.Fatalf("%v: %v", tc.env, err)
			}
			if c.Email != "admin@example.com" {
				t.Fatalf("email not lower-cased: %q", c.Email)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%v: got %v, want %q", tc.env, err, tc.want)
		}
	}
}

func TestParseProxies(t *testing.T) {
	ps, err := ParseProxies("172.18.0.0/16, 10.0.0.5 ::1")
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, p := range ps {
		got = append(got, p.String())
	}
	if strings.Join(got, " ") != "172.18.0.0/16 10.0.0.5/32 ::1/128" {
		t.Fatalf("got %v", got)
	}
	if _, err := ParseProxies("10.0.0.0/33"); err == nil {
		t.Fatal("want error for bad prefix")
	}
	if _, err := ParseProxies("example.com"); err == nil {
		t.Fatal("want error for hostname")
	}
}

func TestParseRoots(t *testing.T) {
	if _, err := ParseRoots("data=relative"); err == nil {
		t.Fatal("want error for relative path")
	}
	if _, err := ParseRoots("a=/x,a=/y"); err == nil {
		t.Fatal("want error for duplicate name")
	}
	rs, err := ParseRoots("data=/data/, srv=/srv")
	if err != nil || len(rs) != 2 || rs[0].Path != "/data" {
		t.Fatalf("got %v %v", rs, err)
	}
}

package run

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// The fixtures are real `docker compose config --format json` output (Compose 5.1).
func fixture(t *testing.T, name string) *Compose {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	c, err := ParseComposeConfig(b)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestComposeConfig(t *testing.T) {
	c := fixture(t, "media.json")
	want := &Compose{
		Name: "media",
		Services: []Service{
			{Name: "jellyfin", Image: "jellyfin/jellyfin:10.10", Restart: "unless-stopped", MemLimit: true,
				Ports: []Port{{Host: "8096", Container: "8096", Proto: "tcp"}, {HostIP: "127.0.0.1", Host: "7359", Container: "7359", Proto: "udp"}},
				Mounts: []Mount{
					{Type: Volume, Source: "media_jellyfin_config", Target: "/config"},
					{Type: Bind, Source: "/srv/media", Target: "/media", ReadOnly: true},
					{Type: Bind, Source: "/srv/stacks/media/data", Target: "/data"},
				}},
			{Name: "jellyseerr", Image: "fallenbagel/jellyseerr:2.1", Restart: "unless-stopped", MemLimit: true, // deploy.resources.limits
				Ports: []Port{{Host: "5055", Container: "5055", Proto: "tcp"}}},
			{Name: "web", Build: true},
		},
		Volumes:  []Resource{{Name: "media_jellyfin_config"}},
		Networks: []Resource{{Name: "media_default"}, {Name: "proxy", External: true}, {Name: "media_front"}},
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got  %+v\nwant %+v", c, want)
	}
}

func TestComposeRisks(t *testing.T) {
	c := fixture(t, "risky.json")
	if len(c.Services) != 1 {
		t.Fatalf("%d services", len(c.Services))
	}
	s := c.Services[0]
	var flags []string
	for _, r := range s.Risks {
		flags = append(flags, r.Flag)
		if !strings.HasPrefix(r.Why, "agent ") {
			t.Errorf("%s: %q doesn't name the service", r.Flag, r.Why)
		}
	}
	want := []string{"volumes: /", "volumes: /var/run/docker.sock", "privileged", "pid: host", "network_mode: host", "cap_add: SYS_ADMIN", "devices"}
	if !reflect.DeepEqual(flags, want) {
		t.Errorf("risks %q, want %q", flags, want)
	}
	// tmpfs is left out; the anonymous volume stays, without a name.
	if len(s.Mounts) != 3 || s.Mounts[2] != (Mount{Type: Volume, Target: "/data"}) {
		t.Errorf("mounts %+v", s.Mounts)
	}
	if len(c.Networks) != 0 || s.MemLimit {
		t.Errorf("networks %+v, memLimit %v", c.Networks, s.MemLimit)
	}
}

func TestComposeConfigNotJSON(t *testing.T) {
	if _, err := ParseComposeConfig([]byte("services: {}")); err == nil {
		t.Fatal("no error")
	}
}

func TestValidProject(t *testing.T) {
	for _, ok := range []string{"media", "a", "0day", "my-app_2"} {
		if err := ValidProject(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "Media", "-x", "_x", "a b", "a.b", "a/b", "..", strings.Repeat("a", 64)} {
		if ValidProject(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

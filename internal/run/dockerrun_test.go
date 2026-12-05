package run

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func parse(t *testing.T, cmd string) *DockerRun {
	t.Helper()
	w, err := Words(cmd)
	if err != nil {
		t.Fatalf("Words(%q): %v", cmd, err)
	}
	r, err := ParseDockerRun(w)
	if err != nil {
		t.Fatalf("ParseDockerRun(%q): %v", cmd, err)
	}
	return r
}

func TestBoardExample(t *testing.T) {
	r := parse(t, `docker run -d --name jellyfin \
  -p 8096:8096 \
  -v jellyfin_config:/config \
  -v /srv/media:/media:ro \
  --restart unless-stopped \
  jellyfin/jellyfin:10.10`)
	want := &DockerRun{
		Args:    []string{"run", "-d", "--name", "jellyfin", "-p", "8096:8096", "-v", "jellyfin_config:/config", "-v", "/srv/media:/media:ro", "--restart", "unless-stopped", "jellyfin/jellyfin:10.10"},
		Image:   "jellyfin/jellyfin:10.10",
		Name:    "jellyfin",
		Ports:   []Port{{Host: "8096", Container: "8096", Proto: "tcp"}},
		Mounts:  []Mount{{Type: Volume, Source: "jellyfin_config", Target: "/config"}, {Type: Bind, Source: "/srv/media", Target: "/media", ReadOnly: true}},
		Restart: "unless-stopped",
	}
	if !reflect.DeepEqual(r, want) {
		t.Fatalf("got  %+v\nwant %+v", r, want)
	}
}

func TestDetachAndTerminalFlags(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		args string
		note string
	}{
		{"docker run nginx", "run -d nginx", "Runs in the background: -d added"},
		{"docker run -d nginx", "run -d nginx", ""},
		{"docker run --detach nginx", "run --detach nginx", ""},
		{"docker run -it alpine sh", "run -d alpine sh", "Runs in the background: -d added, -it removed"},
		{"docker run -dit alpine sh", "run -d alpine sh", "Runs in the background: -it removed"},
		{"docker run -itd alpine", "run -d alpine", "Runs in the background: -it removed"},
		{"docker run -ti --rm alpine", "run -d --rm alpine", "Runs in the background: -d added, -it removed"},
		{"docker run -i alpine", "run -d alpine", "Runs in the background: -d added, -i removed"},
		{"docker run --interactive --tty alpine", "run -d alpine", "Runs in the background: -d added, -it removed"},
		{"docker run --tty=true alpine", "run -d alpine", "Runs in the background: -d added, -t removed"},
		{"docker run --detach=false alpine", "run -d alpine", "Runs in the background: -d added"},
		{"docker run -itp 80:80 nginx", "run -d -p 80:80 nginx", "Runs in the background: -d added, -it removed"},
		{"docker run -itp80:80 nginx", "run -d -p80:80 nginx", "Runs in the background: -d added, -it removed"},
		{"docker run -a stdout -d nginx", "run -d nginx", "Runs in the background: -a removed"},
		{"docker run --attach=stderr nginx", "run -d nginx", "Runs in the background: -d added, -a removed"},
		{"docker container run -it alpine", "container run -d alpine", "Runs in the background: -d added, -it removed"},
		// Words after the image belong to the container's command, flags or not.
		{"docker run alpine ls -it", "run -d alpine ls -it", "Runs in the background: -d added"},
		{"docker run -- alpine -i", "run -d -- alpine -i", "Runs in the background: -d added"},
	} {
		r := parse(t, tc.cmd)
		if got := strings.Join(r.Args, " "); got != tc.args {
			t.Errorf("%s: runs %q, want %q", tc.cmd, got, tc.args)
		}
		if r.Note != tc.note {
			t.Errorf("%s: note %q, want %q", tc.cmd, r.Note, tc.note)
		}
	}
}

func TestImageAndNameAfterFlags(t *testing.T) {
	for _, tc := range []struct {
		cmd, image, name string
		command          []string
	}{
		{"docker run --name=web nginx:alpine", "nginx:alpine", "web", nil},
		{"docker run --name web nginx:alpine nginx -g 'daemon off;'", "nginx:alpine", "web", []string{"nginx", "-g", "daemon off;"}},
		{"docker run -e A=1 -e=B=2 --env C=3 --env=D=4 -eE=5 x", "x", "", nil},
		{"docker run --rm --init --read-only -P alpine", "alpine", "", nil},
		{"docker run --rm=false --privileged=false alpine", "alpine", "", nil},
		{"docker run -m 512m -c 2 -h box -u 1000 -w /app -l a=b -q alpine", "alpine", "", nil},
		{"docker run --memory=1g --cpus 1.5 --health-cmd 'curl -f localhost' --entrypoint /bin/sh alpine -c 'echo hi'", "alpine", "", []string{"-c", "echo hi"}},
		{"docker run --pull always --platform linux/arm64 --log-opt max-size=10m ghcr.io/a/b@sha256:abc", "ghcr.io/a/b@sha256:abc", "", nil},
		{"docker run --net=mynet --net-alias x alpine", "alpine", "", nil},
		{"docker run --mount type=tmpfs,target=/tmp alpine", "alpine", "", nil},
		{"/usr/bin/docker run alpine", "alpine", "", nil},
	} {
		r := parse(t, tc.cmd)
		if r.Image != tc.image || r.Name != tc.name || !slices.Equal(r.Command, tc.command) {
			t.Errorf("%s: image %q name %q command %q; want %q %q %q", tc.cmd, r.Image, r.Name, r.Command, tc.image, tc.name, tc.command)
		}
	}
}

// Every flag that takes a value must swallow the next word, or the image would be
// taken for its value (or the value for the image).
func TestEveryValueFlagTakesTheNextWord(t *testing.T) {
	for name, takes := range runFlags {
		if !takes {
			continue
		}
		val := "x"
		switch name {
		case "publish":
			val = "80"
		case "volume":
			val = "/data"
		case "mount":
			val = "type=volume,target=/data"
		}
		r := parse(t, "docker run --"+name+" "+val+" alpine:3 echo")
		if r.Image != "alpine:3" || !slices.Equal(r.Command, []string{"echo"}) {
			t.Errorf("--%s: image %q command %q", name, r.Image, r.Command)
		}
	}
	for c, name := range shortFlags {
		if !runFlags[name] || name == "attach" {
			continue
		}
		val := "1"
		switch name {
		case "volume":
			val = "/data"
		}
		r := parse(t, "docker run -"+string(c)+" "+val+" alpine:3")
		if r.Image != "alpine:3" {
			t.Errorf("-%c: image %q", c, r.Image)
		}
	}
}

func TestPorts(t *testing.T) {
	for _, tc := range []struct {
		p    string
		want Port
	}{
		{"8080:80", Port{Host: "8080", Container: "80", Proto: "tcp"}},
		{"80", Port{Container: "80", Proto: "tcp"}},
		{"53:53/udp", Port{Host: "53", Container: "53", Proto: "udp"}},
		{"127.0.0.1:8080:80", Port{HostIP: "127.0.0.1", Host: "8080", Container: "80", Proto: "tcp"}},
		{"127.0.0.1::80", Port{HostIP: "127.0.0.1", Container: "80", Proto: "tcp"}},
		{"[::1]:8080:80", Port{HostIP: "::1", Host: "8080", Container: "80", Proto: "tcp"}},
		{"8000-8010:8000-8010/tcp", Port{Host: "8000-8010", Container: "8000-8010", Proto: "tcp"}},
	} {
		r := parse(t, "docker run -p "+tc.p+" x")
		if len(r.Ports) != 1 || r.Ports[0] != tc.want {
			t.Errorf("-p %s: %+v, want %+v", tc.p, r.Ports, tc.want)
		}
	}
	r := parse(t, "docker run -p 1:1 --publish=2:2 -p3:3 -P x")
	if len(r.Ports) != 3 || !r.PublishAll {
		t.Errorf("several -p: %+v publishAll %v", r.Ports, r.PublishAll)
	}
}

func TestMounts(t *testing.T) {
	for _, tc := range []struct {
		flag string
		want Mount
	}{
		{"-v data:/data", Mount{Type: Volume, Source: "data", Target: "/data"}},
		{"-v /data", Mount{Type: Volume, Target: "/data"}},
		{"-v /srv/a:/a:ro", Mount{Type: Bind, Source: "/srv/a", Target: "/a", ReadOnly: true}},
		{"-v /srv/a:/a:rw,z", Mount{Type: Bind, Source: "/srv/a", Target: "/a"}},
		{"--volume=/srv/a:/a:z,ro", Mount{Type: Bind, Source: "/srv/a", Target: "/a", ReadOnly: true}},
		{"--mount type=bind,source=/srv/a,target=/a,readonly", Mount{Type: Bind, Source: "/srv/a", Target: "/a", ReadOnly: true}},
		{"--mount type=bind,src=/srv/a,dst=/a,ro=false", Mount{Type: Bind, Source: "/srv/a", Target: "/a"}},
		{"--mount source=v,destination=/v", Mount{Type: Volume, Source: "v", Target: "/v"}},
	} {
		r := parse(t, "docker run "+tc.flag+" x")
		if len(r.Mounts) != 1 || r.Mounts[0] != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.flag, r.Mounts, tc.want)
		}
	}
}

func TestRisks(t *testing.T) {
	for _, tc := range []struct{ flag, risk string }{
		{"--privileged", "--privileged"},
		{"-v /:/host", "-v /"},
		{"-v /var/run/docker.sock:/var/run/docker.sock", "-v /var/run/docker.sock"},
		{"--mount type=bind,src=/run/docker.sock,dst=/s", "-v /run/docker.sock"},
		{"--use-api-socket", "--use-api-socket"},
		{"--pid=host", "--pid=host"},
		{"--pid host", "--pid=host"},
		{"--network=host", "--network=host"},
		{"--net host", "--network=host"},
		{"--cap-add ALL", "--cap-add=ALL"},
		{"--cap-add=NET_ADMIN,cap_sys_admin", "--cap-add=SYS_ADMIN"},
		{"--device /dev/dri", "--device"},
	} {
		r := parse(t, "docker run "+tc.flag+" x")
		if len(r.Risks) != 1 || r.Risks[0].Flag != tc.risk || r.Risks[0].Why == "" {
			t.Errorf("%s: risks %+v, want %s", tc.flag, r.Risks, tc.risk)
		}
	}
	for _, safe := range []string{"--cap-add NET_ADMIN", "--network mynet", "--pid=container:x", "-v /srv:/srv", "--privileged=false"} {
		if r := parse(t, "docker run "+safe+" x"); len(r.Risks) != 0 {
			t.Errorf("%s: risks %+v", safe, r.Risks)
		}
	}
}

func TestRefused(t *testing.T) {
	for _, tc := range []struct{ cmd, mention string }{
		{"", "Paste"},
		{"sudo docker run x", "sudo"},
		{"podman run x", "podman"},
		{"docker ps", "Only docker run"},
		{"docker", "Only docker run"},
		{"docker container ls", "Only docker run"},
		{"docker compose up -d", "compose.yaml tab"},
		{"docker -H tcp://x:2375 run x", "-H"},
		{"docker --context other run x", "--context"},
		{"docker run", "no image"},
		{"docker run -d --name web", "no image"}, // --name takes the last word
		{"docker run --name", "--name needs a value"},
		{"docker run -p", "-p needs a value"},
		{"docker run --frobnicate x", "--frobnicate"},
		{"docker run -Z x", "-Z"},
		{"docker run --rm=maybe x", "true or false"},
		{"docker run -p 80:80:80:80 x", "isn't a port mapping"},
		{"docker run -p 99999:80 x", "isn't a port mapping"},
		{"docker run -p 80/foo x", "isn't a port mapping"},
		{"docker run -v ./data:/data x", "./data is relative"},
		{"docker run --volume=~/data:/data x", "~/data is relative"},
		{"docker run -v a:b:c:d x", "isn't a volume"},
		{"docker run -v data:relative x", "must start with /"},
		{"docker run --mount type=bind,src=/a x", "no target"},
		{"docker run --mount type=bind,src=rel,dst=/a x", "rel is relative"},
	} {
		w, err := Words(tc.cmd)
		if err != nil {
			t.Fatalf("Words(%q): %v", tc.cmd, err)
		}
		_, err = ParseDockerRun(w)
		if err == nil {
			t.Errorf("%q: no error", tc.cmd)
			continue
		}
		if _, ok := err.(*Error); !ok {
			t.Errorf("%q: %T, want *Error", tc.cmd, err)
		}
		if !strings.Contains(err.Error(), tc.mention) {
			t.Errorf("%q: %q doesn't mention %q", tc.cmd, err, tc.mention)
		}
	}
}

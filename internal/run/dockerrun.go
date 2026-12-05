package run

import (
	"fmt"
	"path"
	"strconv"
	"strings"
)

// DockerRun is a pasted docker run command, ready to preview and run.
type DockerRun struct {
	// Args is what runs after "docker": the words as typed, with -d added and -i, -t
	// and -a dropped (see Note).
	Args    []string `json:"args"`
	Image   string   `json:"image"`
	Name    string   `json:"name,omitempty"`    // empty: Docker picks one
	Command []string `json:"command,omitempty"` // the words after the image
	Ports   []Port   `json:"ports,omitempty"`
	// PublishAll is -P: every port the image exposes, on ports Docker picks.
	PublishAll bool    `json:"publishAll,omitempty"`
	Mounts     []Mount `json:"mounts,omitempty"`
	Restart    string  `json:"restart,omitempty"`
	Network    string  `json:"network,omitempty"`
	Risks      []Risk  `json:"risks,omitempty"`
	// Note says what Docklet changed, e.g. "Runs in the background: -d added, -it removed".
	Note string `json:"note,omitempty"`
}

// Port is one published port mapping.
type Port struct {
	HostIP    string `json:"hostIp,omitempty"`
	Host      string `json:"host,omitempty"` // a port or range; empty: Docker picks one
	Container string `json:"container"`      // a port or range
	Proto     string `json:"proto"`          // tcp, udp or sctp
}

// Mount types.
const (
	Bind   = "bind"
	Volume = "volume"
)

// Mount is a bind mount or a volume.
type Mount struct {
	Type     string `json:"type"`             // Bind or Volume
	Source   string `json:"source,omitempty"` // host path or volume name; empty: an anonymous volume
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly,omitempty"`
}

// Risk is a flag that hands the container power over the host. It's a warning, not
// a refusal.
type Risk struct {
	Flag string `json:"flag"`
	Why  string `json:"why"`
}

// runFlags are docker run's flags (Docker CLI 29.4, `docker run --help`, plus the
// hidden ones it still accepts): true for those that take a value.
var runFlags = map[string]bool{
	"add-host": true, "annotation": true, "attach": true, "blkio-weight": true, "blkio-weight-device": true,
	"cap-add": true, "cap-drop": true, "cgroup-parent": true, "cgroupns": true, "cidfile": true,
	"cpu-count": true, "cpu-percent": true, "cpu-period": true, "cpu-quota": true, "cpu-rt-period": true,
	"cpu-rt-runtime": true, "cpu-shares": true, "cpus": true, "cpuset-cpus": true, "cpuset-mems": true,
	"credentialspec": true, "detach": false, "detach-keys": true, "device": true, "device-cgroup-rule": true,
	"device-read-bps": true, "device-read-iops": true, "device-write-bps": true, "device-write-iops": true,
	"disable-content-trust": false, "dns": true, "dns-opt": true, "dns-option": true, "dns-search": true,
	"domainname": true, "entrypoint": true, "env": true, "env-file": true, "expose": true, "gpus": true,
	"group-add": true, "health-cmd": true, "health-interval": true, "health-retries": true,
	"health-start-interval": true, "health-start-period": true, "health-timeout": true, "help": false,
	"hostname": true, "init": false, "interactive": false, "io-maxbandwidth": true, "io-maxiops": true,
	"ip": true, "ip6": true, "ipc": true, "isolation": true, "kernel-memory": true, "label": true,
	"label-file": true, "link": true, "link-local-ip": true, "log-driver": true, "log-opt": true,
	"mac-address": true, "memory": true, "memory-reservation": true, "memory-swap": true,
	"memory-swappiness": true, "mount": true, "name": true, "net": true, "net-alias": true, "network": true,
	"network-alias": true, "no-healthcheck": false, "oom-kill-disable": false, "oom-score-adj": true,
	"pid": true, "pids-limit": true, "platform": true, "privileged": false, "publish": true,
	"publish-all": false, "pull": true, "quiet": false, "read-only": false, "restart": true, "rm": false,
	"runtime": true, "security-opt": true, "shm-size": true, "sig-proxy": false, "stop-signal": true,
	"stop-timeout": true, "storage-opt": true, "sysctl": true, "tmpfs": true, "tty": false, "ulimit": true,
	"use-api-socket": false, "user": true, "userns": true, "uts": true, "volume": true,
	"volume-driver": true, "volumes-from": true, "workdir": true,
}

// shortFlags are the one-letter forms.
var shortFlags = map[byte]string{
	'a': "attach", 'c': "cpu-shares", 'd': "detach", 'e': "env", 'h': "hostname", 'i': "interactive",
	'l': "label", 'm': "memory", 'p': "publish", 'P': "publish-all", 'q': "quiet", 't': "tty",
	'u': "user", 'v': "volume", 'w': "workdir",
}

// dropped are the flags Docklet takes out: there's no terminal to attach to.
var dropped = map[string]byte{"interactive": 'i', "tty": 't', "attach": 'a'}

// ParseDockerRun reads the words of one docker run (or docker container run) command.
func ParseDockerRun(words []string) (*DockerRun, error) {
	if len(words) == 0 {
		return nil, errorf("Paste a docker run command.")
	}
	switch first := words[0]; {
	case first == "sudo":
		return nil, errorf("Leave out sudo: Docklet already has access to Docker.")
	case path.Base(first) != "docker":
		return nil, errorf("Only docker run commands can be pasted here, and this starts with %s.", first)
	}
	i := 1
	if i < len(words) && strings.HasPrefix(words[i], "-") {
		return nil, errorf("docker's own options, such as %s, can't be used here: the command runs with this host's Docker.", words[i])
	}
	switch {
	case i < len(words) && words[i] == "run":
		i++
	case i+1 < len(words) && words[i] == "container" && words[i+1] == "run":
		i += 2
	case i < len(words) && words[i] == "compose":
		return nil, errorf("For docker compose, paste the Compose file in the compose.yaml tab.")
	default:
		return nil, errorf("Only docker run commands can be pasted here.")
	}

	r := &DockerRun{}
	out := append([]string(nil), words[1:i]...)
	at := len(out) // where -d goes
	detached := false
	removed := map[byte]bool{}

	// set records one flag's value; keep says whether the flag stays in what runs.
	set := func(name, val string) (keep bool, err error) {
		if !runFlags[name] {
			b, err := strconv.ParseBool(val)
			if err != nil {
				return false, errorf("--%s takes true or false, not %q.", name, val)
			}
			if name == "detach" {
				detached = detached || b
				return b, nil // --detach=false goes; -d is added
			}
			if b, ok := dropped[name]; ok {
				removed[b] = true
				return false, nil
			}
			if name == "privileged" && b {
				r.Risks = append(r.Risks, Risk{"--privileged", "--privileged gives the container full access to this host."})
			}
			if name == "use-api-socket" && b {
				r.Risks = append(r.Risks, Risk{"--use-api-socket", "--use-api-socket lets the container control Docker on this host."})
			}
			if name == "publish-all" {
				r.PublishAll = b
			}
			return true, nil
		}
		if c, ok := dropped[name]; ok {
			removed[c] = true
			return false, nil
		}
		return true, r.value(name, val)
	}

	for i < len(words) {
		a := words[i]
		if a == "--" {
			out = append(out, a)
			i++
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			break
		}
		if strings.HasPrefix(a, "--") { // --name, --name=value or --name value
			name, val, hasVal := strings.Cut(a[2:], "=")
			takes, known := runFlags[name]
			if !known {
				return nil, errorf("docker run has no --%s option.", name)
			}
			used := []string{a}
			switch {
			case !takes && !hasVal:
				val = "true"
			case takes && !hasVal:
				if i+1 >= len(words) {
					return nil, errorf("--%s needs a value.", name)
				}
				val = words[i+1]
				used = append(used, val)
			}
			keep, err := set(name, val)
			if err != nil {
				return nil, err
			}
			if keep {
				out = append(out, used...)
			}
			i += len(used)
			continue
		}
		// One-letter flags, possibly run together: -it, -dp 80:80, -p80:80, -p=80:80.
		kept, keptValue, consumed := "-", false, 0
		for j := 1; j < len(a); j++ {
			c := a[j]
			name, ok := shortFlags[c]
			if !ok {
				return nil, errorf("docker run has no -%c option.", c)
			}
			if !runFlags[name] {
				val, form := "true", string(c)
				if j+1 < len(a) && a[j+1] == '=' { // -d=false
					val, form = a[j+2:], a[j:]
					j = len(a)
				}
				keep, err := set(name, val)
				if err != nil {
					return nil, err
				}
				if keep {
					kept += form
				}
				continue
			}
			// The rest of the word is the value, or else the next word is.
			form, val := a[j:], strings.TrimPrefix(a[j+1:], "=")
			if j+1 == len(a) {
				if i+1 >= len(words) {
					return nil, errorf("-%c needs a value.", c)
				}
				val, consumed = words[i+1], 1
			}
			keep, err := set(name, val)
			if err != nil {
				return nil, err
			}
			if keep {
				kept, keptValue = kept+form, consumed == 1
			}
			break
		}
		if kept != "-" {
			out = append(out, kept)
			if keptValue {
				out = append(out, words[i+1])
			}
		}
		i += 1 + consumed
	}
	return r.finish(words, out, i, at, detached, removed)
}

// finish takes the image and command after the flags and writes Args and Note.
func (r *DockerRun) finish(words, out []string, i, at int, detached bool, removed map[byte]bool) (*DockerRun, error) {
	if i >= len(words) {
		return nil, errorf("There's no image to run. Put it after the options, such as nginx:alpine.")
	}
	r.Image, r.Command = words[i], append([]string(nil), words[i+1:]...)
	out = append(out, words[i:]...)

	var changes []string
	if !detached {
		out = append(out[:at], append([]string{"-d"}, out[at:]...)...)
		changes = append(changes, "-d added")
	}
	var gone string
	for _, c := range []byte{'i', 't', 'a'} {
		if removed[c] {
			gone += string(c)
		}
	}
	if gone != "" {
		changes = append(changes, "-"+gone+" removed")
	}
	if len(changes) > 0 {
		r.Note = "Runs in the background: " + strings.Join(changes, ", ")
	}
	r.Args = out
	return r, nil
}

// value records what the preview needs from a flag that takes a value.
func (r *DockerRun) value(name, val string) error {
	switch name {
	case "name":
		r.Name = val
	case "restart":
		r.Restart = val
	case "network", "net":
		r.Network = val
		if val == "host" {
			r.Risks = append(r.Risks, Risk{"--network=host", "--network=host shares this host's network with the container; -p has no effect."})
		}
	case "pid":
		if val == "host" {
			r.Risks = append(r.Risks, Risk{"--pid=host", "--pid=host lets the container see and signal every process on this host."})
		}
	case "cap-add":
		for _, c := range strings.Split(val, ",") {
			c = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(c)), "CAP_")
			if c == "ALL" || c == "SYS_ADMIN" {
				r.Risks = append(r.Risks, Risk{"--cap-add=" + c, fmt.Sprintf("--cap-add %s gives the container nearly root's power over this host.", c)})
			}
		}
	case "device":
		src, _, _ := strings.Cut(val, ":")
		r.Risks = append(r.Risks, Risk{"--device", fmt.Sprintf("--device gives the container direct access to %s on this host.", src)})
	case "publish":
		ps, err := parsePorts(val)
		if err != nil {
			return err
		}
		r.Ports = append(r.Ports, ps...)
	case "volume":
		m, err := parseVolume(val)
		if err != nil {
			return err
		}
		r.addMount(m)
	case "mount":
		m, ok, err := parseMount(val)
		if err != nil {
			return err
		}
		if ok {
			r.addMount(m)
		}
	}
	return nil
}

func (r *DockerRun) addMount(m Mount) {
	r.Mounts = append(r.Mounts, m)
	if m.Type != Bind {
		return
	}
	switch path.Clean(m.Source) {
	case "/":
		r.Risks = append(r.Risks, Risk{"-v /", "Mounts this host's whole filesystem into the container."})
	case "/var/run/docker.sock", "/run/docker.sock":
		r.Risks = append(r.Risks, Risk{"-v " + m.Source, "Mounts the Docker socket: the container can control Docker on this host."})
	}
}

// parsePorts reads one -p value: [ip:][host:]container[/proto], where host and
// container can be ranges and an IPv6 address is in brackets.
func parsePorts(v string) ([]Port, error) {
	bad := errorf("-p %s isn't a port mapping. Write it as host:container, such as 8080:80.", v)
	spec, proto, _ := strings.Cut(v, "/")
	if proto == "" {
		proto = "tcp"
	}
	if proto != "tcp" && proto != "udp" && proto != "sctp" {
		return nil, bad
	}
	var ip string
	if strings.HasPrefix(spec, "[") {
		end := strings.Index(spec, "]:")
		if end < 0 {
			return nil, bad
		}
		ip, spec = spec[1:end], spec[end+2:]
	}
	parts := strings.Split(spec, ":")
	var p Port
	switch {
	case len(parts) == 1 && ip == "":
		p.Container = parts[0]
	case len(parts) == 2:
		p.Host, p.Container = parts[0], parts[1]
	case len(parts) == 3 && ip == "":
		ip, p.Host, p.Container = parts[0], parts[1], parts[2]
	default:
		return nil, bad
	}
	p.HostIP, p.Proto = ip, proto
	if !portOrRange(p.Container) || (p.Host != "" && !portOrRange(p.Host)) {
		return nil, bad
	}
	return []Port{p}, nil
}

func portOrRange(s string) bool {
	lo, hi, isRange := strings.Cut(s, "-")
	a, err := strconv.Atoi(lo)
	if err != nil || a < 1 || a > 65535 {
		return false
	}
	if !isRange {
		return true
	}
	b, err := strconv.Atoi(hi)
	return err == nil && b >= a && b <= 65535
}

// parseVolume reads one -v value: [source:]target[:options].
func parseVolume(v string) (Mount, error) {
	parts := strings.Split(v, ":")
	var m Mount
	switch len(parts) {
	case 1:
		m.Target = parts[0]
	case 2:
		m.Source, m.Target = parts[0], parts[1]
	case 3:
		m.Source, m.Target = parts[0], parts[1]
		for _, o := range strings.Split(parts[2], ",") {
			if o == "ro" || o == "readonly" {
				m.ReadOnly = true
			}
		}
	default:
		return m, errorf("-v %s isn't a volume. Write it as source:target, such as /srv/media:/media.", v)
	}
	if !strings.HasPrefix(m.Target, "/") {
		return m, errorf("-v %s: the path inside the container must start with /.", v)
	}
	m.Type = Volume
	if strings.HasPrefix(m.Source, "/") || strings.HasPrefix(m.Source, ".") || strings.HasPrefix(m.Source, "~") {
		m.Type = Bind
		if err := absolute(m.Source); err != nil {
			return m, err
		}
	}
	return m, nil
}

// parseMount reads one --mount value. Only bind mounts and volumes show in the
// preview; ok is false for the rest (tmpfs and the like).
func parseMount(v string) (m Mount, ok bool, err error) {
	m.Type = Volume
	for _, f := range strings.Split(v, ",") {
		k, val, hasVal := strings.Cut(strings.TrimSpace(f), "=")
		switch strings.ToLower(k) {
		case "type":
			m.Type = val
		case "source", "src":
			m.Source = val
		case "target", "destination", "dst":
			m.Target = val
		case "readonly", "ro":
			b, err := strconv.ParseBool(val)
			m.ReadOnly = !hasVal || (err == nil && b)
		}
	}
	if m.Type != Bind && m.Type != Volume {
		return m, false, nil
	}
	if m.Target == "" {
		return m, false, errorf("--mount %s has no target. Add target=/path/in/container.", v)
	}
	if m.Type == Bind {
		if err := absolute(m.Source); err != nil {
			return m, false, err
		}
	}
	return m, true, nil
}

// absolute refuses a host path that only makes sense next to a shell's working
// folder: Docklet's own folder is inside its container, not where you are.
func absolute(p string) error {
	if strings.HasPrefix(p, "/") {
		return nil
	}
	return errorf("%s is relative to the folder you'd run docker in, and here there isn't one. Write the full path, starting with /.", p)
}

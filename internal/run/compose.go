package run

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// ComposeFile is the name a project's file gets in the stacks folder.
const ComposeFile = "compose.yaml"

// ComposeFiles are the names Compose looks for in a project folder, in its order.
var ComposeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}

var projectRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// ValidProject checks a project name against Compose's rule.
func ValidProject(name string) error {
	switch {
	case name == "":
		return errorf("Give the project a name.")
	case len(name) > 63:
		return errorf("Project names can be at most 63 characters.")
	case !projectRe.MatchString(name):
		return errorf("Project names use lowercase letters, digits, - and _, and start with a letter or digit.")
	}
	return nil
}

// Compose is a Compose project as `docker compose config --format json` resolves it:
// variables filled in, relative paths made absolute, short forms expanded.
type Compose struct {
	Name     string     `json:"name"`
	Services []Service  `json:"services"` // by name
	Volumes  []Resource `json:"volumes"`  // the named volumes the services use
	Networks []Resource `json:"networks"` // the networks the services use
}

// Service is one service of a Compose project.
type Service struct {
	Name     string  `json:"name"`
	Image    string  `json:"image,omitempty"`
	Build    bool    `json:"build,omitempty"` // has a build: section
	Ports    []Port  `json:"ports,omitempty"`
	Mounts   []Mount `json:"mounts,omitempty"` // a volume's Source is its full name, e.g. media_config
	MemLimit bool    `json:"memLimit,omitempty"`
	Restart  string  `json:"restart,omitempty"`
	Risks    []Risk  `json:"risks,omitempty"`
	// ContainerName is the service's container_name, if it sets one.
	ContainerName string `json:"containerName,omitempty"`
}

// Resource is a named volume or network: Name is what Docker calls it.
type Resource struct {
	Name     string `json:"name"`
	External bool   `json:"external,omitempty"`
}

// composeJSON is the part of Compose's JSON that the preview reads.
type composeJSON struct {
	Name     string `json:"name"`
	Services map[string]struct {
		Image         string          `json:"image"`
		ContainerName string          `json:"container_name"`
		Build         json.RawMessage `json:"build"`
		Ports         []struct {
			Target    int    `json:"target"`
			Published string `json:"published"`
			Protocol  string `json:"protocol"`
			HostIP    string `json:"host_ip"`
		} `json:"ports"`
		Volumes []struct {
			Type     string `json:"type"`
			Source   string `json:"source"`
			Target   string `json:"target"`
			ReadOnly bool   `json:"read_only"`
		} `json:"volumes"`
		MemLimit string `json:"mem_limit"`
		Deploy   struct {
			Resources struct {
				Limits struct {
					Memory string `json:"memory"`
				} `json:"limits"`
			} `json:"resources"`
		} `json:"deploy"`
		Restart     string                     `json:"restart"`
		Privileged  bool                       `json:"privileged"`
		Pid         string                     `json:"pid"`
		NetworkMode string                     `json:"network_mode"`
		CapAdd      []string                   `json:"cap_add"`
		Devices     []json.RawMessage          `json:"devices"`
		Networks    map[string]json.RawMessage `json:"networks"`
	} `json:"services"`
	Volumes map[string]struct {
		Name     string `json:"name"`
		External bool   `json:"external"`
	} `json:"volumes"`
	Networks map[string]struct {
		Name     string `json:"name"`
		External bool   `json:"external"`
	} `json:"networks"`
}

// ParseComposeConfig reads the output of `docker compose config --format json`.
func ParseComposeConfig(b []byte) (*Compose, error) {
	var in composeJSON
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, fmt.Errorf("compose config output: %w", err)
	}
	c := &Compose{Name: in.Name}
	vols := map[string]bool{}
	nets := map[string]bool{}
	for _, name := range sortedKeys(in.Services) {
		s := in.Services[name]
		svc := Service{Name: name, Image: s.Image, Restart: s.Restart, ContainerName: s.ContainerName,
			Build:    len(s.Build) > 0 && string(s.Build) != "null",
			MemLimit: limitSet(s.MemLimit) || limitSet(s.Deploy.Resources.Limits.Memory)}
		for _, p := range s.Ports {
			proto := p.Protocol
			if proto == "" {
				proto = "tcp"
			}
			svc.Ports = append(svc.Ports, Port{HostIP: p.HostIP, Host: p.Published, Container: strconv.Itoa(p.Target), Proto: proto})
		}
		for _, v := range s.Volumes {
			m := Mount{Type: v.Type, Source: v.Source, Target: v.Target, ReadOnly: v.ReadOnly}
			switch v.Type {
			case Volume:
				if top, ok := in.Volumes[v.Source]; ok && v.Source != "" {
					m.Source = top.Name
					if !vols[top.Name] {
						vols[top.Name] = true
						c.Volumes = append(c.Volumes, Resource{Name: top.Name, External: top.External})
					}
				}
			case Bind:
			default:
				continue // tmpfs, npipe, cluster
			}
			svc.Mounts = append(svc.Mounts, m)
			if m.Type == Bind {
				switch path.Clean(m.Source) {
				case "/":
					svc.Risks = append(svc.Risks, Risk{"volumes: /", name + " mounts this host's whole filesystem."})
				case "/var/run/docker.sock", "/run/docker.sock":
					svc.Risks = append(svc.Risks, Risk{"volumes: " + m.Source, name + " mounts the Docker socket: it can control Docker on this host."})
				}
			}
		}
		if s.Privileged {
			svc.Risks = append(svc.Risks, Risk{"privileged", name + " is privileged: it has full access to this host."})
		}
		if s.Pid == "host" {
			svc.Risks = append(svc.Risks, Risk{"pid: host", name + " can see and signal every process on this host."})
		}
		if s.NetworkMode == "host" {
			svc.Risks = append(svc.Risks, Risk{"network_mode: host", name + " shares this host's network; its ports: have no effect."})
		}
		for _, cp := range s.CapAdd {
			cp = strings.TrimPrefix(strings.ToUpper(cp), "CAP_")
			if cp == "ALL" || cp == "SYS_ADMIN" {
				svc.Risks = append(svc.Risks, Risk{"cap_add: " + cp, fmt.Sprintf("%s gets %s: nearly root's power over this host.", name, cp)})
			}
		}
		if len(s.Devices) > 0 {
			svc.Risks = append(svc.Risks, Risk{"devices", name + " gets direct access to host devices."})
		}
		for _, key := range sortedKeys(s.Networks) {
			if top, ok := in.Networks[key]; ok && !nets[top.Name] {
				nets[top.Name] = true
				c.Networks = append(c.Networks, Resource{Name: top.Name, External: top.External})
			}
		}
		c.Services = append(c.Services, svc)
	}
	return c, nil
}

// limitSet says whether a memory limit from Compose's JSON (bytes, as a string) is set.
func limitSet(s string) bool { return s != "" && s != "0" }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

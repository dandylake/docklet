// Package config reads Docklet's settings from the environment.
package config

import (
	"errors"
	"fmt"
	"net/mail"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MinPasswordLen is the shortest admin password Docklet accepts.
const MinPasswordLen = 12

// Root is a host folder shown in the file explorer.
type Root struct {
	Name string
	Path string
}

// Config is the panel's configuration. See "Deployment and configuration" in docs/SPEC.md.
type Config struct {
	Addr           string
	Email          string // DOCKLET_EMAIL: preset admin email, needed with Password
	Password       string // DOCKLET_PASSWORD: preset admin password, skips setup
	Secret         string // DOCKLET_SECRET: empty means generate and keep in state
	TrustedProxies []netip.Prefix
	Roots          []Root
	Stacks         string
	DockerHost     string
	MaxEditMB      int
	MaxEditMBSet   bool // DOCKLET_MAX_EDIT_MB was given: it fixes the editor limit
	StateDir       string
	HostProc       string // DOCKLET_HOST_PROC: the host's /proc, mounted read-only (network figures)
	DockerRoot     string // DOCKLET_DOCKER_ROOT: Docker's data folder, mounted read-only (disk free)
	AgentImage     string // DOCKLET_AGENT_IMAGE: the image the join command runs; empty means the panel's own
	LocalAgent     bool   // DOCKLET_LOCAL_AGENT=off leaves out the built-in agent
	Backups        string // DOCKLET_BACKUPS: where database dumps go before an image update
	// RegistryURL and GitHubAPI send registry and release-note requests elsewhere,
	// for make dev-fake and tests: DOCKLET_REGISTRY_URL serves every registry below
	// /<registry>/v2/, DOCKLET_GITHUB_API stands in for api.github.com.
	RegistryURL string
	GitHubAPI   string
	Dev         bool
}

// FromEnv reads the configuration with os.Getenv.
func FromEnv() (*Config, error) { return Load(os.Getenv) }

// Load reads the configuration through getenv and validates it.
func Load(getenv func(string) string) (*Config, error) {
	get := func(k, def string) string {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
		return def
	}
	c := &Config{
		Addr:        get("DOCKLET_ADDR", ":9000"),
		Email:       strings.ToLower(get("DOCKLET_EMAIL", "")),
		Password:    getenv("DOCKLET_PASSWORD"),
		Secret:      getenv("DOCKLET_SECRET"),
		Stacks:      get("DOCKLET_STACKS", "/srv/stacks"),
		DockerHost:  get("DOCKER_HOST", "unix:///var/run/docker.sock"),
		StateDir:    get("DOCKLET_STATE", "/state"),
		HostProc:    get("DOCKLET_HOST_PROC", "/host/proc"),
		DockerRoot:  get("DOCKLET_DOCKER_ROOT", "/host/docker-root"),
		AgentImage:  get("DOCKLET_AGENT_IMAGE", ""),
		Backups:     get("DOCKLET_BACKUPS", "/srv/backups"),
		RegistryURL: get("DOCKLET_REGISTRY_URL", ""),
		GitHubAPI:   get("DOCKLET_GITHUB_API", ""),
		LocalAgent:  true,
		Dev:         get("DOCKLET_DEV", "") == "1",
	}
	var errs []error
	switch strings.ToLower(get("DOCKLET_LOCAL_AGENT", "on")) {
	case "on", "true", "1", "yes":
	case "off", "false", "0", "no":
		c.LocalAgent = false
	default:
		errs = append(errs, errors.New("DOCKLET_LOCAL_AGENT must be on or off"))
	}

	n, err := strconv.Atoi(get("DOCKLET_MAX_EDIT_MB", "5"))
	if err != nil || n < 1 {
		errs = append(errs, fmt.Errorf("DOCKLET_MAX_EDIT_MB must be a positive whole number"))
	}
	c.MaxEditMB = n
	c.MaxEditMBSet = strings.TrimSpace(getenv("DOCKLET_MAX_EDIT_MB")) != ""

	c.TrustedProxies, err = ParseProxies(getenv("DOCKLET_TRUSTED_PROXIES"))
	if err != nil {
		errs = append(errs, fmt.Errorf("DOCKLET_TRUSTED_PROXIES: %w", err))
	}
	c.Roots, err = ParseRoots(get("DOCKLET_ROOTS", "files=/data"))
	if err != nil {
		errs = append(errs, fmt.Errorf("DOCKLET_ROOTS: %w", err))
	}

	switch {
	case c.Password != "" && c.Email == "":
		errs = append(errs, errors.New("DOCKLET_PASSWORD needs DOCKLET_EMAIL as well"))
	case c.Password == "" && c.Email != "":
		errs = append(errs, errors.New("DOCKLET_EMAIL needs DOCKLET_PASSWORD as well"))
	case c.Password != "":
		if len([]rune(c.Password)) < MinPasswordLen {
			errs = append(errs, fmt.Errorf("DOCKLET_PASSWORD must be at least %d characters", MinPasswordLen))
		}
		if err := ValidEmail(c.Email); err != nil {
			errs = append(errs, fmt.Errorf("DOCKLET_EMAIL: %w", err))
		}
	}
	if c.Secret != "" && len(c.Secret) < 16 {
		errs = append(errs, errors.New("DOCKLET_SECRET must be at least 16 characters"))
	}
	if !strings.HasPrefix(c.DockerHost, "unix://") && !strings.HasPrefix(c.DockerHost, "tcp://") {
		errs = append(errs, errors.New("DOCKER_HOST must start with unix:// or tcp://"))
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

// ValidEmail checks that s is a plain address such as admin@example.com.
func ValidEmail(s string) error {
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || a.Name != "" {
		return errors.New("not a valid email address")
	}
	return nil
}

// ParseProxies parses a comma- or space-separated list of IPs and CIDR ranges.
func ParseProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		if strings.Contains(f, "/") {
			p, err := netip.ParsePrefix(f)
			if err != nil {
				return nil, fmt.Errorf("%q is not an IP or CIDR range", f)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("%q is not an IP or CIDR range", f)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// ParseRoots parses "name=path,name=path".
func ParseRoots(s string) ([]Root, error) {
	var out []Root
	seen := map[string]bool{}
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		name, path, ok := strings.Cut(f, "=")
		name, path = strings.TrimSpace(name), strings.TrimSpace(path)
		if !ok || name == "" || path == "" {
			return nil, fmt.Errorf("%q should look like name=/path", f)
		}
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("%q: path must be absolute", f)
		}
		if seen[name] {
			return nil, fmt.Errorf("root name %q is used twice", name)
		}
		seen[name] = true
		out = append(out, Root{Name: name, Path: filepath.Clean(path)})
	}
	return out, nil
}

// Package registry reads image registries without pulling: a tag's current digest
// (one HEAD request, which Docker Hub doesn't count as a pull), a repository's tags,
// and an image's config (when it was built and its labels).
//
// It talks to registries anonymously, with the bearer tokens they hand out for
// public repositories. A registry that wants a login answers ErrRefused.
package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Docker Hub's names: what people write, and where its API lives.
const (
	DockerHub    = "docker.io"
	dockerHubAPI = "registry-1.docker.io"
)

// Errors a check can end with.
var (
	ErrRefused  = errors.New("the registry wants a login")
	ErrNotFound = errors.New("the registry doesn't have it")
)

// Ref is an image reference split into its parts.
type Ref struct {
	Registry string // docker.io, ghcr.io, registry.example:5000
	Repo     string // library/nginx, grafana/grafana
	Tag      string // empty when only a digest is given
	Digest   string // sha256:…, when pinned
}

// Parse splits an image reference the way Docker does: a first part with a dot,
// a colon or "localhost" is the registry; otherwise it's Docker Hub, where
// single names live under library/. No tag and no digest means latest.
func Parse(s string) (Ref, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return Ref{}, errors.New("empty image reference")
	}
	var r Ref
	if i := strings.Index(s, "@"); i >= 0 {
		r.Digest, s = s[i+1:], s[:i]
		if !strings.HasPrefix(r.Digest, "sha256:") {
			return Ref{}, fmt.Errorf("bad digest in %q", s)
		}
	}
	if i := strings.LastIndex(s, ":"); i >= 0 && !strings.Contains(s[i:], "/") {
		r.Tag, s = s[i+1:], s[:i]
	}
	first, rest, ok := strings.Cut(s, "/")
	if ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		r.Registry, r.Repo = first, rest
	} else {
		r.Registry, r.Repo = DockerHub, s
	}
	if r.Registry == "index.docker.io" {
		r.Registry = DockerHub
	}
	if r.Registry == DockerHub && !strings.Contains(r.Repo, "/") {
		r.Repo = "library/" + r.Repo
	}
	if r.Repo == "" {
		return Ref{}, fmt.Errorf("no repository in %q", s)
	}
	if r.Tag == "" && r.Digest == "" {
		r.Tag = "latest"
	}
	return r, nil
}

// Name is the reference without its tag or digest, as people write it:
// grafana/grafana, nginx, ghcr.io/home-assistant/home-assistant.
func (r Ref) Name() string {
	if r.Registry == DockerHub {
		return strings.TrimPrefix(r.Repo, "library/")
	}
	return r.Registry + "/" + r.Repo
}

// WithTag is the reference at another tag: grafana/grafana:11.3.1.
func (r Ref) WithTag(tag string) string { return r.Name() + ":" + tag }

// String is the reference as people write it.
func (r Ref) String() string {
	s := r.Name()
	if r.Tag != "" {
		s += ":" + r.Tag
	}
	if r.Digest != "" {
		s += "@" + r.Digest
	}
	return s
}

// Image is what a registry says about one image.
type Image struct {
	Digest  string            `json:"digest"`
	Created time.Time         `json:"created"`
	Labels  map[string]string `json:"labels,omitempty"`
}

// Client reads registries. The zero value is ready to use.
type Client struct {
	// HTTP makes the requests; nil means a client with a 20 s timeout.
	HTTP *http.Client
	// Base, when set, gives the URL a registry is reached at (no trailing slash),
	// for tests and the fake engine. Otherwise it's https://<registry>.
	Base func(registry string) string
	// OS and Arch pick an image from a multi-platform index; empty means linux/amd64.
	OS, Arch string

	mu     sync.Mutex
	tokens map[string]string // registry + repo → bearer token
}

// The manifest kinds asked for: indexes first, so a HEAD gives the digest Docker
// records for a multi-platform image.
var manifestTypes = strings.Join([]string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
	"application/vnd.docker.distribution.manifest.v2+json",
}, ", ")

func (c *Client) base(registry string) string {
	if c.Base != nil {
		return c.Base(registry)
	}
	if registry == DockerHub {
		registry = dockerHubAPI
	}
	return "https://" + registry
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// Digest is the digest a tag points at now.
func (c *Client) Digest(ctx context.Context, r Ref) (string, error) {
	res, err := c.do(ctx, http.MethodHead, r, "/manifests/"+r.Tag, manifestTypes)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	d := res.Header.Get("Docker-Content-Digest")
	if d == "" {
		return "", errors.New("the registry didn't say the digest")
	}
	return d, nil
}

// maxTags caps how many tags are read from one repository.
const maxTags = 10000

// Tags lists a repository's tags, following the registry's pages.
func (c *Client) Tags(ctx context.Context, r Ref) ([]string, error) {
	var all []string
	next := "/tags/list?n=1000"
	for next != "" && len(all) < maxTags {
		res, err := c.do(ctx, http.MethodGet, r, next, "application/json")
		if err != nil {
			return nil, err
		}
		var body struct {
			Tags []string `json:"tags"`
		}
		err = json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&body)
		link := res.Header.Get("Link")
		res.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("reading tags: %w", err)
		}
		all = append(all, body.Tags...)
		next = nextPage(link, r.Repo)
	}
	return all, nil
}

// nextPage reads a Link header's next page as a path below the repository:
// `</v2/library/nginx/tags/list?last=x&n=1000>; rel="next"` → "/tags/list?last=x&n=1000".
func nextPage(link, repo string) string {
	if !strings.Contains(link, `rel="next"`) {
		return ""
	}
	start, end := strings.Index(link, "<"), strings.Index(link, ">")
	if start < 0 || end < start {
		return ""
	}
	u, err := url.Parse(link[start+1 : end])
	if err != nil {
		return ""
	}
	_, after, ok := strings.Cut(u.Path, "/v2/"+repo)
	if !ok {
		return ""
	}
	if u.RawQuery != "" {
		after += "?" + u.RawQuery
	}
	return after
}

type manifest struct {
	MediaType string `json:"mediaType"`
	Config    struct {
		Digest string `json:"digest"`
	} `json:"config"`
	Manifests []struct {
		Digest   string `json:"digest"`
		Platform struct {
			OS           string `json:"os"`
			Architecture string `json:"architecture"`
		} `json:"platform"`
	} `json:"manifests"`
}

// Image reads a tag's (or digest's) image: its digest, when it was built and its
// labels. For a multi-platform image the digest is the index's, as Docker records it,
// and the config is the platform's.
func (c *Client) Image(ctx context.Context, r Ref) (Image, error) {
	ref := r.Tag
	if r.Digest != "" {
		ref = r.Digest
	}
	m, digest, err := c.manifest(ctx, r, ref)
	if err != nil {
		return Image{}, err
	}
	if len(m.Manifests) > 0 {
		os, arch := c.OS, c.Arch
		if os == "" {
			os, arch = "linux", "amd64"
		}
		pick := ""
		for _, e := range m.Manifests {
			if e.Platform.OS == os && e.Platform.Architecture == arch {
				pick = e.Digest
				break
			}
		}
		if pick == "" {
			pick = m.Manifests[0].Digest
		}
		if m, _, err = c.manifest(ctx, r, pick); err != nil {
			return Image{}, err
		}
	}
	if m.Config.Digest == "" {
		return Image{}, errors.New("the manifest has no config")
	}
	res, err := c.do(ctx, http.MethodGet, r, "/blobs/"+m.Config.Digest, "")
	if err != nil {
		return Image{}, err
	}
	defer res.Body.Close()
	var cfg struct {
		Created time.Time `json:"created"`
		Config  struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&cfg); err != nil {
		return Image{}, fmt.Errorf("reading the image config: %w", err)
	}
	return Image{Digest: digest, Created: cfg.Created, Labels: cfg.Config.Labels}, nil
}

func (c *Client) manifest(ctx context.Context, r Ref, ref string) (manifest, string, error) {
	res, err := c.do(ctx, http.MethodGet, r, "/manifests/"+ref, manifestTypes)
	if err != nil {
		return manifest{}, "", err
	}
	defer res.Body.Close()
	var m manifest
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&m); err != nil {
		return manifest{}, "", fmt.Errorf("reading the manifest: %w", err)
	}
	return m, res.Header.Get("Docker-Content-Digest"), nil
}

// do sends one request for a repository, getting an anonymous token first when the
// registry asks for one.
func (c *Client) do(ctx context.Context, method string, r Ref, path, accept string) (*http.Response, error) {
	u := c.base(r.Registry) + "/v2/" + r.Repo + path
	key := r.Registry + "/" + r.Repo
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Docklet")
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		c.mu.Lock()
		tok := c.tokens[key]
		c.mu.Unlock()
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		res, err := c.http().Do(req)
		if err != nil {
			return nil, err
		}
		switch {
		case res.StatusCode == http.StatusUnauthorized && try == 0:
			challenge := res.Header.Get("WWW-Authenticate")
			res.Body.Close()
			tok, err := c.token(ctx, challenge, r.Repo)
			if err != nil {
				return nil, err
			}
			c.mu.Lock()
			if c.tokens == nil {
				c.tokens = map[string]string{}
			}
			c.tokens[key] = tok
			c.mu.Unlock()
			continue
		case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
			res.Body.Close()
			return nil, ErrRefused
		case res.StatusCode == http.StatusNotFound:
			res.Body.Close()
			return nil, ErrNotFound
		case res.StatusCode == http.StatusTooManyRequests:
			res.Body.Close()
			return nil, errors.New("the registry says too many requests; try again later")
		case res.StatusCode >= 300:
			res.Body.Close()
			return nil, fmt.Errorf("the registry answered %s", res.Status)
		}
		return res, nil
	}
}

// token gets an anonymous pull token from a Bearer challenge:
// Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/nginx:pull".
func (c *Client) token(ctx context.Context, challenge, repo string) (string, error) {
	scheme, params, _ := strings.Cut(challenge, " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return "", ErrRefused // Basic auth: a login is needed
	}
	p := parseChallenge(params)
	if p["realm"] == "" {
		return "", ErrRefused
	}
	q := url.Values{}
	if p["service"] != "" {
		q.Set("service", p["service"])
	}
	scope := p["scope"]
	if scope == "" {
		scope = "repository:" + repo + ":pull"
	}
	q.Set("scope", scope)
	u := p["realm"]
	if strings.Contains(u, "?") {
		u += "&" + q.Encode()
	} else {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Docklet")
	res, err := c.http().Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", ErrRefused
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("reading the registry token: %w", err)
	}
	if body.Token == "" {
		body.Token = body.AccessToken
	}
	if body.Token == "" {
		return "", ErrRefused
	}
	return body.Token, nil
}

// parseChallenge reads key="value" pairs separated by commas.
func parseChallenge(s string) map[string]string {
	out := map[string]string{}
	for s != "" {
		s = strings.TrimLeft(s, " ,")
		k, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		var v string
		if strings.HasPrefix(rest, `"`) {
			end := strings.Index(rest[1:], `"`)
			if end < 0 {
				v, s = rest[1:], ""
			} else {
				v, s = rest[1:end+1], rest[end+2:]
			}
		} else {
			v, s, _ = strings.Cut(rest, ",")
		}
		out[strings.ToLower(strings.TrimSpace(k))] = v
	}
	return out
}

// Package fakeregistry is a small registry for tests and `make dev-fake`: it serves
// manifests, tags and configs for images it was given, behind anonymous bearer
// tokens like Docker Hub's. It serves every registry at once, below
// /<registry>/v2/…, so one server stands in for docker.io, ghcr.io and the rest.
package fakeregistry

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Image is one tag of a repository.
type Image struct {
	Created time.Time
	Labels  map[string]string
	// Build tells new builds of the same tag apart; it changes the digest.
	Build string
}

// Registry is the fake. Add images with Put.
type Registry struct {
	mu    sync.Mutex
	repos map[string]map[string]Image // "docker.io/library/nginx" → tag → image
	// Refuse makes these repositories ("ghcr.io/acme/private") want a login.
	Refuse map[string]bool
	// Requests counts requests by method, for tests.
	Requests map[string]int
	// Notes are GitHub release notes by "owner/repo@tag", served like GitHub's API
	// at /repos/{owner}/{repo}/releases/tags/{tag}.
	Notes map[string]string
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{repos: map[string]map[string]Image{}, Refuse: map[string]bool{}, Requests: map[string]int{}, Notes: map[string]string{}}
}

// Put adds or replaces a tag. repo is the registry and repository: docker.io/library/redis.
func (g *Registry) Put(repo, tag string, im Image) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.repos[repo] == nil {
		g.repos[repo] = map[string]Image{}
	}
	g.repos[repo][tag] = im
}

// Get returns a tag's image and the digest it's served with.
func (g *Registry) Get(repo, tag string) (Image, string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	im, ok := g.repos[repo][tag]
	if !ok {
		return Image{}, "", false
	}
	return im, manifestDigest(repo, tag, im), true
}

// Digest is the digest a tag is served with.
func (g *Registry) Digest(repo, tag string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	im, ok := g.repos[repo][tag]
	if !ok {
		return ""
	}
	return manifestDigest(repo, tag, im)
}

func manifestDigest(repo, tag string, im Image) string {
	return digestOf(manifestBody(repo, tag, im))
}

func digestOf(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

func configBody(im Image) []byte {
	b, _ := json.Marshal(map[string]any{"created": im.Created.UTC().Format(time.RFC3339Nano), "config": map[string]any{"Labels": im.Labels}, "build": im.Build})
	return b
}

func manifestBody(repo, tag string, im Image) []byte {
	b, _ := json.Marshal(map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config":        map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": digestOf(configBody(im))},
		"annotations":   map[string]string{"repo": repo, "tag": tag},
	})
	return b
}

// ServeHTTP serves /token and /<registry>/v2/<repo>/{manifests,tags/list,blobs}.
func (g *Registry) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.Requests[r.Method]++
	g.mu.Unlock()
	if rest, ok := strings.CutPrefix(r.URL.Path, "/repos/"); ok {
		g.release(w, rest)
		return
	}
	if r.URL.Path == "/token" {
		scope := r.URL.Query().Get("scope")
		repo := strings.TrimSuffix(strings.TrimPrefix(scope, "repository:"), ":pull")
		if g.refused(r.URL.Query().Get("service") + "/" + repo) {
			http.Error(w, "denied", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"token":"t-%s"}`, repo)
		return
	}
	host, rest, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/v2/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	var repo, kind, ref string
	for _, k := range []string{"/manifests/", "/blobs/", "/tags/list"} {
		if i := strings.LastIndex(rest, k); i > 0 {
			repo, kind, ref = rest[:i], strings.Trim(k, "/"), rest[i+len(k):]
			break
		}
	}
	if repo == "" {
		http.NotFound(w, r)
		return
	}
	full := host + "/" + repo
	want := "Bearer t-" + repo
	if r.Header.Get("Authorization") != want {
		scheme := "http"
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s://%s/token",service="%s",scope="repository:%s:pull"`, scheme, r.Host, host, repo))
		http.Error(w, "auth", http.StatusUnauthorized)
		return
	}
	g.mu.Lock()
	tags := g.repos[full]
	g.mu.Unlock()
	if tags == nil {
		http.Error(w, "unknown repository", http.StatusNotFound)
		return
	}
	switch kind {
	case "tags/list":
		names := make([]string, 0, len(tags))
		for t := range tags {
			names = append(names, t)
		}
		sort.Strings(names)
		n, _ := strconv.Atoi(r.URL.Query().Get("n"))
		last := r.URL.Query().Get("last")
		start := 0
		if last != "" {
			start = sort.SearchStrings(names, last) + 1
		}
		page := names[min(start, len(names)):]
		if n > 0 && len(page) > n {
			page = page[:n]
			w.Header().Set("Link", fmt.Sprintf(`</v2/%s/tags/list?last=%s&n=%d>; rel="next"`, repo, page[len(page)-1], n))
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"name": repo, "tags": page})
	case "manifests":
		for tag, im := range tags {
			body := manifestBody(full, tag, im)
			if ref == tag || ref == digestOf(body) {
				w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
				w.Header().Set("Docker-Content-Digest", digestOf(body))
				w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				if r.Method != http.MethodHead {
					w.Write(body)
				}
				return
			}
		}
		http.Error(w, "manifest unknown", http.StatusNotFound)
	case "blobs":
		for _, im := range tags {
			body := configBody(im)
			if ref == digestOf(body) {
				w.Header().Set("Content-Type", "application/json")
				w.Write(body)
				return
			}
		}
		http.Error(w, "blob unknown", http.StatusNotFound)
	}
}

func (g *Registry) refused(repo string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.Refuse[repo]
}

// release answers like GitHub's "get a release by tag name".
func (g *Registry) release(w http.ResponseWriter, rest string) {
	repo, tag, ok := strings.Cut(rest, "/releases/tags/")
	g.mu.Lock()
	body, have := g.Notes[repo+"@"+tag]
	g.mu.Unlock()
	if !ok || !have {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": tag, "body": body,
		"html_url": "https://github.com/" + repo + "/releases/tag/" + tag})
}

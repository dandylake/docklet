package templates

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"docklet/internal/run"
)

// Each template is a folder in the store: FileName, a normal Compose file that
// can be edited in Files, and MetaName, what Docklet keeps about it.
const (
	FileName = "compose.yaml"
	MetaName = "template.json"
	// MaxSize is the largest Compose file a template holds.
	MaxSize = 256 << 10
)

// ErrNotFound is a template that doesn't exist.
var ErrNotFound = errors.New("no such template")

// Template is one saved Compose file and its fill-ins.
type Template struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Services    []string  `json:"services"`
	Vars        []Info    `json:"vars"`
	Used        int       `json:"used"`
	Created     time.Time `json:"created"`
	Updated     time.Time `json:"updated"`        // when the Compose file last changed
	YAML        string    `json:"yaml,omitempty"` // only for one template
}

// Info is one fill-in as the Run page shows it.
type Info struct {
	Name       string `json:"name"`
	Label      string `json:"label"`
	Secret     bool   `json:"secret,omitempty"`
	Default    string `json:"default,omitempty"`
	HasDefault bool   `json:"hasDefault,omitempty"`
}

type meta struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Vars        map[string]Meta `json:"vars,omitempty"`
	Used        int             `json:"used,omitempty"`
	Created     time.Time       `json:"created"`
}

// Store keeps templates in a folder, normally DOCKLET_STATE/templates.
type Store struct {
	dir string
	mu  sync.Mutex
	now func() time.Time
}

// Open opens the store at dir, making the folder if it's missing.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("templates: %w", err)
	}
	return &Store{dir: dir, now: time.Now}, nil
}

// Dir is the store's folder.
func (s *Store) Dir() string { return s.dir }

// List returns every template, by name, without its YAML. A folder that holds a
// Compose file but no template.json, such as one made in Files, is a template
// named after the folder.
func (s *Store) List() ([]Template, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ents, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	out := []Template{}
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		t, err := s.read(e.Name())
		if err != nil {
			continue // not a template
		}
		t.YAML = ""
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// Get returns one template with its YAML.
func (s *Store) Get(id string) (Template, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validID(id) {
		return Template{}, ErrNotFound
	}
	return s.read(id)
}

// Create saves a new template. vars says what to keep about its fill-ins.
func (s *Store) Create(name, description, yaml string, vars map[string]Meta) (Template, error) {
	name, description = strings.TrimSpace(name), strings.TrimSpace(description)
	if err := check(name, description, yaml); err != nil {
		return Template{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.freeID(name)
	m := meta{Name: name, Description: description, Vars: vars, Created: s.now().UTC()}
	if err := s.write(id, yaml, m); err != nil {
		return Template{}, err
	}
	return s.read(id)
}

// Duplicate copies a template as "<name> copy", unused.
func (s *Store) Duplicate(id string) (Template, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validID(id) {
		return Template{}, ErrNotFound
	}
	t, err := s.read(id)
	if err != nil {
		return Template{}, err
	}
	m := s.meta(id)
	m.Name, m.Used, m.Created = t.Name+" copy", 0, s.now().UTC()
	nid := s.freeID(m.Name)
	if err := s.write(nid, t.YAML, m); err != nil {
		return Template{}, err
	}
	return s.read(nid)
}

// Delete removes a template. Projects deployed from it are untouched.
func (s *Store) Delete(id string) (Template, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validID(id) {
		return Template{}, ErrNotFound
	}
	t, err := s.read(id)
	if err != nil {
		return Template{}, err
	}
	return t, os.RemoveAll(filepath.Join(s.dir, id))
}

// Use counts one deploy from a template.
func (s *Store) Use(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !validID(id) {
		return ErrNotFound
	}
	if _, err := os.Stat(filepath.Join(s.dir, id, FileName)); err != nil {
		return ErrNotFound
	}
	m := s.meta(id)
	m.Used++
	return writeFile(filepath.Join(s.dir, id, MetaName), mustJSON(m))
}

func (s *Store) read(id string) (Template, error) {
	p := filepath.Join(s.dir, id, FileName)
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return Template{}, ErrNotFound
	}
	if err != nil {
		return Template{}, err
	}
	fi, err := os.Stat(p)
	if err != nil {
		return Template{}, err
	}
	m := s.meta(id)
	y := string(b)
	t := Template{ID: id, Name: m.Name, Description: m.Description, Used: m.Used, Created: m.Created,
		Updated: fi.ModTime().UTC(), Services: Services(y), YAML: y, Vars: []Info{}}
	if t.Services == nil {
		t.Services = []string{}
	}
	if t.Name == "" {
		t.Name = id
	}
	if t.Created.IsZero() {
		t.Created = t.Updated
	}
	for _, v := range Names(y) {
		i := Info{Name: v.Name, Label: label(v.Name), Default: v.Default, HasDefault: v.HasDefault}
		if k, ok := m.Vars[v.Name]; ok {
			i.Secret = k.Secret
			if k.Label != "" {
				i.Label = k.Label
			}
		}
		t.Vars = append(t.Vars, i)
	}
	return t, nil
}

// meta reads a template's template.json; a missing or broken one reads as empty.
func (s *Store) meta(id string) meta {
	var m meta
	if b, err := os.ReadFile(filepath.Join(s.dir, id, MetaName)); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (s *Store) write(id, yaml string, m meta) error {
	dir := filepath.Join(s.dir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(dir, FileName), []byte(yaml)); err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, MetaName), mustJSON(m))
}

// freeID makes an id from name that no folder has yet.
func (s *Store) freeID(name string) string {
	base := slug(name)
	id := base
	for n := 2; ; n++ {
		if _, err := os.Lstat(filepath.Join(s.dir, id)); errors.Is(err, fs.ErrNotExist) {
			return id
		}
		id = fmt.Sprintf("%s-%d", base, n)
	}
}

func check(name, description, yaml string) error {
	switch {
	case name == "":
		return &run.Error{Msg: "Give the template a name."}
	case len(name) > 80:
		return &run.Error{Msg: "Keep the name to 80 characters."}
	case len(description) > 200:
		return &run.Error{Msg: "Keep the description to 200 characters."}
	case strings.TrimSpace(yaml) == "":
		return &run.Error{Msg: "The Compose file is empty."}
	case len(yaml) > MaxSize:
		return &run.Error{Msg: "The Compose file is larger than 256 KB."}
	}
	return nil
}

// slug is name as a folder name: lower case letters, digits and dashes.
func slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.TrimRight(b.String(), "-")
	if len(s) > 40 {
		s = strings.TrimRight(s[:40], "-")
	}
	if s == "" {
		s = "template"
	}
	return s
}

// validID is a folder name the store could have made, or one made in Files that
// can't climb out of the store.
func validID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.HasPrefix(id, ".") && !strings.ContainsAny(id, `/\`) && len(id) <= 255
}

func mustJSON(v any) []byte {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return append(b, '\n')
}

// writeFile replaces p atomically.
func writeFile(p string, b []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

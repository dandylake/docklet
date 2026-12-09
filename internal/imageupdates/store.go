package imageupdates

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"docklet/internal/registry"
)

// KeepFor is how long an updated container's old image is kept for Roll back.
const KeepFor = 7 * 24 * time.Hour

// Skip is a version someone chose not to take. A later version is offered again.
type Skip struct {
	Host  string `json:"host"`
	Image string `json:"image"` // the repository as people write it: pihole/pihole
	// To is the tag skipped, or for a new build of the same tag, its digest.
	To    string `json:"to"`
	Label string `json:"label"` // the version shown: 2024.10
	At    int64  `json:"at"`
}

// Applied is an update Docklet made, kept for Roll back and the page's banner.
type Applied struct {
	ID        string `json:"id"`
	Host      string `json:"host"`
	Container string `json:"container"`
	Project   string `json:"project,omitempty"`
	Service   string `json:"service,omitempty"`
	File      string `json:"file,omitempty"`
	Kind      string `json:"kind"`
	From      string `json:"from"` // references: grafana/grafana:11.2
	To        string `json:"to"`
	FromLabel string `json:"fromLabel"` // versions: 11.2.0
	ToLabel   string `json:"toLabel"`
	// OldImage is the image ID it ran before; Keep is the tag holding it.
	OldImage string `json:"oldImage"`
	Keep     string `json:"keep,omitempty"`
	At       int64  `json:"at"`
	// State is updated, rolledBack (Docklet put the old image back because the new
	// one wasn't healthy) or reverted (someone pressed Roll back).
	State string `json:"state"`
	Swept bool   `json:"swept,omitempty"` // the kept image's tag was removed
}

// States of an Applied update.
const (
	Updated    = "updated"
	RolledBack = "rolledBack"
	Reverted   = "reverted"
)

type storeData struct {
	Checks  map[string]*Check `json:"checks"`
	Errors  map[string]string `json:"errors,omitempty"` // the last check's failure, per host
	Skips   []Skip            `json:"skips"`
	Applied []Applied         `json:"applied"`
}

// Store keeps the panel's image update state in DOCKLET_STATE/updates.json.
type Store struct {
	mu   sync.Mutex
	path string
	d    storeData
	now  func() time.Time
}

// Open loads the store, or starts an empty one.
func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "updates.json"), now: time.Now}
	s.d.Checks, s.d.Errors = map[string]*Check{}, map[string]string{}
	b, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(b, &s.d); err != nil {
		return nil, err
	}
	if s.d.Checks == nil {
		s.d.Checks = map[string]*Check{}
	}
	if s.d.Errors == nil {
		s.d.Errors = map[string]string{}
	}
	return s, nil
}

// SetClock replaces the clock, for tests.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func (s *Store) save() error {
	b, err := json.MarshalIndent(s.d, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// SetCheck records a host's check.
func (s *Store) SetCheck(host string, c *Check) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Checks[host] = c
	delete(s.d.Errors, host)
	return s.save()
}

// SetError records that a host's check failed; the last good check stays.
func (s *Store) SetError(host, msg string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Errors[host] = msg
	return s.save()
}

// LastCheck is when any host was last checked, zero if never.
func (s *Store) LastCheck() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	var last int64
	for _, c := range s.d.Checks {
		last = max(last, c.At)
	}
	if last == 0 {
		return time.Time{}
	}
	return time.UnixMilli(last)
}

// skipKey is what a skip matches an update by.
func skipKey(u Update) (image, to string) {
	r, err := registry.Parse(u.Image)
	image = u.Image
	if err == nil {
		image = r.Name()
	}
	if u.Kind == Build {
		return image, u.NewDig
	}
	return image, u.ToTag
}

// SkipUpdate skips the version a container's update offers, for every container
// on the host that runs that image.
func (s *Store) SkipUpdate(host string, u Update) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	image, to := skipKey(u)
	s.d.Skips = slices.DeleteFunc(s.d.Skips, func(k Skip) bool { return k.Host == host && k.Image == image })
	label := u.ToTag // the tag people pick: 2024.10
	if u.Kind == Build {
		label = u.Avail // the same tag: name the version instead
	}
	s.d.Skips = append(s.d.Skips, Skip{Host: host, Image: image, To: to, Label: label, At: s.now().UnixMilli()})
	return s.save()
}

// Unskip offers an image's skipped version again.
func (s *Store) Unskip(host, image string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, err := registry.Parse(image); err == nil {
		image = r.Name()
	}
	s.d.Skips = slices.DeleteFunc(s.d.Skips, func(k Skip) bool { return k.Host == host && k.Image == image })
	return s.save()
}

// AddApplied records an update Docklet made.
func (s *Store) AddApplied(a Applied) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Applied = append(s.d.Applied, a)
	// Keep a few weeks of history; Roll back only needs a week.
	cut := s.now().Add(-4 * KeepFor).UnixMilli()
	s.d.Applied = slices.DeleteFunc(s.d.Applied, func(x Applied) bool { return x.At < cut })
	return s.save()
}

// UpdateApplied changes a recorded update.
func (s *Store) UpdateApplied(id string, fn func(*Applied)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.d.Applied {
		if s.d.Applied[i].ID == id {
			fn(&s.d.Applied[i])
		}
	}
	return s.save()
}

// Applied returns the recorded updates, newest first.
func (s *Store) Applied() []Applied {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.d.Applied)
	slices.Reverse(out)
	return out
}

// Rollbackable is the latest update of a container that Roll back can undo: made
// in the last week and not undone.
func (s *Store) Rollbackable(host, container string) (Applied, bool) {
	cut := s.now().Add(-KeepFor).UnixMilli()
	for _, a := range s.Applied() {
		if a.Host == host && a.Container == container {
			return a, a.State == Updated && a.At >= cut && !a.Swept
		}
	}
	return Applied{}, false
}

// Expired are updates whose kept image can go now.
func (s *Store) Expired() []Applied {
	cut := s.now().Add(-KeepFor).UnixMilli()
	var out []Applied
	for _, a := range s.Applied() {
		if !a.Swept && a.Keep != "" && a.At < cut {
			out = append(out, a)
		}
	}
	return out
}

// View is a host's page: the last check without skipped versions, which move to
// NotChecked, and the latest update still in its week of Roll back.
type View struct {
	Host       string       `json:"host"`
	At         int64        `json:"at"` // 0: never checked
	Error      string       `json:"error,omitempty"`
	Updates    []Update     `json:"updates"`
	NotChecked []NotChecked `json:"notChecked"`
	UpToDate   int          `json:"upToDate"`
	Backups    string       `json:"backups,omitempty"`
	Recent     *Applied     `json:"recent,omitempty"`
}

// View builds a host's page.
func (s *Store) View(host string) View {
	s.mu.Lock()
	v := View{Host: host, Updates: []Update{}, NotChecked: []NotChecked{}, Error: s.d.Errors[host]}
	c := s.d.Checks[host]
	skips := slices.Clone(s.d.Skips)
	s.mu.Unlock()
	if c != nil {
		v.At, v.UpToDate, v.Backups = c.At, c.UpToDate, c.Backups
		v.NotChecked = append(v.NotChecked, c.NotChecked...)
	updates:
		for _, u := range c.Updates {
			image, to := skipKey(u)
			for _, k := range skips {
				if k.Host == host && k.Image == image && k.To == to {
					v.NotChecked = append(v.NotChecked, NotChecked{Container: u.Container, ID: u.ID, Image: u.Image, Project: u.Project,
						Reason: "skipped", SkippedTo: k.Label, SkippedAt: k.At})
					continue updates
				}
			}
			v.Updates = append(v.Updates, u)
		}
	}
	slices.SortStableFunc(v.NotChecked, func(a, b NotChecked) int { return notCheckedRank(a.Reason) - notCheckedRank(b.Reason) })
	cut := s.now().Add(-KeepFor).UnixMilli()
	for _, a := range s.Applied() {
		if a.Host == host && a.State == Updated && a.At >= cut && !a.Swept {
			v.Recent = &a
			break
		}
	}
	return v
}

// notCheckedRank orders the panel as the board does: skipped, pinned, then the rest.
func notCheckedRank(reason string) int {
	return slices.Index([]string{"skipped", "pinned", "login", "local", "failed"}, reason)
}

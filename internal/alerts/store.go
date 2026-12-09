package alerts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
)

// RuleConfig is the person's side of a rule.
type RuleConfig struct {
	On bool `json:"on"`
	// To are where it sends: "push" and channel kinds (ntfy, discord, email, webhook).
	To []string `json:"to"`
}

// Quiet hours, in the panel's time zone.
type Quiet struct {
	On   bool   `json:"on"`
	From string `json:"from"` // 23:00
	To   string `json:"to"`   // 07:00
}

// Config is what Settings › Notifications edits.
type Config struct {
	Rules  map[string]RuleConfig `json:"rules"`
	Quiet  Quiet                 `json:"quiet"`
	Bundle bool                  `json:"bundle"` // alerts within BundleWindow go as one
	Remind bool                  `json:"remind"` // critical alerts again every RemindEvery while they last
}

// Channel is one channel's settings. Secret holds what mustn't be shown again (a
// token, a password, a webhook URL with its key), encrypted at rest by the store's
// Seal.
type Channel struct {
	Kind     string            `json:"kind"`
	Settings map[string]string `json:"settings"`
	Secret   string            `json:"secret,omitempty"`
}

// Device is a browser that gets push.
type Device struct {
	ID       string `json:"id"`
	Name     string `json:"name"` // iPhone, Android, Chrome on Windows
	Detail   string `json:"detail"`
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
	Added    int64  `json:"added"`
	LastSent int64  `json:"lastSent,omitempty"`
}

type storeData struct {
	Config   Config             `json:"config"`
	Channels map[string]Channel `json:"channels"`
	Devices  []Device           `json:"devices"`
	// VAPID is the panel's push key pair, sealed.
	VAPID string `json:"vapid,omitempty"`
	// Browsers are hashes of the browser ids that have signed in, for New sign-in.
	Browsers []string `json:"browsers"`
}

// Store keeps alerts' settings in DOCKLET_STATE/alerts.json.
type Store struct {
	mu   sync.Mutex
	path string
	d    storeData
	// Seal and Open encrypt secrets at rest; nil keeps them as they are (tests).
	Seal, Open func(string) (string, error)
}

// DefaultConfig is a new install's: every rule as Docklet ships it, sending to
// push; quiet hours 23:00 to 07:00, off; bundling and reminders on.
func DefaultConfig() Config {
	c := Config{Rules: map[string]RuleConfig{}, Quiet: Quiet{From: "23:00", To: "07:00"}, Bundle: true, Remind: true}
	for _, r := range Rules {
		c.Rules[r.Key] = RuleConfig{On: r.On, To: []string{"push"}}
	}
	return c
}

// OpenStore loads the store, or starts one with the defaults.
func OpenStore(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, "alerts.json")}
	s.d = storeData{Config: DefaultConfig(), Channels: map[string]Channel{}}
	b, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(b, &s.d); err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.path, err)
	}
	if s.d.Channels == nil {
		s.d.Channels = map[string]Channel{}
	}
	def := DefaultConfig()
	if s.d.Config.Rules == nil {
		s.d.Config.Rules = map[string]RuleConfig{}
	}
	for k, v := range def.Rules { // rules added since the file was written
		if _, ok := s.d.Config.Rules[k]; !ok {
			s.d.Config.Rules[k] = v
		}
	}
	return s, nil
}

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

// Config returns the current settings.
func (s *Store) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.d.Config
	c.Rules = map[string]RuleConfig{}
	for k, v := range s.d.Config.Rules {
		c.Rules[k] = RuleConfig{On: v.On, To: slices.Clone(v.To)}
	}
	return c
}

var clock = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// SetConfig validates and saves the settings. Destinations must be push or a
// channel that's set up.
func (s *Store) SetConfig(c Config) error {
	if c.Quiet.On && (!clock.MatchString(c.Quiet.From) || !clock.MatchString(c.Quiet.To)) {
		return errors.New("quiet hours need two times like 23:00")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rules := map[string]RuleConfig{}
	for _, r := range Rules {
		rc, ok := c.Rules[r.Key]
		if !ok {
			rc = s.d.Config.Rules[r.Key]
		}
		var to []string
		for _, d := range rc.To {
			if _, ch := s.d.Channels[d]; (d == "push" || ch) && !slices.Contains(to, d) {
				to = append(to, d)
			}
		}
		rules[r.Key] = RuleConfig{On: rc.On, To: to}
	}
	c.Rules = rules
	s.d.Config = c
	return s.save()
}

// Channels returns the set-up channels, secrets left out.
func (s *Store) Channels() map[string]Channel {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Channel{}
	for k, v := range s.d.Channels {
		v.Secret = ""
		out[k] = v
	}
	return out
}

// Channel returns one channel with its secret opened.
func (s *Store) Channel(kind string) (Channel, bool, error) {
	s.mu.Lock()
	ch, ok := s.d.Channels[kind]
	s.mu.Unlock()
	if !ok || ch.Secret == "" || s.Open == nil {
		return ch, ok, nil
	}
	sec, err := s.Open(ch.Secret)
	if err != nil {
		return ch, ok, err
	}
	ch.Secret = sec
	return ch, true, nil
}

// SetChannel saves a channel. An empty secret keeps the one there is. A channel
// set up for the first time is added to the rules that send to channels.
func (s *Store) SetChannel(ch Channel) error {
	if ch.Secret != "" && s.Seal != nil {
		sealed, err := s.Seal(ch.Secret)
		if err != nil {
			return err
		}
		ch.Secret = sealed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, had := s.d.Channels[ch.Kind]
	if ch.Secret == "" {
		ch.Secret = old.Secret
	}
	s.d.Channels[ch.Kind] = ch
	if !had {
		for _, r := range Rules {
			rc := s.d.Config.Rules[r.Key]
			if r.Channels && !slices.Contains(rc.To, ch.Kind) {
				rc.To = append(rc.To, ch.Kind)
				s.d.Config.Rules[r.Key] = rc
			}
		}
	}
	return s.save()
}

// RemoveChannel turns a channel off and takes it out of every rule.
func (s *Store) RemoveChannel(kind string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.d.Channels, kind)
	for k, rc := range s.d.Config.Rules {
		rc.To = slices.DeleteFunc(rc.To, func(d string) bool { return d == kind })
		s.d.Config.Rules[k] = rc
	}
	return s.save()
}

// Devices returns the push devices.
func (s *Store) Devices() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.d.Devices)
}

// AddDevice adds a push subscription, replacing one with the same endpoint.
func (s *Store) AddDevice(d Device) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Devices = slices.DeleteFunc(s.d.Devices, func(x Device) bool { return x.Endpoint == d.Endpoint || x.ID == d.ID })
	s.d.Devices = append(s.d.Devices, d)
	return s.save()
}

// RemoveDevice removes a push device by its id or endpoint.
func (s *Store) RemoveDevice(idOrEndpoint string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.Devices = slices.DeleteFunc(s.d.Devices, func(x Device) bool { return x.ID == idOrEndpoint || x.Endpoint == idOrEndpoint })
	return s.save()
}

// TouchDevice records that a device was sent an alert.
func (s *Store) TouchDevice(id string, at int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.d.Devices {
		if s.d.Devices[i].ID == id {
			s.d.Devices[i].LastSent = at
		}
	}
	_ = s.save()
}

// VAPID returns the sealed push key pair, and SetVAPID keeps a new one.
func (s *Store) VAPID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.d.VAPID
}

// SetVAPID keeps the push key pair, sealed with Seal.
func (s *Store) SetVAPID(v string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.d.VAPID = v
	return s.save()
}

// KnowBrowser records a browser id and reports whether it's new, and whether it's
// the first browser ever (the one that set Docklet up, which isn't news).
func (s *Store) KnowBrowser(id string) (isNew, first bool) {
	sum := sha256.Sum256([]byte(id))
	h := hex.EncodeToString(sum[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	if slices.Contains(s.d.Browsers, h) {
		return false, false
	}
	first = len(s.d.Browsers) == 0
	s.d.Browsers = append(s.d.Browsers, h)
	if len(s.d.Browsers) > 200 {
		s.d.Browsers = s.d.Browsers[len(s.d.Browsers)-200:]
	}
	_ = s.save()
	return true, first
}

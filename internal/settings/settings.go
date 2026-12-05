// Package settings holds Settings · General: Docklet's panel-wide preferences.
//
// They're stored in the state file under "settings", so they share its lock and
// atomic writes. A field missing from the file reads as its default, so older state
// files need no migration.
package settings

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata" // validate zone names on images without a zoneinfo folder
	"unicode"
	"unicode/utf8"

	"docklet/internal/state"
)

// Settings are the General page's fields.
type Settings struct {
	// DisplayName names this Docklet in the tab title and on the sign-in page.
	// Empty means the local Docker's name.
	DisplayName string `json:"displayName"`
	// PublicURL is where Docklet can be reached, for M5's agent join commands.
	PublicURL string `json:"publicUrl"`
	// TimeZone is an IANA zone; empty means each browser's own.
	TimeZone string `json:"timeZone"`
	// TimeFormat is "24h" or "12h".
	TimeFormat       string `json:"timeFormat"`
	ShowHidden       bool   `json:"showHidden"`
	OpenInEditor     bool   `json:"openInEditor"`
	ConfirmOverwrite bool   `json:"confirmOverwrite"`
	// MaxEditMB is the largest file the editor opens: one of EditLimits.
	MaxEditMB int `json:"maxEditMB"`
	// DownloadFormat is "zip", "tar.gz" or "tar".
	DownloadFormat string `json:"downloadFormat"`
	CheckUpdates   bool   `json:"checkUpdates"`
}

// EditLimits are the editor limit's choices, in MB.
var EditLimits = []int{1, 5, 20, 50}

// MaxEditCapMB is the largest editor limit the setting allows.
const MaxEditCapMB = 50

// Defaults are the settings of a new install.
func Defaults() Settings {
	return Settings{
		TimeFormat:       "24h",
		OpenInEditor:     true,
		ConfirmOverwrite: true,
		MaxEditMB:        5,
		DownloadFormat:   "zip",
		CheckUpdates:     true,
	}
}

// Error is a field that failed validation.
type Error struct {
	Field  string
	Reason string
}

func (e *Error) Error() string { return e.Field + ": " + e.Reason }

// Clean trims s's text fields and checks every field.
func (s *Settings) Clean() error {
	s.DisplayName = strings.TrimSpace(s.DisplayName)
	s.PublicURL = strings.TrimRight(strings.TrimSpace(s.PublicURL), "/")
	s.TimeZone = strings.TrimSpace(s.TimeZone)

	switch n := utf8.RuneCountInString(s.DisplayName); {
	case !utf8.ValidString(s.DisplayName) || strings.IndexFunc(s.DisplayName, unicode.IsControl) >= 0:
		return &Error{"displayName", "Use letters, numbers, spaces and punctuation only."}
	case n > 64:
		return &Error{"displayName", "Keep the display name to 64 characters."}
	}
	if s.PublicURL != "" {
		u, err := url.Parse(s.PublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return &Error{"publicUrl", "Enter a full address such as https://docklet.example.com."}
		}
		if len(s.PublicURL) > 512 {
			return &Error{"publicUrl", "That address is too long."}
		}
	}
	if s.TimeZone != "" {
		if _, err := time.LoadLocation(s.TimeZone); err != nil || s.TimeZone == "Local" || len(s.TimeZone) > 64 {
			return &Error{"timeZone", fmt.Sprintf("%q isn't a time zone Docklet knows.", s.TimeZone)}
		}
	}
	if s.TimeFormat != "24h" && s.TimeFormat != "12h" {
		return &Error{"timeFormat", `Time format is "24h" or "12h".`}
	}
	ok := false
	for _, n := range EditLimits {
		ok = ok || n == s.MaxEditMB
	}
	if !ok {
		return &Error{"maxEditMB", "The editor limit is 1, 5, 20 or 50 MB."}
	}
	switch s.DownloadFormat {
	case "zip", "tar.gz", "tar":
	default:
		return &Error{"downloadFormat", `Folder downloads are "zip", "tar.gz" or "tar".`}
	}
	return nil
}

// Labels name each field as the General page does, for the activity log.
var Labels = []struct{ Key, Label string }{
	{"displayName", "Display name"},
	{"publicUrl", "Public URL"},
	{"timeZone", "Time zone"},
	{"timeFormat", "Time format"},
	{"showHidden", "Show hidden files"},
	{"openInEditor", "Open text files in the editor"},
	{"confirmOverwrite", "Confirm before overwriting"},
	{"maxEditMB", "Largest file the editor opens"},
	{"downloadFormat", "Folder download format"},
	{"checkUpdates", "Check daily for new releases"},
}

// Changed lists the labels of the fields that differ between a and b, in page order.
func Changed(a, b Settings) []string {
	ma, mb := asMap(a), asMap(b)
	var out []string
	for _, l := range Labels {
		if fmt.Sprint(ma[l.Key]) != fmt.Sprint(mb[l.Key]) {
			out = append(out, l.Label)
		}
	}
	return out
}

func asMap(s Settings) map[string]any {
	b, _ := json.Marshal(s)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

// Decode reads stored settings over the defaults: a missing field keeps its default,
// and an unreadable value is dropped rather than failing the whole page.
func Decode(raw json.RawMessage) Settings {
	s := Defaults()
	if len(raw) == 0 {
		return s
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return s
	}
	for k, v := range fields {
		one, _ := json.Marshal(map[string]json.RawMessage{k: v})
		t := s
		if json.Unmarshal(one, &t) == nil {
			s = t
		}
	}
	// A hand-edited file: put each invalid field back to its default.
	for range Labels {
		e, ok := s.Clean().(*Error)
		if !ok {
			break
		}
		s.reset(e.Field)
	}
	if s.Clean() != nil {
		return Defaults()
	}
	return s
}

// reset puts one field back to its default.
func (s *Settings) reset(field string) {
	d := Defaults()
	switch field {
	case "displayName":
		s.DisplayName = d.DisplayName
	case "publicUrl":
		s.PublicURL = d.PublicURL
	case "timeZone":
		s.TimeZone = d.TimeZone
	case "timeFormat":
		s.TimeFormat = d.TimeFormat
	case "maxEditMB":
		s.MaxEditMB = d.MaxEditMB
	case "downloadFormat":
		s.DownloadFormat = d.DownloadFormat
	}
}

// Store reads and writes the settings in the state file.
type Store struct {
	st *state.Store
}

// NewStore wraps the state store.
func NewStore(st *state.Store) *Store { return &Store{st: st} }

// Get returns the current settings.
func (s *Store) Get() Settings {
	var raw json.RawMessage
	_ = s.st.View(func(st *state.State) { raw = st.Settings })
	return Decode(raw)
}

// Put validates next and saves it whole, returning the labels of the fields that
// changed. Nothing is written when a field is invalid.
func (s *Store) Put(next Settings) ([]string, error) {
	if err := next.Clean(); err != nil {
		return nil, err
	}
	var changed []string
	err := s.st.Update(func(st *state.State) error {
		changed = Changed(Decode(st.Settings), next)
		b, err := json.Marshal(next)
		if err != nil {
			return err
		}
		st.Settings = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

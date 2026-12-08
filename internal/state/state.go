// Package state keeps Docklet's small JSON state file in DOCKLET_STATE.
//
// Writes are atomic (temp file, fsync, rename) and guarded by an flock on a sibling lock
// file, so `docklet reset-2fa` can change the file while the panel runs. Every read checks
// the file's modification time and reloads when another process changed it.
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// FileName is the state file inside the state directory.
const FileName = "docklet.json"

// State is everything Docklet persists besides the activity log.
type State struct {
	Version  int        `json:"version"`
	Secret   string     `json:"secret,omitempty"` // base64; used when DOCKLET_SECRET is unset
	Admin    *Admin     `json:"admin,omitempty"`
	Sessions []*Session `json:"sessions,omitempty"`
	Devices  []*Device  `json:"devices,omitempty"`
	// Settings are Settings · General, read by internal/settings over its defaults.
	Settings json.RawMessage `json:"settings,omitempty"`
	// Hosts are the remote machines that joined, and the local host's name if it was
	// renamed; Joins are the join tokens not yet used. Kept by internal/hosts.
	Hosts     []*Host `json:"hosts,omitempty"`
	Joins     []*Join `json:"joins,omitempty"`
	LocalName string  `json:"localName,omitempty"`
}

// Host is a remote machine whose agent joined.
type Host struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	CredentialHash string    `json:"credentialHash"` // SHA-256 of the agent's credential
	EngineID       string    `json:"engineId"`       // Docker's engine ID, so a machine joins once
	Mounts         []string  `json:"mounts,omitempty"`
	JoinedAt       time.Time `json:"joinedAt"`
	LastSeen       time.Time `json:"lastSeen,omitzero"` // when its link last closed or opened
	Offline        bool      `json:"offline,omitempty"` // reported offline, not yet back
	// The versions it last reported, for the Hosts table while it's away.
	AgentVersion  string `json:"agentVersion,omitempty"`
	DockerVersion string `json:"dockerVersion,omitempty"`
}

// Join is a single-use join token waiting for an agent.
type Join struct {
	ID        string    `json:"id"`
	Hash      string    `json:"hash"` // SHA-256 of the token
	Name      string    `json:"name"`
	Mounts    []string  `json:"mounts,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Device is a browser that skips the 2FA code until ExpiresAt ("Remember this device").
type Device struct {
	ID        string    `json:"id"` // SHA-256 of the cookie token
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Admin is the single admin account.
type Admin struct {
	Email             string    `json:"email"`
	PasswordHash      string    `json:"passwordHash"`
	PasswordChangedAt time.Time `json:"passwordChangedAt"`
	CreatedAt         time.Time `json:"createdAt"`
	Preset            bool      `json:"preset,omitempty"` // created from DOCKLET_PASSWORD
	TOTP              *TOTP     `json:"totp,omitempty"`
	PendingTOTP       *Pending  `json:"pendingTotp,omitempty"`
	Recovery          []Code    `json:"recovery,omitempty"`
	// Reset is set by `docklet reset-password`: the password is cleared until someone
	// enters its code on the sign-in screen and chooses a new one.
	Reset *Reset `json:"reset,omitempty"`
}

// Reset is a pending password reset. Only the code's hash is kept.
type Reset struct {
	CodeHash string    `json:"codeHash"`
	Expires  time.Time `json:"expires"`
}

// TOTP is an enabled authenticator. Secret is encrypted with the state secret.
type TOTP struct {
	Secret   string    `json:"secret"`
	AddedAt  time.Time `json:"addedAt"`
	LastStep int64     `json:"lastStep"` // highest time step used, so a code can't be replayed
}

// Pending is an authenticator being set up but not yet confirmed.
type Pending struct {
	Secret    string    `json:"secret"`
	CreatedAt time.Time `json:"createdAt"`
}

// Code is a hashed one-time recovery code.
type Code struct {
	Hash   string     `json:"hash"`
	UsedAt *time.Time `json:"usedAt,omitempty"`
}

// Session is a signed-in browser.
type Session struct {
	ID        string    `json:"id"` // SHA-256 of the cookie token, never the token itself
	CreatedAt time.Time `json:"createdAt"`
	LastSeen  time.Time `json:"lastSeen"`
	IP        string    `json:"ip"`
	UserAgent string    `json:"userAgent"`
	TwoFactor bool      `json:"twoFactor"`          // passed a 2FA check (code, recovery code or remembered device)
	DeviceID  string    `json:"deviceId,omitempty"` // remembered device this browser holds, if any
}

// Store guards the state file.
type Store struct {
	dir  string
	mu   sync.Mutex
	st   *State
	mod  time.Time
	size int64
}

// Open loads (or creates) the state file in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("state directory %s: %w", dir, err)
	}
	s := &Store{dir: dir}
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

// Dir is the state directory.
func (s *Store) Dir() string { return s.dir }

func (s *Store) path() string { return filepath.Join(s.dir, FileName) }

func (s *Store) lock() (func(), error) {
	f, err := os.OpenFile(filepath.Join(s.dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("state lock: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, fmt.Errorf("state lock: %w", err)
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// load reads the file; a missing file is an empty state.
func (s *Store) load() error {
	b, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		s.st = &State{Version: 1}
		s.mod, s.size = time.Time{}, -1
		return nil
	}
	if err != nil {
		return fmt.Errorf("read state: %w", err)
	}
	st := &State{}
	if err := json.Unmarshal(b, st); err != nil {
		return fmt.Errorf("state file %s is damaged: %w", s.path(), err)
	}
	s.st = st
	if fi, err := os.Stat(s.path()); err == nil {
		s.mod, s.size = fi.ModTime(), fi.Size()
	}
	return nil
}

// refresh reloads when another process changed the file since we last saw it.
func (s *Store) refresh() error {
	fi, err := os.Stat(s.path())
	if errors.Is(err, os.ErrNotExist) {
		if s.size == -1 {
			return nil
		}
		return s.load()
	}
	if err != nil {
		return err
	}
	if fi.ModTime().Equal(s.mod) && fi.Size() == s.size {
		return nil
	}
	return s.load()
}

// View calls fn with the current state. fn must not keep or modify it.
func (s *Store) View(fn func(*State)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.refresh(); err != nil {
		return err
	}
	fn(s.st)
	return nil
}

// Update applies fn and writes the result. If fn returns an error nothing is written
// and the in-memory state is reloaded from disk.
func (s *Store) Update(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if err := s.refresh(); err != nil {
		return err
	}
	if err := fn(s.st); err != nil {
		_ = s.load()
		return err
	}
	return s.write()
}

func (s *Store) write() error {
	b, err := json.MarshalIndent(s.st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".docklet-*.json")
	if err != nil {
		return fmt.Errorf("write state: %w", err)
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return fmt.Errorf("write state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), s.path()); err != nil {
		return fmt.Errorf("write state: %w", err)
	}
	if fi, err := os.Stat(s.path()); err == nil {
		s.mod, s.size = fi.ModTime(), fi.Size()
	}
	return nil
}

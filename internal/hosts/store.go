package hosts

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"docklet/internal/state"
)

// JoinTTL is how long a join token waits for its agent.
const JoinTTL = 30 * time.Minute

// Token and credential prefixes, so a leaked one is recognisable in a log or a scan.
const (
	JoinPrefix       = "djt_"
	CredentialPrefix = "dac_"
)

// Errors from the store.
var (
	ErrJoinInvalid = errors.New("This join token isn't valid. It may have been used already; add the host again for a new one.")
	ErrJoinExpired = errors.New("This join token expired. Add the host again for a new one.")
	ErrNoHost      = errors.New("No such host.")
	ErrCredential  = errors.New("This agent's credential isn't valid. It may have been revoked; add the host again.")
)

// AlreadyHostError refuses a machine that already joined.
type AlreadyHostError struct{ Name string }

func (e *AlreadyHostError) Error() string {
	return "This machine is already a host: " + e.Name + "."
}

// Store keeps host records and join tokens in the state file. Tokens and credentials
// are stored only as their SHA-256.
type Store struct {
	st  *state.Store
	now func() time.Time
}

// NewStore keeps hosts in st.
func NewStore(st *state.Store) *Store { return &Store{st: st, now: time.Now} }

// SetClock replaces the clock, for tests.
func (s *Store) SetClock(now func() time.Time) { s.now = now }

// ValidName checks a host name: letters, digits, dots, dashes and underscores, starting
// with a letter or digit, up to 63 characters.
func ValidName(name string) error {
	if name == "" {
		return errors.New("Give the host a name.")
	}
	if len(name) > 63 {
		return errors.New("Host names are at most 63 characters.")
	}
	for i, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !ok && (i == 0 || !strings.ContainsRune(".-_", r)) {
			return errors.New("Use letters, digits, dots, dashes and underscores, starting with a letter or digit.")
		}
	}
	return nil
}

// CreateJoin makes a join token for a host to be called name, with the mounts chosen.
// The token is returned once; only its hash is kept.
func (s *Store) CreateJoin(name string, mounts []string) (string, state.Join, error) {
	if err := ValidName(name); err != nil {
		return "", state.Join{}, err
	}
	token := JoinPrefix + randomText(22, alnum)
	now := s.now()
	j := &state.Join{ID: randomText(10, lower), Hash: hash(token), Name: name, Mounts: slices.Clone(mounts),
		CreatedAt: now, ExpiresAt: now.Add(JoinTTL)}
	err := s.st.Update(func(st *state.State) error {
		st.Joins = append(live(st.Joins, now), j)
		return nil
	})
	if err != nil {
		return "", state.Join{}, err
	}
	return token, *j, nil
}

// live drops expired joins.
func live(joins []*state.Join, now time.Time) []*state.Join {
	return slices.DeleteFunc(slices.Clone(joins), func(j *state.Join) bool { return !now.Before(j.ExpiresAt) })
}

// Join returns a waiting join by id.
func (s *Store) Join(id string) (state.Join, bool) {
	var out state.Join
	var ok bool
	now := s.now()
	s.st.View(func(st *state.State) {
		for _, j := range st.Joins {
			if j.ID == id && now.Before(j.ExpiresAt) {
				out, ok = *j, true
			}
		}
	})
	return out, ok
}

// CancelJoin invalidates a waiting join; false if there was none.
func (s *Store) CancelJoin(id string) bool {
	found := false
	s.st.Update(func(st *state.State) error {
		st.Joins = slices.DeleteFunc(st.Joins, func(j *state.Join) bool {
			if j.ID == id {
				found = true
			}
			return j.ID == id
		})
		return nil
	})
	return found
}

// Joined is a redeemed join: the new host, its credential (given out this once) and
// the join it came from.
type Joined struct {
	Host       state.Host
	Credential string
	JoinID     string
}

// Redeem uses a join token: it checks and burns the token and creates the host record
// and its credential. A machine whose Docker engine already joined is refused, and
// keeps its token. The host is called name, the --name the agent was started with,
// when that's a valid name; otherwise what the join was made for. A name another
// host has (in the records, or in taken: names in use elsewhere, such as the local
// host's) gets a number added.
func (s *Store) Redeem(token, engineID, name string, taken []string) (Joined, error) {
	var out Joined
	now := s.now()
	err := s.st.Update(func(st *state.State) error {
		sum := hash(token)
		i := slices.IndexFunc(st.Joins, func(j *state.Join) bool {
			return subtle.ConstantTimeCompare([]byte(j.Hash), []byte(sum)) == 1
		})
		if i < 0 {
			return ErrJoinInvalid
		}
		j := st.Joins[i]
		if !now.Before(j.ExpiresAt) {
			st.Joins = slices.Delete(st.Joins, i, i+1)
			return ErrJoinExpired
		}
		if engineID != "" {
			for _, o := range st.Hosts {
				if o.EngineID == engineID {
					return &AlreadyHostError{Name: o.Name}
				}
			}
		}
		st.Joins = slices.Delete(st.Joins, i, i+1)
		if ValidName(name) != nil {
			name = j.Name
		}
		name = uniqueName(name, st, taken)
		id := newHostID(st)
		cred := CredentialPrefix + id + "." + base64.RawURLEncoding.EncodeToString(randomBytes(32))
		rec := &state.Host{ID: id, Name: name, CredentialHash: hash(cred), EngineID: engineID, Mounts: j.Mounts,
			JoinedAt: now, LastSeen: now}
		st.Hosts = append(st.Hosts, rec)
		st.Joins = live(st.Joins, now)
		out = Joined{Host: *rec, Credential: cred, JoinID: j.ID}
		return nil
	})
	if errors.Is(err, ErrJoinExpired) {
		// The expired token was dropped; that change is worth keeping.
		s.st.Update(func(st *state.State) error { st.Joins = live(st.Joins, now); return nil })
	}
	if err != nil {
		return Joined{}, err
	}
	return out, nil
}

// Authenticate finds the host a credential belongs to.
func (s *Store) Authenticate(cred string) (state.Host, error) {
	rest, ok := strings.CutPrefix(cred, CredentialPrefix)
	id, _, ok2 := strings.Cut(rest, ".")
	if !ok || !ok2 {
		return state.Host{}, ErrCredential
	}
	var out state.Host
	found := false
	s.st.View(func(st *state.State) {
		for _, h := range st.Hosts {
			if h.ID == id && subtle.ConstantTimeCompare([]byte(h.CredentialHash), []byte(hash(cred))) == 1 {
				out, found = *h, true
			}
		}
	})
	if !found {
		return state.Host{}, ErrCredential
	}
	return out, nil
}

// Hosts returns the remote host records.
func (s *Store) Hosts() []state.Host {
	var out []state.Host
	s.st.View(func(st *state.State) {
		for _, h := range st.Hosts {
			out = append(out, *h)
		}
	})
	return out
}

// Host returns one record.
func (s *Store) Host(id string) (state.Host, bool) {
	for _, h := range s.Hosts() {
		if h.ID == id {
			return h, true
		}
	}
	return state.Host{}, false
}

// LocalName is the local host's name if it was renamed, else "".
func (s *Store) LocalName() string {
	var n string
	s.st.View(func(st *state.State) { n = st.LocalName })
	return n
}

// Rename names a host; LocalID names the built-in one.
func (s *Store) Rename(id, name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	return s.st.Update(func(st *state.State) error {
		if id == LocalID {
			st.LocalName = name
			return nil
		}
		for _, h := range st.Hosts {
			if h.ID == id {
				h.Name = name
				return nil
			}
		}
		return ErrNoHost
	})
}

// Revoke deletes a host's record, so its credential stops working.
func (s *Store) Revoke(id string) (state.Host, error) {
	var out state.Host
	err := s.st.Update(func(st *state.State) error {
		i := slices.IndexFunc(st.Hosts, func(h *state.Host) bool { return h.ID == id })
		if i < 0 {
			return ErrNoHost
		}
		out = *st.Hosts[i]
		st.Hosts = slices.Delete(st.Hosts, i, i+1)
		return nil
	})
	return out, err
}

// Seen records when a host's link last opened or closed, for "Last seen 3 days ago"
// after a panel restart.
func (s *Store) Seen(id string, at time.Time) {
	s.st.Update(func(st *state.State) error {
		for _, h := range st.Hosts {
			if h.ID == id {
				h.LastSeen = at
			}
		}
		return nil
	})
}

// uniqueName is name, or name-2, name-3… when another host has it.
func uniqueName(name string, st *state.State, taken []string) string {
	inUse := func(n string) bool {
		if slices.ContainsFunc(taken, func(t string) bool { return strings.EqualFold(t, n) }) {
			return true
		}
		return slices.ContainsFunc(st.Hosts, func(h *state.Host) bool { return strings.EqualFold(h.Name, n) })
	}
	try := name
	for i := 2; inUse(try); i++ {
		suffix := fmt.Sprintf("-%d", i)
		try = name[:min(len(name), 63-len(suffix))] + suffix
	}
	return try
}

func newHostID(st *state.State) string {
	for {
		id := randomText(8, lower)
		if id == LocalID || slices.ContainsFunc(st.Hosts, func(h *state.Host) bool { return h.ID == id }) {
			continue
		}
		return id
	}
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

const (
	alnum = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	lower = "abcdefghijklmnopqrstuvwxyz0123456789"
)

// randomText is n characters drawn evenly from alphabet.
func randomText(n int, alphabet string) string {
	out := make([]byte, 0, n)
	limit := 256 - 256%len(alphabet) // reject bytes that would bias the draw
	for len(out) < n {
		for _, b := range randomBytes(n) {
			if int(b) < limit && len(out) < n {
				out = append(out, alphabet[int(b)%len(alphabet)])
			}
		}
	}
	return string(out)
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("hosts: no randomness: %v", err))
	}
	return b
}

// SetOffline records whether a host stands reported offline, so a panel restart
// doesn't report it again.
func (s *Store) SetOffline(id string, offline bool) {
	s.st.Update(func(st *state.State) error {
		for _, h := range st.Hosts {
			if h.ID == id {
				h.Offline = offline
			}
		}
		return nil
	})
}

// SetVersions records the agent and Docker versions a host reported, if they changed.
func (s *Store) SetVersions(id, agentVersion, dockerVersion string) {
	if rec, ok := s.Host(id); !ok || (rec.AgentVersion == agentVersion && rec.DockerVersion == dockerVersion) {
		return
	}
	s.st.Update(func(st *state.State) error {
		for _, h := range st.Hosts {
			if h.ID == id {
				h.AgentVersion, h.DockerVersion = agentVersion, dockerVersion
			}
		}
		return nil
	})
}

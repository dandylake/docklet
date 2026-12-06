package hosts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"docklet/internal/state"
)

func newStore(t *testing.T) (*Store, *time.Time, string) {
	t.Helper()
	dir := t.TempDir()
	st, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	s := NewStore(st)
	s.SetClock(func() time.Time { return now })
	return s, &now, dir
}

func stateFile(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, state.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestJoinTokensAreSingleUse(t *testing.T) {
	s, _, dir := newStore(t)
	token, j, err := s.CreateJoin("nas-02", []string{"docker.sock", "srv"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, "djt_") || len(token) != 4+22 {
		t.Fatalf("token %q", token)
	}
	if strings.Contains(stateFile(t, dir), token) {
		t.Fatal("the state file holds the token itself")
	}
	got, err := s.Redeem(token, "ENGINE-2", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Host.Name != "nas-02" || got.JoinID != j.ID || len(got.Host.Mounts) != 2 {
		t.Fatalf("joined %+v", got)
	}
	if _, err := s.Redeem(token, "ENGINE-3", "", nil); !errors.Is(err, ErrJoinInvalid) {
		t.Fatalf("second use: %v", err)
	}
	if _, err := s.Redeem("djt_wrongwrongwrongwrongwr", "ENGINE-3", "", nil); !errors.Is(err, ErrJoinInvalid) {
		t.Fatalf("wrong token: %v", err)
	}
}

func TestJoinTokensExpireAfter30Minutes(t *testing.T) {
	s, now, _ := newStore(t)
	token, j, _ := s.CreateJoin("nas-02", nil)
	*now = now.Add(29*time.Minute + 59*time.Second)
	if _, ok := s.Join(j.ID); !ok {
		t.Fatal("expired early")
	}
	*now = now.Add(time.Second)
	if _, ok := s.Join(j.ID); ok {
		t.Fatal("still waiting at 30 minutes")
	}
	if _, err := s.Redeem(token, "E", "", nil); !errors.Is(err, ErrJoinExpired) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Redeem(token, "E", "", nil); !errors.Is(err, ErrJoinInvalid) {
		t.Fatalf("an expired token should be gone after it's tried: %v", err)
	}
}

func TestCancelledJoinIsInvalid(t *testing.T) {
	s, _, _ := newStore(t)
	token, j, _ := s.CreateJoin("nas-02", nil)
	if !s.CancelJoin(j.ID) {
		t.Fatal("cancel found nothing")
	}
	if _, err := s.Redeem(token, "E", "", nil); !errors.Is(err, ErrJoinInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestSameEngineJoinsOnce(t *testing.T) {
	s, _, _ := newStore(t)
	t1, _, _ := s.CreateJoin("nas-02", nil)
	if _, err := s.Redeem(t1, "ENGINE-2", "", nil); err != nil {
		t.Fatal(err)
	}
	t2, _, _ := s.CreateJoin("nas-02b", nil)
	_, err := s.Redeem(t2, "ENGINE-2", "", nil)
	var ah *AlreadyHostError
	if !errors.As(err, &ah) || ah.Name != "nas-02" {
		t.Fatalf("err = %v", err)
	}
	if err.Error() != "This machine is already a host: nas-02." {
		t.Fatalf("message %q", err)
	}
	if _, err := s.Redeem(t2, "ENGINE-3", "", nil); err != nil {
		t.Fatalf("a refused machine burnt the token: %v", err)
	}
}

func TestCredentialsAreHashedAndCheck(t *testing.T) {
	s, _, dir := newStore(t)
	token, _, _ := s.CreateJoin("nas-02", nil)
	j, _ := s.Redeem(token, "E2", "", nil)
	if !strings.HasPrefix(j.Credential, "dac_"+j.Host.ID+".") {
		t.Fatalf("credential %q", j.Credential)
	}
	if strings.Contains(stateFile(t, dir), j.Credential) || strings.Contains(stateFile(t, dir), strings.SplitN(j.Credential, ".", 2)[1]) {
		t.Fatal("the state file holds the credential")
	}
	h, err := s.Authenticate(j.Credential)
	if err != nil || h.ID != j.Host.ID {
		t.Fatalf("authenticate: %+v %v", h, err)
	}
	for _, bad := range []string{"", "dac_", j.Credential + "x", "dac_" + j.Host.ID + ".AAAA", strings.Replace(j.Credential, j.Host.ID, "local", 1)} {
		if _, err := s.Authenticate(bad); !errors.Is(err, ErrCredential) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
}

func TestRevokeRemovesEverything(t *testing.T) {
	s, _, dir := newStore(t)
	token, _, _ := s.CreateJoin("nas-02", nil)
	j, _ := s.Redeem(token, "E2", "", nil)
	if _, err := s.Revoke(j.Host.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Authenticate(j.Credential); !errors.Is(err, ErrCredential) {
		t.Fatalf("credential still works: %v", err)
	}
	if len(s.Hosts()) != 0 || strings.Contains(stateFile(t, dir), j.Host.ID) {
		t.Fatal("the record is still there")
	}
	// The machine can join again.
	t2, _, _ := s.CreateJoin("nas-02", nil)
	if _, err := s.Redeem(t2, "E2", "", nil); err != nil {
		t.Fatal(err)
	}
}

func TestRenameAndNames(t *testing.T) {
	s, _, _ := newStore(t)
	if err := s.Rename(LocalID, "homelab-01"); err != nil || s.LocalName() != "homelab-01" {
		t.Fatalf("local rename: %v", err)
	}
	if err := s.Rename("nope1234", "x"); !errors.Is(err, ErrNoHost) {
		t.Fatalf("err = %v", err)
	}
	for _, bad := range []string{"", "-x", "a b", "ä", strings.Repeat("a", 64)} {
		if ValidName(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	for _, good := range []string{"nas-02", "pi.garage", "a", "Box_1"} {
		if err := ValidName(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

func TestRegistryTellsWatchers(t *testing.T) {
	r := NewRegistry()
	var got []string
	cancel := r.Watch(func(c Change) { got = append(got, c.Kind+" "+c.Host.Name) })
	r.Add(&Host{ID: "a", Name: "nas"})
	r.Rename("a", "nas-02")
	r.Changed("a")
	r.Remove("a")
	r.Remove("a")
	cancel()
	r.Add(&Host{ID: "b", Name: "after"})
	want := "added nas,renamed nas-02,status nas-02,removed nas-02"
	if strings.Join(got, ",") != want {
		t.Fatalf("got %v", got)
	}
}

func TestTheAgentsNameWinsAndStaysUnique(t *testing.T) {
	s, _, _ := newStore(t)
	t1, _, _ := s.CreateJoin("typed", nil)
	j1, _ := s.Redeem(t1, "E1", "nas-02", nil)
	t2, _, _ := s.CreateJoin("typed", nil)
	j2, _ := s.Redeem(t2, "E2", "NAS-02", nil)
	t3, _, _ := s.CreateJoin("typed", nil)
	j3, _ := s.Redeem(t3, "E3", "bad name!", []string{"typed"})
	if j1.Host.Name != "nas-02" || j2.Host.Name != "NAS-02-2" || j3.Host.Name != "typed-2" {
		t.Fatalf("names %q %q %q", j1.Host.Name, j2.Host.Name, j3.Host.Name)
	}
}

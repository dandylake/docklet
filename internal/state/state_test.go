package state

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdatePersistsAndRollsBack(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(func(st *State) error { st.Admin = &Admin{Email: "a@b.co"}; return nil }); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if err := s.Update(func(st *State) error { st.Admin.Email = "x@y.z"; return boom }); err != boom {
		t.Fatalf("got %v", err)
	}
	s.View(func(st *State) {
		if st.Admin.Email != "a@b.co" {
			t.Fatalf("failed update leaked: %q", st.Admin.Email)
		}
	})
	fi, err := os.Stat(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode %v, want 0600", fi.Mode().Perm())
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s2.View(func(st *State) {
		if st.Admin == nil || st.Admin.Email != "a@b.co" {
			t.Fatal("not persisted")
		}
	})
}

func TestSeesChangesFromAnotherProcess(t *testing.T) {
	dir := t.TempDir()
	panel, _ := Open(dir)
	panel.Update(func(st *State) error {
		st.Admin = &Admin{Email: "a@b.co", TOTP: &TOTP{Secret: "x"}}
		return nil
	})
	// Simulate `docklet reset-2fa` running in another process with its own Store.
	time.Sleep(10 * time.Millisecond) // make sure mtime moves on coarse filesystems
	cli, _ := Open(dir)
	if err := cli.Update(func(st *State) error { st.Admin.TOTP = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	panel.View(func(st *State) {
		if st.Admin.TOTP != nil {
			t.Fatal("panel did not reload the file changed by the CLI")
		}
	})
}

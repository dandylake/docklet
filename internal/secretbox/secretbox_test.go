package secretbox

import (
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	k, err := New([]byte("a master secret of decent length"))
	if err != nil {
		t.Fatal(err)
	}
	sealed := k.Seal("totp", []byte("JBSWY3DPEHPK3PXP"))
	if strings.Contains(sealed, "JBSW") {
		t.Fatal("plaintext visible in sealed value")
	}
	pt, err := k.Open("totp", sealed)
	if err != nil || string(pt) != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("got %q %v", pt, err)
	}
	if _, err := k.Open("other", sealed); err == nil {
		t.Fatal("opened with the wrong purpose")
	}
	k2, _ := New([]byte("a different master secret here!!"))
	if _, err := k2.Open("totp", sealed); err != ErrOpen {
		t.Fatalf("opened with the wrong key: %v", err)
	}
}

func TestSign(t *testing.T) {
	k, _ := New([]byte("a master secret of decent length"))
	tag := k.Sign("hello")
	if !k.Verify("hello", tag) || k.Verify("hellO", tag) || k.Verify("hello", tag+"x") {
		t.Fatal("verify mismatch")
	}
}

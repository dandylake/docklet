package auth

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B, SHA-1 vectors (8 digits there; we use the low 6).
func TestTOTPVectors(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	for _, v := range []struct {
		unix int64
		want string
	}{{59, "287082"}, {1111111109, "081804"}, {1234567890, "005924"}, {2000000000, "279037"}} {
		got, err := totpCode(secret, v.unix/30)
		if err != nil || got != v.want {
			t.Fatalf("t=%d: got %s %v, want %s", v.unix, got, err, v.want)
		}
	}
}

func TestTOTPWindowAndReplay(t *testing.T) {
	secret := newTOTPSecret()
	now := time.Unix(1_800_000_000, 0)
	prev, _ := totpCode(secret, now.Unix()/30-1)
	step, ok := totpVerify(secret, prev, now, 0)
	if !ok {
		t.Fatal("previous step should be accepted")
	}
	if _, ok := totpVerify(secret, prev, now, step); ok {
		t.Fatal("replayed code accepted")
	}
	old, _ := totpCode(secret, now.Unix()/30-3)
	if _, ok := totpVerify(secret, old, now, 0); ok {
		t.Fatal("code from 90 s ago accepted")
	}
}

func TestPasswordHash(t *testing.T) {
	UseFastHashingForTests()
	h := HashPassword("correct-horse-battery")
	if !strings.HasPrefix(h, "$argon2id$v=19$") {
		t.Fatalf("not an argon2id PHC string: %s", h)
	}
	if !CheckPassword(h, "correct-horse-battery") || CheckPassword(h, "correct-horse-batterY") {
		t.Fatal("check mismatch")
	}
	if CheckPassword("$2a$10$bcrypt", "x") {
		t.Fatal("accepted foreign hash")
	}
}

func TestCodes(t *testing.T) {
	c := newCode()
	if len(c) != 9 || c[4] != '-' {
		t.Fatalf("bad code %q", c)
	}
	if !codesEqual(strings.ToLower(strings.ReplaceAll(c, "-", " ")), c) {
		t.Fatal("normalisation failed")
	}
}

func TestThrottle(t *testing.T) {
	now := time.Unix(0, 0)
	th := NewThrottle(func() time.Time { return now })
	ip := netip.MustParseAddr("192.0.2.1")
	for i := 1; i <= 4; i++ {
		th.Fail(ip)
		if v := th.Check(ip); v.Wait != 0 {
			t.Fatalf("waiting after %d failures", i)
		}
	}
	th.Fail(ip) // 5th
	if v := th.Check(ip); v.Wait != time.Second || v.Locked {
		t.Fatalf("after 5: %+v", v)
	}
	now = now.Add(time.Second)
	th.Fail(ip) // 6th → 2 s
	if v := th.Check(ip); v.Wait != 2*time.Second {
		t.Fatalf("after 6: %+v", v)
	}
	for i := 7; i <= 9; i++ {
		now = now.Add(time.Minute)
		th.Fail(ip)
	}
	now = now.Add(time.Minute)
	if rem, locked := th.Fail(ip); !locked || rem != 0 {
		t.Fatalf("10th failure should lock, got %d %v", rem, locked)
	}
	if v := th.Check(ip); !v.Locked || v.Wait != LockFor {
		t.Fatalf("lock: %+v", v)
	}
	now = now.Add(LockFor)
	if v := th.Check(ip); v.Wait != 0 {
		t.Fatalf("still locked after %v: %+v", LockFor, v)
	}
	// Failures are forgotten after a quiet period.
	th.Fail(ip)
	now = now.Add(LockFor + time.Second)
	th.Fail(ip)
	th.Fail(ip)
	th.Fail(ip)
	th.Fail(ip)
	if v := th.Check(ip); v.Wait != 0 {
		t.Fatal("old failure still counted")
	}
}

func TestUserAgent(t *testing.T) {
	d := parseUserAgent("Mozilla/5.0 (Macintosh; Intel Mac OS X 14.1; rv:133.0) Gecko/20100101 Firefox/133.0")
	if d.Browser != "Firefox 133" || d.OS != "macOS" {
		t.Fatalf("%+v", d)
	}
	d = parseUserAgent("Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1")
	if d.Browser != "Safari" || d.OS != "iPhone" || d.Kind != "phone" {
		t.Fatalf("%+v", d)
	}
}

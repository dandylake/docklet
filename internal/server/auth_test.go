package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"docklet/internal/activity"
	"docklet/internal/auth"
	"docklet/internal/config"
	"docklet/internal/hosts"
	"docklet/internal/settings"
	"docklet/internal/state"
	"docklet/internal/stream"
)

func init() { auth.UseFastHashingForTests() }

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type harness struct {
	t     *testing.T
	ts    *httptest.Server
	svc   *auth.Service
	store *state.Store
	clock *clock
	dir   string
	cli   *stubCLI // fullHarness: the local agent's docker
	hub   *stream.Hub
	srv   *Server         // fullHarness
	reg   *hosts.Registry // fullHarness
	hs    *hosts.Store    // fullHarness
	ctx   context.Context // fullHarness: ends with the test
	log   *slog.Logger    // fullHarness
	act   *activity.Log   // fullHarness
}

func newHarness(t *testing.T, proxies string) *harness {
	t.Helper()
	return newHarnessEnv(t, map[string]string{"DOCKLET_TRUSTED_PROXIES": proxies})
}

// newHarnessEnv is newHarness with more environment variables.
func newHarnessEnv(t *testing.T, env map[string]string) *harness {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Load(func(k string) string {
		if k == "DOCKLET_STATE" {
			return dir
		}
		return env[k]
	})
	if err != nil {
		t.Fatal(err)
	}
	store, err := state.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc, err := auth.New(auth.Options{Store: store, Activity: activity.Open(dir), Log: log, Now: clk.Now})
	if err != nil {
		t.Fatal(err)
	}
	ui := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}
	hub := stream.New(stream.Options{Log: log, Router: func(string) (stream.RunFunc, error) {
		return func(ctx context.Context, emit stream.Emit) { <-ctx.Done() }, nil
	}})
	t.Cleanup(hub.Close)
	srv := New(Options{Config: cfg, Log: log, UI: ui, Auth: svc, Hub: hub, Activity: activity.Open(dir), Settings: settings.NewStore(store),
		HostLabel: func() string { return "homelab-01" }})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &harness{t: t, ts: ts, svc: svc, store: store, clock: clk, dir: dir}
}

// browser keeps cookies by name and ignores Secure, so tests can inspect flags directly.
type browser struct {
	h       *harness
	cookies map[string]*http.Cookie
	headers map[string]string
}

func (h *harness) browser(headers ...string) *browser {
	b := &browser{h: h, cookies: map[string]*http.Cookie{}, headers: map[string]string{}}
	for i := 0; i+1 < len(headers); i += 2 {
		b.headers[headers[i]] = headers[i+1]
	}
	return b
}

type resp struct {
	status int
	body   map[string]any
	header http.Header
	set    map[string]*http.Cookie
}

func (r resp) str(k string) string { s, _ := r.body[k].(string); return s }

func (b *browser) do(method, path string, body any) resp {
	b.h.t.Helper()
	var rd io.Reader
	if body != nil {
		j, _ := json.Marshal(body)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, b.h.ts.URL+path, rd)
	req.Header.Set("X-Docklet", "1")
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) Chrome/131.0 Safari/537.36")
	for k, v := range b.headers {
		req.Header.Set(k, v)
	}
	for _, c := range b.cookies {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		b.h.t.Fatal(err)
	}
	defer res.Body.Close()
	out := resp{status: res.StatusCode, header: res.Header, set: map[string]*http.Cookie{}, body: map[string]any{}}
	raw, _ := io.ReadAll(res.Body)
	_ = json.Unmarshal(raw, &out.body)
	for _, c := range res.Cookies() {
		out.set[c.Name] = c
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c
		}
	}
	return out
}

func (h *harness) setupCode() string {
	code, _, ok := h.svc.SetupCode()
	if !ok {
		h.t.Fatal("no setup code")
	}
	return code
}

const (
	email    = "admin@example.com"
	password = "correct-horse-battery"
)

// claim runs setup and returns the signed-in browser.
func (h *harness) claim() *browser {
	h.t.Helper()
	b := h.browser()
	if r := b.do("POST", "/api/setup", map[string]string{"code": h.setupCode(), "email": email, "password": password}); r.status != 200 {
		h.t.Fatalf("setup: %d %v", r.status, r.body)
	}
	return b
}

func totpNow(t *testing.T, key string, now time.Time) string {
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ReplaceAll(key, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(now.Unix()/30))
	m := hmac.New(sha1.New, secret)
	m.Write(msg[:])
	sum := m.Sum(nil)
	off := sum[19] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[off:off+4])&0x7fffffff)%1_000_000)
}

// enable2FA turns 2FA on for b and returns the key and recovery codes.
func (h *harness) enable2FA(b *browser) (string, []string) {
	h.t.Helper()
	r := b.do("POST", "/api/2fa/setup", nil)
	if r.status != 200 || !strings.HasPrefix(r.str("qr"), "<svg") {
		h.t.Fatalf("2fa setup: %d %v", r.status, r.body)
	}
	key := r.str("key")
	r = b.do("POST", "/api/2fa/setup/confirm", map[string]string{"code": totpNow(h.t, key, h.clock.Now())})
	if r.status != 200 {
		h.t.Fatalf("2fa confirm: %d %v", r.status, r.body)
	}
	var codes []string
	for _, c := range r.body["codes"].([]any) {
		codes = append(codes, c.(string))
	}
	if len(codes) != 10 {
		h.t.Fatalf("want 10 recovery codes, got %d", len(codes))
	}
	return key, codes
}

func TestXDockletHeaderRequired(t *testing.T) {
	h := newHarness(t, "")
	req, _ := http.NewRequest("POST", h.ts.URL+"/api/login", strings.NewReader(`{}`))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("got %d, want 403", res.StatusCode)
	}
}

func TestSetupCode(t *testing.T) {
	h := newHarness(t, "")
	b := h.browser()
	if r := b.do("GET", "/api/session", nil); r.body["needsSetup"] != true {
		t.Fatalf("session before setup: %v", r.body)
	}
	if r := b.do("POST", "/api/setup", map[string]string{"code": "AAAA-BBBB"}); r.status != 401 || r.str("code") != "wrong_setup_code" {
		t.Fatalf("wrong code: %d %v", r.status, r.body)
	}
	code := h.setupCode()
	if r := b.do("POST", "/api/setup", map[string]string{"code": strings.ToLower(code)}); r.status != 200 {
		t.Fatalf("right code (any case): %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/setup", map[string]string{"code": code, "email": email, "password": "short"}); r.status != 400 {
		t.Fatalf("short password: %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/setup", map[string]string{"code": code, "email": "not-an-email", "password": password}); r.status != 400 {
		t.Fatalf("bad email: %d %v", r.status, r.body)
	}
	r := b.do("POST", "/api/setup", map[string]string{"code": code, "email": "Admin@Example.com", "password": password})
	if r.status != 200 {
		t.Fatalf("complete: %d %v", r.status, r.body)
	}
	c := r.set["docklet_session"]
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Secure {
		t.Fatalf("session cookie flags: %+v", c)
	}
	if r := b.do("GET", "/api/session", nil); r.body["authenticated"] != true || r.str("email") != email {
		t.Fatalf("after setup: %v", r.body)
	}
	// The code is single-use.
	other := h.browser()
	if r := other.do("POST", "/api/setup", map[string]string{"code": code}); r.status != 409 {
		t.Fatalf("reuse after setup: %d %v", r.status, r.body)
	}
	if _, _, ok := h.svc.SetupCode(); ok {
		t.Fatal("setup code still set after setup")
	}
}

func TestSetupCodeExpires(t *testing.T) {
	h := newHarness(t, "")
	code := h.setupCode()
	h.clock.Add(auth.SetupCodeTTL + time.Second)
	if r := h.browser().do("POST", "/api/setup", map[string]string{"code": code}); r.status != 410 {
		t.Fatalf("expired code: %d %v", r.status, r.body)
	}
}

func TestSetupCodeGuessingIsThrottled(t *testing.T) {
	h := newHarness(t, "")
	b := h.browser()
	for i := 0; i < auth.FreeAttempts; i++ {
		b.do("POST", "/api/setup", map[string]string{"code": "WRNG-CODE"})
	}
	r := b.do("POST", "/api/setup", map[string]string{"code": h.setupCode()})
	if r.status != 429 || r.header.Get("Retry-After") != "1" {
		t.Fatalf("want 429 with Retry-After after %d wrong codes, got %d %v", auth.FreeAttempts, r.status, r.body)
	}
}

func TestLoginBackoffAndLockout(t *testing.T) {
	h := newHarness(t, "")
	h.claim()
	b := h.browser()
	wrong := map[string]string{"email": email, "password": "wrong-password-123"}
	right := map[string]string{"email": email, "password": password}

	for i := 1; i <= 4; i++ {
		if r := b.do("POST", "/api/login", wrong); r.status != 401 {
			t.Fatalf("attempt %d: %d", i, r.status)
		}
	}
	r := b.do("POST", "/api/login", wrong) // 5th
	if r.status != 401 || !strings.Contains(r.str("error"), "5 more attempts") {
		t.Fatalf("5th: %d %v", r.status, r.body)
	}
	// Now each attempt waits, even with the right password.
	if r := b.do("POST", "/api/login", right); r.status != 429 || r.str("code") != "slow_down" {
		t.Fatalf("during backoff: %d %v", r.status, r.body)
	}
	for i := 6; i <= 9; i++ {
		h.clock.Add(time.Minute)
		if r := b.do("POST", "/api/login", wrong); r.status != 401 {
			t.Fatalf("attempt %d: %d %v", i, r.status, r.body)
		}
	}
	h.clock.Add(time.Minute)
	if r := b.do("POST", "/api/login", wrong); r.status != 429 || r.str("code") != "locked" {
		t.Fatalf("10th: %d %v", r.status, r.body)
	}
	h.clock.Add(14 * time.Minute)
	if r := b.do("POST", "/api/login", right); r.status != 429 || r.str("code") != "locked" {
		t.Fatalf("right password while locked: %d %v", r.status, r.body)
	}
	h.clock.Add(time.Minute + time.Second)
	if r := b.do("POST", "/api/login", right); r.status != 200 || r.str("status") != "ok" {
		t.Fatalf("after lock: %d %v", r.status, r.body)
	}
	// Failures and the lock reached the activity log.
	locked := activity.Open(h.dir).Recent(50, func(e activity.Entry) bool { return e.Result == "locked" })
	if len(locked) != 1 || locked[0].IP != "127.0.0.1" {
		t.Fatalf("activity log lockout entries: %+v", locked)
	}
}

func TestProxyHeadersIgnoredFromUntrustedPeers(t *testing.T) {
	h := newHarness(t, "") // nothing trusted
	h.claim()
	for i := 0; i < auth.FreeAttempts; i++ {
		// Rotating X-Forwarded-For must not give an attacker fresh attempts.
		b := h.browser("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i), "X-Forwarded-Proto", "https")
		b.do("POST", "/api/login", map[string]string{"email": email, "password": "nope-nope-nope"})
	}
	b := h.browser("X-Forwarded-For", "198.51.100.200", "X-Forwarded-Proto", "https")
	if r := b.do("POST", "/api/login", map[string]string{"email": email, "password": password}); r.status != 429 {
		t.Fatalf("spoofed X-Forwarded-For escaped the throttle: %d", r.status)
	}
	h.clock.Add(time.Hour)
	r := b.do("POST", "/api/login", map[string]string{"email": email, "password": password})
	if r.status != 200 || r.set["docklet_session"].Secure {
		t.Fatalf("untrusted X-Forwarded-Proto made the cookie Secure: %d %+v", r.status, r.set["docklet_session"])
	}
}

func TestProxyHeadersFromTrustedProxy(t *testing.T) {
	h := newHarness(t, "127.0.0.1/32")
	h.claim()
	attacker := h.browser("X-Forwarded-For", "203.0.113.66")
	for i := 0; i < auth.LockAttempts; i++ {
		h.clock.Add(time.Minute)
		attacker.do("POST", "/api/login", map[string]string{"email": email, "password": "nope-nope-nope"})
	}
	if r := attacker.do("POST", "/api/login", map[string]string{"email": email, "password": password}); r.str("code") != "locked" {
		t.Fatalf("attacker not locked: %v", r.body)
	}
	// The lock applies to the forwarded client IP, not the proxy, so others still sign in.
	user := h.browser("X-Forwarded-For", "198.51.100.7", "X-Forwarded-Proto", "https")
	r := user.do("POST", "/api/login", map[string]string{"email": email, "password": password})
	if r.status != 200 {
		t.Fatalf("user behind the same proxy blocked: %d %v", r.status, r.body)
	}
	if c := r.set["docklet_session"]; c == nil || !c.Secure {
		t.Fatalf("trusted X-Forwarded-Proto https should set Secure: %+v", c)
	}
	if r.header.Get("Strict-Transport-Security") == "" {
		t.Fatal("missing HSTS over HTTPS")
	}
}

func TestSessionListShowsForwardedIP(t *testing.T) {
	h := newHarness(t, "127.0.0.1/32")
	h.claim()
	b := h.browser("X-Forwarded-For", "198.51.100.7")
	b.do("POST", "/api/login", map[string]string{"email": email, "password": password})
	req, _ := http.NewRequest("GET", h.ts.URL+"/api/sessions", nil)
	req.Header.Set("X-Forwarded-For", "198.51.100.7")
	for _, c := range b.cookies {
		req.AddCookie(c)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var list []auth.SessionView
	json.NewDecoder(res.Body).Decode(&list)
	if len(list) != 2 || !list[0].Current || list[0].IP != "198.51.100.7" || list[0].Browser != "Chrome 131" {
		t.Fatalf("sessions: %+v", list)
	}
}

func TestTwoFactor(t *testing.T) {
	h := newHarness(t, "")
	owner := h.claim()
	other := h.browser()
	other.do("POST", "/api/login", map[string]string{"email": email, "password": password})

	key, codes := h.enable2FA(owner)
	// Turning 2FA on signs out other sessions but keeps this one.
	if r := other.do("GET", "/api/session", nil); r.body["authenticated"] != false {
		t.Fatal("other session survived enabling 2FA")
	}
	if r := owner.do("GET", "/api/session", nil); r.body["authenticated"] != true {
		t.Fatal("own session ended when enabling 2FA")
	}
	// The secret is encrypted at rest.
	raw, _ := os.ReadFile(filepath.Join(h.dir, state.FileName))
	if bytes.Contains(raw, []byte(strings.ReplaceAll(key, " ", ""))) {
		t.Fatal("TOTP secret stored in plain text")
	}
	for _, c := range codes {
		if bytes.Contains(raw, []byte(c)) {
			t.Fatal("recovery code stored in plain text")
		}
	}

	b := h.browser()
	r := b.do("POST", "/api/login", map[string]string{"email": email, "password": password})
	if r.str("status") != "2fa" || r.set["docklet_session"] != nil || r.set["docklet_pending"] == nil {
		t.Fatalf("login with 2FA on: %v %v", r.body, r.set)
	}
	if r := b.do("GET", "/api/session", nil); r.body["authenticated"] != false {
		t.Fatal("signed in before the 2FA code")
	}
	if r := b.do("POST", "/api/2fa/verify", map[string]any{"code": "000000"}); r.status != 401 {
		t.Fatalf("wrong code: %d", r.status)
	}
	h.clock.Add(30 * time.Second) // a fresh step; the enrolment code can't be reused
	code := totpNow(t, key, h.clock.Now())
	if r := b.do("POST", "/api/2fa/verify", map[string]any{"code": code, "remember": true}); r.status != 200 {
		t.Fatalf("right code: %d %v", r.status, r.body)
	}
	if b.cookies["docklet_device"] == nil {
		t.Fatal("remember device cookie not set")
	}

	// Replaying the same code in another browser fails.
	c := h.browser()
	c.do("POST", "/api/login", map[string]string{"email": email, "password": password})
	if r := c.do("POST", "/api/2fa/verify", map[string]any{"code": code}); r.status != 401 {
		t.Fatalf("replayed code accepted: %d", r.status)
	}
	// A recovery code works once.
	if r := c.do("POST", "/api/2fa/verify", map[string]any{"recoveryCode": strings.ToLower(codes[0])}); r.status != 200 || r.body["recoveryLeft"] != float64(9) {
		t.Fatalf("recovery code: %d %v", r.status, r.body)
	}
	d := h.browser()
	d.do("POST", "/api/login", map[string]string{"email": email, "password": password})
	if r := d.do("POST", "/api/2fa/verify", map[string]any{"recoveryCode": codes[0]}); r.status != 401 {
		t.Fatalf("used recovery code accepted again: %d", r.status)
	}

	// The remembered device skips the code step.
	b.do("POST", "/api/logout", nil)
	if r := b.do("POST", "/api/login", map[string]string{"email": email, "password": password}); r.str("status") != "ok" {
		t.Fatalf("remembered device still asked for a code: %v", r.body)
	}

	// The pending step expires.
	e := h.browser()
	e.do("POST", "/api/login", map[string]string{"email": email, "password": password})
	h.clock.Add(auth.PendingFor + time.Second)
	if r := e.do("POST", "/api/2fa/verify", map[string]any{"code": totpNow(t, key, h.clock.Now())}); r.str("code") != "pending_expired" {
		t.Fatalf("pending after expiry: %v", r.body)
	}

	// Turning 2FA off needs the password and forgets remembered devices.
	if r := b.do("POST", "/api/2fa/disable", map[string]string{"password": "wrong-password!"}); r.status != 401 {
		t.Fatalf("disable with wrong password: %d", r.status)
	}
	if r := b.do("POST", "/api/2fa/disable", map[string]string{"password": password}); r.status != 204 {
		t.Fatalf("disable: %d %v", r.status, r.body)
	}
	if h.svc.Status().TwoFactor {
		t.Fatal("2FA still on")
	}
}

func TestRegenerateRecoveryNeedsPassword(t *testing.T) {
	h := newHarness(t, "")
	b := h.claim()
	_, old := h.enable2FA(b)
	if r := b.do("POST", "/api/2fa/recovery", map[string]string{"password": "nope-nope-nope"}); r.status != 401 {
		t.Fatalf("wrong password: %d", r.status)
	}
	r := b.do("POST", "/api/2fa/recovery", map[string]string{"password": password})
	if r.status != 200 || len(r.body["codes"].([]any)) != 10 {
		t.Fatalf("regenerate: %d %v", r.status, r.body)
	}
	c := h.browser()
	c.do("POST", "/api/login", map[string]string{"email": email, "password": password})
	if r := c.do("POST", "/api/2fa/verify", map[string]any{"recoveryCode": old[1]}); r.status != 401 {
		t.Fatal("old recovery code still works")
	}
}

func TestReset2FA(t *testing.T) {
	h := newHarness(t, "")
	h.enable2FA(h.claim())
	// What `docker exec docklet docklet reset-2fa` does, from another process's view.
	cli, _ := state.Open(h.dir)
	if changed, err := auth.Reset2FA(cli, activity.Open(h.dir)); err != nil || !changed {
		t.Fatalf("reset: %v %v", changed, err)
	}
	if r := h.browser().do("POST", "/api/login", map[string]string{"email": email, "password": password}); r.str("status") != "ok" {
		t.Fatalf("still asks for 2FA after reset: %v", r.body)
	}
	entries := activity.Open(h.dir).Recent(10, func(e activity.Entry) bool { return e.Who == "system" })
	if len(entries) != 1 || !strings.Contains(entries[0].Detail, "reset-2fa") {
		t.Fatalf("reset not in activity log: %+v", entries)
	}
}

func TestResetPassword(t *testing.T) {
	h := newHarness(t, "")
	a := h.claim()
	key, _ := h.enable2FA(a)
	// What `docker exec docklet docklet reset-password` does, from another process's view.
	cli, _ := state.Open(h.dir)
	code, _, twoFactor, err := auth.ResetPassword(cli, activity.Open(h.dir), h.clock.Now())
	if err != nil || !twoFactor {
		t.Fatalf("reset: %v %v", twoFactor, err)
	}
	if r := a.do("GET", "/api/session", nil); r.body["authenticated"] != false || r.body["passwordReset"] != true {
		t.Fatalf("session after reset: %v", r.body)
	}
	b := h.browser()
	if r := b.do("POST", "/api/login", map[string]string{"email": email, "password": password}); r.str("code") != "password_reset" {
		t.Fatalf("old password: %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/setup", map[string]string{"code": "AAAA-AAAA"}); r.str("code") != "wrong_reset_code" {
		t.Fatalf("wrong code: %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/setup", map[string]string{"code": strings.ToLower(code)}); r.str("status") != "code_ok" {
		t.Fatalf("code check: %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/setup", map[string]string{"code": code, "password": "short"}); r.status != 400 {
		t.Fatalf("short password: %d %v", r.status, r.body)
	}
	next := "a-brand-new-passphrase"
	// 2FA is on, so choosing the password doesn't sign in: the code is still asked for.
	if r := b.do("POST", "/api/setup", map[string]string{"code": code, "password": next}); r.str("status") != "sign_in" {
		t.Fatalf("new password: %d %v", r.status, r.body)
	}
	if r := b.do("POST", "/api/setup", map[string]string{"code": code, "password": "and-once-more-please"}); r.status == 200 {
		t.Fatal("the reset code worked twice")
	}
	r := b.do("POST", "/api/login", map[string]string{"email": email, "password": next})
	if r.str("status") != "2fa" {
		t.Fatalf("login with the new password: %v", r.body)
	}
	h.clock.Add(31 * time.Second)
	if r := b.do("POST", "/api/2fa/verify", map[string]any{"code": totpNow(t, key, h.clock.Now())}); r.str("status") != "ok" {
		t.Fatalf("2fa after reset: %d %v", r.status, r.body)
	}
	var actions []string
	for _, e := range activity.Open(h.dir).Recent(10, func(e activity.Entry) bool { return strings.Contains(e.Action, "password") }) {
		actions = append(actions, e.Who+": "+e.Action)
	}
	if want := []string{"admin: Reset the password", "unknown: Failed password reset", "system: Cleared the password"}; !slices.Equal(actions, want) {
		t.Fatalf("activity: %q", actions)
	}
}

func TestResetPasswordWithout2FASignsIn(t *testing.T) {
	h := newHarness(t, "")
	h.claim()
	cli, _ := state.Open(h.dir)
	code, _, _, err := auth.ResetPassword(cli, activity.Open(h.dir), h.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	b := h.browser()
	if r := b.do("POST", "/api/setup", map[string]string{"code": code, "password": "a-brand-new-passphrase"}); r.str("status") != "ok" {
		t.Fatalf("new password: %d %v", r.status, r.body)
	}
	if r := b.do("GET", "/api/session", nil); r.body["authenticated"] != true {
		t.Fatalf("not signed in: %v", r.body)
	}
	h.clock.Add(auth.SetupCodeTTL + time.Minute)
	code, _, _, _ = auth.ResetPassword(cli, activity.Open(h.dir), h.clock.Now().Add(-auth.SetupCodeTTL-time.Second))
	if r := h.browser().do("POST", "/api/setup", map[string]string{"code": code}); r.str("code") != "reset_expired" {
		t.Fatalf("expired code: %d %v", r.status, r.body)
	}
}

func TestSessionsExpireAndSignOut(t *testing.T) {
	h := newHarness(t, "")
	a := h.claim()
	b := h.browser()
	b.do("POST", "/api/login", map[string]string{"email": email, "password": password})

	if r := a.do("DELETE", "/api/sessions", nil); r.status != 204 {
		t.Fatalf("sign out others: %d", r.status)
	}
	if r := b.do("GET", "/api/session", nil); r.body["authenticated"] != false {
		t.Fatal("other session survived sign out everywhere")
	}
	h.clock.Add(auth.SessionIdle + time.Minute)
	if r := a.do("GET", "/api/sessions", nil); r.status != 401 {
		t.Fatalf("idle session still valid: %d", r.status)
	}
}

func TestChangePasswordSignsOutOthers(t *testing.T) {
	h := newHarness(t, "")
	a := h.claim()
	b := h.browser()
	b.do("POST", "/api/login", map[string]string{"email": email, "password": password})
	next := "another-long-passphrase"
	if r := a.do("POST", "/api/password", map[string]string{"current": "wrong-password!", "new": next}); r.status != 401 {
		t.Fatalf("wrong current: %d", r.status)
	}
	if r := a.do("POST", "/api/password", map[string]string{"current": password, "new": next}); r.status != 204 {
		t.Fatalf("change: %d %v", r.status, r.body)
	}
	if r := b.do("GET", "/api/session", nil); r.body["authenticated"] != false {
		t.Fatal("other session survived password change")
	}
	if r := h.browser().do("POST", "/api/login", map[string]string{"email": email, "password": next}); r.str("status") != "ok" {
		t.Fatalf("new password: %v", r.body)
	}
}

func TestTamperedCookieRejected(t *testing.T) {
	h := newHarness(t, "")
	b := h.claim()
	c := b.cookies["docklet_session"]
	flip := byte('0')
	if c.Value[0] == '0' {
		flip = '1'
	}
	c.Value = string(flip) + c.Value[1:]
	if r := b.do("GET", "/api/sessions", nil); r.status != 401 {
		t.Fatalf("tampered cookie accepted: %d", r.status)
	}
}

func TestStreamNeedsSession(t *testing.T) {
	h := newHarness(t, "")
	if r := h.browser().do("GET", "/api/stream", nil); r.status != 401 {
		t.Fatalf("stream without a session: %d", r.status)
	}
	b := h.claim()
	if r := b.do("POST", "/api/stream/subscriptions", map[string]any{"stream": "nope", "add": []string{"x"}}); r.status != 404 {
		t.Fatalf("subscribe to unknown stream: %d %v", r.status, r.body)
	}
}

func TestRevokedSessionsAreLogged(t *testing.T) {
	h := newHarness(t, "")
	a := h.claim()
	mac := h.browser("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 14_5; rv:132.0) Gecko/20100101 Firefox/132.0")
	mac.do("POST", "/api/login", map[string]string{"email": email, "password": password})
	h.browser().do("POST", "/api/login", map[string]string{"email": email, "password": password})

	res := a.raw("GET", "/api/sessions", "")
	var list []struct {
		ID      string
		Browser string
		Current bool
	}
	json.NewDecoder(res.Body).Decode(&list)
	res.Body.Close()
	for _, se := range list {
		if strings.HasPrefix(se.Browser, "Firefox") {
			if r := a.do("DELETE", "/api/sessions/"+se.ID, nil); r.status != 204 {
				t.Fatalf("end one: %d", r.status)
			}
		}
	}
	if r := a.do("DELETE", "/api/sessions", nil); r.status != 204 {
		t.Fatalf("end others: %d", r.status)
	}
	es := activity.Open(h.dir).Recent(10, func(e activity.Entry) bool { return e.Action == "Revoked session" })
	if len(es) != 2 {
		t.Fatalf("entries %+v", es)
	}
	if e := es[1]; !strings.HasPrefix(e.Target, "Firefox 132 · mac") || e.Type != "settings" || e.Host != "panel" || e.IP == "" || e.Detail != "Last used from 127.0.0.1." {
		t.Errorf("first: %+v", e)
	}
	if e := es[0]; e.Target != "Chrome 131 · Linux" {
		t.Errorf("second: %+v", e)
	}
	// Sign-in entries are on the panel too.
	for _, e := range activity.Open(h.dir).Recent(10, func(e activity.Entry) bool { return e.Type == "signin" }) {
		if e.Host != "panel" {
			t.Errorf("sign-in entry without the panel host: %+v", e)
		}
	}
}

// Package auth is Docklet's single-admin authentication: first-run setup code,
// Argon2id password, optional TOTP 2FA with recovery codes, remembered devices,
// server-side sessions behind signed cookies, and a per-IP sign-in throttle.
package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"docklet/internal/activity"
	"docklet/internal/config"
	"docklet/internal/httpx"
	"docklet/internal/secretbox"
	"docklet/internal/state"
)

// Lifetimes.
const (
	SessionIdle  = 7 * 24 * time.Hour  // sessions expire after a week without use
	SessionMax   = 30 * 24 * time.Hour // and after 30 days regardless
	RememberFor  = 30 * 24 * time.Hour // "Remember this device for 30 days"
	PendingFor   = 5 * time.Minute     // time to enter the 2FA code after the password
	SetupCodeTTL = time.Hour
	touchEvery   = time.Minute // how often LastSeen is written to disk
	recoveryN    = 10
	issuer       = "Docklet"
)

// Seal purposes.
const sealTOTP = "totp-secret"

// Options configures New.
type Options struct {
	Store          *state.Store
	Secret         string // DOCKLET_SECRET; empty uses (or creates) one in the state file
	PresetEmail    string // DOCKLET_EMAIL
	PresetPassword string // DOCKLET_PASSWORD
	Activity       *activity.Log
	Log            *slog.Logger
	Now            func() time.Time
}

// Service implements sign-in and account management.
type Service struct {
	store    *state.Store
	keys     *secretbox.Keys
	act      *activity.Log
	log      *slog.Logger
	now      func() time.Time
	Throttle *Throttle

	mu           sync.Mutex
	setupCode    string
	setupExpires time.Time
}

// Client identifies who is making a request.
type Client struct {
	IP        netip.Addr
	UserAgent string
}

func (c Client) ip() string {
	if !c.IP.IsValid() {
		return "unknown"
	}
	return c.IP.String()
}

// New loads the state, applies DOCKLET_PASSWORD, and creates a setup code when the
// install hasn't been claimed.
func New(o Options) (*Service, error) {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = slog.Default()
	}
	s := &Service{store: o.Store, act: o.Activity, log: o.Log, now: o.Now, Throttle: NewThrottle(o.Now)}

	master := o.Secret
	if master == "" {
		err := s.store.Update(func(st *state.State) error {
			if st.Secret == "" {
				st.Secret = secretbox.RandomSecret()
			}
			master = st.Secret
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	keys, err := secretbox.New([]byte(master))
	if err != nil {
		return nil, err
	}
	s.keys = keys

	if o.PresetPassword != "" {
		if err := s.applyPreset(o.PresetEmail, o.PresetPassword); err != nil {
			return nil, err
		}
	}
	if s.NeedsSetup() {
		s.setupCode = newCode()
		s.setupExpires = s.now().Add(SetupCodeTTL)
	}
	return s, nil
}

// applyPreset creates the admin from DOCKLET_EMAIL and DOCKLET_PASSWORD, or updates a
// preset admin whose environment password changed. An admin created through the setup
// screen is left alone.
func (s *Service) applyPreset(email, password string) error {
	return s.store.Update(func(st *state.State) error {
		now := s.now().UTC()
		switch {
		case st.Admin == nil:
			st.Admin = &state.Admin{Email: email, PasswordHash: HashPassword(password),
				PasswordChangedAt: now, CreatedAt: now, Preset: true}
			s.log.Info("admin account created from DOCKLET_EMAIL and DOCKLET_PASSWORD")
		case !st.Admin.Preset:
			s.log.Warn("DOCKLET_PASSWORD is set but the admin was created in the setup screen; ignoring it")
		case st.Admin.Email != email || !CheckPassword(st.Admin.PasswordHash, password):
			st.Admin.Email = email
			st.Admin.PasswordHash = HashPassword(password)
			st.Admin.PasswordChangedAt = now
			st.Sessions, st.Devices = nil, nil
			s.log.Info("admin password updated from DOCKLET_PASSWORD; existing sessions signed out")
		}
		return nil
	})
}

// NeedsSetup reports whether the install is still unclaimed.
func (s *Service) NeedsSetup() bool {
	needs := false
	_ = s.store.View(func(st *state.State) { needs = st.Admin == nil })
	return needs
}

// PasswordReset reports whether `docklet reset-password` cleared the password and its
// code is waiting to be used.
func (s *Service) PasswordReset() bool {
	return s.pendingReset() != nil
}

func (s *Service) pendingReset() *state.Reset {
	var r *state.Reset
	_ = s.store.View(func(st *state.State) {
		if st.Admin != nil && st.Admin.Reset != nil {
			c := *st.Admin.Reset
			r = &c
		}
	})
	return r
}

// SetupCode returns the current setup code for printing, if setup is pending.
func (s *Service) SetupCode() (string, time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setupCode, s.setupExpires, s.setupCode != ""
}

// ---- errors ----

func errBadInput(msg string) error { return httpx.Errorf(http.StatusBadRequest, "invalid", msg) }

var (
	errWrongLogin    = httpx.Errorf(http.StatusUnauthorized, "wrong_login", "Wrong email or password.")
	errWrongCode     = httpx.Errorf(http.StatusUnauthorized, "wrong_code", "That code didn't work. Check the time on your phone and try the newest code.")
	errWrongRecovery = httpx.Errorf(http.StatusUnauthorized, "wrong_recovery", "That recovery code isn't valid or was already used.")
	errWrongPassword = httpx.Errorf(http.StatusUnauthorized, "wrong_password", "That password isn't right.")
	errWrongSetup    = httpx.Errorf(http.StatusUnauthorized, "wrong_setup_code", "That setup code isn't right. Copy it from Docklet's logs.")
	errSetupExpired  = httpx.Errorf(http.StatusGone, "setup_expired", "The setup code has expired. Restart Docklet to get a new one.")
	errSetupDone     = httpx.Errorf(http.StatusConflict, "setup_done", "This Docklet is already set up. Sign in instead.")
	errWrongReset    = httpx.Errorf(http.StatusUnauthorized, "wrong_reset_code", "That reset code isn't right. Copy it from where you ran docklet reset-password.")
	errResetExpired  = httpx.Errorf(http.StatusGone, "reset_expired", "The reset code has expired. Run docklet reset-password on the server again.")
	errPasswordReset = httpx.Errorf(http.StatusConflict, "password_reset", "The password was reset on the server. Enter the code it printed to choose a new one.")
	errPendingGone   = httpx.Errorf(http.StatusUnauthorized, "pending_expired", "Too slow: sign in with your password again.")
	ErrNoSession     = httpx.Errorf(http.StatusUnauthorized, "signed_out", "You're signed out.")
)

// throttled checks the throttle and returns a 429 error when ip must wait.
func (s *Service) throttled(c Client) error {
	v := s.Throttle.Check(c.IP)
	if v.Wait <= 0 {
		return nil
	}
	secs := int(v.Wait.Round(time.Second) / time.Second)
	if secs < 1 {
		secs = 1
	}
	if v.Locked {
		// No clock time: the server's zone is rarely the reader's. The sign-in page
		// shows the end in the browser's own time from RetryAfter.
		mins := (secs + 59) / 60
		return &httpx.Error{Status: http.StatusTooManyRequests, Code: "locked", RetryAfter: secs,
			Message: fmt.Sprintf("Too many failed attempts from this IP. Sign-in is paused for %d more minute%s.", mins, plural(mins))}
	}
	return &httpx.Error{Status: http.StatusTooManyRequests, Code: "slow_down", RetryAfter: secs,
		Message: fmt.Sprintf("Too many failed attempts. Wait %d s and try again.", secs)}
}

// fail records a failure for c and returns base, extended with the attempts left.
// who is "unknown" for someone signing in and "admin" for a check made while signed in.
func (s *Service) fail(c Client, who string, base *httpx.Error, action, detail string) error {
	remaining, locked := s.Throttle.Fail(c.IP)
	result := "failed"
	if locked {
		result, action = "locked", "Locked"
		detail += fmt.Sprintf(" (%dth attempt) · locked for %d minutes", LockAttempts, int(LockFor.Minutes()))
		s.log.Warn("sign-in locked for IP", "ip", c.ip(), "minutes", int(LockFor.Minutes()))
	}
	s.add(activity.Entry{Who: who, Type: "signin", Action: action, Result: result, IP: c.ip(), Detail: detail})
	if locked {
		return s.throttled(c)
	}
	e := *base
	e.Remaining = remaining
	if remaining <= LockAttempts-FreeAttempts {
		e.Message = fmt.Sprintf("%s %d more attempt%s before sign-in from this IP is paused for %d minutes.",
			e.Message, remaining, plural(remaining), int(LockFor.Minutes()))
	}
	return &e
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// add writes an entry about Docklet itself: its Host is the panel.
func (s *Service) add(e activity.Entry) {
	e.Host = activity.PanelHost
	s.act.Add(e)
}

// record writes a successful sign-in step.
func (s *Service) record(c Client, action, result, detail string) {
	s.add(activity.Entry{Who: "admin", Type: "signin", Action: action, Result: result, IP: c.ip(), Detail: detail})
}

// ---- setup ----

// CheckSetupCode is setup step 1, or the first half of a password reset.
func (s *Service) CheckSetupCode(c Client, code string) error {
	if err := s.throttled(c); err != nil {
		return err
	}
	if r := s.pendingReset(); r != nil {
		if s.now().After(r.Expires) {
			return errResetExpired
		}
		if !resetMatches(r, code) {
			return s.fail(c, "unknown", errWrongReset, "Failed password reset", "Wrong reset code")
		}
		return nil
	}
	s.mu.Lock()
	want, exp := s.setupCode, s.setupExpires
	s.mu.Unlock()
	if !s.NeedsSetup() || want == "" {
		return errSetupDone
	}
	if s.now().After(exp) {
		return errSetupExpired
	}
	if !codesEqual(code, want) {
		return s.fail(c, "unknown", errWrongSetup, "Failed setup", "Wrong setup code")
	}
	return nil
}

// CompleteSetup is setup step 2: it creates the admin and signs in. After a password
// reset it sets the new password instead, and signs in only when 2FA is off: with 2FA
// on, the token is empty and the admin signs in as usual, code and all.
func (s *Service) CompleteSetup(c Client, code, email, password string) (string, error) {
	if err := s.CheckSetupCode(c, code); err != nil {
		return "", err
	}
	if s.PasswordReset() {
		return s.completeReset(c, code, password)
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if err := config.ValidEmail(email); err != nil {
		return "", errBadInput("Enter a valid email address.")
	}
	if err := validPassword(password); err != nil {
		return "", err
	}
	hash := HashPassword(password)
	var token string
	err := s.store.Update(func(st *state.State) error {
		if st.Admin != nil {
			return errSetupDone
		}
		now := s.now().UTC()
		st.Admin = &state.Admin{Email: email, PasswordHash: hash, PasswordChangedAt: now, CreatedAt: now}
		token = s.newSession(st, c, false, "")
		return nil
	})
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.setupCode = ""
	s.mu.Unlock()
	s.Throttle.Succeed(c.IP)
	s.record(c, "Claimed install", "ok", "Setup finished, admin "+email)
	s.log.Info("setup finished; the setup code is no longer valid")
	return token, nil
}

func (s *Service) completeReset(c Client, code, password string) (string, error) {
	if err := validPassword(password); err != nil {
		return "", err
	}
	hash := HashPassword(password)
	var token string
	err := s.store.Update(func(st *state.State) error {
		// Checked again inside the update, so a code can't be used twice at once.
		if st.Admin == nil || st.Admin.Reset == nil || !resetMatches(st.Admin.Reset, code) {
			return errWrongReset
		}
		st.Admin.PasswordHash = hash
		st.Admin.PasswordChangedAt = s.now().UTC()
		st.Admin.Reset = nil
		if st.Admin.TOTP == nil {
			token = s.newSession(st, c, false, "")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	s.Throttle.Succeed(c.IP)
	s.record(c, "Reset the password", "ok", "New password chosen with the code from docklet reset-password")
	return token, nil
}

func resetMatches(r *state.Reset, code string) bool {
	return subtle.ConstantTimeCompare([]byte(hashResetCode(code)), []byte(r.CodeHash)) == 1
}

func hashResetCode(code string) string {
	sum := sha256.Sum256([]byte(normalizeCode(code)))
	return hex.EncodeToString(sum[:])
}

// ResetPassword is `docklet reset-password`, for an admin who forgot the password. It
// clears the password, signs out every session and remembered device, and returns a
// one-time code that the sign-in screen asks for before a new password can be chosen.
// Two-factor sign-in stays as it was.
func ResetPassword(store *state.Store, act *activity.Log, now time.Time) (code string, expires time.Time, twoFactor bool, err error) {
	code = newCode()
	expires = now.Add(SetupCodeTTL)
	err = store.Update(func(st *state.State) error {
		if st.Admin == nil {
			return errors.New("this Docklet hasn't been set up yet: open it in a browser and use the setup code from its logs")
		}
		if st.Admin.Preset {
			return errors.New("the password comes from DOCKLET_PASSWORD: change it there and restart Docklet")
		}
		st.Admin.PasswordHash = ""
		st.Admin.Reset = &state.Reset{CodeHash: hashResetCode(code), Expires: expires.UTC()}
		st.Sessions, st.Devices = nil, nil
		twoFactor = st.Admin.TOTP != nil
		return nil
	})
	if err != nil {
		return "", time.Time{}, false, err
	}
	act.Add(activity.Entry{Who: "system", Type: "signin", Action: "Cleared the password", Result: "ok", Host: activity.PanelHost,
		Detail: "docklet reset-password on the server; every session signed out"})
	return code, expires, twoFactor, nil
}

func validPassword(p string) error {
	if len([]rune(p)) < config.MinPasswordLen {
		return errBadInput(fmt.Sprintf("Use at least %d characters.", config.MinPasswordLen))
	}
	if len(p) > 1024 {
		return errBadInput("That password is too long.")
	}
	return nil
}

// ---- sign-in ----

// LoginResult is either a session (signed in) or a pending token (2FA code needed).
type LoginResult struct {
	SessionToken string
	PendingToken string
}

// Login checks email and password. deviceToken is the remember-device cookie, if any.
func (s *Service) Login(c Client, email, password, deviceToken string) (LoginResult, error) {
	if err := s.throttled(c); err != nil {
		return LoginResult{}, err
	}
	email = strings.ToLower(strings.TrimSpace(email))
	var admin state.Admin
	var has bool
	_ = s.store.View(func(st *state.State) {
		if st.Admin != nil {
			admin, has = *st.Admin, true
		}
	})
	if !has {
		return LoginResult{}, httpx.Errorf(http.StatusConflict, "needs_setup", "This Docklet hasn't been set up yet.")
	}
	if admin.Reset != nil || admin.PasswordHash == "" {
		return LoginResult{}, errPasswordReset
	}
	hash := admin.PasswordHash
	emailOK := email == admin.Email
	if !emailOK {
		hash = dummyHash
	}
	if !CheckPassword(hash, password) || !emailOK {
		return LoginResult{}, s.fail(c, "unknown", errWrongLogin, "Failed sign-in", "Wrong email or password")
	}

	if admin.TOTP == nil {
		token, err := s.startSession(c, false, "")
		if err != nil {
			return LoginResult{}, err
		}
		s.Throttle.Succeed(c.IP)
		s.record(c, "Signed in", "ok", "Password · "+describe(c))
		return LoginResult{SessionToken: token}, nil
	}
	if id, ok := s.validDevice(deviceToken); ok {
		token, err := s.startSession(c, true, id)
		if err != nil {
			return LoginResult{}, err
		}
		s.Throttle.Succeed(c.IP)
		s.record(c, "Signed in", "ok", "Password + remembered device · "+describe(c))
		return LoginResult{SessionToken: token}, nil
	}
	return LoginResult{PendingToken: s.pendingToken(admin.PasswordChangedAt)}, nil
}

func describe(c Client) string {
	d := parseUserAgent(c.UserAgent)
	return d.Browser + " on " + d.OS
}

// pendingToken proves the password was right, for PendingFor, until the password changes.
func (s *Service) pendingToken(pwChanged time.Time) string {
	msg := "pending." + strconv.FormatInt(s.now().Add(PendingFor).Unix(), 10) + "." + strconv.FormatInt(pwChanged.UnixNano(), 36)
	return msg + "." + s.keys.Sign(msg)
}

func (s *Service) checkPending(token string, pwChanged time.Time) bool {
	i := strings.LastIndexByte(token, '.')
	if i < 0 {
		return false
	}
	msg, sig := token[:i], token[i+1:]
	if !s.keys.Verify(msg, sig) {
		return false
	}
	parts := strings.Split(msg, ".")
	if len(parts) != 3 || parts[0] != "pending" {
		return false
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || s.now().Unix() > exp {
		return false
	}
	return parts[2] == strconv.FormatInt(pwChanged.UnixNano(), 36)
}

// VerifyResult is a completed 2FA sign-in.
type VerifyResult struct {
	SessionToken string
	DeviceToken  string // set when the user asked to remember this device
	RecoveryLeft int    // set when a recovery code was used
	UsedRecovery bool
}

// Verify2FA completes a sign-in with a TOTP code or a recovery code.
func (s *Service) Verify2FA(c Client, pending, code, recovery string, remember bool) (VerifyResult, error) {
	if err := s.throttled(c); err != nil {
		return VerifyResult{}, err
	}
	var res VerifyResult
	var failure error
	err := s.store.Update(func(st *state.State) error {
		a := st.Admin
		if a == nil || a.TOTP == nil || !s.checkPending(pending, a.PasswordChangedAt) {
			return errPendingGone
		}
		if recovery != "" {
			idx := s.matchRecovery(a, recovery)
			if idx < 0 {
				failure = errWrongRecovery
				return failure
			}
			t := s.now().UTC()
			a.Recovery[idx].UsedAt = &t
			res.UsedRecovery = true
			res.RecoveryLeft = recoveryLeft(a)
		} else {
			secret, err := s.keys.Open(sealTOTP, a.TOTP.Secret)
			if err != nil {
				return err
			}
			step, ok := totpVerify(string(secret), code, s.now(), a.TOTP.LastStep)
			if !ok {
				failure = errWrongCode
				return failure
			}
			a.TOTP.LastStep = step
		}
		deviceID := ""
		if remember {
			var tok string
			tok, deviceID = s.newDevice(st)
			res.DeviceToken = tok
		}
		res.SessionToken = s.newSession(st, c, true, deviceID)
		return nil
	})
	if failure != nil {
		what := "Wrong 2FA code"
		if recovery != "" {
			what = "Wrong recovery code"
		}
		return VerifyResult{}, s.fail(c, "unknown", failure.(*httpx.Error), "Failed sign-in", what)
	}
	if err != nil {
		return VerifyResult{}, err
	}
	s.Throttle.Succeed(c.IP)
	how := "Password + 2FA"
	if res.UsedRecovery {
		how = fmt.Sprintf("Password + recovery code (%d left)", res.RecoveryLeft)
	}
	s.record(c, "Signed in", "ok", how+" · "+describe(c))
	return res, nil
}

func (s *Service) matchRecovery(a *state.Admin, code string) int {
	h := s.hashRecovery(code)
	for i, rc := range a.Recovery {
		if rc.UsedAt == nil && codesEqual(rc.Hash, h) {
			return i
		}
	}
	return -1
}

func (s *Service) hashRecovery(code string) string {
	return s.keys.Sign("recovery:" + normalizeCode(code))
}

func recoveryLeft(a *state.Admin) int {
	n := 0
	for _, rc := range a.Recovery {
		if rc.UsedAt == nil {
			n++
		}
	}
	return n
}

// ---- sessions and devices ----

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// signed wraps a random token as "token.sig" for a cookie.
func (s *Service) signed(kind, token string) string { return token + "." + s.keys.Sign(kind+":"+token) }

func (s *Service) unsign(kind, value string) (string, bool) {
	i := strings.LastIndexByte(value, '.')
	if i <= 0 {
		return "", false
	}
	tok := value[:i]
	return tok, s.keys.Verify(kind+":"+tok, value[i+1:])
}

func newToken() string { return hex.EncodeToString(secretbox.RandomBytes(32)) }

func (s *Service) newSession(st *state.State, c Client, twoFactor bool, deviceID string) string {
	tok := newToken()
	now := s.now().UTC()
	st.Sessions = append(st.Sessions, &state.Session{ID: hashToken(tok), CreatedAt: now, LastSeen: now,
		IP: c.ip(), UserAgent: truncate(c.UserAgent, 300), TwoFactor: twoFactor, DeviceID: deviceID})
	s.pruneSessions(st)
	return s.signed("session", tok)
}

func (s *Service) startSession(c Client, twoFactor bool, deviceID string) (string, error) {
	var tok string
	err := s.store.Update(func(st *state.State) error {
		tok = s.newSession(st, c, twoFactor, deviceID)
		return nil
	})
	return tok, err
}

func (s *Service) newDevice(st *state.State) (cookie, id string) {
	tok := newToken()
	now := s.now().UTC()
	id = hashToken(tok)
	st.Devices = append(st.Devices, &state.Device{ID: id, CreatedAt: now, ExpiresAt: now.Add(RememberFor)})
	return s.signed("device", tok), id
}

func (s *Service) validDevice(cookie string) (string, bool) {
	if cookie == "" {
		return "", false
	}
	tok, ok := s.unsign("device", cookie)
	if !ok {
		return "", false
	}
	id := hashToken(tok)
	found := false
	_ = s.store.View(func(st *state.State) {
		for _, d := range st.Devices {
			if d.ID == id && s.now().Before(d.ExpiresAt) {
				found = true
			}
		}
	})
	return id, found
}

func (s *Service) expired(se *state.Session) bool {
	now := s.now()
	return now.Sub(se.LastSeen) > SessionIdle || now.Sub(se.CreatedAt) > SessionMax
}

func (s *Service) pruneSessions(st *state.State) {
	st.Sessions = slices.DeleteFunc(st.Sessions, s.expired)
	st.Devices = slices.DeleteFunc(st.Devices, func(d *state.Device) bool { return !s.now().Before(d.ExpiresAt) })
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Session is the signed-in session a request belongs to.
type Session struct {
	ID    string // full hash, internal
	Email string
}

// Authenticate resolves a session cookie value.
func (s *Service) Authenticate(cookie string, c Client) (*Session, error) {
	tok, ok := s.unsign("session", cookie)
	if !ok {
		return nil, ErrNoSession
	}
	id := hashToken(tok)
	var out *Session
	var touch bool
	_ = s.store.View(func(st *state.State) {
		if st.Admin == nil {
			return
		}
		for _, se := range st.Sessions {
			if se.ID == id && !s.expired(se) {
				out = &Session{ID: id, Email: st.Admin.Email}
				touch = s.now().Sub(se.LastSeen) > touchEvery || se.IP != c.ip()
			}
		}
	})
	if out == nil {
		return nil, ErrNoSession
	}
	if touch {
		_ = s.store.Update(func(st *state.State) error {
			for _, se := range st.Sessions {
				if se.ID == id {
					se.LastSeen = s.now().UTC()
					se.IP = c.ip()
				}
			}
			return nil
		})
	}
	return out, nil
}

// Logout ends the session.
func (s *Service) Logout(sessionID string) {
	_ = s.store.Update(func(st *state.State) error {
		st.Sessions = slices.DeleteFunc(st.Sessions, func(se *state.Session) bool { return se.ID == sessionID })
		return nil
	})
}

// SessionView is one row of Settings → Security → Active sessions.
type SessionView struct {
	ID              string     `json:"id"`
	Browser         string     `json:"browser"`
	OS              string     `json:"os"`
	Kind            string     `json:"kind"`
	IP              string     `json:"ip"`
	SignedIn        time.Time  `json:"signedIn"`
	LastActive      time.Time  `json:"lastActive"`
	RememberedUntil *time.Time `json:"rememberedUntil"`
	Current         bool       `json:"current"`
}

func publicID(id string) string { return id[:16] }

// Sessions lists active sessions, the current one first.
func (s *Service) Sessions(currentID string) []SessionView {
	var out []SessionView
	_ = s.store.View(func(st *state.State) {
		devices := map[string]time.Time{}
		for _, d := range st.Devices {
			devices[d.ID] = d.ExpiresAt
		}
		for _, se := range st.Sessions {
			if s.expired(se) {
				continue
			}
			d := parseUserAgent(se.UserAgent)
			v := SessionView{ID: publicID(se.ID), Browser: d.Browser, OS: d.OS, Kind: d.Kind, IP: se.IP,
				SignedIn: se.CreatedAt, LastActive: se.LastSeen, Current: se.ID == currentID}
			if exp, ok := devices[se.DeviceID]; ok && s.now().Before(exp) {
				v.RememberedUntil = &exp
			}
			out = append(out, v)
		}
	})
	slices.SortStableFunc(out, func(a, b SessionView) int {
		if a.Current != b.Current {
			if a.Current {
				return -1
			}
			return 1
		}
		return b.LastActive.Compare(a.LastActive)
	})
	return out
}

// EndSession signs out one session by its public id. It refuses the current session;
// use Logout for that.
func (s *Service) EndSession(c Client, currentID, public string) error {
	var ended []state.Session
	err := s.store.Update(func(st *state.State) error {
		ended = nil
		st.Sessions = slices.DeleteFunc(st.Sessions, func(se *state.Session) bool {
			gone := se.ID != currentID && publicID(se.ID) == public
			if gone {
				ended = append(ended, *se)
			}
			return gone
		})
		if len(ended) == 0 {
			return httpx.Errorf(http.StatusNotFound, "not_found", "That session has already ended.")
		}
		return nil
	})
	if err == nil {
		s.revoked(c, ended)
	}
	return err
}

// EndOtherSessions signs out every session except the current one.
func (s *Service) EndOtherSessions(c Client, currentID string) error {
	var ended []state.Session
	err := s.store.Update(func(st *state.State) error {
		ended = nil
		for _, se := range st.Sessions {
			if se.ID != currentID {
				ended = append(ended, *se)
			}
		}
		keepOnly(st, currentID)
		return nil
	})
	if err == nil {
		s.revoked(c, ended)
	}
	return err
}

// revoked logs each session signed out from Settings, by its browser and system
// ("Chrome 131 · Linux"), with the address it was last used from.
func (s *Service) revoked(c Client, ended []state.Session) {
	for _, se := range ended {
		d := parseUserAgent(se.UserAgent)
		s.add(activity.Entry{Who: "admin", Type: "settings", Action: "Revoked session", Result: "ok", IP: c.ip(),
			Target: d.Browser + " · " + d.OS, Detail: "Last used from " + se.IP + "."})
	}
}

func keepOnly(st *state.State, currentID string) {
	st.Sessions = slices.DeleteFunc(st.Sessions, func(se *state.Session) bool { return se.ID != currentID })
}

// ---- account ----

// Status is what the UI needs about the account.
type Status struct {
	Email             string     `json:"email"`
	TwoFactor         bool       `json:"twoFactor"`
	TwoFactorAddedAt  *time.Time `json:"twoFactorAddedAt,omitempty"`
	RecoveryLeft      int        `json:"recoveryLeft"`
	RecoveryTotal     int        `json:"recoveryTotal"`
	PasswordChangedAt time.Time  `json:"passwordChangedAt"`
	Preset            bool       `json:"preset"`
}

// Status returns the account status.
func (s *Service) Status() Status {
	var out Status
	_ = s.store.View(func(st *state.State) {
		a := st.Admin
		if a == nil {
			return
		}
		out = Status{Email: a.Email, PasswordChangedAt: a.PasswordChangedAt, Preset: a.Preset}
		if a.TOTP != nil {
			t := a.TOTP.AddedAt
			out.TwoFactor, out.TwoFactorAddedAt = true, &t
			out.RecoveryLeft, out.RecoveryTotal = recoveryLeft(a), len(a.Recovery)
		}
	})
	return out
}

// ConfirmPassword is "Confirm it's you": the admin password again before a sensitive
// change, such as revoking a host. Throttled like sign-in.
func (s *Service) ConfirmPassword(c Client, password string) error {
	return s.checkPassword(c, password)
}

// checkPassword re-checks the admin password for sensitive changes, throttled.
func (s *Service) checkPassword(c Client, password string) error {
	if err := s.throttled(c); err != nil {
		return err
	}
	hash := dummyHash
	_ = s.store.View(func(st *state.State) {
		if st.Admin != nil {
			hash = st.Admin.PasswordHash
		}
	})
	if !CheckPassword(hash, password) {
		return s.fail(c, "admin", errWrongPassword, "Failed password check", "Wrong password when confirming a change")
	}
	s.Throttle.Succeed(c.IP)
	return nil
}

// ChangePassword sets a new password and signs out every other session.
func (s *Service) ChangePassword(c Client, sessionID, current, next string) error {
	if err := validPassword(next); err != nil {
		return err
	}
	if err := s.checkPassword(c, current); err != nil {
		return err
	}
	hash := HashPassword(next)
	err := s.store.Update(func(st *state.State) error {
		st.Admin.PasswordHash = hash
		st.Admin.PasswordChangedAt = s.now().UTC()
		st.Admin.Preset = false
		keepOnly(st, sessionID)
		st.Devices = nil
		return nil
	})
	if err == nil {
		s.add(activity.Entry{Who: "admin", Type: "settings", Action: "Changed password", Result: "ok", IP: c.ip(),
			Detail: "Other sessions signed out"})
	}
	return err
}

// TOTPSetup is what the 2FA setup screen shows.
type TOTPSetup struct {
	Key string `json:"key"` // grouped base32 secret
	URL string `json:"url"`
	QR  string `json:"qr"` // SVG
}

// BeginTOTP starts authenticator enrolment.
func (s *Service) BeginTOTP() (TOTPSetup, error) {
	secret := newTOTPSecret()
	var email string
	err := s.store.Update(func(st *state.State) error {
		if st.Admin.TOTP != nil {
			return httpx.Errorf(http.StatusConflict, "already_on", "Two-factor sign-in is already on.")
		}
		email = st.Admin.Email
		st.Admin.PendingTOTP = &state.Pending{Secret: s.keys.Seal(sealTOTP, []byte(secret)), CreatedAt: s.now().UTC()}
		return nil
	})
	if err != nil {
		return TOTPSetup{}, err
	}
	u := otpauthURL(secret, email, issuer)
	svg, err := qrSVG(u)
	if err != nil {
		return TOTPSetup{}, err
	}
	return TOTPSetup{Key: groupKey(secret), URL: u, QR: svg}, nil
}

// ConfirmTOTP turns 2FA on once the first code checks out, and returns fresh recovery
// codes. Other sessions and remembered devices are signed out.
func (s *Service) ConfirmTOTP(c Client, sessionID, code string) ([]string, error) {
	if err := s.throttled(c); err != nil {
		return nil, err
	}
	var codes []string
	var wrong bool
	err := s.store.Update(func(st *state.State) error {
		a := st.Admin
		if a.TOTP != nil {
			return httpx.Errorf(http.StatusConflict, "already_on", "Two-factor sign-in is already on.")
		}
		if a.PendingTOTP == nil || s.now().Sub(a.PendingTOTP.CreatedAt) > time.Hour {
			return httpx.Errorf(http.StatusConflict, "no_pending", "Start two-factor setup again.")
		}
		secret, err := s.keys.Open(sealTOTP, a.PendingTOTP.Secret)
		if err != nil {
			return err
		}
		step, ok := totpVerify(string(secret), code, s.now(), 0)
		if !ok {
			wrong = true
			return errWrongCode
		}
		a.TOTP = &state.TOTP{Secret: a.PendingTOTP.Secret, AddedAt: s.now().UTC(), LastStep: step}
		a.PendingTOTP = nil
		codes = s.newRecovery(a)
		keepOnly(st, sessionID)
		st.Devices = nil
		for _, se := range st.Sessions {
			se.TwoFactor = true
		}
		return nil
	})
	if wrong {
		return nil, s.fail(c, "admin", errWrongCode, "Failed 2FA setup", "Wrong code while turning on 2FA")
	}
	if err != nil {
		return nil, err
	}
	s.Throttle.Succeed(c.IP)
	s.add(activity.Entry{Who: "admin", Type: "settings", Action: "Turned on 2FA", Result: "ok", IP: c.ip()})
	return codes, nil
}

func (s *Service) newRecovery(a *state.Admin) []string {
	codes := make([]string, recoveryN)
	a.Recovery = make([]state.Code, recoveryN)
	for i := range codes {
		codes[i] = newCode()
		a.Recovery[i] = state.Code{Hash: s.hashRecovery(codes[i])}
	}
	return codes
}

// RegenerateRecovery replaces the recovery codes after a password check.
func (s *Service) RegenerateRecovery(c Client, password string) ([]string, error) {
	if err := s.checkPassword(c, password); err != nil {
		return nil, err
	}
	var codes []string
	err := s.store.Update(func(st *state.State) error {
		if st.Admin.TOTP == nil {
			return httpx.Errorf(http.StatusConflict, "off", "Turn on two-factor sign-in first.")
		}
		codes = s.newRecovery(st.Admin)
		return nil
	})
	if err == nil {
		s.add(activity.Entry{Who: "admin", Type: "settings", Action: "Generated new recovery codes", Result: "ok", IP: c.ip()})
	}
	return codes, err
}

// DisableTOTP turns 2FA off after a password check and signs out other sessions.
func (s *Service) DisableTOTP(c Client, sessionID, password string) error {
	if err := s.checkPassword(c, password); err != nil {
		return err
	}
	err := s.store.Update(func(st *state.State) error {
		clear2FA(st)
		keepOnly(st, sessionID)
		return nil
	})
	if err == nil {
		s.add(activity.Entry{Who: "admin", Type: "settings", Action: "Turned off 2FA", Result: "ok", IP: c.ip()})
	}
	return err
}

func clear2FA(st *state.State) {
	st.Admin.TOTP, st.Admin.PendingTOTP, st.Admin.Recovery = nil, nil, nil
	st.Devices = nil
}

// Reset2FA is `docklet reset-2fa`: it turns 2FA off without a password, for an admin
// who lost both the authenticator and the recovery codes.
func Reset2FA(store *state.Store, act *activity.Log) (bool, error) {
	changed := false
	err := store.Update(func(st *state.State) error {
		if st.Admin == nil {
			return errors.New("this Docklet hasn't been set up yet")
		}
		changed = st.Admin.TOTP != nil
		clear2FA(st)
		return nil
	})
	if err == nil && changed {
		act.Add(activity.Entry{Who: "system", Type: "signin", Action: "Turned off 2FA", Result: "ok", Host: activity.PanelHost,
			Detail: "docklet reset-2fa on the server"})
	}
	return changed, err
}

// Keys are the panel's secret keys, made from DOCKLET_SECRET, for other parts that
// seal secrets at rest (alert channels, push keys).
func (s *Service) Keys() *secretbox.Keys { return s.keys }

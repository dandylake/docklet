package server

import (
	"context"
	"net/http"
	"time"

	"docklet/internal/auth"
	"docklet/internal/clientip"
	"docklet/internal/httpx"
)

const (
	cookieSession = "docklet_session"
	cookiePending = "docklet_pending"
	cookieDevice  = "docklet_device"
)

func (s *Server) client(r *http.Request) auth.Client {
	return auth.Client{IP: clientip.From(r.Context()).IP, UserAgent: r.UserAgent()}
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge time.Duration) {
	c := &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   clientip.From(r.Context()).Secure,
	}
	if maxAge < 0 {
		c.MaxAge = -1
	} else if maxAge > 0 {
		c.MaxAge = int(maxAge / time.Second)
	}
	http.SetCookie(w, c)
}

func cookieValue(r *http.Request, name string) string {
	c, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return c.Value
}

// requireHeader rejects state-changing API requests without the X-Docklet header.
// Browsers can't add custom headers to cross-site form posts or simple requests,
// so this blocks forged requests from other sites.
func requireHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if r.Header.Get("X-Docklet") == "" {
				httpx.Fail(w, httpx.Errorf(http.StatusForbidden, "missing_header",
					"This request is missing the X-Docklet header."))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

type sessionKey struct{}

func sessionFrom(ctx context.Context) *auth.Session {
	se, _ := ctx.Value(sessionKey{}).(*auth.Session)
	return se
}

// authed wraps a handler so it only runs for a signed-in session.
func (s *Server) authed(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		se, err := s.auth.Authenticate(cookieValue(r, cookieSession), s.client(r))
		if err != nil {
			httpx.Fail(w, err)
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, se)))
	})
}

func (s *Server) authRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/setup", s.handleSetupState)
	m.HandleFunc("POST /api/setup", s.handleSetup)
	m.HandleFunc("POST /api/login", s.handleLogin)
	m.HandleFunc("POST /api/2fa/verify", s.handleVerify)
	m.HandleFunc("POST /api/logout", s.handleLogout)
	m.HandleFunc("GET /api/session", s.handleSession)

	m.Handle("POST /api/2fa/setup", s.authed(s.handleTOTPBegin))
	m.Handle("POST /api/2fa/setup/confirm", s.authed(s.handleTOTPConfirm))
	m.Handle("POST /api/2fa/disable", s.authed(s.handleTOTPDisable))
	m.Handle("POST /api/2fa/recovery", s.authed(s.handleRecovery))
	m.Handle("POST /api/password", s.authed(s.handlePassword))
	m.Handle("GET /api/sessions", s.authed(s.handleSessions))
	m.Handle("DELETE /api/sessions", s.authed(s.handleEndOthers))
	m.Handle("DELETE /api/sessions/{id}", s.authed(s.handleEndSession))
}

func (s *Server) hostName() string {
	if s.hostLabel != nil {
		return s.hostLabel()
	}
	return ""
}

func (s *Server) handleSetupState(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]any{"needsSetup": s.auth.NeedsSetup(), "hostName": s.hostName()})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code     string `json:"code"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	c := s.client(r)
	if req.Email == "" && req.Password == "" {
		if err := s.auth.CheckSetupCode(c, req.Code); err != nil {
			httpx.Fail(w, err)
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "code_ok"})
		return
	}
	token, err := s.auth.CompleteSetup(c, req.Code, req.Email, req.Password)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	if token == "" { // a password reset with 2FA on: sign in as usual next
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "sign_in"})
		return
	}
	s.setCookie(w, r, cookieSession, token, auth.SessionMax)
	s.signedIn(w, r)
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	res, err := s.auth.Login(s.client(r), req.Email, req.Password, cookieValue(r, cookieDevice))
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	if res.PendingToken != "" {
		s.setCookie(w, r, cookiePending, res.PendingToken, auth.PendingFor)
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "2fa"})
		return
	}
	s.setCookie(w, r, cookieSession, res.SessionToken, auth.SessionMax)
	s.signedIn(w, r)
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleVerify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code         string `json:"code"`
		RecoveryCode string `json:"recoveryCode"`
		Remember     bool   `json:"remember"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	res, err := s.auth.Verify2FA(s.client(r), cookieValue(r, cookiePending), req.Code, req.RecoveryCode, req.Remember)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	s.setCookie(w, r, cookiePending, "", -1)
	s.setCookie(w, r, cookieSession, res.SessionToken, auth.SessionMax)
	if res.DeviceToken != "" {
		s.setCookie(w, r, cookieDevice, res.DeviceToken, auth.RememberFor)
	}
	s.signedIn(w, r)
	out := map[string]any{"status": "ok"}
	if res.UsedRecovery {
		out["recoveryLeft"] = res.RecoveryLeft
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if se, err := s.auth.Authenticate(cookieValue(r, cookieSession), s.client(r)); err == nil {
		s.auth.Logout(se.ID)
		if s.hub != nil {
			s.hub.CloseSession(se.ID)
		}
	}
	s.setCookie(w, r, cookieSession, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	se, err := s.auth.Authenticate(cookieValue(r, cookieSession), s.client(r))
	if err != nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"authenticated": false, "needsSetup": s.auth.NeedsSetup(), "passwordReset": s.auth.PasswordReset(),
			"hostName": s.hostName(), "displayName": s.displayName()})
		return
	}
	st := s.auth.Status()
	httpx.JSON(w, http.StatusOK, map[string]any{"authenticated": true, "email": se.Email, "account": st, "hostName": s.hostName(),
		"displayName": s.displayName()})
}

func (s *Server) handleTOTPBegin(w http.ResponseWriter, r *http.Request) {
	setup, err := s.auth.BeginTOTP()
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, setup)
}

func (s *Server) handleTOTPConfirm(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code string `json:"code"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	codes, err := s.auth.ConfirmTOTP(s.client(r), sessionFrom(r.Context()).ID, req.Code)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	s.setCookie(w, r, cookieDevice, "", -1)
	httpx.JSON(w, http.StatusOK, map[string]any{"codes": codes})
}

type passwordBody struct {
	Password string `json:"password"`
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request) {
	var req passwordBody
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	if err := s.auth.DisableTOTP(s.client(r), sessionFrom(r.Context()).ID, req.Password); err != nil {
		httpx.Fail(w, err)
		return
	}
	s.setCookie(w, r, cookieDevice, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRecovery(w http.ResponseWriter, r *http.Request) {
	var req passwordBody
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	codes, err := s.auth.RegenerateRecovery(s.client(r), req.Password)
	if err != nil {
		httpx.Fail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"codes": codes})
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if err := httpx.Decode(r, &req); err != nil {
		httpx.Fail(w, err)
		return
	}
	if err := s.auth.ChangePassword(s.client(r), sessionFrom(r.Context()).ID, req.Current, req.New); err != nil {
		httpx.Fail(w, err)
		return
	}
	s.setCookie(w, r, cookieDevice, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, s.auth.Sessions(sessionFrom(r.Context()).ID))
}

func (s *Server) handleEndOthers(w http.ResponseWriter, r *http.Request) {
	if err := s.auth.EndOtherSessions(s.client(r), sessionFrom(r.Context()).ID); err != nil {
		httpx.Fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleEndSession(w http.ResponseWriter, r *http.Request) {
	if err := s.auth.EndSession(s.client(r), sessionFrom(r.Context()).ID, r.PathValue("id")); err != nil {
		httpx.Fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

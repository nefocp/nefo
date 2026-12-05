package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/auth"
	"github.com/nefocp/nefo/internal/store"
	"github.com/nefocp/nefo/internal/validate"
	"github.com/nefocp/nefo/internal/version"
)

// authed is who made a request: a browser session (tokenHash) or an API key
// (key, see apikeys.go). For a key, user.Username also names the key, so
// the audit entries of the request show which key it was.
type authed struct {
	user      *store.User
	tokenHash string
	key       *store.APIKey
}

type authedHandler func(w http.ResponseWriter, r *http.Request, a *authed)

type userResponse struct {
	Username    string `json:"username"`
	TOTPEnabled bool   `json:"totp_enabled"`
}

func toUserResponse(u *store.User) userResponse {
	return userResponse{Username: u.Username, TOTPEnabled: u.TOTPEnabled}
}

func itoa(n int) string { return strconv.Itoa(n) }

// requireAuth only calls h for a request with a valid session cookie, or
// with a valid API key that allows the request (apikeys.go).
func (s *Server) requireAuth(h authedHandler) http.Handler { return s.authenticate(h, false) }

// sessionOnly is requireAuth for the routes an API key must never reach,
// even a full one: they answer a key with 403 api_key_forbidden.
func (s *Server) sessionOnly(h authedHandler) http.Handler { return s.authenticate(h, true) }

func (s *Server) authenticate(h authedHandler, sessionOnly bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A request with a Bearer token is never a cookie session.
		if token, ok := bearerToken(r); ok {
			s.serveWithKey(w, r, token, h, sessionOnly || sessionOnlyPath(r.URL.Path))
			return
		}
		a, err := s.session(r)
		if errors.Is(err, errNoSession) || errors.Is(err, store.ErrNotFound) {
			http.SetCookie(w, s.cookie("", -1))
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		h(w, r, a)
	})
}

// session returns the browser session of a request. Cookies do not tell
// ports apart, so a script on the database tools' port (same host) could
// set a panel_session cookie with a narrower path, which the browser sends
// first: every panel_session cookie is tried (at most four), so such a
// cookie can neither hide the real one nor plant a session.
func (s *Server) session(r *http.Request) (*authed, error) {
	err := errNoSession
	tried := 0
	for _, c := range r.Cookies() {
		if c.Name != auth.CookieName || c.Value == "" {
			continue
		}
		if tried++; tried > 4 {
			break
		}
		hash := auth.HashToken(c.Value)
		sess, serr := s.store.ValidSession(r.Context(), hash, s.now())
		if errors.Is(serr, store.ErrNotFound) {
			err = serr
			continue
		}
		if serr != nil {
			return nil, serr
		}
		u, err := s.store.UserByID(r.Context(), sess.UserID)
		if err != nil {
			return nil, err
		}
		return &authed{user: u, tokenHash: hash}, nil
	}
	return nil, err
}

func (s *Server) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     auth.CookieName,
		Value:    value,
		Path:     "/" + s.cfg.Entrance + "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   s.cfg.TLS.Enabled,
		SameSite: http.SameSiteStrictMode,
	}
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User) error {
	token, hash := auth.NewSessionToken()
	now := s.now()
	err := s.store.CreateSession(r.Context(), &store.Session{
		TokenHash: hash,
		UserID:    u.ID,
		CreatedAt: now,
		ExpiresAt: now.Add(auth.SessionTTL),
		IP:        clientIP(r),
		UserAgent: truncate(r.UserAgent(), 256),
	})
	if err != nil {
		return err
	}
	http.SetCookie(w, s.cookie(token, int(auth.SessionTTL.Seconds())))
	return nil
}

// checkTOTP verifies a code and refuses to accept the same code twice.
func (s *Server) checkTOTP(u *store.User, code string) bool {
	counter, ok := auth.VerifyTOTP(u.TOTPSecret, code, s.now())
	if !ok {
		return false
	}
	s.totpMu.Lock()
	defer s.totpMu.Unlock()
	if last, seen := s.totpUsed[u.ID]; seen && counter <= last {
		return false
	}
	s.totpUsed[u.ID] = counter
	return true
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	// A request with an API key never starts a session (and skipped the
	// X-Requested-With check).
	if _, ok := bearerToken(r); ok {
		writeError(w, http.StatusForbidden, "api_key_forbidden")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	// The password and the 2FA code are one attempt, reserved before the
	// slow check: attempts sent in parallel count before any has failed.
	at := s.beginAttempt(w, r)
	if at == nil {
		return
	}
	defer at.end(false)
	ctx, ip := r.Context(), clientIP(r)

	u, err := s.store.UserByName(ctx, req.Username)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.internalError(w, r, err)
		return
	}
	hash := ""
	if u != nil {
		hash = u.PasswordHash
	}
	ok, checked := s.passwordMatches(w, r, hash, req.Password)
	if !checked {
		return
	}
	if !ok {
		at.end(true)
		s.audit(ctx, req.Username, "login_failed", ip, "wrong username or password")
		writeError(w, http.StatusUnauthorized, "invalid_credentials")
		return
	}

	if u.TOTPEnabled {
		if strings.TrimSpace(req.Code) == "" {
			writeError(w, http.StatusUnauthorized, "totp_required")
			return
		}
		if !s.checkTOTP(u, req.Code) {
			at.end(true)
			s.audit(ctx, u.Username, "login_failed", ip, "wrong 2FA code")
			writeError(w, http.StatusUnauthorized, "invalid_totp")
			return
		}
	}

	at.end(false)
	s.limiter.Reset(limiterKey(ip))
	if err := s.startSession(w, r, u); err != nil {
		s.internalError(w, r, err)
		return
	}
	// Before the audit entry: the alert learns known addresses from it.
	s.monitor.PanelLogin(ctx, u.Username, ip)
	s.audit(ctx, u.Username, "login", ip, "")
	writeJSON(w, http.StatusOK, toUserResponse(u))
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, a *authed) {
	if err := s.store.DeleteSession(r.Context(), a.tokenHash); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.sessionsEnded.notify() // the session's terminals close (terminal.go)
	http.SetCookie(w, s.cookie("", -1))
	s.audit(r.Context(), a.user.Username, "logout", clientIP(r), "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, a *authed) {
	writeJSON(w, http.StatusOK, toUserResponse(a.user))
}

// Errors on authenticated forms use 403, not 401: the UI treats 401 as
// "signed out" and goes back to the login page.

// handleChangePassword sets a new password and signs out every session,
// this one included. The account's API keys are revoked too unless
// revoke_api_keys is false: whoever learned the old password may have made
// one.
func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Current    string `json:"current_password"`
		New        string `json:"new_password"`
		RevokeKeys *bool  `json:"revoke_api_keys"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	at := s.beginAttempt(w, r)
	if at == nil {
		return
	}
	defer at.end(false)
	ok, checked := s.passwordMatches(w, r, a.user.PasswordHash, req.Current)
	if !checked {
		return
	}
	if !ok {
		at.end(true)
		writeError(w, http.StatusForbidden, "invalid_password")
		return
	}
	at.end(false)
	if validate.Password(req.New) != nil {
		writeError(w, http.StatusBadRequest, "weak_password")
		return
	}
	hash, err := auth.HashPassword(req.New)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	revoke := req.RevokeKeys == nil || *req.RevokeKeys
	var revoked int64
	if revoke {
		revoked, err = s.store.SetPasswordAndRevokeKeys(r.Context(), a.user.ID, hash)
	} else {
		err = s.store.SetPassword(r.Context(), a.user.ID, hash)
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.sessionsEnded.notify() // every session ended: their terminals close
	http.SetCookie(w, s.cookie("", -1))
	detail := ""
	switch {
	case revoked == 1:
		detail = "1 API key revoked"
	case revoked > 1:
		detail = strconv.FormatInt(revoked, 10) + " API keys revoked"
	}
	s.audit(r.Context(), a.user.Username, "password_changed", clientIP(r), detail)
	writeJSON(w, http.StatusOK, map[string]any{"relogin": true, "keys_revoked": revoked})
}

func (s *Server) handleTOTPSetup(w http.ResponseWriter, r *http.Request, a *authed) {
	if a.user.TOTPEnabled {
		writeError(w, http.StatusConflict, "totp_already_enabled")
		return
	}
	secret := auth.NewTOTPSecret()
	if err := s.store.SetTOTP(r.Context(), a.user.ID, secret, false); err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"secret": secret,
		"uri":    auth.TOTPURI(version.AppName, a.user.Username, secret),
	})
}

func (s *Server) handleTOTPEnable(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	at := s.beginAttempt(w, r)
	if at == nil {
		return
	}
	defer at.end(false)
	if a.user.TOTPEnabled {
		writeError(w, http.StatusConflict, "totp_already_enabled")
		return
	}
	if a.user.TOTPSecret == "" {
		writeError(w, http.StatusBadRequest, "totp_not_setup")
		return
	}
	if !s.checkTOTP(a.user, req.Code) {
		at.end(true)
		writeError(w, http.StatusForbidden, "invalid_totp")
		return
	}
	if err := s.store.SetTOTP(r.Context(), a.user.ID, a.user.TOTPSecret, true); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "totp_enabled", clientIP(r), "")
	a.user.TOTPEnabled = true
	writeJSON(w, http.StatusOK, toUserResponse(a.user))
}

func (s *Server) handleTOTPDisable(w http.ResponseWriter, r *http.Request, a *authed) {
	var req struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if !a.user.TOTPEnabled {
		writeJSON(w, http.StatusOK, toUserResponse(a.user))
		return
	}
	if !s.confirmIdentity(w, r, a, req.Password, req.Code) {
		return
	}
	if err := s.store.SetTOTP(r.Context(), a.user.ID, "", false); err != nil {
		s.internalError(w, r, err)
		return
	}
	s.audit(r.Context(), a.user.Username, "totp_disabled", clientIP(r), "")
	a.user.TOTPEnabled = false
	writeJSON(w, http.StatusOK, toUserResponse(a.user))
}

// attempt is a sign-in attempt that beginAttempt reserved: a password or a
// two-factor code about to be checked.
type attempt struct {
	s     *Server
	key   string
	ended bool
}

// beginAttempt reserves an attempt for the client's address (an IPv6
// client by its /64) before the slow check, so attempts sent in parallel
// count before any of them has failed. It answers 429 and returns nil when
// the address is locked out (too_many_attempts), or when it already has
// as many attempts running as it has left before the lockout
// (sign_in_busy). The caller ends the attempt with end: end(true) records
// a failure; the first call counts, so a deferred end(false) is a no-op
// after it.
func (s *Server) beginAttempt(w http.ResponseWriter, r *http.Request) *attempt {
	key := limiterKey(clientIP(r))
	ok, locked, wait := s.limiter.Begin(key, s.now())
	if ok {
		return &attempt{s: s, key: key}
	}
	// Only in the journal, not the audit log, which a flood would fill:
	// fail2ban's panel jail counts these, and bans an address that keeps
	// trying while it is locked out.
	s.log.Info("audit", "user", "", "action", "login_blocked", "ip", clientIP(r))
	code := "too_many_attempts"
	if !locked {
		code = "sign_in_busy"
	}
	secs := int((wait + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", itoa(secs))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": code, "retry_after": secs})
	return nil
}

func (at *attempt) end(failed bool) {
	if at.ended {
		return
	}
	at.ended = true
	at.s.limiter.Done(at.key, failed, at.s.now())
}

// passwordMatches checks pw against hash ("" for an unknown account) in
// one of the few password-check slots (auth.VerifyPassword). checked is
// false when it answered the request instead: 429 sign_in_busy when the
// slots stayed busy, nothing when the client went away.
func (s *Server) passwordMatches(w http.ResponseWriter, r *http.Request, hash, pw string) (ok, checked bool) {
	ok, err := auth.VerifyPassword(r.Context(), hash, pw)
	if errors.Is(err, auth.ErrBusy) {
		// Not login_blocked: this address did nothing wrong; others keep
		// the server busy.
		s.log.Info("audit", "user", "", "action", "login_busy", "ip", clientIP(r))
		w.Header().Set("Retry-After", "2")
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "sign_in_busy", "retry_after": 2})
		return false, false
	}
	if err != nil {
		return false, false // the request's context ended
	}
	return ok, true
}

// confirmIdentity checks the signed-in user's password, and a current
// two-factor code when 2FA is on, before a sensitive change (a new API
// key, turning 2FA off), as one rate-limited attempt. It answers the
// request (403 invalid_password or invalid_totp, or 429) and returns false
// when they do not match.
func (s *Server) confirmIdentity(w http.ResponseWriter, r *http.Request, a *authed, password, code string) bool {
	at := s.beginAttempt(w, r)
	if at == nil {
		return false
	}
	defer at.end(false)
	ok, checked := s.passwordMatches(w, r, a.user.PasswordHash, password)
	if !checked {
		return false
	}
	if !ok {
		at.end(true)
		writeError(w, http.StatusForbidden, "invalid_password")
		return false
	}
	if a.user.TOTPEnabled && !s.checkTOTP(a.user, code) {
		at.end(true)
		writeError(w, http.StatusForbidden, "invalid_totp")
		return false
	}
	return true
}

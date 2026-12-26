package web

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"rsc.io/qr"
)

const (
	MinPasswordLength = 12

	sessionMaxAge = 30 * 24 * time.Hour // sign in again after this, always
	sessionIdle   = 7 * 24 * time.Hour  // or after this long unused

	maxFailures   = 5
	failureWindow = 15 * time.Minute

	keyTOTP        = "totp_secret"
	keyTOTPPending = "totp_pending"
	keyTOTPLast    = "totp_last_step" // last accepted step, so a code works once
)

// auth is single-user sign-in: one password from the environment, an
// optional authenticator code, and server-side sessions.
type auth struct {
	store    Store
	passHash [32]byte
	secure   bool // https: Secure cookie with the __Host- prefix
	ipHeader string
	now      func() time.Time

	mu       sync.Mutex // guards failures and makes a sign-in attempt atomic
	failures map[string][]time.Time
}

func (a *auth) passwordOK(password string) bool {
	h := sha256.Sum256([]byte(password))
	return subtle.ConstantTimeCompare(h[:], a.passHash[:]) == 1
}

// tokenHash is what the database keeps for a cookie. Keying it with the
// password means changing the password signs out every session.
func (a *auth) tokenHash(token string) string {
	m := hmac.New(sha256.New, a.passHash[:])
	m.Write([]byte(token))
	return hex.EncodeToString(m.Sum(nil))
}

func (a *auth) cookieName() string {
	if a.secure {
		return "__Host-wisexpense"
	}
	return "wisexpense"
}

func (a *auth) setCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: a.cookieName(), Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteStrictMode,
	})
}

func (a *auth) startSession(w http.ResponseWriter, r *http.Request) error {
	raw := make([]byte, 32)
	rand.Read(raw) // never fails: crypto/rand aborts the program instead
	token := base64.RawURLEncoding.EncodeToString(raw)
	now := a.now()
	if err := a.store.DeleteSessionsBefore(r.Context(), now.Add(-sessionMaxAge)); err != nil {
		return err
	}
	if err := a.store.CreateSession(r.Context(), a.tokenHash(token), now); err != nil {
		return err
	}
	a.setCookie(w, token, int(sessionMaxAge.Seconds()))
	return nil
}

func (a *auth) signedIn(r *http.Request) (bool, error) {
	c, err := r.Cookie(a.cookieName())
	if err != nil {
		return false, nil
	}
	hash, now := a.tokenHash(c.Value), a.now()
	created, seen, ok, err := a.store.Session(r.Context(), hash)
	if err != nil || !ok {
		return false, err
	}
	if now.Sub(created) >= sessionMaxAge || now.Sub(seen) >= sessionIdle {
		return false, a.store.DeleteSession(r.Context(), hash)
	}
	if now.Sub(seen) > time.Hour {
		return true, a.store.TouchSession(r.Context(), hash, now)
	}
	return true, nil
}

// client identifies who is asking, for counting failed sign-ins. IPv6
// callers are grouped by /64, since one machine controls a whole block.
func (a *auth) client(r *http.Request) string {
	s := ""
	if a.ipHeader != "" {
		s = strings.TrimSpace(r.Header.Get(a.ipHeader))
	}
	if s == "" {
		s, _, _ = net.SplitHostPort(r.RemoteAddr)
	}
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return "unknown"
	}
	if ip = ip.Unmap(); ip.Is6() {
		p, _ := ip.WithZone("").Prefix(64)
		return p.String()
	}
	return ip.String()
}

// blocked reports whether who has used up its failures. Callers hold a.mu.
func (a *auth) blocked(who string) bool {
	cutoff := a.now().Add(-failureWindow)
	for k, times := range a.failures {
		for len(times) > 0 && times[0].Before(cutoff) {
			times = times[1:]
		}
		if len(times) == 0 {
			delete(a.failures, k)
		} else {
			a.failures[k] = times
		}
	}
	return len(a.failures[who]) >= maxFailures
}

var (
	errTooMany      = &apiError{http.StatusTooManyRequests, "too_many_attempts", "Too many failed attempts. Try again in 15 minutes."}
	errPassword     = &apiError{http.StatusUnauthorized, "bad_password", "That password isn't right."}
	errCodeRequired = &apiError{http.StatusUnauthorized, "code_required", "Enter the 6-digit code from your authenticator app."}
	errCode         = &apiError{http.StatusUnauthorized, "bad_code", "That code isn't right, or it was already used."}
)

// verify checks the password and, when two-factor is on, the code. Failures
// count against the caller's address.
func (a *auth) verify(r *http.Request, password, code string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	who := a.client(r)
	if a.blocked(who) {
		return errTooMany
	}
	fail := func(err error) error {
		a.failures[who] = append(a.failures[who], a.now())
		slog.Warn("failed sign-in", "client", who)
		return err
	}
	if !a.passwordOK(password) {
		return fail(errPassword)
	}
	secret, err := a.store.Setting(r.Context(), keyTOTP)
	if err != nil {
		return err
	}
	if secret != "" {
		if strings.TrimSpace(code) == "" {
			return errCodeRequired
		}
		ok, err := a.useCode(r.Context(), secret, code)
		if err != nil {
			return err
		}
		if !ok {
			return fail(errCode)
		}
	}
	delete(a.failures, who)
	return nil
}

// useCode accepts a code at most once.
func (a *auth) useCode(ctx context.Context, secret, code string) (bool, error) {
	step, ok := matchTOTP(secret, code, a.now())
	if !ok {
		return false, nil
	}
	v, err := a.store.Setting(ctx, keyTOTPLast)
	if err != nil {
		return false, err
	}
	if last, _ := strconv.ParseInt(v, 10, 64); step <= last {
		return false, nil
	}
	return true, a.store.SetSetting(ctx, keyTOTPLast, strconv.FormatInt(step, 10))
}

// --- handlers ---

func (s *Server) session(w http.ResponseWriter, r *http.Request) error {
	ok, err := s.auth.signedIn(r)
	if err != nil {
		return err
	}
	return reply(w, map[string]bool{"signed_in": ok})
}

type credentials struct {
	Password string `json:"password"`
	Code     string `json:"code"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) error {
	var in credentials
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.auth.verify(r, in.Password, in.Code); err != nil {
		return err
	}
	if err := s.auth.startSession(w, r); err != nil {
		return err
	}
	return reply(w, map[string]bool{"signed_in": true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) error {
	if c, err := r.Cookie(s.auth.cookieName()); err == nil {
		if err := s.store.DeleteSession(r.Context(), s.auth.tokenHash(c.Value)); err != nil {
			return err
		}
	}
	s.auth.setCookie(w, "", -1)
	return reply(w, map[string]bool{"signed_in": false})
}

func (s *Server) logoutAll(w http.ResponseWriter, r *http.Request) error {
	if err := s.store.DeleteAllSessions(r.Context()); err != nil {
		return err
	}
	s.auth.setCookie(w, "", -1)
	return reply(w, map[string]bool{"signed_in": false})
}

// twoFactorSetup creates a secret that only takes effect once a code from
// it is confirmed.
func (s *Server) twoFactorSetup(w http.ResponseWriter, r *http.Request) error {
	if on, err := s.store.Setting(r.Context(), keyTOTP); err != nil {
		return err
	} else if on != "" {
		return &apiError{http.StatusConflict, "already_on", "Two-factor sign-in is already on."}
	}
	secret := newTOTPSecret()
	if err := s.store.SetSetting(r.Context(), keyTOTPPending, secret); err != nil {
		return err
	}
	uri := "otpauth://totp/WiseXpense?" + url.Values{"secret": {secret}, "issuer": {"WiseXpense"}}.Encode()
	code, err := qr.Encode(uri, qr.M)
	if err != nil {
		return err
	}
	return reply(w, map[string]string{
		"secret": secret, "uri": uri,
		"qr": "data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG()),
	})
}

func (s *Server) twoFactorEnable(w http.ResponseWriter, r *http.Request) error {
	var in credentials
	if err := decode(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	// While two-factor is off this checks the password; once on, a code too,
	// so an existing secret can't be swapped with the password alone.
	if err := s.auth.verify(r, in.Password, ""); err != nil {
		return err
	}
	pending, err := s.store.Setting(ctx, keyTOTPPending)
	if err != nil {
		return err
	}
	if pending == "" {
		return badRequest("Start two-factor setup again.")
	}
	s.auth.mu.Lock()
	ok, err := s.auth.useCode(ctx, pending, in.Code)
	s.auth.mu.Unlock()
	if err != nil {
		return err
	}
	if !ok {
		return badRequest("That code doesn't match. Check your phone's clock and try the next code.")
	}
	if err := s.store.SetSetting(ctx, keyTOTP, pending); err != nil {
		return err
	}
	if err := s.store.DeleteSetting(ctx, keyTOTPPending); err != nil {
		return err
	}
	return reply(w, map[string]bool{"two_factor": true})
}

func (s *Server) twoFactorDisable(w http.ResponseWriter, r *http.Request) error {
	var in credentials
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.auth.verify(r, in.Password, in.Code); err != nil {
		return err
	}
	if err := s.store.DeleteSetting(r.Context(), keyTOTP); err != nil {
		return err
	}
	return reply(w, map[string]bool{"two_factor": false})
}

// ResetTwoFactor turns two-factor off, for a lost phone.
func ResetTwoFactor(ctx context.Context, st Store) error {
	return errors.Join(st.DeleteSetting(ctx, keyTOTP), st.DeleteSetting(ctx, keyTOTPPending))
}

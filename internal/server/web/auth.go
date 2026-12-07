// Package web is the web UI for parents (spec 7.2): rendered on the
// server, in English or German, usable on a phone.
//
// Each request is rendered in the language from the zeitly_lang cookie (set
// by the switcher in the layout), else from the browser's Accept-Language,
// else in English. Texts live in internal/i18n under web.* keys.
package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/server/store"
)

// argon2id parameters: 64 MiB, 3 passes, 2 threads.
const (
	argonMem     = 64 * 1024
	argonTime    = 3
	argonThreads = 2
	argonKeyLen  = 32
)

// HashPassword returns an argon2id hash in PHC format.
func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMem, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMem, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// CheckPassword checks a password against a hash from HashPassword.
func CheckPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	b64 := base64.RawStdEncoding
	salt, err1 := b64.DecodeString(parts[4])
	want, err2 := b64.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

const (
	sessionCookie = "zeitly_session"
	csrfCookie    = "zeitly_csrf"        // for forms before login
	sessionTTL    = 30 * 24 * time.Hour  // unused for this long, a session ends
	sessionMax    = 180 * 24 * time.Hour // and after this long in any case
	sessionTouch  = time.Hour            // how often last use and expiry are written
)

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

type ctxKey struct{}

// SessionFrom returns the session of a protected request.
func SessionFrom(r *http.Request) (store.Session, bool) {
	s, ok := r.Context().Value(ctxKey{}).(store.Session)
	return s, ok
}

// cookieName adds the __Host- prefix over HTTPS: such a cookie is only
// accepted with Secure, Path=/ and no Domain, so neither plain HTTP nor a
// sibling host can set or overwrite it. Over plain HTTP (home network
// without the proxy) the bare name is used.
func (s *Server) cookieName(r *http.Request, base string) string {
	if s.Guard.IsHTTPS(r) {
		return "__Host-" + base
	}
	return base
}

func (s *Server) session(r *http.Request) (store.Session, bool) {
	c, err := r.Cookie(s.cookieName(r, sessionCookie))
	if err != nil || c.Value == "" {
		return store.Session{}, false
	}
	now := s.now()
	se, err := s.Store.SessionByToken(hashToken(c.Value), now)
	if err != nil {
		return store.Session{}, false
	}
	if now.Sub(se.LastSeen) >= sessionTouch {
		exp := now.Add(sessionTTL)
		if limit := se.Created.Add(sessionMax); se.Created.Unix() > 0 && exp.After(limit) {
			exp = limit
		}
		if err := s.Store.TouchSession(se.ID, now, exp); err == nil {
			se.LastSeen, se.Expires = now, exp
		}
	}
	return se, true
}

func sameToken(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// RequireAdmin protects next: without any admin it redirects to the setup,
// without a session to the login. POST needs the session's CSRF token.
func (s *Server) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n, err := s.Store.AdminCount(); err != nil {
			s.fail(w, r, err)
			return
		} else if n == 0 {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		se, ok := s.session(r)
		if !ok {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if !sameToken(r.FormValue("csrf"), se.CSRF) && !sameToken(r.Header.Get("X-CSRF-Token"), se.CSRF) {
				http.Error(w, requestLang(r).T("web.err.form_expired"), http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, se)))
	})
}

// anonCSRF returns the token for forms before login (cookie).
func (s *Server) anonCSRF(w http.ResponseWriter, r *http.Request) string {
	name := s.cookieName(r, csrfCookie)
	if c, err := r.Cookie(name); err == nil && len(c.Value) == 32 {
		return c.Value
	}
	t := randomHex(16)
	http.SetCookie(w, &http.Cookie{Name: name, Value: t, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.Guard.IsHTTPS(r)})
	return t
}

func (s *Server) anonCSRFOK(r *http.Request) bool {
	c, err := r.Cookie(s.cookieName(r, csrfCookie))
	return err == nil && sameToken(r.FormValue("csrf"), c.Value)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, adminID int64) error {
	tok := randomHex(32)
	exp := s.now().Add(sessionTTL)
	if err := s.Store.CreateSession(hashToken(tok), adminID, randomHex(16), exp, s.now(), r.UserAgent()); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: s.cookieName(r, sessionCookie), Value: tok, Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.Guard.IsHTTPS(r),
	})
	return nil
}

type authPage struct {
	CSRF  string
	Name  string
	Error string
	Code  string // setup code from the server log (setup from outside)
}

// setup creates the first parent login. It also stores the language of
// this browser as the server language (push notifications), since the
// person setting up zeitly is the one who will receive them.
func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	if n, err := s.Store.AdminCount(); err != nil {
		s.fail(w, r, err)
		return
	} else if n > 0 {
		http.NotFound(w, r)
		return
	}
	// Nobody on the internet may claim a fresh installation: the setup runs
	// only from the home network, or with the code from the server log.
	code := r.FormValue("code")
	if !s.Guard.FromHomeNetwork(r) && !sameToken(code, s.SetupCode) {
		http.Error(w, l.T("web.setup.home_only"), http.StatusForbidden)
		return
	}
	page := authPage{CSRF: s.anonCSRF(w, r), Code: code}
	if r.Method == http.MethodPost {
		if !s.anonCSRFOK(r) {
			http.Error(w, l.T("web.err.form_expired"), http.StatusForbidden)
			return
		}
		page.Name = strings.TrimSpace(r.FormValue("name"))
		pw := r.FormValue("password")
		switch {
		case page.Name == "":
			page.Error = l.T("web.setup.name_missing")
		case len(pw) < 8:
			page.Error = l.T("web.setup.pw_short")
		case pw != r.FormValue("password2"):
			page.Error = l.T("web.setup.pw_mismatch")
		default:
			hash, err := HashPassword(pw)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			id, err := s.Store.CreateAdmin(page.Name, hash)
			if err == nil {
				err = s.initLanguage(l)
			}
			if err == nil {
				err = s.startSession(w, r, id)
			}
			if err != nil {
				s.fail(w, r, err)
				return
			}
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}
	s.render(w, r, "setup", page)
}

// initLanguage sets the server language unless one is already set (for
// example by migration 003 or an earlier setup that was interrupted).
func (s *Server) initLanguage(l i18n.Lang) error {
	if v, err := s.Store.Setting(store.SettingLanguage); err != nil || v != "" {
		return err
	}
	return s.Store.SetSetting(store.SettingLanguage, string(l))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if n, err := s.Store.AdminCount(); err == nil && n == 0 {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	page := authPage{CSRF: s.anonCSRF(w, r)}
	if r.Method == http.MethodPost {
		l := requestLang(r)
		if !s.anonCSRFOK(r) {
			http.Error(w, l.T("web.err.form_expired"), http.StatusForbidden)
			return
		}
		page.Name = strings.TrimSpace(r.FormValue("name"))
		ip, ipOK := s.Guard.ClientIP(r)
		if !ipOK {
			proxyHeaderWarning.Do(func() {
				log.Printf("web: request through the trusted proxy without X-Forwarded-For; all its clients share one login throttle")
			})
		}
		keys := []string{"ip:" + ip.String(), "name:" + strings.ToLower(page.Name)}
		if wait := s.Guard.Blocked(keys...); wait > 0 {
			page.Error = l.T("web.login.throttled", int((wait+time.Second-1)/time.Second))
			w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
			w.WriteHeader(http.StatusTooManyRequests)
			s.render(w, r, "login", page)
			return
		}
		a, err := s.Store.AdminByName(page.Name)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, r, err)
			return
		}
		hash := dummyHash() // same run time as for a known name
		if err == nil {
			hash = a.PasswordHash
		}
		valid, ok := s.Guard.CheckPassword(r.Context(), func() bool { return CheckPassword(hash, r.FormValue("password")) })
		if !ok {
			http.Error(w, l.T("web.login.busy"), http.StatusServiceUnavailable)
			return
		}
		if err == nil && valid {
			s.Guard.Succeeded(keys...)
			if err := s.startSession(w, r, a.ID); err != nil {
				s.fail(w, r, err)
				return
			}
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		s.Guard.Failed(keys...)
		log.Printf("web: failed login for %q from %s", page.Name, ip)
		page.Error = l.T("web.login.failed")
		w.WriteHeader(http.StatusUnauthorized)
	}
	s.render(w, r, "login", page)
}

var proxyHeaderWarning sync.Once

var dummyHash = sync.OnceValue(func() string { h, _ := HashPassword("zeitly"); return h })

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	name := s.cookieName(r, sessionCookie)
	if c, err := r.Cookie(name); err == nil {
		_ = s.Store.DeleteSession(hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, Secure: s.Guard.IsHTTPS(r)})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

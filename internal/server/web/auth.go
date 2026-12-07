// Package web is the web UI for parents (spec 7.2): rendered on the
// server, in English or German, usable on a phone.
//
// Each request is rendered in the language from the zeitly_lang cookie (set
// by the switcher in the layout), else from the browser's Accept-Language,
// else in English. Texts live in internal/i18n under web.* keys.
package web

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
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

// initLanguage sets the server language unless one is already set (for
// example by migration 003 or an earlier setup that was interrupted).
func (s *Server) initLanguage(l i18n.Lang) error {
	if v, err := s.Store.Setting(store.SettingLanguage); err != nil || v != "" {
		return err
	}
	return s.Store.SetSetting(store.SettingLanguage, string(l))
}

var proxyHeaderWarning sync.Once

var dummyHash = sync.OnceValue(func() string { h, _ := HashPassword("zeitly"); return h })

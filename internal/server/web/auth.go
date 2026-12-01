// Package web ist das Web-UI für die Eltern (Spec 7.2): serverseitig
// gerendert, Deutsch, auch am Handy nutzbar.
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
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/steviee/zeitly/internal/server/store"
)

// argon2id-Parameter: 64 MiB, 3 Durchläufe, 2 Threads.
const (
	argonMem     = 64 * 1024
	argonTime    = 3
	argonThreads = 2
	argonKeyLen  = 32
)

// HashPassword liefert einen argon2id-Hash im PHC-Format.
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

// CheckPassword prüft ein Passwort gegen einen Hash aus HashPassword.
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
	csrfCookie    = "zeitly_csrf" // für Formulare vor der Anmeldung
	sessionTTL    = 30 * 24 * time.Hour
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

// SessionFrom liefert die Sitzung einer geschützten Anfrage.
func SessionFrom(r *http.Request) (store.Session, bool) {
	s, ok := r.Context().Value(ctxKey{}).(store.Session)
	return s, ok
}

func (s *Server) session(r *http.Request) (store.Session, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return store.Session{}, false
	}
	se, err := s.Store.SessionByToken(hashToken(c.Value), s.now())
	return se, err == nil
}

func sameToken(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// RequireAdmin schützt next: ohne Admin geht es zur Einrichtung, ohne
// Sitzung zur Anmeldung. POST braucht das CSRF-Token der Sitzung.
func (s *Server) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n, err := s.Store.AdminCount(); err != nil {
			s.fail(w, err)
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
				http.Error(w, "Formular abgelaufen. Bitte Seite neu laden.", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, se)))
	})
}

// anonCSRF liefert das Token für Formulare vor der Anmeldung (Cookie).
func (s *Server) anonCSRF(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookie); err == nil && len(c.Value) == 32 {
		return c.Value
	}
	t := randomHex(16)
	http.SetCookie(w, &http.Cookie{Name: csrfCookie, Value: t, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	return t
}

func anonCSRFOK(r *http.Request) bool {
	c, err := r.Cookie(csrfCookie)
	return err == nil && sameToken(r.FormValue("csrf"), c.Value)
}

func (s *Server) startSession(w http.ResponseWriter, adminID int64) error {
	tok := randomHex(32)
	exp := s.now().Add(sessionTTL)
	if err := s.Store.CreateSession(hashToken(tok), adminID, randomHex(16), exp); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: tok, Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	return nil
}

type authPage struct {
	CSRF  string
	Name  string
	Error string
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	if n, err := s.Store.AdminCount(); err != nil {
		s.fail(w, err)
		return
	} else if n > 0 {
		http.NotFound(w, r)
		return
	}
	page := authPage{CSRF: s.anonCSRF(w, r)}
	if r.Method == http.MethodPost {
		if !anonCSRFOK(r) {
			http.Error(w, "Formular abgelaufen. Bitte Seite neu laden.", http.StatusForbidden)
			return
		}
		page.Name = strings.TrimSpace(r.FormValue("name"))
		pw := r.FormValue("password")
		switch {
		case page.Name == "":
			page.Error = "Bitte einen Namen angeben."
		case len(pw) < 8:
			page.Error = "Das Passwort braucht mindestens 8 Zeichen."
		case pw != r.FormValue("password2"):
			page.Error = "Die Passwörter stimmen nicht überein."
		default:
			hash, err := HashPassword(pw)
			if err != nil {
				s.fail(w, err)
				return
			}
			id, err := s.Store.CreateAdmin(page.Name, hash)
			if err == nil {
				err = s.startSession(w, id)
			}
			if err != nil {
				s.fail(w, err)
				return
			}
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}
	s.render(w, r, "setup", page)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if n, err := s.Store.AdminCount(); err == nil && n == 0 {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	page := authPage{CSRF: s.anonCSRF(w, r)}
	if r.Method == http.MethodPost {
		if !anonCSRFOK(r) {
			http.Error(w, "Formular abgelaufen. Bitte Seite neu laden.", http.StatusForbidden)
			return
		}
		page.Name = strings.TrimSpace(r.FormValue("name"))
		a, err := s.Store.AdminByName(page.Name)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			s.fail(w, err)
			return
		}
		if err == nil && CheckPassword(a.PasswordHash, r.FormValue("password")) {
			if err := s.startSession(w, a.ID); err != nil {
				s.fail(w, err)
				return
			}
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		if err != nil {
			CheckPassword(dummyHash(), r.FormValue("password")) // gleiche Laufzeit wie bei bekanntem Namen
		}
		page.Error = "Anmeldung fehlgeschlagen"
		w.WriteHeader(http.StatusUnauthorized)
	}
	s.render(w, r, "login", page)
}

var dummyHash = sync.OnceValue(func() string { h, _ := HashPassword("zeitly"); return h })

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = s.Store.DeleteSession(hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

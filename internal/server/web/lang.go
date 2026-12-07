package web

import (
	"net/http"
	"time"

	"github.com/steviee/zeitly/internal/i18n"
)

// langCookie holds the language picked in the switcher. It overrides the
// browser's Accept-Language header.
const langCookie = "zeitly_lang"

// requestLang returns the UI language of a request: the zeitly_lang cookie
// if it names a supported language, otherwise the best match from
// Accept-Language, otherwise English.
func requestLang(r *http.Request) i18n.Lang {
	if c, err := r.Cookie(langCookie); err == nil {
		if l := i18n.Lang(c.Value); i18n.Valid(l) {
			return l
		}
	}
	return i18n.FromAcceptLanguage(r.Header.Get("Accept-Language"))
}

func (s *Server) setLangCookie(w http.ResponseWriter, r *http.Request, l i18n.Lang) {
	http.SetCookie(w, &http.Cookie{
		Name: langCookie, Value: string(l), Path: "/", MaxAge: int((365 * 24 * time.Hour).Seconds()),
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.Guard.IsHTTPS(r),
	})
}

package web

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/store"
	"github.com/steviee/zeitly/internal/server/webapp"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Server is the web UI.
type Server struct {
	Store *store.Store
	Now   func() time.Time
	// Extra is mounted below / before the login check applies (e.g. /a/ for ntfy).
	Extra map[string]http.Handler
	// Wizard is the "Add computer" wizard; nil: disabled.
	Wizard *Wizard
	SSHKey string // the server's authorized_keys line
	// Guard knows the reverse proxy and throttles logins; nil: a default
	// without trusted proxies.
	Guard *Guard
	// SetupCode allows the first setup from outside the home network
	// (printed in the server log while no parent exists). Empty: only
	// from the home network.
	SetupCode string
	// OnChange is called after a logged-in parent or an ntfy action link
	// may have changed something (any successful request but GET and HEAD
	// in the UI, every successful request under Extra), so the agents can
	// fetch it right away. nil: nothing.
	OnChange func()
	// Live wakes the parent app's event streams (GET /api/v1/events). It is
	// kicked together with OnChange and by whoever else changes what the
	// app shows (agent syncs). nil: the stream only sends keep-alives.
	Live *api.Hub
	// pages holds the parsed templates per language and page name. Each
	// language gets its own set so that the template functions (t, dur,
	// eventText, …) are bound to it at parse time.
	pages map[i18n.Lang]map[string]*template.Template
	mux   *http.ServeMux
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Handler builds all routes.
func (s *Server) Handler() http.Handler {
	s.parse()
	if s.Guard == nil {
		s.Guard = &Guard{}
	}
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /setup", s.setup)
	mux.HandleFunc("POST /setup", s.setup)
	mux.HandleFunc("GET /login", s.login)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("GET /lang/{lang}", s.setLang)
	mux.Handle(apiPrefix, s.changes(s.apiHandler(), false))
	app, _ := webapp.New(nil)
	mux.Handle(webapp.Prefix+"/", app)
	mux.Handle("GET "+webapp.Prefix, http.RedirectHandler(webapp.Prefix+"/", http.StatusFound))
	for p, h := range s.Extra {
		mux.Handle(p, s.changes(h, true))
	}

	prot := http.NewServeMux()
	prot.HandleFunc("POST /logout", s.logout)
	s.pageRoutes(prot)
	if s.Wizard != nil {
		s.Wizard.routes(s, prot)
	}
	mux.Handle("/", s.RequireAdmin(s.changes(prot, false)))
	s.mux = mux
	return s.securityHeaders(mux)
}

// changes calls OnChange after a successful request that may have changed
// something: every method but GET and HEAD, or every method with always.
func (s *Server) changes(next http.Handler, always bool) http.Handler {
	if s.OnChange == nil && s.Live == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if rec.status < 400 && (always || (r.Method != http.MethodGet && r.Method != http.MethodHead)) {
			if s.OnChange != nil {
				s.OnChange()
			}
			if s.Live != nil {
				s.Live.Kick()
			}
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		if s.Guard.IsHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

// funcs returns the template functions bound to language l.
func funcs(l i18n.Lang) template.FuncMap {
	return template.FuncMap{
		// t translates a key; n picks the plural form for count n.
		"t": l.T,
		"n": l.N,
		// th is t for catalog texts that contain markup (<code>, <strong>).
		// Arguments are HTML-escaped, the catalog text itself is trusted.
		"th": func(key string, args ...any) template.HTML { return template.HTML(l.T(key, escapeArgs(args)...)) },
		// nh is n with the same escaping as th.
		"nh": func(key string, n int, args ...any) template.HTML {
			return template.HTML(l.N(key, n, escapeArgs(args)...))
		},
		"dur":     func(n int) string { return fmtMin(l, n) },
		"clock":   func(t time.Time) string { return t.Format("15:04") },
		"date":    func(t time.Time) string { return t.Format(l.T("web.fmt.date")) },
		"weekday": func(t time.Time) string { return l.T(fmt.Sprintf("web.weekday.%d", t.Weekday())) },
		"datetime": func(t time.Time) string {
			if t.IsZero() {
				return l.T("web.never")
			}
			return t.Format(l.T("web.fmt.datetime"))
		},
		"pct": func(n, max int) int {
			if max <= 0 {
				return 0
			}
			p := n * 100 / max
			if p > 100 {
				p = 100
			}
			return p
		},
		"deref": func(p *int) int {
			if p == nil {
				return 0
			}
			return *p
		},
		"derefID": func(p *int64) int64 {
			if p == nil {
				return 0
			}
			return *p
		},
		"join": strings.Join,
		"add":  func(a, b int) int { return a + b },
		"div": func(a, b int) int {
			if b == 0 {
				return 0
			}
			return a / b
		},
		"partLabel":  func(p string) string { return partName(l, p) },
		"partState":  func(st string) string { return l.T("web.partstate." + st) },
		"statusText": func(status string, until *time.Time) string { return statusText(l, status, until) },
		"eventText":  func(e store.Event) string { return eventText(l, e) },
		"personName": personName,
	}
}

func escapeArgs(args []any) []any {
	out := make([]any, len(args))
	for i, a := range args {
		if s, ok := a.(string); ok {
			a = template.HTMLEscapeString(s)
		}
		out[i] = a
	}
	return out
}

// fmtMin formats minutes as "1 h 20 min".
func fmtMin(l i18n.Lang, n int) string {
	if n < 60 {
		return l.T("server.dur.min", n)
	}
	if n%60 == 0 {
		return l.T("server.dur.h", n/60)
	}
	return l.T("server.dur.hmin", n/60, n%60)
}

func (s *Server) parse() {
	if s.pages != nil {
		return
	}
	entries, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		panic(err)
	}
	s.pages = map[i18n.Lang]map[string]*template.Template{}
	for _, l := range i18n.All {
		s.pages[l] = map[string]*template.Template{}
		for _, e := range entries {
			name := strings.TrimSuffix(strings.TrimPrefix(e, "templates/"), ".html")
			if name == "layout" {
				continue
			}
			t := template.Must(template.New("layout.html").Funcs(funcs(l)).ParseFS(templateFS, "templates/layout.html", e))
			s.pages[l][name] = t
		}
	}
}

// pageData wraps the data of every page.
type pageData struct {
	Title   string
	Nav     string
	CSRF    string
	Admin   string
	Flash   string
	Partial bool
	Lang    i18n.Lang   // language of this response, for <html lang>
	Langs   []i18n.Lang // choices for the language switcher
	Path    string      // current path, where the switcher returns to
	Data    any
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data any) {
	s.parse()
	l := requestLang(r)
	t, ok := s.pages[l][name]
	if !ok {
		s.fail(w, r, fmt.Errorf("template %s is missing", name))
		return
	}
	pd := pageData{Data: data, Nav: name, Flash: r.URL.Query().Get("ok"),
		Title: l.T("web.title." + name), Lang: l, Langs: i18n.All, Path: r.URL.Path}
	if se, ok := SessionFrom(r); ok {
		pd.CSRF, pd.Admin = se.CSRF, se.AdminName
	}
	if a, ok := data.(authPage); ok {
		pd.CSRF = a.CSRF
	}
	pd.Partial = r.URL.Query().Get("partial") == "1"
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Language", string(l))
	w.Header().Add("Vary", "Accept-Language, Cookie")
	tmpl := "layout.html"
	if pd.Partial {
		tmpl = "content"
	}
	if err := t.ExecuteTemplate(w, tmpl, pd); err != nil {
		log.Printf("web: %s: %v", name, err)
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("web: %v", err)
	http.Error(w, requestLang(r).T("web.err.internal"), http.StatusInternalServerError)
}

// redirect sends the browser to to, with ok as the flash message. Flash
// texts are translated by the caller, in the language of the request.
func redirect(w http.ResponseWriter, r *http.Request, to, ok string) {
	if ok != "" {
		sep := "?"
		if strings.Contains(to, "?") {
			sep = "&"
		}
		to += sep + "ok=" + urlQueryEscape(ok)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

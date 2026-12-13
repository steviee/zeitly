package web

import (
	"net/http"
	"time"

	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/store"
	"github.com/steviee/zeitly/internal/server/webapp"
)

// Server is the web side: the parent app and its JSON API.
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
	// in the API, every successful request under Extra), so the agents can
	// fetch it right away. nil: nothing.
	OnChange func()
	// Live wakes the parent app's event streams (GET /api/v1/events). It is
	// kicked together with OnChange and by whoever else changes what the
	// app shows (agent syncs). nil: the stream only sends keep-alives.
	Live *api.Hub
	mux  *http.ServeMux
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Handler builds all routes: the JSON API, the ntfy action links (Extra)
// and the parent app for everything else.
func (s *Server) Handler() http.Handler {
	if s.Guard == nil {
		s.Guard = &Guard{}
	}
	mux := http.NewServeMux()
	mux.Handle(apiPrefix, s.changes(s.apiHandler(), false))
	for p, h := range s.Extra {
		mux.Handle(p, s.changes(h, true))
	}
	app, _ := webapp.New(nil)
	mux.Handle("/", app)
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
		s.Guard.UntrustedProxy(r) // logs once if ZEITLY_TRUSTED_PROXY seems to be missing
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

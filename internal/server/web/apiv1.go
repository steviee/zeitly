package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/server/store"
)

// The JSON API for the parent app (PWA spec 5): same origin, session
// cookie, documented in docs/api/openapi.yaml.
//
// CSRF: a state-changing request must carry a JSON body
// (Content-Type: application/json), which a cross-site form cannot send
// and a cross-site fetch cannot send without a CORS preflight this server
// never answers; a present Origin or Sec-Fetch-Site must say same origin.

const apiPrefix = "/api/v1/"

// apiError is the body of every error answer.
type apiError struct {
	Error   string `json:"error"`   // a stable code
	Message string `json:"message"` // a sentence in the request's language
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// apiFail answers with an error code and its text (key web.api.err.<code>).
func apiFail(w http.ResponseWriter, r *http.Request, status int, code string, args ...any) {
	writeJSON(w, status, apiError{Error: code, Message: requestLang(r).T("web.api.err."+code, args...)})
}

func (s *Server) apiInternal(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("api/v1: %s %s: %v", r.Method, r.URL.Path, err)
	apiFail(w, r, http.StatusInternalServerError, "internal")
}

func (s *Server) apiNotFoundOr(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		apiFail(w, r, http.StatusNotFound, "not_found")
		return
	}
	s.apiInternal(w, r, err)
}

// readJSON decodes a body of at most 64 KiB into v; unknown fields are an
// error, so typos do not pass silently.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		apiFail(w, r, http.StatusBadRequest, "bad_json", err.Error())
		return false
	}
	return true
}

// sameOrigin checks the CSRF rules above for a state-changing request.
func (s *Server) sameOrigin(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	if r.Method == http.MethodDelete && r.ContentLength <= 0 {
		return true // no body: a cross-site DELETE needs a preflight anyway
	}
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

type apiCtxKey struct{}

// apiSession returns the session of an authenticated API request.
func apiSession(r *http.Request) store.Session {
	se, _ := r.Context().Value(apiCtxKey{}).(store.Session)
	return se
}

// apiAuth lets through requests with a valid session (401 otherwise).
func (s *Server) apiAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		se, ok := s.session(r)
		if !ok {
			apiFail(w, r, http.StatusUnauthorized, "unauthorized")
			return
		}
		ctx := context.WithValue(r.Context(), apiCtxKey{}, se)
		ctx = context.WithValue(ctx, ctxKey{}, se) // for by(r) and SessionFrom
		next(w, r.WithContext(ctx))
	}
}

// apiHandler builds the routes under /api/v1/.
func (s *Server) apiHandler() http.Handler {
	mux := http.NewServeMux()
	open := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, h) }
	auth := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, s.apiAuth(h)) }

	open("GET /api/v1/auth", s.apiAuthState)
	open("POST /api/v1/auth/setup", s.apiSetup)
	open("POST /api/v1/auth/login", s.apiLogin)
	open("POST /api/v1/auth/logout", s.apiLogout)

	auth("GET /api/v1/me", s.apiMe)
	auth("PATCH /api/v1/me", s.apiPatchMe)
	auth("GET /api/v1/overview", s.apiOverview)
	auth("GET /api/v1/events", s.apiEvents)

	auth("GET /api/v1/persons", s.apiPersons)
	auth("POST /api/v1/persons", s.apiCreatePerson)
	auth("GET /api/v1/persons/{id}", s.apiPerson)
	auth("PATCH /api/v1/persons/{id}", s.apiPatchPerson)
	auth("DELETE /api/v1/persons/{id}", s.apiDeletePerson)
	auth("POST /api/v1/persons/{id}/grant", s.apiGrant)
	auth("POST /api/v1/persons/{id}/lock", s.apiLock)
	auth("POST /api/v1/persons/{id}/unlock", s.apiUnlock)
	auth("POST /api/v1/persons/{id}/requests-off", s.apiRequestsOff)
	auth("GET /api/v1/persons/{id}/schedule", s.apiSchedule)
	auth("PUT /api/v1/persons/{id}/schedule", s.apiPutSchedule)
	auth("POST /api/v1/persons/{id}/schedule/copy", s.apiCopySchedule)
	auth("GET /api/v1/persons/{id}/usage", s.apiUsage)
	auth("GET /api/v1/persons/{id}/timeline", s.apiTimeline)
	auth("DELETE /api/v1/persons/{id}/grants/{gid}", s.apiUndoGrant)
	auth("GET /api/v1/persons/{id}/messages", s.apiMessages)
	auth("POST /api/v1/persons/{id}/messages", s.apiSendMessage)
	auth("DELETE /api/v1/persons/{id}/messages/{mid}", s.apiWithdrawMessage)

	auth("GET /api/v1/requests", s.apiRequests)
	auth("POST /api/v1/requests/{id}/decide", s.apiDecide)
	open("GET /api/v1/action/{token}", s.apiActionRequest)
	open("POST /api/v1/action/{token}", s.apiActionDecide)

	auth("GET /api/v1/devices", s.apiDevices)
	auth("GET /api/v1/devices/{id}", s.apiDevice)
	auth("PATCH /api/v1/devices/{id}", s.apiPatchDevice)
	auth("DELETE /api/v1/devices/{id}", s.apiDeleteDevice)
	auth("POST /api/v1/devices/{id}/uninstall", s.apiUninstallDevice)
	auth("POST /api/v1/devices/enroll", s.apiEnroll)
	auth("GET /api/v1/devices/enroll/{code}", s.apiEnrollStatus)
	auth("POST /api/v1/wizard", s.apiWizardConnect)
	auth("POST /api/v1/wizard/{wid}", s.apiWizardInstall)
	auth("GET /api/v1/wizard/{wid}", s.apiWizardState)

	auth("GET /api/v1/settings", s.apiSettings)
	auth("PATCH /api/v1/settings", s.apiPatchSettings)
	auth("GET /api/v1/parents", s.apiParents)
	auth("POST /api/v1/parents", s.apiAddParent)
	auth("DELETE /api/v1/parents/{id}", s.apiDeleteParent)
	auth("GET /api/v1/app-rules", s.apiAppRules)
	auth("POST /api/v1/app-rules", s.apiAddAppRule)
	auth("DELETE /api/v1/app-rules/{id}", s.apiDeleteAppRule)
	auth("GET /api/v1/sessions", s.apiSessions)
	auth("DELETE /api/v1/sessions/{id}", s.apiDeleteSession)

	open("/api/v1/", func(w http.ResponseWriter, r *http.Request) { apiFail(w, r, http.StatusNotFound, "not_found") })

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.sameOrigin(r) {
			apiFail(w, r, http.StatusForbidden, "cross_origin")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// --- Sign-in --------------------------------------------------------------------

type authState struct {
	SetupNeeded bool   `json:"setup_needed"`
	SetupHere   bool   `json:"setup_here"` // setup possible without a code (home network)
	SignedIn    bool   `json:"signed_in"`
	Language    string `json:"language"` // the request's language
}

func (s *Server) apiAuthState(w http.ResponseWriter, r *http.Request) {
	n, err := s.Store.AdminCount()
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	_, signed := s.session(r)
	writeJSON(w, http.StatusOK, authState{SetupNeeded: n == 0, SetupHere: n == 0 && s.Guard.FromHomeNetwork(r),
		SignedIn: signed, Language: string(requestLang(r))})
}

type credentials struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Code     string `json:"code,omitempty"` // setup code from the server log
}

func (s *Server) apiSetup(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	if n, err := s.Store.AdminCount(); err != nil {
		s.apiInternal(w, r, err)
		return
	} else if n > 0 {
		apiFail(w, r, http.StatusConflict, "already_set_up")
		return
	}
	if !s.Guard.FromHomeNetwork(r) && !sameToken(c.Code, s.SetupCode) {
		apiFail(w, r, http.StatusForbidden, "setup_home_only")
		return
	}
	c.Name = strings.TrimSpace(c.Name)
	switch {
	case c.Name == "":
		apiFail(w, r, http.StatusUnprocessableEntity, "name_missing")
		return
	case len(c.Password) < 8:
		apiFail(w, r, http.StatusUnprocessableEntity, "password_short")
		return
	}
	hash, err := HashPassword(c.Password)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	id, err := s.Store.CreateAdmin(c.Name, hash)
	if err == nil {
		err = s.initLanguage(requestLang(r))
	}
	if err == nil {
		err = s.startSession(w, r, id)
	}
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, nil)
}

func (s *Server) apiLogin(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	c.Name = strings.TrimSpace(c.Name)
	ip, ipOK := s.Guard.ClientIP(r)
	if !ipOK {
		proxyHeaderWarning.Do(func() {
			log.Printf("web: request through the trusted proxy without X-Forwarded-For; all its clients share one login throttle")
		})
	}
	// ip+name may lock for the whole window, the name alone only delays
	// (see nameKeyPrefix).
	name := strings.ToLower(c.Name)
	keys := []string{"ip:" + ip.String(), "ipname:" + ip.String() + "/" + name, nameKeyPrefix + name}
	if wait := s.Guard.Blocked(keys...); wait > 0 {
		secs := int((wait + time.Second - 1) / time.Second)
		w.Header().Set("Retry-After", strconv.Itoa(secs))
		apiFail(w, r, http.StatusTooManyRequests, "throttled", secs)
		return
	}
	a, err := s.Store.AdminByName(c.Name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.apiInternal(w, r, err)
		return
	}
	hash := dummyHash()
	if err == nil {
		hash = a.PasswordHash
	}
	valid, ok := s.Guard.CheckPassword(r.Context(), func() bool { return CheckPassword(hash, c.Password) })
	if !ok {
		apiFail(w, r, http.StatusServiceUnavailable, "busy")
		return
	}
	if err != nil || !valid {
		s.Guard.Failed(keys...)
		log.Printf("web: failed login for %q from %s", c.Name, ip)
		apiFail(w, r, http.StatusUnauthorized, "login_failed")
		return
	}
	s.Guard.Succeeded(keys...)
	if err := s.startSession(w, r, a.ID); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

func (s *Server) apiLogout(w http.ResponseWriter, r *http.Request) {
	name := s.cookieName(r, sessionCookie)
	if c, err := r.Cookie(name); err == nil {
		_ = s.Store.DeleteSession(hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, Secure: s.Guard.IsHTTPS(r), HttpOnly: true})
	writeJSON(w, http.StatusNoContent, nil)
}

// --- Me -------------------------------------------------------------------------

type meView struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	Language       string   `json:"language"`        // the language this browser uses
	ServerLanguage string   `json:"server_language"` // for notifications until Web Push
	Languages      []string `json:"languages"`
	CanAddDevices  bool     `json:"can_add_devices"`
}

func (s *Server) apiMe(w http.ResponseWriter, r *http.Request) {
	se := apiSession(r)
	v := meView{ID: se.AdminID, Name: se.AdminName, Language: string(requestLang(r)),
		ServerLanguage: string(s.Store.Language()), CanAddDevices: s.Wizard != nil}
	for _, l := range i18n.All {
		v.Languages = append(v.Languages, string(l))
	}
	writeJSON(w, http.StatusOK, v)
}

// apiPatchMe sets this browser's language (the zeitly_lang cookie that
// requestLang reads).
func (s *Server) apiPatchMe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Language string `json:"language"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	l := i18n.Lang(in.Language)
	if !i18n.Valid(l) {
		apiFail(w, r, http.StatusUnprocessableEntity, "language")
		return
	}
	s.setLangCookie(w, r, l)
	writeJSON(w, http.StatusNoContent, nil)
}

// readBody reads a body of at most 64 KiB.
func readBody(r *http.Request) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<10+1))
	if err == nil && len(b) > 64<<10 {
		err = errors.New("body too large")
	}
	return b, err
}

// strictUnmarshal is json.Unmarshal that rejects unknown fields.
func strictUnmarshal(b []byte, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

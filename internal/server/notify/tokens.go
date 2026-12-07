package notify

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/store"
)

// newToken returns 128 random bits as hex.
func newToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// ActionHandler answers the one-time links from the ntfy message:
// GET /a/{token} shows a confirmation page, POST /a/{token}?d=15|30|60|no
// decides. Its texts use the server language (store.Language).
type ActionHandler struct {
	Store *store.Store
	Now   func() time.Time
	mux   *http.ServeMux
}

// NewActionHandler builds the handler.
func NewActionHandler(s *store.Store) *ActionHandler {
	h := &ActionHandler{Store: s, Now: time.Now, mux: http.NewServeMux()}
	h.mux.HandleFunc("GET /a/{token}", h.page)
	h.mux.HandleFunc("POST /a/{token}", h.decide)
	return h
}

func (h *ActionHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

var choices = map[string]int{"15": 15, "30": 30, "60": 60, "no": 0}

func (h *ActionHandler) lookup(w http.ResponseWriter, r *http.Request, l i18n.Lang) (store.Request, store.Person, bool) {
	id, err := h.Store.ActionToken(hashToken(r.PathValue("token")), h.Now())
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, l.T("ntfy.gone"), http.StatusGone)
		return store.Request{}, store.Person{}, false
	}
	var q store.Request
	var p store.Person
	if err == nil {
		q, err = h.Store.GetRequest(id)
	}
	if err == nil && q.Status != store.RequestOpen {
		http.Error(w, l.T("ntfy.gone"), http.StatusGone)
		return q, p, false
	}
	if err == nil {
		p, err = h.Store.GetPerson(q.PersonID)
	}
	if err != nil {
		http.Error(w, l.T("ntfy.internal"), http.StatusInternalServerError)
		return q, p, false
	}
	return q, p, true
}

func (h *ActionHandler) decide(w http.ResponseWriter, r *http.Request) {
	l := h.Store.Language()
	d := r.URL.Query().Get("d")
	if d == "" {
		d = r.FormValue("d")
	}
	minutes, ok := choices[d]
	if !ok {
		http.Error(w, l.T("ntfy.invalid"), http.StatusBadRequest)
		return
	}
	q, p, ok := h.lookup(w, r, l)
	if !ok {
		return
	}
	now := h.Now()
	var until *time.Time
	if d != "no" {
		var err error
		if until, err = api.GrantWindow(h.Store, p.ID, now, minutes); err != nil {
			http.Error(w, l.T("ntfy.internal"), http.StatusInternalServerError)
			return
		}
	}
	_, err := h.Store.DecideRequest(q.ID, d != "no", minutes, "ntfy", budget.DayStart(now, p.ResetHHMM), now, until)
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, l.T("ntfy.gone"), http.StatusGone)
		return
	}
	if err != nil {
		http.Error(w, l.T("ntfy.internal"), http.StatusInternalServerError)
		return
	}
	text := l.T("ntfy.denied", p.Name)
	if d != "no" {
		text = l.T("ntfy.approved", minutes, p.Name)
		if until != nil {
			text = l.T("ntfy.approved_window", minutes, p.Name, until.Format("15:04"))
		}
	}
	if r.Header.Get("Content-Type") == "application/x-www-form-urlencoded" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		pageTmpl.Execute(w, pageData{Lang: l, Text: text})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintln(w, text)
}

type pageData struct {
	Lang     i18n.Lang
	Text     string
	Question string
	Choices  []choice
}

// choice is one button on the confirmation page.
type choice struct{ Value, Label string }

var pageTmpl = template.Must(template.New("a").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>zeitly</title>
<style>body{font-family:system-ui,sans-serif;max-width:28rem;margin:2rem auto;padding:0 1rem}
button{font-size:1.1rem;padding:.6rem 1.2rem;margin:.3rem .3rem 0 0}</style></head>
<body><h1>zeitly</h1>{{if .Question}}<p>{{.Question}}</p><form method="post">{{range .Choices}}
<button name="d" value="{{.Value}}">{{.Label}}</button>{{end}}</form>{{else}}<p>{{.Text}}</p>{{end}}
</body></html>`))

func (h *ActionHandler) page(w http.ResponseWriter, r *http.Request) {
	l := h.Store.Language()
	q, p, ok := h.lookup(w, r, l)
	if !ok {
		return
	}
	question := l.N("ntfy.question", q.Minutes, p.Name)
	if q.Reason != "" {
		question += " " + l.T("ntfy.reason", q.Reason)
	}
	var buttons []choice
	for _, m := range []int{15, 30, 60} {
		buttons = append(buttons, choice{strconv.Itoa(m), l.T("ntfy.add", m)})
	}
	buttons = append(buttons, choice{"no", l.T("ntfy.no")})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	pageTmpl.Execute(w, pageData{Lang: l, Question: question, Choices: buttons})
}

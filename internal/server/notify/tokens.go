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
	"github.com/steviee/zeitly/internal/server/store"
)

// newToken liefert 128 zufällige Bits als Hex.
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

// ActionHandler beantwortet die Einmal-Links aus der ntfy-Nachricht:
// GET /a/{token} zeigt eine Bestätigungsseite, POST /a/{token}?d=15|30|60|no
// entscheidet.
type ActionHandler struct {
	Store *store.Store
	Now   func() time.Time
	mux   *http.ServeMux
}

// NewActionHandler baut den Handler.
func NewActionHandler(s *store.Store) *ActionHandler {
	h := &ActionHandler{Store: s, Now: time.Now, mux: http.NewServeMux()}
	h.mux.HandleFunc("GET /a/{token}", h.page)
	h.mux.HandleFunc("POST /a/{token}", h.decide)
	return h
}

func (h *ActionHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

var choices = map[string]int{"15": 15, "30": 30, "60": 60, "no": 0}

const gone = "Diese Anfrage ist schon entschieden oder abgelaufen."

func (h *ActionHandler) lookup(w http.ResponseWriter, r *http.Request) (store.Request, store.Person, bool) {
	id, err := h.Store.ActionToken(hashToken(r.PathValue("token")), h.Now())
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, gone, http.StatusGone)
		return store.Request{}, store.Person{}, false
	}
	var q store.Request
	var p store.Person
	if err == nil {
		q, err = h.Store.GetRequest(id)
	}
	if err == nil && q.Status != store.RequestOpen {
		http.Error(w, gone, http.StatusGone)
		return q, p, false
	}
	if err == nil {
		p, err = h.Store.GetPerson(q.PersonID)
	}
	if err != nil {
		http.Error(w, "interner fehler", http.StatusInternalServerError)
		return q, p, false
	}
	return q, p, true
}

func (h *ActionHandler) decide(w http.ResponseWriter, r *http.Request) {
	d := r.URL.Query().Get("d")
	if d == "" {
		d = r.FormValue("d")
	}
	minutes, ok := choices[d]
	if !ok {
		http.Error(w, "ungültige auswahl", http.StatusBadRequest)
		return
	}
	q, p, ok := h.lookup(w, r)
	if !ok {
		return
	}
	now := h.Now()
	_, err := h.Store.DecideRequest(q.ID, d != "no", minutes, "ntfy", budget.DayStart(now, p.ResetHHMM), now)
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, gone, http.StatusGone)
		return
	}
	if err != nil {
		http.Error(w, "interner fehler", http.StatusInternalServerError)
		return
	}
	text := fmt.Sprintf("Anfrage von %s abgelehnt.", p.Name)
	if d != "no" {
		text = fmt.Sprintf("+%d Minuten für %s genehmigt.", minutes, p.Name)
	}
	if r.Header.Get("Content-Type") == "application/x-www-form-urlencoded" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		pageTmpl.Execute(w, pageData{Text: text})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintln(w, text)
}

type pageData struct {
	Text     string
	Question string
	Choices  []string
}

var pageTmpl = template.Must(template.New("a").Parse(`<!doctype html>
<html lang="de"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>zeitly</title>
<style>body{font-family:system-ui,sans-serif;max-width:28rem;margin:2rem auto;padding:0 1rem}
button{font-size:1.1rem;padding:.6rem 1.2rem;margin:.3rem .3rem 0 0}</style></head>
<body><h1>zeitly</h1>{{if .Question}}<p>{{.Question}}</p><form method="post">{{range .Choices}}
<button name="d" value="{{.}}">{{if eq . "no"}}Nein{{else}}+{{.}}{{end}}</button>{{end}}</form>{{else}}<p>{{.Text}}</p>{{end}}
</body></html>`))

func (h *ActionHandler) page(w http.ResponseWriter, r *http.Request) {
	q, p, ok := h.lookup(w, r)
	if !ok {
		return
	}
	question := fmt.Sprintf("%s möchte %s Minuten mehr.", p.Name, strconv.Itoa(q.Minutes))
	if q.Reason != "" {
		question += " Grund: " + q.Reason
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	pageTmpl.Execute(w, pageData{Question: question, Choices: []string{"15", "30", "60", "no"}})
}

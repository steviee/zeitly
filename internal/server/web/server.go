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

	"github.com/steviee/zeitly/internal/server/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Provisioner richtet Rechner per SSH ein (Task 17). nil: Assistent aus.
type Provisioner interface {
	PublicKey() string
}

// Server ist das Web-UI.
type Server struct {
	Store *store.Store
	Now   func() time.Time
	// Extra wird unter / eingehängt, bevor der Schutz greift (z. B. /a/ für ntfy).
	Extra map[string]http.Handler
	// Wizard ist der Assistent „Rechner hinzufügen“ (Task 17).
	Wizard   WizardHandler
	SSHKey   string // authorized_keys-Zeile des Servers
	pages    map[string]*template.Template
	mux      *http.ServeMux
	location *time.Location
}

// WizardHandler stellt die Routen des Assistenten bereit.
type WizardHandler interface {
	Routes(s *Server, mux *http.ServeMux)
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Handler baut alle Routen.
func (s *Server) Handler() http.Handler {
	s.parse()
	mux := http.NewServeMux()
	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /setup", s.setup)
	mux.HandleFunc("POST /setup", s.setup)
	mux.HandleFunc("GET /login", s.login)
	mux.HandleFunc("POST /login", s.login)
	for p, h := range s.Extra {
		mux.Handle(p, h)
	}

	prot := http.NewServeMux()
	prot.HandleFunc("POST /logout", s.logout)
	s.pageRoutes(prot)
	if s.Wizard != nil {
		s.Wizard.Routes(s, prot)
	}
	mux.Handle("/", s.RequireAdmin(prot))
	s.mux = mux
	return securityHeaders(mux)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

var funcs = template.FuncMap{
	"dur":     fmtMin,
	"clock":   func(t time.Time) string { return t.Format("15:04") },
	"date":    func(t time.Time) string { return t.Format("02.01.") },
	"weekday": func(t time.Time) string { return weekdays[t.Weekday()] },
	"datetime": func(t time.Time) string {
		if t.IsZero() {
			return "nie"
		}
		return t.Format("02.01. 15:04")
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
	"partLabel": func(s string) string {
		if l, ok := partLabels[s]; ok {
			return l
		}
		return s
	},
	"eventText": eventText,
}

var weekdays = []string{"So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"}

var partLabels = map[string]string{
	"agent-unit": "Agent-Dienst", "pam": "Anmeldesperre (PAM)", "pacman-hook": "pacman-Hook",
	"server-ssh-key": "Server-SSH-Key", "status-launcher": "Status-Starter",
	"polkit-network": "Netzwerk sperren", "no-admin": "Kein Admin",
	"sudo-updates": "Updates erlaubt", "auto-updates": "Automatische Updates",
}

// fmtMin formatiert Minuten als „1 h 20 min“.
func fmtMin(n int) string {
	if n < 60 {
		return fmt.Sprintf("%d min", n)
	}
	if n%60 == 0 {
		return fmt.Sprintf("%d h", n/60)
	}
	return fmt.Sprintf("%d h %d min", n/60, n%60)
}

func (s *Server) parse() {
	if s.pages != nil {
		return
	}
	s.pages = map[string]*template.Template{}
	entries, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		panic(err)
	}
	for _, e := range entries {
		name := strings.TrimSuffix(strings.TrimPrefix(e, "templates/"), ".html")
		if name == "layout" {
			continue
		}
		t := template.Must(template.New("layout.html").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", e))
		s.pages[name] = t
	}
}

// pageData umhüllt die Daten jeder Seite.
type pageData struct {
	Title   string
	Nav     string
	CSRF    string
	Admin   string
	Flash   string
	Partial bool
	Data    any
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data any) {
	s.parse()
	t, ok := s.pages[name]
	if !ok {
		s.fail(w, fmt.Errorf("vorlage %s fehlt", name))
		return
	}
	pd := pageData{Data: data, Nav: name, Flash: r.URL.Query().Get("ok")}
	if se, ok := SessionFrom(r); ok {
		pd.CSRF, pd.Admin = se.CSRF, se.AdminName
	}
	if a, ok := data.(authPage); ok {
		pd.CSRF = a.CSRF
	}
	pd.Partial = r.URL.Query().Get("partial") == "1"
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	tmpl := "layout.html"
	if pd.Partial {
		tmpl = "content"
	}
	if err := t.ExecuteTemplate(w, tmpl, pd); err != nil {
		log.Printf("web: %s: %v", name, err)
	}
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	log.Printf("web: %v", err)
	http.Error(w, "Interner Fehler. Details stehen im Server-Log.", http.StatusInternalServerError)
}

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

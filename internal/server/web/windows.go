package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/store"
)

// Time windows in the template UI (time-windows spec 8). The parent app
// replaces this; until then it is the way to set windows.

// weekOrder lists the weekdays Monday first, as time.Weekday numbers.
var weekOrder = []int{1, 2, 3, 4, 5, 6, 0}

// emptyRows is how many empty from/to rows the edit form offers.
const emptyRows = 3

func (s *Server) windowRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /persons/{id}/windows/{day}", s.windowsPage)
	mux.HandleFunc("POST /persons/{id}/windows/{day}", s.saveWindows)
	mux.HandleFunc("POST /persons/{id}/windows/copy", s.copyWindows)
	mux.HandleFunc("POST /persons/{id}/windows/clear", s.clearWindows)
}

// hhmm formats minutes after midnight; 1440 is "24:00".
func hhmm(min int) string { return fmt.Sprintf("%02d:%02d", min/60, min%60) }

// parseHHMM reads "HH:MM" as minutes after midnight.
func parseHHMM(v string) (int, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(v))
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

type dayView struct {
	Weekday int
	Name    string
	Windows []string // "07:00–08:00"
}

type windowsCard struct {
	Any    bool // the person has windows
	Days   []dayView
	State  string // today's state in words
	Others []copySource
}

type copySource struct {
	ID   int64
	Name string
	Free bool // has no windows
}

func windowText(w protocol.Window) string { return hhmm(w.From) + "–" + hhmm(w.To) }

// windowState phrases a person's window state at now for the UI.
func windowState(l i18n.Lang, now time.Time, ws []protocol.Window, ext time.Time) string {
	if len(ws) == 0 {
		return l.T("web.windows.none")
	}
	var extUnix int64
	if !ext.IsZero() {
		extUnix = ext.Unix()
	}
	st := budget.Windows(now, ws, extUnix)
	switch {
	case !st.Open && st.Next.IsZero():
		return l.T("web.windows.closed")
	case !st.Open:
		return l.T("web.windows.closed_until", l.When(now, st.Next))
	case !st.End.IsZero():
		return l.T("web.windows.open_until", st.End.In(now.Location()).Format("15:04"))
	}
	return l.T("web.windows.free_today")
}

// limitNote says which limit ends today's screen time when a person has
// time windows: the window end or the budget, whichever comes first.
// Empty without windows or when the windows do not limit today.
func limitNote(l i18n.Lang, now time.Time, r protocol.AccountRules, budgetLeft int, unlimited bool) string {
	if len(r.Windows) == 0 {
		return ""
	}
	st := budget.Windows(now, r.Windows, r.WindowExtUntil)
	switch {
	case !st.Open && st.Next.IsZero():
		return l.T("web.windows.closed")
	case !st.Open:
		return l.T("web.windows.closed_until", l.When(now, st.Next))
	case st.End.IsZero():
		return l.T("web.windows.free_today")
	}
	end := st.End.In(now.Location()).Format("15:04")
	if unlimited || int(st.End.Sub(now).Minutes()) <= budgetLeft {
		return l.T("web.windows.ends_window", end)
	}
	return l.T("web.windows.ends_budget", now.Add(time.Duration(budgetLeft)*time.Minute).Format("15:04"), end)
}

// windowsCard builds the card on the person page.
func (s *Server) windowsCard(l i18n.Lang, p store.Person, now time.Time) (windowsCard, error) {
	var c windowsCard
	ws, err := s.Store.Windows(p.ID)
	if err != nil {
		return c, err
	}
	ext, err := s.Store.WindowUntil(p.ID, now)
	if err != nil {
		return c, err
	}
	c.State = windowState(l, now, ws, ext)
	c.Any = len(ws) > 0
	for _, d := range weekOrder {
		v := dayView{Weekday: d, Name: l.T(fmt.Sprintf("agent.weekday.%d", d))}
		for _, w := range ws {
			if w.Weekday == d {
				v.Windows = append(v.Windows, windowText(w))
			}
		}
		c.Days = append(c.Days, v)
	}
	persons, err := s.Store.ListPersons()
	if err != nil {
		return c, err
	}
	for _, o := range persons {
		if o.ID == p.ID {
			continue
		}
		ows, err := s.Store.Windows(o.ID)
		if err != nil {
			return c, err
		}
		c.Others = append(c.Others, copySource{ID: o.ID, Name: o.Name, Free: len(ows) == 0})
	}
	return c, nil
}

type windowRow struct {
	From, To string
}

type windowsPageData struct {
	Person  store.Person
	Weekday int
	DayName string
	Rows    []windowRow
	Days    []dayView // for "take over from"
	Error   string
}

func dayParam(r *http.Request) (int, bool) {
	d, err := strconv.Atoi(r.PathValue("day"))
	return d, err == nil && d >= 0 && d <= 6
}

func (s *Server) windowsPage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	day, okDay := dayParam(r)
	if !ok || !okDay {
		http.NotFound(w, r)
		return
	}
	p, err := s.Store.GetPerson(id)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	ws, err := s.Store.Windows(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	src := day
	if f, err := strconv.Atoi(r.URL.Query().Get("from")); err == nil && f >= 0 && f <= 6 {
		src = f
	}
	var rows []windowRow
	for _, win := range ws {
		if win.Weekday == src {
			rows = append(rows, windowRow{hhmm(win.From), hhmm(win.To % 1440)})
		}
	}
	s.renderWindows(w, r, p, day, rows, "")
}

func (s *Server) renderWindows(w http.ResponseWriter, r *http.Request, p store.Person, day int, rows []windowRow, msg string) {
	l := requestLang(r)
	for range emptyRows {
		rows = append(rows, windowRow{})
	}
	d := windowsPageData{Person: p, Weekday: day, DayName: l.T(fmt.Sprintf("agent.weekday.%d", day)), Rows: rows, Error: msg}
	for _, o := range weekOrder {
		if o != day {
			d.Days = append(d.Days, dayView{Weekday: o, Name: l.T(fmt.Sprintf("agent.weekday.%d", o))})
		}
	}
	if msg != "" {
		w.WriteHeader(http.StatusUnprocessableEntity)
	}
	s.render(w, r, "windows", d)
}

func (s *Server) saveWindows(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	id, ok := pathID(r)
	day, okDay := dayParam(r)
	if !ok || !okDay {
		http.NotFound(w, r)
		return
	}
	p, err := s.Store.GetPerson(id)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	var ws []protocol.Window
	var rows []windowRow
	if r.FormValue("clear") == "" {
		n, _ := strconv.Atoi(r.FormValue("rows"))
		for i := range min(n, 48) {
			k := strconv.Itoa(i)
			fv, tv := r.FormValue("from_"+k), r.FormValue("to_"+k)
			if r.FormValue("del_"+k) != "" || (fv == "" && tv == "") {
				continue
			}
			rows = append(rows, windowRow{fv, tv})
			from, ok1 := parseHHMM(fv)
			to, ok2 := parseHHMM(tv)
			if !ok1 || !ok2 {
				s.renderWindows(w, r, p, day, rows, l.T("web.windows.err.time"))
				return
			}
			if to == 0 { // 00:00 as the end is midnight
				to = 1440
			}
			ws = append(ws, protocol.Window{From: from, To: to})
		}
	}
	if err := budget.ValidateDay(ws); err != nil {
		key := "web.windows.err.order"
		if errors.Is(err, budget.ErrWindowOverlap) {
			key = "web.windows.err.overlap"
		}
		s.renderWindows(w, r, p, day, rows, l.T(key))
		return
	}
	if r.FormValue("all") != "" {
		var week [7][]protocol.Window
		for d := range week {
			week[d] = append([]protocol.Window(nil), ws...)
		}
		err = s.Store.SetAllWindows(id, week)
	} else {
		err = s.Store.SetWindows(id, day, ws)
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/persons/"+strconv.FormatInt(id, 10), l.T("web.windows.saved"))
}

func (s *Server) copyWindows(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	id, ok := pathID(r)
	from, err := strconv.ParseInt(r.FormValue("from"), 10, 64)
	if !ok || err != nil {
		http.Error(w, l.T("web.windows.err.copy"), http.StatusBadRequest)
		return
	}
	src, err := s.Store.GetPerson(from)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	if _, err := s.Store.GetPerson(id); err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	if err := s.Store.CopySchedule(from, id); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/persons/"+strconv.FormatInt(id, 10), l.T("web.windows.copied", src.Name))
}

func (s *Server) clearWindows(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, err := s.Store.GetPerson(id); err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	if err := s.Store.SetAllWindows(id, [7][]protocol.Window{}); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/persons/"+strconv.FormatInt(id, 10), l.T("web.windows.cleared"))
}

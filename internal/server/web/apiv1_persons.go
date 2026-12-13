package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/store"
)

// windowJSON is the time window state of a person now.
type windowJSON struct {
	HasWindows bool       `json:"has_windows"`
	Open       bool       `json:"open"`           // inside a window, an extension or a free day
	End        *time.Time `json:"end,omitempty"`  // the current window ends then
	Next       *time.Time `json:"next,omitempty"` // outside: the next window starts then
}

// todayJSON is a person's state today.
type todayJSON struct {
	Status      string     `json:"status"` // active | locked | used_up | idle | offline
	UsedMin     int        `json:"used_min"`
	GrantedMin  int        `json:"granted_min"`
	BudgetMin   *int       `json:"budget_min"` // null: no limit
	LeftMin     *int       `json:"left_min"`   // budget left; null without a budget
	Locked      bool       `json:"locked"`     // manual lock
	LockUntil   *time.Time `json:"lock_until,omitempty"`
	RequestsOff bool       `json:"requests_off"`
	Device      string     `json:"device,omitempty"` // where the person is active now
	Apps        []string   `json:"apps,omitempty"`
	Window      windowJSON `json:"window"`
	// WindowsToday are today's time windows (empty: no windows today, or
	// none at all); WindowExtUntil is a running extension.
	WindowsToday   []windowSpan `json:"windows_today"`
	WindowExtUntil *time.Time   `json:"window_ext_until,omitempty"`
	// EndsAt is when today's screen time ends if used without a break:
	// the budget running out or the window ending, whichever comes first.
	EndsAt *time.Time `json:"ends_at,omitempty"`
	EndsBy string     `json:"ends_by,omitempty"` // budget | window
	Note   string     `json:"note,omitempty"`    // the same in a sentence
}

type personJSON struct {
	ID       int64     `json:"id"`
	Name     string    `json:"name"`
	Accounts int       `json:"accounts"`
	Today    todayJSON `json:"today"`
}

// rulesJSON are the settable rules of a person (GET and PATCH; in PATCH
// every field is optional).
type rulesJSON struct {
	Name               *string `json:"name,omitempty"`
	BudgetMin          *int    `json:"budget_min"` // null = no limit
	ResetHHMM          *string `json:"reset,omitempty"`
	NetLock            *bool   `json:"net_lock,omitempty"`
	NoAdmin            *bool   `json:"no_admin,omitempty"`
	UpdatesAllowed     *bool   `json:"updates_allowed,omitempty"`
	NetGraceMin        *int    `json:"net_grace_min,omitempty"`
	NetCountdownMin    *int    `json:"net_countdown_min,omitempty"`
	RequestDailyMax    *int    `json:"request_daily_max,omitempty"`
	RequestCooldownMin *int    `json:"request_cooldown_min,omitempty"`
}

type accountJSON struct {
	DeviceID int64  `json:"device_id"`
	Device   string `json:"device"`
	UID      int    `json:"uid"`
	Username string `json:"username"`
}

type personDetailJSON struct {
	personJSON
	Rules        rulesJSON     `json:"rules"`
	AccountList  []accountJSON `json:"account_list"`
	AdminWarning bool          `json:"admin_warning"` // accounts that may be admins
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (s *Server) personJSON(r *http.Request, p store.Person, now time.Time) (personJSON, error) {
	l := requestLang(r)
	ps, err := s.personStatus(l, p, now)
	if err != nil {
		return personJSON{}, err
	}
	rules, err := api.PersonRules(s.Store, p.ID, now)
	if err != nil {
		return personJSON{}, err
	}
	t := todayJSON{Status: ps.Status, UsedMin: ps.Used, GrantedMin: ps.Granted, BudgetMin: p.BudgetMin,
		Locked: ps.Locked, LockUntil: ps.LockUntil, RequestsOff: ps.RequestsOff, Device: ps.Device, Apps: ps.Apps, Note: ps.Windows}
	if !ps.Unlimited {
		left := ps.Left
		t.LeftMin = &left
	}
	st := budget.Windows(now, rules.Windows, rules.WindowExtUntil)
	t.Window = windowJSON{HasWindows: len(rules.Windows) > 0, Open: st.Open, End: timePtr(st.End), Next: timePtr(st.Next)}
	t.WindowsToday = []windowSpan{}
	for _, win := range rules.Windows {
		if win.Weekday == int(now.Weekday()) {
			t.WindowsToday = append(t.WindowsToday, windowSpan{hhmm(win.From), hhmm(win.To)})
		}
	}
	if rules.WindowExtUntil > now.Unix() {
		t.WindowExtUntil = timePtr(time.Unix(rules.WindowExtUntil, 0))
	}
	// A used-up budget ends nothing more today; ends_at would read "until now".
	if st.Open && (ps.Unlimited || ps.Left > 0) {
		var budgetEnd time.Time
		if !ps.Unlimited {
			budgetEnd = now.Add(time.Duration(ps.Left) * time.Minute)
		}
		switch {
		case !st.End.IsZero() && (budgetEnd.IsZero() || !st.End.After(budgetEnd)):
			t.EndsAt, t.EndsBy = timePtr(st.End), "window"
		case !budgetEnd.IsZero():
			t.EndsAt, t.EndsBy = timePtr(budgetEnd), "budget"
		}
	}
	return personJSON{ID: p.ID, Name: p.Name, Accounts: ps.Accounts, Today: t}, nil
}

func (s *Server) apiPersons(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListPersons()
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	now := s.now()
	out := []personJSON{}
	for _, p := range list {
		v, err := s.personJSON(r, p, now)
		if err != nil {
			s.apiInternal(w, r, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

type overviewJSON struct {
	Persons  []personJSON  `json:"persons"`
	Requests []requestJSON `json:"requests"` // open ones
	Problems []deviceJSON  `json:"problems"` // devices offline or with errors
}

func (s *Server) apiOverview(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	var out overviewJSON
	persons, err := s.Store.ListPersons()
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	out.Persons = []personJSON{}
	for _, p := range persons {
		v, err := s.personJSON(r, p, now)
		if err != nil {
			s.apiInternal(w, r, err)
			return
		}
		out.Persons = append(out.Persons, v)
	}
	if out.Requests, err = s.requestsJSON(true, 50); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	devices, err := s.Store.ListDevices()
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	out.Problems = []deviceJSON{}
	for _, d := range devices {
		if v := s.deviceJSON(d, now); !v.Online || v.PartState == protocol.PartError {
			out.Problems = append(out.Problems, v)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// apiPersonID reads {id} and loads the person; it answers on failure.
func (s *Server) apiPersonID(w http.ResponseWriter, r *http.Request) (store.Person, bool) {
	id, ok := pathID(r)
	if !ok {
		apiFail(w, r, http.StatusNotFound, "not_found")
		return store.Person{}, false
	}
	p, err := s.Store.GetPerson(id)
	if err != nil {
		s.apiNotFoundOr(w, r, err)
		return store.Person{}, false
	}
	return p, true
}

func (s *Server) personDetail(r *http.Request, p store.Person) (personDetailJSON, error) {
	now := s.now()
	v, err := s.personJSON(r, p, now)
	if err != nil {
		return personDetailJSON{}, err
	}
	d := personDetailJSON{personJSON: v, AccountList: []accountJSON{}}
	grace, countdown := p.NetGraceSec/60, p.NetCountdownSec/60
	d.Rules = rulesJSON{Name: &p.Name, BudgetMin: p.BudgetMin, ResetHHMM: &p.ResetHHMM, NetLock: &p.NetLock, NoAdmin: &p.NoAdmin,
		UpdatesAllowed: &p.UpdatesAllowed, NetGraceMin: &grace, NetCountdownMin: &countdown,
		RequestDailyMax: &p.RequestDailyMax, RequestCooldownMin: &p.RequestCooldownMin}
	accounts, err := s.Store.PersonAccounts(p.ID)
	if err != nil {
		return d, err
	}
	for _, a := range accounts {
		host := ""
		if dev, err := s.Store.GetDevice(a.DeviceID); err == nil {
			host = dev.Hostname
		}
		d.AccountList = append(d.AccountList, accountJSON{DeviceID: a.DeviceID, Device: host, UID: a.UID, Username: a.Username})
	}
	d.AdminWarning = len(accounts) > 0 && !p.NoAdmin
	return d, nil
}

func (s *Server) apiPerson(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	d, err := s.personDetail(r, p)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) apiCreatePerson(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		apiFail(w, r, http.StatusUnprocessableEntity, "name_missing")
		return
	}
	id, err := s.Store.CreatePerson(in.Name)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	p, err := s.Store.GetPerson(id)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	d, err := s.personDetail(r, p)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, d)
}

// patchRaw tells a missing budget_min (keep) from null (no limit).
type patchRaw map[string]any

func (s *Server) apiPatchPerson(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	body, err := readBody(r)
	if err != nil {
		apiFail(w, r, http.StatusBadRequest, "bad_json", err.Error())
		return
	}
	var in rulesJSON
	var raw patchRaw
	if err := strictUnmarshal(body, &in); err != nil {
		apiFail(w, r, http.StatusBadRequest, "bad_json", err.Error())
		return
	}
	_ = jsonUnmarshal(body, &raw)
	in2 := func(v *int, lo, hi int, field string) (int, bool) {
		if *v < lo || *v > hi {
			apiFail(w, r, http.StatusUnprocessableEntity, "out_of_range", field, lo, hi)
			return 0, false
		}
		return *v, true
	}
	if in.Name != nil {
		if n := strings.TrimSpace(*in.Name); n != "" {
			p.Name = n
		} else {
			apiFail(w, r, http.StatusUnprocessableEntity, "name_missing")
			return
		}
	}
	if _, present := raw["budget_min"]; present {
		if in.BudgetMin == nil {
			p.BudgetMin = nil
		} else if m, ok := in2(in.BudgetMin, 0, 1440, "budget_min"); ok {
			p.BudgetMin = &m
		} else {
			return
		}
	}
	if in.ResetHHMM != nil {
		if _, err := time.Parse("15:04", *in.ResetHHMM); err != nil {
			apiFail(w, r, http.StatusUnprocessableEntity, "reset")
			return
		}
		p.ResetHHMM = *in.ResetHHMM
	}
	for _, b := range []struct {
		in  *bool
		out *bool
	}{{in.NetLock, &p.NetLock}, {in.NoAdmin, &p.NoAdmin}, {in.UpdatesAllowed, &p.UpdatesAllowed}} {
		if b.in != nil {
			*b.out = *b.in
		}
	}
	for _, f := range []struct {
		in     *int
		out    *int
		lo, hi int
		scale  int
		field  string
	}{
		{in.NetGraceMin, &p.NetGraceSec, 0, 120, 60, "net_grace_min"},
		{in.NetCountdownMin, &p.NetCountdownSec, 1, 240, 60, "net_countdown_min"},
		{in.RequestDailyMax, &p.RequestDailyMax, 0, 20, 1, "request_daily_max"},
		{in.RequestCooldownMin, &p.RequestCooldownMin, 0, 240, 1, "request_cooldown_min"},
	} {
		if f.in == nil {
			continue
		}
		v, ok := in2(f.in, f.lo, f.hi, f.field)
		if !ok {
			return
		}
		*f.out = v * f.scale
	}
	if err := s.Store.UpdatePerson(p); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	d, err := s.personDetail(r, p)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) apiDeletePerson(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeletePerson(p.ID); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

type grantJSON struct {
	ID          int64      `json:"id,omitempty"` // for DELETE …/grants/{id} (undo)
	Minutes     int        `json:"minutes"`
	WindowUntil *time.Time `json:"window_until,omitempty"` // the grant also opened the window
}

func (s *Server) apiGrant(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	var in struct {
		Minutes int `json:"minutes"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Minutes < 1 || in.Minutes > 600 {
		apiFail(w, r, http.StatusUnprocessableEntity, "out_of_range", "minutes", 1, 600)
		return
	}
	now := s.now()
	until, err := api.GrantWindow(s.Store, p.ID, now, in.Minutes)
	var id int64
	if err == nil {
		id, err = s.Store.AddGrant(p.ID, budget.DayStart(now, p.ResetHHMM), in.Minutes, store.GrantManual, by(r), until)
	}
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, grantJSON{ID: id, Minutes: in.Minutes, WindowUntil: until})
}

func (s *Server) apiLock(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	var in struct {
		Until *time.Time `json:"until"` // null: until unlocked
	}
	if !readJSON(w, r, &in) {
		return
	}
	now := s.now()
	if in.Until != nil && !in.Until.After(now) {
		apiFail(w, r, http.StatusUnprocessableEntity, "until_past")
		return
	}
	if err := s.Store.SetLock(p.ID, now, in.Until, by(r)); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

func (s *Server) apiUnlock(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	if err := s.Store.ClearLock(p.ID, s.now()); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

// apiRequestsOff turns "no more requests today" on or off.
func (s *Server) apiRequestsOff(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	var in struct {
		Off bool `json:"off"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	var until time.Time
	if in.Off {
		until = budget.NextDayStart(s.now(), p.ResetHHMM)
	}
	if err := s.Store.SetRequestsOff(p.ID, until); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

// scheduleJSON is a whole week of time windows, Days[0] = Sunday.
type scheduleJSON struct {
	Days [7][]windowSpan `json:"days"`
}

type windowSpan struct {
	From string `json:"from"` // "07:00"
	To   string `json:"to"`   // "20:00", "24:00" for midnight
}

func (s *Server) apiSchedule(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	s.writeSchedule(w, r, p.ID)
}

func (s *Server) writeSchedule(w http.ResponseWriter, r *http.Request, id int64) {
	ws, err := s.Store.Windows(id)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	var out scheduleJSON
	for d := range out.Days {
		out.Days[d] = []windowSpan{}
	}
	for _, win := range ws {
		out.Days[win.Weekday] = append(out.Days[win.Weekday], windowSpan{hhmm(win.From), hhmm(win.To)})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiPutSchedule(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	var in scheduleJSON
	if !readJSON(w, r, &in) {
		return
	}
	var week [7][]protocol.Window
	for d, spans := range in.Days {
		for _, sp := range spans {
			from, ok1 := parseHHMM(sp.From)
			to, ok2 := parseHHMM(sp.To)
			if sp.To == "24:00" {
				to, ok2 = 1440, true
			} else if ok2 && to == 0 {
				to = 1440
			}
			if !ok1 || !ok2 {
				apiFail(w, r, http.StatusUnprocessableEntity, "window_time", dayName(r, d))
				return
			}
			week[d] = append(week[d], protocol.Window{Weekday: d, From: from, To: to})
		}
		if err := budget.ValidateDay(week[d]); err != nil {
			code := "window_order"
			if errors.Is(err, budget.ErrWindowOverlap) {
				code = "window_overlap"
			}
			apiFail(w, r, http.StatusUnprocessableEntity, code, dayName(r, d))
			return
		}
	}
	if err := s.Store.SetAllWindows(p.ID, week); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	s.writeSchedule(w, r, p.ID)
}

func (s *Server) apiCopySchedule(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	var in struct {
		From int64 `json:"from"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if _, err := s.Store.GetPerson(in.From); err != nil {
		s.apiNotFoundOr(w, r, err)
		return
	}
	if err := s.Store.CopySchedule(in.From, p.ID); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	s.writeSchedule(w, r, p.ID)
}

type usageJSON struct {
	Days  []dayJSON `json:"days"`            // oldest first, today last
	Hours []dayJSON `json:"hours,omitempty"` // period=today only: per clock hour since midnight
	Apps  []appJSON `json:"apps"`            // most first, at most 20
	// NoAppMin is the time in the period without any named app; apps run
	// side by side, so their minutes add up to more than the total.
	NoAppMin int `json:"no_app_min"`
}

type dayJSON struct {
	Start   time.Time `json:"start"`
	Minutes int       `json:"minutes"`
}

type appJSON struct {
	Key     string `json:"key"`
	Name    string `json:"name"`
	Minutes int    `json:"minutes"`
}

func (s *Server) apiUsage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("period") == "today" {
		s.apiUsageToday(w, r, p.ID)
		return
	}
	days := 7
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 90 {
			apiFail(w, r, http.StatusUnprocessableEntity, "out_of_range", "days", 1, 90)
			return
		}
		days = n
	}
	now := s.now()
	totals, err := s.Store.DailyTotals(p.ID, p.ResetHHMM, now, days)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	end := budget.NextDayStart(now, p.ResetHHMM)
	apps, err := s.Store.AppUsage(p.ID, end.AddDate(0, 0, -days), end)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	noApp, err := s.Store.NoAppMinutes(p.ID, end.AddDate(0, 0, -days), end)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	out := usageJSON{Days: []dayJSON{}, Apps: []appJSON{}, NoAppMin: noApp}
	for _, t := range totals {
		out.Days = append(out.Days, dayJSON{t.DayStart, t.Minutes})
	}
	for _, a := range top(apps, 20) {
		out.Apps = append(out.Apps, appJSON{a.Key, a.Name, a.Minutes})
	}
	writeJSON(w, http.StatusOK, out)
}

// apiUsageToday answers period=today: the time since local midnight per
// clock hour, and the apps used since then.
func (s *Server) apiUsageToday(w http.ResponseWriter, r *http.Request, personID int64) {
	hours, err := s.Store.HourlyTotals(personID, s.now())
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	from, to := hours[0].Start, hours[len(hours)-1].Start.Add(time.Hour)
	apps, err := s.Store.AppUsage(personID, from, to)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	noApp, err := s.Store.NoAppMinutes(personID, from, to)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	total := 0
	out := usageJSON{Hours: []dayJSON{}, Apps: []appJSON{}, NoAppMin: noApp}
	for _, h := range hours {
		out.Hours = append(out.Hours, dayJSON{h.Start, h.Minutes})
		total += h.Minutes
	}
	out.Days = []dayJSON{{from, total}}
	for _, a := range top(apps, 20) {
		out.Apps = append(out.Apps, appJSON{a.Key, a.Name, a.Minutes})
	}
	writeJSON(w, http.StatusOK, out)
}

// dayName is the short weekday name (0 = Sunday) in the request's language.
func dayName(r *http.Request, d int) string {
	return requestLang(r).T("web.weekday." + strconv.Itoa(d))
}

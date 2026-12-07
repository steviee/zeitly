package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/notify"
	"github.com/steviee/zeitly/internal/server/store"
)

// A device counts as online if it has reported in within this time.
const onlineWithin = 3 * time.Minute

func urlQueryEscape(s string) string { return url.QueryEscape(s) }

// personName turns a user name into a person's name: first letter upper
// case, separators become spaces ("max.mustermann" → "Max Mustermann").
func personName(username string) string {
	f := strings.FieldsFunc(username, func(r rune) bool { return r == '.' || r == '_' || r == '-' })
	for i, w := range f {
		rs := []rune(w)
		rs[0] = unicode.ToUpper(rs[0])
		f[i] = string(rs)
	}
	if len(f) == 0 {
		return username
	}
	return strings.Join(f, " ")
}

func (s *Server) pageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", s.overview)
	mux.HandleFunc("POST /persons", s.createPerson)
	mux.HandleFunc("GET /persons/{id}", s.personPage)
	mux.HandleFunc("POST /persons/{id}", s.savePerson)
	mux.HandleFunc("POST /persons/{id}/delete", s.deletePerson)
	mux.HandleFunc("POST /persons/{id}/grant", s.grant)
	mux.HandleFunc("POST /persons/{id}/lock", s.lock)
	mux.HandleFunc("POST /persons/{id}/unlock", s.unlock)
	mux.HandleFunc("POST /persons/{id}/requests-off", s.requestsOff)
	s.windowRoutes(mux)
	mux.HandleFunc("GET /devices", s.devicesPage)
	mux.HandleFunc("GET /devices/{id}", s.devicePage)
	mux.HandleFunc("POST /devices/{id}", s.saveDevice)
	mux.HandleFunc("POST /devices/{id}/uninstall", s.uninstallDevice)
	mux.HandleFunc("POST /devices/{id}/delete", s.deleteDevice)
	mux.HandleFunc("GET /requests", s.requestsPage)
	mux.HandleFunc("POST /requests/{id}/decide", s.decide)
	mux.HandleFunc("GET /settings", s.settingsPage)
	mux.HandleFunc("POST /settings", s.saveSettings)
	mux.HandleFunc("POST /settings/admins", s.addAdmin)
	mux.HandleFunc("POST /settings/admins/{id}/delete", s.deleteAdmin)
	mux.HandleFunc("POST /settings/rules", s.addRule)
	mux.HandleFunc("POST /settings/rules/{id}/delete", s.deleteRule)
}

func pathID(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

func by(r *http.Request) string {
	if se, ok := SessionFrom(r); ok {
		return se.AdminName
	}
	return ""
}

func (s *Server) notFoundOr(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	s.fail(w, r, err)
}

// --- Overview ---------------------------------------------------------------------

// Person states. They double as CSS hooks (status-<state>); statusText
// renders them per language.
const (
	statusActive  = "active"
	statusLocked  = "locked"
	statusUsedUp  = "used_up"
	statusIdle    = "idle"
	statusOffline = "offline"
)

type personStatus struct {
	store.Person
	Used, Granted, Left int
	Unlimited           bool
	Status              string // one of the status* constants
	Device              string
	Apps                []string
	LockUntil           *time.Time
	Locked              bool
	Accounts            int
	RequestsOff         bool   // "No more requests today" is on
	Windows             string // time window state today; empty without windows
}

// statusText is the badge text of a person's state.
func statusText(l i18n.Lang, status string, lockUntil *time.Time) string {
	if status == statusLocked && lockUntil != nil {
		return l.T("web.status.locked_until", lockUntil.Format("15:04"))
	}
	return l.T("web.status." + status)
}

type requestView struct {
	store.Request
	Person string
	Device string
}

type overviewData struct {
	Persons  []personStatus
	Requests []requestView
}

func (s *Server) personStatus(l i18n.Lang, p store.Person, now time.Time) (personStatus, error) {
	ps := personStatus{Person: p, RequestsOff: now.Before(p.RequestsOffUntil)}
	rules, err := api.PersonRules(s.Store, p.ID, now)
	if err != nil {
		return ps, err
	}
	ps.Used, ps.Granted = rules.UsedMin, rules.GrantedMin
	// The bar shows the budget; the time windows get their own line.
	budgetOnly := rules
	budgetOnly.Windows = nil
	rem, unlimited := budget.Remaining(now, budgetOnly, 0)
	ps.Left, ps.Unlimited = rem, unlimited
	if len(rules.Windows) > 0 {
		var ext time.Time
		if rules.WindowExtUntil > 0 {
			ext = time.Unix(rules.WindowExtUntil, 0)
		}
		ps.Windows = windowState(l, now, rules.Windows, ext)
	}
	lock, err := s.Store.ActiveLock(p.ID, now)
	if err != nil {
		return ps, err
	}
	accounts, err := s.Store.PersonAccounts(p.ID)
	if err != nil {
		return ps, err
	}
	ps.Accounts = len(accounts)
	online := false
	for _, a := range accounts {
		if d, err := s.Store.GetDevice(a.DeviceID); err == nil && now.Sub(d.LastSeen) <= onlineWithin {
			online = true
		}
	}
	last, err := s.Store.LastActivity(p.ID)
	if err != nil {
		return ps, err
	}
	active := last != nil && now.Sub(last.Minute) <= 2*time.Minute+30*time.Second
	if active {
		ps.Device, ps.Apps = last.Hostname, last.Apps
	}
	switch {
	case lock != nil:
		ps.Status, ps.Locked, ps.LockUntil = statusLocked, true, lock.Until
	case !unlimited && rem == 0:
		ps.Status = statusUsedUp
	case active:
		ps.Status = statusActive
	case ps.Accounts > 0 && !online:
		ps.Status = statusOffline
	default:
		ps.Status = statusIdle
	}
	return ps, nil
}

func (s *Server) requestViews(open bool, limit int) ([]requestView, error) {
	now := s.now()
	list, err := s.Store.ListRequests(open, now, limit)
	if err != nil {
		return nil, err
	}
	out := make([]requestView, 0, len(list))
	for _, q := range list {
		v := requestView{Request: q}
		if p, err := s.Store.GetPerson(q.PersonID); err == nil {
			v.Person = p.Name
		}
		if d, err := s.Store.GetDevice(q.DeviceID); err == nil {
			v.Device = d.Hostname
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	persons, err := s.Store.ListPersons()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var data overviewData
	for _, p := range persons {
		ps, err := s.personStatus(requestLang(r), p, now)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		data.Persons = append(data.Persons, ps)
	}
	if data.Requests, err = s.requestViews(true, 50); err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "overview", data)
}

func (s *Server) createPerson(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		redirect(w, r, "/", "")
		return
	}
	id, err := s.Store.CreatePerson(name)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, fmt.Sprintf("/persons/%d", id), requestLang(r).T("web.flash.created", name))
}

func (s *Server) back(w http.ResponseWriter, r *http.Request, ok string) {
	to := r.FormValue("back")
	if !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") {
		to = "/"
	}
	redirect(w, r, to, ok)
}

func (s *Server) grant(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	id, ok := pathID(r)
	m, err := strconv.Atoi(r.FormValue("minutes"))
	if !ok || err != nil || m < 1 || m > 600 {
		http.Error(w, l.T("web.err.minutes"), http.StatusBadRequest)
		return
	}
	p, err := s.Store.GetPerson(id)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	now := s.now()
	until, err := api.GrantWindow(s.Store, id, now, m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := s.Store.AddGrant(id, budget.DayStart(now, p.ResetHHMM), m, store.GrantManual, by(r), until); err != nil {
		s.fail(w, r, err)
		return
	}
	if until != nil {
		s.back(w, r, l.T("web.flash.granted_window", m, p.Name, until.Format("15:04")))
		return
	}
	s.back(w, r, l.T("web.flash.granted", m, p.Name))
}

// parseUntil reads a time "HH:MM" as the next such moment after now.
func parseUntil(v string, now time.Time) (*time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, nil
	}
	t, err := time.ParseInLocation("15:04", v, now.Location())
	if err != nil {
		return nil, err
	}
	until := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
	if !until.After(now) {
		until = until.AddDate(0, 0, 1)
	}
	return &until, nil
}

func (s *Server) lock(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.Store.GetPerson(id)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	now := s.now()
	until, err := parseUntil(r.FormValue("until"), now)
	if err != nil {
		http.Error(w, l.T("web.err.time"), http.StatusBadRequest)
		return
	}
	if err := s.Store.SetLock(id, now, until, by(r)); err != nil {
		s.fail(w, r, err)
		return
	}
	msg := l.T("web.flash.locked", p.Name)
	if until != nil {
		msg = l.T("web.flash.locked_until", p.Name, until.Format("15:04"))
	}
	s.back(w, r, msg)
}

// requestsOff turns requests off until the next day boundary (on=1) or
// allows them again (on=0).
func (s *Server) requestsOff(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.Store.GetPerson(id)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	var until time.Time
	msg := l.T("web.flash.requests_on", p.Name)
	if r.FormValue("on") == "1" {
		until = budget.NextDayStart(s.now(), p.ResetHHMM)
		msg = l.T("web.flash.requests_off", p.Name)
	}
	if err := s.Store.SetRequestsOff(id, until); err != nil {
		s.fail(w, r, err)
		return
	}
	s.back(w, r, msg)
}

func (s *Server) unlock(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.ClearLock(id, s.now()); err != nil {
		s.fail(w, r, err)
		return
	}
	s.back(w, r, requestLang(r).T("web.flash.unlocked"))
}

// --- Person -----------------------------------------------------------------------

type accountView struct {
	store.Account
	Device string
}

type personData struct {
	personStatus
	Week, Month   []store.DayTotal
	WeekMax       int
	MonthMax      int
	Apps7, Apps30 []store.AppMinutes
	AccountList   []accountView
	Events        []eventView
	AdminWarning  bool
	BudgetUnset   bool
	WindowsCard   windowsCard
}

type eventView struct {
	store.Event
	Device string
}

func maxMinutes(days []store.DayTotal) int {
	m := 60
	for _, d := range days {
		if d.Minutes > m {
			m = d.Minutes
		}
	}
	return m
}

func top(apps []store.AppMinutes, n int) []store.AppMinutes {
	if len(apps) > n {
		return apps[:n]
	}
	return apps
}

func (s *Server) personPage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.Store.GetPerson(id)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	now := s.now()
	var d personData
	if d.personStatus, err = s.personStatus(requestLang(r), p, now); err != nil {
		s.fail(w, r, err)
		return
	}
	d.BudgetUnset = p.BudgetMin == nil
	if d.WindowsCard, err = s.windowsCard(requestLang(r), p, now); err != nil {
		s.fail(w, r, err)
		return
	}
	if d.Month, err = s.Store.DailyTotals(id, p.ResetHHMM, now, 30); err != nil {
		s.fail(w, r, err)
		return
	}
	d.Week = d.Month[len(d.Month)-7:]
	d.WeekMax, d.MonthMax = maxMinutes(d.Week), maxMinutes(d.Month)
	end := budget.NextDayStart(now, p.ResetHHMM)
	if d.Apps7, err = s.Store.AppUsage(id, end.AddDate(0, 0, -7), end); err != nil {
		s.fail(w, r, err)
		return
	}
	if d.Apps30, err = s.Store.AppUsage(id, end.AddDate(0, 0, -30), end); err != nil {
		s.fail(w, r, err)
		return
	}
	d.Apps7, d.Apps30 = top(d.Apps7, 10), top(d.Apps30, 10)
	accounts, err := s.Store.PersonAccounts(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	devices := map[int64]string{}
	for _, a := range accounts {
		if _, ok := devices[a.DeviceID]; !ok {
			if dev, err := s.Store.GetDevice(a.DeviceID); err == nil {
				devices[a.DeviceID] = dev.Hostname
			}
		}
		d.AccountList = append(d.AccountList, accountView{Account: a, Device: devices[a.DeviceID]})
	}
	d.AdminWarning = len(accounts) > 0 && !p.NoAdmin
	for devID, host := range devices {
		evs, err := s.Store.Events(devID, 20)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		for _, e := range evs {
			d.Events = append(d.Events, eventView{Event: e, Device: host})
		}
	}
	sort.Slice(d.Events, func(i, j int) bool { return d.Events[i].At.After(d.Events[j].At) })
	if len(d.Events) > 30 {
		d.Events = d.Events[:30]
	}
	s.render(w, r, "person", d)
}

func formMinutes(r *http.Request, key string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(r.FormValue(key)))
	if err != nil || n < 0 {
		return def
	}
	return n
}

func (s *Server) savePerson(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p, err := s.Store.GetPerson(id)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	if name := strings.TrimSpace(r.FormValue("name")); name != "" {
		p.Name = name
	}
	if r.FormValue("unlimited") == "on" {
		p.BudgetMin = nil
	} else {
		m := formMinutes(r, "budget", 120)
		p.BudgetMin = &m
	}
	if reset := r.FormValue("reset"); reset != "" {
		if _, err := time.Parse("15:04", reset); err != nil {
			http.Error(w, l.T("web.err.reset"), http.StatusBadRequest)
			return
		}
		p.ResetHHMM = reset
	}
	p.NetLock = r.FormValue("net_lock") == "on"
	p.NoAdmin = r.FormValue("no_admin") == "on"
	p.UpdatesAllowed = r.FormValue("updates_allowed") == "on"
	p.NetGraceSec = 60 * formMinutes(r, "net_grace", p.NetGraceSec/60)
	p.NetCountdownSec = 60 * formMinutes(r, "net_countdown", p.NetCountdownSec/60)
	p.RequestDailyMax = formMinutes(r, "request_daily_max", 0)
	p.RequestCooldownMin = formMinutes(r, "request_cooldown_min", 0)
	if p.NetCountdownSec < 60 {
		p.NetCountdownSec = 60
	}
	if err := s.Store.UpdatePerson(p); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, fmt.Sprintf("/persons/%d", id), l.T("web.flash.saved"))
}

func (s *Server) deletePerson(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.DeletePerson(id); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/", requestLang(r).T("web.flash.person_deleted"))
}

// --- Computers --------------------------------------------------------------------

type deviceView struct {
	store.Device
	Online    bool
	PartState string // summary of all parts: ok | repaired | error | unknown
	Uninstall bool
}

func (s *Server) deviceView(d store.Device, now time.Time) deviceView {
	v := deviceView{Device: d, Online: !d.LastSeen.IsZero() && now.Sub(d.LastSeen) <= onlineWithin, PartState: "unknown"}
	if len(d.Parts) > 0 {
		v.PartState = protocol.PartOK
		for _, p := range d.Parts {
			switch p.State {
			case protocol.PartError:
				v.PartState = protocol.PartError
			case protocol.PartRepaired:
				if v.PartState == protocol.PartOK {
					v.PartState = protocol.PartRepaired
				}
			}
		}
	}
	if u, _ := s.Store.Setting(api.UninstallSetting(d.ID)); u != "" {
		v.Uninstall = true
	}
	return v
}

func (s *Server) devicesPage(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListDevices()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	now := s.now()
	var out []deviceView
	for _, d := range list {
		out = append(out, s.deviceView(d, now))
	}
	s.render(w, r, "devices", struct {
		Devices []deviceView
		CanAdd  bool
		SSHKey  string
	}{out, s.Wizard != nil, s.SSHKey})
}

type deviceData struct {
	deviceView
	Accounts []store.Account
	Persons  []store.Person
	Events   []store.Event
}

func (s *Server) devicePage(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	d, err := s.Store.GetDevice(id)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	data := deviceData{deviceView: s.deviceView(d, s.now())}
	if data.Accounts, err = s.Store.Accounts(id); err == nil {
		if data.Persons, err = s.Store.ListPersons(); err == nil {
			data.Events, err = s.Store.Events(id, 50)
		}
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "device", data)
}

func (s *Server) saveDevice(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if _, err := s.Store.GetDevice(id); err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	if err := s.Store.SetAutoUpdates(id, r.FormValue("auto_updates") == "on"); err != nil {
		s.fail(w, r, err)
		return
	}
	accounts, err := s.Store.Accounts(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, a := range accounts {
		v, present := r.Form["account_"+strconv.Itoa(a.UID)]
		if !present || len(v) == 0 || v[0] == "" {
			continue // no decision
		}
		var pid *int64
		if v[0] == "new" {
			// Create a person from the account: the name comes from the user
			// name and can be changed on the person page later.
			id, err := s.Store.CreatePerson(personName(a.Username))
			if err != nil {
				s.fail(w, r, err)
				return
			}
			pid = &id
		} else if v[0] != "none" {
			n, err := strconv.ParseInt(v[0], 10, 64)
			if err != nil {
				http.Error(w, l.T("web.err.person"), http.StatusBadRequest)
				return
			}
			pid = &n
		}
		if err := s.Store.AssignAccount(id, a.UID, pid); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	redirect(w, r, fmt.Sprintf("/devices/%d", id), l.T("web.flash.saved"))
}

// uninstallDevice sends the agent the "uninstall" command on its next
// sync. It reverts all of its changes and removes itself.
func (s *Server) uninstallDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.SetSetting(api.UninstallSetting(id), "1"); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, fmt.Sprintf("/devices/%d", id), requestLang(r).T("web.flash.uninstall"))
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.DeleteDevice(id); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/devices", requestLang(r).T("web.flash.device_deleted"))
}

// --- Requests ---------------------------------------------------------------------

func (s *Server) requestsPage(w http.ResponseWriter, r *http.Request) {
	open, err := s.requestViews(true, 50)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	done, err := s.requestViews(false, 100)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "requests", struct{ Open, Done []requestView }{open, done})
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	q, err := s.Store.GetRequest(id)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	p, err := s.Store.GetPerson(q.PersonID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := r.FormValue("d")
	minutes, err := strconv.Atoi(d)
	approve := err == nil && minutes > 0 && minutes <= 600
	if !approve && d != "no" {
		http.Error(w, l.T("web.err.choice"), http.StatusBadRequest)
		return
	}
	now := s.now()
	var until *time.Time
	if approve {
		if until, err = api.GrantWindow(s.Store, p.ID, now, minutes); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if _, err := s.Store.DecideRequest(id, approve, minutes, by(r), budget.DayStart(now, p.ResetHHMM), now, until); errors.Is(err, store.ErrNotFound) {
		s.back(w, r, l.T("web.flash.already_decided"))
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	msg := l.T("web.flash.denied", p.Name)
	if approve {
		msg = l.T("web.flash.approved", minutes, p.Name)
		if until != nil {
			msg = l.T("web.flash.approved_window", minutes, p.Name, until.Format("15:04"))
		}
	}
	s.back(w, r, msg)
}

// --- Settings ---------------------------------------------------------------------

type settingsData struct {
	Admins                        []store.Admin
	NtfyURL, NtfyTopic, NtfyToken string
	PublicURL                     string
	Language                      i18n.Lang // server language for push notifications
	Languages                     []i18n.Lang
	Rules                         []store.AppRule
	DefaultRules                  []protocol.AppRule
	SSHKey                        string
	Self                          int64
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	var d settingsData
	var err error
	if d.Admins, err = s.Store.ListAdmins(); err != nil {
		s.fail(w, r, err)
		return
	}
	get := func(k string) string { v, _ := s.Store.Setting(k); return v }
	d.NtfyURL, d.NtfyTopic, d.NtfyToken, d.PublicURL = get(notify.SettingNtfyURL), get(notify.SettingNtfyTopic), get(notify.SettingNtfyToken), get(notify.SettingPublicURL)
	d.Language, d.Languages = s.Store.Language(), i18n.All
	if d.Rules, err = s.Store.ListAppRules(); err != nil {
		s.fail(w, r, err)
		return
	}
	all, _ := api.AppRules(s.Store)
	d.DefaultRules = all[:len(all)-len(d.Rules)]
	d.SSHKey = s.SSHKey
	if se, ok := SessionFrom(r); ok {
		d.Self = se.AdminID
	}
	s.render(w, r, "settings", d)
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	for _, k := range []string{notify.SettingNtfyURL, notify.SettingNtfyTopic, notify.SettingNtfyToken, notify.SettingPublicURL} {
		if err := s.Store.SetSetting(k, strings.TrimSpace(r.FormValue(k))); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	if l := i18n.Lang(r.FormValue(store.SettingLanguage)); i18n.Valid(l) {
		if err := s.Store.SetSetting(store.SettingLanguage, string(l)); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	redirect(w, r, "/settings", requestLang(r).T("web.flash.saved"))
}

func (s *Server) addAdmin(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	name, pw := strings.TrimSpace(r.FormValue("name")), r.FormValue("password")
	if name == "" || len(pw) < 8 {
		redirect(w, r, "/settings", l.T("web.flash.admin_invalid"))
		return
	}
	hash, err := HashPassword(pw)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, err := s.Store.CreateAdmin(name, hash); err != nil {
		redirect(w, r, "/settings", l.T("web.flash.admin_exists"))
		return
	}
	redirect(w, r, "/settings", l.T("web.flash.created", name))
}

func (s *Server) deleteAdmin(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	id, ok := pathID(r)
	if se, _ := SessionFrom(r); !ok || se.AdminID == id {
		redirect(w, r, "/settings", l.T("web.flash.self_delete"))
		return
	}
	if err := s.Store.DeleteAdmin(id); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/settings", l.T("web.flash.login_deleted"))
}

func (s *Server) addRule(w http.ResponseWriter, r *http.Request) {
	l := requestLang(r)
	rule := protocol.AppRule{
		Key:          strings.TrimSpace(r.FormValue("key")),
		Name:         strings.TrimSpace(r.FormValue("name")),
		ScopePrefix:  strings.TrimSpace(r.FormValue("scope_prefix")),
		CmdlineRegex: strings.TrimSpace(r.FormValue("cmdline_regex")),
	}
	if rule.Key == "" || rule.Name == "" || rule.CmdlineRegex == "" {
		redirect(w, r, "/settings", l.T("web.flash.rule_missing"))
		return
	}
	if err := validRegex(rule.CmdlineRegex); err != nil {
		redirect(w, r, "/settings", l.T("web.flash.rule_invalid", err.Error()))
		return
	}
	if _, err := s.Store.AddAppRule(rule); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/settings", l.T("web.flash.rule_created"))
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.DeleteAppRule(id); err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/settings", requestLang(r).T("web.flash.rule_deleted"))
}

// --- Events -----------------------------------------------------------------------

// eventText renders an agent event in language l. Events arrive as a kind
// plus data (protocol.Event), so they can be shown in any language; free
// text such as "detail" comes from the agent and is shown as is.
func eventText(l i18n.Lang, e store.Event) string {
	d := e.Data
	switch e.Kind {
	case protocol.EventNetDown:
		return l.T("web.event.net_down")
	case protocol.EventNetUp:
		if s, err := strconv.Atoi(d["duration_s"]); err == nil {
			return l.T("web.event.net_up_after", fmtMin(l, (s+59)/60))
		}
		return l.T("web.event.net_up")
	case protocol.EventLocked:
		return l.T("web.event.locked", lockReason(l, d["reason"]))
	case protocol.EventTerminated:
		return l.T("web.event.terminated")
	case protocol.EventRepaired:
		return l.T("web.event.repaired", partName(l, d["part"]))
	case protocol.EventReconcileError:
		return l.T("web.event.reconcile_error", partName(l, d["part"]), d["detail"])
	case protocol.EventClockSkew:
		if s, err := strconv.Atoi(d["skew_s"]); err == nil {
			return l.T("web.event.clock_skew_by", fmtMin(l, s/60))
		}
		return l.T("web.event.clock_skew")
	case protocol.EventAgentError:
		return l.T("web.event.agent_error", d["detail"])
	}
	return e.Kind
}

// partName is the display name of a desired-state part; unknown parts
// (from a newer agent) show their code.
func partName(l i18n.Lang, p string) string {
	key := "web.part." + p
	if t := l.T(key); t != key {
		return t
	}
	return p
}

func lockReason(l i18n.Lang, r string) string {
	key := "web.lockreason." + r
	if t := l.T(key); t != key {
		return t
	}
	return r
}

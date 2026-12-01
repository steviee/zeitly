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
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/notify"
	"github.com/steviee/zeitly/internal/server/store"
)

// Ein Rechner gilt als online, wenn er sich in dieser Zeit gemeldet hat.
const onlineWithin = 3 * time.Minute

func urlQueryEscape(s string) string { return url.QueryEscape(s) }

// personName macht aus einem Benutzernamen einen Personennamen: erster
// Buchstabe groß, Trenner werden Leerzeichen („max.mustermann“ → „Max Mustermann“).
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
	s.fail(w, err)
}

// --- Übersicht -----------------------------------------------------------------

type personStatus struct {
	store.Person
	Used, Granted, Left int
	Unlimited           bool
	Status              string // aktiv | gesperrt | aufgebraucht | inaktiv | offline
	StatusText          string
	Device              string
	Apps                []string
	LockUntil           *time.Time
	Locked              bool
	Accounts            int
	RequestsOff         bool // „Heute keine Anfragen mehr“ aktiv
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

func (s *Server) personStatus(p store.Person, now time.Time) (personStatus, error) {
	ps := personStatus{Person: p, RequestsOff: now.Before(p.RequestsOffUntil)}
	rules, err := api.PersonRules(s.Store, p.ID, now)
	if err != nil {
		return ps, err
	}
	ps.Used, ps.Granted = rules.UsedMin, rules.GrantedMin
	rem, unlimited := budget.Remaining(rules, 0)
	ps.Left, ps.Unlimited = rem, unlimited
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
		ps.Status, ps.Locked, ps.LockUntil = "gesperrt", true, lock.Until
		ps.StatusText = "gesperrt bis zur Freigabe"
		if lock.Until != nil {
			ps.StatusText = "gesperrt bis " + lock.Until.Format("15:04")
		}
	case !unlimited && rem == 0:
		ps.Status, ps.StatusText = "aufgebraucht", "Zeit aufgebraucht"
	case active:
		ps.Status, ps.StatusText = "aktiv", "aktiv"
	case ps.Accounts > 0 && !online:
		ps.Status, ps.StatusText = "offline", "Rechner offline"
	default:
		ps.Status, ps.StatusText = "inaktiv", "nicht am Rechner"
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
		s.fail(w, err)
		return
	}
	var data overviewData
	for _, p := range persons {
		ps, err := s.personStatus(p, now)
		if err != nil {
			s.fail(w, err)
			return
		}
		data.Persons = append(data.Persons, ps)
	}
	if data.Requests, err = s.requestViews(true, 50); err != nil {
		s.fail(w, err)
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
		s.fail(w, err)
		return
	}
	redirect(w, r, fmt.Sprintf("/persons/%d", id), name+" angelegt")
}

func (s *Server) back(w http.ResponseWriter, r *http.Request, ok string) {
	to := r.FormValue("back")
	if !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") {
		to = "/"
	}
	redirect(w, r, to, ok)
}

func (s *Server) grant(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	m, err := strconv.Atoi(r.FormValue("minutes"))
	if !ok || err != nil || m < 1 || m > 600 {
		http.Error(w, "ungültige Minuten", http.StatusBadRequest)
		return
	}
	p, err := s.Store.GetPerson(id)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	now := s.now()
	if err := s.Store.AddGrant(id, budget.DayStart(now, p.ResetHHMM), m, "von Hand", by(r)); err != nil {
		s.fail(w, err)
		return
	}
	s.back(w, r, fmt.Sprintf("+%d min für %s", m, p.Name))
}

// parseUntil liest eine Uhrzeit „HH:MM“ als nächsten Zeitpunkt nach now.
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
		http.Error(w, "Uhrzeit bitte als HH:MM", http.StatusBadRequest)
		return
	}
	if err := s.Store.SetLock(id, now, until, by(r)); err != nil {
		s.fail(w, err)
		return
	}
	msg := p.Name + " gesperrt"
	if until != nil {
		msg += " bis " + until.Format("15:04")
	}
	s.back(w, r, msg)
}

// requestsOff schaltet Anfragen bis zum nächsten Tageswechsel ab (on=1)
// oder erlaubt sie wieder (on=0).
func (s *Server) requestsOff(w http.ResponseWriter, r *http.Request) {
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
	msg := "Anfragen von " + p.Name + " wieder erlaubt"
	if r.FormValue("on") == "1" {
		until = budget.NextDayStart(s.now(), p.ResetHHMM)
		msg = "Heute keine Anfragen mehr von " + p.Name
	}
	if err := s.Store.SetRequestsOff(id, until); err != nil {
		s.fail(w, err)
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
		s.fail(w, err)
		return
	}
	s.back(w, r, "Sperre aufgehoben")
}

// --- Person ---------------------------------------------------------------------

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
	if d.personStatus, err = s.personStatus(p, now); err != nil {
		s.fail(w, err)
		return
	}
	d.BudgetUnset = p.BudgetMin == nil
	if d.Month, err = s.Store.DailyTotals(id, p.ResetHHMM, now, 30); err != nil {
		s.fail(w, err)
		return
	}
	d.Week = d.Month[len(d.Month)-7:]
	d.WeekMax, d.MonthMax = maxMinutes(d.Week), maxMinutes(d.Month)
	end := budget.NextDayStart(now, p.ResetHHMM)
	if d.Apps7, err = s.Store.AppUsage(id, end.AddDate(0, 0, -7), end); err != nil {
		s.fail(w, err)
		return
	}
	if d.Apps30, err = s.Store.AppUsage(id, end.AddDate(0, 0, -30), end); err != nil {
		s.fail(w, err)
		return
	}
	d.Apps7, d.Apps30 = top(d.Apps7, 10), top(d.Apps30, 10)
	accounts, err := s.Store.PersonAccounts(id)
	if err != nil {
		s.fail(w, err)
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
			s.fail(w, err)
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
			http.Error(w, "Reset-Uhrzeit bitte als HH:MM", http.StatusBadRequest)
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
		s.fail(w, err)
		return
	}
	redirect(w, r, fmt.Sprintf("/persons/%d", id), "Gespeichert")
}

func (s *Server) deletePerson(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.DeletePerson(id); err != nil {
		s.fail(w, err)
		return
	}
	redirect(w, r, "/", "Person gelöscht")
}

// --- Rechner -----------------------------------------------------------------------

type deviceView struct {
	store.Device
	Online    bool
	PartState string // ok | repariert | Fehler | unbekannt
	Uninstall bool
}

func (s *Server) deviceView(d store.Device, now time.Time) deviceView {
	v := deviceView{Device: d, Online: !d.LastSeen.IsZero() && now.Sub(d.LastSeen) <= onlineWithin, PartState: "unbekannt"}
	if len(d.Parts) > 0 {
		v.PartState = "ok"
		for _, p := range d.Parts {
			switch p.State {
			case protocol.PartError:
				v.PartState = "Fehler"
			case protocol.PartRepaired:
				if v.PartState == "ok" {
					v.PartState = "repariert"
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
		s.fail(w, err)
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
		s.fail(w, err)
		return
	}
	s.render(w, r, "device", data)
}

func (s *Server) saveDevice(w http.ResponseWriter, r *http.Request) {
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
		s.fail(w, err)
		return
	}
	accounts, err := s.Store.Accounts(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	for _, a := range accounts {
		v, present := r.Form["account_"+strconv.Itoa(a.UID)]
		if !present || len(v) == 0 || v[0] == "" {
			continue // keine Entscheidung
		}
		var pid *int64
		if v[0] == "new" {
			// Person aus dem Konto anlegen: Name aus dem Benutzernamen,
			// später auf der Personen-Seite änderbar.
			id, err := s.Store.CreatePerson(personName(a.Username))
			if err != nil {
				s.fail(w, err)
				return
			}
			pid = &id
		} else if v[0] != "none" {
			n, err := strconv.ParseInt(v[0], 10, 64)
			if err != nil {
				http.Error(w, "ungültige Person", http.StatusBadRequest)
				return
			}
			pid = &n
		}
		if err := s.Store.AssignAccount(id, a.UID, pid); err != nil {
			s.fail(w, err)
			return
		}
	}
	redirect(w, r, fmt.Sprintf("/devices/%d", id), "Gespeichert")
}

// uninstallDevice schickt dem Agenten beim nächsten Abgleich den Befehl
// „uninstall“. Er nimmt alle Änderungen zurück und entfernt sich selbst.
func (s *Server) uninstallDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.SetSetting(api.UninstallSetting(id), "1"); err != nil {
		s.fail(w, err)
		return
	}
	redirect(w, r, fmt.Sprintf("/devices/%d", id), "Der Agent entfernt sich beim nächsten Abgleich (innerhalb einer Minute).")
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.DeleteDevice(id); err != nil {
		s.fail(w, err)
		return
	}
	_ = s.Store.SetSetting(api.UninstallSetting(id), "")
	redirect(w, r, "/devices", "Rechner gelöscht")
}

// --- Anfragen -----------------------------------------------------------------------

func (s *Server) requestsPage(w http.ResponseWriter, r *http.Request) {
	open, err := s.requestViews(true, 50)
	if err != nil {
		s.fail(w, err)
		return
	}
	done, err := s.requestViews(false, 100)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, r, "requests", struct{ Open, Done []requestView }{open, done})
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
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
		s.fail(w, err)
		return
	}
	d := r.FormValue("d")
	minutes, err := strconv.Atoi(d)
	approve := err == nil && minutes > 0 && minutes <= 600
	if !approve && d != "no" {
		http.Error(w, "ungültige Auswahl", http.StatusBadRequest)
		return
	}
	now := s.now()
	if _, err := s.Store.DecideRequest(id, approve, minutes, by(r), budget.DayStart(now, p.ResetHHMM), now); errors.Is(err, store.ErrNotFound) {
		s.back(w, r, "Die Anfrage war schon entschieden.")
		return
	} else if err != nil {
		s.fail(w, err)
		return
	}
	msg := "Anfrage von " + p.Name + " abgelehnt"
	if approve {
		msg = fmt.Sprintf("+%d min für %s genehmigt", minutes, p.Name)
	}
	s.back(w, r, msg)
}

// --- Einstellungen ---------------------------------------------------------------------

type settingsData struct {
	Admins                        []store.Admin
	NtfyURL, NtfyTopic, NtfyToken string
	PublicURL                     string
	Rules                         []store.AppRule
	DefaultRules                  []protocol.AppRule
	SSHKey                        string
	Self                          int64
}

func (s *Server) settingsPage(w http.ResponseWriter, r *http.Request) {
	var d settingsData
	var err error
	if d.Admins, err = s.Store.ListAdmins(); err != nil {
		s.fail(w, err)
		return
	}
	get := func(k string) string { v, _ := s.Store.Setting(k); return v }
	d.NtfyURL, d.NtfyTopic, d.NtfyToken, d.PublicURL = get(notify.SettingNtfyURL), get(notify.SettingNtfyTopic), get(notify.SettingNtfyToken), get(notify.SettingPublicURL)
	if d.Rules, err = s.Store.ListAppRules(); err != nil {
		s.fail(w, err)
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
			s.fail(w, err)
			return
		}
	}
	redirect(w, r, "/settings", "Gespeichert")
}

func (s *Server) addAdmin(w http.ResponseWriter, r *http.Request) {
	name, pw := strings.TrimSpace(r.FormValue("name")), r.FormValue("password")
	if name == "" || len(pw) < 8 {
		redirect(w, r, "/settings", "Name und ein Passwort mit mindestens 8 Zeichen angeben.")
		return
	}
	hash, err := HashPassword(pw)
	if err != nil {
		s.fail(w, err)
		return
	}
	if _, err := s.Store.CreateAdmin(name, hash); err != nil {
		redirect(w, r, "/settings", "Diesen Namen gibt es schon.")
		return
	}
	redirect(w, r, "/settings", name+" angelegt")
}

func (s *Server) deleteAdmin(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if se, _ := SessionFrom(r); !ok || se.AdminID == id {
		redirect(w, r, "/settings", "Das eigene Login lässt sich nicht löschen.")
		return
	}
	if err := s.Store.DeleteAdmin(id); err != nil {
		s.fail(w, err)
		return
	}
	redirect(w, r, "/settings", "Login gelöscht")
}

func (s *Server) addRule(w http.ResponseWriter, r *http.Request) {
	rule := protocol.AppRule{
		Key:          strings.TrimSpace(r.FormValue("key")),
		Name:         strings.TrimSpace(r.FormValue("name")),
		ScopePrefix:  strings.TrimSpace(r.FormValue("scope_prefix")),
		CmdlineRegex: strings.TrimSpace(r.FormValue("cmdline_regex")),
	}
	if rule.Key == "" || rule.Name == "" || rule.CmdlineRegex == "" {
		redirect(w, r, "/settings", "Schlüssel, Name und Muster sind nötig.")
		return
	}
	if err := validRegex(rule.CmdlineRegex); err != nil {
		redirect(w, r, "/settings", "Muster ungültig: "+err.Error())
		return
	}
	if _, err := s.Store.AddAppRule(rule); err != nil {
		s.fail(w, err)
		return
	}
	redirect(w, r, "/settings", "Regel angelegt")
}

func (s *Server) deleteRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if err := s.Store.DeleteAppRule(id); err != nil {
		s.fail(w, err)
		return
	}
	redirect(w, r, "/settings", "Regel gelöscht")
}

// --- Ereignisse ------------------------------------------------------------------------

func eventText(e store.Event) string {
	d := e.Data
	switch e.Kind {
	case protocol.EventNetDown:
		return "Netzwerk weg"
	case protocol.EventNetUp:
		if s, err := strconv.Atoi(d["duration_s"]); err == nil {
			return "Netzwerk wieder da nach " + fmtMin((s+59)/60)
		}
		return "Netzwerk wieder da"
	case protocol.EventLocked:
		return "Sitzung gesperrt (" + lockReason(d["reason"]) + ")"
	case protocol.EventTerminated:
		return "Sitzung beendet"
	case protocol.EventRepaired:
		return "repariert: " + partName(d["part"])
	case protocol.EventReconcileError:
		return "Fehler bei " + partName(d["part"]) + ": " + d["detail"]
	case protocol.EventClockSkew:
		if s, err := strconv.Atoi(d["skew_s"]); err == nil {
			return fmt.Sprintf("Uhr weicht um %s ab", fmtMin(s/60))
		}
		return "Uhr weicht ab"
	case protocol.EventAgentError:
		return "Agent-Fehler: " + d["detail"]
	}
	return e.Kind
}

func partName(p string) string {
	if l, ok := partLabels[p]; ok {
		return l
	}
	return p
}

func lockReason(r string) string {
	switch r {
	case "locked_manual":
		return "von Hand"
	case "locked_network":
		return "kein Netzwerk"
	case "locked_budget":
		return "Zeit aufgebraucht"
	}
	return r
}

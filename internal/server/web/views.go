// Helpers that turn the store's data into what the API answers: a kid's
// state, requests, computers, events and time-window notes.
package web

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/store"
)

// A device counts as online if it has reported in within this time.
const onlineWithin = 3 * time.Minute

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
	ps.Windows = limitNote(l, now, rules, rem, unlimited)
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

// --- Person -----------------------------------------------------------------------

func top(apps []store.AppMinutes, n int) []store.AppMinutes {
	if len(apps) > n {
		return apps[:n]
	}
	return apps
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

// --- Requests ---------------------------------------------------------------------

// --- Settings ---------------------------------------------------------------------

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

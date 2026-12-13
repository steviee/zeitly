package web

import (
	"errors"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/store"
)

// Additions from the UX review (docs/specs/2026-12-07-pwa-and-web-push.md,
// section 8.3): answering from a notification without a session, undoing
// a grant, and a day's chronicle per kid.

// --- Deciding from a notification -------------------------------------------------

// DecidedByNotification is the "by" of decisions made with a one-time
// token from a notification.
const DecidedByNotification = "push"

// actionRequest resolves the token in the path to its open request. It
// answers on failure: 410 when the token is unknown, expired or used.
func (s *Server) actionRequest(w http.ResponseWriter, r *http.Request) (store.Request, bool) {
	id, err := s.Store.ActionToken(hashToken(r.PathValue("token")), s.now())
	if errors.Is(err, store.ErrNotFound) {
		apiFail(w, r, http.StatusGone, "action_gone")
		return store.Request{}, false
	} else if err != nil {
		s.apiInternal(w, r, err)
		return store.Request{}, false
	}
	q, err := s.Store.GetRequest(id)
	if err != nil {
		s.apiNotFoundOr(w, r, err)
		return q, false
	}
	return q, true
}

// apiActionRequest shows the request behind a notification's token, so
// the app can offer +15/+30/+60/Nein without a session (iPhone: web app
// notifications have no action buttons).
func (s *Server) apiActionRequest(w http.ResponseWriter, r *http.Request) {
	q, ok := s.actionRequest(w, r)
	if !ok {
		return
	}
	if q.Status != store.RequestOpen {
		s.alreadyDecided(w, r, q.ID)
		return
	}
	writeJSON(w, http.StatusOK, s.oneRequestJSON(q))
}

// apiActionDecide decides with the token instead of a session.
func (s *Server) apiActionDecide(w http.ResponseWriter, r *http.Request) {
	q, ok := s.actionRequest(w, r)
	if !ok {
		return
	}
	var in decideJSON
	if !readJSON(w, r, &in) {
		return
	}
	// A token only stands in for a parent as far as the notification
	// offered: the minutes asked for or one of the fixed choices. More
	// needs a signed-in parent (security review: whoever reads the
	// notification, e.g. on a public ntfy topic, must not grant 600 min).
	if in.Approve && !tokenMinutes(q, in.Minutes) {
		apiFail(w, r, http.StatusUnprocessableEntity, "token_minutes")
		return
	}
	who := DecidedByNotification
	if se, ok := s.session(r); ok {
		who = se.AdminName // signed in after all: name the parent
	}
	s.answerDecision(w, r, q, in, who)
}

// tokenChoices are the minutes a notification offers besides the request's own.
var tokenChoices = []int{15, 30, 60}

// tokenMinutes reports whether a decision by token may grant m minutes.
func tokenMinutes(q store.Request, m int) bool {
	return m == q.Minutes || slices.Contains(tokenChoices, m)
}

// --- Undo a grant -----------------------------------------------------------------

// undoWithin is how long after a grant it can be taken back. The app
// shows "Rückgängig" for 10 seconds; the rest is slack for slow networks.
const undoWithin = 2 * time.Minute

func (s *Server) apiUndoGrant(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	gid, err := strconv.ParseInt(r.PathValue("gid"), 10, 64)
	if err != nil {
		apiFail(w, r, http.StatusNotFound, "not_found")
		return
	}
	// Grants are stamped with the wall clock (store.AddGrant).
	if err := s.Store.DeleteGrant(p.ID, gid, time.Now().Add(-undoWithin)); errors.Is(err, store.ErrNotFound) {
		apiFail(w, r, http.StatusConflict, "undo_too_late")
		return
	} else if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

// --- A kid's day ------------------------------------------------------------------

// timelineEntry is one line of a kid's day, newest first in the answer.
type timelineEntry struct {
	At      time.Time  `json:"at"`
	Until   *time.Time `json:"until,omitempty"` // spans and locks
	Kind    string     `json:"kind"`            // see the OpenAPI enum
	By      string     `json:"by,omitempty"`    // the parent, "push" or empty
	Minutes int        `json:"minutes,omitempty"`
	Reason  string     `json:"reason,omitempty"` // a lock reason or the child's words
	Device  string     `json:"device,omitempty"`
	Text    string     `json:"text"` // the whole line in the request's language
}

// apiTimeline is GET /persons/{id}/timeline?day=YYYY-MM-DD: what happened
// on one of the kid's days (from the reset time on), newest first.
func (s *Server) apiTimeline(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	now := s.now()
	from := budget.DayStart(now, p.ResetHHMM)
	if v := r.URL.Query().Get("day"); v != "" {
		d, err := time.ParseInLocation("2006-01-02", v, now.Location())
		if err != nil {
			apiFail(w, r, http.StatusUnprocessableEntity, "day")
			return
		}
		from = budget.DayStart(d.Add(24*time.Hour-time.Second), p.ResetHHMM) // the day that starts on d
		if !from.Before(now) {
			apiFail(w, r, http.StatusUnprocessableEntity, "day")
			return
		}
	}
	to := from.AddDate(0, 0, 1)
	out, err := s.timeline(r, p, from, to)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Day     time.Time       `json:"day"` // the day's start
		Entries []timelineEntry `json:"entries"`
	}{from, out})
}

func (s *Server) timeline(r *http.Request, p store.Person, from, to time.Time) ([]timelineEntry, error) {
	l := requestLang(r)
	hm := func(t time.Time) string { return t.Format("15:04") }
	who := func(by string) string {
		if by == DecidedByNotification {
			return l.T("web.timeline.by_push")
		}
		return by
	}
	out := []timelineEntry{}
	spans, err := s.Store.UsageSpans(p.ID, from, to)
	if err != nil {
		return nil, err
	}
	for _, sp := range spans {
		until := sp.To
		out = append(out, timelineEntry{At: sp.From, Until: &until, Kind: "used", Minutes: sp.Minutes,
			Text: l.T("web.timeline.used", hm(sp.From), hm(sp.To), fmtMin(l, sp.Minutes))})
	}
	grants, err := s.Store.Grants(p.ID, from, to)
	if err != nil {
		return nil, err
	}
	for _, g := range grants {
		if strings.HasPrefix(g.Reason, store.GrantRequestPrefix) {
			continue // shown with its request
		}
		e := timelineEntry{At: g.Created, Kind: "grant", By: g.By, Minutes: g.Minutes, Until: g.WindowUntil,
			Text: l.T("web.timeline.grant", g.Minutes, who(g.By))}
		if g.WindowUntil != nil {
			e.Text = l.T("web.timeline.grant_window", g.Minutes, who(g.By), hm(*g.WindowUntil))
		}
		out = append(out, e)
	}
	locks, err := s.Store.Locks(p.ID, from, to)
	if err != nil {
		return nil, err
	}
	for _, lk := range locks {
		if !lk.From.Before(from) {
			e := timelineEntry{At: lk.From, Kind: "lock", By: lk.By, Until: lk.Until, Text: l.T("web.timeline.lock", who(lk.By))}
			if lk.Until != nil {
				e.Text = l.T("web.timeline.lock_until", who(lk.By), hm(*lk.Until))
			}
			out = append(out, e)
		}
		if lk.Cleared != nil && !lk.Cleared.Before(from) && lk.Cleared.Before(to) {
			out = append(out, timelineEntry{At: *lk.Cleared, Kind: "unlock", Text: l.T("web.timeline.unlock")})
		}
	}
	requests, err := s.Store.PersonRequests(p.ID, from, to)
	if err != nil {
		return nil, err
	}
	hosts := map[int64]string{}
	host := func(id int64) string {
		if h, ok := hosts[id]; ok {
			return h
		}
		if d, err := s.Store.GetDevice(id); err == nil {
			hosts[id] = d.Hostname
		}
		return hosts[id]
	}
	for _, q := range requests {
		text := l.T("web.timeline.request", q.Minutes)
		if q.Reason != "" {
			text = l.T("web.timeline.request_reason", q.Minutes, q.Reason)
		}
		out = append(out, timelineEntry{At: q.CreatedAt, Kind: "request", Minutes: q.Minutes, Reason: q.Reason, Device: host(q.DeviceID), Text: text})
		if q.DecidedAt == nil {
			continue
		}
		switch q.Status {
		case store.RequestApproved:
			out = append(out, timelineEntry{At: *q.DecidedAt, Kind: "approved", By: q.DecidedBy, Minutes: q.GrantedMin,
				Text: l.T("web.timeline.approved", q.GrantedMin, who(q.DecidedBy))})
		case store.RequestDenied:
			out = append(out, timelineEntry{At: *q.DecidedAt, Kind: "denied", By: q.DecidedBy,
				Text: l.T("web.timeline.denied", who(q.DecidedBy))})
		}
	}
	messages, err := s.Store.PersonMessages(p.ID, from, to)
	if err != nil {
		return nil, err
	}
	for _, m := range messages {
		out = append(out, timelineEntry{At: m.SentAt, Kind: "message", By: m.SentBy, Reason: m.Text,
			Text: l.T("web.timeline.message", who(m.SentBy), m.Text)})
		if m.AckedAt != nil {
			var dev string
			if m.AckedDevice != nil {
				dev = host(*m.AckedDevice)
			}
			out = append(out, timelineEntry{At: *m.AckedAt, Kind: "message_read", Device: dev,
				Text: l.T("web.timeline.message_read", dev)})
		}
	}
	events, err := s.Store.PersonEvents(p.ID, from, to)
	if err != nil {
		return nil, err
	}
	for _, e := range events {
		switch e.Kind {
		case protocol.EventLocked:
			if e.Data["again"] == "1" {
				continue // relocks after an unlock attempt: noise
			}
			out = append(out, timelineEntry{At: e.At, Kind: "locked", Reason: e.Data["reason"], Device: host(e.DeviceID),
				Text: l.T("web.timeline.locked", lockReason(l, e.Data["reason"]), host(e.DeviceID))})
		case protocol.EventTerminated:
			out = append(out, timelineEntry{At: e.At, Kind: "ended", Device: host(e.DeviceID),
				Text: l.T("web.timeline.ended", host(e.DeviceID))})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out, nil
}

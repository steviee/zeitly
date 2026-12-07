package budget

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

// windowHorizon is how many days ahead the windows are looked at. Windows
// repeat weekly, so a week and a day covers every case.
const windowHorizon = 8

// windowSoon is how close an end must be on a day without windows before
// it limits the remaining time: on such a day the child may play until
// midnight, and only when the next day starts locked does the end count,
// early enough for the 10/5/1-minute warnings.
const windowSoon = 60 * time.Minute

// WindowState is the state of the time windows at a moment.
type WindowState struct {
	// Restricted: the windows limit this moment, either because the
	// account is outside a window or because the current window ends
	// (End is set).
	Restricted bool
	// Open: inside a window, an extension or a day without windows.
	Open bool
	// End is the end of the current window or extension, touching ones
	// merged. Zero when nothing ends soon (Open only).
	End time.Time
	// Next is the next start while not Open; zero if none in sight.
	Next time.Time
}

type span struct{ from, to time.Time }

// Windows evaluates the time windows ws (the whole week) at now, in
// now.Location(). extUntil (Unix seconds, 0 = none) opens them until then.
// A weekday without windows is allowed all day; no windows at all means
// no restriction.
func Windows(now time.Time, ws []protocol.Window, extUntil int64) WindowState {
	if len(ws) == 0 {
		return WindowState{Open: true}
	}
	var days [7][]protocol.Window
	for _, w := range ws {
		if w.Weekday >= 0 && w.Weekday <= 6 && w.From < w.To {
			days[w.Weekday] = append(days[w.Weekday], w)
		}
	}
	y, mo, d := now.Date()
	loc := now.Location()
	var spans []span
	for k := -1; k <= windowHorizon; k++ {
		midnight := time.Date(y, mo, d+k, 0, 0, 0, 0, loc)
		day := days[midnight.Weekday()]
		if len(day) == 0 {
			spans = append(spans, span{midnight, time.Date(y, mo, d+k+1, 0, 0, 0, 0, loc)})
			continue
		}
		for _, w := range day {
			spans = append(spans, span{
				time.Date(y, mo, d+k, 0, w.From, 0, 0, loc),
				time.Date(y, mo, d+k, 0, w.To, 0, 0, loc),
			})
		}
	}
	if ext := time.Unix(extUntil, 0); extUntil > 0 && ext.After(now) {
		spans = append(spans, span{now, ext})
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].from.Before(spans[j].from) })
	merged := spans[:1]
	for _, s := range spans[1:] {
		last := &merged[len(merged)-1]
		if !s.from.After(last.to) {
			if s.to.After(last.to) {
				last.to = s.to
			}
			continue
		}
		merged = append(merged, s)
	}
	horizon := time.Date(y, mo, d+windowHorizon, 0, 0, 0, 0, loc)
	// On a day with windows the end counts if it falls today or tomorrow
	// (a window to 24:00 running on into the next day's 00:00 window); an
	// end days away (the following days are free) does not limit now.
	todayRestricted := len(days[now.Weekday()]) > 0
	dayAfter := time.Date(y, mo, d+2, 0, 0, 0, 0, loc)
	for _, s := range merged {
		if s.to.After(now) && !s.from.After(now) {
			st := WindowState{Open: true}
			if (todayRestricted && !s.to.After(dayAfter)) || s.to.Sub(now) <= windowSoon {
				st.Restricted, st.End = true, s.to
			}
			return st
		}
		if s.from.After(now) {
			st := WindowState{Restricted: true}
			if s.from.Before(horizon) {
				st.Next = s.from
			}
			return st
		}
	}
	return WindowState{Restricted: true}
}

// minutesUntil rounds up, so an open window always leaves at least one minute.
func minutesUntil(now, end time.Time) int {
	return int(math.Ceil(end.Sub(now).Minutes()))
}

// GrantOpensWindow says whether a grant of minutes at now also opens the
// windows, and until when: outside a window, or when the window ends
// before the granted minutes are up. It never shortens an extension.
func GrantOpensWindow(now time.Time, ws []protocol.Window, extUntil int64, minutes int) (until time.Time, ok bool) {
	st := Windows(now, ws, extUntil)
	until = now.Add(time.Duration(minutes) * time.Minute).Truncate(time.Second)
	if st.Open && (st.End.IsZero() || !st.End.Before(until)) {
		return time.Time{}, false
	}
	if extUntil >= until.Unix() {
		return time.Time{}, false
	}
	return until, true
}

// ErrWindowOverlap is returned by ValidateDay for overlapping windows.
var ErrWindowOverlap = errors.New("windows overlap")

// ValidateDay checks the windows of one day: each inside 00:00–24:00 with
// from < to, and none overlapping (touching is fine). It sorts ws by start.
func ValidateDay(ws []protocol.Window) error {
	for _, w := range ws {
		if w.From < 0 || w.To > 1440 || w.From >= w.To {
			return fmt.Errorf("invalid window %d–%d", w.From, w.To)
		}
	}
	sort.Slice(ws, func(i, j int) bool { return ws[i].From < ws[j].From })
	for i := 1; i < len(ws); i++ {
		if ws[i].From < ws[i-1].To {
			return ErrWindowOverlap
		}
	}
	return nil
}

// Status is the time situation of an account for display and warnings.
type Status struct {
	Remaining int  // minutes
	Unlimited bool // neither budget nor windows limit the time
	// WindowEnd is set when a window ends before the budget runs out:
	// the warnings then name this time.
	WindowEnd time.Time
	// Next is the next window start while outside a window.
	Next time.Time
}

// StatusAt combines budget and windows: the remaining time is the smaller
// of the remaining budget and the time until the window ends.
func StatusAt(now time.Time, r protocol.AccountRules, localUnsyncedMin int) Status {
	rem, unlimited := budgetRemaining(r, localUnsyncedMin)
	st := Windows(now, r.Windows, r.WindowExtUntil)
	out := Status{Remaining: rem, Unlimited: unlimited}
	switch {
	case !st.Open:
		out.Remaining, out.Unlimited, out.Next = 0, false, st.Next
	case !st.End.IsZero():
		if w := minutesUntil(now, st.End); unlimited || w < rem {
			out.Remaining, out.Unlimited, out.WindowEnd = w, false, st.End
		}
	}
	return out
}

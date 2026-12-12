package loop

import (
	"context"
	"os/user"
	"strconv"
	"time"

	"github.com/steviee/zeitly/internal/agent/locale"
	"github.com/steviee/zeitly/internal/agent/sock"
	"github.com/steviee/zeitly/internal/agent/state"
	"github.com/steviee/zeitly/internal/agent/sys"
	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
)

// The loop also answers the local socket (sock.Handler).

// Now is the clock for socket requests; replaceable in tests.
var Now = time.Now

func (l *Loop) Status(uid int) (remainingMin int, unlimited bool, verdict budget.Verdict, managed bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	ev, ok := l.evaluate(Now(), uid)
	if !ok {
		return 0, false, budget.Allowed, false
	}
	return ev.remaining, ev.unlimited, ev.verdict, true
}

func (l *Loop) Request(uid, minutes int, reason string) error {
	if minutes < 1 || minutes > 240 {
		return ErrBadMinutes
	}
	l.mu.Lock()
	l.init()
	now := Now()
	ev, ok := l.evaluate(now, uid)
	var err error
	switch {
	case !ok:
		err = ErrNotManaged
	case ev.verdict == budget.LockedManual:
		err = ErrLocked
	case l.Client == nil || !l.linkUp || !l.online || ev.verdict == budget.LockedNetwork:
		err = ErrOffline
	case ev.rules.RequestOpen:
		err = ErrAlreadyOpen
	}
	l.mu.Unlock()
	if err != nil {
		return err
	}
	if len(reason) > 500 {
		reason = reason[:500]
	}
	ctx, cancel := context.WithTimeout(context.Background(), RequestTimeout)
	defer cancel()
	if err := l.Client.Request(ctx, protocol.TimeRequest{UID: uid, Minutes: minutes, Reason: reason}); err != nil {
		return err
	}
	l.mu.Lock()
	if r, ok := l.State.Rules[uid]; ok {
		r.RequestOpen = true
		r.RequestMinutes, r.RequestSentAt = minutes, Now().Unix()
		l.State.Rules[uid] = r
	}
	l.save()
	l.mu.Unlock()
	return nil
}

func (l *Loop) PamCheck(name string) (allow bool, msg string) {
	if name == "" || name == "root" {
		return true, ""
	}
	u, err := user.Lookup(name)
	if err != nil {
		return true, ""
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return true, ""
	}
	// The denial is shown to the account trying to log in, so it is in
	// that account's language (read before taking the lock: file I/O).
	lang := i18n.Default
	if l.LocaleRoot != "" {
		lang = locale.ForUser(l.LocaleRoot, name)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	return l.pamDecision(Now(), uid, lang)
}

func (l *Loop) pamDecision(now time.Time, uid int, lang i18n.Lang) (bool, string) {
	ev, ok := l.evaluate(now, uid)
	if !ok || uid == 0 || !ev.verdict.Locked() {
		return true, ""
	}
	return false, state.PamMessage(lang, ev.verdict, now, budget.NextDayStart(now, ev.rules.ResetHHMM), ev.nextOpen)
}

func (l *Loop) Reconcile() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	l.reconcile(Now())
	l.save()
	return nil
}

// StatusExtra returns the state of requests for the indicator and the dialog.
func (l *Loop) StatusExtra(uid int) (requestOpen, requestBlocked, offline bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	ev, ok := l.evaluate(Now(), uid)
	if !ok {
		return false, false, false
	}
	return ev.rules.RequestOpen, ev.rules.RequestBlocked, l.Client == nil || !l.online || !l.linkUp
}

// StatusDetail returns what the status window shows beyond the status line.
func (l *Loop) StatusDetail(uid int) sock.Detail {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	now := Now()
	ev, ok := l.evaluate(now, uid)
	if !ok {
		return sock.Detail{}
	}
	r := ev.rules
	d := sock.Detail{
		Apps:          r.TopApps,
		BlockedReason: r.RequestBlockReason,
		Choices:       sys.RequestChoices,
		ResetAt:       budget.NextDayStart(now, r.ResetHHMM).Unix(),
	}
	if r.DailyBudgetMin != nil {
		d.BudgetMin = *r.DailyBudgetMin + r.GrantedMin
		d.UsedMin = min(r.UsedMin+l.State.LocalSince(uid, now), d.BudgetMin)
		d.NextBudgetMin = *r.DailyBudgetMin
	}
	if !ev.windowEnd.IsZero() {
		d.WindowEnd = ev.windowEnd.Unix()
	}
	if !ev.nextOpen.IsZero() {
		d.WindowNext = ev.nextOpen.Unix()
	}
	if r.RequestOpen {
		d.RequestMinutes, d.RequestSentAt = r.RequestMinutes, r.RequestSentAt
	}
	if m := l.State.Enforce[uid]; m != nil && m.LockedAt != 0 && ev.verdict.Locked() {
		d.GraceUntil = time.Unix(m.LockedAt, 0).Add(enforce.GraceFor(ev.verdict, r.RequestOpen)).Unix()
	}
	if dec, ok := l.decisions[uid]; ok {
		d.Decision, d.DecisionMinutes, d.DecisionAt = dec.status, dec.minutes, dec.at.Unix()
	}
	d.Messages = l.openMessages(uid)
	return d
}

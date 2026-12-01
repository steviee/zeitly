package loop

import (
	"context"
	"os/user"
	"strconv"
	"time"

	"github.com/steviee/zeitly/internal/agent/state"
	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/protocol"
)

// Die Schleife beantwortet auch den lokalen Socket (sock.Handler).

// Now ist die Uhr für Socket-Anfragen; in Tests ersetzbar.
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
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	return l.pamDecision(Now(), name, uid)
}

func (l *Loop) pamDecision(now time.Time, name string, uid int) (bool, string) {
	ev, ok := l.evaluate(now, uid)
	if !ok || uid == 0 {
		return true, ""
	}
	switch ev.verdict {
	case budget.LockedManual:
		return false, state.MsgManual
	case budget.LockedNetwork:
		return false, state.MsgNetwork
	case budget.LockedBudget:
		return state.PamDecision(now, name, uid, l.State)
	}
	return true, ""
}

func (l *Loop) Reconcile() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.init()
	l.reconcile(Now())
	l.save()
	return nil
}

// StatusExtra liefert für Statusanzeige und Dialog den Stand der Anfragen.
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

package api

import (
	"fmt"
	"sort"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/store"
	"github.com/steviee/zeitly/internal/usage"
)

// BuildRules returns the rules for all accounts of a device (spec 6.2).
// Unassigned accounts are unmanaged.
func BuildRules(s *store.Store, deviceID int64, now time.Time) ([]protocol.AccountRules, error) {
	accounts, err := s.Accounts(deviceID)
	if err != nil {
		return nil, err
	}
	persons := map[int64]protocol.AccountRules{}
	var out []protocol.AccountRules
	for _, a := range accounts {
		if a.PersonID == nil {
			out = append(out, protocol.AccountRules{UID: a.UID, Managed: false})
			continue
		}
		r, ok := persons[*a.PersonID]
		if !ok {
			r, err = PersonRules(s, *a.PersonID, now)
			if err != nil {
				return nil, err
			}
			persons[*a.PersonID] = r
		}
		r.UID = a.UID
		out = append(out, r)
	}
	return out, nil
}

// PersonRules returns a person's rules (without UID).
func PersonRules(s *store.Store, personID int64, now time.Time) (protocol.AccountRules, error) {
	p, err := s.GetPerson(personID)
	if err != nil {
		return protocol.AccountRules{}, err
	}
	dayStart := budget.DayStart(now, p.ResetHHMM)
	used, granted, err := s.PersonDay(p.ID, dayStart)
	if err != nil {
		return protocol.AccountRules{}, err
	}
	lock, err := s.ActiveLock(p.ID, now)
	if err != nil {
		return protocol.AccountRules{}, err
	}
	open, err := s.OpenRequest(p.ID, now)
	if err != nil {
		return protocol.AccountRules{}, err
	}
	block, err := RequestBlock(s, p, now)
	if err != nil {
		return protocol.AccountRules{}, err
	}
	apps, err := s.AppUsage(p.ID, dayStart, dayStart.AddDate(0, 0, 1))
	if err != nil {
		return protocol.AccountRules{}, err
	}
	windows, err := s.Windows(p.ID)
	if err != nil {
		return protocol.AccountRules{}, err
	}
	ext, err := s.WindowUntil(p.ID, now)
	if err != nil {
		return protocol.AccountRules{}, err
	}
	r := protocol.AccountRules{
		Windows:            windows,
		RequestBlocked:     block != "",
		RequestBlockReason: block,
		Managed:            true,
		PersonID:           p.ID,
		DailyBudgetMin:     p.BudgetMin,
		GrantedMin:         granted,
		UsedMin:            used,
		ResetHHMM:          p.ResetHHMM,
		NetGraceSec:        p.NetGraceSec,
		NetCountdownSec:    p.NetCountdownSec,
		RequestOpen:        open != nil,
	}
	if !ext.IsZero() {
		r.WindowExtUntil = ext.Unix()
	}
	if open != nil {
		r.RequestMinutes, r.RequestSentAt = open.Minutes, open.CreatedAt.Unix()
	}
	for i, a := range apps {
		if i == protocol.TopAppsMax {
			break
		}
		r.TopApps = append(r.TopApps, protocol.AppMinutes{Key: a.Key, Name: a.Name, Minutes: a.Minutes})
	}
	if lock != nil {
		r.ManualLock = true
		if lock.Until != nil {
			r.ManualLockUntil = lock.Until.Unix()
		}
	}
	return r, nil
}

// BuildDesired maps the persons' switches to the user names of their
// managed accounts on this device (spec 6.6).
func BuildDesired(s *store.Store, d store.Device, sshPubKey string) (protocol.DesiredState, error) {
	want := protocol.DesiredState{
		ServerSSHPubKey: sshPubKey,
		SSHUser:         d.SSHUser,
		AutoUpdates:     d.AutoUpdates,
	}
	accounts, err := s.Accounts(d.ID)
	if err != nil {
		return want, err
	}
	persons := map[int64]store.Person{}
	for _, a := range accounts {
		if a.PersonID == nil {
			continue
		}
		p, ok := persons[*a.PersonID]
		if !ok {
			if p, err = s.GetPerson(*a.PersonID); err != nil {
				return want, err
			}
			persons[p.ID] = p
		}
		want.ManagedUsers = append(want.ManagedUsers, a.Username)
		if p.NetLock {
			want.NetworkLockUsers = append(want.NetworkLockUsers, a.Username)
		}
		if p.NoAdmin {
			want.NoAdminUsers = append(want.NoAdminUsers, a.Username)
		}
		if p.UpdatesAllowed {
			want.UpdatesAllowedUsers = append(want.UpdatesAllowedUsers, a.Username)
		}
	}
	sort.Strings(want.NetworkLockUsers)
	sort.Strings(want.NoAdminUsers)
	sort.Strings(want.UpdatesAllowedUsers)
	sort.Strings(want.ManagedUsers)
	return want, nil
}

// AppRules returns the built-in rules followed by those from the database.
func AppRules(s *store.Store) ([]protocol.AppRule, error) {
	own, err := s.ListAppRules()
	if err != nil {
		return nil, err
	}
	out := usage.DefaultRules()
	for _, r := range own {
		out = append(out, r.AppRule)
	}
	return out, nil
}

// RequestBlock checks a person's optional request limits and returns why
// no request is possible right now ("" = allowed): "disabled" (turned
// off for today), "limit:<n>" (daily limit n reached) or "pause:<min>"
// (minutes until the pause after a denial ends). These are wire codes the
// agent matches literally (see codeNotManaged), not UI text.
func RequestBlock(s *store.Store, p store.Person, now time.Time) (string, error) {
	if !p.RequestsOffUntil.IsZero() && now.Before(p.RequestsOffUntil) {
		return "disabled", nil
	}
	if p.RequestDailyMax <= 0 && p.RequestCooldownMin <= 0 {
		return "", nil
	}
	n, lastDenied, err := s.RequestStats(p.ID, budget.DayStart(now, p.ResetHHMM))
	if err != nil {
		return "", err
	}
	if p.RequestDailyMax > 0 && n >= p.RequestDailyMax {
		return fmt.Sprintf("limit:%d", p.RequestDailyMax), nil
	}
	if p.RequestCooldownMin > 0 && !lastDenied.IsZero() {
		end := lastDenied.Add(time.Duration(p.RequestCooldownMin) * time.Minute)
		if now.Before(end) {
			return fmt.Sprintf("pause:%d", int(end.Sub(now).Minutes())+1), nil
		}
	}
	return "", nil
}

// GrantWindow says until when a grant of minutes at now also opens the
// person's time windows (nil: it does not), see budget.GrantOpensWindow.
func GrantWindow(s *store.Store, personID int64, now time.Time, minutes int) (*time.Time, error) {
	ws, err := s.Windows(personID)
	if err != nil || len(ws) == 0 {
		return nil, err
	}
	ext, err := s.WindowUntil(personID, now)
	if err != nil {
		return nil, err
	}
	var extUnix int64
	if !ext.IsZero() {
		extUnix = ext.Unix()
	}
	until, ok := budget.GrantOpensWindow(now, ws, extUnix, minutes)
	if !ok {
		return nil, nil
	}
	return &until, nil
}

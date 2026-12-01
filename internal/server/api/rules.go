package api

import (
	"sort"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/store"
	"github.com/steviee/zeitly/internal/usage"
)

// BuildRules liefert die Regeln für alle Konten eines Rechners (Spec 6.2).
// Nicht zugeordnete Konten sind „nicht verwaltet“.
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

// PersonRules liefert die Regeln einer Person (ohne UID).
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
	r := protocol.AccountRules{
		Managed:         true,
		PersonID:        p.ID,
		DailyBudgetMin:  p.BudgetMin,
		GrantedMin:      granted,
		UsedMin:         used,
		ResetHHMM:       p.ResetHHMM,
		NetGraceSec:     p.NetGraceSec,
		NetCountdownSec: p.NetCountdownSec,
		RequestOpen:     open != nil,
	}
	if lock != nil {
		r.ManualLock = true
		if lock.Until != nil {
			r.ManualLockUntil = lock.Until.Unix()
		}
	}
	return r, nil
}

// BuildDesired bildet die Schalter der Personen auf die Benutzernamen ihrer
// verwalteten Konten auf diesem Rechner ab (Spec 6.6).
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
	return want, nil
}

// AppRules liefert die mitgelieferten Regeln und die aus der Datenbank.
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

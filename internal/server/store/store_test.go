package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "zeitly.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

var day = time.Date(2026, 12, 1, 4, 0, 0, 0, time.Local) // start of day

// setup creates a person with account 1000 on two devices.
func setup(t *testing.T, s *Store) (person, devA, devB int64) {
	person = must[int64](t)(s.CreatePerson("Ben"))
	devA = must[int64](t)(s.CreateDevice("kid-pc", "kid-pc", "root", "hashA"))
	devB = must[int64](t)(s.CreateDevice("laptop", "laptop", "root", "hashB"))
	for _, d := range []int64{devA, devB} {
		check(t, s.SetAccounts(d, []protocol.Account{{UID: 1000, Username: "ben", Shell: "/bin/bash"}}))
		check(t, s.AssignAccount(d, 1000, &person))
	}
	return
}

func minutes(from time.Time, n int, apps map[string]string) []protocol.MinuteReport {
	var out []protocol.MinuteReport
	for i := 0; i < n; i++ {
		out = append(out, protocol.MinuteReport{UID: 1000, Minute: from.Add(time.Duration(i) * time.Minute).Unix(), Apps: apps})
	}
	return out
}

func TestRecordMinutesIdempotent(t *testing.T) {
	s := open(t)
	p, a, _ := setup(t, s)
	r := minutes(day.Add(10*time.Hour), 25, map[string]string{"steam:1": "Game"})
	check(t, s.RecordMinutes(a, r))
	check(t, s.RecordMinutes(a, r))
	used, granted, err := s.PersonDay(p, day)
	if err != nil || used != 25 || granted != 0 {
		t.Fatalf("used=%d granted=%d err=%v", used, granted, err)
	}
}

func TestParallelMinutesCountOnce(t *testing.T) {
	s := open(t)
	p, a, b := setup(t, s)
	at := day.Add(10 * time.Hour)
	check(t, s.RecordMinutes(a, minutes(at, 1, map[string]string{"steam:1": "Game"})))
	check(t, s.RecordMinutes(b, minutes(at, 1, map[string]string{"desktop:firefox": "Firefox"})))
	used, _, _ := s.PersonDay(p, day)
	if used != 1 {
		t.Fatalf("used=%d", used)
	}
	apps := must[[]AppMinutes](t)(s.AppUsage(p, day, day.AddDate(0, 0, 1)))
	if len(apps) != 2 || apps[0].Minutes != 1 || apps[1].Minutes != 1 {
		t.Fatalf("apps=%+v", apps)
	}
	names := map[string]string{apps[0].Key: apps[0].Name, apps[1].Key: apps[1].Name}
	if names["steam:1"] != "Game" || names["desktop:firefox"] != "Firefox" {
		t.Fatalf("names=%v", names)
	}
}

func TestDayBoundary(t *testing.T) {
	s := open(t)
	p, a, _ := setup(t, s)
	next := day.AddDate(0, 0, 1)
	check(t, s.RecordMinutes(a, minutes(next.Add(-2*time.Minute), 1, nil))) // 03:58
	check(t, s.RecordMinutes(a, minutes(next.Add(time.Minute), 1, nil)))    // 04:01
	if used, _, _ := s.PersonDay(p, day); used != 1 {
		t.Fatalf("old day: %d", used)
	}
	if used, _, _ := s.PersonDay(p, next); used != 1 {
		t.Fatalf("new day: %d", used)
	}
}

func TestGrantsAndLocks(t *testing.T) {
	s := open(t)
	p, _, _ := setup(t, s)
	_, err := s.AddGrant(p, day, 15, "", "mama", nil)
	check(t, err)
	_, err = s.AddGrant(p, day.AddDate(0, 0, -1), 30, "", "mama", nil)
	check(t, err)
	if _, g, _ := s.PersonDay(p, day); g != 15 {
		t.Fatalf("granted=%d", g)
	}
	now := day.Add(12 * time.Hour)
	until := now.Add(time.Hour)
	check(t, s.SetLock(p, now, &until, "papa"))
	if l := must[*Lock](t)(s.ActiveLock(p, now.Add(time.Minute))); l == nil || l.Until == nil || !l.Until.Equal(until) {
		t.Fatalf("lock=%+v", l)
	}
	if l := must[*Lock](t)(s.ActiveLock(p, until.Add(time.Second))); l != nil {
		t.Fatalf("expired lock still active: %+v", l)
	}
	check(t, s.SetLock(p, now, nil, "papa"))
	check(t, s.ClearLock(p, now.Add(time.Minute)))
	if l := must[*Lock](t)(s.ActiveLock(p, now.Add(2*time.Minute))); l != nil {
		t.Fatalf("lock after unlock: %+v", l)
	}
}

func TestCompact(t *testing.T) {
	s := open(t)
	p, a, b := setup(t, s)
	old := day.AddDate(0, 0, -31).Add(10 * time.Hour)
	check(t, s.RecordMinutes(a, minutes(old, 20, map[string]string{"steam:1": "Game"})))
	check(t, s.RecordMinutes(b, minutes(old, 5, map[string]string{"steam:1": "Game"}))) // parallel
	oldDay := day.AddDate(0, 0, -31)
	before := must[[]AppMinutes](t)(s.AppUsage(p, oldDay, oldDay.AddDate(0, 0, 1)))
	usedBefore, _, _ := s.PersonDay(p, oldDay)

	check(t, s.Compact(day.Add(10*time.Hour)))
	check(t, s.Compact(day.Add(10*time.Hour))) // twice: nothing counted double

	var n int
	s.db.QueryRow(`SELECT COUNT(*) FROM usage_minute`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d minutes left over", n)
	}
	after := must[[]AppMinutes](t)(s.AppUsage(p, oldDay, oldDay.AddDate(0, 0, 1)))
	usedAfter, _, _ := s.PersonDay(p, oldDay)
	if usedBefore != 20 || usedAfter != 20 || len(after) != 1 || after[0].Minutes != before[0].Minutes || after[0].Name != "Game" {
		t.Fatalf("before %d %+v, after %d %+v", usedBefore, before, usedAfter, after)
	}
}

func TestSetAccountsKeepsAssignmentByUID(t *testing.T) {
	s := open(t)
	p, a, _ := setup(t, s)
	check(t, s.SetAccounts(a, []protocol.Account{{UID: 1000, Username: "ben2"}, {UID: 1001, Username: "gast"}}))
	acc := must[[]Account](t)(s.Accounts(a))
	if len(acc) != 2 || acc[0].Username != "ben2" || acc[0].PersonID == nil || *acc[0].PersonID != p || !acc[0].Decided {
		t.Fatalf("renamed: %+v", acc)
	}
	if acc[1].PersonID != nil || acc[1].Decided {
		t.Fatalf("new account: %+v", acc[1])
	}
	check(t, s.SetAccounts(a, []protocol.Account{{UID: 1001, Username: "gast"}}))
	acc = must[[]Account](t)(s.Accounts(a))
	if len(acc) != 1 || acc[0].UID != 1001 {
		t.Fatalf("deleted account still present: %+v", acc)
	}
}

func TestRequestLifecycle(t *testing.T) {
	s := open(t)
	p, a, _ := setup(t, s)
	now := day.Add(15 * time.Hour)
	r := must[Request](t)(s.CreateRequest(p, a, 1000, 30, "Homework done", now))
	if open := must[*Request](t)(s.OpenRequest(p, now)); open == nil || open.ID != r.ID {
		t.Fatalf("open: %+v", open)
	}
	check(t, s.AddActionToken("tok", r.ID, now.Add(RequestTTL)))
	if id, err := s.ActionToken("tok", now); err != nil || id != r.ID {
		t.Fatalf("token: %d %v", id, err)
	}
	d := must[Request](t)(s.DecideRequest(r.ID, true, 15, "mama", day, now, nil))
	if d.Status != RequestApproved || d.GrantedMin != 15 {
		t.Fatalf("decided: %+v", d)
	}
	if _, g, _ := s.PersonDay(p, day); g != 15 {
		t.Fatalf("granted=%d", g)
	}
	if _, err := s.ActionToken("tok", now); err != ErrNotFound {
		t.Fatalf("token after decision: %v", err)
	}
	if _, err := s.DecideRequest(r.ID, false, 0, "papa", day, now, nil); err != ErrNotFound {
		t.Fatalf("second decision: %v", err)
	}
	und := must[[]Request](t)(s.UndeliveredDecisions(a))
	if len(und) != 1 {
		t.Fatalf("undelivered: %+v", und)
	}
	check(t, s.MarkDelivered([]int64{und[0].ID}, now))
	if und = must[[]Request](t)(s.UndeliveredDecisions(a)); len(und) != 0 {
		t.Fatalf("after delivery: %+v", und)
	}

	// Open requests expire after 12 hours.
	r2 := must[Request](t)(s.CreateRequest(p, a, 1000, 15, "", now))
	if open := must[*Request](t)(s.OpenRequest(p, now.Add(RequestTTL+time.Second))); open != nil {
		t.Fatalf("not expired: %+v", open)
	}
	if got := must[Request](t)(s.GetRequest(r2.ID)); got.Status != RequestExpired {
		t.Fatalf("status=%s", got.Status)
	}
}

func TestPersonBudgetAndEvents(t *testing.T) {
	s := open(t)
	p, a, _ := setup(t, s)
	got := must[Person](t)(s.GetPerson(p))
	if got.BudgetMin != nil || got.ResetHHMM != "04:00" || got.NetGraceSec != 120 {
		t.Fatalf("defaults: %+v", got)
	}
	m := 90
	got.BudgetMin, got.NetLock = &m, true
	check(t, s.UpdatePerson(got))
	got = must[Person](t)(s.GetPerson(p))
	if got.BudgetMin == nil || *got.BudgetMin != 90 || !got.NetLock {
		t.Fatalf("saved: %+v", got)
	}
	check(t, s.SetBudget(p, nil))
	if got = must[Person](t)(s.GetPerson(p)); got.BudgetMin != nil {
		t.Fatalf("no limit: %+v", got)
	}

	ev := []protocol.Event{{ID: "e1", Kind: protocol.EventNetDown, At: 100}, {ID: "e2", Kind: protocol.EventNetUp, At: 200, Data: map[string]string{"duration_s": "100"}}}
	check(t, s.AddEvents(a, ev))
	check(t, s.AddEvents(a, ev))
	list := must[[]Event](t)(s.Events(a, 10))
	if len(list) != 2 || list[0].Kind != protocol.EventNetUp || list[0].Data["duration_s"] != "100" {
		t.Fatalf("events=%+v", list)
	}
}

func TestReopenKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "z.db")
	s, err := Open(path)
	check(t, err)
	check(t, s.SetSetting("ntfy_topic", "zeitly"))
	s.Close()
	s, err = Open(path)
	check(t, err)
	defer s.Close()
	if v, _ := s.Setting("ntfy_topic"); v != "zeitly" {
		t.Fatalf("setting=%q", v)
	}
}

func TestDeleteDeviceClearsUninstall(t *testing.T) {
	s := open(t)
	id := must[int64](t)(s.CreateDevice("a", "", "", "h1"))
	check(t, s.SetSetting("device_uninstall_1", "1"))
	check(t, s.DeleteDevice(id))
	id2 := must[int64](t)(s.CreateDevice("b", "", "", "h2"))
	if v, _ := s.Setting(fmt.Sprintf("device_uninstall_%d", id2)); v != "" {
		t.Fatalf("new device %d inherits the uninstall command", id2)
	}
}

// Migration 003 keeps German for installations that existed before the UI
// became bilingual, and leaves fresh installations to the setup.
func TestLanguageMigration(t *testing.T) {
	fresh := open(t)
	if v, _ := fresh.Setting(SettingLanguage); v != "" || fresh.Language() != i18n.EN {
		t.Fatalf("fresh install: %q %s", v, fresh.Language())
	}

	path := filepath.Join(t.TempDir(), "z.db")
	s, err := Open(path)
	check(t, err)
	must[int64](t)(s.CreateAdmin("mama", "hash"))
	// Pretend the database predates migration 003.
	_, err = s.db.Exec(`DELETE FROM schema_migrations WHERE version = 3`)
	check(t, err)
	s.Close()
	s, err = Open(path)
	check(t, err)
	defer s.Close()
	if s.Language() != i18n.DE {
		t.Fatalf("existing install: %s", s.Language())
	}
	check(t, s.SetSetting(SettingLanguage, "xx"))
	if s.Language() != i18n.EN {
		t.Fatalf("invalid value: %s", s.Language())
	}
}

func TestHourlyTotals(t *testing.T) {
	s := open(t)
	p, a, b := setup(t, s)
	midnight := day.Add(-4 * time.Hour)
	check(t, s.RecordMinutes(a, minutes(midnight.Add(30*time.Minute), 10, nil)))              // 00:30, before the reset time
	check(t, s.RecordMinutes(a, minutes(midnight.Add(14*time.Hour+50*time.Minute), 20, nil))) // 14:50 to 15:09
	check(t, s.RecordMinutes(b, minutes(midnight.Add(15*time.Hour), 5, nil)))                 // parallel, counts once
	check(t, s.RecordMinutes(a, minutes(midnight.Add(-5*time.Minute), 5, nil)))               // yesterday
	hours := must[[]HourTotal](t)(s.HourlyTotals(p, midnight.Add(16*time.Hour)))
	if len(hours) != 24 || !hours[0].Start.Equal(midnight) {
		t.Fatalf("hours=%+v", hours)
	}
	want := map[int]int{0: 10, 14: 10, 15: 10}
	for i, h := range hours {
		if h.Minutes != want[i] {
			t.Fatalf("hour %d: %d minutes, want %d", i, h.Minutes, want[i])
		}
	}
}

func TestNoAppMinutes(t *testing.T) {
	s := open(t)
	p, a, b := setup(t, s)
	at := day.Add(10 * time.Hour)
	check(t, s.RecordMinutes(a, minutes(at, 10, nil)))                                            // 10:00-10:09 without apps
	check(t, s.RecordMinutes(b, minutes(at.Add(5*time.Minute), 10, map[string]string{"x": "X"}))) // 10:05-10:14 with an app
	n := must[int](t)(s.NoAppMinutes(p, day, day.AddDate(0, 0, 1)))
	if n != 5 {
		t.Fatalf("no app minutes = %d, want 5", n)
	}
}

package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/netwatch"
	"github.com/steviee/zeitly/internal/protocol"
)

var loc = time.UTC

func at(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		panic(err)
	}
	return t
}

func intp(i int) *int { return &i }

func managed(budget *int, used int) protocol.AccountRules {
	return protocol.AccountRules{UID: 1000, Managed: true, PersonID: 1, DailyBudgetMin: budget, UsedMin: used, ResetHHMM: "04:00", NetGraceSec: 120, NetCountdownSec: 900}
}

func TestLoadMissing(t *testing.T) {
	s, err := Load(filepath.Join(t.TempDir(), "nope"))
	if err != nil || s == nil || len(s.Rules) != 0 {
		t.Fatalf("got %+v, %v", s, err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "zeitly")
	s := New()
	s.Rules[1000] = managed(intp(60), 10)
	s.LastSync = at("2026-12-01 15:00").Unix()
	s.Net = netwatch.Snapshot{DownSince: 123, ExpiredLatched: true}
	s.Enforce[1000] = &enforce.Memory{WarnedAt: map[int]bool{10: true}, LockedAt: 5}
	s.Record(1000, at("2026-12-01 15:01"), map[string]string{"steam:1": "Spiel"})
	s.AddEvent(protocol.EventNetDown, at("2026-12-01 15:02"), map[string]string{"x": "y"})
	s.AppliedParts = []string{"pam"}
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, stateFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm: %v %v", fi.Mode(), err)
	}
	if di, _ := os.Stat(dir); di.Mode().Perm() != 0o700 {
		t.Errorf("dir perm: %v", di.Mode())
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Net.ExpiredLatched || got.Net.DownSince != 123 {
		t.Errorf("net: %+v", got.Net)
	}
	if *got.Rules[1000].DailyBudgetMin != 60 || got.LastSync != s.LastSync {
		t.Errorf("rules: %+v", got.Rules)
	}
	if !got.Enforce[1000].WarnedAt[10] || got.Enforce[1000].LockedAt != 5 {
		t.Errorf("enforce: %+v", got.Enforce[1000])
	}
	if len(got.Pending) != 1 || got.Pending[0].Apps["steam:1"] != "Spiel" {
		t.Errorf("pending: %+v", got.Pending)
	}
	if len(got.Events) != 1 || got.Events[0].ID == "" || got.Events[0].Kind != protocol.EventNetDown {
		t.Errorf("events: %+v", got.Events)
	}
	if strings.Join(got.AppliedParts, ",") != "pam" {
		t.Errorf("parts: %v", got.AppliedParts)
	}
}

func TestLoadCorrupt(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, stateFile), []byte("{kaputt"), 0o600)
	if _, err := Load(dir); err == nil {
		t.Error("expected error for corrupt state")
	}
}

func TestRecorderDedup(t *testing.T) {
	s := New()
	s.Record(1000, at("2026-12-01 15:01").Add(5*time.Second), map[string]string{"a": "A"})
	s.Record(1000, at("2026-12-01 15:01").Add(40*time.Second), map[string]string{"b": "B"})
	s.Record(1001, at("2026-12-01 15:01"), nil)
	if len(s.Pending) != 2 {
		t.Fatalf("pending: %+v", s.Pending)
	}
	p := s.Pending[0]
	if p.UID != 1000 || p.Minute != at("2026-12-01 15:01").Unix() || len(p.Apps) != 2 {
		t.Errorf("report: %+v", p)
	}
	if n := s.LocalSince(1000, at("2026-12-01 15:02")); n != 1 {
		t.Errorf("LocalSince: %d", n)
	}
}

func TestAck(t *testing.T) {
	s := New()
	s.Record(1000, at("2026-12-01 15:01"), nil)
	s.Record(1000, at("2026-12-01 15:02"), nil)
	sent := s.Pending[len(s.Pending)-1].Minute
	s.Record(1000, at("2026-12-01 15:03"), nil) // arrived during the sync
	s.Ack(sent, nil)
	if len(s.Pending) != 1 || s.LocalSince(1000, at("2026-12-01 15:04")) != 1 {
		t.Errorf("after ack: %+v", s.Pending)
	}
	s.AddEvent("a", at("2026-12-01 15:00"), nil)
	s.AddEvent("b", at("2026-12-01 15:00"), nil)
	sentEvents := EventIDs(s.Events[:1])
	s.AddEvent("c", at("2026-12-01 15:00"), nil) // added during the sync
	s.Ack(0, sentEvents)
	s.Ack(0, sentEvents) // a second sync with the same request drops nothing more
	if len(s.Events) != 2 || s.Events[0].Kind != "b" || s.Events[1].Kind != "c" {
		t.Errorf("events: %+v", s.Events)
	}
}

func TestLocalSinceIgnoresPreviousDay(t *testing.T) {
	s := New()
	s.Rules[1000] = managed(intp(60), 0)
	s.Record(1000, at("2026-12-01 03:58"), nil)
	s.Record(1000, at("2026-12-01 04:01"), nil)
	if n := s.LocalSince(1000, at("2026-12-01 04:02")); n != 1 {
		t.Errorf("got %d", n)
	}
}

func TestEffectiveRulesDayRollover(t *testing.T) {
	s := New()
	r := managed(intp(60), 60)
	r.GrantedMin = 15
	s.Rules[1000] = r
	s.LastSync = at("2026-12-01 03:59").Unix()
	got, ok := s.EffectiveRules(1000, at("2026-12-01 03:59"))
	if !ok || got.UsedMin != 60 || got.GrantedMin != 15 {
		t.Errorf("same day: %+v", got)
	}
	got, _ = s.EffectiveRules(1000, at("2026-12-01 04:01"))
	if got.UsedMin != 0 || got.GrantedMin != 0 || *got.DailyBudgetMin != 60 {
		t.Errorf("new day: %+v", got)
	}
}

func TestPamDecision(t *testing.T) {
	now := at("2026-12-01 15:00")
	fresh := func(r protocol.AccountRules) *State {
		s := New()
		s.Rules[r.UID] = r
		s.LastSync = now.Add(-time.Minute).Unix()
		return s
	}
	cases := []struct {
		name  string
		user  string
		uid   int
		s     *State
		allow bool
		msg   string
	}{
		{"root", "root", 0, fresh(protocol.AccountRules{UID: 0, Managed: true, DailyBudgetMin: intp(0)}), true, ""},
		{"unknown", "guest", 1005, fresh(managed(intp(0), 0)), true, ""},
		{"not managed", "parent", 1000, fresh(protocol.AccountRules{UID: 1000}), true, ""},
		{"time left", "ben", 1000, fresh(managed(intp(60), 10)), true, ""},
		{"budget used up", "ben", 1000, fresh(managed(intp(60), 60)), false, "Keine Bildschirmzeit mehr für heute. Wieder ab 04:00."},
		{"no limit", "ben", 1000, fresh(managed(nil, 999)), true, ""},
		{"empty state", "ben", 1000, New(), true, ""},
		{"nil state", "ben", 1000, nil, true, ""},
	}
	for _, c := range cases {
		allow, msg := PamDecision(now, c.user, c.uid, c.s, i18n.DE)
		if allow != c.allow || msg != c.msg {
			t.Errorf("%s: got %v %q", c.name, allow, msg)
		}
	}

	s := fresh(managed(intp(60), 0))
	s.Rules[1000] = func() protocol.AccountRules { r := managed(intp(60), 0); r.ManualLock = true; return r }()
	if allow, msg := PamDecision(now, "ben", 1000, s, i18n.DE); allow || msg != "Von deinen Eltern gesperrt." {
		t.Errorf("manual: %v %q", allow, msg)
	}

	s = fresh(managed(intp(60), 0))
	s.Net = netwatch.Snapshot{ExpiredLatched: true}
	if allow, msg := PamDecision(now, "ben", 1000, s, i18n.DE); allow || msg != "Keine Netzwerkverbindung. Anmeldung erst wieder mit Netzwerk." {
		t.Errorf("net: %v %q", allow, msg)
	}
	// Countdown expired but not latched yet (the agent was not running).
	s.Net = netwatch.Snapshot{DownSince: now.Add(-20 * time.Minute).Unix()}
	if allow, _ := PamDecision(now, "ben", 1000, s, i18n.DE); allow {
		t.Error("expired countdown by time must deny")
	}
	s.Net = netwatch.Snapshot{DownSince: now.Add(-5 * time.Minute).Unix()}
	if allow, _ := PamDecision(now, "ben", 1000, s, i18n.DE); !allow {
		t.Error("running countdown must allow")
	}
	// Minutes counted locally but not synced yet count too.
	s = fresh(managed(intp(60), 58))
	s.Record(1000, now.Add(-2*time.Minute), nil)
	s.Record(1000, now.Add(-1*time.Minute), nil)
	if allow, _ := PamDecision(now, "ben", 1000, s, i18n.DE); allow {
		t.Error("unsynced minutes must count")
	}
	// After the day rolls over without a server: allowed again.
	s = fresh(managed(intp(60), 60))
	s.LastSync = at("2026-12-01 03:00").Unix()
	if allow, _ := PamDecision(at("2026-12-01 05:00"), "ben", 1000, s, i18n.DE); !allow {
		t.Error("day rollover must allow")
	}
}

func TestPamCheck(t *testing.T) {
	now := at("2026-12-01 15:00")
	dir := t.TempDir()
	s := New()
	s.Rules[1000] = managed(intp(60), 60)
	s.LastSync = now.Unix()
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	lookup := func(u string) (int, error) {
		if u == "ben" {
			return 1000, nil
		}
		return 0, os.ErrNotExist
	}
	errAsk := func(string) (bool, string, error) { return false, "", os.ErrNotExist }
	german := func(string) i18n.Lang { return i18n.DE }

	if code, msg := PamCheck(PamCheckDeps{User: "ben", LookupUID: lookup, Ask: errAsk, Lang: german, Dir: dir, Now: now}); code != 1 || !strings.Contains(msg, "Keine Bildschirmzeit") {
		t.Errorf("fallback to file: %d %q", code, msg)
	}
	if code, _ := PamCheck(PamCheckDeps{User: "ben", LookupUID: lookup, Dir: filepath.Join(dir, "x"), Now: now}); code != 0 {
		t.Error("missing state must allow")
	}
	os.WriteFile(filepath.Join(dir, stateFile), []byte("{"), 0o600)
	if code, _ := PamCheck(PamCheckDeps{User: "ben", LookupUID: lookup, Dir: dir, Now: now}); code != 0 {
		t.Error("corrupt state must allow")
	}
	if code, _ := PamCheck(PamCheckDeps{User: "unknown", LookupUID: lookup, Dir: dir, Now: now}); code != 0 {
		t.Error("unknown user must allow")
	}
	deny := func(string) (bool, string, error) { return false, "Von deinen Eltern gesperrt.", nil }
	if code, msg := PamCheck(PamCheckDeps{User: "ben", LookupUID: lookup, Ask: deny, Dir: dir, Now: now}); code != 1 || msg != "Von deinen Eltern gesperrt." {
		t.Errorf("socket answer: %d %q", code, msg)
	}
	allow := func(string) (bool, string, error) { return true, "", nil }
	if code, _ := PamCheck(PamCheckDeps{User: "ben", LookupUID: lookup, Ask: allow, Dir: dir, Now: now}); code != 0 {
		t.Error("socket allow must win")
	}
	if code, _ := PamCheck(PamCheckDeps{User: "root", LookupUID: lookup, Ask: deny, Dir: dir, Now: now}); code != 0 {
		t.Error("root always allowed")
	}
}

// TestPamMessageLanguages: every denial reason has a text in both languages.
func TestPamMessageLanguages(t *testing.T) {
	next := at("2026-12-02 04:00")
	now := at("2026-12-01 21:00")  // a Tuesday
	open := at("2026-12-04 07:00") // Friday
	cases := []struct {
		v      budget.Verdict
		en, de string
	}{
		{budget.LockedBudget, "No screen time left for today. Back at 04:00.", "Keine Bildschirmzeit mehr für heute. Wieder ab 04:00."},
		{budget.LockedManual, "Locked by your parents.", "Von deinen Eltern gesperrt."},
		{budget.LockedNetwork, "No network connection. You can sign in again once the network is back.", "Keine Netzwerkverbindung. Anmeldung erst wieder mit Netzwerk."},
		{budget.LockedWindow, "Screen time is over for now. Back on Friday at 07:00.", "Nutzungszeit vorbei. Wieder ab Freitag 07:00."},
	}
	for _, c := range cases {
		if got := PamMessage(i18n.EN, c.v, now, next, open); got != c.en {
			t.Errorf("%v en: %q", c.v, got)
		}
		if got := PamMessage(i18n.DE, c.v, now, next, open); got != c.de {
			t.Errorf("%v de: %q", c.v, got)
		}
	}
}

// TestPamCheckPerUserLanguage: without a running agent the denial is in the
// language of the account that tries to log in, not of anyone else.
func TestPamCheckPerUserLanguage(t *testing.T) {
	now := at("2026-12-01 15:00")
	dir := t.TempDir()
	s := New()
	s.Rules[1000] = managed(intp(60), 60)
	r := managed(intp(60), 60)
	r.UID = 1001
	s.Rules[1001] = r
	s.LastSync = now.Unix()
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	uids := map[string]int{"ben": 1000, "anna": 1001}
	lookup := func(u string) (int, error) {
		if uid, ok := uids[u]; ok {
			return uid, nil
		}
		return 0, os.ErrNotExist
	}
	langs := map[string]i18n.Lang{"ben": i18n.DE, "anna": i18n.EN}
	lang := func(u string) i18n.Lang { return langs[u] }
	if code, msg := PamCheck(PamCheckDeps{User: "ben", LookupUID: lookup, Lang: lang, Dir: dir, Now: now}); code != 1 || msg != "Keine Bildschirmzeit mehr für heute. Wieder ab 04:00." {
		t.Errorf("ben: %d %q", code, msg)
	}
	if code, msg := PamCheck(PamCheckDeps{User: "anna", LookupUID: lookup, Lang: lang, Dir: dir, Now: now}); code != 1 || msg != "No screen time left for today. Back at 04:00." {
		t.Errorf("anna: %d %q", code, msg)
	}
	// Without a language function the text is English.
	if _, msg := PamCheck(PamCheckDeps{User: "ben", LookupUID: lookup, Dir: dir, Now: now}); msg != "No screen time left for today. Back at 04:00." {
		t.Errorf("default: %q", msg)
	}
	// A denial from the agent without a text gets the generic one.
	empty := func(string) (bool, string, error) { return false, "", nil }
	if _, msg := PamCheck(PamCheckDeps{User: "ben", LookupUID: lookup, Ask: empty, Lang: lang, Dir: dir, Now: now}); msg != "Anmeldung von zeitly gesperrt." {
		t.Errorf("generic: %q", msg)
	}
}

func TestSetMessagesForgetsDone(t *testing.T) {
	s := New()
	s.MsgShown[1], s.MsgShown[2] = 10, 20
	s.MsgRead[2] = 30
	s.SetMessages([]protocol.Message{{ID: 1, UID: 1000, Text: "a"}})
	if len(s.Messages) != 1 || s.MsgShown[1] != 10 || len(s.MsgShown) != 1 || len(s.MsgRead) != 0 {
		t.Fatalf("shown=%v read=%v", s.MsgShown, s.MsgRead)
	}
}

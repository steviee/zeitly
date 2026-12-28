package loop

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/agent/reconcile"
	"github.com/steviee/zeitly/internal/agent/state"
	"github.com/steviee/zeitly/internal/agent/sys"
	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/netwatch"
	"github.com/steviee/zeitly/internal/protocol"
)

type fakeClient struct {
	mu       sync.Mutex
	err      error
	resp     protocol.SyncResponse
	reqs     []protocol.SyncRequest
	requests []protocol.TimeRequest
	reqErr   error
	fetched  []string
}

func (f *fakeClient) Sync(_ context.Context, r protocol.SyncRequest) (protocol.SyncResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, r)
	if f.err != nil {
		return protocol.SyncResponse{}, f.err
	}
	return f.resp, nil
}

func (f *fakeClient) Request(_ context.Context, r protocol.TimeRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r)
	if f.reqErr == nil {
		for i := range f.resp.Rules { // like the server: the request is open
			if f.resp.Rules[i].UID == r.UID {
				f.resp.Rules[i].RequestOpen = true
				f.resp.Rules[i].RequestMinutes, f.resp.Rules[i].RequestSentAt = r.Minutes, Now().Unix()
			}
		}
	}
	return f.reqErr
}

func (f *fakeClient) FetchBinary(_ context.Context, version, sha, dst string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.fetched = append(f.fetched, version)
	return nil
}

func ptr(n int) *int { return &n }

type harness struct {
	l        *Loop
	sessions *sys.FakeSessions
	link     *sys.FakeLink
	runner   *sys.FakeRunner
	client   *fakeClient
	dir      string
}

// t0 is in the middle of the day, far from the reset at 04:00.
var t0 = time.Date(2026, 12, 1, 15, 0, 30, 0, time.Local)

func newHarness(t *testing.T, rules ...protocol.AccountRules) *harness {
	t.Helper()
	h := &harness{
		sessions: &sys.FakeSessions{},
		link:     &sys.FakeLink{},
		runner:   &sys.FakeRunner{},
		client:   &fakeClient{err: errors.New("server gone")},
		dir:      t.TempDir(),
	}
	st := state.New()
	for _, r := range rules {
		st.Rules[r.UID] = r
	}
	st.LastSync = t0.Add(-time.Minute).Unix()
	h.l = &Loop{
		Sessions: h.sessions, Link: h.link, Runner: h.runner, Client: h.client,
		State: st, Dir: h.dir, Version: "v1", Hostname: "pc-test",
		Async:      func(f func()) { f() },
		LocaleRoot: germanRoot(t),
		Passwd:     testPasswd,
	}
	return h
}

// germanRoot is a file system root whose system locale is German; most
// tests below therefore see German texts. TestLoopLanguagePerAccount covers
// English and the per-account choice.
func germanRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "etc/locale.conf"), "LANG=de_DE.UTF-8\n")
	return root
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func testPasswd() ([]PasswdEntry, error) {
	var out []PasswdEntry
	for uid, name := range map[int]string{1000: "ben", 1001: "anna", 1002: "carl"} {
		out = append(out, PasswdEntry{Account: protocol.Account{UID: uid, Username: name, Shell: "/bin/bash"}, Home: "/home/" + name})
	}
	return out, nil
}

func limited(uid, budgetMin, used int) protocol.AccountRules {
	return protocol.AccountRules{UID: uid, Managed: true, DailyBudgetMin: ptr(budgetMin), UsedMin: used, ResetHHMM: "04:00"}
}

func (h *harness) active(uid int, id string) {
	h.sessions.Sessions = append(h.sessions.Sessions, enforce.Session{ID: id, UID: uid, Active: true})
}

func (h *harness) notes() []string {
	var out []string
	for _, a := range h.runner.Notified {
		out = append(out, a.Title+"|"+a.Body)
	}
	return out
}

func TestLoopServerDown(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 40)) // 20 minutes left
	h.active(1000, "3")
	for i := 0; i < 19; i++ {
		h.l.Tick(t0.Add(time.Duration(i) * time.Minute))
		if len(h.sessions.Locked) > 0 {
			t.Fatalf("locked after %d ticks", i+1)
		}
	}
	want := []string{"Noch 10 Minuten Bildschirmzeit", "Noch 5 Minuten Bildschirmzeit", "Noch 1 Minute Bildschirmzeit"}
	got := h.notes()
	if len(got) != 3 {
		t.Fatalf("warnings: %v", got)
	}
	for i, w := range want {
		if !strings.HasPrefix(got[i], w+"|") {
			t.Errorf("warning %d: %q, want %q", i, got[i], w)
		}
		if h.runner.Notified[i].RequestButton {
			t.Errorf("request button offered without a server")
		}
	}
	h.l.Tick(t0.Add(19 * time.Minute))
	if len(h.sessions.Locked) != 1 || h.sessions.Locked[0] != "3" {
		t.Fatalf("no lock after 20 minutes: %v", h.sessions.Locked)
	}
	if len(h.l.State.Pending) != 20 {
		t.Fatalf("buffered minutes: %d", len(h.l.State.Pending))
	}
}

func TestLoopLinkDown(t *testing.T) {
	h := newHarness(t, limited(1000, 1000, 0))
	h.active(1000, "3")
	h.link.Set(false)
	var lockedAt, termAt time.Duration = -1, -1
	for m := 0; m <= 20; m++ {
		d := time.Duration(m) * time.Minute
		h.l.Tick(t0.Add(d))
		if lockedAt < 0 && len(h.sessions.Locked) > 0 {
			lockedAt = d
		}
		if termAt < 0 && len(h.sessions.Terminated) > 0 {
			termAt = d
		}
		if m == 2 {
			n := h.notes()
			if len(n) != 1 || n[0] != "Keine Netzwerkverbindung|Sperre in 15 Minuten." {
				t.Fatalf("at +2m: %v", n)
			}
		}
	}
	if lockedAt != 17*time.Minute || termAt != 19*time.Minute {
		t.Fatalf("locked at %v, terminated at %v", lockedAt, termAt)
	}
	if len(h.client.reqs) != 0 {
		t.Fatal("sync attempted without network")
	}
	st, err := state.Load(h.dir)
	if err != nil || !st.Net.ExpiredLatched {
		t.Fatalf("ExpiredLatched not saved: %+v %v", st.Net, err)
	}
	if ok, msg := state.PamDecision(t0.Add(21*time.Minute), "ben", 1000, st, i18n.DE); ok || msg != "Keine Netzwerkverbindung. Anmeldung erst wieder mit Netzwerk." {
		t.Fatalf("PAM after expiry: %v %q", ok, msg)
	}

	// Network back: lock lifted, event with duration.
	h.link.Set(true)
	h.l.Tick(t0.Add(22 * time.Minute))
	if h.l.State.Net != (netwatch.Snapshot{}) {
		t.Fatalf("network state not reset: %+v", h.l.State.Net)
	}
	var kinds []string
	for _, e := range h.l.State.Events {
		kinds = append(kinds, e.Kind)
	}
	if !strings.Contains(strings.Join(kinds, ","), "net_down") || !strings.Contains(strings.Join(kinds, ","), "net_up") {
		t.Fatalf("events: %v", kinds)
	}
}

// Grace period and countdown are per person, the outage is for the whole machine.
func TestLoopLinkDownPerPerson(t *testing.T) {
	short := limited(1000, 1000, 0)
	short.NetGraceSec, short.NetCountdownSec = 60, 120
	long := limited(1001, 1000, 0)
	h := newHarness(t, short, long)
	h.active(1000, "a")
	h.active(1001, "b")
	h.link.Set(false)
	for m := 0; m <= 4; m++ {
		h.l.Tick(t0.Add(time.Duration(m) * time.Minute))
	}
	if strings.Join(h.sessions.Locked, ",") != "a" {
		t.Fatalf("locked: %v", h.sessions.Locked)
	}
	if h.l.State.Net.ExpiredLatched {
		t.Fatal("expiry latched for everyone although 1001 still has time")
	}
	st, _ := state.Load(h.dir)
	if ok, _ := state.PamDecision(t0.Add(4*time.Minute), "a", 1000, st, i18n.DE); ok {
		t.Fatal("PAM lets 1000 in despite an expired countdown")
	}
	if ok, _ := state.PamDecision(t0.Add(4*time.Minute), "b", 1001, st, i18n.DE); !ok {
		t.Fatal("PAM locks 1001 too early")
	}
}

func TestLoopIdleNotCounted(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0))
	h.sessions.Sessions = []enforce.Session{{ID: "3", UID: 1000, Active: true, Idle: true}, {ID: "4", UID: 1000, Active: false}}
	h.l.Tick(t0)
	if len(h.l.State.Pending) != 0 {
		t.Fatalf("idle session counted: %+v", h.l.State.Pending)
	}
}

func TestLoopLockedNotCounted(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0))
	h.sessions.Sessions = []enforce.Session{{ID: "3", UID: 1000, Active: true, Graphical: true, Locked: true}}
	h.l.Tick(t0)
	if len(h.l.State.Pending) != 0 {
		t.Fatalf("locked session counted: %+v", h.l.State.Pending)
	}
}

// The agent's own idle threshold: the account's "Blank screen: Never"
// does not keep the minutes running, a playing video does.
func TestLoopAwayNotCounted(t *testing.T) {
	for _, c := range []struct {
		name      string
		since     time.Duration
		inhibited bool
		err       error
		counted   bool
	}{
		{"used", 30 * time.Second, false, nil, true},
		{"just under", IdleAfter - time.Second, false, nil, true},
		{"away", IdleAfter, false, nil, false},
		{"away for long", time.Hour, false, nil, false},
		{"video playing", time.Hour, true, nil, true},
		{"desktop not asked", time.Hour, false, errors.New("no bus"), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, limited(1000, 60, 0))
			h.l.Idle = &sys.FakeIdle{Since: map[int]time.Duration{1000: c.since}, Inhibited: map[int]bool{1000: c.inhibited}, Err: c.err}
			h.sessions.Sessions = []enforce.Session{{ID: "3", UID: 1000, Active: true, Graphical: true}}
			h.l.Tick(t0)
			if got := len(h.l.State.Pending) == 1; got != c.counted {
				t.Fatalf("counted %v, want %v", got, c.counted)
			}
		})
	}
}

func TestLoopUnmanagedNotCounted(t *testing.T) {
	h := newHarness(t, protocol.AccountRules{UID: 1001, Managed: false})
	h.active(1001, "5")
	h.active(1002, "6")
	h.l.Tick(t0)
	if len(h.l.State.Pending) != 0 || len(h.runner.Infos) != 0 {
		t.Fatalf("unmanaged account measured: %+v", h.l.State.Pending)
	}
}

func TestLoopTwoSessionsCountOnce(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0))
	h.active(1000, "3")
	h.active(1000, "7")
	h.l.Tick(t0)
	if len(h.l.State.Pending) != 1 {
		t.Fatalf("minutes: %d", len(h.l.State.Pending))
	}
}

func TestLoopDayRollover(t *testing.T) {
	night := time.Date(2026, 12, 2, 3, 59, 10, 0, time.Local)
	h := newHarness(t, limited(1000, 60, 60))
	h.l.State.LastSync = night.Add(-30 * time.Minute).Unix()
	h.active(1000, "3")
	h.l.Tick(night)
	if v, _ := h.l.State.Verdict(night, 1000); v != budget.LockedBudget {
		t.Fatalf("03:59: %v", v)
	}
	if len(h.sessions.Locked) != 1 {
		t.Fatal("03:59 not locked")
	}
	h.sessions.Sessions = nil // terminated
	morning := night.Add(2 * time.Minute)
	h.l.Tick(morning)
	if v, _ := h.l.State.Verdict(morning, 1000); v != budget.Allowed {
		t.Fatalf("04:01: %v", v)
	}
	Now = func() time.Time { return morning }
	defer func() { Now = time.Now }()
	if rem, _, v, _ := h.l.Status(1000); v != budget.Allowed || rem != 60 {
		t.Fatalf("Status 04:01: rem=%d v=%v", rem, v)
	}
}

func TestLoopLoginInfo(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 15))
	h.l.Tick(t0) // start without a session
	h.active(1000, "3")
	h.l.Tick(t0.Add(time.Minute))
	h.l.Tick(t0.Add(2 * time.Minute))
	if len(h.runner.Infos) != 1 || h.runner.Infos[0] != "Heute noch 45 Minuten Bildschirmzeit|" {
		t.Fatalf("Infos: %v", h.runner.Infos)
	}
}

func TestLoopNoLoginInfoForSessionsAtStart(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 15))
	h.active(1000, "3")
	h.l.Tick(t0)
	h.l.Tick(t0.Add(time.Minute))
	if len(h.runner.Infos) != 0 {
		t.Fatalf("Infos: %v", h.runner.Infos)
	}
}

func TestLoopSyncAckAndRules(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0))
	h.active(1000, "3")
	h.l.Tick(t0) // server gone: minute buffered
	h.client.err = nil
	r := limited(1000, 60, 2)
	h.client.resp = protocol.SyncResponse{
		ServerTime:     t0.Add(time.Minute).Unix(),
		Rules:          []protocol.AccountRules{r},
		RequestUpdates: []protocol.RequestUpdate{{UID: 1000, Status: protocol.RequestApproved, Minutes: 30}},
	}
	h.l.Tick(t0.Add(time.Minute))
	last := h.client.reqs[len(h.client.reqs)-1]
	if len(last.Minutes) != 2 || last.Hostname != "pc-test" || last.AgentVersion != "v1" {
		t.Fatalf("sync request: %+v", last)
	}
	if len(h.l.State.Pending) != 0 || h.l.State.Rules[1000].UsedMin != 2 {
		t.Fatalf("after ack: pending=%d rules=%+v", len(h.l.State.Pending), h.l.State.Rules[1000])
	}
	if len(h.runner.Infos) != 1 || h.runner.Infos[0] != "+30 Minuten genehmigt|" {
		t.Fatalf("Infos: %v", h.runner.Infos)
	}
	// New tick without new data: events already acknowledged, nothing twice.
	h.client.resp.RequestUpdates = nil
	h.l.Tick(t0.Add(2 * time.Minute))
	last = h.client.reqs[len(h.client.reqs)-1]
	if len(last.Minutes) != 1 || len(last.Events) != 0 {
		t.Fatalf("second sync: %+v", last)
	}
}

func TestLoopClockSkewOnce(t *testing.T) {
	h := newHarness(t)
	h.client.err = nil
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Add(-10 * time.Minute).Unix()}
	h.l.Tick(t0)
	h.l.Tick(t0.Add(time.Minute))
	h.l.Tick(t0.Add(2 * time.Minute))
	last := h.client.reqs[len(h.client.reqs)-1]
	n := 0
	for _, r := range h.client.reqs {
		for _, e := range r.Events {
			if e.Kind == protocol.EventClockSkew {
				n++
			}
		}
	}
	if n != 1 || len(last.Events) != 0 {
		t.Fatalf("clock_skew reported %d times", n)
	}
}

func TestLoopRequestFlow(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 49)) // after the first minute: 10 left
	h.client.err = nil
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Rules: []protocol.AccountRules{limited(1000, 60, 49)}}
	// Socket requests read Now; keep it on the test day, otherwise the open
	// request counts as yesterday's once the real date moves past t0.
	Now = func() time.Time { return t0.Add(time.Minute) }
	defer func() { Now = time.Now }()
	h.l.Tick(t0) // first sync: online
	h.active(1000, "3")
	h.runner.Click = true
	h.runner.Dialog.Minutes, h.runner.Dialog.Reason, h.runner.Dialog.OK = 30, "homework done", true
	h.l.Tick(t0.Add(time.Minute))
	if len(h.client.requests) != 1 || h.client.requests[0] != (protocol.TimeRequest{UID: 1000, Minutes: 30, Reason: "homework done"}) {
		t.Fatalf("requests: %+v (notes %v)", h.client.requests, h.notes())
	}
	if err := h.l.Request(1000, 15, ""); !errors.Is(err, ErrAlreadyOpen) {
		t.Fatalf("second request: %v", err)
	}
	d := h.l.StatusDetail(1000)
	if d.BudgetMin != 60 || d.UsedMin != 49 || d.NextBudgetMin != 60 || d.RequestMinutes != 30 ||
		d.RequestSentAt != t0.Add(time.Minute).Unix() || len(d.Choices) != 3 || d.GraceUntil != 0 || d.Decision != "" {
		t.Fatalf("detail while open: %+v", d)
	}
	h.client.resp.RequestUpdates = []protocol.RequestUpdate{{UID: 1000, Status: protocol.RequestApproved, Minutes: 30}}
	h.l.Tick(t0.Add(2 * time.Minute))
	if d := h.l.StatusDetail(1000); d.Decision != protocol.RequestApproved || d.DecisionMinutes != 30 || d.DecisionAt != t0.Add(2*time.Minute).Unix() {
		t.Fatalf("detail after the decision: %+v", d)
	}
}

// TestLoopRequestOpensWindow: where the status window is installed, the
// notification button opens it instead of the zenity dialog.
func TestLoopRequestOpensWindow(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 49))
	h.client.err = nil
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Rules: []protocol.AccountRules{limited(1000, 60, 49)}}
	Now = func() time.Time { return t0.Add(time.Minute) }
	defer func() { Now = time.Now }()
	h.l.Tick(t0)
	h.active(1000, "3")
	h.runner.Click, h.runner.WindowOK = true, true
	h.runner.Dialog.Minutes, h.runner.Dialog.OK = 30, true
	h.l.Tick(t0.Add(time.Minute))
	if len(h.runner.Windows) != 1 || h.runner.Windows[0] != 1000 || len(h.client.requests) != 0 {
		t.Fatalf("windows=%v requests=%+v", h.runner.Windows, h.client.requests)
	}
}

func TestLoopRequestErrors(t *testing.T) {
	lock := limited(1001, 60, 0)
	lock.ManualLock = true
	h := newHarness(t, limited(1000, 60, 0), lock)
	if err := h.l.Request(1000, 15, ""); !errors.Is(err, ErrOffline) {
		t.Fatalf("offline: %v", err)
	}
	if err := h.l.Request(1001, 15, ""); !errors.Is(err, ErrLocked) {
		t.Fatalf("locked: %v", err)
	}
	if err := h.l.Request(1002, 15, ""); !errors.Is(err, ErrNotManaged) {
		t.Fatalf("not managed: %v", err)
	}
}

func TestLoopUninstallCommand(t *testing.T) {
	root := t.TempDir()
	var calls []string
	h := newHarness(t)
	h.l.Env = reconcile.Env{Root: root, Exec: func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return nil
	}}
	h.client.err = nil
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Desired: protocol.DesiredState{AutoUpdates: true}}
	h.l.Tick(t0)
	if files := listFiles(t, root); len(files) == 0 {
		t.Fatal("desired state not applied")
	}
	uninstalled := false
	h.l.Uninstall = func() { uninstalled = true }
	h.client.resp.Commands = []protocol.Command{{Kind: protocol.CommandUninstall}}
	h.l.Tick(t0.Add(time.Minute))
	if !uninstalled {
		t.Fatal("Uninstall not called")
	}
	if files := listFiles(t, root); len(files) != 0 {
		t.Fatalf("files left: %v", files)
	}
	n := len(h.client.reqs)
	h.l.Tick(t0.Add(2 * time.Minute))
	if len(h.client.reqs) != n {
		t.Fatal("still syncing after uninstall")
	}
}

func TestLoopSelfUpdate(t *testing.T) {
	h := newHarness(t)
	h.l.BinaryPath = filepath.Join(t.TempDir(), "zeitly-agent")
	exited := 0
	h.l.Exit = func() { exited++ }
	h.client.err = nil
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Desired: protocol.DesiredState{AgentVersion: "v2", AgentSHA256: "abc"}}
	h.l.Tick(t0)
	h.l.Tick(t0.Add(time.Minute)) // no second attempt right after
	if strings.Join(h.client.fetched, ",") != "v2" || exited != 1 {
		t.Fatalf("fetched=%v exited=%d", h.client.fetched, exited)
	}

	// Restart with a binary that still reports v1: no restart loop, only
	// after UpdateRetry a new attempt with an event.
	st, _ := state.Load(h.dir)
	h2 := newHarness(t)
	h2.l.State, h2.l.Dir, h2.l.BinaryPath, h2.l.Exit = st, h.dir, h.l.BinaryPath, func() { exited++ }
	h2.client.err = nil
	h2.client.resp = h.client.resp
	h2.l.Tick(t0.Add(2 * time.Minute))
	if len(h2.client.fetched) != 0 || exited != 1 {
		t.Fatalf("again right after restart: fetched=%v exited=%d", h2.client.fetched, exited)
	}
	h2.l.Tick(t0.Add(UpdateRetry + time.Minute))
	if len(h2.client.fetched) != 1 || exited != 2 {
		t.Fatalf("no new attempt: fetched=%v exited=%d", h2.client.fetched, exited)
	}
	found := false
	for _, e := range h2.l.State.Events {
		found = found || (e.Kind == protocol.EventAgentError && strings.Contains(e.Data["detail"], "running version is v1"))
	}
	if !found {
		t.Fatal("no event about the wrong version")
	}
}

func TestReadPasswd(t *testing.T) {
	p := filepath.Join(t.TempDir(), "passwd")
	os.WriteFile(p, []byte("root:x:0:0::/root:/usr/bin/fish\n"+
		"alex:x:1000:1000::/home/alex:/bin/bash\n"+
		"nobody:x:65534:65534::/:/usr/bin/nologin\n"+
		"svc:x:1001:1001::/var/svc:/usr/bin/nologin\n"+
		"parent:x:1002:1002::/home/parent:/usr/bin/zsh\n"), 0o644)
	got, err := ReadPasswd(p)
	if err != nil || len(got) != 2 || got[0].Username != "alex" || got[0].Home != "/home/alex" || got[1].UID != 1002 {
		t.Fatalf("%+v %v", got, err)
	}
}

func listFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && !strings.Contains(p, "/var/lib/zeitly/") {
			out = append(out, p)
		}
		return nil
	})
	return out
}

func TestQuickSyncOnlyWithOpenRequest(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0))
	h.client.err = nil
	r := limited(1000, 60, 0)
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Rules: []protocol.AccountRules{r}}
	h.l.Tick(t0)
	n := len(h.client.reqs)
	h.l.QuickSync(t0.Add(5 * time.Second))
	if len(h.client.reqs) != n {
		t.Fatal("quick sync without an open request")
	}
	if err := h.l.Request(1000, 15, ""); err != nil {
		t.Fatal(err)
	}
	h.client.resp.RequestUpdates = []protocol.RequestUpdate{{UID: 1000, Status: protocol.RequestApproved, Minutes: 15}}
	h.client.resp.Rules[0].RequestOpen = false
	h.client.resp.Rules[0].GrantedMin = 15
	h.l.QuickSync(t0.Add(10 * time.Second))
	if len(h.client.reqs) != n+1 {
		t.Fatal("no quick sync with an open request")
	}
	last := h.client.reqs[len(h.client.reqs)-1]
	if len(last.Minutes) != 0 || len(last.Events) != 0 || last.Accounts != nil {
		t.Fatalf("quick sync sends data: %+v", last)
	}
	if len(h.runner.Infos) != 1 || h.runner.Infos[0] != "+15 Minuten genehmigt|" {
		t.Fatalf("Infos: %v", h.runner.Infos)
	}
	if h.l.State.Rules[1000].GrantedMin != 15 {
		t.Fatal("rules not applied")
	}
	h.l.QuickSync(t0.Add(15 * time.Second))
	if len(h.client.reqs) != n+1 {
		t.Fatal("still quick-syncing although decided")
	}
}

func TestIndicatorStarted(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0), protocol.AccountRules{UID: 1001})
	h.l.BinaryPath = "/usr/lib/zeitly/zeitly-agent"
	h.l.Tick(t0) // start: no session yet
	h.active(1000, "3")
	h.active(1001, "4")
	h.l.Tick(t0.Add(time.Minute))
	if len(h.runner.Indicators) != 1 || h.runner.Indicators[0] != 1000 {
		t.Fatalf("Indicators: %v", h.runner.Indicators)
	}
	h.l.Tick(t0.Add(2 * time.Minute))
	if len(h.runner.Indicators) != 1 {
		t.Fatalf("restarted without reason: %v", h.runner.Indicators)
	}
	h.l.Tick(t0.Add(ReconcileEvery + time.Minute))
	if len(h.runner.Indicators) != 2 {
		t.Fatalf("not checked after ReconcileEvery: %v", h.runner.Indicators)
	}
}

// TestLoopLanguagePerAccount: each account gets texts in its own language.
// AccountsService wins over the (German) system locale; an account without
// a choice follows the system locale; no locale root means English.
func TestLoopLanguagePerAccount(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 15), limited(1001, 60, 15))
	writeFile(t, filepath.Join(h.l.LocaleRoot, "var/lib/AccountsService/users/anna"), "[User]\nLanguage=en_US.UTF-8\n")
	h.l.Tick(t0)
	h.active(1000, "3")
	h.active(1001, "4")
	h.l.Tick(t0.Add(time.Minute))
	got := map[string]bool{}
	for _, s := range h.runner.Infos {
		got[s] = true
	}
	if len(h.runner.Infos) != 2 || !got["Heute noch 45 Minuten Bildschirmzeit|"] || !got["45 minutes of screen time left today|"] {
		t.Fatalf("Infos: %v", h.runner.Infos)
	}
	if lang := h.l.AccountLang(1001); lang != i18n.EN {
		t.Errorf("AccountLang(1001) = %q", lang)
	}
	if lang := h.l.AccountLang(1000); lang != i18n.DE {
		t.Errorf("AccountLang(1000) = %q", lang)
	}
	if lang := h.l.AccountLang(4242); lang != i18n.EN {
		t.Errorf("unknown uid: %q", lang)
	}

	// A language change takes effect without restarting the agent.
	writeFile(t, filepath.Join(h.l.LocaleRoot, "var/lib/AccountsService/users/ben"), "[User]\nLanguage=en_GB.UTF-8\n")
	if lang := h.l.AccountLang(1000); lang != i18n.EN {
		t.Errorf("after change: %q", lang)
	}

	h.l.LocaleRoot = ""
	if lang := h.l.AccountLang(1000); lang != i18n.EN {
		t.Errorf("no locale root: %q", lang)
	}
}

// TestLoopWarningsCarryLanguage: notifications from the enforcer are in the
// account's language and tell the runner which language to use.
func TestLoopWarningsCarryLanguage(t *testing.T) {
	h := newHarness(t, limited(1001, 60, 49)) // after the first minute: 10 left
	writeFile(t, filepath.Join(h.l.LocaleRoot, "var/lib/AccountsService/users/anna"), "[User]\nLanguage=en_US.UTF-8\n")
	h.active(1001, "4")
	h.l.Tick(t0)
	if len(h.runner.Notified) != 1 || h.runner.Notified[0].Title != "10 minutes of screen time left" || h.runner.Notified[0].Lang != i18n.EN {
		t.Fatalf("notified: %+v", h.runner.Notified)
	}
}

// TestLoopPamDecisionLanguage: the PAM denial from the running agent is in
// the language passed for the account trying to log in.
func TestLoopPamDecisionLanguage(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 60))
	h.l.Tick(t0)
	h.l.mu.Lock()
	defer h.l.mu.Unlock()
	if ok, msg := h.l.pamDecision(t0, 1000, i18n.EN); ok || msg != "No screen time left for today. Back at 04:00." {
		t.Errorf("en: %v %q", ok, msg)
	}
	if ok, msg := h.l.pamDecision(t0, 1000, i18n.DE); ok || msg != "Keine Bildschirmzeit mehr für heute. Wieder ab 04:00." {
		t.Errorf("de: %v %q", ok, msg)
	}
	if ok, _ := h.l.pamDecision(t0, 1001, i18n.DE); !ok {
		t.Error("unmanaged account must be allowed")
	}
}

// GNOME unlocks even when the PAM account check refuses: Guard locks such a
// session again within seconds, not only at the next minute tick.
func TestGuardRelocksUnlockedSession(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 60))
	h.sessions.Sessions = []enforce.Session{{ID: "3", UID: 1000, Active: true, Graphical: true}}
	h.l.Guard(t0) // before the first tick: nothing
	if len(h.sessions.Locked) != 0 {
		t.Fatalf("guard before tick: %v", h.sessions.Locked)
	}
	h.l.Tick(t0)
	if strings.Join(h.sessions.Locked, ",") != "3" {
		t.Fatalf("lock: %v", h.sessions.Locked)
	}
	// The fake does not set Locked, so the session counts as unlocked.
	h.l.Guard(t0.Add(time.Second))
	if len(h.sessions.Locked) != 1 {
		t.Errorf("relocked too early: %v", h.sessions.Locked)
	}
	h.l.Guard(t0.Add(5 * time.Second))
	if strings.Join(h.sessions.Locked, ",") != "3,3" {
		t.Errorf("relock: %v", h.sessions.Locked)
	}
	h.sessions.Sessions[0].Locked = true
	h.l.Guard(t0.Add(10 * time.Second))
	if len(h.sessions.Locked) != 2 {
		t.Errorf("relocked a locked session: %v", h.sessions.Locked)
	}
}

// A grant pushed by the server is applied right away, and a lock from the
// parents is carried out without waiting for the minute tick.
func TestPushSyncAppliesAtOnce(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 10))
	h.sessions.Sessions = []enforce.Session{{ID: "3", UID: 1000, Active: true, Graphical: true}}
	h.client.err = nil
	h.l.Tick(t0)
	if len(h.sessions.Locked) != 0 {
		t.Fatalf("locked too early: %v", h.sessions.Locked)
	}
	r := limited(1000, 60, 10)
	r.ManualLock = true
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Rules: []protocol.AccountRules{r}}
	h.l.PushSync(t0.Add(10 * time.Second))
	if strings.Join(h.sessions.Locked, ",") != "3" {
		t.Fatalf("manual lock not applied at once: %v", h.sessions.Locked)
	}
}

func TestLoopNoSelfUpdateWhenPackaged(t *testing.T) {
	h := newHarness(t)
	root := t.TempDir()
	h.l.Env = reconcile.Env{Root: root, Exec: func(string, ...string) error { return nil }}
	os.MkdirAll(filepath.Join(root, "usr/lib/zeitly"), 0o755)
	os.WriteFile(filepath.Join(root, reconcile.PackagedMarker), nil, 0o644)
	h.l.BinaryPath = filepath.Join(t.TempDir(), "zeitly-agent")
	h.l.Exit = func() { t.Fatal("must not restart") }
	h.client.err = nil
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Desired: protocol.DesiredState{AgentVersion: "v2", AgentSHA256: "abc"}}
	h.l.Tick(t0)
	if len(h.client.fetched) != 0 {
		t.Fatalf("fetched %v", h.client.fetched)
	}
	if len(h.client.reqs) == 0 || !h.client.reqs[0].Packaged {
		t.Fatal("sync must report packaged")
	}
}

// The notification of a new lock waits until the lock screen is up, so it
// wakes the monitors there; warnings go out at once.
func TestLockNotificationWaitsForLockScreen(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 60))
	h.l.LockNotifyDelay = 50 * time.Millisecond
	h.active(1000, "3")
	start := time.Now()
	h.l.Tick(t0)
	if strings.Join(h.sessions.Locked, ",") != "3" || len(h.runner.Notified) != 1 {
		t.Fatalf("lock: %v, notes: %v", h.sessions.Locked, h.notes())
	}
	if d := time.Since(start); d < 50*time.Millisecond {
		t.Errorf("lock notification after %v, want the delay", d)
	}

	h = newHarness(t, limited(1000, 60, 50)) // 10 minutes left: a warning
	h.l.LockNotifyDelay = time.Hour
	h.active(1000, "3")
	start = time.Now()
	h.l.Tick(t0)
	if len(h.runner.Notified) != 1 || time.Since(start) > time.Second {
		t.Fatalf("warning delayed or missing: %v", h.notes())
	}
}

func TestLogAppsOnlyOnChange(t *testing.T) {
	var buf strings.Builder
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	h := newHarness(t)
	h.l.logApps(1000, []string{"app-b.scope=b", "app-a.scope=a"}, nil)
	h.l.logApps(1000, []string{"app-a.scope=a", "app-b.scope=b"}, nil)
	h.l.logApps(1000, nil, []string{"app-tray.scope"})
	got := buf.String()
	if strings.Count(got, "apps of 1000") != 2 ||
		!strings.Contains(got, "apps of 1000: app-a.scope=a, app-b.scope=b; background: none") ||
		!strings.Contains(got, "apps of 1000: none; background: app-tray.scope") {
		t.Errorf("log:\n%s", got)
	}
}

// At boot the network comes up after the agent. FirstSync must fetch the
// rules as soon as it does and lock at once, not at the next minute ticks.
func TestFirstSyncAppliesNewRulesOnceLinkIsUp(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0)) // saved before the shutdown: allowed
	r := limited(1000, 60, 60)               // changed while the PC was off
	h.client.err, h.client.resp = nil, protocol.SyncResponse{Rules: []protocol.AccountRules{r}, ServerTime: t0.Unix()}
	h.link.Set(false)
	h.active(1000, "1")
	h.l.Tick(t0)

	if h.l.FirstSync(t0.Add(time.Second)) {
		t.Fatal("done without a network")
	}
	if len(h.client.reqs) != 0 || len(h.sessions.Locked) != 0 {
		t.Fatalf("synced or locked without a network: %d, %v", len(h.client.reqs), h.sessions.Locked)
	}

	h.link.Set(true)
	h.client.err = errors.New("no route yet")
	if h.l.FirstSync(t0.Add(2 * time.Second)) {
		t.Fatal("done although the server did not answer")
	}
	h.client.err = nil
	if !h.l.FirstSync(t0.Add(3 * time.Second)) {
		t.Fatal("not done after a successful sync")
	}
	if got := h.sessions.Locked; len(got) != 1 || got[0] != "1" {
		t.Fatalf("locked = %v, want [1]", got)
	}
	// The child can ask for more time right away: the link counts as up.
	if n := h.runner.Notified; len(n) != 1 || !n[0].RequestButton {
		t.Fatalf("notified = %+v, want one with a request button", n)
	}
}

// When the first tick already reached the server, FirstSync only applies
// what it brought.
func TestFirstSyncAfterOnlineTick(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0))
	h.client.err, h.client.resp = nil, protocol.SyncResponse{Rules: []protocol.AccountRules{limited(1000, 60, 60)}, ServerTime: t0.Unix()}
	h.active(1000, "1")
	h.l.Tick(t0)
	if !h.l.FirstSync(t0.Add(time.Second)) {
		t.Fatal("not done")
	}
	if len(h.client.reqs) != 1 || len(h.sessions.Locked) != 1 {
		t.Fatalf("syncs = %d, locked = %v; want 1 and [1]", len(h.client.reqs), h.sessions.Locked)
	}
}

func TestFirstSyncWithoutServer(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0))
	h.l.Client = nil
	h.l.Tick(t0)
	if !h.l.FirstSync(t0) {
		t.Fatal("must not wait for a server that is not configured")
	}
}

// An automatic login during a lock starts its session after the tick: Guard
// must lock it within seconds.
func TestGuardLocksNewSession(t *testing.T) {
	r := limited(1000, 60, 0)
	r.ManualLock = true
	h := newHarness(t, r)
	h.l.Tick(t0)
	h.active(1000, "1")
	h.l.Guard(t0.Add(5 * time.Second))
	if strings.Join(h.sessions.Locked, ",") != "1" {
		t.Fatalf("locked = %v, want [1]", h.sessions.Locked)
	}
	if len(h.runner.Notified) != 1 {
		t.Fatalf("notified = %v, want the lock reason", h.runner.Notified)
	}
	h.l.Guard(t0.Add(10 * time.Second))
	if len(h.sessions.Locked) != 1 || len(h.runner.Notified) != 1 {
		t.Fatal("locked or notified twice")
	}
}

// Right after an automatic login GNOME can't show notifications yet.
func TestLockNotificationRetriesWhileDesktopStarts(t *testing.T) {
	r := limited(1000, 60, 0)
	r.ManualLock = true
	h := newHarness(t, r)
	h.l.LockNotifyRetry = time.Millisecond
	h.runner.NotifyErrs = []error{errors.New("no bus"), errors.New("no shell")}
	h.active(1000, "1")
	h.l.Tick(t0)
	if len(h.runner.Notified) != 1 {
		t.Fatalf("notified = %v, want one after two failures", h.runner.Notified)
	}
}

// The PC was shut down during a lock. After the boot logind hands out the
// session ID "1" again: that session must be locked with a reason, not ended
// at once. A restart of the agent alone keeps the running grace period.
func TestLockFromBeforeBootIsForgotten(t *testing.T) {
	for name, tc := range map[string]struct {
		boot       time.Time
		locked     int
		terminated int
	}{
		"booted since":    {t0.Add(-time.Minute), 1, 0},
		"agent restarted": {t0.Add(-24 * time.Hour), 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := limited(1000, 60, 0)
			r.ManualLock = true
			h := newHarness(t, r)
			at := t0.Add(-time.Hour).Unix()
			h.l.State.Enforce = map[int]*enforce.Memory{1000: {LockedAt: at, LockedSessions: map[string]int64{"1": at}}}
			h.l.BootTime = tc.boot
			h.active(1000, "1")
			h.l.Tick(t0)
			if len(h.sessions.Locked) != tc.locked || len(h.sessions.Terminated) != tc.terminated {
				t.Fatalf("locked = %v, terminated = %v", h.sessions.Locked, h.sessions.Terminated)
			}
		})
	}
}

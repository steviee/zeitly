package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/agent/syncclient"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/store"
	"github.com/steviee/zeitly/internal/server/tlsutil"
)

var now = time.Date(2026, 12, 1, 15, 0, 0, 0, time.Local)

type env struct {
	s      *store.Store
	h      *Handler
	person int64
	dev    int64
	other  int64
	notes  []string
}

func (e *env) Request(r store.Request, person, device string) error {
	e.notes = append(e.notes, person+"@"+device)
	return nil
}

func newEnv(t *testing.T) *env {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "z.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	e := &env{s: s}
	e.person, _ = s.CreatePerson("Ben")
	e.dev, _ = s.CreateDevice("kid-pc", "kid-pc", "root", HashToken("tok-a"))
	e.other, _ = s.CreateDevice("laptop", "laptop", "root", HashToken("tok-b"))
	for _, d := range []int64{e.dev, e.other} {
		s.SetAccounts(d, []protocol.Account{{UID: 1000, Username: "ben"}, {UID: 1001, Username: "parent"}})
		s.AssignAccount(d, 1000, &e.person)
		s.AssignAccount(d, 1001, nil)
	}
	e.h = NewHandler(s, "", func() time.Time { return now })
	e.h.Notifier = e
	return e
}

func (e *env) post(t *testing.T, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *env) sync(t *testing.T, req protocol.SyncRequest) protocol.SyncResponse {
	t.Helper()
	rec := e.post(t, "/api/agent/sync", "tok-a", req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync: %d %s", rec.Code, rec.Body)
	}
	var resp protocol.SyncResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func rulesFor(resp protocol.SyncResponse, uid int) protocol.AccountRules {
	for _, r := range resp.Rules {
		if r.UID == uid {
			return r
		}
	}
	return protocol.AccountRules{UID: -1}
}

func TestSyncUnauthorized(t *testing.T) {
	e := newEnv(t)
	for _, tok := range []string{"", "wrong"} {
		if rec := e.post(t, "/api/agent/sync", tok, protocol.SyncRequest{}); rec.Code != http.StatusUnauthorized {
			t.Errorf("token %q: %d", tok, rec.Code)
		}
	}
}

func TestSyncBuildsRules(t *testing.T) {
	e := newEnv(t)
	p, _ := e.s.GetPerson(e.person)
	b := 180
	p.BudgetMin = &b
	e.s.UpdatePerson(p)
	day := time.Date(2026, 12, 1, 4, 0, 0, 0, time.Local)
	e.s.AddGrant(e.person, day, 15, "", "mama", nil)
	var mins []protocol.MinuteReport
	for i := 0; i < 40; i++ {
		mins = append(mins, protocol.MinuteReport{UID: 1000, Minute: day.Add(time.Duration(60+i) * time.Minute).Unix()})
	}
	e.s.RecordMinutes(e.other, mins)
	yesterday := now.AddDate(0, 0, -1)
	e.s.SetLock(e.person, yesterday.Add(-time.Hour), &yesterday, "papa")

	resp := e.sync(t, protocol.SyncRequest{AgentVersion: "v1", Hostname: "kid-pc",
		Accounts: []protocol.Account{{UID: 1000, Username: "ben"}, {UID: 1001, Username: "parent"}}})
	r := rulesFor(resp, 1000)
	if !r.Managed || r.DailyBudgetMin == nil || *r.DailyBudgetMin != 180 || r.GrantedMin != 15 || r.UsedMin != 40 || r.ManualLock {
		t.Fatalf("rules=%+v", r)
	}
	if resp.ServerTime != now.Unix() || len(resp.AppRules) == 0 {
		t.Fatalf("resp=%+v", resp)
	}
	d, _ := e.s.GetDevice(e.dev)
	if d.AgentVersion != "v1" || !d.LastSeen.Equal(now) {
		t.Fatalf("device=%+v", d)
	}
}

func TestSyncRecordsMinutesOnce(t *testing.T) {
	e := newEnv(t)
	m := []protocol.MinuteReport{{UID: 1000, Minute: now.Add(-time.Minute).Truncate(time.Minute).Unix(), Apps: map[string]string{"steam:1": "Spiel"}}}
	e.sync(t, protocol.SyncRequest{Minutes: m})
	resp := e.sync(t, protocol.SyncRequest{Minutes: m}) // retry after a lost response
	if r := rulesFor(resp, 1000); r.UsedMin != 1 {
		t.Fatalf("used=%d", r.UsedMin)
	}
}

func TestRulesForStatusWindow(t *testing.T) {
	e := newEnv(t)
	var m []protocol.MinuteReport
	for i := 1; i <= 8; i++ {
		apps := map[string]string{"rule:minecraft": "Minecraft"}
		if i <= 3 {
			apps["desktop:firefox"] = "Firefox"
		}
		if i <= 6 {
			for k := 0; k < 5; k++ {
				apps["scope:x"+string(rune('a'+k))] = "X"
			}
		}
		m = append(m, protocol.MinuteReport{UID: 1000, Minute: now.Add(-time.Duration(i) * time.Minute).Truncate(time.Minute).Unix(), Apps: apps})
	}
	e.sync(t, protocol.SyncRequest{Minutes: m})
	if rec := e.post(t, "/api/agent/request", "tok-a", protocol.TimeRequest{UID: 1000, Minutes: 30}); rec.Code != http.StatusNoContent {
		t.Fatalf("request: %d", rec.Code)
	}
	r := rulesFor(e.sync(t, protocol.SyncRequest{}), 1000)
	if len(r.TopApps) != protocol.TopAppsMax || r.TopApps[0] != (protocol.AppMinutes{Key: "rule:minecraft", Name: "Minecraft", Minutes: 8}) {
		t.Fatalf("top apps: %+v", r.TopApps)
	}
	if !r.RequestOpen || r.RequestMinutes != 30 || r.RequestSentAt != now.Unix() {
		t.Fatalf("request: open=%v min=%d at=%d", r.RequestOpen, r.RequestMinutes, r.RequestSentAt)
	}
}

func TestSyncNewAccountUnmanaged(t *testing.T) {
	e := newEnv(t)
	resp := e.sync(t, protocol.SyncRequest{Accounts: []protocol.Account{
		{UID: 1000, Username: "ben"}, {UID: 1001, Username: "parent"}, {UID: 1002, Username: "gast"}}})
	if r := rulesFor(resp, 1002); r.UID != 1002 || r.Managed {
		t.Fatalf("new account: %+v", r)
	}
	acc, _ := e.s.Accounts(e.dev)
	if len(acc) != 3 || acc[2].Decided {
		t.Fatalf("accounts=%+v", acc)
	}
}

func TestRequestRejectedWhenLocked(t *testing.T) {
	e := newEnv(t)
	e.s.SetLock(e.person, now.Add(-time.Minute), nil, "papa")
	rec := e.post(t, "/api/agent/request", "tok-a", protocol.TimeRequest{UID: 1000, Minutes: 30})
	if rec.Code != http.StatusConflict || rec.Body.String() != "locked\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
}

func TestRequestFlow(t *testing.T) {
	e := newEnv(t)
	if rec := e.post(t, "/api/agent/request", "tok-a", protocol.TimeRequest{UID: 1001, Minutes: 30}); rec.Code != http.StatusConflict {
		t.Fatalf("unmanaged: %d", rec.Code)
	}
	if rec := e.post(t, "/api/agent/request", "tok-a", protocol.TimeRequest{UID: 1000, Minutes: 30, Reason: "please"}); rec.Code != http.StatusNoContent {
		t.Fatalf("request: %d %s", rec.Code, rec.Body)
	}
	if len(e.notes) != 1 || e.notes[0] != "Ben@kid-pc" {
		t.Fatalf("notes=%v", e.notes)
	}
	if rec := e.post(t, "/api/agent/request", "tok-b", protocol.TimeRequest{UID: 1000, Minutes: 15}); rec.Code != http.StatusConflict || rec.Body.String() != "already open\n" {
		t.Fatalf("second: %d %q", rec.Code, rec.Body)
	}
	if r := rulesFor(e.sync(t, protocol.SyncRequest{}), 1000); !r.RequestOpen {
		t.Fatal("RequestOpen missing")
	}
	open, _ := e.s.OpenRequest(e.person, now)
	e.s.DecideRequest(open.ID, true, 30, "mama", time.Date(2026, 12, 1, 4, 0, 0, 0, time.Local), now, nil)
	resp := e.sync(t, protocol.SyncRequest{})
	if len(resp.RequestUpdates) != 1 || resp.RequestUpdates[0] != (protocol.RequestUpdate{UID: 1000, Status: protocol.RequestApproved, Minutes: 30}) {
		t.Fatalf("updates=%+v", resp.RequestUpdates)
	}
	if r := rulesFor(resp, 1000); r.GrantedMin != 30 || r.RequestOpen {
		t.Fatalf("rules=%+v", r)
	}
	if resp = e.sync(t, protocol.SyncRequest{}); len(resp.RequestUpdates) != 0 {
		t.Fatal("decision delivered twice")
	}
}

func TestDesiredMapsSwitches(t *testing.T) {
	e := newEnv(t)
	p, _ := e.s.GetPerson(e.person)
	p.NetLock, p.NoAdmin = true, true
	e.s.UpdatePerson(p)
	e.s.SetAutoUpdates(e.dev, true)
	e.h.SSHPubKey = "ssh-ed25519 AAAA zeitly-server"
	resp := e.sync(t, protocol.SyncRequest{})
	d := resp.Desired
	if !slices.Equal(d.NetworkLockUsers, []string{"ben"}) || !slices.Equal(d.NoAdminUsers, []string{"ben"}) ||
		len(d.UpdatesAllowedUsers) != 0 || !d.AutoUpdates || d.SSHUser != "root" || d.ServerSSHPubKey == "" {
		t.Fatalf("desired=%+v", d)
	}
	b, _ := json.Marshal(d)
	if bytes.Contains(b, []byte("parent")) {
		t.Fatalf("unmanaged account in desired state: %s", b)
	}
}

func TestUninstallCommand(t *testing.T) {
	e := newEnv(t)
	e.s.SetSetting(UninstallSetting(e.dev), "1")
	resp := e.sync(t, protocol.SyncRequest{})
	if len(resp.Commands) != 1 || resp.Commands[0].Kind != protocol.CommandUninstall {
		t.Fatalf("commands=%+v", resp.Commands)
	}
}

// End to end: the real agent client with a pinned certificate against the
// API, including the self-update.
func TestAgentClientAgainstAPI(t *testing.T) {
	e := newEnv(t)
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "zeitly-agent-v2"), []byte("new binary"), 0o755)
	e.h.BinDir = bin
	cert, fp, err := tlsutil.EnsureCert(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(e.h)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	defer srv.Close()

	c := syncclient.NewClient(syncclient.Config{ServerURL: srv.URL, Token: "tok-a", CertSHA256: fp})
	resp, err := c.Sync(context.Background(), protocol.SyncRequest{AgentVersion: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Desired.AgentVersion != "v2" || len(resp.Desired.AgentSHA256) != 64 {
		t.Fatalf("desired=%+v", resp.Desired)
	}
	dst := filepath.Join(t.TempDir(), "zeitly-agent")
	if err := c.FetchBinary(context.Background(), "v2", resp.Desired.AgentSHA256, dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "new binary" {
		t.Fatalf("binary=%q", b)
	}
	if err := c.Request(context.Background(), protocol.TimeRequest{UID: 1001, Minutes: 15}); err == nil || err.Error() != "not managed" {
		t.Fatalf("request: %v", err)
	}
}

func TestRequestLimits(t *testing.T) {
	e := newEnv(t)
	p, _ := e.s.GetPerson(e.person)
	p.RequestDailyMax, p.RequestCooldownMin = 2, 15
	e.s.UpdatePerson(p)
	day := time.Date(2026, 12, 1, 4, 0, 0, 0, time.Local)
	ask := func() *httptest.ResponseRecorder {
		return e.post(t, "/api/agent/request", "tok-a", protocol.TimeRequest{UID: 1000, Minutes: 15})
	}
	if rec := ask(); rec.Code != http.StatusNoContent {
		t.Fatalf("first: %d", rec.Code)
	}
	open, _ := e.s.OpenRequest(e.person, now)
	e.s.DecideRequest(open.ID, false, 0, "mama", day, now.Add(-5*time.Minute), nil)
	if rec := ask(); rec.Code != http.StatusConflict || rec.Body.String() != "pause:11\n" {
		t.Fatalf("pause: %d %q", rec.Code, rec.Body)
	}
	if r := rulesFor(e.sync(t, protocol.SyncRequest{}), 1000); !r.RequestBlocked || r.RequestBlockReason != "pause:11" {
		t.Fatalf("during the pause: blocked=%v reason=%q", r.RequestBlocked, r.RequestBlockReason)
	}
	e.h.Now = func() time.Time { return now.Add(11 * time.Minute) }
	if rec := ask(); rec.Code != http.StatusNoContent {
		t.Fatalf("after the pause: %d %s", rec.Code, rec.Body)
	}
	open, _ = e.s.OpenRequest(e.person, now.Add(11*time.Minute))
	e.s.DecideRequest(open.ID, true, 15, "mama", day, now.Add(11*time.Minute), nil)
	if rec := ask(); rec.Code != http.StatusConflict || rec.Body.String() != "limit:2\n" {
		t.Fatalf("limit: %d %q", rec.Code, rec.Body)
	}
	// Without limits (the default) and with "No more requests today".
	p.RequestDailyMax, p.RequestCooldownMin = 0, 0
	e.s.UpdatePerson(p)
	e.s.SetRequestsOff(e.person, day.AddDate(0, 0, 1))
	if rec := ask(); rec.Code != http.StatusConflict || rec.Body.String() != "disabled\n" {
		t.Fatalf("turned off: %d %q", rec.Code, rec.Body)
	}
	e.s.SetRequestsOff(e.person, time.Time{})
	if rec := ask(); rec.Code != http.StatusNoContent {
		t.Fatalf("allowed again: %d %s", rec.Code, rec.Body)
	}
}

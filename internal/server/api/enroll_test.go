package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/steviee/zeitly/internal/protocol"
)

func TestEnroll(t *testing.T) {
	e := newEnv(t)
	req := protocol.EnrollRequest{Code: "nope", Hostname: "gaming-pc", AgentVersion: "0.1.0", Packaged: true,
		Accounts: []protocol.Account{{UID: 1000, Username: "mia"}}}
	if rec := e.post(t, "/api/agent/enroll", "", req); rec.Code != http.StatusNotFound {
		t.Fatalf("without Enroll: %d", rec.Code)
	}
	e.h.Enroll = &Enrollments{}
	code, exp := e.h.Enroll.New(now)
	if exp.Sub(now) != EnrollTTL || len(code) != 29 || strings.Count(code, "-") != 5 {
		t.Fatalf("code %q exp %v", code, exp)
	}
	if rec := e.post(t, "/api/agent/enroll", "", req); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong code: %d", rec.Code)
	}
	req.Code = " " + strings.ToUpper(code) + " " // as typed
	rec := e.post(t, "/api/agent/enroll", "", req)
	if rec.Code != http.StatusOK {
		t.Fatalf("enroll: %d %s", rec.Code, rec.Body)
	}
	var resp protocol.EnrollResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Token) != 64 {
		t.Fatalf("%v %+v", err, resp)
	}
	d, err := e.s.DeviceByToken(HashToken(resp.Token))
	if err != nil || d.Hostname != "gaming-pc" || d.SSHHost != "" || !d.Packaged || d.AgentVersion != "0.1.0" {
		t.Fatalf("%+v %v", d, err)
	}
	accs, err := e.s.Accounts(d.ID)
	if err != nil || len(accs) != 1 || accs[0].PersonID != nil {
		t.Fatalf("accounts %+v %v", accs, err)
	}
	// One-time: the same code again is refused.
	if rec := e.post(t, "/api/agent/enroll", "", req); rec.Code != http.StatusForbidden {
		t.Fatalf("second use: %d", rec.Code)
	}
}

// A PC the server knows stays the same device: assignments and token are
// kept, and it is no longer a packaged one.
func TestEnrollKeepsKnownDevice(t *testing.T) {
	e := newEnv(t)
	e.h.Enroll = &Enrollments{}
	kid, err := e.s.CreatePerson("Mia")
	if err != nil {
		t.Fatal(err)
	}
	accs := []protocol.Account{{UID: 1000, Username: "mia"}}
	id, _ := e.s.CreateDevice("kid-pc", "", "", HashToken("old-token"))
	e.s.SetAccounts(id, accs)
	e.s.AssignAccount(id, 1000, &kid)
	e.s.SetPackaged(id, true)
	e.s.SetSetting(UninstallSetting(id), "1")

	code, _ := e.h.Enroll.New(now)
	if dev, open := e.h.Enroll.Status(code, now); dev != 0 || !open {
		t.Fatalf("before: %d %t", dev, open)
	}
	req := protocol.EnrollRequest{Code: code, Hostname: "kid-pc", AgentVersion: "0.2.0", Accounts: accs}
	rec := e.post(t, "/api/agent/enroll", "old-token", req)
	var resp protocol.EnrollResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.Kept || resp.Token != "old-token" {
		t.Fatalf("%v %+v", err, resp)
	}
	d, _ := e.s.GetDevice(id)
	got, _ := e.s.Accounts(id)
	if d.Packaged || d.AgentVersion != "0.2.0" || len(got) != 1 || got[0].PersonID == nil || *got[0].PersonID != kid {
		t.Fatalf("%+v %+v", d, got)
	}
	if v, _ := e.s.Setting(UninstallSetting(id)); v != "" {
		t.Fatal("uninstall still pending")
	}
	if dev, open := e.h.Enroll.Status(code, now); dev != id || open {
		t.Fatalf("after: %d %t", dev, open)
	}

	// The token alone, without a valid code, does nothing.
	if rec := e.post(t, "/api/agent/enroll", "old-token", req); rec.Code != http.StatusForbidden {
		t.Fatalf("used code: %d", rec.Code)
	}
	// Deleted in the app: a new device.
	e.s.DeleteDevice(id)
	req.Code, _ = e.h.Enroll.New(now)
	resp = protocol.EnrollResponse{}
	rec = e.post(t, "/api/agent/enroll", "old-token", req)
	if json.Unmarshal(rec.Body.Bytes(), &resp); resp.Kept || resp.Token == "old-token" || resp.Token == "" {
		t.Fatalf("%+v", resp)
	}
}

func TestEnrollExpiredAndThrottled(t *testing.T) {
	e := newEnv(t)
	e.h.Enroll = &Enrollments{}
	code, _ := e.h.Enroll.New(now.Add(-EnrollTTL - 1))
	if rec := e.post(t, "/api/agent/enroll", "", protocol.EnrollRequest{Code: code}); rec.Code != http.StatusForbidden {
		t.Fatalf("expired: %d", rec.Code)
	}
	for i := 0; i < enrollMaxFails; i++ {
		e.post(t, "/api/agent/enroll", "", protocol.EnrollRequest{Code: "x"})
	}
	good, _ := e.h.Enroll.New(now)
	if rec := e.post(t, "/api/agent/enroll", "", protocol.EnrollRequest{Code: good}); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("throttled: %d", rec.Code)
	}
}

func TestSyncStoresPackaged(t *testing.T) {
	e := newEnv(t)
	e.sync(t, protocol.SyncRequest{AgentVersion: "0.1.0", Packaged: true})
	if d, _ := e.s.GetDevice(e.dev); !d.Packaged {
		t.Fatal("packaged not stored")
	}
	e.sync(t, protocol.SyncRequest{AgentVersion: "0.1.0"})
	if d, _ := e.s.GetDevice(e.dev); d.Packaged {
		t.Fatal("packaged not cleared")
	}
}

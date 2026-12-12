package sock

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
)

type fakeHandler struct {
	lastUID    int
	lastMin    int
	lastReason string
	reconciled bool
	requestErr error
}

func (f *fakeHandler) Status(uid int) (int, bool, budget.Verdict, bool) {
	f.lastUID = uid
	return 42, false, budget.Allowed, true
}

func (f *fakeHandler) Request(uid, minutes int, reason string) error {
	f.lastUID, f.lastMin, f.lastReason = uid, minutes, reason
	return f.requestErr
}

func (f *fakeHandler) PamCheck(user string) (bool, string) {
	if user == "ben" {
		return false, "Von deinen Eltern gesperrt."
	}
	return true, ""
}

func (f *fakeHandler) Reconcile() error { f.reconciled = true; return nil }

func start(t *testing.T, h Handler, peer func(net.Conn) (int, error)) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent.sock")
	ctx, cancel := context.WithCancel(context.Background())
	srv := &Server{Path: path, Handler: h, PeerUID: peer}
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ready) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return path
}

func asUID(uid int) func(net.Conn) (int, error) {
	return func(net.Conn) (int, error) { return uid, nil }
}

func TestStatusUsesPeerCred(t *testing.T) {
	h := &fakeHandler{}
	path := start(t, h, nil) // real SO_PEERCRED
	var resp Response
	if err := Call(path, Request{Op: "status"}, &resp); err != nil {
		t.Fatal(err)
	}
	if h.lastUID != os.Getuid() || resp.RemainingMin != 42 || !resp.Managed || resp.Verdict != "allowed" {
		t.Errorf("uid=%d resp=%+v", h.lastUID, resp)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o666 {
		t.Errorf("mode %v", fi.Mode())
	}
}

func TestUIDNotFromMessage(t *testing.T) {
	h := &fakeHandler{}
	path := start(t, h, asUID(1000))
	var resp Response
	if err := Call(path, Request{Op: "request", Minutes: 30, Reason: "homework", UID: 0}, &resp); err != nil {
		t.Fatal(err)
	}
	if h.lastUID != 1000 || h.lastMin != 30 || h.lastReason != "homework" || resp.Error != "" {
		t.Errorf("handler got uid=%d min=%d reason=%q resp=%+v", h.lastUID, h.lastMin, h.lastReason, resp)
	}
}

func TestRequestError(t *testing.T) {
	h := &fakeHandler{requestErr: errors.New("offline")}
	path := start(t, h, asUID(1000))
	var resp Response
	err := Call(path, Request{Op: "request", Minutes: 15}, &resp)
	if err == nil || resp.Error != "offline" {
		t.Errorf("err=%v resp=%+v", err, resp)
	}
}

func TestPamCheckOnlyRoot(t *testing.T) {
	h := &fakeHandler{}
	path := start(t, h, asUID(1000))
	var resp Response
	if err := Call(path, Request{Op: "pamcheck", User: "ben"}, &resp); err == nil || resp.Error != "forbidden" {
		t.Errorf("non-root: err=%v resp=%+v", err, resp)
	}
	if err := Call(path, Request{Op: "reconcile"}, &resp); err == nil || resp.Error != "forbidden" || h.reconciled {
		t.Errorf("reconcile non-root: err=%v resp=%+v", err, resp)
	}

	path = start(t, h, asUID(0))
	resp = Response{}
	if err := Call(path, Request{Op: "pamcheck", User: "ben"}, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Allow || resp.Message != "Von deinen Eltern gesperrt." {
		t.Errorf("root: %+v", resp)
	}
	if err := Call(path, Request{Op: "reconcile"}, &resp); err != nil || !h.reconciled {
		t.Errorf("reconcile root: %v", err)
	}
}

func TestInvalidJSONKeepsServing(t *testing.T) {
	h := &fakeHandler{}
	path := start(t, h, asUID(1000))
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(2 * time.Second))
	c.Write([]byte("{broken\n"))
	line, _ := bufio.NewReader(c).ReadString('\n')
	c.Close()
	if !strings.Contains(line, `"error"`) {
		t.Errorf("got %q", line)
	}
	var resp Response
	if err := Call(path, Request{Op: "unknown"}, &resp); err == nil || resp.Error == "" {
		t.Errorf("unknown op: %+v", resp)
	}
	if err := Call(path, Request{Op: "status"}, &resp); err != nil {
		t.Errorf("server must keep running: %v", err)
	}
}

func TestStaleSocketReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.sock")
	os.WriteFile(path, nil, 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	go (&Server{Path: path, Handler: &fakeHandler{}}).Serve(ctx, ready)
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not start")
	}
}

func TestCallNoServer(t *testing.T) {
	var resp Response
	if err := Call(filepath.Join(t.TempDir(), "none.sock"), Request{Op: "status"}, &resp); err == nil {
		t.Error("expected error")
	}
}

type langHandler struct{ fakeHandler }

func (langHandler) AccountLang(uid int) i18n.Lang {
	if uid == 1000 {
		return i18n.DE
	}
	return i18n.EN
}

// TestStatusCarriesLanguage: the status answer tells the dialog and the
// indicator which language the calling account uses.
func TestStatusCarriesLanguage(t *testing.T) {
	path := start(t, &langHandler{}, asUID(1000))
	var resp Response
	if err := Call(path, Request{Op: "status"}, &resp); err != nil || resp.Lang != "de" {
		t.Errorf("1000: err=%v lang=%q", err, resp.Lang)
	}
	path = start(t, &langHandler{}, asUID(1001))
	if err := Call(path, Request{Op: "status"}, &resp); err != nil || resp.Lang != "en" {
		t.Errorf("1001: err=%v lang=%q", err, resp.Lang)
	}
	path = start(t, &fakeHandler{}, asUID(1000))
	if err := Call(path, Request{Op: "status"}, &resp); err != nil || resp.Lang != "" {
		t.Errorf("handler without languages: err=%v lang=%q", err, resp.Lang)
	}
}

type detailHandler struct{ fakeHandler }

func (detailHandler) StatusDetail(uid int) Detail {
	return Detail{UsedMin: 95, BudgetMin: 120, Choices: []int{15, 30, 60},
		Apps: []protocol.AppMinutes{{Key: "rule:minecraft", Name: "Minecraft", Minutes: 55}}}
}

// TestStatusCarriesDetail: the details for the status window sit flat in
// the status answer, next to the fields older clients know.
func TestStatusCarriesDetail(t *testing.T) {
	path := start(t, &detailHandler{}, asUID(1000))
	var resp Response
	if err := Call(path, Request{Op: "status"}, &resp); err != nil || len(resp.Apps) != 1 || resp.Apps[0].Name != "Minecraft" {
		t.Fatalf("err=%v apps=%+v", err, resp.Apps)
	}
	b, _ := json.Marshal(resp)
	for _, want := range []string{`"remaining_min":42`, `"used_min":95`, `"budget_min":120`, `"choices":[15,30,60]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s missing in %s", want, b)
		}
	}
}

type ackHandler struct {
	fakeHandler
	acked []string
}

func (a *ackHandler) AckMessage(uid int, id int64) error {
	a.acked = append(a.acked, fmt.Sprintf("%d:%d", id, uid))
	if id == 99 {
		return errors.New("no such message")
	}
	return nil
}

func TestAckMessage(t *testing.T) {
	h := &ackHandler{}
	path := start(t, h, asUID(1000))
	var resp Response
	if err := Call(path, Request{Op: "ack", ID: 8, UID: 0}, &resp); err != nil {
		t.Fatal(err)
	}
	if err := Call(path, Request{Op: "ack", ID: 99}, &resp); err == nil || resp.Error != "no such message" {
		t.Fatalf("unknown message: %v %+v", err, resp)
	}
	if strings.Join(h.acked, ",") != "8:1000,99:1000" {
		t.Fatalf("acked: %v", h.acked)
	}
	// A handler without messages answers like an old agent.
	path = start(t, &fakeHandler{}, asUID(1000))
	if err := Call(path, Request{Op: "ack", ID: 8}, &resp); err == nil || resp.Error != "unknown operation" {
		t.Fatalf("old handler: %v %+v", err, resp)
	}
}

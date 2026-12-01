package sock

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/budget"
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
	path := start(t, h, nil) // echte SO_PEERCRED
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
	if err := Call(path, Request{Op: "request", Minutes: 30, Reason: "Hausaufgaben", UID: 0}, &resp); err != nil {
		t.Fatal(err)
	}
	if h.lastUID != 1000 || h.lastMin != 30 || h.lastReason != "Hausaufgaben" || resp.Error != "" {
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
	if err := Call(path, Request{Op: "pamcheck", User: "ben"}, &resp); err == nil || resp.Error != "verboten" {
		t.Errorf("non-root: err=%v resp=%+v", err, resp)
	}
	if err := Call(path, Request{Op: "reconcile"}, &resp); err == nil || resp.Error != "verboten" || h.reconciled {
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
	c.Write([]byte("{kaputt\n"))
	line, _ := bufio.NewReader(c).ReadString('\n')
	c.Close()
	if !strings.Contains(line, `"error"`) {
		t.Errorf("got %q", line)
	}
	var resp Response
	if err := Call(path, Request{Op: "unbekannt"}, &resp); err == nil || resp.Error == "" {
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

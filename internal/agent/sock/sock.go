// Package sock is the agent's local Unix socket. Through it the status
// dialog and indicator (as the account), the PAM check (as root) and the
// pacman hook (as root) ask the running agent. The caller's UID always
// comes from SO_PEERCRED, never from the message.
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
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
)

// DefaultPath is the socket on the client.
const DefaultPath = "/run/zeitly/agent.sock"

// Handler answers requests on the socket.
type Handler interface {
	Status(uid int) (remainingMin int, unlimited bool, verdict budget.Verdict, managed bool)
	// Request returns errors with codes such as "offline", "locked",
	// "already open", "not managed" (see statusdialog.RequestErrorText).
	// PamCheck's message is already in the language of user.
	Request(uid, minutes int, reason string) error
	PamCheck(user string) (allow bool, msg string)
	Reconcile() error
}

// StatusExtra may additionally be offered by a Handler: state of requests.
type StatusExtra interface {
	StatusExtra(uid int) (requestOpen, requestBlocked, offline bool)
}

// StatusDetailer may additionally be offered by a Handler: the details the
// status window shows (status-window spec 5).
type StatusDetailer interface {
	StatusDetail(uid int) Detail
}

// Detail is the part of "status" only the status window needs. All fields
// are optional: older agents leave them out, older windows ignore them.
type Detail struct {
	UsedMin       int                   `json:"used_min,omitempty"`        // today, all devices
	BudgetMin     int                   `json:"budget_min,omitempty"`      // today's budget including grants
	NextBudgetMin int                   `json:"next_budget_min,omitempty"` // budget after the next reset
	ResetAt       int64                 `json:"reset_at,omitempty"`        // next day start, Unix seconds
	Apps          []protocol.AppMinutes `json:"apps,omitempty"`            // today, most first
	// The open request.
	RequestMinutes int   `json:"request_minutes,omitempty"`
	RequestSentAt  int64 `json:"request_sent_at,omitempty"`
	// BlockedReason is the server's code ("disabled", "limit:<n>",
	// "pause:<min>"), see statusdialog.RequestErrorText.
	BlockedReason string `json:"blocked_reason,omitempty"`
	Choices       []int  `json:"choices,omitempty"` // minutes a request may ask for
	// GraceUntil: the session is locked and will be ended at this time
	// (Unix seconds); 0 = not locked.
	GraceUntil int64 `json:"grace_until,omitempty"`
	// WindowEnd: a time window ends before the budget, at this time; the
	// remaining time counts down to it (Unix seconds, 0 = not so).
	WindowEnd int64 `json:"window_end,omitempty"`
	// WindowNext: locked outside the time windows until this time (Unix
	// seconds, 0 = not so or no start in sight).
	WindowNext int64 `json:"window_next,omitempty"`
	// The last decision on a request of this account since the agent
	// started: "approved" or "denied", minutes granted, Unix seconds.
	Decision        string `json:"decision,omitempty"`
	DecisionMinutes int    `json:"decision_minutes,omitempty"`
	DecisionAt      int64  `json:"decision_at,omitempty"`
	// Messages are the account's unread messages with a "Read" button,
	// oldest first; the window answers them with op "ack".
	Messages []protocol.Message `json:"messages,omitempty"`
}

// MessageAcker may additionally be offered by a Handler: "Read" on a
// message of the calling account (op "ack").
type MessageAcker interface {
	AckMessage(uid int, id int64) error
}

// LangProvider may additionally be offered by a Handler: the language of an
// account. The agent (root) can read AccountsService, the status dialog and
// indicator (running as the account) cannot, so they take it from "status".
type LangProvider interface {
	AccountLang(uid int) i18n.Lang
}

// Request is a request, one JSON line.
type Request struct {
	Op      string `json:"op"` // status | request | ack | pamcheck | reconcile
	Minutes int    `json:"minutes,omitempty"`
	Reason  string `json:"reason,omitempty"`
	User    string `json:"user,omitempty"`
	UID     int    `json:"uid,omitempty"` // ignored
	ID      int64  `json:"id,omitempty"`  // ack: the message
}

// Response is the answer, one JSON line.
type Response struct {
	Error        string `json:"error,omitempty"`
	RemainingMin int    `json:"remaining_min,omitempty"`
	Unlimited    bool   `json:"unlimited,omitempty"`
	Verdict      string `json:"verdict,omitempty"`
	Managed      bool   `json:"managed,omitempty"`
	Allow        bool   `json:"allow,omitempty"`
	// Extra details of "status" for the indicator and the dialog.
	RequestOpen    bool   `json:"request_open,omitempty"`
	RequestBlocked bool   `json:"request_blocked,omitempty"`
	Offline        bool   `json:"offline,omitempty"` // requests not possible right now (no server or network)
	Message        string `json:"message,omitempty"`
	Lang           string `json:"lang,omitempty"` // the account's language ("en", "de"); empty from older agents
	Detail
}

// Server listens on the socket.
type Server struct {
	Path    string
	Handler Handler
	// PeerUID determines the caller's UID; nil = SO_PEERCRED.
	PeerUID func(net.Conn) (int, error)
}

// Serve runs until ctx ends. ready is closed as soon as the socket is
// ready (may be nil).
func (s *Server) Serve(ctx context.Context, ready chan<- struct{}) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	_ = os.Remove(s.Path) // stale socket after a crash
	ln, err := net.Listen("unix", s.Path)
	if err != nil {
		return err
	}
	if err := os.Chmod(s.Path, 0o666); err != nil {
		ln.Close()
		return err
	}
	if ready != nil {
		close(ready)
	}
	peer := s.PeerUID
	if peer == nil {
		peer = PeerCred
	}
	var wg sync.WaitGroup
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			wg.Wait()
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.handle(c, peer)
		}()
	}
}

func (s *Server) handle(c net.Conn, peer func(net.Conn) (int, error)) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(time.Minute)) // request to the server, reconcile
	uid, err := peer(c)
	if err != nil {
		writeResp(c, Response{Error: "unknown caller"})
		return
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		writeResp(c, Response{Error: "invalid request"})
		return
	}
	writeResp(c, s.dispatch(uid, req))
}

func (s *Server) dispatch(uid int, req Request) Response {
	h := s.Handler
	switch req.Op {
	case "status":
		rem, unl, v, managed := h.Status(uid)
		resp := Response{RemainingMin: rem, Unlimited: unl, Verdict: v.String(), Managed: managed}
		if x, ok := h.(StatusExtra); ok {
			resp.RequestOpen, resp.RequestBlocked, resp.Offline = x.StatusExtra(uid)
		}
		if x, ok := h.(LangProvider); ok {
			resp.Lang = string(x.AccountLang(uid))
		}
		if x, ok := h.(StatusDetailer); ok && managed {
			resp.Detail = x.StatusDetail(uid)
		}
		return resp
	case "request":
		if err := h.Request(uid, req.Minutes, req.Reason); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{}
	case "ack":
		x, ok := h.(MessageAcker)
		if !ok {
			return Response{Error: "unknown operation"}
		}
		if err := x.AckMessage(uid, req.ID); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{}
	case "pamcheck":
		if uid != 0 {
			return Response{Error: "forbidden"}
		}
		allow, msg := h.PamCheck(req.User)
		return Response{Allow: allow, Message: msg}
	case "reconcile":
		if uid != 0 {
			return Response{Error: "forbidden"}
		}
		if err := h.Reconcile(); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{}
	}
	return Response{Error: "unknown operation"}
}

func writeResp(c net.Conn, r Response) {
	b, _ := json.Marshal(r)
	_, _ = c.Write(append(b, '\n'))
}

// PeerCred reads the caller's UID via SO_PEERCRED.
func PeerCred(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("not a Unix connection")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *unix.Ucred
	var cerr error
	if err := raw.Control(func(fd uintptr) {
		cred, cerr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if cerr != nil {
		return 0, cerr
	}
	return int(cred.Uid), nil
}

// CallTimeout limits one call of Call.
var CallTimeout = 5 * time.Second

// Call sends a request and reads the answer. If the answer contains an
// error, Call also returns it as error.
func Call(path string, req Request, resp *Response) error {
	return CallTimeoutPath(path, CallTimeout, req, resp)
}

// CallTimeoutPath is Call with its own timeout.
func CallTimeoutPath(path string, timeout time.Duration, req Request, resp *Response) error {
	c, err := net.DialTimeout("unix", path, timeout)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(timeout))
	b, _ := json.Marshal(req)
	if _, err := c.Write(append(b, '\n')); err != nil {
		return err
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil {
		return err
	}
	*resp = Response{}
	if err := json.Unmarshal(line, resp); err != nil {
		return err
	}
	if resp.Error != "" {
		return fmt.Errorf("%s", resp.Error)
	}
	return nil
}

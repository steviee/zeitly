// Package sock ist der lokale Unix-Socket des Agenten. Über ihn fragen der
// Status-Dialog (als Konto), der PAM-Check (als root) und der pacman-Hook
// (als root) den laufenden Agenten. Die UID des Aufrufers stammt immer aus
// SO_PEERCRED, nie aus der Nachricht.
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
)

// DefaultPath ist der Socket auf dem Client.
const DefaultPath = "/run/zeitly/agent.sock"

// Handler beantwortet Anfragen am Socket.
type Handler interface {
	Status(uid int) (remainingMin int, unlimited bool, verdict budget.Verdict, managed bool)
	// Request liefert Fehler mit Texten wie "offline", "gesperrt",
	// "bereits offen", "nicht verwaltet".
	Request(uid, minutes int, reason string) error
	PamCheck(user string) (allow bool, msg string)
	Reconcile() error
}

// StatusExtra kann ein Handler zusätzlich anbieten: Stand der Anfragen.
type StatusExtra interface {
	StatusExtra(uid int) (requestOpen, requestBlocked, offline bool)
}

// Request ist eine Anfrage, eine JSON-Zeile.
type Request struct {
	Op      string `json:"op"` // status | request | pamcheck | reconcile
	Minutes int    `json:"minutes,omitempty"`
	Reason  string `json:"reason,omitempty"`
	User    string `json:"user,omitempty"`
	UID     int    `json:"uid,omitempty"` // wird ignoriert
}

// Response ist die Antwort, eine JSON-Zeile.
type Response struct {
	Error        string `json:"error,omitempty"`
	RemainingMin int    `json:"remaining_min,omitempty"`
	Unlimited    bool   `json:"unlimited,omitempty"`
	Verdict      string `json:"verdict,omitempty"`
	Managed      bool   `json:"managed,omitempty"`
	Allow        bool   `json:"allow,omitempty"`
	// Zusatzangaben zu „status“ für Statusanzeige und Dialog.
	RequestOpen    bool   `json:"request_open,omitempty"`
	RequestBlocked bool   `json:"request_blocked,omitempty"`
	Offline        bool   `json:"offline,omitempty"` // Anfragen gerade nicht möglich (kein Server oder Netz)
	Message        string `json:"message,omitempty"`
}

// Server lauscht auf dem Socket.
type Server struct {
	Path    string
	Handler Handler
	// PeerUID ermittelt die UID des Aufrufers; nil = SO_PEERCRED.
	PeerUID func(net.Conn) (int, error)
}

// Serve läuft, bis ctx endet. ready wird geschlossen, sobald der Socket
// bereitsteht (darf nil sein).
func (s *Server) Serve(ctx context.Context, ready chan<- struct{}) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	_ = os.Remove(s.Path) // veralteter Socket nach Absturz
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
	_ = c.SetDeadline(time.Now().Add(time.Minute)) // Anfrage an den Server, Reconcile
	uid, err := peer(c)
	if err != nil {
		writeResp(c, Response{Error: "unbekannter Aufrufer"})
		return
	}
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		writeResp(c, Response{Error: "ungültige Anfrage"})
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
		return resp
	case "request":
		if err := h.Request(uid, req.Minutes, req.Reason); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{}
	case "pamcheck":
		if uid != 0 {
			return Response{Error: "verboten"}
		}
		allow, msg := h.PamCheck(req.User)
		return Response{Allow: allow, Message: msg}
	case "reconcile":
		if uid != 0 {
			return Response{Error: "verboten"}
		}
		if err := h.Reconcile(); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{}
	}
	return Response{Error: "unbekannte Operation"}
}

func writeResp(c net.Conn, r Response) {
	b, _ := json.Marshal(r)
	_, _ = c.Write(append(b, '\n'))
}

// PeerCred liest die UID des Aufrufers per SO_PEERCRED.
func PeerCred(c net.Conn) (int, error) {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return 0, errors.New("keine Unix-Verbindung")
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

// CallTimeout begrenzt einen Aufruf von Call.
var CallTimeout = 5 * time.Second

// Call schickt eine Anfrage und liest die Antwort. Enthält die Antwort einen
// Fehler, liefert Call ihn zusätzlich als error.
func Call(path string, req Request, resp *Response) error {
	return CallTimeoutPath(path, CallTimeout, req, resp)
}

// CallTimeoutPath ist Call mit eigenem Timeout.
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

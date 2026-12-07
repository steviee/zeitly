package web

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/steviee/zeitly/internal/agent/syncclient"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/provision"
	"github.com/steviee/zeitly/internal/server/store"
)

// Wizard is the "Add computer" wizard (spec 7.3).
type Wizard struct {
	Signer     ssh.Signer
	HostKeys   *provision.HostKeys
	AgentURL   string // written to the agent configuration
	CertSHA256 string
	BinDir     string
	// Dial can be replaced in tests.
	Dial func(host, user string, sudoPassword []byte) (provision.Runner, error)

	mu    sync.Mutex
	state map[string]*wizardState
}

// The wizard forgets a run (and any sudo password) after this time.
const wizardTTL = 15 * time.Minute

type wizardState struct {
	ID       string
	Host     string
	User     string
	Facts    provision.Facts
	Accounts []protocol.Account
	Runner   provision.Runner
	Created  time.Time
	DeviceID int64
	Started  time.Time
}

func (z *Wizard) dial(host, user string, pw []byte) (provision.Runner, error) {
	if z.Dial != nil {
		return z.Dial(host, user, pw)
	}
	return provision.Dial(host, user, z.Signer, pw, z.HostKeys)
}

func (z *Wizard) routes(s *Server, mux *http.ServeMux) {
	mux.HandleFunc("GET /devices/new", func(w http.ResponseWriter, r *http.Request) { s.wizardStart(w, r, wizardPage{User: "root"}) })
	mux.HandleFunc("POST /devices/new", s.wizardConnect)
	mux.HandleFunc("POST /wizard/{wid}", s.wizardInstall)
	mux.HandleFunc("GET /wizard/{wid}/wait", s.wizardWait)
}

type wizardPage struct {
	Step     string // start | accounts | wait
	Host     string
	User     string
	Error    string
	SSHKey   string
	State    *wizardState
	Persons  []store.Person
	Missing  []string
	Device   int64
	TimedOut bool
}

func (s *Server) wizardStart(w http.ResponseWriter, r *http.Request, p wizardPage) {
	p.Step, p.SSHKey = "start", s.SSHKey
	s.render(w, r, "device_new", p)
}

func (z *Wizard) put(st *wizardState) {
	z.mu.Lock()
	defer z.mu.Unlock()
	if z.state == nil {
		z.state = map[string]*wizardState{}
	}
	for id, old := range z.state {
		if time.Since(old.Created) > wizardTTL {
			if old.Runner != nil {
				provision.Close(old.Runner)
			}
			delete(z.state, id)
		}
	}
	z.state[st.ID] = st
}

func (z *Wizard) get(id string) *wizardState {
	z.mu.Lock()
	defer z.mu.Unlock()
	st := z.state[id]
	if st != nil && time.Since(st.Created) > wizardTTL {
		return nil
	}
	return st
}

func (s *Server) wizardConnect(w http.ResponseWriter, r *http.Request) {
	z := s.Wizard
	l := requestLang(r)
	page := wizardPage{Host: strings.TrimSpace(r.FormValue("host")), User: strings.TrimSpace(r.FormValue("user"))}
	if page.User == "" {
		page.User = "root"
	}
	if page.Host == "" || strings.ContainsAny(page.Host, " /") || strings.ContainsAny(page.User, " :/'\"") {
		page.Error = l.T("web.wizard.err_input")
		w.WriteHeader(http.StatusBadRequest)
		s.wizardStart(w, r, page)
		return
	}
	pw := []byte(r.FormValue("sudo_password"))
	runner, err := z.dial(page.Host, page.User, pw)
	if err != nil {
		page.Error = l.T("web.wizard.err_connect", err.Error())
		w.WriteHeader(http.StatusBadGateway)
		s.wizardStart(w, r, page)
		return
	}
	facts, err := provision.Check(runner)
	var accounts []protocol.Account
	if err == nil {
		accounts, err = provision.ListAccounts(runner)
	}
	if err != nil {
		provision.Close(runner)
		page.Error = l.T("web.wizard.err_check", err.Error())
		w.WriteHeader(http.StatusBadRequest)
		s.wizardStart(w, r, page)
		return
	}
	st := &wizardState{ID: randomHex(16), Host: page.Host, User: page.User, Facts: facts, Accounts: accounts, Runner: runner, Created: time.Now()}
	z.put(st)
	page.Step, page.State, page.Missing = "accounts", st, facts.Missing()
	if page.Persons, err = s.Store.ListPersons(); err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, r, "device_new", page)
}

func (s *Server) wizardInstall(w http.ResponseWriter, r *http.Request) {
	z := s.Wizard
	l := requestLang(r)
	st := z.get(r.PathValue("wid"))
	if st == nil || st.DeviceID != 0 {
		redirect(w, r, "/devices/new", l.T("web.wizard.expired"))
		return
	}
	binPath, _, ok := api.LatestAgent(z.BinDir)
	if !ok {
		s.fail(w, r, fmt.Errorf("no agent binary in %s", z.BinDir))
		return
	}
	bin, err := os.ReadFile(binPath)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	// Read the assignments and create new persons.
	assign := map[int]*int64{}
	for _, a := range st.Accounts {
		v := r.FormValue("acc_" + strconv.Itoa(a.UID))
		switch v {
		case "", "none":
			assign[a.UID] = nil
		case "new":
			name := strings.TrimSpace(r.FormValue("new_" + strconv.Itoa(a.UID)))
			if name == "" {
				name = personName(a.Username)
			}
			id, err := s.Store.CreatePerson(name)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			assign[a.UID] = &id
		default:
			id, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				http.Error(w, l.T("web.err.person"), http.StatusBadRequest)
				return
			}
			assign[a.UID] = &id
		}
	}
	_, err = s.installAgent(st, bin, assign)
	var ie installError
	if errors.As(err, &ie) {
		page := wizardPage{Host: st.Host, User: st.User, Error: l.T("web.wizard.err_install", ie.Error())}
		w.WriteHeader(http.StatusBadGateway)
		s.wizardStart(w, r, page)
		return
	} else if err != nil {
		s.fail(w, r, err)
		return
	}
	redirect(w, r, "/wizard/"+st.ID+"/wait", "")
}

// installError is a failed installation on the computer (as opposed to a
// failure of the server itself).
type installError struct{ err error }

func (e installError) Error() string { return e.err.Error() }
func (e installError) Unwrap() error { return e.err }

// installAgent registers the device, assigns its accounts and installs the
// agent over the wizard's SSH connection, which it then closes. On success
// st.DeviceID and st.Started are set.
func (s *Server) installAgent(st *wizardState, bin []byte, assign map[int]*int64) (int64, error) {
	z := s.Wizard
	token := randomHex(32)
	hostname := st.Facts.Hostname
	if hostname == "" {
		hostname = st.Host
	}
	devID, err := s.Store.CreateDevice(hostname, st.Host, st.User, api.HashToken(token))
	if err == nil {
		err = s.Store.SetAccounts(devID, st.Accounts)
	}
	for uid, pid := range assign {
		if err == nil {
			err = s.Store.AssignAccount(devID, uid, pid)
		}
	}
	if err != nil {
		return 0, err
	}
	err = provision.Install(st.Runner, provision.InstallParams{
		AgentBinary: bin,
		Config:      syncclient.Config{ServerURL: z.AgentURL, Token: token, CertSHA256: z.CertSHA256},
	})
	provision.Close(st.Runner) // drop the connection and the sudo password
	st.Runner = nil
	if err != nil {
		_ = s.Store.DeleteDevice(devID)
		return 0, installError{err}
	}
	st.DeviceID, st.Started = devID, time.Now()
	return devID, nil
}

func (s *Server) wizardWait(w http.ResponseWriter, r *http.Request) {
	st := s.Wizard.get(r.PathValue("wid"))
	if st == nil || st.DeviceID == 0 {
		redirect(w, r, "/devices", "")
		return
	}
	d, err := s.Store.GetDevice(st.DeviceID)
	if err != nil {
		s.notFoundOr(w, r, err)
		return
	}
	if !d.LastSeen.IsZero() {
		redirect(w, r, fmt.Sprintf("/devices/%d", d.ID), requestLang(r).T("web.wizard.reported", d.Hostname))
		return
	}
	s.render(w, r, "device_new", wizardPage{Step: "wait", State: st, Device: d.ID, TimedOut: time.Since(st.Started) > 2*time.Minute})
}

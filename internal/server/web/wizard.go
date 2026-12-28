package web

import (
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/steviee/zeitly/internal/agent/syncclient"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/provision"
)

// Wizard is the "Add computer" wizard (spec 7.3).
type Wizard struct {
	Signer     ssh.Signer
	HostKeys   *provision.HostKeys
	AgentURL   string // written to the agent configuration
	CertSHA256 string
	KeyPin     string // curl's pin of the certificate's key
	BinDir     string
	// Enroll hands out one-time codes for PCs that connect themselves; the
	// agent API takes them (nil: no enrolling).
	Enroll *api.Enrollments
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
		Packages:    st.Facts.Missing(),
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

package web

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/notify"
	"github.com/steviee/zeitly/internal/server/provision"
	"github.com/steviee/zeitly/internal/server/store"
)

// --- Requests ---------------------------------------------------------------------

type requestJSON struct {
	ID         int64      `json:"id"`
	PersonID   int64      `json:"person_id"`
	Person     string     `json:"person"`
	DeviceID   int64      `json:"device_id"`
	Device     string     `json:"device"`
	Minutes    int        `json:"minutes"`
	Reason     string     `json:"reason"`
	Status     string     `json:"status"` // open | approved | denied | expired
	GrantedMin int        `json:"granted_min"`
	DecidedBy  string     `json:"decided_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	DecidedAt  *time.Time `json:"decided_at,omitempty"`
}

func (s *Server) requestsJSON(open bool, limit int) ([]requestJSON, error) {
	views, err := s.requestViews(open, limit)
	if err != nil {
		return nil, err
	}
	out := make([]requestJSON, 0, len(views))
	for _, v := range views {
		q := v.Request
		out = append(out, requestJSON{ID: q.ID, PersonID: q.PersonID, Person: v.Person, DeviceID: q.DeviceID, Device: v.Device,
			Minutes: q.Minutes, Reason: q.Reason, Status: q.Status, GrantedMin: q.GrantedMin, DecidedBy: q.DecidedBy,
			CreatedAt: q.CreatedAt, DecidedAt: q.DecidedAt})
	}
	return out, nil
}

// apiRequests lists open requests, or decided ones with ?state=done.
func (s *Server) apiRequests(w http.ResponseWriter, r *http.Request) {
	open, limit := true, 50
	switch r.URL.Query().Get("state") {
	case "", "open":
	case "done":
		open, limit = false, 100
	default:
		apiFail(w, r, http.StatusUnprocessableEntity, "state")
		return
	}
	out, err := s.requestsJSON(open, limit)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// decideJSON is the body of a decision.
type decideJSON struct {
	Approve bool `json:"approve"`
	Minutes int  `json:"minutes"` // with approve: 1–600
}

func (s *Server) apiDecide(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiFail(w, r, http.StatusNotFound, "not_found")
		return
	}
	var in decideJSON
	if !readJSON(w, r, &in) {
		return
	}
	q, err := s.Store.GetRequest(id)
	if err != nil {
		s.apiNotFoundOr(w, r, err)
		return
	}
	s.answerDecision(w, r, q, in, by(r))
}

// answerDecision decides request q and answers with the outcome.
func (s *Server) answerDecision(w http.ResponseWriter, r *http.Request, q store.Request, in decideJSON, who string) {
	if in.Approve && (in.Minutes < 1 || in.Minutes > 600) {
		apiFail(w, r, http.StatusUnprocessableEntity, "out_of_range", "minutes", 1, 600)
		return
	}
	if !in.Approve {
		in.Minutes = 0
	}
	p, err := s.Store.GetPerson(q.PersonID)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	now := s.now()
	var until *time.Time
	if in.Approve {
		if until, err = api.GrantWindow(s.Store, p.ID, now, in.Minutes); err != nil {
			s.apiInternal(w, r, err)
			return
		}
	}
	_, err = s.Store.DecideRequest(q.ID, in.Approve, in.Minutes, who, budget.DayStart(now, p.ResetHHMM), now, until)
	if errors.Is(err, store.ErrNotFound) {
		s.alreadyDecided(w, r, q.ID)
		return
	} else if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	if !in.Approve {
		writeJSON(w, http.StatusOK, struct {
			Status string `json:"status"`
		}{"denied"})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Status string `json:"status"`
		grantJSON
	}{"approved", grantJSON{Minutes: in.Minutes, WindowUntil: until}})
}

// alreadyDecided answers 409 and says who decided (review: parents must
// see that the other parent was quicker).
func (s *Server) alreadyDecided(w http.ResponseWriter, r *http.Request, id int64) {
	l := requestLang(r)
	q, err := s.Store.GetRequest(id)
	if err != nil || q.Status == store.RequestOpen {
		apiFail(w, r, http.StatusConflict, "already_decided")
		return
	}
	var msg string
	switch q.Status {
	case store.RequestApproved:
		msg = l.T("web.api.err.decided_approved", q.DecidedBy, q.GrantedMin)
	case store.RequestDenied:
		msg = l.T("web.api.err.decided_denied", q.DecidedBy)
	default:
		msg = l.T("web.api.err.already_decided")
	}
	writeJSON(w, http.StatusConflict, struct {
		apiError
		Request requestJSON `json:"request"`
	}{apiError{Error: "already_decided", Message: msg}, s.oneRequestJSON(q)})
}

func (s *Server) oneRequestJSON(q store.Request) requestJSON {
	v := requestJSON{ID: q.ID, PersonID: q.PersonID, DeviceID: q.DeviceID, Minutes: q.Minutes, Reason: q.Reason, Status: q.Status,
		GrantedMin: q.GrantedMin, DecidedBy: q.DecidedBy, CreatedAt: q.CreatedAt, DecidedAt: q.DecidedAt}
	if p, err := s.Store.GetPerson(q.PersonID); err == nil {
		v.Person = p.Name
	}
	if d, err := s.Store.GetDevice(q.DeviceID); err == nil {
		v.Device = d.Hostname
	}
	return v
}

// --- Devices ----------------------------------------------------------------------

type deviceJSON struct {
	ID           int64                 `json:"id"`
	Hostname     string                `json:"hostname"`
	SSHHost      string                `json:"ssh_host"`
	SSHUser      string                `json:"ssh_user"`
	AgentVersion string                `json:"agent_version"`
	LastSeen     *time.Time            `json:"last_seen"` // null: never
	Online       bool                  `json:"online"`
	AutoUpdates  bool                  `json:"auto_updates"`
	Packaged     bool                  `json:"packaged"`   // agent from a package: updates via pacman
	PartState    string                `json:"part_state"` // ok | repaired | error | unknown
	Parts        []protocol.PartStatus `json:"parts"`
	Uninstall    bool                  `json:"uninstall_pending"`
}

type deviceAccountJSON struct {
	UID      int    `json:"uid"`
	Username string `json:"username"`
	PersonID *int64 `json:"person_id"` // null: not managed
	Decided  bool   `json:"decided"`   // false: new, nobody chose yet
}

type eventJSON struct {
	At   time.Time         `json:"at"`
	Kind string            `json:"kind"`
	Text string            `json:"text"` // in the request's language
	Data map[string]string `json:"data,omitempty"`
}

type deviceDetailJSON struct {
	deviceJSON
	Accounts []deviceAccountJSON `json:"accounts"`
	Events   []eventJSON         `json:"events"`
}

func (s *Server) deviceJSON(d store.Device, now time.Time) deviceJSON {
	v := s.deviceView(d, now)
	parts := d.Parts
	if parts == nil {
		parts = []protocol.PartStatus{}
	}
	return deviceJSON{ID: d.ID, Hostname: d.Hostname, SSHHost: d.SSHHost, SSHUser: d.SSHUser, AgentVersion: d.AgentVersion,
		LastSeen: timePtr(d.LastSeen), Online: v.Online, AutoUpdates: d.AutoUpdates, Packaged: d.Packaged, PartState: v.PartState, Parts: parts,
		Uninstall: v.Uninstall}
}

func (s *Server) apiDevices(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListDevices()
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	now := s.now()
	out := []deviceJSON{}
	for _, d := range list {
		out = append(out, s.deviceJSON(d, now))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiDeviceByID(w http.ResponseWriter, r *http.Request) (store.Device, bool) {
	id, ok := pathID(r)
	if !ok {
		apiFail(w, r, http.StatusNotFound, "not_found")
		return store.Device{}, false
	}
	d, err := s.Store.GetDevice(id)
	if err != nil {
		s.apiNotFoundOr(w, r, err)
		return store.Device{}, false
	}
	return d, true
}

func (s *Server) writeDevice(w http.ResponseWriter, r *http.Request, d store.Device) {
	l := requestLang(r)
	out := deviceDetailJSON{deviceJSON: s.deviceJSON(d, s.now()), Accounts: []deviceAccountJSON{}, Events: []eventJSON{}}
	accounts, err := s.Store.Accounts(d.ID)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	for _, a := range accounts {
		out.Accounts = append(out.Accounts, deviceAccountJSON{UID: a.UID, Username: a.Username, PersonID: a.PersonID, Decided: a.Decided})
	}
	events, err := s.Store.Events(d.ID, 50)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	for _, e := range events {
		out.Events = append(out.Events, eventJSON{At: e.At, Kind: e.Kind, Text: eventText(l, e), Data: e.Data})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiDevice(w http.ResponseWriter, r *http.Request) {
	if d, ok := s.apiDeviceByID(w, r); ok {
		s.writeDevice(w, r, d)
	}
}

// assignJSON assigns an account to a person: person_id null leaves it
// unmanaged; new_person creates a person of that name instead.
type assignJSON struct {
	UID       int    `json:"uid"`
	PersonID  *int64 `json:"person_id"`
	NewPerson string `json:"new_person,omitempty"`
}

// resolveAssign checks the assignments against the device's accounts and
// creates the new persons. It answers on failure.
func (s *Server) resolveAssign(w http.ResponseWriter, r *http.Request, accounts []protocol.Account, in []assignJSON) (map[int]*int64, bool) {
	known := map[int]bool{}
	for _, a := range accounts {
		known[a.UID] = true
	}
	for _, a := range in {
		if !known[a.UID] {
			apiFail(w, r, http.StatusUnprocessableEntity, "account", a.UID)
			return nil, false
		}
		if a.PersonID != nil && strings.TrimSpace(a.NewPerson) == "" {
			if _, err := s.Store.GetPerson(*a.PersonID); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					apiFail(w, r, http.StatusUnprocessableEntity, "person", *a.PersonID)
				} else {
					s.apiInternal(w, r, err)
				}
				return nil, false
			}
		}
	}
	out := map[int]*int64{}
	for _, a := range in {
		pid := a.PersonID
		if name := strings.TrimSpace(a.NewPerson); name != "" {
			id, err := s.Store.CreatePerson(name)
			if err != nil {
				s.apiInternal(w, r, err)
				return nil, false
			}
			pid = &id
		}
		out[a.UID] = pid
	}
	return out, true
}

func (s *Server) apiPatchDevice(w http.ResponseWriter, r *http.Request) {
	d, ok := s.apiDeviceByID(w, r)
	if !ok {
		return
	}
	var in struct {
		AutoUpdates *bool        `json:"auto_updates"`
		Accounts    []assignJSON `json:"accounts"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	accounts, err := s.Store.Accounts(d.ID)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	var pa []protocol.Account
	for _, a := range accounts {
		pa = append(pa, protocol.Account{UID: a.UID, Username: a.Username})
	}
	assign, ok := s.resolveAssign(w, r, pa, in.Accounts)
	if !ok {
		return
	}
	if in.AutoUpdates != nil {
		if err := s.Store.SetAutoUpdates(d.ID, *in.AutoUpdates); err != nil {
			s.apiInternal(w, r, err)
			return
		}
	}
	for uid, pid := range assign {
		if err := s.Store.AssignAccount(d.ID, uid, pid); err != nil {
			s.apiInternal(w, r, err)
			return
		}
	}
	if d, err = s.Store.GetDevice(d.ID); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	s.writeDevice(w, r, d)
}

func (s *Server) apiDeleteDevice(w http.ResponseWriter, r *http.Request) {
	d, ok := s.apiDeviceByID(w, r)
	if !ok {
		return
	}
	if err := s.Store.DeleteDevice(d.ID); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

// apiUninstallDevice tells the agent to remove itself on its next sync.
func (s *Server) apiUninstallDevice(w http.ResponseWriter, r *http.Request) {
	d, ok := s.apiDeviceByID(w, r)
	if !ok {
		return
	}
	if err := s.Store.SetSetting(api.UninstallSetting(d.ID), "1"); err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, nil)
}

// --- Add a computer (wizard) ------------------------------------------------------

type wizardJSON struct {
	ID       string              `json:"id"`
	Host     string              `json:"host"`
	User     string              `json:"user"`
	Hostname string              `json:"hostname"`
	Missing  []string            `json:"missing"` // prerequisites the installer will add
	Accounts []wizardAccountJSON `json:"accounts"`
	DeviceID int64               `json:"device_id,omitempty"` // set once installed
	Reported bool                `json:"reported"`            // the agent has reported in
	TimedOut bool                `json:"timed_out"`           // no report two minutes after the install
	Device   *deviceJSON         `json:"device,omitempty"`
}

type wizardAccountJSON struct {
	UID      int    `json:"uid"`
	Username string `json:"username"`
	Suggest  string `json:"suggest"` // a person name from the user name
}

func (s *Server) wizardJSON(st *wizardState) (wizardJSON, error) {
	out := wizardJSON{ID: st.ID, Host: st.Host, User: st.User, Hostname: st.Facts.Hostname,
		Missing: st.Facts.Missing(), Accounts: []wizardAccountJSON{}, DeviceID: st.DeviceID}
	if out.Missing == nil {
		out.Missing = []string{}
	}
	for _, a := range st.Accounts {
		out.Accounts = append(out.Accounts, wizardAccountJSON{UID: a.UID, Username: a.Username, Suggest: personName(a.Username)})
	}
	if st.DeviceID != 0 {
		d, err := s.Store.GetDevice(st.DeviceID)
		if err != nil {
			return out, err
		}
		v := s.deviceJSON(d, s.now())
		out.Device = &v
		out.Reported = !d.LastSeen.IsZero()
		out.TimedOut = !out.Reported && time.Since(st.Started) > 2*time.Minute
	}
	return out, nil
}

type enrollJSON struct {
	Code    string `json:"code"`
	Command string `json:"command"` // to run on the PC: installs and connects it
	// PackageCommand only connects a PC that has the zeitly-agent package.
	PackageCommand string    `json:"package_command"`
	ExpiresAt      time.Time `json:"expires_at"`
}

// apiEnroll creates a one-time code and the command that installs the agent
// on a PC and connects it (one-command spec).
func (s *Server) apiEnroll(w http.ResponseWriter, r *http.Request) {
	z := s.Wizard
	if z == nil || z.Enroll == nil {
		apiFail(w, r, http.StatusNotFound, "wizard_off")
		return
	}
	code, exp := z.Enroll.New(s.now())
	writeJSON(w, http.StatusCreated, enrollJSON{
		Code:           code,
		Command:        api.InstallCommand(z.AgentURL, z.KeyPin, code),
		PackageCommand: fmt.Sprintf("sudo zeitly-agent enroll %s %s %s", z.AgentURL, code, z.CertSHA256),
		ExpiresAt:      exp,
	})
}

type enrollStatusJSON struct {
	State    string `json:"state"`               // waiting | connected | expired
	DeviceID int64  `json:"device_id,omitempty"` // when connected
}

// apiEnrollStatus tells whether a PC has used a one-time code, and which.
func (s *Server) apiEnrollStatus(w http.ResponseWriter, r *http.Request) {
	z := s.Wizard
	if z == nil || z.Enroll == nil {
		apiFail(w, r, http.StatusNotFound, "wizard_off")
		return
	}
	out := enrollStatusJSON{State: "expired"}
	if dev, open := z.Enroll.Status(r.PathValue("code"), s.now()); dev != 0 {
		out = enrollStatusJSON{State: "connected", DeviceID: dev}
	} else if open {
		out.State = "waiting"
	}
	writeJSON(w, http.StatusOK, out)
}

// apiWizardConnect connects to a computer over SSH and checks it.
func (s *Server) apiWizardConnect(w http.ResponseWriter, r *http.Request) {
	z := s.Wizard
	if z == nil {
		apiFail(w, r, http.StatusNotFound, "wizard_off")
		return
	}
	var in struct {
		Host         string `json:"host"`
		User         string `json:"user"`
		SudoPassword string `json:"sudo_password,omitempty"` // for the SSH login and sudo
		// ForgetHostKey: the parent confirmed that the PC was reinstalled.
		ForgetHostKey bool `json:"forget_host_key,omitempty"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	host, user := strings.TrimSpace(in.Host), strings.TrimSpace(in.User)
	if user == "" {
		user = "root"
	}
	if host == "" || strings.ContainsAny(host, " /") || strings.ContainsAny(user, " :/'\"") {
		apiFail(w, r, http.StatusUnprocessableEntity, "wizard_input")
		return
	}
	if in.ForgetHostKey && z.HostKeys != nil {
		if err := z.HostKeys.Forget(host); err != nil {
			s.apiInternal(w, r, err)
			return
		}
	}
	runner, err := z.dial(host, user, []byte(in.SudoPassword))
	switch {
	case errors.Is(err, provision.ErrHostKey):
		apiFail(w, r, http.StatusConflict, "wizard_host_key")
		return
	case errors.Is(err, provision.ErrAuth):
		apiFail(w, r, http.StatusBadGateway, "wizard_auth")
		return
	case errors.Is(err, provision.ErrUnreachable):
		apiFail(w, r, http.StatusBadGateway, "wizard_unreachable")
		return
	case err != nil:
		apiFail(w, r, http.StatusBadGateway, "wizard_connect", err.Error())
		return
	}
	facts, err := provision.Check(runner)
	var accounts []protocol.Account
	if err == nil {
		accounts, err = provision.ListAccounts(runner)
	}
	if err != nil {
		provision.Close(runner)
		apiFail(w, r, http.StatusUnprocessableEntity, "wizard_check", err.Error())
		return
	}
	st := &wizardState{ID: randomHex(16), Host: host, User: user, Facts: facts, Accounts: accounts, Runner: runner, Created: time.Now()}
	z.put(st)
	out, err := s.wizardJSON(st)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) apiWizardGet(w http.ResponseWriter, r *http.Request) (*wizardState, bool) {
	if s.Wizard == nil {
		apiFail(w, r, http.StatusNotFound, "wizard_off")
		return nil, false
	}
	st := s.Wizard.get(r.PathValue("wid"))
	if st == nil {
		apiFail(w, r, http.StatusGone, "wizard_expired")
		return nil, false
	}
	return st, true
}

// apiWizardInstall installs the agent and assigns the accounts.
func (s *Server) apiWizardInstall(w http.ResponseWriter, r *http.Request) {
	st, ok := s.apiWizardGet(w, r)
	if !ok {
		return
	}
	if st.DeviceID != 0 || st.Runner == nil {
		apiFail(w, r, http.StatusConflict, "wizard_done")
		return
	}
	var in struct {
		Accounts []assignJSON `json:"accounts"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	binPath, _, found := api.LatestAgent(s.Wizard.BinDir)
	if !found {
		s.apiInternal(w, r, fmt.Errorf("no agent binary in %s", s.Wizard.BinDir))
		return
	}
	bin, err := os.ReadFile(binPath)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	assign, ok := s.resolveAssign(w, r, st.Accounts, in.Accounts)
	if !ok {
		return
	}
	for _, a := range st.Accounts {
		if _, set := assign[a.UID]; !set {
			assign[a.UID] = nil // unmanaged unless chosen
		}
	}
	_, err = s.installAgent(st, bin, assign)
	var ie installError
	if errors.As(err, &ie) {
		apiFail(w, r, http.StatusBadGateway, "wizard_install", ie.Error())
		return
	} else if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	out, err := s.wizardJSON(st)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, out)
}

// apiWizardState is polled after the install until the agent reports in.
func (s *Server) apiWizardState(w http.ResponseWriter, r *http.Request) {
	st, ok := s.apiWizardGet(w, r)
	if !ok {
		return
	}
	out, err := s.wizardJSON(st)
	if err != nil {
		s.apiNotFoundOr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// --- Settings ---------------------------------------------------------------------

type settingsJSON struct {
	NtfyURL      string   `json:"ntfy_url"`
	NtfyTopic    string   `json:"ntfy_topic"`
	NtfyTokenSet bool     `json:"ntfy_token_set"` // the token itself is never sent back
	PublicURL    string   `json:"public_url"`
	Language     string   `json:"language"` // for notifications
	Languages    []string `json:"languages"`
	SSHKey       string   `json:"ssh_key"`
}

func (s *Server) writeSettings(w http.ResponseWriter, r *http.Request) {
	get := func(k string) string { v, _ := s.Store.Setting(k); return v }
	out := settingsJSON{NtfyURL: get(notify.SettingNtfyURL), NtfyTopic: get(notify.SettingNtfyTopic),
		NtfyTokenSet: get(notify.SettingNtfyToken) != "", PublicURL: get(notify.SettingPublicURL),
		Language: string(s.Store.Language()), SSHKey: s.SSHKey}
	for _, l := range i18n.All {
		out.Languages = append(out.Languages, string(l))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiSettings(w http.ResponseWriter, r *http.Request) { s.writeSettings(w, r) }

func (s *Server) apiPatchSettings(w http.ResponseWriter, r *http.Request) {
	var in struct {
		NtfyURL   *string `json:"ntfy_url"`
		NtfyTopic *string `json:"ntfy_topic"`
		NtfyToken *string `json:"ntfy_token"` // "" removes it
		PublicURL *string `json:"public_url"`
		Language  *string `json:"language"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Language != nil && !i18n.Valid(i18n.Lang(*in.Language)) {
		apiFail(w, r, http.StatusUnprocessableEntity, "language")
		return
	}
	for _, f := range []struct {
		key string
		v   *string
	}{{notify.SettingNtfyURL, in.NtfyURL}, {notify.SettingNtfyTopic, in.NtfyTopic}, {notify.SettingNtfyToken, in.NtfyToken},
		{notify.SettingPublicURL, in.PublicURL}, {store.SettingLanguage, in.Language}} {
		if f.v == nil {
			continue
		}
		if err := s.Store.SetSetting(f.key, strings.TrimSpace(*f.v)); err != nil {
			s.apiInternal(w, r, err)
			return
		}
	}
	s.writeSettings(w, r)
}

// --- Parents ----------------------------------------------------------------------

type parentJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Self bool   `json:"self"`
}

func (s *Server) apiParents(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListAdmins()
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	self := apiSession(r).AdminID
	out := []parentJSON{}
	for _, a := range list {
		out = append(out, parentJSON{ID: a.ID, Name: a.Name, Self: a.ID == self})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiAddParent(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readJSON(w, r, &c) {
		return
	}
	c.Name = strings.TrimSpace(c.Name)
	switch {
	case c.Name == "":
		apiFail(w, r, http.StatusUnprocessableEntity, "name_missing")
		return
	case len(c.Password) < 8:
		apiFail(w, r, http.StatusUnprocessableEntity, "password_short")
		return
	}
	if _, err := s.Store.AdminByName(c.Name); err == nil {
		apiFail(w, r, http.StatusConflict, "parent_exists")
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		s.apiInternal(w, r, err)
		return
	}
	hash, err := HashPassword(c.Password)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	id, err := s.Store.CreateAdmin(c.Name, hash)
	if err != nil {
		apiFail(w, r, http.StatusConflict, "parent_exists")
		return
	}
	writeJSON(w, http.StatusCreated, parentJSON{ID: id, Name: c.Name})
}

func (s *Server) apiDeleteParent(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiFail(w, r, http.StatusNotFound, "not_found")
		return
	}
	if id == apiSession(r).AdminID {
		apiFail(w, r, http.StatusConflict, "self_delete")
		return
	}
	if err := s.Store.DeleteAdmin(id); err != nil {
		s.apiNotFoundOr(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

// --- App rules --------------------------------------------------------------------

type appRuleJSON struct {
	ID           int64  `json:"id,omitempty"` // 0: built in
	Key          string `json:"key"`
	Name         string `json:"name"`
	ScopePrefix  string `json:"scope_prefix"`
	CmdlineRegex string `json:"cmdline_regex"`
}

func (s *Server) apiAppRules(w http.ResponseWriter, r *http.Request) {
	custom, err := s.Store.ListAppRules()
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	all, err := api.AppRules(s.Store)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	out := struct {
		BuiltIn []appRuleJSON `json:"built_in"`
		Custom  []appRuleJSON `json:"custom"`
	}{[]appRuleJSON{}, []appRuleJSON{}}
	for _, a := range all[:len(all)-len(custom)] {
		out.BuiltIn = append(out.BuiltIn, appRuleJSON{Key: a.Key, Name: a.Name, ScopePrefix: a.ScopePrefix, CmdlineRegex: a.CmdlineRegex})
	}
	for _, a := range custom {
		out.Custom = append(out.Custom, appRuleJSON{ID: a.ID, Key: a.Key, Name: a.Name, ScopePrefix: a.ScopePrefix, CmdlineRegex: a.CmdlineRegex})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) apiAddAppRule(w http.ResponseWriter, r *http.Request) {
	var in appRuleJSON
	if !readJSON(w, r, &in) {
		return
	}
	rule := protocol.AppRule{Key: strings.TrimSpace(in.Key), Name: strings.TrimSpace(in.Name),
		ScopePrefix: strings.TrimSpace(in.ScopePrefix), CmdlineRegex: strings.TrimSpace(in.CmdlineRegex)}
	if rule.Key == "" || rule.Name == "" || rule.CmdlineRegex == "" {
		apiFail(w, r, http.StatusUnprocessableEntity, "rule_missing")
		return
	}
	if err := validRegex(rule.CmdlineRegex); err != nil {
		apiFail(w, r, http.StatusUnprocessableEntity, "rule_invalid", err.Error())
		return
	}
	id, err := s.Store.AddAppRule(rule)
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, appRuleJSON{ID: id, Key: rule.Key, Name: rule.Name, ScopePrefix: rule.ScopePrefix, CmdlineRegex: rule.CmdlineRegex})
}

func (s *Server) apiDeleteAppRule(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiFail(w, r, http.StatusNotFound, "not_found")
		return
	}
	if err := s.Store.DeleteAppRule(id); err != nil {
		s.apiNotFoundOr(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

// --- Sessions ---------------------------------------------------------------------

type sessionJSON struct {
	ID        int64     `json:"id"`
	Created   time.Time `json:"created"`
	LastSeen  time.Time `json:"last_seen"`
	Expires   time.Time `json:"expires"`
	UserAgent string    `json:"user_agent"`
	Current   bool      `json:"current"`
}

// apiSessions lists the signed-in browsers of the current parent.
func (s *Server) apiSessions(w http.ResponseWriter, r *http.Request) {
	se := apiSession(r)
	list, err := s.Store.ListSessions(se.AdminID, s.now())
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	out := []sessionJSON{}
	for _, x := range list {
		out = append(out, sessionJSON{ID: x.ID, Created: x.Created, LastSeen: x.LastSeen, Expires: x.Expires,
			UserAgent: x.UserAgent, Current: x.ID == se.ID})
	}
	writeJSON(w, http.StatusOK, out)
}

// apiDeleteSession signs a browser out; the current one is signed out too
// (its cookie stays but no longer works).
func (s *Server) apiDeleteSession(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiFail(w, r, http.StatusNotFound, "not_found")
		return
	}
	if err := s.Store.DeleteSessionByID(apiSession(r).AdminID, id); err != nil {
		s.apiNotFoundOr(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

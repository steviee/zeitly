package api

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/store"
)

// EnrollTTL is how long a one-time code from the parent app stays valid.
const EnrollTTL = 30 * time.Minute

// Failed enroll attempts allowed per enrollFailWindow before the endpoint
// answers 429. The codes have 100 bits, so this only keeps the log quiet.
const (
	enrollMaxFails   = 20
	enrollFailWindow = 10 * time.Minute
)

// Enrollments are the one-time codes with which a PC installs the agent and
// connects itself (one-command and packages specs). They live in
// memory: a server restart drops them, and the parent asks for a new one.
type Enrollments struct {
	mu    sync.Mutex
	codes map[string]time.Time // HashToken(code) → expiry
	fails []time.Time
	used  map[string]usedCode // HashToken(code) → the PC that used it
}

type usedCode struct {
	device int64
	expiry time.Time
}

var codeEnc = base32.StdEncoding.WithPadding(base32.NoPadding)

// New returns a new code, in groups of four letters or digits, and its expiry.
func (e *Enrollments) New(now time.Time) (string, time.Time) {
	b := make([]byte, 15) // 120 bits, 24 characters
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	raw := strings.ToLower(codeEnc.EncodeToString(b))
	var groups []string
	for i := 0; i < len(raw); i += 4 {
		groups = append(groups, raw[i:i+4])
	}
	code := strings.Join(groups, "-")
	exp := now.Add(EnrollTTL)
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.codes == nil {
		e.codes = map[string]time.Time{}
	}
	for k, t := range e.codes {
		if now.After(t) {
			delete(e.codes, k)
		}
	}
	for k, u := range e.used {
		if now.After(u.expiry) {
			delete(e.used, k)
		}
	}
	e.codes[HashToken(normalizeCode(code))] = exp
	return code, exp
}

func normalizeCode(c string) string {
	return strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(c)))
}

// Status tells the parent app what became of a code: the device that used
// it (0: none yet), and whether it can still be used.
func (e *Enrollments) Status(code string, now time.Time) (device int64, open bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	k := HashToken(normalizeCode(code))
	exp, found := e.codes[k]
	return e.used[k].device, found && !now.After(exp)
}

func (e *Enrollments) usedBy(code string, device int64, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.used == nil {
		e.used = map[string]usedCode{}
	}
	e.used[HashToken(normalizeCode(code))] = usedCode{device, now.Add(EnrollTTL)}
}

// check tells whether a code is valid, without using it up. throttled: too
// many failed attempts lately.
func (e *Enrollments) check(code string, now time.Time) (ok, throttled bool) {
	return e.try(code, now, false)
}

// take uses up a code.
func (e *Enrollments) take(code string, now time.Time) (ok, throttled bool) {
	return e.try(code, now, true)
}

func (e *Enrollments) try(code string, now time.Time, use bool) (ok, throttled bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	recent := e.fails[:0]
	for _, t := range e.fails {
		if now.Sub(t) < enrollFailWindow {
			recent = append(recent, t)
		}
	}
	e.fails = recent
	if len(e.fails) >= enrollMaxFails {
		return false, true
	}
	k := HashToken(normalizeCode(code))
	exp, found := e.codes[k]
	if found && (use || now.After(exp)) {
		delete(e.codes, k)
	}
	if !found || now.After(exp) {
		e.fails = append(e.fails, now)
		return false, false
	}
	return true, false
}

func newToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// enroll connects an agent that brings a valid one-time code. A PC that
// also proves with its device token that the server knows it already stays
// the same device: token, assignments and history are kept. Otherwise a new
// device is created, and its accounts start as "not assigned yet".
func (h *Handler) enroll(w http.ResponseWriter, r *http.Request) {
	if h.Enroll == nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var req protocol.EnrollRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || req.Code == "" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	ok, throttled := h.Enroll.take(req.Code, h.Now())
	if throttled {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return
	}
	if !ok {
		http.Error(w, "invalid or expired code", http.StatusForbidden)
		return
	}
	host := strings.TrimSpace(req.Hostname)
	if host == "" {
		host = "unknown"
	}
	if len(host) > 253 {
		host = host[:253]
	}
	var id int64
	token, kept := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	var err error
	if kept = kept && token != ""; kept {
		var d store.Device
		d, err = h.Store.DeviceByToken(HashToken(token))
		if errors.Is(err, store.ErrNotFound) { // deleted in the app
			kept, err = false, nil
		}
		id = d.ID
	}
	if kept && err == nil {
		// Installed anew on purpose: a pending "remove agent" is off.
		err = h.Store.SetSetting(UninstallSetting(id), "")
	}
	if !kept && err == nil {
		token = newToken()
		id, err = h.Store.CreateDevice(host, "", "", HashToken(token))
	}
	if err == nil && len(req.Accounts) > 0 {
		err = h.Store.SetAccounts(id, req.Accounts)
	}
	if err == nil {
		err = h.Store.DeviceSeen(id, host, req.AgentVersion, nil, h.Now())
	}
	if err == nil {
		err = h.Store.SetPackaged(id, req.Packaged)
	}
	if err != nil {
		internal(w, err)
		return
	}
	h.Enroll.usedBy(req.Code, id, h.Now())
	log.Printf("api: device %d (%s) enrolled (known before: %t)", id, host, kept)
	h.reported()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(protocol.EnrollResponse{Token: token, Kept: kept})
}

package api

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
)

// EnrollTTL is how long a one-time code from the parent app stays valid.
const EnrollTTL = 30 * time.Minute

// Failed enroll attempts allowed per enrollFailWindow before the endpoint
// answers 429. The codes have 100 bits, so this only keeps the log quiet.
const (
	enrollMaxFails   = 20
	enrollFailWindow = 10 * time.Minute
)

// Enrollments are the open one-time codes with which an agent installed
// from a package connects to the server (packages spec). They live in
// memory: a server restart drops them, and the parent asks for a new one.
type Enrollments struct {
	mu    sync.Mutex
	codes map[string]time.Time // HashToken(code) → expiry
	fails []time.Time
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
	e.codes[HashToken(normalizeCode(code))] = exp
	return code, exp
}

func normalizeCode(c string) string {
	return strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(c)))
}

// take uses up a code. throttled: too many failed attempts lately.
func (e *Enrollments) take(code string, now time.Time) (ok, throttled bool) {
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
	if found {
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

// enroll creates a device for an agent that brings a valid one-time code.
// Its accounts start as "not assigned yet", like new accounts on a PC
// added over SSH.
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
	token := newToken()
	id, err := h.Store.CreateDevice(host, "", "", HashToken(token))
	if err == nil && len(req.Accounts) > 0 {
		err = h.Store.SetAccounts(id, req.Accounts)
	}
	if err == nil {
		err = h.Store.DeviceSeen(id, host, req.AgentVersion, nil, h.Now())
	}
	if err == nil {
		err = h.Store.SetPackaged(id, true)
	}
	if err != nil {
		internal(w, err)
		return
	}
	log.Printf("api: device %d (%s) enrolled from a package", id, host)
	h.reported()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(protocol.EnrollResponse{Token: token})
}

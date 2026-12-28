// Package api is the server's agent API (spec 7.5): sync, time requests
// and agent updates, only with a device token over HTTPS.
package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/store"
)

// Notifier tells the parents about a new request (ntfy).
type Notifier interface {
	Request(r store.Request, person, device string) error
}

// UninstallSetting is the settings key that sends a device the
// "uninstall" command on its next sync.
func UninstallSetting(deviceID int64) string {
	return "device_uninstall_" + strconv.FormatInt(deviceID, 10)
}

// HashToken returns the stored hash of a device token.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Handler serves the agent API.
type Handler struct {
	Store     *store.Store
	BinDir    string // contains zeitly-agent-<version>
	Now       func() time.Time
	Notifier  Notifier // nil: no notification
	SSHPubKey string   // the server's authorized_keys line
	Hub       *Hub     // nil: no push to waiting agents
	// Reported is called after an agent sync or a new request stored
	// something the parents see (usage, status, events). It must not kick
	// Hub: that would wake every agent on every sync. nil: nothing.
	Reported func()
	// Enroll holds the one-time codes with which PCs connect themselves;
	// nil: POST /api/agent/enroll answers 404.
	Enroll *Enrollments
	// For the one-command install: the agent API's address as the PCs
	// reach it, the certificate's SHA-256 and curl's pin of its key.
	AgentURL, CertSHA256, KeyPin string

	mux     *http.ServeMux
	binMu   sync.Mutex
	binInfo binaryInfo
}

type binaryInfo struct {
	path, version, sha string
	mod                time.Time
}

// Error bodies of POST /api/agent/request with status 409. They are wire
// codes, not UI text: the agent matches them literally and shows its own
// translated sentence. Agents also accept the German codes that servers
// before the i18n change sent.
const (
	codeNotManaged  = "not managed"
	codeLocked      = "locked"
	codeAlreadyOpen = "already open"
)

// NewHandler builds the API.
func NewHandler(s *store.Store, binDir string, now func() time.Time) *Handler {
	if now == nil {
		now = time.Now
	}
	h := &Handler{Store: s, BinDir: binDir, Now: now, mux: http.NewServeMux()}
	h.mux.HandleFunc("POST /api/agent/sync", h.auth(h.sync))
	h.mux.HandleFunc("POST /api/agent/request", h.auth(h.request))
	h.mux.HandleFunc("GET /api/agent/binary/{version}", h.auth(h.binary))
	h.mux.HandleFunc("GET /api/agent/wait", h.auth(h.wait))
	h.mux.HandleFunc("POST /api/agent/enroll", h.enroll)
	h.mux.HandleFunc("GET /install/{code}", h.installScript)
	h.mux.HandleFunc("GET /install/{code}/agent", h.installBinary)
	return h
}

func (h *Handler) reported() {
	if h.Reported != nil {
		h.Reported()
	}
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

type deviceHandler func(w http.ResponseWriter, r *http.Request, d store.Device)

func (h *Handler) auth(next deviceHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || tok == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		d, err := h.Store.DeviceByToken(HashToken(tok))
		if errors.Is(err, store.ErrNotFound) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if err != nil {
			internal(w, err)
			return
		}
		next(w, r, d)
	}
}

func internal(w http.ResponseWriter, err error) {
	log.Printf("api: %v", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func (h *Handler) sync(w http.ResponseWriter, r *http.Request, d store.Device) {
	var req protocol.SyncRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&req); err != nil {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	now := h.Now()
	// Without an account list (e.g. /etc/passwd unreadable) delete nothing.
	if len(req.Accounts) > 0 {
		if err := h.Store.SetAccounts(d.ID, req.Accounts); err != nil {
			internal(w, err)
			return
		}
	}
	if err := h.Store.RecordMinutes(d.ID, req.Minutes); err != nil {
		internal(w, err)
		return
	}
	if err := h.Store.AddEvents(d.ID, req.Events); err != nil {
		internal(w, err)
		return
	}
	if h.messageEvents(d.ID, req.Events) && h.Hub != nil {
		h.Hub.Kick() // read on one PC: the others take it off the screen now
	}
	if req.Packaged != d.Packaged {
		if err := h.Store.SetPackaged(d.ID, req.Packaged); err != nil {
			internal(w, err)
			return
		}
	}
	if err := h.Store.DeviceSeen(d.ID, req.Hostname, req.AgentVersion, req.Parts, now); err != nil {
		internal(w, err)
		return
	}
	h.reported()
	resp, ids, err := h.response(d.ID, now)
	if err != nil {
		internal(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(resp); err != nil {
		return
	}
	// Mark as delivered only after the response has been written.
	if err := h.Store.MarkDelivered(ids, now); err != nil {
		log.Printf("api: mark delivered: %v", err)
	}
}

func (h *Handler) response(deviceID int64, now time.Time) (protocol.SyncResponse, []int64, error) {
	resp := protocol.SyncResponse{ServerTime: now.Unix()}
	d, err := h.Store.GetDevice(deviceID)
	if err != nil {
		return resp, nil, err
	}
	if resp.Rules, err = BuildRules(h.Store, d.ID, now); err != nil {
		return resp, nil, err
	}
	if resp.Desired, err = BuildDesired(h.Store, d, h.SSHPubKey); err != nil {
		return resp, nil, err
	}
	if bi, ok := h.agentBinary(); ok {
		resp.Desired.AgentVersion, resp.Desired.AgentSHA256 = bi.version, bi.sha
	}
	if resp.AppRules, err = AppRules(h.Store); err != nil {
		return resp, nil, err
	}
	if v, _ := h.Store.Setting(UninstallSetting(d.ID)); v != "" {
		resp.Commands = append(resp.Commands, protocol.Command{Kind: protocol.CommandUninstall})
	}
	decided, err := h.Store.UndeliveredDecisions(d.ID)
	if err != nil {
		return resp, nil, err
	}
	msgs, err := h.Store.OpenDeviceMessages(d.ID, now)
	if err != nil {
		return resp, nil, err
	}
	for _, m := range msgs {
		resp.Messages = append(resp.Messages, protocol.Message{ID: m.ID, UID: m.UID, Text: m.Text,
			AckRequired: m.AckRequired, Sound: m.Sound, SentBy: m.SentBy, SentAt: m.SentAt.Unix()})
	}
	var ids []int64
	for _, q := range decided {
		resp.RequestUpdates = append(resp.RequestUpdates, protocol.RequestUpdate{UID: q.UID, Status: q.Status, Minutes: q.GrantedMin})
		ids = append(ids, q.ID)
	}
	return resp, ids, nil
}

// messageEvents records shown and read messages from a device's events.
// It reports whether a message was read just now.
func (h *Handler) messageEvents(deviceID int64, events []protocol.Event) (read bool) {
	for _, e := range events {
		if e.Kind != protocol.EventMessageShown && e.Kind != protocol.EventMessageAck {
			continue
		}
		id, err := strconv.ParseInt(e.Data["message_id"], 10, 64)
		if err != nil {
			continue
		}
		at := time.Unix(e.At, 0)
		if e.Kind == protocol.EventMessageShown {
			_, err = h.Store.MessageShown(deviceID, id, at)
		} else {
			var changed bool
			changed, err = h.Store.MessageRead(deviceID, id, at)
			read = read || changed
		}
		if err != nil {
			log.Printf("api: message %d: %v", id, err)
		}
	}
	return read
}

func (h *Handler) request(w http.ResponseWriter, r *http.Request, d store.Device) {
	var req protocol.TimeRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil || req.Minutes < 1 || req.Minutes > 240 {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if len(req.Reason) > 500 {
		req.Reason = req.Reason[:500]
	}
	now := h.Now()
	accounts, err := h.Store.Accounts(d.ID)
	if err != nil {
		internal(w, err)
		return
	}
	var personID *int64
	for _, a := range accounts {
		if a.UID == req.UID {
			personID = a.PersonID
		}
	}
	if personID == nil {
		http.Error(w, codeNotManaged, http.StatusConflict)
		return
	}
	if lock, err := h.Store.ActiveLock(*personID, now); err != nil {
		internal(w, err)
		return
	} else if lock != nil {
		http.Error(w, codeLocked, http.StatusConflict)
		return
	}
	if open, err := h.Store.OpenRequest(*personID, now); err != nil {
		internal(w, err)
		return
	} else if open != nil {
		http.Error(w, codeAlreadyOpen, http.StatusConflict)
		return
	}
	p, err := h.Store.GetPerson(*personID)
	if err != nil {
		internal(w, err)
		return
	}
	if block, err := RequestBlock(h.Store, p, now); err != nil {
		internal(w, err)
		return
	} else if block != "" {
		http.Error(w, block, http.StatusConflict)
		return
	}
	q, err := h.Store.CreateRequest(*personID, d.ID, req.UID, req.Minutes, req.Reason, now)
	if err != nil {
		internal(w, err)
		return
	}
	h.reported()
	if h.Notifier != nil {
		if err := h.Notifier.Request(q, p.Name, d.Hostname); err != nil {
			// The request stays and shows up in the UI.
			log.Printf("api: notification for request %d: %v", q.ID, err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

var versionRe = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)

// LatestAgent finds the newest agent binary zeitly-agent-<version> in dir.
func LatestAgent(dir string) (path, version string, ok bool) {
	if dir == "" {
		return "", "", false
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "zeitly-agent-*"))
	var best os.FileInfo
	for _, m := range matches {
		st, err := os.Stat(m)
		v := strings.TrimPrefix(filepath.Base(m), "zeitly-agent-")
		if err != nil || !st.Mode().IsRegular() || !versionRe.MatchString(v) {
			continue
		}
		if best == nil || st.ModTime().After(best.ModTime()) {
			path, version, best = m, v, st
		}
	}
	return path, version, best != nil
}

// agentBinary returns version and SHA-256 of the newest agent binary
// (cached as long as it does not change).
func (h *Handler) agentBinary() (binaryInfo, bool) {
	path, version, ok := LatestAgent(h.BinDir)
	if !ok {
		return binaryInfo{}, false
	}
	fi, err := os.Stat(path)
	if err != nil {
		return binaryInfo{}, false
	}
	h.binMu.Lock()
	defer h.binMu.Unlock()
	if h.binInfo.path == path && h.binInfo.mod.Equal(fi.ModTime()) {
		return h.binInfo, true
	}
	f, err := os.Open(path)
	if err != nil {
		return binaryInfo{}, false
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return binaryInfo{}, false
	}
	h.binInfo = binaryInfo{path: path, version: version, sha: hex.EncodeToString(sum.Sum(nil)), mod: fi.ModTime()}
	return h.binInfo, true
}

func (h *Handler) binary(w http.ResponseWriter, r *http.Request, _ store.Device) {
	v := r.PathValue("version")
	if !versionRe.MatchString(v) {
		http.NotFound(w, r)
		return
	}
	h.serveBinary(w, r, filepath.Join(h.BinDir, "zeitly-agent-"+v))
}

func (h *Handler) serveBinary(w http.ResponseWriter, r *http.Request, path string) {
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		internal(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "zeitly-agent", st.ModTime(), f)
}

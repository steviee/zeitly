package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/server/store"
)

// messageJSON is a message to a kid with its state (messages spec).
type messageJSON struct {
	ID          int64      `json:"id"`
	Text        string     `json:"text"`
	AckRequired bool       `json:"ack_required"`
	Sound       bool       `json:"sound"`
	SentBy      string     `json:"sent_by"`
	SentAt      time.Time  `json:"sent_at"`
	ExpiresAt   time.Time  `json:"expires_at"`
	State       string     `json:"state"` // sent | shown | read | expired | withdrawn
	ShownAt     *time.Time `json:"shown_at,omitempty"`
	ShownOn     string     `json:"shown_on,omitempty"` // the device's hostname
	ReadAt      *time.Time `json:"read_at,omitempty"`
	ReadOn      string     `json:"read_on,omitempty"`
}

func (s *Server) messageJSON(m store.Message, now time.Time, host func(*int64) string) messageJSON {
	return messageJSON{ID: m.ID, Text: m.Text, AckRequired: m.AckRequired, Sound: m.Sound, SentBy: m.SentBy,
		SentAt: m.SentAt, ExpiresAt: m.ExpiresAt, State: m.State(now),
		ShownAt: m.ShownAt, ShownOn: host(m.ShownDevice), ReadAt: m.AckedAt, ReadOn: host(m.AckedDevice)}
}

// hostNames looks up device hostnames once per request.
func (s *Server) hostNames() func(*int64) string {
	hosts := map[int64]string{}
	return func(id *int64) string {
		if id == nil {
			return ""
		}
		if h, ok := hosts[*id]; ok {
			return h
		}
		if d, err := s.Store.GetDevice(*id); err == nil {
			hosts[*id] = d.Hostname
		}
		return hosts[*id]
	}
}

// apiSendMessage is POST /persons/{id}/messages. The message is valid
// until the kid's next day start.
func (s *Server) apiSendMessage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	var in struct {
		Text        string `json:"text"`
		AckRequired bool   `json:"ack_required"`
		Sound       bool   `json:"sound"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	text := strings.TrimSpace(in.Text)
	switch {
	case text == "":
		apiFail(w, r, http.StatusUnprocessableEntity, "message_empty")
		return
	case len(text) > store.MessageMaxLen || !utf8.ValidString(text):
		apiFail(w, r, http.StatusUnprocessableEntity, "message_too_long", store.MessageMaxLen)
		return
	}
	now := s.now()
	m, err := s.Store.CreateMessage(p.ID, text, in.AckRequired, in.Sound, by(r), now, budget.NextDayStart(now, p.ResetHHMM))
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, s.messageJSON(m, now, s.hostNames()))
}

// apiMessages is GET /persons/{id}/messages: the messages of the kid's
// current day, newest first.
func (s *Server) apiMessages(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	now := s.now()
	from := budget.DayStart(now, p.ResetHHMM)
	list, err := s.Store.PersonMessages(p.ID, from, from.AddDate(0, 0, 1))
	if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	host := s.hostNames()
	out := make([]messageJSON, 0, len(list))
	for i := len(list) - 1; i >= 0; i-- {
		out = append(out, s.messageJSON(list[i], now, host))
	}
	writeJSON(w, http.StatusOK, out)
}

// apiWithdrawMessage is DELETE /persons/{id}/messages/{mid}: takes back a
// message that is not read yet; the PCs take it off the screen.
func (s *Server) apiWithdrawMessage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.apiPersonID(w, r)
	if !ok {
		return
	}
	mid, err := strconv.ParseInt(r.PathValue("mid"), 10, 64)
	if err != nil {
		apiFail(w, r, http.StatusNotFound, "not_found")
		return
	}
	if err := s.Store.WithdrawMessage(p.ID, mid, s.now()); errors.Is(err, store.ErrNotFound) {
		apiFail(w, r, http.StatusConflict, "message_done")
		return
	} else if err != nil {
		s.apiInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusNoContent, nil)
}

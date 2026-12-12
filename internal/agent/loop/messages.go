package loop

import (
	"errors"
	"strconv"
	"time"

	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/protocol"
)

// Messages from the parents (messages spec): the server sends the open
// ones with every sync; the loop shows them in the kid's desktop session
// and reports when they were shown and read.

// MessageAgain is how long after the kid closed a message without "Read"
// it comes back (without sound).
const MessageAgain = 5 * time.Minute

// ErrNoMessage: the message is not open for this account.
var ErrNoMessage = errors.New("no such message")

type msgKey struct {
	id  int64
	uid int
}

// messages shows open messages in the sessions of their accounts: once
// for info messages, until read for the others. Only an active, unlocked
// desktop session gets them; otherwise they wait.
func (l *Loop) messages(now time.Time, sessions []enforce.Session) []func() {
	if len(l.State.Messages) == 0 {
		return nil
	}
	if l.msgShowing == nil {
		l.msgShowing = map[msgKey]bool{}
		l.msgAgain = map[msgKey]time.Time{}
	}
	desktop := map[int]bool{}
	for _, s := range sessions {
		if s.Active && s.Graphical && !s.Locked {
			desktop[s.UID] = true
		}
	}
	var later []func()
	for _, m := range l.State.Messages {
		k := msgKey{m.ID, m.UID}
		_, shown := l.State.MsgShown[m.ID]
		_, read := l.State.MsgRead[m.ID]
		switch {
		case !desktop[m.UID], l.msgShowing[k], read, shown && !m.AckRequired, now.Before(l.msgAgain[k]):
			continue
		}
		l.msgShowing[k] = true
		sound := m.Sound && !shown
		if !shown {
			l.State.MsgShown[m.ID] = now.Unix()
			l.State.AddEvent(protocol.EventMessageShown, now, msgData(m))
		}
		m, lang := m, l.langOf(m.UID)
		later = append(later, func() {
			read, err := l.Runner.ShowMessage(m.UID, lang, m, sound)
			l.mu.Lock()
			delete(l.msgShowing, k)
			if err != nil || !read {
				// Closed without "Read" (or not shown at all): again later.
				l.msgAgain[k] = time.Now().Add(MessageAgain)
				l.mu.Unlock()
				return
			}
			l.mu.Unlock()
			_ = l.markRead(m.UID, m.ID, time.Now())
		})
	}
	return later
}

func msgData(m protocol.Message) map[string]string {
	return map[string]string{"message_id": strconv.FormatInt(m.ID, 10), "uid": strconv.Itoa(m.UID)}
}

// markRead records "Read" for an open message of the account, closes its
// notification and tells the server right away.
func (l *Loop) markRead(uid int, id int64, now time.Time) error {
	l.mu.Lock()
	l.init()
	var msg *protocol.Message
	for i, m := range l.State.Messages {
		if m.ID == id && m.UID == uid {
			msg = &l.State.Messages[i]
		}
	}
	if msg == nil {
		l.mu.Unlock()
		return ErrNoMessage
	}
	if _, done := l.State.MsgRead[id]; done {
		l.mu.Unlock()
		return nil
	}
	l.State.MsgRead[id] = now.Unix()
	if _, shown := l.State.MsgShown[id]; !shown {
		l.State.MsgShown[id] = now.Unix()
		l.State.AddEvent(protocol.EventMessageShown, now, msgData(*msg))
	}
	l.State.AddEvent(protocol.EventMessageAck, now, msgData(*msg))
	showing := l.msgShowing[msgKey{id, uid}]
	l.save()
	req, upTo, doSync := l.syncRequest(now)
	l.mu.Unlock()
	if showing {
		l.async(func() { _ = l.Runner.CloseMessage(uid, id) })
	}
	if doSync {
		l.async(func() { l.sync(now, req, upTo) })
	}
	return nil
}

// AckMessage is "Read" from the status window (socket op "ack").
func (l *Loop) AckMessage(uid int, id int64) error { return l.markRead(uid, id, Now()) }

// closeDone takes messages off the screen that the server no longer
// sends (read on another PC, withdrawn, expired). Info messages are left
// alone: the server stops sending them once they were shown, and the kid
// clicks them away.
func (l *Loop) closeDone(prev, next []protocol.Message) []func() {
	open := map[msgKey]bool{}
	for _, m := range next {
		open[msgKey{m.ID, m.UID}] = true
	}
	var later []func()
	for _, m := range prev {
		k := msgKey{m.ID, m.UID}
		if open[k] || !m.AckRequired {
			continue
		}
		delete(l.msgAgain, k)
		uid, id := m.UID, m.ID
		later = append(later, func() { _ = l.Runner.CloseMessage(uid, id) })
	}
	return later
}

// OpenMessages returns the unread messages with a "Read" button of an
// account, for the status window.
func (l *Loop) openMessages(uid int) []protocol.Message {
	var out []protocol.Message
	for _, m := range l.State.Messages {
		if _, read := l.State.MsgRead[m.ID]; m.UID == uid && m.AckRequired && !read {
			out = append(out, m)
		}
	}
	return out
}

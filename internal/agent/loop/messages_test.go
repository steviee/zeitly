package loop

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/protocol"
)

func eventsOf(reqs []protocol.SyncRequest, kind string) []string {
	var out []string
	for _, r := range reqs {
		for _, e := range r.Events {
			if e.Kind == kind {
				out = append(out, e.Data["message_id"]+":"+e.Data["uid"])
			}
		}
	}
	return out
}

func TestMessagesShownAndRead(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0))
	h.client.err = nil
	info := protocol.Message{ID: 7, UID: 1000, Text: "Essen ist fertig", SentBy: "Stephan", SentAt: t0.Unix()}
	ack := protocol.Message{ID: 8, UID: 1000, Text: "Zähne putzen", AckRequired: true, Sound: true, SentAt: t0.Unix()}
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Rules: []protocol.AccountRules{limited(1000, 60, 0)},
		Messages: []protocol.Message{info, ack}}

	// No desktop session yet: the messages wait.
	h.l.Tick(t0)
	if len(h.runner.Messages) != 0 {
		t.Fatalf("shown without a session: %v", h.runner.Messages)
	}
	// A locked session does not get them either.
	h.sessions.Sessions = []enforce.Session{{ID: "3", UID: 1000, Active: true, Graphical: true, Locked: true}}
	h.l.Tick(t0.Add(time.Minute))
	if len(h.runner.Messages) != 0 {
		t.Fatalf("shown on a locked screen: %v", h.runner.Messages)
	}

	// Logged in: both show, with sound only where asked for.
	h.sessions.Sessions[0].Locked = false
	h.l.Tick(t0.Add(2 * time.Minute))
	if got := strings.Join(h.runner.Messages, ","); got != "7:1000,8:1000+sound" {
		t.Fatalf("shown: %s", got)
	}
	// The kid closed the read message without "Read": it comes back after
	// MessageAgain, silently; the info message never comes again.
	h.l.Tick(t0.Add(3 * time.Minute))
	if len(h.runner.Messages) != 2 {
		t.Fatalf("shown again too early: %v", h.runner.Messages)
	}
	h.runner.ReadMessage = true
	h.l.Tick(time.Now().Add(MessageAgain + time.Minute))
	if got := strings.Join(h.runner.Messages, ","); got != "7:1000,8:1000+sound,8:1000" {
		t.Fatalf("shown again: %s", got)
	}
	if got := strings.Join(eventsOf(h.client.reqs, protocol.EventMessageShown), ","); got != "7:1000,8:1000" {
		t.Fatalf("shown events: %s", got)
	}
	if got := eventsOf(h.client.reqs, protocol.EventMessageAck); len(got) != 1 || got[0] != "8:1000" {
		t.Fatalf("ack events: %v", got)
	}
	// Read: the agent synced at once and does not show it again, even
	// while the server still lists it.
	n := len(h.runner.Messages)
	h.l.Tick(time.Now().Add(3 * MessageAgain))
	if len(h.runner.Messages) != n {
		t.Fatalf("read message shown again: %v", h.runner.Messages)
	}
}

func TestMessageDoneElsewhereIsClosed(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0))
	h.client.err = nil
	h.sessions.Sessions = []enforce.Session{{ID: "3", UID: 1000, Active: true, Graphical: true}}
	ack := protocol.Message{ID: 8, UID: 1000, Text: "Zähne putzen", AckRequired: true}
	info := protocol.Message{ID: 9, UID: 1000, Text: "Info"}
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Rules: []protocol.AccountRules{limited(1000, 60, 0)},
		Messages: []protocol.Message{ack, info}}
	h.l.Tick(t0)
	h.l.Tick(t0.Add(time.Minute)) // takes the messages over and shows them
	// Read on the other PC (and the info message was shown): the server
	// sends neither any more.
	h.client.resp.Messages = nil
	h.l.PushSync(t0.Add(70 * time.Second))
	if len(h.runner.Closed) != 1 || h.runner.Closed[0] != 8 {
		t.Fatalf("closed: %v", h.runner.Closed)
	}
	if len(h.l.State.MsgShown) != 0 {
		t.Fatalf("state keeps done messages: %v", h.l.State.MsgShown)
	}
}

func TestAckMessageFromStatusWindow(t *testing.T) {
	h := newHarness(t, limited(1000, 60, 0))
	h.client.err = nil
	ack := protocol.Message{ID: 8, UID: 1000, Text: "Zähne putzen", AckRequired: true, SentBy: "Stephan"}
	h.client.resp = protocol.SyncResponse{ServerTime: t0.Unix(), Rules: []protocol.AccountRules{limited(1000, 60, 0)},
		Messages: []protocol.Message{ack}}
	h.l.Tick(t0)
	if d := h.l.StatusDetail(1000); len(d.Messages) != 1 || d.Messages[0].Text != "Zähne putzen" {
		t.Fatalf("detail: %+v", d.Messages)
	}
	if d := h.l.StatusDetail(1001); len(d.Messages) != 0 {
		t.Fatalf("other account sees it: %+v", d.Messages)
	}
	if err := h.l.AckMessage(1001, 8); err != ErrNoMessage {
		t.Fatalf("ack by another account: %v", err)
	}
	if err := h.l.AckMessage(1000, 8); err != nil {
		t.Fatal(err)
	}
	if got := eventsOf(h.client.reqs, protocol.EventMessageAck); len(got) != 1 {
		t.Fatalf("ack not sent at once: %v", got)
	}
	if d := h.l.StatusDetail(1000); len(d.Messages) != 0 {
		t.Fatalf("still open after read: %+v", d.Messages)
	}
	// Offline: the ack waits in the buffer.
	h2 := newHarness(t, limited(1000, 60, 0))
	h2.client.err = nil
	h2.client.resp = h.client.resp
	h2.l.Tick(t0)
	h2.client.err = errors.New("server gone")
	if err := h2.l.AckMessage(1000, 8); err != nil {
		t.Fatal(err)
	}
	h2.client.err = nil
	h2.l.Tick(t0.Add(time.Minute))
	last := h2.client.reqs[len(h2.client.reqs)-1]
	if got := eventsOf([]protocol.SyncRequest{last}, protocol.EventMessageAck); len(got) != 1 {
		t.Fatalf("buffered ack not delivered: %+v", last.Events)
	}
}

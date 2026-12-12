package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/protocol"
	"github.com/steviee/zeitly/internal/server/store"
)

func (e *env) syncAs(t *testing.T, token string, req protocol.SyncRequest) protocol.SyncResponse {
	t.Helper()
	rec := e.post(t, "/api/agent/sync", token, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync: %d %s", rec.Code, rec.Body)
	}
	var resp protocol.SyncResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestSyncMessages(t *testing.T) {
	e := newEnv(t)
	e.h.Hub = NewHub()
	end := now.Add(12 * time.Hour)
	info, _ := e.s.CreateMessage(e.person, "Essen ist fertig", false, false, "Stephan", now, end)
	ack, _ := e.s.CreateMessage(e.person, "Zähne putzen", true, true, "Stephan", now, end)

	resp := e.syncAs(t, "tok-a", protocol.SyncRequest{})
	if len(resp.Messages) != 2 {
		t.Fatalf("messages=%+v", resp.Messages)
	}
	m := resp.Messages[1]
	if m.ID != ack.ID || m.UID != 1000 || !m.AckRequired || !m.Sound || m.SentBy != "Stephan" || m.Text != "Zähne putzen" || m.SentAt != now.Unix() {
		t.Fatalf("message=%+v", m)
	}

	ev := func(kind string, id int64) protocol.Event {
		return protocol.Event{ID: kind + strconv.FormatInt(id, 10), Kind: kind, At: now.Add(time.Minute).Unix(),
			Data: map[string]string{"message_id": strconv.FormatInt(id, 10), "uid": "1000"}}
	}
	gen, _ := e.h.Hub.Wait(context.Background(), -1, 0)
	resp = e.syncAs(t, "tok-a", protocol.SyncRequest{Events: []protocol.Event{ev(protocol.EventMessageShown, info.ID), ev(protocol.EventMessageShown, ack.ID)}})
	if len(resp.Messages) != 1 || resp.Messages[0].ID != ack.ID {
		t.Fatalf("after shown: %+v", resp.Messages)
	}
	if _, changed := e.h.Hub.Wait(context.Background(), gen, time.Millisecond); changed {
		t.Fatal("shown woke the agents")
	}
	// Read on the laptop (offline earlier, so the event carries its own time).
	resp = e.syncAs(t, "tok-b", protocol.SyncRequest{Events: []protocol.Event{ev(protocol.EventMessageAck, ack.ID)}})
	if len(resp.Messages) != 0 {
		t.Fatalf("after read: %+v", resp.Messages)
	}
	if _, changed := e.h.Hub.Wait(context.Background(), gen, time.Millisecond); !changed {
		t.Fatal("read did not wake the agents")
	}
	if resp = e.syncAs(t, "tok-a", protocol.SyncRequest{}); len(resp.Messages) != 0 {
		t.Fatalf("still on kid-pc: %+v", resp.Messages)
	}
	got, _ := e.s.GetMessage(ack.ID)
	if got.State(now) != store.MessageRead || !got.AckedAt.Equal(now.Add(time.Minute)) || *got.AckedDevice != e.other {
		t.Fatalf("ack=%+v", got)
	}
}

package web

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAPIMessages(t *testing.T) {
	c := apiClient(t, nil)
	person, device := seed(t, c)
	path := "/api/v1/persons/" + itoa(person) + "/messages"

	var e apiError
	if resp := c.call("POST", path, map[string]any{"text": "   "}, &e); resp.StatusCode != 422 || e.Error != "message_empty" {
		t.Fatalf("empty: %d %+v", resp.StatusCode, e)
	}
	if resp := c.call("POST", path, map[string]any{"text": strings.Repeat("x", 501)}, &e); resp.StatusCode != 422 || e.Error != "message_too_long" {
		t.Fatalf("too long: %d %+v", resp.StatusCode, e)
	}
	var info, ack messageJSON
	if resp := c.call("POST", path, map[string]any{"text": " Essen ist fertig "}, &info); resp.StatusCode != http.StatusCreated {
		t.Fatalf("send: %d", resp.StatusCode)
	}
	if info.Text != "Essen ist fertig" || info.State != "sent" || info.SentBy != "mama" || info.AckRequired || !info.ExpiresAt.After(testNow) {
		t.Fatalf("info=%+v", info)
	}
	c.call("POST", path, map[string]any{"text": "Zähne putzen", "ack_required": true, "sound": true}, &ack)
	if !ack.AckRequired || !ack.Sound {
		t.Fatalf("ack=%+v", ack)
	}

	// Read on the PC: the list and the timeline say so.
	if _, err := c.st.MessageRead(device, ack.ID, testNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var list []messageJSON
	c.call("GET", path, nil, &list)
	if len(list) != 2 || list[0].ID != ack.ID || list[0].State != "read" || list[0].ReadOn != "kid-pc" || list[1].State != "sent" {
		t.Fatalf("list=%+v", list)
	}
	var day struct{ Entries []timelineEntry }
	c.call("GET", "/api/v1/persons/"+itoa(person)+"/timeline", nil, &day)
	kinds := map[string]string{}
	for _, en := range day.Entries {
		kinds[en.Kind] += en.Text + "|"
	}
	if !strings.Contains(kinds["message"], "Essen ist fertig") || !strings.Contains(kinds["message_read"], "kid-pc") {
		t.Fatalf("timeline=%+v", kinds)
	}

	// Withdraw: only while unread.
	if resp := c.call("DELETE", path+"/"+itoa(ack.ID), nil, &e); resp.StatusCode != http.StatusConflict || e.Error != "message_done" {
		t.Fatalf("withdraw read: %d %+v", resp.StatusCode, e)
	}
	if resp := c.call("DELETE", path+"/"+itoa(info.ID), nil, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("withdraw: %d", resp.StatusCode)
	}
	c.call("GET", path, nil, &list)
	if list[1].State != "withdrawn" {
		t.Fatalf("after withdraw: %+v", list)
	}
}

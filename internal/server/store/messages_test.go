package store

import (
	"errors"
	"testing"
	"time"
)

func TestMessageLifecycle(t *testing.T) {
	s := open(t)
	p, a, b := setup(t, s)
	other := must[int64](t)(s.CreateDevice("other", "other", "root", "hashC"))
	now := day.Add(10 * time.Hour)
	end := day.AddDate(0, 0, 1)
	info := must[Message](t)(s.CreateMessage(p, "Essen ist fertig", false, false, "Stephan", now, end))
	ack := must[Message](t)(s.CreateMessage(p, "Zähne putzen", true, true, "Stephan", now.Add(time.Second), end))
	if info.State(now) != MessageSent || !ack.AckRequired || !ack.Sound || ack.SentBy != "Stephan" {
		t.Fatalf("info=%+v ack=%+v", info, ack)
	}
	ids := func(dev int64, at time.Time) []int64 {
		var out []int64
		for _, m := range must[[]DeviceMessage](t)(s.OpenDeviceMessages(dev, at)) {
			if m.UID != 1000 {
				t.Fatalf("uid %d", m.UID)
			}
			out = append(out, m.ID)
		}
		return out
	}
	if got := ids(a, now); len(got) != 2 || got[0] != info.ID || got[1] != ack.ID {
		t.Fatalf("open on a: %v", got)
	}
	if got := ids(other, now); len(got) != 0 {
		t.Fatalf("device without the kid's account: %v", got)
	}
	// A device without the kid's account cannot mark anything.
	if ch := must[bool](t)(s.MessageShown(other, info.ID, now)); ch {
		t.Fatal("shown from a foreign device")
	}
	// Shown on a: the info message is done everywhere, the other one stays.
	if ch := must[bool](t)(s.MessageShown(a, info.ID, now)); !ch {
		t.Fatal("not changed")
	}
	if ch := must[bool](t)(s.MessageShown(b, info.ID, now.Add(time.Minute))); ch {
		t.Fatal("second shown changed")
	}
	if got := ids(b, now); len(got) != 1 || got[0] != ack.ID {
		t.Fatalf("open on b after shown: %v", got)
	}
	m := must[Message](t)(s.GetMessage(info.ID))
	if m.State(now) != MessageShown || *m.ShownDevice != a {
		t.Fatalf("info=%+v", m)
	}
	// Read on b: gone on a too.
	if ch := must[bool](t)(s.MessageRead(b, ack.ID, now.Add(2*time.Minute))); !ch {
		t.Fatal("read not changed")
	}
	if got := ids(a, now); len(got) != 0 {
		t.Fatalf("open on a after read: %v", got)
	}
	m = must[Message](t)(s.GetMessage(ack.ID))
	if m.State(now) != MessageRead || *m.AckedDevice != b || m.ShownAt == nil {
		t.Fatalf("ack=%+v", m)
	}
	// A read message cannot be withdrawn.
	if err := s.WithdrawMessage(p, ack.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdraw read: %v", err)
	}
	list := must[[]Message](t)(s.PersonMessages(p, day, end))
	if len(list) != 2 || list[0].ID != info.ID {
		t.Fatalf("list=%+v", list)
	}
}

func TestMessageExpiresAndWithdraw(t *testing.T) {
	s := open(t)
	p, a, _ := setup(t, s)
	now := day.Add(10 * time.Hour)
	end := day.AddDate(0, 0, 1)
	m1 := must[Message](t)(s.CreateMessage(p, "eins", true, false, "", now, end))
	m2 := must[Message](t)(s.CreateMessage(p, "zwei", true, false, "", now, end))
	if got := must[[]DeviceMessage](t)(s.OpenDeviceMessages(a, end)); len(got) != 0 {
		t.Fatalf("expired still open: %v", got)
	}
	if st := m1.State(end); st != MessageExpired {
		t.Fatalf("state %s", st)
	}
	check(t, s.WithdrawMessage(p, m2.ID, now))
	if err := s.WithdrawMessage(p, m2.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second withdraw: %v", err)
	}
	if err := s.WithdrawMessage(p+1, m1.ID, now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("withdraw of another person's message: %v", err)
	}
	got := must[[]DeviceMessage](t)(s.OpenDeviceMessages(a, now))
	if len(got) != 1 || got[0].ID != m1.ID {
		t.Fatalf("open=%v", got)
	}
	if st := must[Message](t)(s.GetMessage(m2.ID)).State(now); st != MessageWithdrawn {
		t.Fatalf("state %s", st)
	}
}

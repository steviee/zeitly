package store

import (
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/budget"
	"github.com/steviee/zeitly/internal/protocol"
)

func TestWindowsStore(t *testing.T) {
	s := open(t)
	ben, _, _ := setup(t, s)
	mia := must[int64](t)(s.CreatePerson("Mia"))

	if ws := must[[]protocol.Window](t)(s.Windows(ben)); len(ws) != 0 {
		t.Fatalf("new person has windows: %v", ws)
	}
	mon := []protocol.Window{{From: 960, To: 1200}, {From: 420, To: 480}}
	check(t, s.SetWindows(ben, 1, mon))
	check(t, s.SetWindows(ben, 3, []protocol.Window{{From: 900, To: 1080}}))
	got := must[[]protocol.Window](t)(s.Windows(ben))
	want := []protocol.Window{{Weekday: 1, From: 420, To: 480}, {Weekday: 1, From: 960, To: 1200}, {Weekday: 3, From: 900, To: 1080}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}

	// Overlap and invalid windows change nothing.
	if err := s.SetWindows(ben, 1, []protocol.Window{{From: 420, To: 500}, {From: 480, To: 600}}); err != budget.ErrWindowOverlap {
		t.Fatalf("overlap: %v", err)
	}
	if err := s.SetWindows(ben, 1, []protocol.Window{{From: 600, To: 600}}); err == nil {
		t.Fatal("empty window accepted")
	}
	if err := s.SetWindows(ben, 7, nil); err == nil {
		t.Fatal("weekday 7 accepted")
	}
	if n := len(must[[]protocol.Window](t)(s.Windows(ben))); n != 3 {
		t.Fatalf("failed saves changed windows: %d", n)
	}

	// An empty day allows the whole day again.
	check(t, s.SetWindows(ben, 3, nil))
	if n := len(must[[]protocol.Window](t)(s.Windows(ben))); n != 2 {
		t.Fatalf("after clearing Wednesday: %d", n)
	}

	// All weekdays at once.
	var week [7][]protocol.Window
	for d := range week {
		week[d] = []protocol.Window{{From: 840, To: 1200}}
	}
	check(t, s.SetAllWindows(ben, week))
	if n := len(must[[]protocol.Window](t)(s.Windows(ben))); n != 7 {
		t.Fatalf("all weekdays: %d", n)
	}
	week[2] = []protocol.Window{{From: 0, To: 100}, {From: 50, To: 200}}
	if err := s.SetAllWindows(ben, week); err == nil {
		t.Fatal("overlap in one day accepted")
	}

	// Copy replaces the whole schedule.
	check(t, s.SetWindows(mia, 0, []protocol.Window{{From: 0, To: 60}}))
	check(t, s.CopySchedule(ben, mia))
	gotMia := must[[]protocol.Window](t)(s.Windows(mia))
	if len(gotMia) != 7 || gotMia[0] != (protocol.Window{Weekday: 0, From: 840, To: 1200}) {
		t.Fatalf("copied: %v", gotMia)
	}
	check(t, s.CopySchedule(ben, ben))

	// Deleting the person removes the windows.
	check(t, s.DeletePerson(mia))
	if n := len(must[[]protocol.Window](t)(s.Windows(mia))); n != 0 {
		t.Fatalf("windows of deleted person: %d", n)
	}
}

func TestWindowUntil(t *testing.T) {
	s := open(t)
	ben, devA, _ := setup(t, s)
	now := day.Add(16 * time.Hour) // 20:00
	if u := must[time.Time](t)(s.WindowUntil(ben, now)); !u.IsZero() {
		t.Fatalf("no grant: %v", u)
	}
	u1 := now.Add(25 * time.Minute)
	_, err := s.AddGrant(ben, day, 30, GrantManual, "mama", &u1)
	check(t, err)
	_, err = s.AddGrant(ben, day, 15, GrantManual, "mama", nil)
	check(t, err)
	if u := must[time.Time](t)(s.WindowUntil(ben, now)); !u.Equal(u1) {
		t.Fatalf("manual grant: %v", u)
	}
	// An approved request extends too, and the latest end wins.
	q := must[Request](t)(s.CreateRequest(ben, devA, 1000, 60, "", now))
	u2 := now.Add(time.Hour)
	must[Request](t)(s.DecideRequest(q.ID, true, 60, "papa", day, now, &u2))
	if u := must[time.Time](t)(s.WindowUntil(ben, now)); !u.Equal(u2) {
		t.Fatalf("request: %v", u)
	}
	if u := must[time.Time](t)(s.WindowUntil(ben, u2)); !u.IsZero() {
		t.Fatalf("expired extension: %v", u)
	}
}

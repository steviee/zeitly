package netwatch

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)

func m(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }

func TestPhases(t *testing.T) {
	tr := New(2*time.Minute, 15*time.Minute, Snapshot{})
	if p := tr.Update(m(-1), true); p != Online {
		t.Fatalf("online: got %v", p)
	}
	if p := tr.Update(m(0), false); p != Grace {
		t.Errorf("t0: got %v, want Grace", p)
	}
	if p := tr.Update(m(1), false); p != Grace {
		t.Errorf("t0+1m: got %v, want Grace", p)
	}
	if p := tr.Update(m(2), false); p != Countdown {
		t.Errorf("t0+2m: got %v, want Countdown", p)
	}
	if left := tr.CountdownLeft(m(2)); left != 15*time.Minute {
		t.Errorf("left at t0+2m: %v", left)
	}
	tr.Update(m(7), false)
	if left := tr.CountdownLeft(m(7)); left != 10*time.Minute {
		t.Errorf("left at t0+7m: %v", left)
	}
	if p := tr.Update(m(16), false); p != Countdown {
		t.Errorf("t0+16m: got %v", p)
	}
	if p := tr.Update(m(17), false); p != Expired {
		t.Errorf("t0+17m: got %v, want Expired", p)
	}
	if !tr.Snapshot().ExpiredLatched {
		t.Error("expired must be latched")
	}
	if tr.Snapshot().DownSince != t0.Unix() {
		t.Errorf("DownSince: got %d", tr.Snapshot().DownSince)
	}
}

func TestRecovery(t *testing.T) {
	tr := New(2*time.Minute, 15*time.Minute, Snapshot{})
	tr.Update(m(0), false)
	tr.Update(m(5), false)
	if p := tr.Update(m(6), true); p != Online {
		t.Errorf("recover from countdown: got %v", p)
	}
	if s := tr.Snapshot(); s.DownSince != 0 || s.ExpiredLatched {
		t.Errorf("snapshot after recovery: %+v", s)
	}
	// Neuer Ausfall beginnt von vorn.
	if p := tr.Update(m(10), false); p != Grace {
		t.Errorf("new outage: got %v", p)
	}
	tr.Update(m(30), false)
	if p := tr.Update(m(31), true); p != Online {
		t.Errorf("recover from expired: got %v", p)
	}
}

func TestRestoreAfterRestart(t *testing.T) {
	tr := New(2*time.Minute, 15*time.Minute, Snapshot{DownSince: t0.Unix()})
	if p := tr.Update(m(10), false); p != Countdown {
		t.Errorf("got %v, want Countdown", p)
	}
	if left := tr.CountdownLeft(m(10)); left != 7*time.Minute {
		t.Errorf("countdown must continue, left=%v want 7m", left)
	}

	tr = New(2*time.Minute, 15*time.Minute, Snapshot{ExpiredLatched: true})
	if p := tr.Update(m(0), false); p != Expired {
		t.Errorf("latched: got %v, want Expired", p)
	}
	// Auch wenn die Uhr zurückgestellt wurde, bleibt es abgelaufen.
	tr = New(2*time.Minute, 15*time.Minute, Snapshot{DownSince: m(30).Unix(), ExpiredLatched: true})
	if p := tr.Update(m(0), false); p != Expired {
		t.Errorf("latched with clock back: got %v", p)
	}
}

func TestClockBackwardsDuringOutage(t *testing.T) {
	tr := New(2*time.Minute, 15*time.Minute, Snapshot{})
	tr.Update(m(10), false)
	if p := tr.Update(m(5), false); p != Grace {
		t.Errorf("got %v, want Grace", p)
	}
	if left := tr.CountdownLeft(m(5)); left != 15*time.Minute {
		t.Errorf("left must not exceed countdown: %v", left)
	}
}

func TestCountdownLeftOnline(t *testing.T) {
	tr := New(2*time.Minute, 15*time.Minute, Snapshot{})
	tr.Update(m(0), true)
	if left := tr.CountdownLeft(m(0)); left != 0 {
		t.Errorf("online: %v", left)
	}
}

package sys

import (
	"sync"

	"github.com/steviee/zeitly/internal/enforce"
)

// FakeSessions ist ein Test-Double für Sessions.
type FakeSessions struct {
	mu                 sync.Mutex
	Sessions           []enforce.Session
	Locked, Terminated []string
	Err                error
}

func (f *FakeSessions) List() ([]enforce.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]enforce.Session(nil), f.Sessions...), f.Err
}

func (f *FakeSessions) Lock(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Locked = append(f.Locked, id)
	return nil
}

func (f *FakeSessions) Terminate(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Terminated = append(f.Terminated, id)
	var keep []enforce.Session
	for _, s := range f.Sessions {
		if s.ID != id {
			keep = append(keep, s)
		}
	}
	f.Sessions = keep
	return nil
}

// FakeLink ist ein Test-Double für Link.
type FakeLink struct {
	mu   sync.Mutex
	Down bool
}

func (f *FakeLink) Set(up bool) { f.mu.Lock(); f.Down = !up; f.mu.Unlock() }

func (f *FakeLink) Up() (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.Down, nil
}

// FakeRunner ist ein Test-Double für UserRunner.
type FakeRunner struct {
	mu       sync.Mutex
	Notified []enforce.Action
	Infos    []string // "titel|text"

	Indicators   []int
	IndicatorErr error
	Click        bool
	Dialog       struct {
		Minutes int
		Reason  string
		OK      bool
	}
}

func (f *FakeRunner) Notify(uid int, a enforce.Action) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Notified = append(f.Notified, a)
	return f.Click && a.RequestButton, nil
}

func (f *FakeRunner) RequestDialog(uid int) (int, string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Dialog.Minutes, f.Dialog.Reason, f.Dialog.OK, nil
}

func (f *FakeRunner) Info(uid int, title, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Infos = append(f.Infos, title+"|"+body)
	return nil
}

// EnsureIndicator merkt sich die Konten.
func (f *FakeRunner) EnsureIndicator(uid int, binary string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Indicators = append(f.Indicators, uid)
	return f.IndicatorErr
}

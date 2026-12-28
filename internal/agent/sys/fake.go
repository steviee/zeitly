package sys

import (
	"fmt"
	"sync"
	"time"

	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
)

// FakeSessions is a test double for Sessions.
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

// FakeIdle is a test double for Idle.
type FakeIdle struct {
	mu        sync.Mutex
	Since     map[int]time.Duration
	Inhibited map[int]bool
	Err       error
}

func (f *FakeIdle) Idle(uid int) (time.Duration, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.Since[uid], f.Inhibited[uid], f.Err
}

// FakeLink is a test double for Link.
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

// FakeRunner is a test double for UserRunner.
type FakeRunner struct {
	mu       sync.Mutex
	Notified []enforce.Action
	// NotifyErrs are returned by the next Notify calls, which then record nothing.
	NotifyErrs []error
	Infos      []string // "title|body"
	// Langs records the language of every Info and RequestDialog call.
	Langs []i18n.Lang

	Indicators   []int
	IndicatorErr error
	WindowOK     bool  // OpenWindow reports the window as installed
	Windows      []int // accounts OpenWindow was called for
	Click        bool
	// Messages records ShowMessage calls ("<id>:<uid>" plus "+sound");
	// ReadMessage is what it reports. Closed records CloseMessage.
	Messages    []string
	ReadMessage bool
	Closed      []int64
	Dialog      struct {
		Minutes int
		Reason  string
		OK      bool
	}
}

func (f *FakeRunner) Notify(uid int, a enforce.Action) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.NotifyErrs) > 0 {
		err := f.NotifyErrs[0]
		f.NotifyErrs = f.NotifyErrs[1:]
		return false, err
	}
	f.Notified = append(f.Notified, a)
	return f.Click && a.RequestButton, nil
}

func (f *FakeRunner) RequestDialog(uid int, lang i18n.Lang) (int, string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Langs = append(f.Langs, lang)
	return f.Dialog.Minutes, f.Dialog.Reason, f.Dialog.OK, nil
}

func (f *FakeRunner) Info(uid int, lang i18n.Lang, title, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Langs = append(f.Langs, lang)
	f.Infos = append(f.Infos, title+"|"+body)
	return nil
}

// EnsureIndicator records the accounts.
func (f *FakeRunner) EnsureIndicator(uid int, binary string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Indicators = append(f.Indicators, uid)
	return f.IndicatorErr
}

// OpenWindow records the account; ok is WindowOK.
func (f *FakeRunner) OpenWindow(uid int, binary string, request bool) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Windows = append(f.Windows, uid)
	return f.WindowOK, nil
}

// ShowMessage records the message and reports ReadMessage for messages
// with a "Read" button.
func (f *FakeRunner) ShowMessage(uid int, lang i18n.Lang, m protocol.Message, sound bool) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := fmt.Sprintf("%d:%d", m.ID, uid)
	if sound {
		s += "+sound"
	}
	f.Messages = append(f.Messages, s)
	return m.AckRequired && f.ReadMessage, nil
}

// CloseMessage records the message.
func (f *FakeRunner) CloseMessage(uid int, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Closed = append(f.Closed, id)
	return nil
}

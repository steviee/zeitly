package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/steviee/zeitly/internal/agent/indicator"
	"github.com/steviee/zeitly/internal/agent/sock"
	"github.com/steviee/zeitly/internal/agent/statusdialog"
	"github.com/steviee/zeitly/internal/i18n"
)

// How often the indicator asks the agent, and when it gives up if the agent
// does not answer (for example after an uninstall).
const (
	indicatorEvery   = 20 * time.Second
	indicatorGiveUp  = 10 * time.Minute
	indicatorRefresh = 30 * time.Second
)

// runIndicator is the status indicator in an account's session. The agent
// starts it as a systemd user service; for unmanaged accounts it exits
// right away (more-time spec E6). Its language follows the agent's status
// answer, so a language change shows up within one poll.
func runIndicator() {
	status := func() (sock.Response, error) {
		var r sock.Response
		err := sock.CallTimeoutPath(sock.DefaultPath, 5*time.Second, sock.Request{Op: "status"}, &r)
		return r, err
	}
	var (
		mu   sync.Mutex
		lang = i18n.FromEnv()
	)
	r, err := status()
	if err == nil && !r.Managed {
		return
	}
	if err == nil {
		lang = statusdialog.LangOf(r, lang)
	}
	poke := make(chan struct{}, 1)
	// After the window closes, refresh at once (a request may be open now).
	refresh := func() {
		select {
		case poke <- struct{}{}:
		default:
		}
	}
	ind, err := indicator.New(lang, func() { openWindow(true); refresh() }, func() { openWindow(false); refresh() })
	if err != nil {
		fmt.Fprintln(os.Stderr, "zeitly indicator:", err)
		os.Exit(1)
	}
	defer ind.Close()
	watcher := ind.WatcherChanged()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	tick := time.NewTicker(indicatorEvery)
	defer tick.Stop()
	var lastOK = time.Now()
	var lastReg time.Time
	for {
		r, err := status()
		mu.Lock()
		if err == nil {
			lastOK = time.Now()
			if !r.Managed {
				mu.Unlock()
				return
			}
			lang = statusdialog.LangOf(r, lang)
		} else if time.Since(lastOK) > indicatorGiveUp {
			mu.Unlock()
			return
		}
		l := lang
		mu.Unlock()
		ind.Show(indicator.ViewFor(l, r, err))
		if time.Since(lastReg) > indicatorRefresh {
			if ind.Register() == nil {
				lastReg = time.Now()
			}
		}
		select {
		case <-sig:
			return
		case <-ind.Lost():
			// The session bus went away (logout while the user manager
			// stays): exit with an error so that systemd starts the
			// indicator again on the new bus (Restart=on-failure).
			fmt.Fprintln(os.Stderr, "zeitly indicator: session bus connection lost")
			os.Exit(1)
		case <-watcher:
			// GNOME Shell (re)started: register again right away.
			lastReg = time.Time{}
		case <-poke:
		case <-tick.C:
		}
	}
}

// openWindow runs "zeitly-agent status-dialog" (the status window, or zenity
// where the window is not available) and waits until it is closed.
func openWindow(request bool) {
	self, err := os.Executable()
	if err != nil {
		return
	}
	args := []string{"status-dialog"}
	if request {
		args = append(args, "--request")
	}
	cmd := exec.Command(self, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	_ = cmd.Run()
}

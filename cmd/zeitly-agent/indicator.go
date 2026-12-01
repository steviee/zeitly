package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/steviee/zeitly/internal/agent/indicator"
	"github.com/steviee/zeitly/internal/agent/sock"
	"github.com/steviee/zeitly/internal/agent/statusdialog"
)

// Wie oft die Anzeige den Agenten fragt, und wann sie aufgibt, wenn er
// nicht antwortet (z. B. nach der Deinstallation).
const (
	indicatorEvery   = 20 * time.Second
	indicatorGiveUp  = 10 * time.Minute
	indicatorRefresh = 30 * time.Second
)

// runIndicator ist die Statusanzeige in der Sitzung eines Kontos. Der
// Agent startet sie als systemd-Nutzerdienst; für nicht verwaltete Konten
// beendet sie sich sofort (Spec mehr-zeit E6).
func runIndicator() {
	status := func() (sock.Response, error) {
		var r sock.Response
		err := sock.CallTimeoutPath(sock.DefaultPath, 5*time.Second, sock.Request{Op: "status"}, &r)
		return r, err
	}
	r, err := status()
	if err == nil && !r.Managed {
		return
	}
	poke := make(chan struct{}, 1)
	ind, err := indicator.New(func() {
		statusdialog.Ask(dialogDeps())
		select {
		case poke <- struct{}{}:
		default:
		}
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "zeitly indicator:", err)
		os.Exit(1)
	}
	defer ind.Close()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	tick := time.NewTicker(indicatorEvery)
	defer tick.Stop()
	var lastOK = time.Now()
	var lastReg time.Time
	for {
		r, err := status()
		if err == nil {
			lastOK = time.Now()
			if !r.Managed {
				return
			}
		} else if time.Since(lastOK) > indicatorGiveUp {
			return
		}
		ind.Show(indicator.ViewFor(r, err))
		if time.Since(lastReg) > indicatorRefresh {
			if ind.Register() == nil {
				lastReg = time.Now()
			}
		}
		select {
		case <-sig:
			return
		case <-poke:
		case <-tick.C:
		}
	}
}

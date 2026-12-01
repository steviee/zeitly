package main

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/steviee/zeitly/internal/agent/loop"
	"github.com/steviee/zeitly/internal/agent/reconcile"
	"github.com/steviee/zeitly/internal/agent/sock"
	"github.com/steviee/zeitly/internal/agent/state"
	"github.com/steviee/zeitly/internal/agent/syncclient"
	sysad "github.com/steviee/zeitly/internal/agent/sys"
	"github.com/steviee/zeitly/internal/protocol"
)

const (
	passwdPath = "/etc/passwd"
	unitName   = "zeitly-agent.service"
)

// execCmd führt Systembefehle für den Reconciler aus.
func execCmd(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, bytes.TrimSpace(out))
	}
	return nil
}

func hostEnv() reconcile.Env { return reconcile.Env{Root: "/", Exec: execCmd} }

func requireRoot() {
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "zeitly-agent: nur als root")
		os.Exit(1)
	}
}

func loadState() *state.State {
	st, err := state.Load(state.DefaultDir)
	if err != nil {
		log.Printf("zeitly: zustand nicht lesbar, beginne leer: %v", err)
		return state.New()
	}
	return st
}

// run ist der Dienst: ein Tick pro Minute, dazu der lokale Socket.
func run() {
	requireRoot()
	log.SetFlags(0)
	st := loadState()
	var client loop.Client
	if cfg, err := syncclient.LoadConfig(state.DefaultDir); err != nil {
		log.Printf("zeitly: kein server konfiguriert (%v), arbeite nur lokal", err)
	} else {
		client = syncclient.NewClient(cfg)
	}
	logind, err := sysad.NewLogind()
	if err != nil {
		log.Fatalf("zeitly: logind: %v", err)
	}
	host, _ := os.Hostname()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	l := &loop.Loop{
		Sessions:   logind,
		Link:       &sysad.NetLink{},
		Runner:     sysad.NewExecRunner(),
		Client:     client,
		Env:        hostEnv(),
		State:      st,
		Dir:        state.DefaultDir,
		CgroupRoot: "/sys/fs/cgroup",
		NameRoot:   "/",
		Passwd:     func() ([]loop.PasswdEntry, error) { return loop.ReadPasswd(passwdPath) },
		Version:    version,
		Hostname:   host,
		BinaryPath: reconcile.AgentBinary,
		Exit:       func() { os.Exit(0) }, // systemd startet die neue Binary
		Uninstall: func() {
			cleanupFiles()
			stopUnit()
			stop()
		},
	}

	srv := &sock.Server{Path: sock.DefaultPath, Handler: l}
	go func() {
		if err := srv.Serve(ctx, nil); err != nil && ctx.Err() == nil {
			log.Printf("zeitly: socket: %v", err)
		}
	}()

	l.Tick(time.Now())
	go func() {
		t := time.NewTicker(loop.QuickEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				l.QuickSync(time.Now())
			}
		}
	}()
	for {
		// Mitte der Minute: so trifft jeder Tick sicher eine eigene Minute.
		now := time.Now()
		next := now.Truncate(time.Minute).Add(time.Minute + 30*time.Second)
		if next.Sub(now) > time.Minute {
			next = next.Add(-time.Minute)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		l.Tick(time.Now())
		if l.Uninstalled() {
			return
		}
	}
}

// reconcileCmd wird vom pacman-Hook aufgerufen: läuft der Agent, prüft er
// sofort; sonst prüft dieser Prozess selbst.
func reconcileCmd() {
	requireRoot()
	var r sock.Response
	if err := sock.CallTimeoutPath(sock.DefaultPath, time.Minute, sock.Request{Op: "reconcile"}, &r); err == nil {
		return
	}
	st := loadState()
	var desired protocol.DesiredState
	if st.Desired != nil {
		desired = *st.Desired
	}
	status, applied := reconcile.Run(hostEnv(), reconcile.Parts(desired), st.AppliedParts)
	st.AppliedParts = applied
	for _, s := range status {
		if s.State == protocol.PartRepaired || s.State == protocol.PartError {
			fmt.Printf("zeitly: %s: %s %s\n", s.Part, s.State, s.Detail)
		}
	}
	if err := st.Save(state.DefaultDir); err != nil {
		fmt.Fprintln(os.Stderr, "zeitly: zustand speichern:", err)
	}
}

// uninstall nimmt alle Teile zurück, löscht zeitly und stoppt den Dienst.
func uninstall() {
	requireRoot()
	// Zuerst den Dienst anhalten, sonst stellt er den Sollzustand wieder her.
	_ = exec.Command("systemctl", "stop", unitName).Run()
	st := loadState()
	names := append([]string(nil), st.AppliedParts...)
	seen := map[string]bool{}
	for _, n := range names {
		seen[n] = true
	}
	for _, n := range reconcile.PartNames() {
		if !seen[n] {
			names = append(names, n)
		}
	}
	failed := false
	for _, s := range reconcile.RemoveAll(hostEnv(), names) {
		if s.State == protocol.PartError {
			failed = true
			fmt.Fprintf(os.Stderr, "zeitly: %s: %s\n", s.Part, s.Detail)
		}
	}
	if failed {
		os.Exit(1)
	}
	cleanupFiles()
	stopUnit()
	fmt.Println("zeitly entfernt")
}

func cleanupFiles() {
	// Statusanzeigen in laufenden Sitzungen beenden.
	_ = exec.Command("pkill", "-f", reconcile.AgentBinary+" indicator").Run()
	for _, p := range []string{"/usr/lib/zeitly", state.DefaultDir, "/run/zeitly"} {
		if err := os.RemoveAll(p); err != nil {
			log.Printf("zeitly: %s entfernen: %v", p, err)
		}
	}
}

func stopUnit() {
	_ = exec.Command("systemctl", "stop", "--no-block", unitName).Run()
	_ = exec.Command("systemctl", "reset-failed", unitName).Run()
}

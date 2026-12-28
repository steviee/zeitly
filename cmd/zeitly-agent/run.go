package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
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

// execCmd runs system commands for the reconciler.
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
		fmt.Fprintln(os.Stderr, "zeitly-agent: must run as root")
		os.Exit(1)
	}
}

func loadState() *state.State {
	st, err := state.Load(state.DefaultDir)
	if err != nil {
		log.Printf("zeitly: state not readable, starting empty: %v", err)
		return state.New()
	}
	return st
}

// bootTime reads when the PC started ("btime" in /proc/stat); zero if unknown.
func bootTime(path string) time.Time {
	b, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			if sec, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				return time.Unix(sec, 0)
			}
		}
	}
	return time.Time{}
}

// run is the service: one tick per minute, plus the local socket.
func run() {
	requireRoot()
	log.SetFlags(0)
	st := loadState()
	var client loop.Client
	if cfg, err := syncclient.LoadConfig(state.DefaultDir); err != nil {
		log.Printf("zeitly: no server configured (%v), working locally only", err)
	} else {
		client = syncclient.NewClient(cfg)
	}
	logind, err := sysad.NewLogind()
	if err != nil {
		log.Fatalf("zeitly: logind: %v", err)
	}
	host, _ := os.Hostname()
	runner := sysad.NewExecRunner()
	runner.Version = version

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	l := &loop.Loop{
		Sessions:        logind,
		Link:            &sysad.NetLink{},
		Runner:          runner,
		Idle:            sysad.GNOMEIdle{},
		Client:          client,
		Env:             hostEnv(),
		State:           st,
		Dir:             state.DefaultDir,
		CgroupRoot:      "/sys/fs/cgroup",
		NameRoot:        "/",
		LocaleRoot:      "/",
		Passwd:          func() ([]loop.PasswdEntry, error) { return loop.ReadPasswd(passwdPath) },
		Version:         version,
		Hostname:        host,
		BinaryPath:      reconcile.AgentBinary,
		LockNotifyDelay: 2 * time.Second,
		LockNotifyRetry: 3 * time.Second,
		BootTime:        bootTime("/proc/stat"),
		Exit:            func() { os.Exit(0) }, // systemd starts the new binary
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
		for !l.FirstSync(time.Now()) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(loop.FirstSyncEvery):
			}
		}
	}()
	if c, ok := client.(*syncclient.Client); ok {
		go push(ctx, c, l)
	}
	go func() {
		t := time.NewTicker(loop.QuickEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				l.Guard(time.Now())
				l.QuickSync(time.Now())
			}
		}
	}()
	for {
		// Middle of the minute: so every tick reliably hits a minute of its own.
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

// reconcileCmd is called by the pacman hook: if the agent runs, it checks
// right away; otherwise this process checks itself.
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
	status, applied := reconcile.Run(hostEnv(), reconcile.PartsFor(hostEnv(), desired), st.AppliedParts)
	st.AppliedParts = applied
	for _, s := range status {
		if s.State == protocol.PartRepaired || s.State == protocol.PartError {
			fmt.Printf("zeitly: %s: %s %s\n", s.Part, s.State, s.Detail)
		}
	}
	if err := st.Save(state.DefaultDir); err != nil {
		fmt.Fprintln(os.Stderr, "zeitly: saving state:", err)
	}
}

// uninstall takes back all parts, deletes zeitly and stops the service.
func uninstall() {
	requireRoot()
	// Stop the service first, or it restores the desired state.
	_ = exec.Command("systemctl", "stop", unitName).Run()
	if !removeParts() {
		os.Exit(1)
	}
	packaged := hostEnv().Packaged()
	cleanupFiles()
	stopUnit()
	if packaged {
		fmt.Println("zeitly settings removed; remove the package with: pacman -R zeitly-agent")
		return
	}
	fmt.Println("zeitly removed")
}

// removeParts takes back every part zeitly applied or knows, and reports
// whether all of them went.
func removeParts() bool {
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
	ok := true
	for _, s := range reconcile.RemoveAll(hostEnv(), names) {
		if s.State == protocol.PartError {
			ok = false
			fmt.Fprintf(os.Stderr, "zeitly: %s: %s\n", s.Part, s.Detail)
		}
	}
	return ok
}

// RemoveDir holds the copy of the agent that finishes a package removal.
const RemoveDir = "/run/zeitly-remove"

// finishRemove runs from a copy in RemoveDir shortly after pacman removed
// or replaced the package (see packaging/aur/zeitly/zeitly-agent.install):
// outside the transaction, so pacman's lock is free again. If the agent is
// still installed (replaced by zeitly-agent-bin, reinstalled), it only
// makes sure the service runs; otherwise it takes back everything, also
// when a part fails, because nothing would run it again.
func finishRemove() {
	requireRoot()
	defer os.RemoveAll(RemoveDir)
	if _, err := os.Stat(reconcile.AgentBinary); err == nil {
		if _, err := os.Stat(filepath.Join(state.DefaultDir, "config.json")); err == nil {
			_ = exec.Command("systemctl", "enable", "--now", unitName).Run()
		}
		fmt.Println("zeitly: the agent is still installed, nothing to remove")
		return
	}
	_ = exec.Command("systemctl", "stop", unitName).Run()
	ok := removeParts()
	cleanupFiles()
	stopUnit()
	if !ok {
		fmt.Fprintln(os.Stderr, "zeitly: removed, but some parts could not be taken back (see above)")
		os.Exit(1)
	}
	fmt.Println("zeitly removed")
}

func cleanupFiles() {
	// End status indicators in running sessions.
	_ = exec.Command("pkill", "-f", reconcile.AgentBinary+" indicator").Run()
	paths := []string{state.DefaultDir, "/run/zeitly"}
	if hostEnv().Packaged() {
		// pacman owns /usr/lib/zeitly and the unit; keep the service from
		// starting again until the package is removed or enrolled anew.
		_ = exec.Command("systemctl", "disable", unitName).Run()
	} else {
		paths = append(paths, "/usr/lib/zeitly")
	}
	for _, p := range paths {
		if err := os.RemoveAll(p); err != nil {
			log.Printf("zeitly: removing %s: %v", p, err)
		}
	}
}

func stopUnit() {
	_ = exec.Command("systemctl", "stop", "--no-block", unitName).Run()
	_ = exec.Command("systemctl", "reset-failed", unitName).Run()
}

// push holds the long poll on which the server announces news and syncs
// right away when it does, so a grant or a lock from the parents arrives in
// seconds instead of at the next minute. Errors back off up to a minute; a
// server without push (404) is asked again every ten minutes.
func push(ctx context.Context, c *syncclient.Client, l *loop.Loop) {
	gen := int64(-1) // the first answer only tells the current generation
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		wctx, cancel := context.WithTimeout(ctx, 80*time.Second)
		resp, err := c.Wait(wctx, gen)
		cancel()
		if err != nil {
			wait := backoff
			var apiErr *syncclient.APIError
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
				wait = 10 * time.Minute
			}
			backoff = min(backoff*2, time.Minute)
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			continue
		}
		backoff = 5 * time.Second
		if resp.Changed && gen != -1 {
			l.PushSync(time.Now())
		}
		gen = resp.Gen
	}
}

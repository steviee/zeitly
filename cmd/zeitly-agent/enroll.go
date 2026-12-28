package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/steviee/zeitly/internal/agent/loop"
	"github.com/steviee/zeitly/internal/agent/reconcile"
	"github.com/steviee/zeitly/internal/agent/state"
	"github.com/steviee/zeitly/internal/agent/syncclient"
	"github.com/steviee/zeitly/internal/protocol"
)

const enrollUsage = "usage: zeitly-agent enroll <server-url> <code> <cert-sha256> [--force]\n" +
	"The parent app shows this command under Computers -> Add computer."

// enroll connects the agent to the server with a one-time code from the
// parent app, writes the configuration and starts the service. It is run by
// hand after installing the package (packages spec) or by the server's
// install script (one-command spec). A PC that is already connected to this
// server stays the same device there and keeps its state.
func enroll(args []string) {
	force := false
	var pos []string
	for _, a := range args {
		if a == "--force" {
			force = true
			continue
		}
		pos = append(pos, a)
	}
	if len(pos) != 3 {
		fmt.Fprintln(os.Stderr, enrollUsage)
		os.Exit(2)
	}
	requireRoot()
	serverURL, code, fp := pos[0], pos[1], pos[2]
	env := hostEnv()
	cfg := syncclient.Config{ServerURL: serverURL, CertSHA256: fp}
	replacing := false
	if _, err := os.Stat(filepath.Join(state.DefaultDir, "config.json")); err == nil {
		if !force {
			fail("this PC is already connected to a zeitly server (maybe set up over SSH before).\n" +
				"To connect it to this server instead, run the same command with --force at the end.")
		}
		replacing = true
		// The token is the proof that this PC is the known one. It only
		// goes to the server it came from.
		if old, err := syncclient.LoadConfig(state.DefaultDir); err == nil && strings.EqualFold(old.CertSHA256, fp) {
			cfg.Token = old.Token
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		fail(err.Error())
	}

	var accounts []protocol.Account
	if entries, err := loop.ReadPasswd(passwdPath); err == nil {
		for _, e := range entries {
			accounts = append(accounts, e.Account)
		}
	}
	host, _ := os.Hostname()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := syncclient.NewClient(cfg).Enroll(ctx, protocol.EnrollRequest{
		Code: code, Hostname: host, AgentVersion: version, Packaged: env.Packaged(), Accounts: accounts,
	})
	if err != nil {
		if replacing {
			// The PC stays connected as before (the install script may
			// have just replaced a package, which stopped the service).
			_ = startService(env)
		}
		fail("connecting to the server failed: " + err.Error())
	}
	cfg.Token = resp.Token
	if err := syncclient.SaveConfig(state.DefaultDir, cfg); err != nil {
		fail("saving the configuration failed: " + err.Error())
	}
	if !resp.Kept {
		// A fresh start: the state of an earlier server must not carry over.
		// Its parts go too (e.g. automatic updates the new server may not
		// want); the first sync with the new server applies what it wants.
		_ = exec.Command("systemctl", "stop", unitName).Run()
		if replacing {
			_ = removeParts()
		}
		_ = os.Remove(filepath.Join(state.DefaultDir, "state.json"))
	}
	if err := startService(env); err != nil {
		fail(err.Error())
	}
	if resp.Kept {
		fmt.Printf("zeitly: %s is connected again; accounts and history are unchanged.\n", host)
		return
	}
	fmt.Printf("zeitly: %s is connected. Assign its accounts to your kids in the app.\n", host)
}

// startService enables the service and (re)starts it with the binary and
// configuration in place.
func startService(env reconcile.Env) error {
	if err := reconcile.InstallUnit(env); err != nil {
		return fmt.Errorf("enabling the service: %w", err)
	}
	return env.Exec("systemctl", "restart", unitName)
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "zeitly-agent:", msg)
	os.Exit(1)
}

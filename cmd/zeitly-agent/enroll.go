package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/steviee/zeitly/internal/agent/loop"
	"github.com/steviee/zeitly/internal/agent/state"
	"github.com/steviee/zeitly/internal/agent/syncclient"
	"github.com/steviee/zeitly/internal/protocol"
)

const enrollUsage = "usage: zeitly-agent enroll <server-url> <code> <cert-sha256> [--force]\n" +
	"The parent app shows this command under Computers -> Add computer -> Installed from a package."

// enroll connects an agent installed from a package to the server with a
// one-time code from the parent app (packages spec), writes the
// configuration and starts the service.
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
	replacing := false
	if _, err := os.Stat(filepath.Join(state.DefaultDir, "config.json")); err == nil {
		if !force {
			fail("this PC is already connected to a zeitly server (maybe set up over SSH before).\n" +
				"To connect it to this server instead, run the same command with --force at the end.")
		}
		replacing = true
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
	cfg := syncclient.Config{ServerURL: serverURL, CertSHA256: fp}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := syncclient.NewClient(cfg).Enroll(ctx, protocol.EnrollRequest{
		Code: code, Hostname: host, AgentVersion: version, Accounts: accounts,
	})
	if err != nil {
		fail("connecting to the server failed: " + err.Error())
	}
	cfg.Token = resp.Token
	if err := syncclient.SaveConfig(state.DefaultDir, cfg); err != nil {
		fail("saving the configuration failed: " + err.Error())
	}
	// A fresh start: the state of an earlier server must not carry over.
	// Its parts go too (e.g. automatic updates the new server may not
	// want); the first sync with the new server applies what it wants.
	_ = exec.Command("systemctl", "stop", unitName).Run()
	if replacing {
		_ = removeParts()
	}
	_ = os.Remove(filepath.Join(state.DefaultDir, "state.json"))
	if out, err := exec.Command("systemctl", "enable", unitName).CombinedOutput(); err != nil {
		fail(fmt.Sprintf("systemctl enable: %v: %s", err, out))
	}
	if out, err := exec.Command("systemctl", "restart", unitName).CombinedOutput(); err != nil {
		fail(fmt.Sprintf("systemctl restart: %v: %s", err, out))
	}
	fmt.Printf("zeitly: %s is connected. Assign its accounts to your kids in the app.\n", host)
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "zeitly-agent:", msg)
	os.Exit(1)
}

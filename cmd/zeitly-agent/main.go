// Command zeitly-agent measures and limits screen time on one machine.
//
// Subcommands: run | pam-check | status-dialog [--request] | indicator | reconcile |
// enroll <server-url> <code> <cert-sha256> | uninstall | --version
package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"github.com/steviee/zeitly/internal/agent/locale"
	"github.com/steviee/zeitly/internal/agent/reconcile"
	"github.com/steviee/zeitly/internal/agent/state"
	"github.com/steviee/zeitly/internal/i18n"
)

var version = "dev"

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "--version", "version":
		fmt.Println(version)
	case "pam-check":
		os.Exit(pamCheck())
	case "status-dialog":
		statusDialog(os.Args[2:])
	case "indicator":
		runIndicator()
	case "run":
		run()
	case "reconcile":
		reconcileCmd()
	case "uninstall":
		uninstall()
	case "enroll":
		enroll(os.Args[2:])
	case "finish-remove": // only from the package's pre_remove
		finishRemove()
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: zeitly-agent run | pam-check | status-dialog [--request] | indicator | reconcile | enroll <server-url> <code> <cert-sha256> | uninstall | --version")
	os.Exit(2)
}

// pamCheck is called by pam_exec (account phase) with PAM_USER set. On a
// denial it writes the text, in the language of PAM_USER, to
// reconcile.PamMessageFile; the next module in the same PAM stack run,
// pam_nologin, sends it as an error message and denies. Every error allows
// the login.
//
// The message file is shared by all logins because pam_nologin only takes
// a fixed path. Two things keep one login from seeing or undoing another's
// decision:
//   - the file is replaced atomically right before pam_nologin reads it, in
//     the same PAM stack run, so the reader always sees one whole message;
//   - an allowed login never deletes a fresh message (see
//     removeStalePamMessage): otherwise a denied login on another seat
//     could find the file gone between pam-check and pam_nologin and be let
//     in. Allowed logins skip pam_nologin, so a leftover file is harmless.
//
// What remains: two denied logins of different accounts in the same few
// milliseconds may show each other's text. Both are still denied.
func pamCheck() (code int) {
	defer func() {
		if recover() != nil {
			code = 0
		}
		if code == 0 {
			removeStalePamMessage(reconcile.PamMessageFile, time.Now())
		}
	}()
	name := os.Getenv("PAM_USER")
	lang := func(u string) i18n.Lang { return locale.ForUser("/", u) }
	code, msg := state.PamCheck(state.PamCheckDeps{
		User: name,
		LookupUID: func(name string) (int, error) {
			u, err := user.Lookup(name)
			if err != nil {
				return 0, err
			}
			return strconv.Atoi(u.Uid)
		},
		Ask:  askAgent,
		Lang: lang,
		Dir:  state.DefaultDir,
		Now:  time.Now(),
	})
	if code != 0 {
		if msg == "" {
			msg = lang(name).T("agent.pam.generic")
		}
		if err := writePamMessage(reconcile.PamMessageFile, msg); err != nil {
			fmt.Fprintln(os.Stderr, "zeitly:", err)
			return 0 // without a message file pam_nologin would let it through; stay consistent
		}
	}
	return code
}

// pamMessageMaxAge is how old the message file must be before an allowed
// login removes it. A denied login reads it within milliseconds.
const pamMessageMaxAge = 30 * time.Second

// removeStalePamMessage deletes the message file if it is older than
// pamMessageMaxAge, so no stale denial lingers if PAM ever reaches
// pam_nologin without pam-check (for example a missing binary).
func removeStalePamMessage(path string, now time.Time) {
	fi, err := os.Stat(path)
	if err != nil || now.Sub(fi.ModTime()) < pamMessageMaxAge {
		return
	}
	_ = os.Remove(path)
}

// writePamMessage stores the denial text atomically (readable for
// pam_nologin).
func writePamMessage(path, msg string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pam-message-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(msg + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// askAgent asks the running agent via the local socket. If it does not
// answer, the saved state decides.
var askAgent func(user string) (bool, string, error)

// pamSocketTimeout limits how long the PAM check waits for the agent.
const pamSocketTimeout = time.Second

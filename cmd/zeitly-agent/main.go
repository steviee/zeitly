// Command zeitly-agent misst und begrenzt die Bildschirmzeit auf einem Rechner.
//
// Subcommands: run | pam-check | status-dialog | reconcile | uninstall | --version
package main

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"github.com/steviee/zeitly/internal/agent/reconcile"
	"github.com/steviee/zeitly/internal/agent/state"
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
		statusDialog()
	case "indicator":
		runIndicator()
	case "run":
		run()
	case "reconcile":
		reconcileCmd()
	case "uninstall":
		uninstall()
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "Aufruf: zeitly-agent run | pam-check | status-dialog | indicator | reconcile | uninstall | --version")
	os.Exit(2)
}

// pamCheck wird von pam_exec aufgerufen (account-Phase). Bei einer
// Ablehnung schreibt es den Text nach reconcile.PamMessageFile; pam_nologin
// zeigt ihn dann als Fehlermeldung an und lehnt ab. Jeder Fehler lässt die
// Anmeldung zu.
func pamCheck() (code int) {
	defer func() {
		if recover() != nil {
			code = 0
		}
		if code == 0 {
			_ = os.Remove(reconcile.PamMessageFile)
		}
	}()
	code, msg := state.PamCheck(state.PamCheckDeps{
		User: os.Getenv("PAM_USER"),
		LookupUID: func(name string) (int, error) {
			u, err := user.Lookup(name)
			if err != nil {
				return 0, err
			}
			return strconv.Atoi(u.Uid)
		},
		Ask: askAgent,
		Dir: state.DefaultDir,
		Now: time.Now(),
	})
	if code != 0 {
		if msg == "" {
			msg = "Anmeldung von zeitly gesperrt."
		}
		if err := writePamMessage(msg); err != nil {
			fmt.Fprintln(os.Stderr, "zeitly:", err)
			return 0 // ohne Meldungsdatei würde pam_nologin durchlassen; konsistent bleiben
		}
	}
	return code
}

// writePamMessage legt den Ablehnungstext atomar ab (lesbar für pam_nologin).
func writePamMessage(msg string) error {
	dir := filepath.Dir(reconcile.PamMessageFile)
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
	return os.Rename(f.Name(), reconcile.PamMessageFile)
}

// askAgent fragt den laufenden Agenten über den lokalen Socket. Antwortet
// er nicht, entscheidet der gespeicherte Zustand.
var askAgent func(user string) (bool, string, error)

// pamSocketTimeout begrenzt die Wartezeit des PAM-Checks auf den Agenten.
const pamSocketTimeout = time.Second

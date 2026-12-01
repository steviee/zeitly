// Command zeitly-agent misst und begrenzt die Bildschirmzeit auf einem Rechner.
//
// Subcommands: run | pam-check | status-dialog | reconcile | uninstall | --version
package main

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
	"time"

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
	fmt.Fprintln(os.Stderr, "Aufruf: zeitly-agent run | pam-check | status-dialog | reconcile | uninstall | --version")
	os.Exit(2)
}

// pamCheck wird von pam_exec aufgerufen (account-Phase). stdout erscheint
// als Meldung im Anmeldebildschirm. Jeder Fehler lässt die Anmeldung zu.
func pamCheck() (code int) {
	defer func() {
		if recover() != nil {
			code = 0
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
	if msg != "" {
		fmt.Println(msg)
	}
	return code
}

// askAgent fragt den laufenden Agenten über den lokalen Socket. Antwortet
// er nicht, entscheidet der gespeicherte Zustand.
var askAgent func(user string) (bool, string, error)

// pamSocketTimeout begrenzt die Wartezeit des PAM-Checks auf den Agenten.
const pamSocketTimeout = time.Second

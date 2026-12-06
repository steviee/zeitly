// Package window is the status window (status-window spec): a GJS script
// with GTK 4 and libadwaita, embedded in the agent and installed by the
// desired state. The agent stays a static Go binary; where GJS, GTK 4 or
// libadwaita are missing, the callers fall back to the zenity dialogs.
package window

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"os/exec"

	"github.com/steviee/zeitly/internal/i18n"
)

// Script is the window's source, installed at Path.
//
//go:embed status-window.js
var Script string

// Path is where the desired state puts the script on the client.
const Path = "/usr/lib/zeitly/status-window.js"

// ExitMissing is the script's exit code when GTK 4 or libadwaita is missing.
const ExitMissing = 3

// Interpreter runs the script.
const Interpreter = "gjs"

// Available reports whether the window can be started here: the script is
// installed and GJS is on the PATH. GTK 4 and libadwaita are only known
// once the script runs (ExitMissing).
func Available() bool {
	if _, err := os.Stat(Path); err != nil {
		return false
	}
	_, err := exec.LookPath(Interpreter)
	return err == nil
}

// Texts returns the catalog the script needs, as JSON for ZEITLY_TEXTS.
func Texts(l i18n.Lang) string {
	b, _ := json.Marshal(l.Catalog("agent."))
	return string(b)
}

// Command returns the command that shows the window in language l; with
// request the request section gets the focus.
func Command(l i18n.Lang, request bool) *exec.Cmd {
	args := []string{"-m", Path}
	if request {
		args = append(args, "--request")
	}
	cmd := exec.Command(Interpreter, args...)
	cmd.Env = append(os.Environ(), "ZEITLY_TEXTS="+Texts(l))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd
}

// Run shows the window and waits until it is closed. It returns false if
// the window is not available here and the caller should fall back to
// zenity.
func Run(l i18n.Lang, request bool) bool {
	if !Available() {
		return false
	}
	err := Command(l, request).Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == ExitMissing {
		return false
	}
	return err == nil || errors.As(err, &ee) // a crash is not a reason to show zenity on top
}

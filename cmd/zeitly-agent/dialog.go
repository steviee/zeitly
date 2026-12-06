package main

import (
	"errors"
	"os/exec"
	"time"

	"github.com/steviee/zeitly/internal/agent/sock"
	"github.com/steviee/zeitly/internal/agent/statusdialog"
	"github.com/steviee/zeitly/internal/agent/sys"
	"github.com/steviee/zeitly/internal/agent/window"
	"github.com/steviee/zeitly/internal/i18n"
)

func init() {
	askAgent = func(user string) (bool, string, error) {
		var r sock.Response
		if err := sock.CallTimeoutPath(sock.DefaultPath, pamSocketTimeout, sock.Request{Op: "pamcheck", User: user}, &r); err != nil {
			return false, "", err
		}
		return r.Allow, r.Message, nil
	}
}

func zenity(args ...string) (string, int) {
	out, err := exec.Command("zenity", args...).Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return string(out), ee.ExitCode()
	}
	if err != nil {
		return "", -1
	}
	return string(out), 0
}

// dialogDeps wires the status dialog to the socket and zenity. It runs in
// the account's session; the account's language comes from the agent's
// status answer, the session environment is only the fallback.
func dialogDeps() statusdialog.Deps {
	return statusdialog.Deps{
		Call: func(req sock.Request, resp *sock.Response) error { return sock.Call(sock.DefaultPath, req, resp) },
		Question: func(text, ok, cancel string) bool {
			_, code := zenity("--question", "--title=zeitly", "--text="+text, "--ok-label="+ok, "--cancel-label="+cancel)
			return code == 0
		},
		Dialog: func(lang i18n.Lang) (int, string, bool) {
			a := sys.RequestDialogArgs(lang)
			out, code := zenity(a[1:]...)
			return sys.ParseZenity(out, code)
		},
		Info:  func(t string) { zenity("--info", "--title=zeitly", "--text="+t) },
		Error: func(t string) { zenity("--error", "--title=zeitly", "--text="+t) },
		Lang:  i18n.FromEnv(),
	}
}

// statusDialog shows the status window, or the zenity dialogs where the
// window is not available. "--request" opens it at the request (from the
// indicator and the notifications).
func statusDialog(args []string) {
	request := len(args) > 0 && args[0] == "--request"
	d := dialogDeps()
	lang := d.Lang
	var st sock.Response
	if err := sock.CallTimeoutPath(sock.DefaultPath, 5*time.Second, sock.Request{Op: "status"}, &st); err == nil {
		lang = statusdialog.LangOf(st, lang)
	}
	if window.Run(lang, request) {
		return
	}
	if request {
		statusdialog.Ask(d, lang)
		return
	}
	statusdialog.Run(d)
}

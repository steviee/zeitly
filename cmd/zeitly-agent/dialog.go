package main

import (
	"errors"
	"os/exec"

	"github.com/steviee/zeitly/internal/agent/sock"
	"github.com/steviee/zeitly/internal/agent/statusdialog"
	"github.com/steviee/zeitly/internal/agent/sys"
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

func dialogDeps() statusdialog.Deps {
	return statusdialog.Deps{
		Call: func(req sock.Request, resp *sock.Response) error { return sock.Call(sock.DefaultPath, req, resp) },
		Question: func(text, ok, cancel string) bool {
			_, code := zenity("--question", "--title=zeitly", "--text="+text, "--ok-label="+ok, "--cancel-label="+cancel)
			return code == 0
		},
		Dialog: func() (int, string, bool) {
			a := sys.RequestDialogArgs()
			out, code := zenity(a[1:]...)
			return sys.ParseZenity(out, code)
		},
		Info:  func(t string) { zenity("--info", "--title=zeitly", "--text="+t) },
		Error: func(t string) { zenity("--error", "--title=zeitly", "--text="+t) },
	}
}

func statusDialog() { statusdialog.Run(dialogDeps()) }

package sys

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"os/user"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/steviee/zeitly/internal/agent/window"
	"github.com/steviee/zeitly/internal/enforce"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
)

// RequestAction is the name of the "Ask for more time" action in notify-send.
const RequestAction = "request"

// Allowed minutes for a request (spec 6.5).
// RequestChoices are the minutes a request may ask for.
var RequestChoices = []int{15, 30, 60}

// ExecRunner runs helper processes as the account via runuser.
type ExecRunner struct {
	// NotifyTimeout limits how long to wait for a click.
	NotifyTimeout time.Duration
	// DialogTimeout limits how long the request dialog is shown.
	DialogTimeout time.Duration
	// Version is the agent's version. The indicator unit carries it in its
	// description; a unit from another version is restarted, so a
	// self-update reaches the indicator too.
	Version string

	mu       sync.Mutex
	shown    map[int]*shownNote   // per account the last notification shown
	messages map[int64]*shownNote // per message its notification
}

// shownNote is a notification on screen. A new notification for the same
// account replaces it (same ID) instead of queueing behind it: critical
// notifications stay in GNOME until clicked away.
type shownNote struct {
	id     uint32
	cancel context.CancelFunc // ends the waiting notify-send
}

// NewExecRunner returns a runner with default timeouts.
func NewExecRunner() *ExecRunner {
	return &ExecRunner{NotifyTimeout: 30 * time.Minute, DialogTimeout: 10 * time.Minute}
}

func (r *ExecRunner) Notify(uid int, a enforce.Action) (bool, error) {
	name, env, err := sessionContext(uid)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.NotifyTimeout)
	defer cancel()
	note := &shownNote{cancel: cancel}

	r.mu.Lock()
	if r.shown == nil {
		r.shown = map[int]*shownNote{}
	}
	var replace uint32
	if prev := r.shown[uid]; prev != nil {
		replace = prev.id
		prev.cancel() // otherwise the old notify-send keeps waiting for a click
	}
	r.shown[uid] = note
	r.mu.Unlock()

	action, err := runNotify(ctx, buildNotify(name, env, a, replace), func(id uint32) {
		r.mu.Lock()
		note.id = id
		r.mu.Unlock()
	})
	if err != nil {
		return false, err
	}
	return a.RequestButton && action == RequestAction, nil
}

// runNotify runs a notify-send call (with -p) and returns the chosen
// action, if any. setID receives the notification's ID as soon as it is
// known.
func runNotify(ctx context.Context, argv []string, setID func(uint32)) (string, error) {
	cmd := exec.CommandContext(ctx, "runuser")
	cmd.Args = argv
	// runuser starts notify-send as a child. On replace the whole process
	// group must end, or the output stays open and Wait hangs.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	// First line: the notification ID (-p), then the chosen action, if any.
	sc := bufio.NewScanner(stdout)
	action := ""
	for line := 0; sc.Scan(); line++ {
		t := strings.TrimSpace(sc.Text())
		if line == 0 {
			if id, err := strconv.ParseUint(t, 10, 32); err == nil {
				setID(uint32(id))
			}
			continue
		}
		action = t
	}
	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		return "", err
	}
	return action, nil
}

// ReadAction is the name of the "Read" action of a message.
const ReadAction = "read"

// MessageSound is the freedesktop sound theme name played with a message.
const MessageSound = "message-new-instant"

// ShowMessage shows a message from the parents in a notification of its
// own, so warnings never replace it. With m.AckRequired it carries a
// "Read" button and the call waits until the notification closes (at most
// NotifyTimeout); read reports the click. A message shown again replaces
// its earlier notification.
func (r *ExecRunner) ShowMessage(uid int, lang i18n.Lang, m protocol.Message, sound bool) (bool, error) {
	name, env, err := sessionContext(uid)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.NotifyTimeout)
	defer cancel()
	note := &shownNote{cancel: cancel}
	r.mu.Lock()
	if r.messages == nil {
		r.messages = map[int64]*shownNote{}
	}
	var replace uint32
	if prev := r.messages[m.ID]; prev != nil {
		replace = prev.id
		prev.cancel()
	}
	note.id = replace
	r.messages[m.ID] = note
	r.mu.Unlock()
	action, err := runNotify(ctx, buildMessage(name, env, lang, m, sound, replace), func(id uint32) {
		r.mu.Lock()
		note.id = id
		r.mu.Unlock()
	})
	return err == nil && m.AckRequired && action == ReadAction, err
}

// CloseMessage takes a message's notification off the screen (read on
// another PC, withdrawn or expired).
func (r *ExecRunner) CloseMessage(uid int, id int64) error {
	r.mu.Lock()
	note := r.messages[id]
	delete(r.messages, id)
	r.mu.Unlock()
	if note == nil {
		return nil
	}
	note.cancel()
	if note.id == 0 {
		return nil
	}
	name, env, err := sessionContext(uid)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, _, err = run(ctx, buildCloseNotification(name, env, note.id))
	return err
}

func buildMessage(name string, env []string, lang i18n.Lang, m protocol.Message, sound bool, replaceID uint32) []string {
	title := lang.T("agent.message.title_parents")
	if m.SentBy != "" {
		title = lang.T("agent.message.title", m.SentBy)
	}
	cmd := []string{"notify-send", "-u", "critical", "-a", NotifyAppName(lang), "-i", "mail-unread-symbolic", "-p"}
	if replaceID != 0 {
		cmd = append(cmd, "-r", strconv.FormatUint(uint64(replaceID), 10))
	}
	if sound {
		cmd = append(cmd, "--hint=string:sound-name:"+MessageSound)
	} else {
		cmd = append(cmd, "--hint=boolean:suppress-sound:true")
	}
	if m.AckRequired {
		cmd = append(cmd, "-A", ReadAction+"="+lang.T("agent.message.read"))
	}
	// "--" keeps a text starting with "-" from being read as an option.
	cmd = append(cmd, "--", title, m.Text)
	return asUser(name, env, cmd...)
}

func buildCloseNotification(name string, env []string, id uint32) []string {
	return asUser(name, env, "gdbus", "call", "--session", "--dest", "org.freedesktop.Notifications",
		"--object-path", "/org/freedesktop/Notifications", "--method", "org.freedesktop.Notifications.CloseNotification",
		strconv.FormatUint(uint64(id), 10))
}

func (r *ExecRunner) Info(uid int, lang i18n.Lang, title, body string) error {
	_, err := r.Notify(uid, enforce.Action{Kind: enforce.Notify, UID: uid, Title: title, Body: body, Lang: lang})
	return err
}

func (r *ExecRunner) RequestDialog(uid int, lang i18n.Lang) (int, string, bool, error) {
	name, env, err := sessionContext(uid)
	if err != nil {
		return 0, "", false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.DialogTimeout)
	defer cancel()
	out, code, err := run(ctx, buildRequestDialog(name, env, lang))
	if err != nil && code < 0 {
		return 0, "", false, err
	}
	m, reason, ok := parseZenity(out, code)
	return m, reason, ok, nil
}

// run runs argv and returns stdout and the exit code (-1 if the process did
// not run).
func run(ctx context.Context, argv []string) (string, int, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return stdout.String(), ee.ExitCode(), err
	}
	if err != nil {
		return "", -1, err
	}
	return stdout.String(), 0, nil
}

// sessionContext returns the user name and environment for processes in the
// account's graphical session.
func sessionContext(uid int) (string, []string, error) {
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return "", nil, fmt.Errorf("account %d: %w", uid, err)
	}
	env := baseEnv(uid)
	// GNOME imports the graphical variables (WAYLAND_DISPLAY, DISPLAY,
	// XAUTHORITY) into the systemd user manager; zenity needs them.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	argv := append([]string{"runuser", "-u", u.Username, "--", "env"}, env...)
	argv = append(argv, "systemctl", "--user", "show-environment")
	if out, _, err := run(ctx, argv); err == nil {
		env = append(env, parseShowEnvironment(out)...)
	}
	return u.Username, env, nil
}

func baseEnv(uid int) []string {
	return []string{
		fmt.Sprintf("DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/%d/bus", uid),
		fmt.Sprintf("XDG_RUNTIME_DIR=/run/user/%d", uid),
	}
}

// Only these variables are taken over from the user environment.
var importedEnv = map[string]bool{
	"WAYLAND_DISPLAY": true, "DISPLAY": true, "XAUTHORITY": true, "LANG": true,
}

func parseShowEnvironment(out string) []string {
	var env []string
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || !importedEnv[k] || strings.ContainsAny(v, "$`\\'\"") {
			continue
		}
		env = append(env, k+"="+v)
	}
	return env
}

func asUser(name string, env []string, cmd ...string) []string {
	argv := append([]string{"runuser", "-u", name, "--", "env"}, env...)
	return append(argv, cmd...)
}

// NotifyAppName is the sender name of the notifications (catalog key
// agent.notify.app). In no language may it match a .desktop file name:
// with "zeitly", GNOME 51 assigns the notification to the status launcher
// zeitly.desktop and silently drops it, because the sender (a process of
// the agent service) does not belong to that app. Verified on a test
// machine with a screen recording.
func NotifyAppName(lang i18n.Lang) string { return lang.T("agent.notify.app") }

func buildNotify(name string, env []string, a enforce.Action, replaceID uint32) []string {
	cmd := []string{"notify-send", "-u", "critical", "-a", NotifyAppName(a.Lang), "-p"}
	if replaceID != 0 {
		cmd = append(cmd, "-r", strconv.FormatUint(uint64(replaceID), 10))
	}
	if a.RequestButton {
		cmd = append(cmd, "-A", RequestAction+"="+a.Lang.T("agent.notify.request_button"))
	}
	cmd = append(cmd, a.Title, a.Body)
	return asUser(name, env, cmd...)
}

func buildRequestDialog(name string, env []string, lang i18n.Lang) []string {
	choices := make([]string, len(RequestChoices))
	for i, c := range RequestChoices {
		choices[i] = strconv.Itoa(c)
	}
	return asUser(name, env, "zenity", "--forms",
		"--title="+lang.T("agent.dialog.title"),
		"--text="+lang.T("agent.dialog.text"),
		"--add-combo="+lang.T("agent.dialog.minutes"),
		"--combo-values="+strings.Join(choices, "|"),
		"--add-entry="+lang.T("agent.dialog.reason"))
}

// parseZenity parses the output of zenity --forms ("30|reason").
func parseZenity(out string, exitCode int) (minutes int, reason string, ok bool) {
	if exitCode != 0 {
		return 0, "", false
	}
	first, rest, _ := strings.Cut(strings.TrimRight(out, "\r\n"), "|")
	m, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil {
		return 0, "", false
	}
	for _, c := range RequestChoices {
		if m == c {
			return m, strings.TrimSpace(rest), true
		}
	}
	return 0, "", false
}

// RequestDialogArgs returns the zenity call of the request dialog for
// processes that already run in the account's session.
func RequestDialogArgs(lang i18n.Lang) []string {
	return buildRequestDialog("", nil, lang)[5:]
}

// ParseZenity parses the output of the request dialog.
func ParseZenity(out string, exitCode int) (minutes int, reason string, ok bool) {
	return parseZenity(out, exitCode)
}

// IndicatorExtension is the GNOME extension that shows StatusNotifierItems
// in the top bar (package gnome-shell-extension-appindicator).
const IndicatorExtension = "appindicatorsupport@rgcjonas.gmail.com"

// IndicatorUnit is the user service the status indicator runs in.
const IndicatorUnit = "zeitly-indicator.service"

// EnsureIndicator makes sure that in an account's session the AppIndicator
// extension is enabled and the status indicator runs. If a child turns the
// extension off, zeitly turns it back on (more-time spec E5).
func (r *ExecRunner) EnsureIndicator(uid int, binary string) error {
	name, env, err := sessionContext(uid)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	gs := func(args ...string) (string, error) {
		out, _, err := run(ctx, asUser(name, env, append([]string{"gsettings"}, args...)...))
		return strings.TrimSpace(out), err
	}
	cur, err := gs("get", "org.gnome.shell", "enabled-extensions")
	if err != nil {
		return fmt.Errorf("gsettings: %w", err)
	}
	if exts, changed := addStrv(parseStrv(cur), IndicatorExtension); changed {
		if _, err := gs("set", "org.gnome.shell", "enabled-extensions", formatStrv(exts)); err != nil {
			return fmt.Errorf("enabling extension: %w", err)
		}
	}
	if v, err := gs("get", "org.gnome.shell", "disable-user-extensions"); err == nil && v == "true" {
		if _, err := gs("set", "org.gnome.shell", "disable-user-extensions", "false"); err != nil {
			return err
		}
	}
	machine := "--machine=" + name + "@"
	desc := IndicatorDescription(r.Version)
	if _, code, _ := run(ctx, []string{"systemctl", "--user", machine, "is-active", "--quiet", IndicatorUnit}); code == 0 {
		out, _, err := run(ctx, []string{"systemctl", "--user", machine, "show", "--property=Description", "--value", IndicatorUnit})
		if err != nil || strings.TrimSpace(out) == desc {
			return nil
		}
		// Started by another agent version: replace it.
		_, _, _ = run(ctx, []string{"systemctl", "--user", machine, "stop", IndicatorUnit})
	}
	_, _, err = run(ctx, []string{"systemd-run", "--user", machine, "--unit=" + IndicatorUnit, "--collect", "--quiet",
		"--description=" + desc, "-p", "Restart=on-failure", "-p", "RestartSec=10", binary, "indicator"})
	if err != nil {
		return fmt.Errorf("starting status indicator: %w", err)
	}
	return nil
}

// OpenWindow starts "zeitly-agent status-dialog" as a transient user
// service, so the window lives in the session and not in the agent's
// service (an agent restart does not close it).
func (r *ExecRunner) OpenWindow(uid int, binary string, request bool) (bool, error) {
	if !window.Available() {
		return false, nil
	}
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	argv := []string{"systemd-run", "--user", "--machine=" + u.Username + "@", "--collect", "--quiet",
		"--description=zeitly status window", binary, "status-dialog"}
	if request {
		argv = append(argv, "--request")
	}
	if _, _, err := run(ctx, argv); err != nil {
		return false, fmt.Errorf("starting status window: %w", err)
	}
	return true, nil
}

// IndicatorDescription is the description of the indicator unit for an
// agent version.
func IndicatorDescription(version string) string {
	if version == "" {
		return "zeitly status indicator"
	}
	return "zeitly status indicator " + version
}

// parseStrv reads a GVariant string list such as "['a', 'b']" or "@as []".
func parseStrv(s string) []string {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "@as"))
	s = strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")
	var out []string
	for _, f := range strings.Split(s, ",") {
		f = strings.Trim(strings.TrimSpace(f), `'"`)
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func addStrv(list []string, v string) ([]string, bool) {
	for _, x := range list {
		if x == v {
			return list, false
		}
	}
	return append(list, v), true
}

func formatStrv(list []string) string {
	q := make([]string, len(list))
	for i, v := range list {
		q[i] = "'" + strings.ReplaceAll(v, "'", "") + "'"
	}
	return "[" + strings.Join(q, ", ") + "]"
}

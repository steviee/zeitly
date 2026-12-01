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

	"github.com/steviee/zeitly/internal/enforce"
)

// RequestAction ist der Name der Aktion „Mehr Zeit anfragen“ in notify-send.
const RequestAction = "request"

// Erlaubte Minuten für eine Anfrage (Spec 6.5).
var requestChoices = []int{15, 30, 60}

// ExecRunner führt Hilfsprozesse per runuser als das Konto aus.
type ExecRunner struct {
	// NotifyTimeout begrenzt, wie lange auf einen Klick gewartet wird.
	NotifyTimeout time.Duration
	// DialogTimeout begrenzt die Anzeige des Anfrage-Dialogs.
	DialogTimeout time.Duration

	mu    sync.Mutex
	shown map[int]*shownNote // pro Konto die zuletzt gezeigte Meldung
}

// shownNote ist eine angezeigte Meldung. Eine neue Meldung für dasselbe
// Konto ersetzt sie (gleiche ID), statt sich dahinter einzureihen:
// kritische Meldungen bleiben in GNOME stehen, bis man sie wegklickt.
type shownNote struct {
	id     uint32
	cancel context.CancelFunc // beendet das wartende notify-send
}

// NewExecRunner liefert einen Runner mit Standard-Timeouts.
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
		prev.cancel() // altes notify-send wartet sonst weiter auf einen Klick
	}
	r.shown[uid] = note
	r.mu.Unlock()

	cmd := exec.CommandContext(ctx, "runuser")
	argv := buildNotify(name, env, a, replace)
	cmd.Args = argv
	// runuser startet notify-send als Kind. Beim Ersetzen muss die ganze
	// Prozessgruppe enden, sonst bleibt die Ausgabe offen und Wait hängt.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false, err
	}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	// Erste Zeile: ID der Meldung (-p), danach ggf. die gewählte Aktion.
	sc := bufio.NewScanner(stdout)
	action := ""
	for line := 0; sc.Scan(); line++ {
		t := strings.TrimSpace(sc.Text())
		if line == 0 {
			if id, err := strconv.ParseUint(t, 10, 32); err == nil {
				r.mu.Lock()
				note.id = uint32(id)
				r.mu.Unlock()
			}
			continue
		}
		action = t
	}
	if err := cmd.Wait(); err != nil {
		return false, err
	}
	return a.RequestButton && action == RequestAction, nil
}

func (r *ExecRunner) Info(uid int, title, body string) error {
	_, err := r.Notify(uid, enforce.Action{Kind: enforce.Notify, UID: uid, Title: title, Body: body})
	return err
}

func (r *ExecRunner) RequestDialog(uid int) (int, string, bool, error) {
	name, env, err := sessionContext(uid)
	if err != nil {
		return 0, "", false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), r.DialogTimeout)
	defer cancel()
	out, code, err := run(ctx, buildRequestDialog(name, env))
	if err != nil && code < 0 {
		return 0, "", false, err
	}
	m, reason, ok := parseZenity(out, code)
	return m, reason, ok, nil
}

// run führt argv aus und liefert stdout und Exit-Code (-1, wenn der Prozess
// nicht lief).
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

// sessionContext liefert Benutzername und Umgebung für Prozesse in der
// grafischen Sitzung des Kontos.
func sessionContext(uid int) (string, []string, error) {
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil {
		return "", nil, fmt.Errorf("konto %d: %w", uid, err)
	}
	env := baseEnv(uid)
	// Die grafischen Variablen (WAYLAND_DISPLAY, DISPLAY, XAUTHORITY) importiert
	// GNOME in den systemd-Nutzerdienst; zenity braucht sie.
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

// Nur diese Variablen werden aus der Nutzerumgebung übernommen.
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

// NotifyAppName ist der Absendername der Benachrichtigungen. Er darf zu
// keiner .desktop-Datei passen: Mit „zeitly“ ordnet GNOME 51 die Meldung
// dem Status-Starter zeitly.desktop zu und zeigt sie nicht an, weil der
// Absender (ein Prozess des Agent-Dienstes) nicht zu dieser App gehört.
// Auf testbox mit Bildschirmmitschnitt geprüft.
const NotifyAppName = "Bildschirmzeit (zeitly)"

func buildNotify(name string, env []string, a enforce.Action, replaceID uint32) []string {
	cmd := []string{"notify-send", "-u", "critical", "-a", NotifyAppName, "-p"}
	if replaceID != 0 {
		cmd = append(cmd, "-r", strconv.FormatUint(uint64(replaceID), 10))
	}
	if a.RequestButton {
		cmd = append(cmd, "-A", RequestAction+"=Mehr Zeit anfragen")
	}
	cmd = append(cmd, a.Title, a.Body)
	return asUser(name, env, cmd...)
}

func buildRequestDialog(name string, env []string) []string {
	return asUser(name, env, "zenity", "--forms",
		"--title=Mehr Zeit anfragen",
		"--text=Wie viel Zeit möchtest du zusätzlich?",
		"--add-combo=Minuten",
		"--combo-values=15|30|60",
		"--add-entry=Grund (optional)")
}

// parseZenity wertet die Ausgabe von zenity --forms aus ("30|Grund").
func parseZenity(out string, exitCode int) (minutes int, reason string, ok bool) {
	if exitCode != 0 {
		return 0, "", false
	}
	first, rest, _ := strings.Cut(strings.TrimRight(out, "\r\n"), "|")
	m, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil {
		return 0, "", false
	}
	for _, c := range requestChoices {
		if m == c {
			return m, strings.TrimSpace(rest), true
		}
	}
	return 0, "", false
}

// RequestDialogArgs liefert den zenity-Aufruf des Anfrage-Dialogs für
// Prozesse, die bereits in der Sitzung des Kontos laufen.
func RequestDialogArgs() []string {
	return buildRequestDialog("", nil)[5:]
}

// ParseZenity wertet die Ausgabe des Anfrage-Dialogs aus.
func ParseZenity(out string, exitCode int) (minutes int, reason string, ok bool) {
	return parseZenity(out, exitCode)
}

// IndicatorExtension ist die GNOME-Erweiterung, die StatusNotifierItems in
// der oberen Leiste zeigt (Paket gnome-shell-extension-appindicator).
const IndicatorExtension = "appindicatorsupport@rgcjonas.gmail.com"

// IndicatorUnit ist der Nutzerdienst, in dem die Statusanzeige läuft.
const IndicatorUnit = "zeitly-indicator.service"

// EnsureIndicator sorgt in der Sitzung eines Kontos dafür, dass die
// AppIndicator-Erweiterung eingeschaltet ist und die Statusanzeige läuft.
// Schaltet ein Kind die Erweiterung ab, schaltet zeitly sie wieder ein
// (Spec mehr-zeit E5).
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
			return fmt.Errorf("erweiterung einschalten: %w", err)
		}
	}
	if v, err := gs("get", "org.gnome.shell", "disable-user-extensions"); err == nil && v == "true" {
		if _, err := gs("set", "org.gnome.shell", "disable-user-extensions", "false"); err != nil {
			return err
		}
	}
	machine := "--machine=" + name + "@"
	if _, code, _ := run(ctx, []string{"systemctl", "--user", machine, "is-active", "--quiet", IndicatorUnit}); code == 0 {
		return nil
	}
	_, _, err = run(ctx, []string{"systemd-run", "--user", machine, "--unit=" + IndicatorUnit, "--collect", "--quiet",
		"--description=zeitly Statusanzeige", "-p", "Restart=on-failure", "-p", "RestartSec=10", binary, "indicator"})
	if err != nil {
		return fmt.Errorf("statusanzeige starten: %w", err)
	}
	return nil
}

// parseStrv liest eine GVariant-Stringliste wie "['a', 'b']" oder "@as []".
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

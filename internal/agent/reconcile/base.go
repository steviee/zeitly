package reconcile

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/steviee/zeitly/internal/protocol"
)

// AgentBinary ist der Pfad der Agent-Binary auf dem Client.
const AgentBinary = "/usr/lib/zeitly/zeitly-agent"

// Parts liefert die Teile des Sollzustands: Basis-Teile und Schalter.
func Parts(d protocol.DesiredState) []Part {
	parts := []Part{agentUnit(), pamPart{}, pacmanHook()}
	if d.ServerSSHPubKey != "" && d.SSHUser != "" {
		parts = append(parts, sshKeyPart{user: d.SSHUser, key: strings.TrimSpace(d.ServerSSHPubKey)})
	}
	parts = append(parts, statusLauncher(), indicatorPart{})
	return append(parts, switchParts(d)...)
}

// allParts liefert je eine Instanz jedes bekannten Teils (für Remove).
func allParts() []Part {
	return append([]Part{agentUnit(), pamPart{}, pacmanHook(), sshKeyPart{}, statusLauncher(), indicatorPart{}}, allSwitchParts()...)
}

// --- Dateien mit festem Inhalt -------------------------------------------

type filePart struct {
	name    string
	path    string
	content string
	mode    os.FileMode
	after   func(e Env) error // nach dem Schreiben
	before  func(e Env) error // vor dem Löschen
	removed func(e Env) error // nach dem Löschen
}

func (p filePart) Name() string { return p.name }

func (p filePart) Check(e Env) (bool, error) {
	b, err := os.ReadFile(e.Path(p.path))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	fi, err := os.Stat(e.Path(p.path))
	if err != nil {
		return false, err
	}
	return string(b) == p.content && fi.Mode().Perm() == p.mode, nil
}

func (p filePart) Apply(e Env) error {
	if err := writeAtomic(e.Path(p.path), []byte(p.content), p.mode); err != nil {
		return err
	}
	if p.after != nil {
		return p.after(e)
	}
	return nil
}

func (p filePart) Remove(e Env) error {
	if _, err := os.Lstat(e.Path(p.path)); errors.Is(err, fs.ErrNotExist) {
		return nil // nie angewendet: auch keine systemctl-Aufrufe
	}
	if p.before != nil {
		if err := p.before(e); err != nil {
			return err
		}
	}
	if err := removeIfExists(e.Path(p.path)); err != nil {
		return err
	}
	if p.removed != nil {
		return p.removed(e)
	}
	return nil
}

const unitName = "zeitly-agent.service"

// UnitContent ist die systemd-Unit des Agenten. Die Provisionierung schreibt
// genau diesen Inhalt, damit der erste Reconcile nichts „repariert“.
const UnitContent = Header + `
[Unit]
Description=zeitly Agent (Bildschirmzeit)
After=network.target dbus.service systemd-logind.service

[Service]
ExecStart=` + AgentBinary + ` run
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
`

func agentUnit() filePart {
	return filePart{
		name:    "agent-unit",
		path:    "etc/systemd/system/" + unitName,
		mode:    0o644,
		content: UnitContent,
		after: func(e Env) error {
			if err := e.Exec("systemctl", "daemon-reload"); err != nil {
				return err
			}
			return e.Exec("systemctl", "enable", unitName)
		},
		before: func(e Env) error { return e.Exec("systemctl", "disable", unitName) },
		removed: func(e Env) error {
			return e.Exec("systemctl", "daemon-reload")
		},
	}
}

func pacmanHook() filePart {
	return filePart{
		name: "pacman-hook",
		path: "etc/pacman.d/hooks/zeitly.hook",
		mode: 0o644,
		content: Header + `
[Trigger]
Operation = Install
Operation = Upgrade
Operation = Remove
Type = Package
Target = *

[Action]
Description = zeitly: Sollzustand prüfen
When = PostTransaction
Exec = ` + AgentBinary + ` reconcile
`,
	}
}

func statusLauncher() filePart {
	return filePart{
		name: "status-launcher",
		path: "usr/share/applications/zeitly.desktop",
		mode: 0o644,
		content: Header + `
[Desktop Entry]
Type=Application
Name=zeitly
Comment=Bildschirmzeit anzeigen und mehr Zeit anfragen
Exec=` + AgentBinary + ` status-dialog
Icon=preferences-system-time
Terminal=false
Categories=Utility;
`,
	}
}

// --- PAM -------------------------------------------------------------------

// Anmeldewege, in die der PAM-Check eingehängt wird (nur vorhandene Dateien).
var pamFiles = []string{"gdm-password", "gdm-autologin", "login", "sshd"}

// PamMessageFile enthält den Ablehnungstext, den pam-check vor einer
// Ablehnung schreibt. pam_nologin schickt ihn als Fehlermeldung (GDM zeigt
// eine Info-Meldung von pam_exec nicht an, sondern ersetzt sie sofort durch
// seinen allgemeinen Fehlertext).
const PamMessageFile = "/run/zeitly/pam-message"

const (
	pamMarker = "# zeitly: managed by zeitly – do not edit"
	// Konten unter UID 1000 (root, Systemkonten) überspringen den Check.
	pamSkipLine = "account    [success=2 default=ignore] pam_succeed_if.so quiet uid < 1000"
	// Erlaubt: pam_nologin überspringen. Abgelehnt oder Binary fehlt:
	// ignorieren und pam_nologin entscheiden lassen. Fehlt die Meldungsdatei
	// (z. B. weil die Binary fehlt), lässt pam_nologin durch: fail open.
	pamExecLine    = "account    [success=1 default=ignore] pam_exec.so quiet " + AgentBinary + " pam-check"
	pamNologinLine = "account    required pam_nologin.so file=" + PamMessageFile
)

var pamBlock = []string{pamMarker, pamSkipLine, pamExecLine, pamNologinLine}

// Zeilen älterer Versionen, die beim Reparieren ebenfalls entfernt werden.
var pamLegacy = []string{
	"account    [success=1 default=ignore] pam_succeed_if.so quiet uid < 1000",
}

type pamPart struct{}

func (pamPart) Name() string { return "pam" }

// Neuere PAM-Pakete (z. B. gdm auf CachyOS) liefern ihre Dateien nur noch
// unter /usr/lib/pam.d; eine gleichnamige Datei in /etc/pam.d hat Vorrang.
// Fehlt die Datei in /etc, legt zeitly dort eine markierte Kopie der
// Vendor-Datei mit dem Check an und löscht sie beim Entfernen wieder.
const pamVendorDir = "usr/lib/pam.d"

// pamCopyHeader ist die erste Zeile einer solchen Kopie.
func pamCopyHeader(f string) string {
	return "# zeitly: Kopie von /" + pamVendorDir + "/" + f + " – managed by zeitly, do not edit"
}

const pamCopyPrefix = "# zeitly: Kopie von "

// isPamCopy erkennt die Kopfzeile in der ersten oder, nach "#%PAM-1.0",
// in der zweiten Zeile.
func isPamCopy(b []byte) bool {
	first, rest, _ := bytes.Cut(b, []byte("\n"))
	if bytes.HasPrefix(first, []byte("#%PAM")) {
		first, _, _ = bytes.Cut(rest, []byte("\n"))
	}
	return bytes.HasPrefix(first, []byte(pamCopyPrefix))
}

// pamCopy baut die Kopie einer Vendor-Datei; die Kopfzeile folgt auf eine
// vorhandene "#%PAM-1.0"-Zeile.
func pamCopy(f string, vendor []byte) []byte {
	body := insertPam(stripPam(vendor))
	header := []byte(pamCopyHeader(f) + "\n")
	if bytes.HasPrefix(body, []byte("#%PAM")) {
		first, rest, _ := bytes.Cut(body, []byte("\n"))
		out := append(append([]byte{}, first...), '\n')
		out = append(out, header...)
		return append(out, rest...)
	}
	return append(header, body...)
}

// pamTarget beschreibt, was mit einer Datei in /etc/pam.d geschehen soll.
type pamTarget struct {
	path string
	cur  []byte // nil: Datei fehlt
	want []byte // nil: Datei soll fehlen
	mode os.FileMode
}

func readOptional(path string) ([]byte, os.FileMode, error) {
	fi, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	b, err := os.ReadFile(path)
	return b, fi.Mode().Perm(), err
}

// pamTargets berechnet für jede Anmeldedatei den Ist- und Sollinhalt.
// install=false liefert den Zustand nach dem Entfernen.
func pamTargets(e Env, install bool) ([]pamTarget, error) {
	var out []pamTarget
	for _, f := range pamFiles {
		path := e.Path(filepath.Join("etc/pam.d", f))
		cur, mode, err := readOptional(path)
		if err != nil {
			return nil, err
		}
		t := pamTarget{path: path, cur: cur, mode: mode}
		if cur != nil && !isPamCopy(cur) {
			// Eigene Datei des Systems: nur unsere Zeilen ein- bzw. austragen.
			t.want = stripPam(cur)
			if install {
				t.want = insertPam(t.want)
			}
			out = append(out, t)
			continue
		}
		// Datei fehlt oder ist unsere Kopie: aus der Vendor-Datei ableiten.
		vendor, vmode, err := readOptional(e.Path(filepath.Join(pamVendorDir, f)))
		if err != nil {
			return nil, err
		}
		if install && vendor != nil {
			t.want = pamCopy(f, vendor)
			if t.mode == 0 {
				t.mode = vmode
			}
		}
		if t.cur == nil && t.want == nil {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

func (pamPart) Check(e Env) (bool, error) {
	ts, err := pamTargets(e, true)
	if err != nil {
		return false, err
	}
	for _, t := range ts {
		if !bytes.Equal(t.cur, t.want) {
			return false, nil
		}
	}
	return true, nil
}

func (pamPart) Apply(e Env) error  { return applyPam(e, true) }
func (pamPart) Remove(e Env) error { return applyPam(e, false) }

func applyPam(e Env, install bool) error {
	ts, err := pamTargets(e, install)
	if err != nil {
		return err
	}
	for _, t := range ts {
		switch {
		case bytes.Equal(t.cur, t.want):
		case t.want == nil:
			if err := removeIfExists(t.path); err != nil {
				return err
			}
		default:
			if err := writeAtomic(t.path, t.want, t.mode); err != nil {
				return err
			}
		}
	}
	return nil
}

func isPamLine(l string) bool {
	for _, z := range append(pamBlock, pamLegacy...) {
		if l == z {
			return true
		}
	}
	return strings.Contains(l, AgentBinary+" pam-check")
}

// stripPam entfernt alle zeitly-Zeilen.
func stripPam(b []byte) []byte {
	lines := strings.SplitAfter(string(b), "\n")
	var out strings.Builder
	for _, l := range lines {
		if isPamLine(strings.TrimRight(l, "\n")) {
			continue
		}
		out.WriteString(l)
	}
	return []byte(out.String())
}

// insertPam setzt den zeitly-Block vor die erste account-Zeile, sonst ans Ende.
func insertPam(b []byte) []byte {
	lines := strings.SplitAfter(string(b), "\n")
	block := strings.Join(pamBlock, "\n") + "\n"
	var out strings.Builder
	done := false
	for _, l := range lines {
		if !done && strings.HasPrefix(strings.TrimSpace(l), "account") {
			out.WriteString(block)
			done = true
		}
		out.WriteString(l)
	}
	if !done {
		s := out.String()
		if s != "" && !strings.HasSuffix(s, "\n") {
			out.WriteString("\n")
		}
		out.WriteString(block)
	}
	return []byte(out.String())
}

// --- Server-SSH-Key ------------------------------------------------------------

type sshKeyPart struct {
	user string
	key  string // komplette authorized_keys-Zeile
}

func (sshKeyPart) Name() string { return "server-ssh-key" }

func (p sshKeyPart) file(e Env) (string, int, int, error) {
	home, uid, gid, err := passwdEntry(e, p.user)
	if err != nil {
		return "", 0, 0, err
	}
	return e.Path(filepath.Join(home, ".ssh/authorized_keys")), uid, gid, nil
}

func (p sshKeyPart) Check(e Env) (bool, error) {
	path, _, _, err := p.file(e)
	if err != nil {
		return false, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == p.key {
			return true, nil
		}
	}
	return false, nil
}

func (p sshKeyPart) Apply(e Env) error {
	if ok, err := p.Check(e); err != nil || ok {
		return err
	}
	path, uid, gid, err := p.file(e)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		chown(dir, uid, gid)
	}
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	s := string(b)
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	s += p.key + "\n"
	if err := writeAtomic(path, []byte(s), 0o600); err != nil {
		return err
	}
	chown(path, uid, gid)
	return nil
}

// Remove entfernt die Server-Zeile. Ist das Konto unbekannt (Aufruf aus
// der Deinstallation), werden alle Konten nach Zeilen mit dem Kommentar
// zeitly-server durchsucht.
func (p sshKeyPart) Remove(e Env) error {
	users := []string{p.user}
	if p.user == "" {
		users = passwdUsers(e)
	}
	for _, u := range users {
		if err := (sshKeyPart{user: u, key: p.key}).removeFrom(e); err != nil {
			return err
		}
	}
	return nil
}

func (p sshKeyPart) removeFrom(e Env) error {
	path, uid, gid, err := p.file(e)
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var out strings.Builder
	for _, l := range strings.SplitAfter(string(b), "\n") {
		t := strings.TrimSpace(l)
		if (p.key != "" && t == p.key) || strings.HasSuffix(t, " zeitly-server") {
			continue
		}
		out.WriteString(l)
	}
	if out.String() == string(b) {
		return nil
	}
	if err := writeAtomic(path, []byte(out.String()), 0o600); err != nil {
		return err
	}
	chown(path, uid, gid)
	return nil
}

func chown(path string, uid, gid int) {
	if os.Geteuid() == 0 {
		_ = os.Chown(path, uid, gid)
	}
}

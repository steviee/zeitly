package reconcile

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/steviee/zeitly/internal/agent/window"
	"github.com/steviee/zeitly/internal/i18n"
	"github.com/steviee/zeitly/internal/protocol"
)

// AgentBinary is the path of the agent binary on the client.
const AgentBinary = "/usr/lib/zeitly/zeitly-agent"

// PackagedMarker exists when the agent was installed from a package
// (packaging/aur). pacman then owns the binary, the systemd unit and the
// pacman hook: the agent neither writes those nor updates itself.
const PackagedMarker = "/usr/lib/zeitly/packaged"

// Packaged reports whether the agent under Root was installed from a package.
func (e Env) Packaged() bool {
	_, err := os.Stat(e.Path(PackagedMarker))
	return err == nil
}

// packageOwned are the parts a package brings along as its own files.
var packageOwned = map[string]bool{"agent-unit": true, "pacman-hook": true}

// PartsFor returns Parts(d) without the parts the package owns, if the
// agent under e was installed from a package. A unit or hook left from an
// earlier installation over SSH is then removed.
func PartsFor(e Env, d protocol.DesiredState) []Part {
	parts := Parts(d)
	if !e.Packaged() {
		return parts
	}
	out := parts[:0]
	for _, p := range parts {
		if !packageOwned[p.Name()] {
			out = append(out, p)
		}
	}
	return out
}

// Parts returns the parts of the desired state: base parts and switches.
func Parts(d protocol.DesiredState) []Part {
	parts := []Part{agentUnit(), pamPart{}, pacmanHook()}
	if d.ServerSSHPubKey != "" && d.SSHUser != "" {
		parts = append(parts, sshKeyPart{user: d.SSHUser, key: strings.TrimSpace(d.ServerSSHPubKey)})
	}
	parts = append(parts, statusLauncher(), statusWindow(), indicatorPart{})
	return append(parts, switchParts(d)...)
}

// allParts returns one instance of every known part (for Remove).
func allParts() []Part {
	return append([]Part{agentUnit(), pamPart{}, pacmanHook(), sshKeyPart{}, statusLauncher(), statusWindow(), indicatorPart{}}, allSwitchParts()...)
}

// --- Files with fixed content -------------------------------------------

type filePart struct {
	name    string
	path    string
	content string
	mode    os.FileMode
	after   func(e Env) error // after writing
	before  func(e Env) error // before deleting
	removed func(e Env) error // after deleting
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
		return nil // never applied: no systemctl calls either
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

// UnitContent is the agent's systemd unit. Provisioning writes exactly this
// content so the first reconcile does not "repair" anything.
const UnitContent = Header + `
[Unit]
Description=zeitly agent (screen time)
After=network.target dbus.service systemd-logind.service

[Service]
ExecStart=` + AgentBinary + ` run
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
`

// InstallUnit writes and enables the agent's unit, unless a package
// brings its own.
func InstallUnit(e Env) error {
	if e.Packaged() {
		return e.Exec("systemctl", "enable", unitName)
	}
	return agentUnit().Apply(e)
}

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
		before: func(e Env) error {
			if e.Packaged() {
				return nil // the package's unit has the same name and stays enabled
			}
			return e.Exec("systemctl", "disable", unitName)
		},
		removed: func(e Env) error {
			if err := e.Exec("systemctl", "daemon-reload"); err != nil || !e.Packaged() {
				return err
			}
			// The enable link pointed at the removed file in /etc; point
			// it at the package's unit.
			return e.Exec("systemctl", "reenable", unitName)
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
Description = zeitly: check desired state
When = PostTransaction
Exec = ` + AgentBinary + ` reconcile
`,
	}
}

// statusLauncher is the "zeitly" app in the app grid. The desktop
// environment picks the localized Name/Comment by the session language;
// English is the default. The file name must stay zeitly.desktop and must
// differ from the notification sender name (see sys.NotifyAppName).
func statusLauncher() filePart {
	return filePart{
		name:    "status-launcher",
		path:    "usr/share/applications/zeitly.desktop",
		mode:    0o644,
		content: DesktopContent(),
	}
}

// statusWindow is the GJS script of the status window (status-window
// spec); the launcher, the indicator and the notifications start it through
// "zeitly-agent status-dialog".
func statusWindow() filePart {
	return filePart{
		name:    "status-window",
		path:    strings.TrimPrefix(window.Path, "/"),
		mode:    0o644,
		content: window.Script,
	}
}

// DesktopContent is the content of zeitly.desktop: Name= and Comment= in
// English plus a localized Name[xx]= / Comment[xx]= for every other
// language.
func DesktopContent() string {
	var b strings.Builder
	b.WriteString(Header + "\n[Desktop Entry]\nType=Application\n")
	b.WriteString("Name=" + i18n.EN.T("agent.desktop.name") + "\n")
	for _, l := range i18n.All {
		if l != i18n.EN {
			b.WriteString("Name[" + string(l) + "]=" + l.T("agent.desktop.name") + "\n")
		}
	}
	b.WriteString("Comment=" + i18n.EN.T("agent.desktop.comment") + "\n")
	for _, l := range i18n.All {
		if l != i18n.EN {
			b.WriteString("Comment[" + string(l) + "]=" + l.T("agent.desktop.comment") + "\n")
		}
	}
	b.WriteString("Exec=" + AgentBinary + " status-dialog\n")
	b.WriteString("Icon=preferences-system-time\nTerminal=false\nCategories=Utility;\n")
	return b.String()
}

// --- PAM -------------------------------------------------------------------

// Login paths the PAM check is hooked into (only files that exist).
var pamFiles = []string{"gdm-password", "login", "sshd"}

// Login paths an older version hooked into; the check is taken out again.
// gdm-autologin: when the check denies an automatic login, GDM shows
// neither the greeter nor the message and the PC seems to hang at boot.
// Without the check the automatic login goes through, and the agent locks
// the session right away and ends it after enforce.TerminateAfter; GDM
// then shows the greeter, where gdm-password denies with the message.
var pamRetired = []string{"gdm-autologin"}

// PamMessageFile holds the denial text that pam-check writes, in the
// language of the account logging in, right before a denial. pam_nologin
// sends it as an error message (GDM does not show an info message from
// pam_exec but replaces it right away with its generic error text).
// pam_nologin only takes a fixed path, so all logins share this file; see
// pamCheck in cmd/zeitly-agent for why that is safe.
const PamMessageFile = "/run/zeitly/pam-message"

const (
	pamMarker = "# zeitly: managed by zeitly – do not edit"
	// Accounts below UID 1000 (root, system accounts) skip the check.
	pamSkipLine = "account    [success=2 default=ignore] pam_succeed_if.so quiet uid < 1000"
	// Allowed: skip pam_nologin. Denied or binary missing: ignore and let
	// pam_nologin decide. Without the message file (for example because the
	// binary is missing) pam_nologin lets the login through: fail open.
	pamExecLine    = "account    [success=1 default=ignore] pam_exec.so quiet " + AgentBinary + " pam-check"
	pamNologinLine = "account    required pam_nologin.so file=" + PamMessageFile
)

var pamBlock = []string{pamMarker, pamSkipLine, pamExecLine, pamNologinLine}

// Lines of older versions that are removed as well when repairing.
var pamLegacy = []string{
	"account    [success=1 default=ignore] pam_succeed_if.so quiet uid < 1000",
}

type pamPart struct{}

func (pamPart) Name() string { return "pam" }

// Newer PAM packages (for example gdm on CachyOS) ship their files only
// under /usr/lib/pam.d; a file of the same name in /etc/pam.d takes
// precedence. If the file is missing in /etc, zeitly puts a marked copy of
// the vendor file with the check there and deletes it again on removal.
const pamVendorDir = "usr/lib/pam.d"

// pamCopyHeader is the first line of such a copy.
func pamCopyHeader(f string) string {
	return pamCopyPrefix + "/" + pamVendorDir + "/" + f + " – managed by zeitly, do not edit"
}

const pamCopyPrefix = "# zeitly: copy of "

// pamCopyPrefixes also lists the German marker of older versions, so their
// copies are still recognized (and then rewritten with the new header).
var pamCopyPrefixes = []string{pamCopyPrefix, "# zeitly: Kopie von "}

// isPamCopy recognizes the header in the first line or, after "#%PAM-1.0",
// in the second line.
func isPamCopy(b []byte) bool {
	first, rest, _ := bytes.Cut(b, []byte("\n"))
	if bytes.HasPrefix(first, []byte("#%PAM")) {
		first, _, _ = bytes.Cut(rest, []byte("\n"))
	}
	for _, p := range pamCopyPrefixes {
		if bytes.HasPrefix(first, []byte(p)) {
			return true
		}
	}
	return false
}

// pamCopy builds the copy of a vendor file; the header follows an existing
// "#%PAM-1.0" line.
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

// pamTarget describes what should happen to a file in /etc/pam.d.
type pamTarget struct {
	path string
	cur  []byte // nil: file missing
	want []byte // nil: file should be missing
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

// pamTargets computes the current and desired content of every login file.
// install=false returns the state after removal.
func pamTargets(e Env, install bool) ([]pamTarget, error) {
	var out []pamTarget
	hooked := len(pamFiles)
	for i, f := range append(append([]string{}, pamFiles...), pamRetired...) {
		install := install && i < hooked
		path := e.Path(filepath.Join("etc/pam.d", f))
		cur, mode, err := readOptional(path)
		if err != nil {
			return nil, err
		}
		t := pamTarget{path: path, cur: cur, mode: mode}
		if cur != nil && !isPamCopy(cur) {
			// The system's own file: only add or remove our lines.
			t.want = stripPam(cur)
			if install {
				t.want = insertPam(t.want)
			}
			out = append(out, t)
			continue
		}
		// File missing or our copy: derive it from the vendor file.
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

// stripPam removes all zeitly lines.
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

// insertPam puts the zeitly block before the first account line, else at the end.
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

// --- Server SSH key ------------------------------------------------------------

type sshKeyPart struct {
	user string
	key  string // complete authorized_keys line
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
	found := false
	for _, l := range strings.Split(string(b), "\n") {
		switch t := strings.TrimSpace(l); {
		case t == p.key:
			found = true
		case isServerKeyLine(t):
			return false, nil // an older line (e.g. without from="..."): replace it
		}
	}
	return found, nil
}

// isServerKeyLine recognizes a line zeitly put into authorized_keys.
func isServerKeyLine(t string) bool { return strings.HasSuffix(t, " zeitly-server") }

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
	// Keep everything but older zeitly lines, then add the current one.
	var out strings.Builder
	for _, l := range strings.SplitAfter(string(b), "\n") {
		if t := strings.TrimSpace(l); isServerKeyLine(t) || t == p.key {
			continue
		}
		out.WriteString(l)
	}
	s := out.String()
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

// Remove removes the server line. If the account is unknown (called from
// the uninstall), all accounts are searched for lines with the comment
// zeitly-server.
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
		if (p.key != "" && t == p.key) || isServerKeyLine(t) {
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

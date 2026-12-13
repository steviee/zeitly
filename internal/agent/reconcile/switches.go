package reconcile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/steviee/zeitly/internal/protocol"
)

// groupsFile remembers which group memberships zeitly removed.
const groupsFile = "var/lib/zeitly/groups.json"

// Only such names end up in sudoers and polkit files.
var validUser = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}\$?$`)

// switchParts returns the parts chosen by switches.
func switchParts(d protocol.DesiredState) []Part {
	var parts []Part
	if len(d.NetworkLockUsers) > 0 {
		parts = append(parts, polkitNetwork{users: sorted(d.NetworkLockUsers)})
	}
	if len(d.NoAdminUsers) > 0 {
		parts = append(parts, groupPart{name: "no-admin", group: "wheel", users: sorted(d.NoAdminUsers)})
	}
	if len(d.UpdatesAllowedUsers) > 0 {
		parts = append(parts, sudoUpdates{users: sorted(d.UpdatesAllowedUsers)})
	}
	if d.AutoUpdates {
		parts = append(parts, autoUpdates())
	}
	if len(d.ManagedUsers) > 0 {
		parts = append(parts, noLinger{users: sorted(d.ManagedUsers)})
	}
	return parts
}

// allSwitchParts returns one instance of every switch part (for Remove).
func allSwitchParts() []Part {
	return []Part{polkitNetwork{}, groupPart{name: "no-admin", group: "wheel"}, sudoUpdates{}, autoUpdates(), noLinger{}}
}

func sorted(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return slices.Compact(out)
}

func checkUsers(users []string) error {
	for _, u := range users {
		if !validUser.MatchString(u) {
			return fmt.Errorf("invalid account name %q", u)
		}
	}
	return nil
}

// --- Groups ------------------------------------------------------------------

// groupMembers reads the members of a group from <Root>/etc/group.
// exists is false if the group does not exist.
func groupMembers(e Env, group string) (members []string, exists bool, err error) {
	b, err := os.ReadFile(e.Path("etc/group"))
	if err != nil {
		return nil, false, err
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) >= 4 && f[0] == group {
			for _, m := range strings.Split(f[3], ",") {
				if m = strings.TrimSpace(m); m != "" {
					members = append(members, m)
				}
			}
			return members, true, nil
		}
	}
	return nil, false, nil
}

type groupMemory map[string][]string // group → accounts removed by zeitly

func loadGroups(e Env) (groupMemory, error) {
	b, err := os.ReadFile(e.Path(groupsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return groupMemory{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := groupMemory{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func (m groupMemory) save(e Env) error {
	for g, u := range m {
		if len(u) == 0 {
			delete(m, g)
		}
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	if err := os.MkdirAll(filepath.Dir(e.Path(groupsFile)), 0o700); err != nil {
		return err
	}
	return writeAtomic(e.Path(groupsFile), b, 0o600)
}

// groupPart keeps users out of group and gives memberships back as soon
// as an account is no longer affected. Only what zeitly removed itself is
// given back.
type groupPart struct {
	name, group string
	users       []string
}

func (p groupPart) Name() string { return p.name }

func (p groupPart) Check(e Env) (bool, error) {
	members, exists, err := groupMembers(e, p.group)
	if err != nil || !exists {
		return !exists, err
	}
	for _, u := range p.users {
		if slices.Contains(members, u) {
			return false, nil
		}
	}
	mem, err := loadGroups(e)
	if err != nil {
		return false, err
	}
	for _, u := range mem[p.group] {
		if !slices.Contains(p.users, u) {
			return false, nil // must be given back
		}
	}
	return true, nil
}

func (p groupPart) Apply(e Env) error {
	if err := checkUsers(p.users); err != nil {
		return err
	}
	members, exists, err := groupMembers(e, p.group)
	if err != nil || !exists {
		return err
	}
	mem, err := loadGroups(e)
	if err != nil {
		return err
	}
	removed := mem[p.group]
	for _, u := range p.users {
		if !slices.Contains(members, u) {
			continue
		}
		if err := e.Exec("gpasswd", "-d", u, p.group); err != nil {
			return err
		}
		if !slices.Contains(removed, u) {
			removed = append(removed, u)
		}
	}
	var keep []string
	for _, u := range removed {
		if slices.Contains(p.users, u) {
			keep = append(keep, u)
			continue
		}
		if err := e.Exec("gpasswd", "-a", u, p.group); err != nil {
			return err
		}
	}
	mem[p.group] = keep
	return mem.save(e)
}

func (p groupPart) Remove(e Env) error {
	return groupPart{name: p.name, group: p.group}.Apply(e)
}

// --- polkit: lock network --------------------------------------------------

const polkitPath = "etc/polkit-1/rules.d/50-zeitly-network.rules"

type polkitNetwork struct{ users []string }

func (polkitNetwork) Name() string { return "polkit-network" }

func (p polkitNetwork) file() filePart {
	return filePart{name: "polkit-network", path: polkitPath, mode: 0o644, content: polkitRule(p.users)}
}

func (p polkitNetwork) group() groupPart {
	return groupPart{name: "polkit-network", group: "network", users: p.users}
}

func (p polkitNetwork) Check(e Env) (bool, error) {
	if ok, err := p.file().Check(e); !ok || err != nil {
		return ok, err
	}
	return p.group().Check(e)
}

func (p polkitNetwork) Apply(e Env) error {
	if err := checkUsers(p.users); err != nil {
		return err
	}
	if err := p.file().Apply(e); err != nil {
		return err
	}
	return p.group().Apply(e)
}

func (p polkitNetwork) Remove(e Env) error {
	if err := removeIfExists(e.Path(polkitPath)); err != nil {
		return err
	}
	return groupPart{name: "polkit-network", group: "network"}.Apply(e)
}

func polkitRule(users []string) string {
	var cond []string
	for _, u := range users {
		q, _ := json.Marshal(u)
		cond = append(cond, "subject.user == "+string(q))
	}
	return "// managed by zeitly – do not edit\n" +
		"polkit.addRule(function(action, subject) {\n" +
		"    if (action.id.indexOf(\"org.freedesktop.NetworkManager.\") === 0 &&\n" +
		"        (" + strings.Join(cond, " || ") + ")) {\n" +
		"        return polkit.Result.NO;\n" +
		"    }\n" +
		"});\n"
}

// --- polkit: no lingering --------------------------------------------------

// With lingering, an account's user services keep running after its
// sessions are terminated (e.g. game streaming to another device). polkit
// lets active users turn it on for themselves without a password, so
// zeitly forbids it for managed accounts and turns it off where it is on.
const (
	lingerPolkitPath = "etc/polkit-1/rules.d/50-zeitly-linger.rules"
	lingerDir        = "var/lib/systemd/linger"
)

type noLinger struct{ users []string }

func (noLinger) Name() string { return "no-linger" }

func (p noLinger) file() filePart {
	return filePart{name: "no-linger", path: lingerPolkitPath, mode: 0o644, content: lingerRule(p.users)}
}

func (p noLinger) Check(e Env) (bool, error) {
	if ok, err := p.file().Check(e); !ok || err != nil {
		return ok, err
	}
	for _, u := range p.users {
		if _, err := os.Lstat(e.Path(filepath.Join(lingerDir, u))); err == nil {
			return false, nil
		}
	}
	return true, nil
}

func (p noLinger) Apply(e Env) error {
	if err := checkUsers(p.users); err != nil {
		return err
	}
	if err := p.file().Apply(e); err != nil {
		return err
	}
	for _, u := range p.users {
		if _, err := os.Lstat(e.Path(filepath.Join(lingerDir, u))); err != nil {
			continue
		}
		if err := e.Exec("loginctl", "disable-linger", u); err != nil {
			return err
		}
	}
	return nil
}

func (noLinger) Remove(e Env) error { return removeIfExists(e.Path(lingerPolkitPath)) }

func lingerRule(users []string) string {
	var cond []string
	for _, u := range users {
		q, _ := json.Marshal(u)
		cond = append(cond, "subject.user == "+string(q))
	}
	return "// managed by zeitly – do not edit\n" +
		"polkit.addRule(function(action, subject) {\n" +
		"    if (action.id === \"org.freedesktop.login1.set-self-linger\" &&\n" +
		"        (" + strings.Join(cond, " || ") + ")) {\n" +
		"        return polkit.Result.NO;\n" +
		"    }\n" +
		"});\n"
}

// --- sudoers: updates allowed ----------------------------------------------

const sudoersPath = "etc/sudoers.d/50-zeitly-updates"

type sudoUpdates struct{ users []string }

func (sudoUpdates) Name() string { return "sudo-updates" }

func (p sudoUpdates) content() string {
	var b strings.Builder
	b.WriteString(Header + "\n")
	for _, u := range p.users {
		b.WriteString(u + " ALL=(root) NOPASSWD: /usr/bin/pacman -Syu, /usr/bin/pacman -Syu --noconfirm\n")
	}
	return b.String()
}

func (p sudoUpdates) Check(e Env) (bool, error) {
	return filePart{path: sudoersPath, mode: 0o440, content: p.content()}.Check(e)
}

// Apply checks the file with visudo before it goes into place. sudo
// ignores files with a dot in their name, so the temp file is never active.
func (p sudoUpdates) Apply(e Env) error {
	if err := checkUsers(p.users); err != nil {
		return err
	}
	dst := e.Path(sudoersPath)
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".zeitly-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.WriteString(p.content()); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o440); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := e.Exec("visudo", "-cf", tmp); err != nil {
		return fmt.Errorf("visudo rejects sudoers file: %w", err)
	}
	return os.Rename(tmp, dst)
}

func (sudoUpdates) Remove(e Env) error { return removeIfExists(e.Path(sudoersPath)) }

// --- Automatic updates -----------------------------------------------------

type multiFile struct {
	name  string
	files []filePart
	after func(e Env) error
	clean func(e Env) error
}

func (m multiFile) Name() string { return m.name }

func (m multiFile) Check(e Env) (bool, error) {
	for _, f := range m.files {
		if ok, err := f.Check(e); !ok || err != nil {
			return ok, err
		}
	}
	return true, nil
}

func (m multiFile) Apply(e Env) error {
	for _, f := range m.files {
		if err := writeAtomic(e.Path(f.path), []byte(f.content), f.mode); err != nil {
			return err
		}
	}
	if m.after != nil {
		return m.after(e)
	}
	return nil
}

func (m multiFile) Remove(e Env) error {
	present := false
	for _, f := range m.files {
		if _, err := os.Lstat(e.Path(f.path)); err == nil {
			present = true
		}
	}
	if !present {
		return nil // never applied: nothing to do, no systemctl either
	}
	if m.clean != nil {
		if err := m.clean(e); err != nil {
			return err
		}
	}
	for _, f := range m.files {
		if err := removeIfExists(e.Path(f.path)); err != nil {
			return err
		}
	}
	return e.Exec("systemctl", "daemon-reload")
}

const autoTimer = "zeitly-autoupdate.timer"

func autoUpdates() multiFile {
	return multiFile{
		name: "auto-updates",
		files: []filePart{
			{path: "etc/systemd/system/zeitly-autoupdate.service", mode: 0o644, content: Header + `
[Unit]
Description=zeitly: automatic updates
Wants=network-online.target
After=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/bin/pacman -Syu --noconfirm
ExecStart=-/usr/bin/flatpak update --system -y --noninteractive
`},
			{path: "etc/systemd/system/" + autoTimer, mode: 0o644, content: Header + `
[Unit]
Description=zeitly: daily automatic updates

[Timer]
OnCalendar=daily
Persistent=true
RandomizedDelaySec=30min

[Install]
WantedBy=timers.target
`},
		},
		after: func(e Env) error {
			if err := e.Exec("systemctl", "daemon-reload"); err != nil {
				return err
			}
			return e.Exec("systemctl", "enable", "--now", autoTimer)
		},
		clean: func(e Env) error { return e.Exec("systemctl", "disable", "--now", autoTimer) },
	}
}

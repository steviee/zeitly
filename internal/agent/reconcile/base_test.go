package reconcile

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/steviee/zeitly/internal/protocol"
)

type fakeExec struct{ calls []string }

func (f *fakeExec) run(name string, args ...string) error {
	f.calls = append(f.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	return nil
}

func newEnv(t *testing.T) (Env, *fakeExec) {
	t.Helper()
	root := t.TempDir()
	for _, f := range []string{"gdm-password", "gdm-autologin", "login", "sshd"} {
		copyFile(t, filepath.Join("testdata/pam.d", f), filepath.Join(root, "etc/pam.d", f))
	}
	writeFile(t, filepath.Join(root, "etc/passwd"),
		"root:x:0:0::/root:/usr/bin/fish\nben:x:1000:1000::/home/ben:/bin/bash\nadmin:x:1001:1001::/home/admin:/bin/bash\n")
	fe := &fakeExec{}
	return Env{Root: root, Exec: fe.run}, fe
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dst, string(b))
}

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPamInsertIdempotent(t *testing.T) {
	e, _ := newEnv(t)
	p := pamPart{}
	for i := 0; i < 2; i++ {
		if err := p.Apply(e); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range pamFiles {
		got := read(t, filepath.Join(e.Root, "etc/pam.d", f))
		orig := read(t, filepath.Join("testdata/pam.d", f))
		if strings.Count(got, pamExecLine) != 1 {
			t.Errorf("%s: line count %d\n%s", f, strings.Count(got, pamExecLine), got)
		}
		lines := strings.Split(got, "\n")
		firstAccount := -1
		for i, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), "account") {
				firstAccount = i
				break
			}
		}
		if firstAccount < 0 || lines[firstAccount] != pamSkipLine || lines[firstAccount+1] != pamExecLine || lines[firstAccount+2] != pamNologinLine || lines[firstAccount-1] != pamMarker {
			t.Errorf("%s: zeitly lines not first account lines:\n%s", f, got)
		}
		// Rest of the file unchanged.
		stripped := strings.Replace(got, strings.Join(pamBlock, "\n")+"\n", "", 1)
		if stripped != orig {
			t.Errorf("%s: rest changed:\n%s", f, got)
		}
	}
	ok, err := p.Check(e)
	if !ok || err != nil {
		t.Errorf("check after apply: %v %v", ok, err)
	}
}

func TestPamLeavesAutologinAlone(t *testing.T) {
	e, _ := newEnv(t)
	path := filepath.Join(e.Root, "etc/pam.d/gdm-autologin")
	orig := read(t, path)
	// An older version hooked the check into the automatic login.
	writeFile(t, path, string(insertPam([]byte(orig))))
	p := pamPart{}
	if ok, _ := p.Check(e); ok {
		t.Fatal("check must detect the old hook in gdm-autologin")
	}
	if err := p.Apply(e); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != orig {
		t.Errorf("gdm-autologin not restored:\n%s", got)
	}
	if ok, _ := p.Check(e); !ok {
		t.Error("check after apply")
	}
}

func TestPamRemovesOwnAutologinCopy(t *testing.T) {
	e, _ := newEnv(t)
	path := filepath.Join(e.Root, "etc/pam.d/gdm-autologin")
	vendor := read(t, path)
	os.Remove(path)
	writeFile(t, filepath.Join(e.Root, "usr/lib/pam.d/gdm-autologin"), vendor)
	// An older version left its copy of the vendor file in /etc.
	writeFile(t, path, string(pamCopy("gdm-autologin", []byte(vendor))))
	if err := (pamPart{}).Apply(e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("our copy of gdm-autologin must be removed")
	}
}

func TestPamMissingFilesSkipped(t *testing.T) {
	e, _ := newEnv(t)
	os.Remove(filepath.Join(e.Root, "etc/pam.d/sshd"))
	p := pamPart{}
	if err := p.Apply(e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.Root, "etc/pam.d/sshd")); err == nil {
		t.Error("missing file must not be created")
	}
	if ok, _ := p.Check(e); !ok {
		t.Error("check must ignore missing files")
	}
}

func TestPamRepairAfterOverwrite(t *testing.T) {
	e, _ := newEnv(t)
	want := []Part{pamPart{}}
	st, applied := Run(e, want, nil)
	if st[0].State != protocol.PartOK || strings.Join(applied, ",") != "pam" {
		t.Fatalf("first run: %+v %v", st, applied)
	}
	// pacman overwrites the file with the original.
	copyFile(t, "testdata/pam.d/sshd", filepath.Join(e.Root, "etc/pam.d/sshd"))
	if ok, _ := (pamPart{}).Check(e); ok {
		t.Fatal("check must detect overwrite")
	}
	st, _ = Run(e, want, applied)
	if st[0].State != protocol.PartRepaired {
		t.Errorf("got %+v", st)
	}
	st, _ = Run(e, want, applied)
	if st[0].State != protocol.PartOK {
		t.Errorf("third run: %+v", st)
	}
}

func TestPamLineMovedIsRepaired(t *testing.T) {
	e, _ := newEnv(t)
	p := pamPart{}
	p.Apply(e)
	f := filepath.Join(e.Root, "etc/pam.d/login")
	s := read(t, f)
	s = strings.Replace(s, strings.Join(pamBlock, "\n")+"\n", "", 1) + pamExecLine + "\n"
	writeFile(t, f, s)
	if ok, _ := p.Check(e); ok {
		t.Fatal("misplaced line must fail check")
	}
	p.Apply(e)
	if got := read(t, f); strings.Count(got, pamExecLine) != 1 {
		t.Errorf("duplicate after repair:\n%s", got)
	}
}

func TestRemoveRestoresOriginal(t *testing.T) {
	e, _ := newEnv(t)
	p := pamPart{}
	p.Apply(e)
	if err := p.Remove(e); err != nil {
		t.Fatal(err)
	}
	for _, f := range pamFiles {
		if read(t, filepath.Join(e.Root, "etc/pam.d", f)) != read(t, filepath.Join("testdata/pam.d", f)) {
			t.Errorf("%s not restored", f)
		}
	}
}

func TestRunRemovesDropped(t *testing.T) {
	e, _ := newEnv(t)
	launcher := statusLauncher()
	if err := launcher.Apply(e); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(e.Root, "usr/share/applications/zeitly.desktop")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	st, applied := Run(e, nil, []string{"status-launcher"})
	if len(st) != 1 || st[0].Part != "status-launcher" || st[0].State != protocol.PartRemoved {
		t.Errorf("status: %+v", st)
	}
	if len(applied) != 0 {
		t.Errorf("applied: %v", applied)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("file must be gone")
	}
}

func TestBaseParts(t *testing.T) {
	d := protocol.DesiredState{ServerSSHPubKey: "ssh-ed25519 AAAAC3Nza zeitly-server", SSHUser: "root"}
	var names []string
	for _, p := range Parts(d) {
		names = append(names, p.Name())
	}
	if got := strings.Join(names, ","); got != "agent-unit,pam,pacman-hook,server-ssh-key,status-launcher,status-window,appindicator" {
		t.Errorf("parts: %s", got)
	}
	d.ServerSSHPubKey = ""
	for _, p := range Parts(d) {
		if p.Name() == "server-ssh-key" {
			t.Error("no key part without key")
		}
	}
}

func TestAgentUnit(t *testing.T) {
	e, fe := newEnv(t)
	st, _ := Run(e, []Part{agentUnit()}, nil)
	if st[0].State != protocol.PartOK {
		t.Fatalf("%+v", st)
	}
	unit := read(t, filepath.Join(e.Root, "etc/systemd/system/zeitly-agent.service"))
	if !strings.HasPrefix(unit, Header) || !strings.Contains(unit, "Restart=always") || !strings.Contains(unit, "ExecStart=/usr/lib/zeitly/zeitly-agent run") {
		t.Errorf("unit:\n%s", unit)
	}
	calls := strings.Join(fe.calls, ";")
	if !strings.Contains(calls, "systemctl daemon-reload") || !strings.Contains(calls, "systemctl enable zeitly-agent.service") {
		t.Errorf("calls: %s", calls)
	}
}

func TestPacmanHook(t *testing.T) {
	e, _ := newEnv(t)
	if err := pacmanHook().Apply(e); err != nil {
		t.Fatal(err)
	}
	h := read(t, filepath.Join(e.Root, "etc/pacman.d/hooks/zeitly.hook"))
	for _, s := range []string{"When = PostTransaction", "Exec = /usr/lib/zeitly/zeitly-agent reconcile", Header} {
		if !strings.Contains(h, s) {
			t.Errorf("missing %q:\n%s", s, h)
		}
	}
}

func TestServerSSHKey(t *testing.T) {
	e, _ := newEnv(t)
	key := "ssh-ed25519 AAAAC3NzaKEY zeitly-server"
	writeFile(t, filepath.Join(e.Root, "root/.ssh/authorized_keys"), "ssh-ed25519 OTHER parent@laptop\n")
	p := sshKeyPart{user: "root", key: key}
	if ok, _ := p.Check(e); ok {
		t.Fatal("check before apply")
	}
	p.Apply(e)
	p.Apply(e)
	got := read(t, filepath.Join(e.Root, "root/.ssh/authorized_keys"))
	if got != "ssh-ed25519 OTHER parent@laptop\n"+key+"\n" {
		t.Errorf("got %q", got)
	}
	if ok, _ := p.Check(e); !ok {
		t.Error("check after apply")
	}
	// The server limits its key with from="...": the old line is replaced.
	limited := `from="192.168.2.25" ` + key
	p = sshKeyPart{user: "root", key: limited}
	if ok, _ := p.Check(e); ok {
		t.Fatal("check with an older line")
	}
	p.Apply(e)
	if got := read(t, filepath.Join(e.Root, "root/.ssh/authorized_keys")); got != "ssh-ed25519 OTHER parent@laptop\n"+limited+"\n" {
		t.Errorf("limited: got %q", got)
	}
	if ok, _ := p.Check(e); !ok {
		t.Error("check after the limited line")
	}
	p.Remove(e)
	if got := read(t, filepath.Join(e.Root, "root/.ssh/authorized_keys")); got != "ssh-ed25519 OTHER parent@laptop\n" {
		t.Errorf("after remove %q", got)
	}
	// Account without an existing .ssh.
	p = sshKeyPart{user: "admin", key: key}
	if err := p.Apply(e); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(filepath.Join(e.Root, "home/admin/.ssh/authorized_keys"))
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if err := (sshKeyPart{user: "nobody", key: key}).Apply(e); err == nil {
		t.Error("unknown user must fail")
	}
}

func TestRunReportsError(t *testing.T) {
	e, _ := newEnv(t)
	st, applied := Run(e, []Part{failing{}}, nil)
	if st[0].State != protocol.PartError || st[0].Detail == "" || len(applied) != 0 {
		t.Errorf("%+v %v", st, applied)
	}
}

type failing struct{}

func (failing) Name() string            { return "failing" }
func (failing) Check(Env) (bool, error) { return false, nil }
func (failing) Apply(Env) error         { return os.ErrPermission }
func (failing) Remove(Env) error        { return nil }

func TestSSHKeyRemoveDuringUninstall(t *testing.T) {
	e, _ := newEnv(t)
	key := "ssh-ed25519 AAAAC3NzaKEY zeitly-server"
	(sshKeyPart{user: "admin", key: key}).Apply(e)
	st, _ := Run(e, nil, []string{"server-ssh-key"})
	if st[0].State != protocol.PartRemoved {
		t.Fatalf("%+v", st)
	}
	if got := read(t, filepath.Join(e.Root, "home/admin/.ssh/authorized_keys")); got != "" {
		t.Errorf("key left: %q", got)
	}
}

// On CachyOS, GDM ships its PAM files only under /usr/lib/pam.d.
func TestPamVendorCopy(t *testing.T) {
	e, _ := newEnv(t)
	etc := filepath.Join(e.Root, "etc/pam.d/gdm-password")
	vendor := filepath.Join(e.Root, "usr/lib/pam.d/gdm-password")
	orig := read(t, etc)
	os.Remove(etc)
	writeFile(t, vendor, orig)
	// A vendor file that /etc already overrides stays untouched.
	writeFile(t, filepath.Join(e.Root, "usr/lib/pam.d/login"), "account required pam_deny.so\n")

	p := pamPart{}
	if ok, _ := p.Check(e); ok {
		t.Fatal("Check ok although the copy is missing")
	}
	if err := p.Apply(e); err != nil {
		t.Fatal(err)
	}
	got := read(t, etc)
	if !strings.HasPrefix(got, "#%PAM-1.0\n"+pamCopyHeader("gdm-password")+"\n") || strings.Count(got, pamExecLine) != 1 {
		t.Fatalf("wrong copy:\n%s", got)
	}
	if strings.Contains(read(t, filepath.Join(e.Root, "etc/pam.d/login")), "pam_deny") {
		t.Fatal("login taken from the vendor file")
	}
	if ok, err := p.Check(e); !ok || err != nil {
		t.Fatalf("Check after Apply: %v %v", ok, err)
	}
	if read(t, vendor) != orig {
		t.Fatal("vendor file changed")
	}

	// A package update changes the vendor file → the copy counts as outdated.
	writeFile(t, vendor, orig+"session optional pam_new.so\n")
	if ok, _ := p.Check(e); ok {
		t.Fatal("outdated copy not detected")
	}
	st, _ := Run(e, []Part{p}, []string{"pam"})
	if st[0].State != protocol.PartRepaired || !strings.Contains(read(t, etc), "pam_new.so") {
		t.Fatalf("repair: %+v\n%s", st, read(t, etc))
	}

	if err := p.Remove(e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(etc); !os.IsNotExist(err) {
		t.Fatalf("copy still there after Remove: %v", err)
	}
	if read(t, filepath.Join(e.Root, "etc/pam.d/login")) != read(t, "testdata/pam.d/login") {
		t.Fatal("login not original after Remove")
	}
}

// The uninstall removes all known parts, even ones never applied.
func TestRemoveAllUnapplied(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "etc/group"), "wheel:x:998:ben\nnetwork:x:90:ben\n")
	var calls []string
	e := Env{Root: root, Exec: func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return errors.New("no such unit")
	}}
	for _, st := range RemoveAll(e, PartNames()) {
		if st.State != protocol.PartRemoved {
			t.Errorf("%s: %s %s", st.Part, st.State, st.Detail)
		}
	}
	if len(calls) != 0 {
		t.Fatalf("systemctl for parts never applied: %v", calls)
	}
}

// An update fully replaces the PAM block of older versions.
func TestPamUpgradeFromOldBlock(t *testing.T) {
	e, _ := newEnv(t)
	f := filepath.Join(e.Root, "etc/pam.d/login")
	orig := read(t, f)
	old := "# zeitly: managed by zeitly – do not edit\n" + pamLegacy[0] + "\naccount    required pam_exec.so quiet stdout " + AgentBinary + " pam-check\n"
	s := strings.Replace(orig, "account", old+"account", 1)
	writeFile(t, f, s)
	if ok, _ := (pamPart{}).Check(e); ok {
		t.Fatal("old block counts as current")
	}
	if err := (pamPart{}).Apply(e); err != nil {
		t.Fatal(err)
	}
	got := read(t, f)
	if strings.Contains(got, "stdout") || strings.Contains(got, pamLegacy[0]) || strings.Count(got, pamNologinLine) != 1 {
		t.Fatalf("after update:\n%s", got)
	}
	(pamPart{}).Remove(e)
	if read(t, f) != orig {
		t.Fatal("Remove not byte-identical")
	}
}

func TestIndicatorPackage(t *testing.T) {
	root := t.TempDir()
	var calls []string
	e := Env{Root: root, Exec: func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name == "pacman" && args[0] == "-S" {
			writeFile(t, filepath.Join(root, indicatorMetadata), "{}")
		}
		if name == "pacman" && args[0] == "-Rns" {
			os.Remove(filepath.Join(root, indicatorMetadata))
		}
		return nil
	}}
	st, applied := Run(e, []Part{indicatorPart{}}, nil)
	if st[0].State != protocol.PartOK || len(calls) != 1 || calls[0] != "pacman -S --noconfirm --needed gnome-shell-extension-appindicator" {
		t.Fatalf("apply: %+v %v", st, calls)
	}
	Run(e, nil, applied)
	if len(calls) != 2 || calls[1] != "pacman -Rns --noconfirm gnome-shell-extension-appindicator" {
		t.Fatalf("remove: %v", calls)
	}

	// Installed before: zeitly does not remove the package.
	calls = nil
	writeFile(t, filepath.Join(root, indicatorMetadata), "{}")
	_, applied = Run(e, []Part{indicatorPart{}}, nil)
	Run(e, nil, applied)
	if len(calls) != 0 {
		t.Fatalf("foreign package touched: %v", calls)
	}
}

// TestStatusLauncherLocalized: the launcher has an English default and a
// German translation; the desktop picks one by the session language.
func TestStatusLauncherLocalized(t *testing.T) {
	e, _ := newEnv(t)
	if err := statusLauncher().Apply(e); err != nil {
		t.Fatal(err)
	}
	got := read(t, filepath.Join(e.Root, "usr/share/applications/zeitly.desktop"))
	for _, line := range []string{
		"[Desktop Entry]",
		"Name=zeitly",
		"Name[de]=zeitly",
		"Comment=Show screen time and ask for more time",
		"Comment[de]=Bildschirmzeit anzeigen und mehr Zeit anfragen",
		"Exec=/usr/lib/zeitly/zeitly-agent status-dialog",
	} {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("missing %q:\n%s", line, got)
		}
	}
	if !strings.HasPrefix(got, Header+"\n") {
		t.Errorf("header:\n%s", got)
	}
}

// TestPamCopyOldGermanHeader: copies written by older versions (German
// header) are still recognized as zeitly's, rewritten with the new header
// and removed on uninstall.
func TestPamCopyOldGermanHeader(t *testing.T) {
	e, _ := newEnv(t)
	etc := filepath.Join(e.Root, "etc/pam.d/gdm-password")
	vendor := filepath.Join(e.Root, "usr/lib/pam.d/gdm-password")
	orig := read(t, etc)
	os.Remove(etc)
	writeFile(t, vendor, orig)
	p := pamPart{}
	if err := p.Apply(e); err != nil {
		t.Fatal(err)
	}
	cur := read(t, etc)
	old := strings.Replace(cur, pamCopyHeader("gdm-password"),
		"# zeitly: Kopie von /usr/lib/pam.d/gdm-password – managed by zeitly, do not edit", 1)
	if old == cur {
		t.Fatal("precondition: header not replaced")
	}
	os.Remove(etc)
	writeFile(t, etc, old)
	if !isPamCopy([]byte(old)) {
		t.Fatal("old German header not recognized")
	}
	if ok, _ := p.Check(e); ok {
		t.Fatal("old header must be rewritten")
	}
	if err := p.Apply(e); err != nil {
		t.Fatal(err)
	}
	if read(t, etc) != cur {
		t.Fatalf("after repair:\n%s", read(t, etc))
	}
	writeFile(t, etc, old)
	if err := p.Remove(e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(etc); !os.IsNotExist(err) {
		t.Fatalf("old copy still there after Remove: %v", err)
	}
}

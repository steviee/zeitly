package reconcile

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/steviee/zeitly/internal/protocol"
)

// groupEnv simulates gpasswd on <Root>/etc/group.
func groupEnv(t *testing.T, group string) (Env, *[]string) {
	t.Helper()
	e, _ := newEnv(t)
	writeFile(t, e.Path("etc/group"), group)
	var calls []string
	e.Exec = func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if name != "gpasswd" {
			return nil
		}
		b, _ := os.ReadFile(e.Path("etc/group"))
		var out []string
		for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
			f := strings.Split(l, ":")
			if f[0] == args[2] {
				var m []string
				if f[3] != "" {
					m = strings.Split(f[3], ",")
				}
				if args[0] == "-d" {
					m = slices.DeleteFunc(m, func(s string) bool { return s == args[1] })
				} else {
					m = append(m, args[1])
				}
				f[3] = strings.Join(m, ",")
				l = strings.Join(f, ":")
			}
			out = append(out, l)
		}
		writeFile(t, e.Path("etc/group"), strings.Join(out, "\n")+"\n")
		return nil
	}
	return e, &calls
}

func TestPolkitRuleContent(t *testing.T) {
	e, calls := groupEnv(t, "wheel:x:998:parent\nnetwork:x:90:ben,parent\n")
	p := polkitNetwork{users: []string{"ben"}}
	st, applied := Run(e, []Part{p}, nil)
	if st[0].State != protocol.PartOK {
		t.Fatalf("%+v", st)
	}
	rule := read(t, e.Path(polkitPath))
	for _, s := range []string{`subject.user == "ben"`, `org.freedesktop.NetworkManager.`, "polkit.Result.NO", "managed by zeitly"} {
		if !strings.Contains(rule, s) {
			t.Errorf("missing %q:\n%s", s, rule)
		}
	}
	if strings.Contains(rule, "parent") {
		t.Error("parent must not be restricted")
	}
	if strings.Join(*calls, ";") != "gpasswd -d ben network" {
		t.Errorf("calls: %v", *calls)
	}
	// Switch off: list empty → part drops out → Remove.
	st, _ = Run(e, switchParts(protocol.DesiredState{}), applied)
	if len(st) != 1 || st[0].State != protocol.PartRemoved {
		t.Fatalf("remove: %+v", st)
	}
	if _, err := os.Stat(e.Path(polkitPath)); !os.IsNotExist(err) {
		t.Error("rule must be gone")
	}
	if g := read(t, e.Path("etc/group")); !strings.Contains(g, "network:x:90:parent,ben") {
		t.Errorf("group not restored: %s", g)
	}
}

func TestNoAdminRemoveRestores(t *testing.T) {
	e, calls := groupEnv(t, "wheel:x:998:ben,parent\n")
	p := groupPart{name: "no-admin", group: "wheel", users: []string{"ben", "kim"}}
	if err := p.Apply(e); err != nil {
		t.Fatal(err)
	}
	if ok, _ := p.Check(e); !ok {
		t.Error("check after apply")
	}
	if err := p.Remove(e); err != nil {
		t.Fatal(err)
	}
	want := "gpasswd -d ben wheel;gpasswd -a ben wheel"
	if got := strings.Join(*calls, ";"); got != want {
		t.Errorf("got %s, want %s (kim was never in wheel)", got, want)
	}
	if b, _ := os.ReadFile(e.Path(groupsFile)); strings.Contains(string(b), "ben") {
		t.Errorf("memory not cleared: %s", b)
	}
}

func TestNoAdminOneOfTwoSwitchedOff(t *testing.T) {
	e, calls := groupEnv(t, "wheel:x:998:ben,kim,parent\n")
	groupPart{name: "no-admin", group: "wheel", users: []string{"ben", "kim"}}.Apply(e)
	p := groupPart{name: "no-admin", group: "wheel", users: []string{"ben"}}
	if ok, _ := p.Check(e); ok {
		t.Fatal("kim must be restored → check false")
	}
	p.Apply(e)
	if last := (*calls)[len(*calls)-1]; last != "gpasswd -a kim wheel" {
		t.Errorf("calls %v", *calls)
	}
	if ok, _ := p.Check(e); !ok {
		t.Error("check after partial restore")
	}
}

func TestMissingGroupIsOK(t *testing.T) {
	e, calls := groupEnv(t, "wheel:x:998:parent\n")
	p := groupPart{name: "polkit-network", group: "network", users: []string{"ben"}}
	if ok, err := p.Check(e); !ok || err != nil {
		t.Errorf("%v %v", ok, err)
	}
	if err := p.Apply(e); err != nil || len(*calls) != 0 {
		t.Errorf("%v %v", err, *calls)
	}
}

func TestSudoersValidated(t *testing.T) {
	e, _ := newEnv(t)
	e.Exec = func(name string, args ...string) error {
		if name == "visudo" {
			return errors.New("syntax error")
		}
		return nil
	}
	st, _ := Run(e, []Part{sudoUpdates{users: []string{"ben"}}}, nil)
	if st[0].State != protocol.PartError {
		t.Errorf("%+v", st)
	}
	if _, err := os.Stat(e.Path(sudoersPath)); !os.IsNotExist(err) {
		t.Error("file must not be written")
	}
	if left, _ := filepath.Glob(filepath.Join(e.Path("etc/sudoers.d"), "*")); len(left) != 0 {
		t.Errorf("leftovers: %v", left)
	}

	var checked string
	e.Exec = func(name string, args ...string) error {
		if name == "visudo" {
			checked = args[1]
		}
		return nil
	}
	st, _ = Run(e, []Part{sudoUpdates{users: []string{"ben"}}}, nil)
	if st[0].State != protocol.PartOK || !strings.Contains(filepath.Base(checked), ".") {
		t.Errorf("%+v checked=%s", st, checked)
	}
	fi, _ := os.Stat(e.Path(sudoersPath))
	if fi.Mode().Perm() != 0o440 {
		t.Errorf("mode %v", fi.Mode())
	}
	if c := read(t, e.Path(sudoersPath)); !strings.Contains(c, "ben ALL=(root) NOPASSWD: /usr/bin/pacman -Syu, /usr/bin/pacman -Syu --noconfirm") {
		t.Errorf("content:\n%s", c)
	}
}

func TestInvalidUserRejected(t *testing.T) {
	e, _ := newEnv(t)
	for _, p := range []Part{
		sudoUpdates{users: []string{"ben ALL=(ALL) ALL"}},
		polkitNetwork{users: []string{`x") || true || ("`}},
	} {
		if err := p.Apply(e); err == nil {
			t.Errorf("%s: invalid user accepted", p.Name())
		}
	}
}

func TestAutoUpdates(t *testing.T) {
	e, fe := newEnv(t)
	st, applied := Run(e, []Part{autoUpdates()}, nil)
	if st[0].State != protocol.PartOK {
		t.Fatal(st)
	}
	timer := read(t, e.Path("etc/systemd/system/zeitly-autoupdate.timer"))
	svc := read(t, e.Path("etc/systemd/system/zeitly-autoupdate.service"))
	for _, s := range []string{"OnCalendar=daily", "Persistent=true", "RandomizedDelaySec=30min"} {
		if !strings.Contains(timer, s) {
			t.Errorf("timer missing %s", s)
		}
	}
	if !strings.Contains(svc, "pacman -Syu --noconfirm") || !strings.Contains(svc, "flatpak update --system -y --noninteractive") {
		t.Errorf("service:\n%s", svc)
	}
	if !slices.Contains(fe.calls, "systemctl enable --now zeitly-autoupdate.timer") {
		t.Errorf("calls %v", fe.calls)
	}
	Run(e, nil, applied)
	if !slices.Contains(fe.calls, "systemctl disable --now zeitly-autoupdate.timer") {
		t.Errorf("calls %v", fe.calls)
	}
	if _, err := os.Stat(e.Path("etc/systemd/system/zeitly-autoupdate.timer")); !os.IsNotExist(err) {
		t.Error("timer must be removed")
	}
}

func TestPartsWithSwitches(t *testing.T) {
	d := protocol.DesiredState{NetworkLockUsers: []string{"ben"}, NoAdminUsers: []string{"ben"}, UpdatesAllowedUsers: []string{"ben"}, AutoUpdates: true}
	var names []string
	for _, p := range Parts(d) {
		names = append(names, p.Name())
	}
	if got := strings.Join(names, ","); got != "agent-unit,pam,pacman-hook,status-launcher,status-window,appindicator,polkit-network,no-admin,sudo-updates,auto-updates" {
		t.Errorf("got %s", got)
	}
}

func TestNoLinger(t *testing.T) {
	e, calls := groupEnv(t, "wheel:x:998:parent\n")
	writeFile(t, filepath.Join(e.Root, lingerDir, "ben"), "")
	p := noLinger{users: []string{"ben", "kim"}}
	if ok, _ := p.Check(e); ok {
		t.Fatal("check before apply")
	}
	if err := p.Apply(e); err != nil {
		t.Fatal(err)
	}
	rule, _ := os.ReadFile(filepath.Join(e.Root, lingerPolkitPath))
	if !strings.Contains(string(rule), `"org.freedesktop.login1.set-self-linger"`) || !strings.Contains(string(rule), `subject.user == "kim"`) {
		t.Errorf("rule:\n%s", rule)
	}
	if got := strings.Join(*calls, ";"); got != "loginctl disable-linger ben" {
		t.Errorf("calls: %v", got)
	}
	os.Remove(filepath.Join(e.Root, lingerDir, "ben")) // what loginctl does
	if ok, _ := p.Check(e); !ok {
		t.Error("check after apply")
	}
	if err := p.Remove(e); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.Root, lingerPolkitPath)); err == nil {
		t.Error("rule left after remove")
	}
	if err := (noLinger{users: []string{"bad name"}}).Apply(e); err == nil {
		t.Error("invalid account accepted")
	}
}

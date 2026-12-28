package provision

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/steviee/zeitly/internal/agent/reconcile"
	"github.com/steviee/zeitly/internal/agent/syncclient"
)

type call struct {
	cmd   string
	stdin []byte
}

type fakeRunner struct {
	calls []call
	out   map[string]string // command prefix → output
}

func (f *fakeRunner) Run(cmd string, stdin []byte) ([]byte, error) {
	f.calls = append(f.calls, call{cmd, stdin})
	for p, o := range f.out {
		if strings.HasPrefix(cmd, p) {
			return []byte(o), nil
		}
	}
	return nil, nil
}

func TestListAccounts(t *testing.T) {
	r := &fakeRunner{out: map[string]string{"getent": "root:x:0:0::/root:/usr/bin/fish\n" +
		"ben:x:1000:1000::/home/ben:/bin/bash\n" +
		"nobody:x:65534:65534:Kernel Overflow User:/:/usr/bin/nologin\n" +
		"parent:x:1001:1001::/home/parent:/usr/bin/fish\n" +
		"svc:x:1002:1002::/:/usr/bin/false\n"}}
	accs, err := ListAccounts(r)
	if err != nil || len(accs) != 2 || accs[0].Username != "ben" || accs[1].Username != "parent" || accs[1].Shell != "/usr/bin/fish" {
		t.Fatalf("%+v %v", accs, err)
	}
}

func TestCheckRejectsNonArch(t *testing.T) {
	r := &fakeRunner{out: map[string]string{"cat /etc/os-release": "NAME=\"Ubuntu\"\nID=ubuntu\nID_LIKE=debian\nZEITLY_ARCH=x86_64\n"}}
	if _, err := Check(r); err == nil || err.Error() != "not supported: ubuntu" {
		t.Fatalf("err=%v", err)
	}
}

func TestCheckCachyOS(t *testing.T) {
	r := &fakeRunner{out: map[string]string{"cat /etc/os-release": "NAME=\"CachyOS Linux\"\nPRETTY_NAME=\"CachyOS\"\nID=cachyos\nID_LIKE=arch\n" +
		"ZEITLY_ARCH=x86_64\nZEITLY_HOST=testbox\nZEITLY_HAS=gnome-shell\nZEITLY_HAS=notify-send\nZEITLY_HAS=zenity\nZEITLY_HAS=nmcli\nZEITLY_HAS=systemctl\n"}}
	f, err := Check(r)
	if err != nil || f.Hostname != "testbox" || f.OS != "CachyOS" || len(f.Missing()) != 0 {
		t.Fatalf("%+v %v", f, err)
	}
}

func TestInstallCommands(t *testing.T) {
	r := &fakeRunner{}
	cfg := syncclient.Config{ServerURL: "https://zeitly.lan:8443", Token: "device-token", CertSHA256: "abcd"}
	if err := Install(r, InstallParams{AgentBinary: []byte("ELF"), Config: cfg}); err != nil {
		t.Fatal(err)
	}
	var sawConfig, sawUnit bool
	for _, c := range r.calls {
		if !strings.HasPrefix(command(c.cmd, false), "sh -c '") || !strings.HasPrefix(command(c.cmd, true), "sudo -S -p '' sh -c '") {
			t.Errorf("command: %s", command(c.cmd, false))
		}
		if strings.Contains(c.cmd, "device-token") {
			t.Errorf("token on the command line: %s", c.cmd)
		}
		if strings.Contains(c.cmd, "config.json") {
			var got syncclient.Config
			if err := json.Unmarshal(c.stdin, &got); err != nil || got != cfg {
				t.Errorf("config: %s %v", c.stdin, err)
			}
			sawConfig = strings.Contains(c.cmd, "umask 077")
		}
		if strings.Contains(c.cmd, "zeitly-agent.service") && string(c.stdin) == reconcile.UnitContent {
			sawUnit = true
		}
	}
	if !sawConfig || !sawUnit {
		t.Fatalf("config=%v unit=%v", sawConfig, sawUnit)
	}
}

func TestQuoting(t *testing.T) {
	if got := command("echo 'a b'", false); got != `sh -c 'echo '\''a b'\'''` {
		t.Fatalf("%s", got)
	}
}

// A sudo password must never end up on the command line.
func TestSudoPasswordOnlyOnStdin(t *testing.T) {
	cmd := command("systemctl restart zeitly-agent.service", true)
	if strings.Contains(cmd, "secret") || !strings.HasPrefix(cmd, "sudo -S -p ''") {
		t.Fatal(cmd)
	}
}

func TestKeypairStable(t *testing.T) {
	dir := t.TempDir()
	_, l1, err := EnsureKeypair(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, l2, _ := EnsureKeypair(dir)
	if l1 != l2 || !strings.HasPrefix(l1, "ssh-ed25519 ") || !strings.HasSuffix(l1, " zeitly-server") {
		t.Fatalf("%q %q", l1, l2)
	}
}

func TestHostKeysTOFU(t *testing.T) {
	hk := &HostKeys{Path: filepath.Join(t.TempDir(), "known_hosts")}
	s1, _, _ := EnsureKeypair(t.TempDir())
	s2, _, _ := EnsureKeypair(t.TempDir())
	addr := &net.TCPAddr{}
	if err := hk.Callback("pc:22", addr, s1.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if err := hk.Callback("pc:22", addr, s1.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if err := hk.Callback("pc:22", addr, s2.PublicKey()); err == nil {
		t.Fatal("changed host key accepted")
	}
	if err := hk.Callback("pc:2222", addr, s2.PublicKey()); err != nil {
		t.Fatalf("other port: %v", err)
	}
	var _ ssh.PublicKey = s1.PublicKey()
}

func TestInstallMissingPackagesFirst(t *testing.T) {
	r := &fakeRunner{}
	f := Facts{HasZenity: true}
	if err := Install(r, InstallParams{Packages: f.Missing()}); err != nil {
		t.Fatal(err)
	}
	if r.calls[0].cmd != "pacman -S --needed --noconfirm libnotify networkmanager" {
		t.Fatal(r.calls[0].cmd)
	}
}

func TestCheckNeedsGNOME(t *testing.T) {
	r := &fakeRunner{out: map[string]string{"cat /etc/os-release": "ID=arch\nZEITLY_ARCH=x86_64\nZEITLY_HAS=systemctl\n"}}
	if _, err := Check(r); err == nil || !strings.Contains(err.Error(), "GNOME") {
		t.Fatalf("err=%v", err)
	}
}

// sshServer accepts user "parent" with password "pw" and no keys.
func sshServer(t *testing.T) (addr string) {
	host, _, err := EnsureKeypair(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if c.User() == "parent" && string(pw) == "pw" {
			return nil, nil
		}
		return nil, errors.New("denied")
	}}
	cfg.AddHostKey(host)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go ssh.NewServerConn(c, cfg)
		}
	}()
	return ln.Addr().String()
}

func TestDial(t *testing.T) {
	addr := sshServer(t)
	signer, _, _ := EnsureKeypair(t.TempDir())
	hk := NewHostKeys(t.TempDir())
	if _, err := Dial(addr, "parent", signer, nil, hk); !errors.Is(err, ErrAuth) {
		t.Fatalf("key only: %v", err)
	}
	if _, err := Dial(addr, "parent", signer, []byte("wrong"), hk); !errors.Is(err, ErrAuth) {
		t.Fatalf("wrong password: %v", err)
	}
	r, err := Dial(addr, "parent", signer, []byte("pw"), hk)
	if err != nil {
		t.Fatalf("password: %v", err)
	}
	Close(r)

	// Reinstalled: refused until the parent confirms.
	os.WriteFile(hk.Path, []byte(knownHostKey(addr)+" ssh-ed25519 OLD\nother ssh-ed25519 KEEP\n"), 0o600)
	if _, err := Dial(addr, "parent", signer, []byte("pw"), hk); !errors.Is(err, ErrHostKey) {
		t.Fatalf("changed key: %v", err)
	}
	if err := hk.Forget(addr); err != nil {
		t.Fatal(err)
	}
	if r, err = Dial(addr, "parent", signer, []byte("pw"), hk); err != nil {
		t.Fatalf("after Forget: %v", err)
	}
	Close(r)
	if b, _ := os.ReadFile(hk.Path); !strings.Contains(string(b), "other ssh-ed25519 KEEP") {
		t.Fatalf("other hosts lost: %s", b)
	}

	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	closed := ln.Addr().String()
	ln.Close()
	if _, err := Dial(closed, "parent", signer, nil, hk); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("closed port: %v", err)
	}
}

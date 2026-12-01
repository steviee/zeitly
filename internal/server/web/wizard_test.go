package web

import (
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/steviee/zeitly/internal/agent/syncclient"
	"github.com/steviee/zeitly/internal/server/api"
	"github.com/steviee/zeitly/internal/server/provision"
	"github.com/steviee/zeitly/internal/server/store"
)

type fakeHost struct {
	cmds   []string
	config []byte
	pw     string
}

func (f *fakeHost) Run(cmd string, stdin []byte) ([]byte, error) {
	f.cmds = append(f.cmds, cmd)
	switch {
	case strings.HasPrefix(cmd, "cat /etc/os-release"):
		return []byte("PRETTY_NAME=\"CachyOS\"\nID=cachyos\nID_LIKE=arch\nZEITLY_ARCH=x86_64\nZEITLY_HOST=testbox\nZEITLY_HAS=gnome-shell\nZEITLY_HAS=notify-send\nZEITLY_HAS=zenity\nZEITLY_HAS=nmcli\nZEITLY_HAS=systemctl\n"), nil
	case cmd == "getent passwd":
		return []byte("root:x:0:0::/root:/bin/bash\nalex:x:1000:1000::/home/alex:/bin/bash\nparent:x:1001:1001::/home/parent:/bin/zsh\n"), nil
	case strings.Contains(cmd, "config.json"):
		f.config = stdin
	}
	return nil, nil
}

func TestWizard(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "z.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "zeitly-agent-v1"), []byte("ELF"), 0o755)
	host := &fakeHost{}
	s := &Server{Store: st, Now: func() time.Time { return testNow }, SSHKey: "ssh-ed25519 AAAA zeitly-server",
		Wizard: &Wizard{AgentURL: "https://zeitly.lan:8443", CertSHA256: "ff", BinDir: bin,
			Dial: func(h, u string, pw []byte) (provision.Runner, error) { host.pw = string(pw); return host, nil }}}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	c := &client{t: t, srv: srv, st: st, http: &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	c.post("/setup", url.Values{"csrf": {c.csrf("/setup")}, "name": {"mama"}, "password": {"geheim123"}, "password2": {"geheim123"}})

	_, body := c.get("/devices/new")
	if !strings.Contains(body, "ssh-ed25519 AAAA zeitly-server") {
		t.Fatal("Schlüssel fehlt")
	}
	resp, body := c.post("/devices/new", url.Values{"csrf": {c.csrf("/devices/new")}, "host": {"testbox.site"}, "user": {"parent"}, "sudo_password": {"pw"}})
	if resp.StatusCode != 200 || !strings.Contains(body, "alex") || strings.Contains(body, ">root<") {
		t.Fatalf("Schritt 2: %d %s", resp.StatusCode, body)
	}
	if host.pw != "pw" {
		t.Fatal("sudo-Passwort nicht an Dial übergeben")
	}
	action := regexpFind(t, body, `action="(/wizard/[0-9a-f]+)"`)
	resp, _ = c.post(action, url.Values{"csrf": {c.csrf("/devices")}, "acc_1000": {"new"}, "new_1000": {"Alex"}, "acc_1001": {"none"}})
	if resp.StatusCode != http.StatusSeeOther || !strings.HasSuffix(resp.Header.Get("Location"), "/wait") {
		t.Fatalf("Installation: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	var cfg syncclient.Config
	if err := json.Unmarshal(host.config, &cfg); err != nil || cfg.ServerURL != "https://zeitly.lan:8443" || cfg.CertSHA256 != "ff" {
		t.Fatalf("config: %s", host.config)
	}
	d, err := st.DeviceByToken(api.HashToken(cfg.Token))
	if err != nil || d.Hostname != "testbox" || d.SSHUser != "parent" {
		t.Fatalf("device=%+v err=%v", d, err)
	}
	acc, _ := st.Accounts(d.ID)
	persons, _ := st.ListPersons()
	if len(acc) != 2 || acc[0].PersonID == nil || len(persons) != 1 || persons[0].Name != "Alex" || acc[1].PersonID != nil || !acc[1].Decided {
		t.Fatalf("accounts=%+v persons=%+v", acc, persons)
	}
	for _, cmd := range host.cmds {
		if strings.Contains(cmd, "pw") && !strings.Contains(cmd, "pwd") {
			t.Fatalf("Passwort in Befehl: %s", cmd)
		}
	}
	_, body = c.get(resp.Header.Get("Location"))
	if !strings.Contains(body, "Warte auf den ersten Abgleich") {
		t.Fatal("Warteseite")
	}
	st.DeviceSeen(d.ID, "testbox", "v1", nil, testNow)
	resp, _ = c.get(strings.TrimPrefix(resp.Header.Get("Location"), srv.URL))
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/devices/") {
		t.Fatalf("nach Abgleich: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
}

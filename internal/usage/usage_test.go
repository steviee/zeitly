package usage

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const appSlice = "sys/fs/cgroup/user.slice/user-1000.slice/user@1000.service/app.slice"

// fixture builds a fake root with a cgroup tree, /proc, .desktop files and a Steam library.
type fixture struct {
	t    *testing.T
	root string
}

func newFixture(t *testing.T) *fixture {
	return &fixture{t: t, root: t.TempDir()}
}

func (f *fixture) write(rel, content string) {
	f.t.Helper()
	p := filepath.Join(f.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) scope(unit string, pids ...int) {
	var b strings.Builder
	for _, p := range pids {
		b.WriteString(strconv.Itoa(p) + "\n")
	}
	f.write(filepath.Join(appSlice, unit, "cgroup.procs"), b.String())
}

func (f *fixture) proc(pid int, argv ...string) {
	f.write(filepath.Join("proc", strconv.Itoa(pid), "cmdline"), strings.Join(argv, "\x00")+"\x00")
}

func (f *fixture) cgroupRoot() string { return filepath.Join(f.root, "sys/fs/cgroup") }

func TestScanApps(t *testing.T) {
	f := newFixture(t)
	f.scope("app-gnome-firefox-7847.scope", 7847, 7900)
	f.scope(`app-flatpak-com.spotify.Client-999.scope`, 999)
	f.scope("app-steam-app2183900-31715.scope", 31715)
	f.write(filepath.Join(appSlice, `app-dbus\x2d:1.2\x2dorg.gnome.Something.slice`, "cgroup.procs"), "")
	f.write(filepath.Join(appSlice, "cgroup.procs"), "")
	f.scope("app-gnome-empty-1.scope") // empty scope: ignored

	got, err := ScanApps(f.cgroupRoot(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d scopes: %+v", len(got), got)
	}
	units := map[string][]int{}
	for _, s := range got {
		units[s.Unit] = s.PIDs
	}
	if p := units["app-gnome-firefox-7847.scope"]; len(p) != 2 || p[0] != 7847 || p[1] != 7900 {
		t.Errorf("firefox pids: %v", p)
	}
	if _, ok := units["app-steam-app2183900-31715.scope"]; !ok {
		t.Errorf("steam missing: %v", units)
	}
}

func TestScanAppsNoUser(t *testing.T) {
	got, err := ScanApps(t.TempDir(), 1000)
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestUnescape(t *testing.T) {
	cases := map[string]string{
		`Warhammer\x2040\x2c000\x20Space\x20Marine\x202`: "Warhammer 40,000 Space Marine 2",
		`modrinth\x2dapp`: "modrinth-app",
		`plain`:           "plain",
		`bad\x2`:          `bad\x2`,
		`bad\xZZ`:         `bad\xZZ`,
	}
	for in, want := range cases {
		if got := Unescape(in); got != want {
			t.Errorf("Unescape(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolve(t *testing.T) {
	f := newFixture(t)
	home := "/home/ben"
	f.write("home/ben/.local/share/Steam/steamapps/libraryfolders.vdf", `"libraryfolders"
{
	"0"
	{
		"path"		"/home/ben/.local/share/Steam"
	}
	"1"
	{
		"path"		"/mnt/games/SteamLibrary"
	}
}
`)
	f.write("mnt/games/SteamLibrary/steamapps/appmanifest_2183900.acf", `"AppState"
{
	"appid"		"2183900"
	"name"		"Warhammer 40,000: Space Marine 2"
}
`)
	f.write("var/lib/flatpak/exports/share/applications/com.spotify.Client.desktop",
		"[Desktop Entry]\nName=Spotify\nExec=spotify\n\n[Desktop Action x]\nName=Other\n")
	f.write("usr/share/applications/firefox.desktop",
		"[Desktop Entry]\nName[de]=Firefox-Browser\nName=Firefox\n")
	f.write("home/ben/.local/share/applications/modrinth-app.desktop", "[Desktop Entry]\nName=Modrinth App\n")
	f.proc(500, "/usr/bin/ModrinthApp")
	f.proc(501, "/usr/lib/jvm/java-21-openjdk/bin/java", "-Xmx4G", "-cp", "x.jar", "net.minecraft.client.main.Main")
	f.proc(600, "/usr/bin/ModrinthApp")

	n := &Namer{Root: f.root, Rules: DefaultRules()}
	cases := []struct {
		scope     Scope
		key, name string
	}{
		{Scope{Unit: "app-steam-app2183900-31715.scope"}, "steam:2183900", "Warhammer 40,000: Space Marine 2"},
		{Scope{Unit: "app-steam-app999-1.scope"}, "steam:999", "Steam-Spiel 999"},
		{Scope{Unit: "app-flatpak-com.spotify.Client-999.scope"}, "flatpak:com.spotify.Client", "Spotify"},
		{Scope{Unit: "app-flatpak-org.unknown.App-1.scope"}, "flatpak:org.unknown.App", "org.unknown.App"},
		{Scope{Unit: "app-gnome-firefox-7847.scope"}, "desktop:firefox", "Firefox"},
		{Scope{Unit: `app-gnome-Warhammer\x2040\x2c000\x20Space\x20Marine\x202-123.scope`}, "desktop:Warhammer 40,000 Space Marine 2", "Warhammer 40,000 Space Marine 2"},
		{Scope{Unit: `app-gnome-modrinth\x2dapp-4242.scope`, PIDs: []int{500, 501}}, "rule:minecraft", "Minecraft"},
		{Scope{Unit: `app-gnome-modrinth\x2dapp-4243.scope`, PIDs: []int{600}}, "desktop:modrinth-app", "Modrinth App"},
		{Scope{Unit: `app-gnome-modrinth\x2dapp-4244.scope`, PIDs: []int{77777}}, "desktop:modrinth-app", "Modrinth App"},
		{Scope{Unit: "app-weird-12.scope"}, "scope:weird", "weird"},
		{Scope{Unit: "app-modrinth\\x2dapp-12.scope"}, "desktop:modrinth-app", "Modrinth App"},
	}
	for _, c := range cases {
		k, name := n.Resolve(home, c.scope)
		if k != c.key || name != c.name {
			t.Errorf("%s: got (%q,%q), want (%q,%q)", c.scope.Unit, k, name, c.key, c.name)
		}
	}
}

func TestDefaultRulesMatch(t *testing.T) {
	cases := map[string]string{
		"/usr/bin/java -cp a.jar net.minecraft.client.main.Main":                 "minecraft",
		"/opt/jdk/bin/java -Djava.library.path=/home/j/.minecraft/natives Main":  "minecraft",
		"java -jar /home/j/.local/share/PrismLauncher/libraries/x.jar":           "minecraft",
		"/usr/bin/legendary launch Fortnite":                                     "heroic",
		"/opt/Heroic/resources/app.asar.unpacked/build/bin/linux/gogdl launch 1": "heroic",
		"/usr/bin/python3 /usr/bin/lutris-wrapper Game":                          "lutris",
		"/usr/bin/ModrinthApp":                    "",
		"/usr/bin/javascript-thing net.minecraft": "",
	}
	n := &Namer{Rules: DefaultRules()}
	for cmd, want := range cases {
		got := ""
		if r := n.matchRule("app-x-1.scope", cmd); r != nil {
			got = r.Key
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", cmd, got, want)
		}
	}
}

func TestBackground(t *testing.T) {
	f := newFixture(t)
	home := "/home/ben"
	// Tray applet: autostart and a hidden app entry.
	f.write("etc/xdg/autostart/arch-update-tray.desktop", "[Desktop Entry]\nName=Tray\nNoDisplay=true\n")
	f.write("usr/share/applications/arch-update-tray.desktop", "[Desktop Entry]\nName=Tray\nNoDisplay=true\n")
	// Notifier: autostart only.
	f.write("etc/xdg/autostart/limine-snapper-notify.desktop", "[Desktop Entry]\nName=limine-snapper-notify\n")
	// Chat app that starts with the session but is a real app.
	f.write("home/ben/.config/autostart/discord.desktop", "[Desktop Entry]\nName=Discord\n")
	f.write("usr/share/applications/discord.desktop", "[Desktop Entry]\nName=Discord\n")
	f.write("usr/share/applications/firefox.desktop", "[Desktop Entry]\nName=Firefox\n")
	// A launcher in autostart that starts Minecraft stays a game.
	f.write("etc/xdg/autostart/modrinth-app.desktop", "[Desktop Entry]\nName=Modrinth\n")
	f.proc(501, "/usr/lib/jvm/java-21-openjdk/bin/java", "net.minecraft.client.main.Main")

	n := &Namer{Root: f.root, Rules: DefaultRules()}
	cases := []struct {
		scope Scope
		want  bool
	}{
		{Scope{Unit: `app-gnome-arch\x2dupdate\x2dtray-2929.scope`}, true},
		{Scope{Unit: `app-gnome-limine\x2dsnapper\x2dnotify-2914.scope`}, true},
		{Scope{Unit: "app-gnome-discord-1.scope"}, false},
		{Scope{Unit: "app-gnome-firefox-7847.scope"}, false},
		{Scope{Unit: "app-steam-app999-1.scope"}, false},
		{Scope{Unit: `app-gnome-modrinth\x2dapp-1.scope`, PIDs: []int{501}}, false},
		{Scope{Unit: `app-gnome-modrinth\x2dapp-2.scope`}, true},
	}
	for _, c := range cases {
		if got := n.Background(home, c.scope); got != c.want {
			t.Errorf("%s: got %v, want %v", c.scope.Unit, got, c.want)
		}
	}
}

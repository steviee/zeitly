package usage

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/steviee/zeitly/internal/protocol"
)

// DefaultRules are the built-in rules for games that a launcher starts as
// a child process.
func DefaultRules() []protocol.AppRule {
	return []protocol.AppRule{
		{Key: "minecraft", Name: "Minecraft",
			CmdlineRegex: `(^|/)javaw?( |$).*(net\.minecraft|\.minecraft|ModrinthApp|PrismLauncher)`},
		{Key: "heroic", Name: "Heroic-Spiel",
			CmdlineRegex: `(^|/)(legendary|gogdl)( |$)`},
		{Key: "lutris", Name: "Lutris-Spiel",
			CmdlineRegex: `lutris-wrapper`},
	}
}

// Namer determines app keys and display names.
type Namer struct {
	Root  string // "/" in production, a fake root in tests
	Rules []protocol.AppRule

	once  sync.Once
	regex []*regexp.Regexp
}

func (n *Namer) compile() {
	n.once.Do(func() {
		n.regex = make([]*regexp.Regexp, len(n.Rules))
		for i, r := range n.Rules {
			if re, err := regexp.Compile(r.CmdlineRegex); err == nil {
				n.regex[i] = re
			}
		}
	})
}

func (n *Namer) path(p string) string { return filepath.Join(n.Root, p) }

func (n *Namer) matchRule(unit, cmdline string) *protocol.AppRule {
	n.compile()
	for i, r := range n.Rules {
		if n.regex[i] == nil || !strings.HasPrefix(unit, r.ScopePrefix) {
			continue
		}
		if n.regex[i].MatchString(cmdline) {
			return &n.Rules[i]
		}
	}
	return nil
}

func (n *Namer) cmdline(pid int) string {
	b, err := os.ReadFile(n.path(filepath.Join("proc", strconv.Itoa(pid), "cmdline")))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " "))
}

// Resolve returns the key and display name of a scope. home is the
// account's home directory (absolute, without Root).
// Keys: rule:<Key>, steam:<appid>, flatpak:<app-id>, desktop:<id>, scope:<name>.
func (n *Namer) Resolve(home string, s Scope) (key, name string) {
	for _, pid := range s.PIDs {
		if r := n.matchRule(s.Unit, n.cmdline(pid)); r != nil {
			return "rule:" + r.Key, r.Name
		}
	}

	kind, id := parseUnit(s.Unit)
	switch kind {
	case "steam":
		if name := n.steamName(home, id); name != "" {
			return "steam:" + id, name
		}
		return "steam:" + id, "Steam-Spiel " + id
	case "flatpak":
		if name := n.desktopName(home, id); name != "" {
			return "flatpak:" + id, name
		}
		return "flatpak:" + id, id
	case "gnome":
		if name := n.desktopName(home, id); name != "" {
			return "desktop:" + id, name
		}
		return "desktop:" + id, id
	}
	if name := n.desktopName(home, id); name != "" {
		return "desktop:" + id, name
	}
	return "scope:" + id, id
}

// parseUnit splits "app-<kind>-<id>-<n>.scope". Dashes inside names are
// escaped by systemd as \x2d, so real dashes separate.
func parseUnit(unit string) (kind, id string) {
	s := strings.TrimSuffix(strings.TrimPrefix(unit, "app-"), ".scope")
	if i := strings.LastIndexByte(s, '-'); i > 0 {
		if _, err := strconv.Atoi(s[i+1:]); err == nil {
			s = s[:i]
		}
	}
	switch {
	case strings.HasPrefix(s, "steam-app"):
		return "steam", strings.TrimPrefix(s, "steam-app")
	case strings.HasPrefix(s, "flatpak-"):
		return "flatpak", Unescape(strings.TrimPrefix(s, "flatpak-"))
	case strings.HasPrefix(s, "gnome-"):
		return "gnome", Unescape(strings.TrimPrefix(s, "gnome-"))
	}
	return "", Unescape(s)
}

var desktopDirs = []string{
	"usr/share/applications",
	"usr/local/share/applications",
	"var/lib/flatpak/exports/share/applications",
}

var homeDesktopDirs = []string{
	".local/share/applications",
	".local/share/flatpak/exports/share/applications",
}

func (n *Namer) desktopName(home, id string) string {
	e, _ := n.desktopEntry(home, id, homeDesktopDirs, desktopDirs)
	return e.name
}

// Autostart directories (XDG): GNOME starts their entries in their own app
// scopes right after login.
var (
	autostartDirs     = []string{"etc/xdg/autostart"}
	homeAutostartDirs = []string{".config/autostart"}
)

// Background reports whether a scope is a helper started at login (tray
// applets, notifiers) rather than an app the person uses: it has an
// autostart entry and no visible entry in the app grid. Such scopes run
// the whole session and would otherwise top "Used today". Rule matches
// (games) are never background.
func (n *Namer) Background(home string, s Scope) bool {
	kind, id := parseUnit(s.Unit)
	if kind != "gnome" && kind != "" {
		return false
	}
	for _, pid := range s.PIDs {
		if n.matchRule(s.Unit, n.cmdline(pid)) != nil {
			return false
		}
	}
	if _, ok := n.desktopEntry(home, id, homeAutostartDirs, autostartDirs); !ok {
		return false
	}
	app, ok := n.desktopEntry(home, id, homeDesktopDirs, desktopDirs)
	return !ok || app.noDisplay
}

type desktopEntry struct {
	name      string
	noDisplay bool
}

// desktopEntry finds id.desktop in the home directories, then in the
// system directories; the first file found counts.
func (n *Namer) desktopEntry(home, id string, homeDirs, sysDirs []string) (desktopEntry, bool) {
	if id == "" || strings.ContainsAny(id, "/") {
		return desktopEntry{}, false
	}
	var dirs []string
	for _, d := range homeDirs {
		dirs = append(dirs, filepath.Join(home, d))
	}
	dirs = append(dirs, sysDirs...)
	for _, d := range dirs {
		if e, ok := readDesktopEntry(n.path(filepath.Join(d, id+".desktop"))); ok {
			return e, true
		}
	}
	return desktopEntry{}, false
}

// readDesktopEntry reads Name= and NoDisplay= from the [Desktop Entry]
// section.
func readDesktopEntry(path string) (desktopEntry, bool) {
	f, err := os.Open(path)
	if err != nil {
		return desktopEntry{}, false
	}
	defer f.Close()
	var e desktopEntry
	sc := bufio.NewScanner(f)
	inEntry := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		switch {
		case !inEntry:
		case strings.HasPrefix(line, "Name=") && e.name == "":
			e.name = strings.TrimSpace(strings.TrimPrefix(line, "Name="))
		case strings.HasPrefix(line, "NoDisplay="):
			e.noDisplay = strings.TrimSpace(strings.TrimPrefix(line, "NoDisplay=")) == "true"
		}
	}
	return e, true
}

var (
	vdfPath = regexp.MustCompile(`^\s*"path"\s+"([^"]*)"`)
	acfName = regexp.MustCompile(`^\s*"name"\s+"([^"]*)"`)
)

var steamHomes = []string{
	".local/share/Steam",
	".steam/steam",
	".var/app/com.valvesoftware.Steam/.local/share/Steam",
}

func (n *Namer) steamName(home, appid string) string {
	if _, err := strconv.Atoi(appid); err != nil {
		return ""
	}
	seen := map[string]bool{}
	var libs []string
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			libs = append(libs, p)
		}
	}
	for _, h := range steamHomes {
		base := filepath.Join(home, h)
		add(base)
		for _, p := range scanLines(n.path(filepath.Join(base, "steamapps/libraryfolders.vdf")), vdfPath) {
			add(p)
		}
	}
	for _, lib := range libs {
		names := scanLines(n.path(filepath.Join(lib, "steamapps", "appmanifest_"+appid+".acf")), acfName)
		if len(names) > 0 && names[0] != "" {
			return names[0]
		}
	}
	return ""
}

func scanLines(path string, re *regexp.Regexp) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m := re.FindStringSubmatch(sc.Text()); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

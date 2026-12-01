// Package usage liest laufende Apps eines Kontos aus den cgroup-Scopes von
// systemd und ermittelt App-Schlüssel und Anzeigenamen (Spec 6.1).
package usage

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Scope ist ein laufender App-Scope mit seinen Prozessen.
type Scope struct {
	Unit string // z. B. "app-gnome-firefox-7847.scope" (systemd-escaped)
	PIDs []int
}

// AppSliceDir liefert das app.slice-Verzeichnis eines Kontos.
func AppSliceDir(cgroupRoot string, uid int) string {
	return filepath.Join(cgroupRoot, "user.slice",
		fmt.Sprintf("user-%d.slice", uid),
		fmt.Sprintf("user@%d.service", uid),
		"app.slice")
}

// ScanApps liefert alle App-Scopes eines Kontos, die Prozesse enthalten.
// Fehlt das Verzeichnis (Konto nicht angemeldet), ist das kein Fehler.
func ScanApps(cgroupRoot string, uid int) ([]Scope, error) {
	dir := AppSliceDir(cgroupRoot, uid)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Scope
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || !strings.HasPrefix(name, "app-") || !strings.HasSuffix(name, ".scope") {
			continue
		}
		pids, err := readPIDs(filepath.Join(dir, name, "cgroup.procs"))
		if err != nil || len(pids) == 0 {
			continue // Scope ist zwischenzeitlich verschwunden oder leer
		}
		out = append(out, Scope{Unit: name, PIDs: pids})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Unit < out[j].Unit })
	return out, nil
}

func readPIDs(path string) ([]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var pids []int
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if p, err := strconv.Atoi(strings.TrimSpace(sc.Text())); err == nil {
			pids = append(pids, p)
		}
	}
	return pids, sc.Err()
}

// Unescape löst systemd-Escapes der Form \xNN auf. Ungültige Sequenzen
// bleiben unverändert.
func Unescape(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+4 <= len(s) && s[i+1] == 'x' {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

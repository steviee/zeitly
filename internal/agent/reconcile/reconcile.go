// Package reconcile stellt den Sollzustand eines Rechners her und hält ihn
// (Spec 6.6). Jeder Teil kann sich prüfen, herstellen und genau seine
// eigene Änderung wieder entfernen. Alle Pfade liegen unter Env.Root, damit
// sich alles in Tests gegen ein Fake-Root prüfen lässt.
package reconcile

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/steviee/zeitly/internal/protocol"
)

// Header steht am Anfang jeder Datei, die zeitly schreibt.
const Header = "# managed by zeitly – do not edit"

// Env ist die Umgebung, in der Teile arbeiten.
type Env struct {
	Root string                                  // "/" im Betrieb
	Exec func(name string, args ...string) error // systemctl, gpasswd, visudo …
}

// Path liefert einen Pfad unter Root.
func (e Env) Path(p string) string { return filepath.Join(e.Root, p) }

// Part ist ein Teil des Sollzustands.
type Part interface {
	Name() string
	Check(e Env) (ok bool, err error)
	Apply(e Env) error
	Remove(e Env) error
}

// Run stellt want her. Teile, die in applied stehen, aber nicht mehr in
// want, werden entfernt. Rückgabe: Status je Teil und die Namen der Teile,
// die jetzt angewendet sind.
func Run(e Env, want []Part, applied []string) (status []protocol.PartStatus, nowApplied []string) {
	was := map[string]bool{}
	for _, n := range applied {
		was[n] = true
	}
	wanted := map[string]bool{}
	for _, p := range want {
		name := p.Name()
		wanted[name] = true
		ok, err := p.Check(e)
		switch {
		case err == nil && ok:
			status = append(status, protocol.PartStatus{Part: name, State: protocol.PartOK})
			nowApplied = append(nowApplied, name)
			continue
		case err != nil:
			// Prüfung fehlgeschlagen: trotzdem herstellen versuchen.
		}
		if aerr := p.Apply(e); aerr != nil {
			status = append(status, protocol.PartStatus{Part: name, State: protocol.PartError, Detail: aerr.Error()})
			if was[name] {
				nowApplied = append(nowApplied, name) // Rücknahme bleibt nötig
			}
			continue
		}
		st := protocol.PartStatus{Part: name, State: protocol.PartOK}
		if was[name] {
			st.State, st.Detail = protocol.PartRepaired, "Abweichung behoben"
		}
		status = append(status, st)
		nowApplied = append(nowApplied, name)
	}
	for _, name := range applied {
		if wanted[name] {
			continue
		}
		p := byName(name)
		if p == nil {
			continue // unbekannter Teil aus älterer Version: vergessen
		}
		if err := p.Remove(e); err != nil {
			status = append(status, protocol.PartStatus{Part: name, State: protocol.PartError, Detail: err.Error()})
			nowApplied = append(nowApplied, name)
			continue
		}
		status = append(status, protocol.PartStatus{Part: name, State: protocol.PartRemoved})
	}
	return status, nowApplied
}

// RemoveAll entfernt alle angewendeten Teile (Deinstallation).
func RemoveAll(e Env, applied []string) []protocol.PartStatus {
	st, _ := Run(e, nil, applied)
	return st
}

// PartNames liefert die Namen aller bekannten Teile. Mit RemoveAll
// entfernt die Deinstallation damit auch Teile, die der Zustand vergessen hat.
func PartNames() []string {
	var out []string
	for _, p := range allParts() {
		out = append(out, p.Name())
	}
	return out
}

// byName liefert einen Teil zum Entfernen. Remove braucht keine Daten aus
// dem Sollzustand; Teile, die sich etwas merken müssen, lesen es aus ihrer
// eigenen Datei unter /var/lib/zeitly.
func byName(name string) Part {
	for _, p := range allParts() {
		if p.Name() == name {
			return p
		}
	}
	return nil
}

// --- Hilfen ---------------------------------------------------------------

// writeAtomic schreibt eine Datei atomar mit Modus mode.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".zeitly-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func removeIfExists(path string) error {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// passwdEntry liest Home, UID und GID eines Kontos aus <Root>/etc/passwd.
func passwdEntry(e Env, user string) (home string, uid, gid int, err error) {
	f, err := os.Open(e.Path("etc/passwd"))
	if err != nil {
		return "", 0, 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		p := strings.Split(sc.Text(), ":")
		if len(p) >= 7 && p[0] == user {
			uid, _ = strconv.Atoi(p[2])
			gid, _ = strconv.Atoi(p[3])
			return p[5], uid, gid, nil
		}
	}
	return "", 0, 0, fmt.Errorf("konto %q nicht gefunden", user)
}

// passwdUsers liefert alle Kontonamen aus <Root>/etc/passwd.
func passwdUsers(e Env) []string {
	b, err := os.ReadFile(e.Path("etc/passwd"))
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if name, _, ok := strings.Cut(l, ":"); ok && name != "" {
			out = append(out, name)
		}
	}
	return out
}

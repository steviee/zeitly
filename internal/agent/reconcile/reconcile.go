// Package reconcile establishes a machine's desired state and keeps it
// (spec 6.6). Every part can check itself, apply itself and remove exactly
// its own change again. All paths live under Env.Root so that everything
// can be tested against a fake root.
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

// Header is at the top of every file zeitly writes.
const Header = "# managed by zeitly – do not edit"

// Env is the environment parts work in.
type Env struct {
	Root string                                  // "/" in production
	Exec func(name string, args ...string) error // systemctl, gpasswd, visudo …
}

// Path returns a path under Root.
func (e Env) Path(p string) string { return filepath.Join(e.Root, p) }

// Part is one part of the desired state.
type Part interface {
	Name() string
	Check(e Env) (ok bool, err error)
	Apply(e Env) error
	Remove(e Env) error
}

// Run establishes want. Parts listed in applied but no longer in want are
// removed. Returns the status per part and the names of the parts that
// are applied now.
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
			// Check failed: try to apply anyway.
		}
		if aerr := p.Apply(e); aerr != nil {
			status = append(status, protocol.PartStatus{Part: name, State: protocol.PartError, Detail: aerr.Error()})
			if was[name] {
				nowApplied = append(nowApplied, name) // removal still needed
			}
			continue
		}
		st := protocol.PartStatus{Part: name, State: protocol.PartOK}
		if was[name] {
			st.State, st.Detail = protocol.PartRepaired, "drift repaired"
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
			continue // unknown part from an older version: forget it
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

// RemoveAll removes all applied parts (uninstall).
func RemoveAll(e Env, applied []string) []protocol.PartStatus {
	st, _ := Run(e, nil, applied)
	return st
}

// PartNames returns the names of all known parts. With RemoveAll the
// uninstall thereby also removes parts the state has forgotten.
func PartNames() []string {
	var out []string
	for _, p := range allParts() {
		out = append(out, p.Name())
	}
	return out
}

// byName returns a part for removal. Remove needs no data from the
// desired state; parts that must remember something read it from their
// own file under /var/lib/zeitly.
func byName(name string) Part {
	for _, p := range allParts() {
		if p.Name() == name {
			return p
		}
	}
	return nil
}

// --- Helpers ----------------------------------------------------------------

// writeAtomic writes a file atomically with mode mode.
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

// passwdEntry reads home, UID and GID of an account from <Root>/etc/passwd.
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
	return "", 0, 0, fmt.Errorf("account %q not found", user)
}

// passwdUsers returns all account names from <Root>/etc/passwd.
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

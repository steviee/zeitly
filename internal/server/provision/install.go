package provision

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/steviee/zeitly/internal/agent/reconcile"
	"github.com/steviee/zeitly/internal/agent/syncclient"
	"github.com/steviee/zeitly/internal/protocol"
)

// Facts are the checked prerequisites of a device.
type Facts struct {
	Hostname      string
	OS            string // PRETTY_NAME
	ID            string
	Arch          string // uname -m
	HasGNOME      bool
	HasNotifySend bool
	HasZenity     bool
	HasNM         bool
	HasSystemd    bool
}

// Missing lists the packages Install adds with pacman (empty: everything
// is there).
func (f Facts) Missing() []string {
	var m []string
	if !f.HasNotifySend {
		m = append(m, "libnotify")
	}
	if !f.HasZenity {
		m = append(m, "zenity")
	}
	if !f.HasNM {
		m = append(m, "networkmanager")
	}
	return m
}

const checkScript = `cat /etc/os-release; echo "ZEITLY_ARCH=$(uname -m)"; echo "ZEITLY_HOST=$(cat /etc/hostname 2>/dev/null || uname -n)"
for c in gnome-shell notify-send zenity nmcli systemctl; do command -v "$c" >/dev/null 2>&1 && echo "ZEITLY_HAS=$c"; done`

// Check checks the prerequisites. Only Arch-based systems are supported.
func Check(r Runner) (Facts, error) {
	out, err := r.Run(checkScript, nil)
	if err != nil {
		return Facts{}, err
	}
	var f Facts
	var idLike string
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			f.ID = v
		case "ID_LIKE":
			idLike = v
		case "PRETTY_NAME":
			f.OS = v
		case "ZEITLY_ARCH":
			f.Arch = v
		case "ZEITLY_HOST":
			f.Hostname = strings.TrimSpace(v)
		case "ZEITLY_HAS":
			switch v {
			case "gnome-shell":
				f.HasGNOME = true
			case "notify-send":
				f.HasNotifySend = true
			case "zenity":
				f.HasZenity = true
			case "nmcli":
				f.HasNM = true
			case "systemctl":
				f.HasSystemd = true
			}
		}
	}
	if f.ID != "arch" && !strings.Contains(" "+idLike+" ", " arch ") {
		return f, fmt.Errorf("not supported: %s", f.ID)
	}
	if f.Arch != "x86_64" {
		return f, fmt.Errorf("not supported: architecture %s", f.Arch)
	}
	if !f.HasSystemd || !f.HasGNOME {
		return f, errors.New("not supported: systemd and GNOME are required")
	}
	return f, nil
}

// ListAccounts returns the manageable accounts: UID ≥ 1000, not nobody,
// shell not nologin/false.
func ListAccounts(r Runner) ([]protocol.Account, error) {
	out, err := r.Run("getent passwd", nil)
	if err != nil {
		return nil, err
	}
	var accs []protocol.Account
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Split(sc.Text(), ":")
		if len(f) < 7 {
			continue
		}
		uid, err := strconv.Atoi(f[2])
		if err != nil || uid < 1000 || uid == 65534 {
			continue
		}
		if f[6] == "" || strings.HasSuffix(f[6], "/nologin") || strings.HasSuffix(f[6], "/false") {
			continue
		}
		accs = append(accs, protocol.Account{UID: uid, Username: f[0], Shell: f[6]})
	}
	return accs, sc.Err()
}

// InstallParams is what gets installed on the device.
type InstallParams struct {
	AgentBinary []byte
	Config      syncclient.Config
	Packages    []string // Facts.Missing: installed first
}

// Install adds the missing packages, copies binary, configuration and unit and starts the service.
// The agent sets up the rest (PAM, hooks, switches) itself.
func Install(r Runner, p InstallParams) error {
	cfg, err := json.MarshalIndent(p.Config, "", "  ")
	if err != nil {
		return err
	}
	steps := []struct {
		cmd   string
		stdin []byte
	}{
		{"mkdir -p /usr/lib/zeitly /var/lib/zeitly && chmod 700 /var/lib/zeitly", nil},
		{"cat > /usr/lib/zeitly/zeitly-agent.new && chmod 755 /usr/lib/zeitly/zeitly-agent.new && mv -f /usr/lib/zeitly/zeitly-agent.new " + reconcile.AgentBinary, p.AgentBinary},
		{"umask 077 && cat > /var/lib/zeitly/config.json.new && mv -f /var/lib/zeitly/config.json.new /var/lib/zeitly/config.json", append(cfg, '\n')},
		{"cat > /etc/systemd/system/zeitly-agent.service", []byte(reconcile.UnitContent)},
		{"systemctl daemon-reload && systemctl enable zeitly-agent.service && systemctl restart zeitly-agent.service", nil},
	}
	if len(p.Packages) > 0 {
		if _, err := r.Run("pacman -S --needed --noconfirm "+strings.Join(p.Packages, " "), nil); err != nil {
			return fmt.Errorf("pacman: %w", err)
		}
	}
	for _, s := range steps {
		if _, err := r.Run(s.cmd, s.stdin); err != nil {
			return fmt.Errorf("%s: %w", strings.SplitN(s.cmd, " ", 2)[0], err)
		}
	}
	return nil
}

// Uninstall makes the agent revert everything and remove itself.
func Uninstall(r Runner) error {
	_, err := r.Run(reconcile.AgentBinary+" uninstall", nil)
	return err
}

package reconcile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/steviee/zeitly/internal/protocol"
)

// The AUR package ships its own unit file; it must start the agent the same
// way as the unit provisioning writes.
func TestPackagedUnitMatchesUnitContent(t *testing.T) {
	b, err := os.ReadFile("../../../packaging/aur/zeitly/zeitly-agent.service")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimPrefix(UnitContent, Header+"\n")
	want = strings.Replace(want, "systemd-logind.service\n", "systemd-logind.service\nConditionPathExists=/var/lib/zeitly/config.json\n", 1)
	if got := string(b); strings.TrimSpace(got) != strings.TrimSpace(want) {
		t.Errorf("packaged unit differs from UnitContent:\n--- got\n%s\n--- want\n%s", got, want)
	}
}

func TestPartsForPackaged(t *testing.T) {
	e, fe := newEnv(t)
	d := protocol.DesiredState{}
	names := func() string {
		var n []string
		for _, p := range PartsFor(e, d) {
			n = append(n, p.Name())
		}
		return strings.Join(n, ",")
	}
	if got := names(); !strings.Contains(got, "agent-unit") || !strings.Contains(got, "pacman-hook") {
		t.Fatalf("not packaged: %s", got)
	}
	// Installed over SSH first: unit and hook are applied.
	_, applied := Run(e, PartsFor(e, d), nil)

	if err := os.MkdirAll(filepath.Join(e.Root, "usr/lib/zeitly"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.Root, PackagedMarker), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := names(); strings.Contains(got, "agent-unit") || strings.Contains(got, "pacman-hook") || !strings.Contains(got, "pam") {
		t.Fatalf("packaged: %s", got)
	}
	fe.calls = nil
	Run(e, PartsFor(e, d), applied)
	for _, f := range []string{"etc/systemd/system/zeitly-agent.service", "etc/pacman.d/hooks/zeitly.hook"} {
		if _, err := os.Stat(filepath.Join(e.Root, f)); !os.IsNotExist(err) {
			t.Errorf("%s must be removed in package mode", f)
		}
	}
	calls := strings.Join(fe.calls, ";")
	if strings.Contains(calls, "systemctl disable") || !strings.Contains(calls, "systemctl reenable zeitly-agent.service") {
		t.Errorf("calls: %s", calls)
	}
}

package reconcile

import (
	"os"
	"strings"
	"testing"
)

// The AUR package ships its own unit file; it must start the agent the same
// way as the unit provisioning writes.
func TestPackagedUnitMatchesUnitContent(t *testing.T) {
	b, err := os.ReadFile("../../../packaging/aur/zeitly-agent/zeitly-agent.service")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.TrimPrefix(UnitContent, Header+"\n")
	want = strings.Replace(want, "systemd-logind.service\n", "systemd-logind.service\nConditionPathExists=/var/lib/zeitly/config.json\n", 1)
	if got := string(b); strings.TrimSpace(got) != strings.TrimSpace(want) {
		t.Errorf("packaged unit differs from UnitContent:\n--- got\n%s\n--- want\n%s", got, want)
	}
}

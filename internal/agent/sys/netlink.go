package sys

import (
	"os"
	"strconv"
	"strings"

	"github.com/godbus/dbus/v5"
)

// nmConnectedLocal is NM_STATE_CONNECTED_LOCAL: a device has a connection,
// possibly without internet. That is enough: zeitly only needs the home network.
const nmConnectedLocal = 50

// NetLink asks NetworkManager over D-Bus. If NetworkManager cannot be
// reached, the default route in /proc/net/route decides.
type NetLink struct {
	RouteFile string // default /proc/net/route
}

func (n *NetLink) Up() (bool, error) {
	if up, err := nmUp(); err == nil {
		return up, nil
	}
	path := n.RouteFile
	if path == "" {
		path = "/proc/net/route"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return hasDefaultRoute(string(b)), nil
}

func nmUp() (bool, error) {
	c, err := dbus.ConnectSystemBus()
	if err != nil {
		return false, err
	}
	defer c.Close()
	v, err := c.Object("org.freedesktop.NetworkManager", "/org/freedesktop/NetworkManager").
		GetProperty("org.freedesktop.NetworkManager.State")
	if err != nil {
		return false, err
	}
	state, _ := v.Value().(uint32)
	return state >= nmConnectedLocal, nil
}

// hasDefaultRoute reports whether /proc/net/route has an active default route.
func hasDefaultRoute(table string) bool {
	for i, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 4 || f[1] != "00000000" {
			continue
		}
		flags, err := strconv.ParseUint(f[3], 16, 32)
		if err == nil && flags&0x1 != 0 { // RTF_UP
			return true
		}
	}
	return false
}
